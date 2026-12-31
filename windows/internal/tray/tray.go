package tray

import (
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/UnALDH/codex-overlay-hider/windows/internal/config"
	"github.com/UnALDH/codex-overlay-hider/windows/internal/core"
	"github.com/UnALDH/codex-overlay-hider/windows/internal/ipc"
	"github.com/UnALDH/codex-overlay-hider/windows/internal/logging"
	"github.com/UnALDH/codex-overlay-hider/windows/internal/version"
	"github.com/UnALDH/codex-overlay-hider/windows/internal/win32"
)

const (
	trayClassName = "CodexOverlayHiderTrayWnd"
	trayIconID    = 1
	hotkeyID      = 1001
	timerScanID   = 2001

	menuToggleID         = 3001
	menuStratAutoID      = 3010
	menuStratSWPHideID   = 3011
	menuStratAlphaID     = 3012
	menuStratOffscreenID = 3013
	menuStratLegacyRgnID = 3014
	menuRestoreID        = 3020
	menuDiagnoseID       = 3021
	menuAutostartID      = 3022
	menuOpenLogsID       = 3023
	menuQuitID           = 3029
)

type winEventMsg struct {
	event uint32
	hwnd  uint64
}

type hotkeyChangeReq struct {
	spec string
	done chan error
}

// Daemon 管理隐藏消息窗、托盘图标、全局热键、WinEventHook、IPC 服务与零轮询主循环。
type Daemon struct {
	paths  config.Paths
	engine *core.Engine
	logger *logging.Logger
	server *ipc.Server

	hwnd           uintptr
	taskbarCreated uint32
	hooks          []uintptr
	iconActive     uintptr
	iconPaused     uintptr
	iconDegraded   uintptr
	currentTip     string

	stopCh      chan struct{}
	eventCh     chan winEventMsg
	eventDone   sync.WaitGroup
	hotkeyReqCh chan hotkeyChangeReq
}

