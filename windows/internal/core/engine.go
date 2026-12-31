package core

import (
	"fmt"
	"runtime"
	"slices"
	"sync"
	"time"

	"github.com/UnALDH/codex-overlay-hider/windows/internal/config"
	"github.com/UnALDH/codex-overlay-hider/windows/internal/ledger"
	"github.com/UnALDH/codex-overlay-hider/windows/internal/logging"
	"github.com/UnALDH/codex-overlay-hider/windows/internal/matcher"
	"github.com/UnALDH/codex-overlay-hider/windows/internal/version"
	"github.com/UnALDH/codex-overlay-hider/windows/internal/win32"
)

const (
	pingPongWindow     = 2 * time.Second
	pingPongThreshold  = 5
	pingPongCalmPeriod = 5 * time.Second
	maxBackoff         = 2 * time.Second
)

var backoffSteps = []time.Duration{
	100 * time.Millisecond,
	250 * time.Millisecond,
	500 * time.Millisecond,
	1000 * time.Millisecond,
	2000 * time.Millisecond,
}

type windowTrack struct {
	hwnd            uint64
	pid             uint32
	procStartTime   uint64
	className       string
	lastEvents      []time.Time
	backoffLevel    int
	backoffUntil    time.Time
	lastSuppressed  time.Time
	suppressedCount int
	lastErrCode     uint32
	hideMethod      string
	hidden          bool
}

// Engine 是隐藏器的单一真源状态机与核心调度器。
type Engine struct {
	mu      sync.Mutex
	backend WindowBackend
	paths   config.Paths
	cfg     config.Config
	rules   config.Rules
	matcher *matcher.Matcher
	ledger  *ledger.Store
	logger  *logging.Logger
	nowFunc func() time.Time

	state            version.EngineState
	degradedReason   string
	elevationReq     bool
	hotkeyRegistered bool
	hotkeyError      string
	hookErrors       []string
	lastRestore      *ledger.RestoreSummary

	tracks          map[uint64]*windowTrack
	lastTargets     []version.TargetInfo
	lastUIAccess    []version.UIAccessTarget
	onStateChanged  func()
}

// NewEngine 构建核心状态机引擎。
func NewEngine(
	backend WindowBackend,
	paths config.Paths,
	cfg config.Config,
	rules config.Rules,
	store *ledger.Store,
	logger *logging.Logger,
) *Engine {
	return &Engine{
		backend: backend,
		paths:   paths,
		cfg:     cfg,
		rules:   rules,
		matcher: matcher.New(rules),
		ledger:  store,
		logger:  logger,
		nowFunc: time.Now,
		state:   initEngineState(cfg.Enabled),
		tracks:  make(map[uint64]*windowTrack),
	}
}

func initEngineState(enabled bool) version.EngineState {
	if enabled {
		return version.StateIdle
	}
	return version.StatePaused
}

// SetNowFunc 允许测试注入可控时钟验证乒乓退避逻辑。
func (e *Engine) SetNowFunc(fn func() time.Time) {
	e.mu.Lock()
	e.nowFunc = fn
	e.mu.Unlock()
}

// SetOnStateChanged 设置状态变更回调（供托盘刷新图标与 tooltip）。
func (e *Engine) SetOnStateChanged(fn func()) {
	e.mu.Lock()
	e.onStateChanged = fn
	e.mu.Unlock()
}

// SetHotkeyStatus 更新全局热键注册状态。
func (e *Engine) SetHotkeyStatus(registered bool, errMsg string) {
	e.mu.Lock()
	e.hotkeyRegistered = registered
	e.hotkeyError = errMsg
	e.mu.Unlock()
}

// AddHookError 记录 WinEventHook 安装失败告警，避免静默漏抓。
func (e *Engine) AddHookError(msg string) {
	e.mu.Lock()
	if !slices.Contains(e.hookErrors, msg) {
		e.hookErrors = append(e.hookErrors, msg)
	}
	e.mu.Unlock()
	if e.logger != nil {
		e.logger.Warn("WinEventHook: %s", msg)
	}
}

