//go:build windows

package core

import (
	"fmt"
	"runtime"
	"testing"
	"time"

	"github.com/UnALDH/codex-overlay-hider/windows/internal/config"
	"github.com/UnALDH/codex-overlay-hider/windows/internal/ledger"
	"github.com/UnALDH/codex-overlay-hider/windows/internal/version"
	"github.com/UnALDH/codex-overlay-hider/windows/internal/win32"
)

// pumpMessages 处理当前线程短暂的 Win32 消息队列，确保 WS_PAINT 与异步 SWP 生效。
func pumpMessages(duration time.Duration) {
	deadline := time.Now().Add(duration)
	var msg win32.MSG
	for time.Now().Before(deadline) {
		for win32.PeekMessageRemove(&msg) {
			win32.TranslateAndDispatch(&msg)
		}
		time.Sleep(5 * time.Millisecond)
	}
	win32.DwmFlush()
}

func countBrightBlue(pixels []uint32) int {
	cnt := 0
	for _, px := range pixels {
		b := int(px & 0xFF)
		g := int((px >> 8) & 0xFF)
		r := int((px >> 16) & 0xFF)
		if b >= 200 && r <= 40 && g >= 60 && g <= 180 {
			cnt++
		}
	}
	return cnt
}

func createTestOverlayWindow(t *testing.T, className string, exStyle uint32, x, y, w, h int32) uintptr {
	t.Helper()
	if err := win32.RegisterWindowClass(className, win32.CS_HREDRAW|win32.CS_VREDRAW, 0); err != nil {
		t.Fatalf("RegisterWindowClass failed: %v", err)
	}
	hwnd, err := win32.CreateWindowEx(exStyle, className, "CodexSyntheticOverlay", win32.WS_POPUP, x, y, w, h, 0)
	if err != nil {
		t.Fatalf("CreateWindowEx failed: %v", err)
	}
	// 纯亮蓝 RGB(0, 120, 255) -> COLORREF BGR = 0x00FF7800。
	const brightBlueBGR = 0x00FF7800
	win32.RegisterHWNDHandler(hwnd, func(h uintptr, msg uint32, wParam, lParam uintptr) uintptr {
		if msg == win32.WM_PAINT {
			win32.BeginPaintSolid(h, brightBlueBGR)
			return 0
		}
		return win32.DefWindowProc(h, msg, wParam, lParam)
	})
	return hwnd
}