// Run 启动守护进程并阻塞至收到退出信号或 IPC/托盘退出命令。
func Run(paths config.Paths, cfg config.Config, rules config.Rules, storeEngine *core.Engine, logger *logging.Logger) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	mutexName, err := ipc.DefaultMutexName()
	if err != nil {
		return err
	}
	hMutex, alreadyExists, err := win32.CreateSingleInstanceMutex(mutexName)
	if err != nil {
		return err
	}
	defer win32.CloseHandle(hMutex)
	if alreadyExists {
		return fmt.Errorf("daemon_already_running")
	}

	d := &Daemon{
		paths:       paths,
		engine:      storeEngine,
		logger:      logger,
		stopCh:      make(chan struct{}),
		hotkeyReqCh: make(chan hotkeyChangeReq, 4),
	}

	if err := win32.RegisterWindowClass(trayClassName, 0, 0); err != nil {
		return err
	}
	hwnd, err := win32.CreateWindowEx(0, trayClassName, version.AppName, 0, 0, 0, 0, 0, 0)
	if err != nil {
		return err
	}
	d.hwnd = hwnd
	defer d.cleanup()

	// 在窗口创建并挂载 defer cleanup 之后再执行 Start()，保证后续任何失败均会无损恢复窗口。
	d.engine.Start()

	win32.RegisterHWNDHandler(hwnd, d.wndProc)

	// 监听 Explorer 重启后的 TaskbarCreated，提权场景下主动放行低->高消息过滤。
	d.taskbarCreated = win32.RegisterWindowMessage("TaskbarCreated")
	if d.taskbarCreated != 0 {
		win32.AllowWindowMessage(hwnd, d.taskbarCreated)
	}
	win32.AllowWindowMessage(hwnd, win32.WM_APP_WAKE)
	win32.AllowWindowMessage(hwnd, win32.WM_APP_QUIT)
	win32.RegisterSessionNotification(hwnd)

	// 创建内存 GDI 多态图标（启用=翠绿、暂停=石板灰、降级=琥珀黄斜杠）。
	d.iconActive = win32.CreateSolidColorIcon(22, 163, 74, 21, 128, 61, false)
	d.iconPaused = win32.CreateSolidColorIcon(100, 116, 139, 71, 85, 105, true)
	d.iconDegraded = win32.CreateSolidColorIcon(217, 119, 6, 180, 83, 9, false)
	d.addTrayIcon()

	// 注册全局热键（失败不崩溃，显式记录冲突状态供托盘/CLI/MCP 展示）。
	d.applyHotkey(d.engine.Config().Hotkey)

	// 安装带 OBJID_WINDOW && CHILDID_SELF 过滤的 WinEventHook（失败显式告警）。
	d.installWinEventHooks()

	// 状态变化通知回调异步投递消息到托盘线程刷新图标。
	d.engine.SetOnStateChanged(func() {
		win32.PostMessage(d.hwnd, win32.WM_APP_WAKE, 0, 0)
	})

	// 启动命名管道 IPC 服务。
	srv, err := ipc.NewServer("", d.handleIPC)
	if err != nil {
		return err
	}
	if err := srv.Start(); err != nil {
		srv.Close()
		return err
	}
	d.server = srv
	d.logger.Info("daemon started pid=%d pipe=%s version=%s", os.Getpid(), srv.PipeName(), version.Version)

	// 低频兜底定时器（防偶发事件丢失或句柄切换）。
	interval := d.engine.Config().ScanIntervalMs
	if interval < 250 {
		interval = 1500
	}
	win32.SetTimer(hwnd, timerScanID, uint32(interval))

	// 注册 OS 退出信号（Go 标准库内部通过 SetConsoleCtrlHandler 接管 CTRL_C/BREAK）。
	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)
	go func() {
		<-sigCh
		win32.PostMessage(d.hwnd, win32.WM_APP_QUIT, 0, 0)
	}()

	// 零轮询消息主循环：先排空既有队列，再用 MsgWaitForMultipleObjects 阻塞等待。
	var msg win32.MSG
	for {
		for win32.PeekMessageRemove(&msg) {
			if msg.Message == win32.WM_QUIT {
				return nil
			}
			win32.TranslateAndDispatch(&msg)
		}
		w := win32.MsgWaitForMultipleObjects(nil, 5000)
		if w == win32.WAIT_FAILED {
			break
		}
	}
	return nil
}

func (d *Daemon) installWinEventHooks() {
	d.eventCh = make(chan winEventMsg, 256)
	d.eventDone.Add(1)
	go func() {
		defer d.eventDone.Done()
		for {
			select {
			case <-d.stopCh:
				return
			case ev := <-d.eventCh:
				d.engine.HandleWinEvent(ev.event, ev.hwnd)
			}
		}
	}()
	win32.SetWinEventHandler(func(event uint32, hwnd uintptr, idObject, idChild int32, eventThread, eventTime uint32) {
		// 使用 stopCh 守卫且永不关闭 eventCh，彻底消除 send on closed channel panic。
		select {
		case <-d.stopCh:
			return
		case d.eventCh <- winEventMsg{event: event, hwnd: uint64(hwnd)}:
		default:
			// 队列已满时丢弃高频瞬态事件，由低频兜底定时器完成收敛。
		}
	})
	ranges := []struct {
		name string
		min  uint32
		max  uint32
	}{
		{"create_destroy_show_reorder", win32.EVENT_OBJECT_CREATE, win32.EVENT_OBJECT_REORDER},
		{"location_change", win32.EVENT_OBJECT_LOCATIONCHANGE, win32.EVENT_OBJECT_LOCATIONCHANGE},
		{"uncloaked", win32.EVENT_OBJECT_UNCLOAKED, win32.EVENT_OBJECT_UNCLOAKED},
	}
	for _, r := range ranges {
		h, code := win32.SetWinEventHook(r.min, r.max)
		if h == 0 {
			d.engine.AddHookError(fmt.Sprintf("%s failed code=%d", r.name, code))
		} else {
			d.hooks = append(d.hooks, h)
		}
	}
}