// Start 执行启动时账本对账恢复（处理上次强杀/崩溃残留），然后执行首轮扫描。
func (e *Engine) Start() ledger.RestoreSummary {
	e.mu.Lock()
	prevState := e.state
	e.state = version.StateRecovering
	e.mu.Unlock()

	sum := e.ledger.RestoreAll(e.backend)
	e.mu.Lock()
	e.lastRestore = &sum
	e.state = prevState
	e.mu.Unlock()

	if sum.Total > 0 && e.logger != nil {
		e.logger.Info("startup ledger reconcile: total=%d restored=%d skipped=%d errors=%d",
			sum.Total, sum.Restored, sum.Skipped, len(sum.Errors))
	}
	e.ScanNow()
	return sum
}

// ScanNow 枚举顶层窗口，完成匹配、UIPI 检测、抑制与状态机流转。
func (e *Engine) ScanNow() version.StatusResponse {
	snaps := e.backend.EnumWindows()
	return e.processSnapshots(snaps)
}

// ScanReadOnly 执行严格零副作用的只读扫描：
// 绝不调用 HideWindow，不写/删 ledger.json，不修改 e.tracks/e.state/e.lastTargets 等共享状态，也不触发回调通知。
func (e *Engine) ScanReadOnly() version.StatusResponse {
	snaps := e.backend.EnumWindows()
	vscreen := e.backend.VirtualScreenRect()

	e.mu.Lock()
	defer e.mu.Unlock()

	now := e.nowFunc()
	m := e.matcher
	selfPID := e.backend.SelfPID()
	selfIL := e.backend.SelfIntegrityRID()
	selfUIA := e.backend.SelfUIAccess()

	targets := make([]version.TargetInfo, 0)
	uiAccessList := make([]version.UIAccessTarget, 0)
	hiddenCount := 0
	anyDegraded := e.elevationReq
	degradedReason := e.degradedReason

	for _, snap := range snaps {
		ledgerEntry, hasLedger := e.ledger.Get(snap.HWND)
		alreadyHidden := hasLedger && ledgerEntry.IdentityMatches(snap.HWND, snap.PID, snap.ProcStartTime, snap.ClassName)

		dec := m.Match(matcher.WindowCandidate{
			HWND:                snap.HWND,
			PID:                 snap.PID,
			SelfPID:             selfPID,
			ExePath:             snap.ExePath,
			ExeName:             snap.ExeName,
			ClassName:           snap.ClassName,
			Title:               snap.Title,
			Visible:             snap.Visible,
			Cloaked:             snap.Cloaked,
			ExStyle:             snap.ExStyle,
			Rect:                snap.Rect,
			IsAlreadyHiddenByUs: alreadyHidden,
		})
		if !dec.Matched {
			continue
		}

		if uiRiskReason := checkUIPIRisk(snap, selfIL, selfUIA); uiRiskReason != "" {
			uiAccessList = append(uiAccessList, version.UIAccessTarget{
				HWND:           snap.HWND,
				PID:            snap.PID,
				ExeName:        snap.ExeName,
				IntegrityLevel: snap.IntegrityName,
				UIAccess:       snap.UIAccess,
				Reason:         uiRiskReason,
			})
		}

		isHidden := alreadyHidden && !needsRehide(snap, ledgerEntry, vscreen)
		hideMethod := ""
		if alreadyHidden {
			hideMethod = ledgerEntry.Method
		}
		var suppressedCount int
		var lastErr uint32
		var backoffStr string
		if tr := e.tracks[snap.HWND]; tr != nil && tr.pid == snap.PID && tr.procStartTime == snap.ProcStartTime && tr.className == snap.ClassName {
			suppressedCount = tr.suppressedCount
			lastErr = tr.lastErrCode
			if hideMethod == "" {
				hideMethod = tr.hideMethod
			}
			if now.Before(tr.backoffUntil) {
				backoffStr = tr.backoffUntil.UTC().Format(time.RFC3339Nano)
			}
		}
		if isHidden {
			hiddenCount++
		}
		targets = append(targets, version.TargetInfo{
			HWND:                snap.HWND,
			PID:                 snap.PID,
			ExeName:             snap.ExeName,
			Path:                logging.Redact(snap.ExePath),
			ClassName:           snap.ClassName,
			Title:               snap.Title,
			Rect:                snap.Rect,
			Visible:             snap.Visible,
			Cloaked:             snap.Cloaked,
			ExStyle:             snap.ExStyle,
			IsLayered:           snap.IsLayered,
			NoRedirectionBitmap: snap.NoRedirBitmap,
			UIAccess:            snap.UIAccess,
			IntegrityLevel:      snap.IntegrityName,
			Hidden:              isHidden,
			HideMethod:          hideMethod,
			LastError:           lastErr,
			SuppressedCount:     suppressedCount,
			BackoffUntil:        backoffStr,
		})
	}

	return version.StatusResponse{
		OK:                true,
		Running:           true,
		Enabled:           e.cfg.Enabled,
		State:             string(e.state),
		Strategy:          string(e.cfg.Strategy),
		DegradedReason:    degradedReason,
		ElevationRequired: anyDegraded,
		Hotkey:            e.cfg.Hotkey,
		HotkeyRegistered:  e.hotkeyRegistered,
		HotkeyError:       e.hotkeyError,
		HiddenCount:       hiddenCount,
		Targets:           targets,
		UIAccessTargets:   uiAccessList,
		PID:               int(selfPID),
		Version:           version.Version,
		Autostart:         config.IsAutostartEnabled(),
		HookErrors:        slices.Clone(e.hookErrors),
	}
}