func TestIntegrationPureLayeredPixelHideAndRestore(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	cls := fmt.Sprintf("CodexOverlayTestLayered_%d", time.Now().UnixNano())
	const x, y, w, h = 120, 120, 160, 120
	hwnd := createTestOverlayWindow(t, cls, win32.WS_EX_TOPMOST|win32.WS_EX_TOOLWINDOW|win32.WS_EX_LAYERED|win32.WS_EX_NOACTIVATE, x, y, w, h)
	defer win32.DestroyWindow(hwnd)

	ok, code := win32.SetLayeredWindowAttributes(hwnd, 0, 255, win32.LWA_ALPHA)
	if !ok {
		t.Fatalf("SetLayeredWindowAttributes failed code=%d", code)
	}
	win32.ShowWindow(hwnd, win32.SW_SHOWNOACTIVATE)
	win32.UpdateWindow(hwnd)
	pumpMessages(120 * time.Millisecond)

	if !win32.IsWindowVisible(hwnd) {
		t.Fatalf("expected synthetic layered window visible before hide")
	}

	// 采集隐藏前屏幕像素与 PrintWindow。
	beforePixels, err := win32.CaptureScreenRectRGB(x+20, y+20, 80, 80)
	if err != nil {
		t.Fatalf("CaptureScreenRectRGB before failed: %v", err)
	}
	beforeBlue := countBrightBlue(beforePixels)
	pwBefore, pwOK := win32.CapturePrintWindowRGB(hwnd, w, h)
	pwBlue := 0
	if pwOK {
		pwBlue = countBrightBlue(pwBefore)
	}
	t.Logf("Layered before hide: BitBlt blue=%d/6400, PrintWindow ok=%v blue=%d", beforeBlue, pwOK, pwBlue)
	if beforeBlue < 4000 {
		t.Fatalf("synthetic blue overlay not visible on screen BitBlt (blue=%d)", beforeBlue)
	}

	backend := NewWin32Backend()
	snap, ok := backend.InspectWindow(uint64(hwnd))
	if !ok {
		t.Fatalf("InspectWindow failed")
	}
	outcome := backend.HideWindow(snap, version.StrategyAuto)
	if !outcome.Applied || outcome.Method != "alpha" {
		t.Fatalf("expected auto strategy to pick alpha for pure layered window, got %+v", outcome)
	}
	pumpMessages(120 * time.Millisecond)

	// 验证 alpha 隐藏后 IsWindowVisible 仍保持 true（无扰动），且透明度=0、屏幕蓝色像素=0。
	if !win32.IsWindowVisible(hwnd) {
		t.Fatalf("expected alpha hide to preserve IsWindowVisible=true")
	}
	_, alphaAfter, _, okAttr := win32.GetLayeredWindowAttributes(hwnd)
	if !okAttr || alphaAfter != 0 {
		t.Fatalf("expected alpha=0 after hide, ok=%v alpha=%d", okAttr, alphaAfter)
	}
	afterPixels, err := win32.CaptureScreenRectRGB(x+20, y+20, 80, 80)
	if err != nil {
		t.Fatalf("CaptureScreenRectRGB after hide failed: %v", err)
	}
	afterBlue := countBrightBlue(afterPixels)
	t.Logf("Layered after hide: BitBlt blue=%d/6400 alpha=%d", afterBlue, alphaAfter)
	if afterBlue != 0 {
		t.Fatalf("expected 0 bright blue pixels after alpha hide, got %d", afterBlue)
	}

	// 无损恢复并复测像素。
	entry := ledger.Entry{
		HWND:          uint64(hwnd),
		PID:           snap.PID,
		ProcStartTime: snap.ProcStartTime,
		ClassName:     snap.ClassName,
		OrigVisible:   snap.Visible,
		OrigExStyle:   snap.ExStyle,
		OrigAlpha:     outcome.SavedAlpha,
		OrigColorKey:  outcome.SavedColorKey,
		OrigLayerFlag: outcome.SavedLayerFlg,
		HadAlpha:      outcome.HadAlpha,
		OrigRect:      snap.Rect,
		Method:        outcome.Method,
	}
	if err := backend.RestoreWindow(entry); err != nil {
		t.Fatalf("RestoreWindow failed: %v", err)
	}
	pumpMessages(120 * time.Millisecond)

	restoredPixels, err := win32.CaptureScreenRectRGB(x+20, y+20, 80, 80)
	if err != nil {
		t.Fatalf("CaptureScreenRectRGB after restore failed: %v", err)
	}
	restoredBlue := countBrightBlue(restoredPixels)
	_, alphaRestored, _, _ := win32.GetLayeredWindowAttributes(hwnd)
	t.Logf("Layered after restore: BitBlt blue=%d/6400 alpha=%d", restoredBlue, alphaRestored)
	if alphaRestored != 255 || restoredBlue < 4000 {
		t.Fatalf("restore verification failed: alpha=%d blue=%d", alphaRestored, restoredBlue)
	}
}