func (d *Daemon) applyHotkey(spec string) error {
	parsed, err := config.ParseHotkey(spec)
	if err != nil {
		d.engine.SetHotkeyStatus(false, err.Error())
		d.logger.Warn("hotkey parse failed (%s): %v", spec, err)
		return err
	}
	win32.UnregisterHotKey(d.hwnd, hotkeyID)
	ok, code := win32.RegisterHotKey(d.hwnd, hotkeyID, parsed.Modifiers, parsed.VK)
	if !ok {
		msg := fmt.Sprintf("register %s failed code=%d", parsed.Display, code)
		if code == win32.ERROR_HOTKEY_ALREADY_REG {
			msg = fmt.Sprintf("hotkey_conflict: %s already registered", parsed.Display)
		}
		d.engine.SetHotkeyStatus(false, msg)
		d.logger.Warn("%s", msg)
		// 注册失败时尽量回滚恢复原热键，不留空窗。
		if prevSpec := d.engine.Config().Hotkey; prevSpec != "" && prevSpec != parsed.Display {
			if prev, pErr := config.ParseHotkey(prevSpec); pErr == nil {
				if rOK, _ := win32.RegisterHotKey(d.hwnd, hotkeyID, prev.Modifiers, prev.VK); rOK {
					d.engine.SetHotkeyStatus(true, "")
				}
			}
		}
		return fmt.Errorf("%s", msg)
	}
	d.engine.SetHotkeyStatus(true, "")
	d.logger.Info("hotkey registered: %s", parsed.Display)
	return nil
}

func (d *Daemon) handleIPC(req ipc.Request, _ uint32) version.StatusResponse {
	switch req.Cmd {
	case "status", "":
		// 严格只读：查询状态绝不偷偷触发 HideWindow。
		return d.engine.ScanReadOnly()
	case "hide":
		return d.engine.Enable()
	case "show":
		return d.engine.Disable()
	case "toggle":
		return d.engine.Toggle()
	case "restore":
		st, sum := d.engine.RestoreNow()
		st.Message = fmt.Sprintf("restored=%d skipped=%d errors=%d", sum.Restored, sum.Skipped, len(sum.Errors))
		return st
	case "diagnose":
		diag := d.engine.Diagnose()
		st := d.engine.Status()
		st.Diagnostics = diag
		return st
	case "set_strategy":
		s, ok := version.ParseStrategy(req.Strategy)
		if !ok {
			st := d.engine.Status()
			st.OK = false
			st.Error = "invalid_strategy"
			return st
		}
		st, err := d.engine.SetStrategy(s)
		if err != nil {
			st.OK = false
			st.Error = err.Error()
		}
		return st
	case "set_hotkey":
		parsed, err := config.ParseHotkey(req.Hotkey)
		if err != nil {
			st := d.engine.Status()
			st.OK = false
			st.Error = err.Error()
			return st
		}
		done := make(chan error, 1)
		select {
		case d.hotkeyReqCh <- hotkeyChangeReq{spec: parsed.Display, done: done}:
			win32.PostMessage(d.hwnd, win32.WM_APP_WAKE, 2, 0)
		case <-d.stopCh:
			st := d.engine.Status()
			st.OK = false
			st.Error = "shutting_down"
			return st
		}
		select {
		case regErr := <-done:
			if regErr != nil {
				// 注册失败/冲突时绝不污染落盘配置。
				st := d.engine.Status()
				st.OK = false
				st.Error = regErr.Error()
				return st
			}
		case <-time.After(1500 * time.Millisecond):
			st := d.engine.Status()
			st.OK = false
			st.Error = "hotkey_apply_timeout"
			return st
		case <-d.stopCh:
			st := d.engine.Status()
			st.OK = false
			st.Error = "shutting_down"
			return st
		}
		if err := d.engine.SetHotkey(parsed.Display); err != nil {
			st := d.engine.Status()
			st.OK = false
			st.Error = err.Error()
			return st
		}
		return d.engine.Status()
	case "set_autostart":
		if req.Enabled == nil {
			st := d.engine.Status()
			st.OK = false
			st.Error = "missing_enabled"
			return st
		}
		exe, _ := os.Executable()
		if err := config.SetAutostart(exe, *req.Enabled); err != nil {
			st := d.engine.Status()
			st.OK = false
			st.Error = err.Error()
			return st
		}
		d.engine.SetAutostartState(*req.Enabled)
		return d.engine.Status()
	case "reload":
		st, err := d.engine.ReloadConfig()
		if err != nil {
			st.OK = false
			st.Error = err.Error()
			return st
		}
		win32.PostMessage(d.hwnd, win32.WM_APP_WAKE, 1, 0)
		return st
	case "quit":
		st := d.engine.Status()
		st.Message = "shutting_down"
		go func() {
			time.Sleep(40 * time.Millisecond)
			win32.PostMessage(d.hwnd, win32.WM_APP_QUIT, 0, 0)
		}()
		return st
	default:
		st := d.engine.Status()
		st.OK = false
		st.Error = "unknown_command:" + req.Cmd
		return st
	}
}