// HandleWinEvent 处理单个来自 WinEventHook 的顶层窗口事件（已过滤 OBJID_WINDOW && CHILDID_SELF）。
func (e *Engine) HandleWinEvent(event uint32, hwnd uint64) {
	if event == win32.EVENT_OBJECT_DESTROY {
		e.mu.Lock()
		tr := e.tracks[hwnd]
		if tr != nil {
			delete(e.tracks, hwnd)
		}
		e.mu.Unlock()
		if tr != nil {
			// 仅当窗口确实已销毁（!IsWindow）或四元组精确匹配时移除账本，
			// 若窗口仍存在但无权读取身份，绝不误删记录。
			if !e.backend.IsWindow(hwnd) {
				_ = e.ledger.Delete(hwnd)
			} else if pid, startTime, cls, ok := e.backend.GetWindowIdentity(hwnd); ok {
				_ = e.ledger.DeleteIfIdentityMatches(hwnd, pid, startTime, cls)
			}
		}
		return
	}

	snap, ok := e.backend.InspectWindow(hwnd)
	if !ok {
		return
	}
	e.mu.Lock()
	enabled := e.cfg.Enabled
	state := e.state
	strategy := e.cfg.Strategy
	m := e.matcher
	e.mu.Unlock()
	if !enabled || state == version.StateShuttingDown || state == version.StateRecovering {
		return
	}
	_, alreadyHidden := e.ledger.Get(snap.HWND)
	dec := m.Match(matcher.WindowCandidate{
		HWND:                snap.HWND,
		PID:                 snap.PID,
		SelfPID:             e.backend.SelfPID(),
		ExePath:             snap.ExePath,
		ExeName:             snap.ExeName,
		ClassName:           snap.ClassName,
		Title:               snap.Title,
		Visible:             snap.Visible,
		Cloaked:             snap.Cloaked,
		ExStyle:             snap.ExStyle,
		Rect:                snap.Rect,
		IsAlreadyHiddenByUs: alreadyHidden,
	})
	if !dec.Matched {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	// 加锁后二次校验状态，消除放锁检测期间的暂停/退出 TOCTOU 竞态。
	if !e.cfg.Enabled || e.state == version.StateShuttingDown || e.state == version.StateRecovering {
		return
	}
	uiRisk := checkUIPIRisk(snap, e.backend.SelfIntegrityRID(), e.backend.SelfUIAccess()) != ""
	e.applyTargetLocked(snap, strategy, e.nowFunc(), uiRisk, e.backend.VirtualScreenRect())
	e.notifyLocked()
}

func (e *Engine) processSnapshots(snaps []WinSnapshot) version.StatusResponse {
	vscreen := e.backend.VirtualScreenRect()
	e.mu.Lock()
	defer e.mu.Unlock()

	if e.state == version.StateShuttingDown || e.state == version.StateRecovering {
		return e.buildStatusLocked()
	}

	now := e.nowFunc()
	enabled := e.cfg.Enabled
	strategy := e.cfg.Strategy
	m := e.matcher
	selfPID := e.backend.SelfPID()
	selfIL := e.backend.SelfIntegrityRID()
	selfUIA := e.backend.SelfUIAccess()

	seen := make(map[uint64]struct{})
	targets := make([]version.TargetInfo, 0)
	uiAccessList := make([]version.UIAccessTarget, 0)
	anyDegraded := false
	degradedReason := ""

	for _, snap := range snaps {
		ledgerEntry, hasLedger := e.ledger.Get(snap.HWND)
		alreadyHidden := hasLedger && ledgerEntry.IdentityMatches(snap.HWND, snap.PID, snap.ProcStartTime, snap.ClassName)

		dec := m.Match(matcher.WindowCandidate{
			HWND:                snap.HWND,
			PID:                 snap.PID,
			SelfPID:             selfPID,
			ExePath:             snap.ExePath,
			ExeName:             snap.ExeName,
			ClassName:           snap.ClassName,
			Title:               snap.Title,
			Visible:             snap.Visible,
			Cloaked:             snap.Cloaked,
			ExStyle:             snap.ExStyle,
			Rect:                snap.Rect,
			IsAlreadyHiddenByUs: alreadyHidden,
		})
		if !dec.Matched {
			continue
		}
		seen[snap.HWND] = struct{}{}

		// 预判 UIPI / uiAccess 风险（含令牌不可读场景）。
		uiRiskReason := checkUIPIRisk(snap, selfIL, selfUIA)
		if uiRiskReason != "" {
			uiAccessList = append(uiAccessList, version.UIAccessTarget{
				HWND:           snap.HWND,
				PID:            snap.PID,
				ExeName:        snap.ExeName,
				IntegrityLevel: snap.IntegrityName,
				UIAccess:       snap.UIAccess,
				Reason:         uiRiskReason,
			})
		}

		tr := e.ensureTrackLocked(snap)
		if enabled {
			errCode, blocked := e.applyTargetLocked(snap, strategy, now, uiRiskReason != "", vscreen)
			if blocked && errCode == win32.ERROR_ACCESS_DENIED {
				anyDegraded = true
				degradedReason = "elevation_required"
				if !hasUIAccessRecord(uiAccessList, snap.HWND) {
					uiAccessList = append(uiAccessList, version.UIAccessTarget{
						HWND:           snap.HWND,
						PID:            snap.PID,
						ExeName:        snap.ExeName,
						IntegrityLevel: snap.IntegrityName,
						UIAccess:       snap.UIAccess,
						Reason:         "ERROR_ACCESS_DENIED",
					})
				}
			}
		} else {
			tr.hidden = alreadyHidden && !needsRehide(snap, ledgerEntry, vscreen)
			if alreadyHidden {
				tr.hideMethod = ledgerEntry.Method
			}
		}

		// 如果存在 uiAccess/高完整性/令牌不可读受阻目标且仍未被证实隐藏，显式标出需要提权。
		if hasUIAccessRecord(uiAccessList, snap.HWND) && !tr.hidden && enabled {
			anyDegraded = true
			degradedReason = "elevation_required"
		}

		backoffStr := ""
		if now.Before(tr.backoffUntil) {
			backoffStr = tr.backoffUntil.UTC().Format(time.RFC3339Nano)
		}
		targets = append(targets, version.TargetInfo{
			HWND:                snap.HWND,
			PID:                 snap.PID,
			ExeName:             snap.ExeName,
			Path:                logging.Redact(snap.ExePath),
			ClassName:           snap.ClassName,
			Title:               snap.Title,
			Rect:                snap.Rect,
			Visible:             snap.Visible,
			Cloaked:             snap.Cloaked,
			ExStyle:             snap.ExStyle,
			IsLayered:           snap.IsLayered,
			NoRedirectionBitmap: snap.NoRedirBitmap,
			UIAccess:            snap.UIAccess,
			IntegrityLevel:      snap.IntegrityName,
			Hidden:              tr.hidden,
			HideMethod:          tr.hideMethod,
			LastError:           tr.lastErrCode,
			SuppressedCount:     tr.suppressedCount,
			BackoffUntil:        backoffStr,
		})
	}

	// 清理已消失的 track 与失效账本。
	for hwnd := range e.tracks {
		if _, ok := seen[hwnd]; !ok {
			if !e.backend.IsWindow(hwnd) {
				delete(e.tracks, hwnd)
				_ = e.ledger.Delete(hwnd)
			}
		}
	}

	e.lastTargets = targets
	e.lastUIAccess = uiAccessList
	e.elevationReq = anyDegraded
	e.degradedReason = degradedReason

	if !enabled {
		e.state = version.StatePaused
	} else if anyDegraded {
		e.state = version.StateDegraded
	} else if strategy == version.StrategyLegacyRgn || strategy == version.StrategyOffscreen {
		if len(targets) > 0 {
			e.state = version.StateAggressive
		} else {
			e.state = version.StateIdle
		}
	} else if len(targets) > 0 {
		e.state = version.StateWatchingActive
	} else {
		e.state = version.StateIdle
	}

	e.notifyLocked()
	return e.buildStatusLocked()
}

func checkUIPIRisk(snap WinSnapshot, selfIL uint32, selfUIA bool) string {
	if !snap.TokenReadable && selfIL > 0 && selfIL < win32.SECURITY_MANDATORY_HIGH_RID {
		return "target_token_unreadable_requires_elevation"
	}
	if snap.UIAccess && !selfUIA && selfIL < win32.SECURITY_MANDATORY_HIGH_RID {
		return "target_ui_access_requires_elevation"
	}
	if snap.IntegrityRID > 0 && selfIL > 0 && snap.IntegrityRID > selfIL {
		return fmt.Sprintf("target_il_%s_gt_self", snap.IntegrityName)
	}
	return ""
}

func hasUIAccessRecord(list []version.UIAccessTarget, hwnd uint64) bool {
	for _, it := range list {
		if it.HWND == hwnd {
			return true
		}
	}
	return false
}

func (e *Engine) ensureTrackLocked(snap WinSnapshot) *windowTrack {
	tr, ok := e.tracks[snap.HWND]
	if ok && tr.pid == snap.PID && tr.procStartTime == snap.ProcStartTime && tr.className == snap.ClassName {
		return tr
	}
	tr = &windowTrack{
		hwnd:          snap.HWND,
		pid:           snap.PID,
		procStartTime: snap.ProcStartTime,
		className:     snap.ClassName,
	}
	e.tracks[snap.HWND] = tr
	return tr
}

// applyTargetLocked 对目标执行抑制并内置乒乓退避与四元组持久化账本写入。
func (e *Engine) applyTargetLocked(snap WinSnapshot, strategy version.Strategy, now time.Time, hasUIPIRisk bool, vscreen version.Rect) (errCode uint32, blocked bool) {
	tr := e.ensureTrackLocked(snap)
	ledgerEntry, hasLedger := e.ledger.Get(snap.HWND)
	alreadyTracked := hasLedger && ledgerEntry.IdentityMatches(snap.HWND, snap.PID, snap.ProcStartTime, snap.ClassName)

	// 检查是否已经稳定处于隐藏状态，避免重复调用系统 API 引起重绘风暴。
	if alreadyTracked && !needsRehide(snap, ledgerEntry, vscreen) {
		tr.hidden = true
		tr.hideMethod = ledgerEntry.Method
		if !tr.lastSuppressed.IsZero() && now.Sub(tr.lastSuppressed) >= pingPongCalmPeriod {
			tr.backoffLevel = 0
			tr.backoffUntil = time.Time{}
			tr.lastEvents = nil
		}
		return 0, false
	}

	// 若处于乒乓退避期内，直接跳过本轮抑制，同步真实可见状态。
	if now.Before(tr.backoffUntil) {
		tr.hidden = alreadyTracked && !needsRehide(snap, ledgerEntry, vscreen)
		return tr.lastErrCode, false
	}

	// 乒乓检测：统计 2s 窗口内的重复抑制事件。
	if alreadyTracked {
		cutoff := now.Add(-pingPongWindow)
		kept := tr.lastEvents[:0]
		for _, ts := range tr.lastEvents {
			if ts.After(cutoff) {
				kept = append(kept, ts)
			}
		}
		kept = append(kept, now)
		tr.lastEvents = kept
		if len(kept) >= pingPongThreshold {
			delay := maxBackoff
			if tr.backoffLevel < len(backoffSteps) {
				delay = backoffSteps[tr.backoffLevel]
				tr.backoffLevel++
			}
			tr.backoffUntil = now.Add(delay)
			tr.hidden = alreadyTracked && !needsRehide(snap, ledgerEntry, vscreen)
			if e.logger != nil {
				e.logger.Warn("ping-pong backoff triggered hwnd=0x%x pid=%d exe=%s events=%d delay=%s",
					snap.HWND, snap.PID, snap.ExeName, len(kept), delay)
			}
			return tr.lastErrCode, false
		}
	}

	outcome := e.backend.HideWindow(snap, strategy)
	if !outcome.Applied {
		tr.lastErrCode = outcome.ErrCode
		tr.hidden = false
		if outcome.ErrCode == win32.ERROR_ACCESS_DENIED {
			return outcome.ErrCode, true
		}
		if e.logger != nil && outcome.ErrMsg != "" {
			e.logger.Warn("hide failed hwnd=0x%x exe=%s: %s", snap.HWND, snap.ExeName, outcome.ErrMsg)
		}
		return outcome.ErrCode, false
	}

	tr.lastErrCode = 0
	tr.hideMethod = outcome.Method
	tr.suppressedCount++
	tr.lastSuppressed = now
	// 对于存在 UIPI/uiAccess 风险的目标，SWP_ASYNCWINDOWPOS 返回 true 可能被系统静默丢弃；
	// 不盲信为已隐藏，待下一轮观察确认真实 !Visible 后再置 hidden=true。
	if hasUIPIRisk && outcome.Method == "swp_hide" {
		tr.hidden = false
		if after, ok := e.backend.InspectWindow(snap.HWND); ok && !after.Visible {
			tr.hidden = true
		}
	} else {
		tr.hidden = true
	}

	// 持久化四元组账本（仅首次记录原始状态，后续保留原状态仅刷新方法）。
	entry := ledger.Entry{
		HWND:          snap.HWND,
		PID:           snap.PID,
		ProcStartTime: snap.ProcStartTime,
		ClassName:     snap.ClassName,
		OrigVisible:   snap.Visible,
		OrigExStyle:   snap.ExStyle,
		OrigAlpha:     outcome.SavedAlpha,
		OrigColorKey:  outcome.SavedColorKey,
		OrigLayerFlag: outcome.SavedLayerFlg,
		HadAlpha:      outcome.HadAlpha,
		HadRgn:        outcome.HadRgn,
		OrigRgnData:   outcome.OrigRgnData,
		OrigRect:      snap.Rect,
		Method:        outcome.Method,
		Timestamp:     now.UTC().Format(time.RFC3339Nano),
	}
	if err := e.ledger.Record(entry); err != nil && e.logger != nil {
		e.logger.Error("ledger record failed hwnd=0x%x: %v", snap.HWND, err)
	}
	return 0, false
}

func needsRehide(snap WinSnapshot, entry ledger.Entry, vscreen version.Rect) bool {
	switch entry.Method {
	case "swp_hide":
		return snap.Visible
	case "offscreen":
		if vscreen.Width() > 0 && vscreen.Height() > 0 {
			return rectsIntersect(snap.Rect, vscreen)
		}
		return snap.Rect.Left == entry.OrigRect.Left && snap.Rect.Top == entry.OrigRect.Top
	case "legacy_rgn":
		return !snap.HasEmptyRegion
	case "alpha":
		// 完全依赖 WindowBackend 提供的快照字段，不直接裸调 Win32 API。
		if snap.HasLayerAttrs && snap.LayerFlags&win32.LWA_ALPHA != 0 && snap.LayerAlpha > 0 {
			return true
		}
		return false
	default:
		return false
	}
}

func rectsIntersect(a, b version.Rect) bool {
	return a.Left < b.Right && a.Right > b.Left && a.Top < b.Bottom && a.Bottom > b.Top
}

// Enable 开启隐藏保护并立即扫描。
func (e *Engine) Enable() version.StatusResponse {
	e.mu.Lock()
	e.cfg.Enabled = true
	_ = config.SaveConfig(e.paths.ConfigFile, e.cfg)
	e.mu.Unlock()
	return e.ScanNow()
}

// Disable 暂停隐藏并安全恢复全部受管窗口（不误显原隐藏窗口）。
func (e *Engine) Disable() version.StatusResponse {
	e.mu.Lock()
	e.cfg.Enabled = false
	e.state = version.StateRecovering
	_ = config.SaveConfig(e.paths.ConfigFile, e.cfg)
	e.mu.Unlock()

	sum := e.ledger.RestoreAll(e.backend)
	e.mu.Lock()
	e.lastRestore = &sum
	clear(e.tracks)
	e.state = version.StatePaused
	e.degradedReason = ""
	e.elevationReq = false
	e.notifyLocked()
	e.mu.Unlock()
	return e.ScanNow()
}

// Toggle 切换开启/暂停状态。
func (e *Engine) Toggle() version.StatusResponse {
	e.mu.Lock()
	enabled := e.cfg.Enabled
	e.mu.Unlock()
	if enabled {
		return e.Disable()
	}
	return e.Enable()
}

// RestoreNow 立即对账恢复全部受管窗口并暂停隐藏，避免下一秒立刻又被隐藏。
func (e *Engine) RestoreNow() (version.StatusResponse, ledger.RestoreSummary) {
	e.mu.Lock()
	e.state = version.StateRecovering
	e.cfg.Enabled = false
	_ = config.SaveConfig(e.paths.ConfigFile, e.cfg)
	e.mu.Unlock()

	sum := e.ledger.RestoreAll(e.backend)
	e.mu.Lock()
	e.lastRestore = &sum
	clear(e.tracks)
	e.state = version.StatePaused
	e.degradedReason = ""
	e.elevationReq = false
	e.notifyLocked()
	e.mu.Unlock()
	st := e.ScanNow()
	return st, sum
}

// SetStrategy 切换隐藏策略并重新应用。
func (e *Engine) SetStrategy(s version.Strategy) (version.StatusResponse, error) {
	if !s.IsValid() {
		return e.Status(), fmt.Errorf("invalid strategy: %s", s)
	}
	// 先在持锁外恢复旧策略窗口期间置 StateRecovering，防止 EVENT_OBJECT_SHOW 抢用旧策略重藏。
	e.mu.Lock()
	e.state = version.StateRecovering
	e.mu.Unlock()

	_ = e.ledger.RestoreAll(e.backend)

	e.mu.Lock()
	e.cfg.Strategy = s
	clear(e.tracks)
	e.state = initEngineState(e.cfg.Enabled)
	if err := config.SaveConfig(e.paths.ConfigFile, e.cfg); err != nil {
		e.mu.Unlock()
		return e.Status(), err
	}
	e.mu.Unlock()
	return e.ScanNow(), nil
}

// SetHotkey 保存新热键配置（由 tray 层实际重新注册后调 SetHotkeyStatus）。
func (e *Engine) SetHotkey(spec string) error {
	parsed, err := config.ParseHotkey(spec)
	if err != nil {
		return err
	}
	e.mu.Lock()
	e.cfg.Hotkey = parsed.Display
	err = config.SaveConfig(e.paths.ConfigFile, e.cfg)
	e.mu.Unlock()
	return err
}

// ReloadConfig 从磁盘热加载 config.json 与 rules.json。
func (e *Engine) ReloadConfig() (version.StatusResponse, error) {
	cfg, err := config.LoadConfig(e.paths.ConfigFile)
	if err != nil {
		return e.Status(), err
	}
	rules, err := config.LoadRules(e.paths.RulesFile)
	if err != nil {
		return e.Status(), err
	}
	e.mu.Lock()
	e.cfg = cfg
	e.rules = rules
	e.matcher = matcher.New(rules)
	e.mu.Unlock()
	return e.ScanNow(), nil
}

// SetAutostartState 更新配置中的开机自启标记。
func (e *Engine) SetAutostartState(enabled bool) {
	e.mu.Lock()
	e.cfg.Autostart = enabled
	_ = config.SaveConfig(e.paths.ConfigFile, e.cfg)
	e.mu.Unlock()
}

// Config 返回当前配置快照。
func (e *Engine) Config() config.Config {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cfg
}

// Status 返回当前状态机统一 JSON v1 快照。
func (e *Engine) Status() version.StatusResponse {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.buildStatusLocked()
}

// Diagnose 生成严格只读的脱敏诊断快照（守护运行态）。
func (e *Engine) Diagnose() DiagnosticsSnapshot {
	return e.diagnoseWithRunning(true)
}

// DiagnoseOffline 生成严格只读的离线脱敏诊断快照（不触发隐藏、不写账本）。
func (e *Engine) DiagnoseOffline() DiagnosticsSnapshot {
	return e.diagnoseWithRunning(false)
}

func (e *Engine) diagnoseWithRunning(running bool) DiagnosticsSnapshot {
	st := e.ScanReadOnly()
	sessID, _ := win32.CurrentSessionID()
	e.mu.Lock()
	defer e.mu.Unlock()
	var tail []string
	if e.logger != nil {
		tail = e.logger.Tail(40)
	}
	return DiagnosticsSnapshot{
		OK:                true,
		Running:           running,
		Version:           version.Version,
		GeneratedAt:       e.nowFunc().UTC().Format(time.RFC3339),
		PID:               int(e.backend.SelfPID()),
		SessionID:         sessID,
		SelfIntegrity:     win32.IntegrityLabelFromRID(e.backend.SelfIntegrityRID()),
		SelfUIAccess:      e.backend.SelfUIAccess(),
		OSArch:            runtime.GOOS + "/" + runtime.GOARCH,
		Strategy:          st.Strategy,
		State:             st.State,
		Enabled:           st.Enabled,
		DegradedReason:    st.DegradedReason,
		ElevationRequired: st.ElevationRequired,
		Hotkey:            st.Hotkey,
		HotkeyRegistered:  st.HotkeyRegistered,
		HotkeyError:       st.HotkeyError,
		Autostart:         config.IsAutostartEnabled(),
		ConfigPath:        logging.Redact(e.paths.ConfigFile),
		RulesPath:         logging.Redact(e.paths.RulesFile),
		LedgerPath:        logging.Redact(e.paths.LedgerFile),
		LogPath:           logging.Redact(e.paths.LogFile),
		LedgerEntries:     e.ledger.Count(),
		HookErrors:        slices.Clone(e.hookErrors),
		Targets:           st.Targets,
		UIAccessTargets:   st.UIAccessTargets,
		RecentLogs:        tail,
		LastRestore:       e.lastRestore,
	}
}

// Shutdown 优雅退出：状态切 SHUTTING_DOWN，无损恢复全部由本工具隐藏的窗口。
func (e *Engine) Shutdown() ledger.RestoreSummary {
	e.mu.Lock()
	e.state = version.StateShuttingDown
	e.mu.Unlock()
	sum := e.ledger.RestoreAll(e.backend)
	if e.logger != nil {
		e.logger.Info("graceful shutdown restored=%d skipped=%d errors=%d", sum.Restored, sum.Skipped, len(sum.Errors))
	}
	return sum
}

func (e *Engine) buildStatusLocked() version.StatusResponse {
	hiddenCount := 0
	for _, t := range e.lastTargets {
		if t.Hidden {
			hiddenCount++
		}
	}
	targets := e.lastTargets
	if targets == nil {
		targets = []version.TargetInfo{}
	}
	uiTargets := e.lastUIAccess
	if uiTargets == nil {
		uiTargets = []version.UIAccessTarget{}
	}
	return version.StatusResponse{
		OK:                true,
		Running:           true,
		Enabled:           e.cfg.Enabled,
		State:             string(e.state),
		Strategy:          string(e.cfg.Strategy),
		DegradedReason:    e.degradedReason,
		ElevationRequired: e.elevationReq,
		Hotkey:            e.cfg.Hotkey,
		HotkeyRegistered:  e.hotkeyRegistered,
		HotkeyError:       e.hotkeyError,
		HiddenCount:       hiddenCount,
		Targets:           targets,
		UIAccessTargets:   uiTargets,
		PID:               int(e.backend.SelfPID()),
		Version:           version.Version,
		Autostart:         config.IsAutostartEnabled(),
		HookErrors:        slices.Clone(e.hookErrors),
	}
}

func (e *Engine) notifyLocked() {
	if e.onStateChanged != nil {
		go e.onStateChanged()
	}
}