func TestIntegrationNoRedirectionBitmapUsesSWPHideWithoutLayered(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	cls := fmt.Sprintf("CodexOverlayTestNoRedir_%d", time.Now().UnixNano())
	exStyle := win32.WS_EX_TOPMOST | win32.WS_EX_TOOLWINDOW | win32.WS_EX_NOREDIRECTIONBITMAP | win32.WS_EX_NOACTIVATE
	hwnd := createTestOverlayWindow(t, cls, exStyle, 180, 180, 120, 120)
	defer win32.DestroyWindow(hwnd)

	win32.ShowWindow(hwnd, win32.SW_SHOWNOACTIVATE)
	pumpMessages(80 * time.Millisecond)

	origExStyle := win32.GetWindowLongPtr(hwnd, win32.GWL_EXSTYLE)
	if origExStyle&win32.WS_EX_NOREDIRECTIONBITMAP == 0 {
		t.Fatalf("window missing WS_EX_NOREDIRECTIONBITMAP (exStyle=0x%x)", origExStyle)
	}
	if origExStyle&win32.WS_EX_LAYERED != 0 {
		t.Fatalf("window unexpectedly has WS_EX_LAYERED (exStyle=0x%x)", origExStyle)
	}
	if !win32.IsWindowVisible(hwnd) {
		t.Fatalf("expected NOREDIRECTIONBITMAP window initially visible")
	}

	backend := NewWin32Backend()
	snap, ok := backend.InspectWindow(uint64(hwnd))
	if !ok {
		t.Fatalf("InspectWindow failed")
	}

	// auto 策略必须选择 swp_hide 且绝不附加 WS_EX_LAYERED。
	outcome := backend.HideWindow(snap, version.StrategyAuto)
	pumpMessages(80 * time.Millisecond)
	if !outcome.Applied || outcome.Method != "swp_hide" {
		t.Fatalf("expected swp_hide for NOREDIRECTIONBITMAP, got %+v", outcome)
	}
	afterHideStyle := win32.GetWindowLongPtr(hwnd, win32.GWL_EXSTYLE)
	if afterHideStyle&win32.WS_EX_LAYERED != 0 {
		t.Fatalf("FORBIDDEN: HideWindow added WS_EX_LAYERED to NOREDIRECTIONBITMAP window (0x%x)", afterHideStyle)
	}
	if win32.IsWindowVisible(hwnd) {
		t.Fatalf("expected IsWindowVisible=false after SWP_HIDEWINDOW")
	}

	// 恢复并核验原 WS_VISIBLE 与 ExStyle 逐位一致。
	entry := ledger.Entry{
		HWND:          uint64(hwnd),
		PID:           snap.PID,
		ProcStartTime: snap.ProcStartTime,
		ClassName:     snap.ClassName,
		OrigVisible:   snap.Visible,
		OrigExStyle:   origExStyle,
		OrigRect:      snap.Rect,
		Method:        outcome.Method,
	}
	if err := backend.RestoreWindow(entry); err != nil {
		t.Fatalf("RestoreWindow failed: %v", err)
	}
	pumpMessages(80 * time.Millisecond)
	if !win32.IsWindowVisible(hwnd) {
		t.Fatalf("expected window visible again after restore")
	}
	afterRestoreStyle := win32.GetWindowLongPtr(hwnd, win32.GWL_EXSTYLE)
	if afterRestoreStyle != origExStyle {
		t.Fatalf("ExStyle mutated after restore: got=0x%x want=0x%x", afterRestoreStyle, origExStyle)
	}
}

// externalSimBackend 仅将 SelfPID 报告为 0，用于在同一测试进程内模拟外部目标窗口行为。
type externalSimBackend struct {
	*Win32Backend
}

func (b externalSimBackend) SelfPID() uint32 { return 0 }

func TestIntegrationPingPongAdversarialWindow(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	cls := fmt.Sprintf("CodexOverlayTestPingPong_%d", time.Now().UnixNano())
	hwnd := createTestOverlayWindow(t, cls, win32.WS_EX_TOOLWINDOW|win32.WS_EX_NOACTIVATE|win32.WS_EX_NOREDIRECTIONBITMAP, 200, 200, 100, 100)
	defer win32.DestroyWindow(hwnd)
	win32.ShowWindow(hwnd, win32.SW_SHOWNOACTIVATE)
	pumpMessages(40 * time.Millisecond)

	realBackend := NewWin32Backend()
	backend := externalSimBackend{realBackend}
	snap, ok := backend.InspectWindow(uint64(hwnd))
	if !ok {
		t.Fatalf("InspectWindow failed")
	}

	paths := config.PathsFromDir(t.TempDir())
	rules := config.Rules{
		TargetProcesses: []string{snap.ExeName},
	}
	store, _ := ledger.Load(paths.LedgerFile)
	eng := NewEngine(backend, paths, config.DefaultConfig(), rules, store, nil)

	start := time.Now()
	// 连续模拟对抗窗口强制重显 15 次。
	for range 15 {
		win32.SetWindowPos(hwnd, 0, 0, 0, 0, 0, win32.SWP_SHOW_SAFE)
		pumpMessages(10 * time.Millisecond)
		eng.HandleWinEvent(win32.EVENT_OBJECT_SHOW, uint64(hwnd))
		pumpMessages(10 * time.Millisecond)
	}
	elapsed := time.Since(start)
	// 检查引擎为该窗口写入了退避截止时间且无卡死。
	eng.mu.Lock()
	tr := eng.tracks[uint64(hwnd)]
	var suppressed int
	var hasBackoff bool
	if tr != nil {
		suppressed = tr.suppressedCount
		hasBackoff = !tr.backoffUntil.IsZero()
	}
	eng.mu.Unlock()
	t.Logf("Ping-pong test: elapsed=%s suppressed=%d hasBackoff=%v", elapsed, suppressed, hasBackoff)
	if !hasBackoff {
		t.Fatalf("expected adversarial reshows to activate ping-pong backoff (suppressed=%d)", suppressed)
	}
	if suppressed >= 15 {
		t.Fatalf("expected backoff to cap suppressions below 15, got %d", suppressed)
	}
	// 测试结束恢复可见。
	_ = store.RestoreAll(backend)
}