func (d *Daemon) wndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	if d.taskbarCreated != 0 && msg == d.taskbarCreated {
		d.logger.Info("TaskbarCreated received; re-adding tray icon")
		d.addTrayIcon()
		return 0
	}
	switch msg {
	case win32.WM_TIMER:
		if wParam == timerScanID {
			d.engine.ScanNow()
		}
		return 0
	case win32.WM_HOTKEY:
		if wParam == hotkeyID {
			d.engine.Toggle()
			d.updateTrayIcon()
		}
		return 0
	case win32.WM_APP_WAKE:
		if wParam == 1 {
			_ = d.applyHotkey(d.engine.Config().Hotkey)
		} else if wParam == 2 {
			for {
				select {
				case req := <-d.hotkeyReqCh:
					req.done <- d.applyHotkey(req.spec)
				default:
					goto drained
				}
			}
		}
	drained:
		d.updateTrayIcon()
		return 0
	case win32.WM_APP_TRAYICON:
		ev := uint32(lParam & 0xFFFF)
		if ev == win32.WM_LBUTTONUP {
			d.engine.Toggle()
			d.updateTrayIcon()
		} else if ev == win32.WM_RBUTTONUP {
			d.showContextMenu()
		}
		return 0
	case win32.WM_POWERBROADCAST:
		if wParam == win32.PBT_APMRESUMESUSPEND || wParam == win32.PBT_APMRESUMEAUTOMATIC {
			d.logger.Info("system resumed from suspend; refreshing tray and scanning")
			d.updateTrayIcon()
			d.engine.ScanNow()
		}
		return 1
	case win32.WM_WTSSESSION_CHANGE:
		if wParam == win32.WTS_SESSION_UNLOCK || wParam == win32.WTS_CONSOLE_CONNECT || wParam == win32.WTS_REMOTE_CONNECT || wParam == win32.WTS_SESSION_LOGON {
			d.logger.Info("session event=0x%x; scanning windows", wParam)
			d.addTrayIcon()
			d.engine.ScanNow()
		}
		return 0
	case win32.WM_DISPLAYCHANGE, win32.WM_DPICHANGED:
		d.logger.Info("display/dpi changed msg=0x%x; rescanning", msg)
		d.engine.ScanNow()
		return 0
	case win32.WM_QUERYENDSESSION:
		d.engine.Shutdown()
		return 1
	case win32.WM_ENDSESSION:
		if wParam != 0 {
			d.engine.Shutdown()
		}
		return 0
	case win32.WM_APP_QUIT, win32.WM_CLOSE:
		win32.DestroyWindow(d.hwnd)
		return 0
	case win32.WM_DESTROY:
		win32.KillTimer(d.hwnd, timerScanID)
		win32.UnregisterHotKey(d.hwnd, hotkeyID)
		win32.UnregisterSessionNotification(d.hwnd)
		d.deleteTrayIcon()
		win32.PostQuitMessage(0)
		return 0
	}
	return win32.DefWindowProc(hwnd, msg, wParam, lParam)
}

func (d *Daemon) buildNID() win32.NOTIFYICONDATAW {
	st := d.engine.Status()
	icon := d.iconActive
	tip := fmt.Sprintf("Codex 覆盖层隐藏器 v%s [运行中]", version.Version)
	if !st.Enabled {
		icon = d.iconPaused
		tip = fmt.Sprintf("Codex 覆盖层隐藏器 v%s [已暂停]", version.Version)
	} else if st.ElevationRequired {
		icon = d.iconDegraded
		tip = fmt.Sprintf("Codex 覆盖层隐藏器 v%s [需要管理员权限]", version.Version)
	}
	if !st.HotkeyRegistered && st.HotkeyError != "" {
		tip += " (热键冲突)"
	}
	d.currentTip = tip

	nid := win32.NOTIFYICONDATAW{
		CbSize:           uint32(unsafe.Sizeof(win32.NOTIFYICONDATAW{})),
		HWnd:             d.hwnd,
		UID:              trayIconID,
		UFlags:           win32.NIF_MESSAGE | win32.NIF_ICON | win32.NIF_TIP,
		UCallbackMessage: win32.WM_APP_TRAYICON,
		HIcon:            icon,
	}
	win32.StringToUTF16Slice(nid.SzTip[:], tip)
	return nid
}

func (d *Daemon) addTrayIcon() {
	nid := d.buildNID()
	win32.ShellNotifyIcon(win32.NIM_ADD, &nid)
}

func (d *Daemon) updateTrayIcon() {
	nid := d.buildNID()
	if !win32.ShellNotifyIcon(win32.NIM_MODIFY, &nid) {
		win32.ShellNotifyIcon(win32.NIM_ADD, &nid)
	}
}

func (d *Daemon) deleteTrayIcon() {
	nid := win32.NOTIFYICONDATAW{
		CbSize: uint32(unsafe.Sizeof(win32.NOTIFYICONDATAW{})),
		HWnd:   d.hwnd,
		UID:    trayIconID,
	}
	win32.ShellNotifyIcon(win32.NIM_DELETE, &nid)
}