func TestIntegrationRestoreFromLedgerTupleValidation(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	cls := fmt.Sprintf("CodexOverlayTestLedger_%d", time.Now().UnixNano())
	hwnd := createTestOverlayWindow(t, cls, win32.WS_EX_TOOLWINDOW|win32.WS_EX_NOACTIVATE|win32.WS_EX_NOREDIRECTIONBITMAP, 220, 220, 100, 100)
	defer win32.DestroyWindow(hwnd)
	win32.ShowWindow(hwnd, win32.SW_SHOWNOACTIVATE)
	pumpMessages(40 * time.Millisecond)

	backend := NewWin32Backend()
	snap, ok := backend.InspectWindow(uint64(hwnd))
	if !ok {
		t.Fatalf("InspectWindow failed")
	}

	// 1. 篡改 proc_start_time -> 绝不误动已隐藏的窗口。
	win32.SetWindowPos(hwnd, 0, 0, 0, 0, 0, win32.SWP_HIDE_SAFE)
	pumpMessages(40 * time.Millisecond)
	storeBadStart, _ := ledger.Load(config.PathsFromDir(t.TempDir()).LedgerFile)
	_ = storeBadStart.Record(ledger.Entry{
		HWND:          uint64(hwnd),
		PID:           snap.PID,
		ProcStartTime: snap.ProcStartTime + 1, // 篡改！
		ClassName:     snap.ClassName,
		OrigVisible:   true,
		Method:        "swp_hide",
	})
	sumBadStart := storeBadStart.RestoreAll(backend)
	pumpMessages(40 * time.Millisecond)
	if sumBadStart.Restored != 0 || sumBadStart.Skipped != 1 {
		t.Fatalf("expected mismatched proc_start_time to be skipped, got %+v", sumBadStart)
	}
	if win32.IsWindowVisible(hwnd) {
		t.Fatalf("FORBIDDEN: mismatched proc_start_time erroneously restored window visibility")
	}

	// 2. 篡改 class_name -> 绝不误动已隐藏的窗口。
	storeBadCls, _ := ledger.Load(config.PathsFromDir(t.TempDir()).LedgerFile)
	_ = storeBadCls.Record(ledger.Entry{
		HWND:          uint64(hwnd),
		PID:           snap.PID,
		ProcStartTime: snap.ProcStartTime,
		ClassName:     "TotallyDifferentClass",
		OrigVisible:   true,
		Method:        "swp_hide",
	})
	sumBadCls := storeBadCls.RestoreAll(backend)
	pumpMessages(40 * time.Millisecond)
	if sumBadCls.Restored != 0 || sumBadCls.Skipped != 1 {
		t.Fatalf("expected mismatched class_name to be skipped, got %+v", sumBadCls)
	}
	if win32.IsWindowVisible(hwnd) {
		t.Fatalf("FORBIDDEN: mismatched class_name erroneously restored window visibility")
	}

	// 3. 精确匹配四元组 -> 无损恢复可见。
	storeGood, _ := ledger.Load(config.PathsFromDir(t.TempDir()).LedgerFile)
	_ = storeGood.Record(ledger.Entry{
		HWND:          uint64(hwnd),
		PID:           snap.PID,
		ProcStartTime: snap.ProcStartTime,
		ClassName:     snap.ClassName,
		OrigVisible:   true,
		Method:        "swp_hide",
	})
	sumGood := storeGood.RestoreAll(backend)
	pumpMessages(60 * time.Millisecond)
	if sumGood.Restored != 1 || sumGood.Skipped != 0 {
		t.Fatalf("expected exact tuple restore success, got %+v", sumGood)
	}
	if !win32.IsWindowVisible(hwnd) {
		t.Fatalf("expected window visible after exact tuple RestoreAll")
	}
}