func (d *Daemon) showContextMenu() {
	st := d.engine.Status()
	hMenu := win32.CreatePopupMenu()
	if hMenu == 0 {
		return
	}
	defer win32.DestroyMenu(hMenu)

	toggleText := "暂停隐藏并恢复窗口"
	if !st.Enabled {
		toggleText = "开启覆盖层隐藏"
	}
	if st.Hotkey != "" {
		toggleText += fmt.Sprintf(" (%s)", st.Hotkey)
	}
	win32.AppendMenuString(hMenu, win32.MF_STRING, menuToggleID, toggleText)
	if st.ElevationRequired {
		win32.AppendMenuString(hMenu, win32.MF_GRAYED|win32.MF_DISABLED, 0, "提示: 检测到 uiAccess/高权限目标，需管理员运行")
	}
	if !st.HotkeyRegistered && st.HotkeyError != "" {
		win32.AppendMenuString(hMenu, win32.MF_GRAYED|win32.MF_DISABLED, 0, "提示: 热键注册失败/冲突")
	}
	win32.AppendMenuSeparator(hMenu)

	strategies := []struct {
		id    uintptr
		label string
		val   string
	}{
		{menuStratAutoID, "策略: auto (推荐)", string(version.StrategyAuto)},
		{menuStratSWPHideID, "策略: swp_hide (异步隐藏)", string(version.StrategySWPHide)},
		{menuStratAlphaID, "策略: alpha (仅纯 Layered)", string(version.StrategyAlpha)},
		{menuStratOffscreenID, "策略: offscreen (移出屏幕)", string(version.StrategyOffscreen)},
		{menuStratLegacyRgnID, "策略: legacy_rgn (旧版裁剪)", string(version.StrategyLegacyRgn)},
	}
	for _, s := range strategies {
		flg := win32.MF_STRING
		if st.Strategy == s.val {
			flg |= win32.MF_CHECKED
		}
		win32.AppendMenuString(hMenu, flg, s.id, s.label)
	}
	win32.AppendMenuSeparator(hMenu)
	win32.AppendMenuString(hMenu, win32.MF_STRING, menuRestoreID, "立即恢复全部窗口")
	win32.AppendMenuString(hMenu, win32.MF_STRING, menuDiagnoseID, "导出诊断快照")
	autoFlg := win32.MF_STRING
	if config.IsAutostartEnabled() {
		autoFlg |= win32.MF_CHECKED
	}
	win32.AppendMenuString(hMenu, autoFlg, menuAutostartID, "开机自启动 (HKCU Run)")
	win32.AppendMenuString(hMenu, win32.MF_STRING, menuOpenLogsID, "打开日志目录")
	win32.AppendMenuSeparator(hMenu)
	win32.AppendMenuString(hMenu, win32.MF_STRING, menuQuitID, "退出并恢复")

	cmd := win32.TrackPopupMenuAtCursor(d.hwnd, hMenu)
	switch cmd {
	case menuToggleID:
		d.engine.Toggle()
	case menuStratAutoID:
		_, _ = d.engine.SetStrategy(version.StrategyAuto)
	case menuStratSWPHideID:
		_, _ = d.engine.SetStrategy(version.StrategySWPHide)
	case menuStratAlphaID:
		_, _ = d.engine.SetStrategy(version.StrategyAlpha)
	case menuStratOffscreenID:
		_, _ = d.engine.SetStrategy(version.StrategyOffscreen)
	case menuStratLegacyRgnID:
		_, _ = d.engine.SetStrategy(version.StrategyLegacyRgn)
	case menuRestoreID:
		_, _ = d.engine.RestoreNow()
	case menuDiagnoseID:
		diag := d.engine.Diagnose()
		diagPath := filepath.Join(d.paths.Dir, "diagnose-latest.json")
		_ = config.AtomicWriteJSON(diagPath, diag)
		_ = win32.ShellOpen(diagPath)
	case menuAutostartID:
		exe, _ := os.Executable()
		next := !config.IsAutostartEnabled()
		if err := config.SetAutostart(exe, next); err != nil {
			d.logger.Warn("set autostart failed: %v", err)
		} else {
			d.engine.SetAutostartState(next)
		}
	case menuOpenLogsID:
		_ = os.MkdirAll(d.logger.Dir(), 0o700)
		_ = win32.ShellOpen(d.logger.Dir())
	case menuQuitID:
		win32.PostMessage(d.hwnd, win32.WM_APP_QUIT, 0, 0)
	}
	d.updateTrayIcon()
}

func (d *Daemon) cleanup() {
	win32.SetWinEventHandler(nil)
	for _, h := range d.hooks {
		win32.UnhookWinEvent(h)
	}
	d.hooks = nil
	if d.stopCh != nil {
		select {
		case <-d.stopCh:
		default:
			close(d.stopCh)
		}
	}
	d.eventDone.Wait()
	if d.server != nil {
		d.server.Close()
		d.server = nil
	}
	d.engine.Shutdown()
	win32.KillTimer(d.hwnd, timerScanID)
	win32.UnregisterHotKey(d.hwnd, hotkeyID)
	win32.UnregisterSessionNotification(d.hwnd)
	d.deleteTrayIcon()
	win32.DestroyIcon(d.iconActive)
	win32.DestroyIcon(d.iconPaused)
	win32.DestroyIcon(d.iconDegraded)
	win32.UnregisterHWNDHandler(d.hwnd)
}
