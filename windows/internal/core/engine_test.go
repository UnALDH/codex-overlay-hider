package core

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/UnALDH/codex-overlay-hider/windows/internal/config"
	"github.com/UnALDH/codex-overlay-hider/windows/internal/ledger"
	"github.com/UnALDH/codex-overlay-hider/windows/internal/version"
	"github.com/UnALDH/codex-overlay-hider/windows/internal/win32"
)

type fakeBackend struct {
	selfPID    uint32
	selfIL     uint32
	selfUIA    bool
	vscreen    version.Rect
	windows    []WinSnapshot
	hideCalls  int
	hideErr    uint32
	restored   []ledger.Entry
	lastMethod string
}

func (f *fakeBackend) SelfPID() uint32          { return f.selfPID }
func (f *fakeBackend) SelfIntegrityRID() uint32 { return f.selfIL }
func (f *fakeBackend) SelfUIAccess() bool       { return f.selfUIA }
func (f *fakeBackend) VirtualScreenRect() version.Rect {
	if f.vscreen.Width() > 0 && f.vscreen.Height() > 0 {
		return f.vscreen
	}
	return version.Rect{Left: 0, Top: 0, Right: 1536, Bottom: 960}
}
func (f *fakeBackend) EnumWindows() []WinSnapshot {
	out := make([]WinSnapshot, len(f.windows))
	copy(out, f.windows)
	return out
}
func (f *fakeBackend) InspectWindow(hwnd uint64) (WinSnapshot, bool) {
	for _, w := range f.windows {
		if w.HWND == hwnd {
			return w, true
		}
	}
	return WinSnapshot{}, false
}
func (f *fakeBackend) IsWindow(hwnd uint64) bool {
	_, ok := f.InspectWindow(hwnd)
	return ok
}
func (f *fakeBackend) GetWindowIdentity(hwnd uint64) (uint32, uint64, string, bool) {
	w, ok := f.InspectWindow(hwnd)
	if !ok {
		return 0, 0, "", false
	}
	return w.PID, w.ProcStartTime, w.ClassName, true
}
func (f *fakeBackend) HideWindow(snap WinSnapshot, strategy version.Strategy) HideOutcome {
	f.hideCalls++
	m := SelectEffectiveMethod(snap, strategy)
	f.lastMethod = m
	if f.hideErr != 0 {
		return HideOutcome{Applied: false, Method: m, ErrCode: f.hideErr}
	}
	for i := range f.windows {
		if f.windows[i].HWND == snap.HWND && m == "swp_hide" {
			f.windows[i].Visible = false
		}
	}
	return HideOutcome{
		Applied:    true,
		Method:     m,
		HadAlpha:   snap.IsLayered && m == "alpha",
		SavedAlpha: 255,
	}
}
func (f *fakeBackend) RestoreWindow(entry ledger.Entry) error {
	f.restored = append(f.restored, entry)
	for i := range f.windows {
		if f.windows[i].HWND == entry.HWND && entry.Method == "swp_hide" && entry.OrigVisible {
			f.windows[i].Visible = true
		}
	}
	return nil
}

func newTestEngine(t *testing.T, fb *fakeBackend) *Engine {
	t.Helper()
	paths := config.PathsFromDir(t.TempDir())
	cfg := config.DefaultConfig()
	rules := config.DefaultRules()
	store, err := ledger.Load(paths.LedgerFile)
	if err != nil {
		t.Fatalf("ledger.Load failed: %v", err)
	}
	return NewEngine(fb, paths, cfg, rules, store, nil)
}

func TestSelectEffectiveMethodNeverAddsLayeredToNoRedirectionBitmap(t *testing.T) {
	dcompSnap := WinSnapshot{IsLayered: false, NoRedirBitmap: true}
	mixedSnap := WinSnapshot{IsLayered: true, NoRedirBitmap: true}
	pureLayered := WinSnapshot{IsLayered: true, NoRedirBitmap: false}

	if got := SelectEffectiveMethod(dcompSnap, version.StrategyAuto); got != "swp_hide" {
		t.Fatalf("expected swp_hide for NOREDIRECTIONBITMAP auto, got %s", got)
	}
	if got := SelectEffectiveMethod(dcompSnap, version.StrategyAlpha); got != "swp_hide" {
		t.Fatalf("expected swp_hide fallback for NOREDIRECTIONBITMAP alpha, got %s", got)
	}
	if got := SelectEffectiveMethod(mixedSnap, version.StrategyAuto); got != "swp_hide" {
		t.Fatalf("expected swp_hide for mixed layered+noredir auto, got %s", got)
	}
	if got := SelectEffectiveMethod(pureLayered, version.StrategyAuto); got != "alpha" {
		t.Fatalf("expected alpha for pure WS_EX_LAYERED auto, got %s", got)
	}
}

func TestEngineUIPIDegradedAndElevationRequired(t *testing.T) {
	fb := &fakeBackend{
		selfPID: 1,
		selfIL:  win32.SECURITY_MANDATORY_MEDIUM_RID,
		selfUIA: false,
		hideErr: win32.ERROR_ACCESS_DENIED,
		windows: []WinSnapshot{
			{
				HWND:          0x2001,
				PID:           200,
				ProcStartTime: 12345678,
				ExeName:       "Skydive.exe",
				ClassName:     "WinUIDesktopWin32WindowClass",
				Visible:       true,
				NoRedirBitmap: true,
				UIAccess:      true,
				IntegrityRID:  win32.SECURITY_MANDATORY_MEDIUM_RID + 0x10,
				IntegrityName: "MediumPlus",
				Rect:          version.Rect{Right: 1536, Bottom: 960},
			},
		},
	}
	eng := newTestEngine(t, fb)
	st := eng.ScanNow()
	if st.State != string(version.StateDegraded) {
		t.Fatalf("expected DEGRADED state, got %s", st.State)
	}
	if !st.ElevationRequired || st.DegradedReason != "elevation_required" {
		t.Fatalf("expected elevation_required, got flag=%v reason=%q", st.ElevationRequired, st.DegradedReason)
	}
	if len(st.UIAccessTargets) != 1 || st.UIAccessTargets[0].ExeName != "Skydive.exe" {
		t.Fatalf("expected Skydive.exe in ui_access_targets, got %+v", st.UIAccessTargets)
	}
}

func TestEnginePingPongBackoff(t *testing.T) {
	fb := &fakeBackend{
		selfPID: 1,
		selfIL:  win32.SECURITY_MANDATORY_MEDIUM_RID,
		windows: []WinSnapshot{
			{
				HWND:          0x3001,
				PID:           300,
				ProcStartTime: 99887766,
				ExeName:       "Skydive.exe",
				ClassName:     "Overlay",
				Visible:       true,
				NoRedirBitmap: true,
				TokenReadable: true,
				Rect:          version.Rect{Right: 200, Bottom: 200},
			},
		},
	}
	eng := newTestEngine(t, fb)
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	eng.SetNowFunc(func() time.Time { return now })

	// 模拟目标疯狂重显 12 次（间隔 100ms），触发乒乓退避后应停止继续狂调 HideWindow。
	for range 12 {
		fb.windows[0].Visible = true
		eng.ScanNow()
		now = now.Add(100 * time.Millisecond)
	}
	if fb.hideCalls >= 10 {
		t.Fatalf("expected ping-pong backoff to throttle hideCalls (<10), got %d", fb.hideCalls)
	}
	st := eng.Status()
	if len(st.Targets) != 1 || st.Targets[0].BackoffUntil == "" {
		t.Fatalf("expected backoff_until to be populated, got %+v", st.Targets)
	}
}

func TestEngineGracefulShutdownDoesNotShowHiddenWindow(t *testing.T) {
	fb := &fakeBackend{
		selfPID: 1,
		selfIL:  win32.SECURITY_MANDATORY_MEDIUM_RID,
		windows: []WinSnapshot{
			{
				HWND:          0x4001,
				PID:           400,
				ProcStartTime: 111111,
				ExeName:       "Skydive.exe",
				ClassName:     "InternalHidden",
				Visible:       false,
				Rect:          version.Rect{Right: 100, Bottom: 100},
			},
		},
	}
	paths := config.PathsFromDir(t.TempDir())
	store, _ := ledger.Load(paths.LedgerFile)
	// 手工写入一个 orig_visible=false 的记录验证恢复逻辑绝不误显。
	_ = store.Record(ledger.Entry{
		HWND:          0x4001,
		PID:           400,
		ProcStartTime: 111111,
		ClassName:     "InternalHidden",
		OrigVisible:   false,
		Method:        "swp_hide",
	})
	eng := NewEngine(fb, paths, config.DefaultConfig(), config.DefaultRules(), store, nil)
	eng.Shutdown()
	if fb.windows[0].Visible {
		t.Fatalf("graceful shutdown erroneously showed an originally hidden window")
	}
	// 验证文件落盘在独立目录。
	if filepath.Dir(paths.LedgerFile) != paths.Dir {
		t.Fatalf("unexpected ledger path")
	}
}

func TestEngineDiagnoseOfflineIsStrictlyReadOnly(t *testing.T) {
	fb := &fakeBackend{
		selfPID: 1,
		selfIL:  win32.SECURITY_MANDATORY_MEDIUM_RID,
		windows: []WinSnapshot{
			{
				HWND:          0x5001,
				PID:           500,
				ProcStartTime: 222222,
				ExeName:       "Skydive.exe",
				ClassName:     "WinUIDesktopWin32WindowClass",
				Visible:       true,
				NoRedirBitmap: true,
				TokenReadable: true,
				Rect:          version.Rect{Right: 1536, Bottom: 960},
			},
		},
	}
	eng := newTestEngine(t, fb)
	diag := eng.DiagnoseOffline()
	if !diag.OK || diag.Running {
		t.Fatalf("expected ok=true running=false, got ok=%v running=%v", diag.OK, diag.Running)
	}
	if fb.hideCalls != 0 {
		t.Fatalf("DiagnoseOffline MUST NOT call HideWindow, got %d calls", fb.hideCalls)
	}
	if eng.ledger.Count() != 0 {
		t.Fatalf("DiagnoseOffline MUST NOT write ledger, got %d entries", eng.ledger.Count())
	}
}

type silentDropBackend struct {
	fakeBackend
}

func (s *silentDropBackend) HideWindow(snap WinSnapshot, strategy version.Strategy) HideOutcome {
	s.hideCalls++
	// 模拟 UIPI 静默吞掉 SWP_HIDEWINDOW|SWP_ASYNCWINDOWPOS：返回 Applied=true 但 Visible 不变。
	return HideOutcome{Applied: true, Method: "swp_hide"}
}

func TestEngineSilentUIPIDropTriggersDegraded(t *testing.T) {
	fb := &silentDropBackend{
		fakeBackend: fakeBackend{
			selfPID: 1,
			selfIL:  win32.SECURITY_MANDATORY_MEDIUM_RID,
			selfUIA: false,
			windows: []WinSnapshot{
				{
					HWND:          0x6001,
					PID:           600,
					ProcStartTime: 333333,
					ExeName:       "Skydive.exe",
					ClassName:     "WinUIDesktopWin32WindowClass",
					Visible:       true,
					NoRedirBitmap: true,
					UIAccess:      true,
					IntegrityRID:  win32.SECURITY_MANDATORY_MEDIUM_RID + 0x10,
					IntegrityName: "MediumPlus",
					Rect:          version.Rect{Right: 1536, Bottom: 960},
				},
			},
		},
	}
	paths := config.PathsFromDir(t.TempDir())
	store, _ := ledger.Load(paths.LedgerFile)
	eng := NewEngine(fb, paths, config.DefaultConfig(), config.DefaultRules(), store, nil)
	st := eng.ScanNow()
	if st.State != string(version.StateDegraded) || !st.ElevationRequired || st.DegradedReason != "elevation_required" {
		t.Fatalf("expected DEGRADED(elevation_required) on silent UIPI drop, got state=%s flag=%v reason=%q",
			st.State, st.ElevationRequired, st.DegradedReason)
	}
	if len(st.Targets) != 1 || st.Targets[0].Hidden {
		t.Fatalf("expected target not falsely marked hidden, got %+v", st.Targets)
	}
}

func TestEngineUnreadableTokenTriggersDegraded(t *testing.T) {
	fb := &silentDropBackend{
		fakeBackend: fakeBackend{
			selfPID: 1,
			selfIL:  win32.SECURITY_MANDATORY_MEDIUM_RID,
			selfUIA: false,
			windows: []WinSnapshot{
				{
					HWND:          0x7001,
					PID:           700,
					ProcStartTime: 444444,
					ExeName:       "Skydive.exe",
					ClassName:     "WinUIDesktopWin32WindowClass",
					Visible:       true,
					NoRedirBitmap: true,
					TokenReadable: false, // 权限不足导致无法读取令牌
					Rect:          version.Rect{Right: 1536, Bottom: 960},
				},
			},
		},
	}
	paths := config.PathsFromDir(t.TempDir())
	store, _ := ledger.Load(paths.LedgerFile)
	eng := NewEngine(fb, paths, config.DefaultConfig(), config.DefaultRules(), store, nil)
	st := eng.ScanNow()
	if st.State != string(version.StateDegraded) || !st.ElevationRequired || st.DegradedReason != "elevation_required" {
		t.Fatalf("expected DEGRADED(elevation_required) for unreadable token, got state=%s flag=%v reason=%q",
			st.State, st.ElevationRequired, st.DegradedReason)
	}
	if len(st.Targets) != 1 || st.Targets[0].Hidden {
		t.Fatalf("expected target not falsely marked hidden when token unreadable, got %+v", st.Targets)
	}
}

func TestEngineScanReadOnlyZeroSideEffects(t *testing.T) {
	fb := &fakeBackend{
		selfPID: 1,
		selfIL:  win32.SECURITY_MANDATORY_MEDIUM_RID,
		windows: []WinSnapshot{
			{
				HWND:          0x8001,
				PID:           800,
				ProcStartTime: 555555,
				ExeName:       "Skydive.exe",
				ClassName:     "Overlay",
				Visible:       true,
				NoRedirBitmap: true,
				TokenReadable: true,
				Rect:          version.Rect{Right: 800, Bottom: 600},
			},
		},
	}
	eng := newTestEngine(t, fb)
	callbacks := 0
	eng.SetOnStateChanged(func() { callbacks++ })

	// 记录调用前状态。
	eng.mu.Lock()
	beforeState := eng.state
	beforeTracks := len(eng.tracks)
	beforeTargets := len(eng.lastTargets)
	beforeElev := eng.elevationReq
	beforeReason := eng.degradedReason
	eng.mu.Unlock()

	st := eng.ScanReadOnly()
	diag := eng.Diagnose()
	time.Sleep(30 * time.Millisecond)

	if len(st.Targets) != 1 || !diag.OK || !diag.Running {
		t.Fatalf("unexpected readonly outputs: st=%+v diag=%+v", st, diag)
	}
	if fb.hideCalls != 0 {
		t.Fatalf("ScanReadOnly/Diagnose MUST NOT call HideWindow, got %d", fb.hideCalls)
	}
	if eng.ledger.Count() != 0 {
		t.Fatalf("ScanReadOnly/Diagnose MUST NOT mutate ledger, got %d", eng.ledger.Count())
	}
	if callbacks != 0 {
		t.Fatalf("ScanReadOnly/Diagnose MUST NOT trigger state-change callback, got %d", callbacks)
	}
	eng.mu.Lock()
	defer eng.mu.Unlock()
	if eng.state != beforeState || len(eng.tracks) != beforeTracks || len(eng.lastTargets) != beforeTargets ||
		eng.elevationReq != beforeElev || eng.degradedReason != beforeReason {
		t.Fatalf("ScanReadOnly/Diagnose mutated engine internal state: state=%s tracks=%d targets=%d elev=%v reason=%q",
			eng.state, len(eng.tracks), len(eng.lastTargets), eng.elevationReq, eng.degradedReason)
	}
}

func TestNeedsRehideOffscreenAndLegacyRgn(t *testing.T) {
	vscreen := version.Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080}

	// offscreen：部分与虚拟桌面相交即需重藏；完全在屏外则不重藏。
	offEntry := ledger.Entry{Method: "offscreen", OrigRect: version.Rect{Left: 100, Top: 100, Right: 500, Bottom: 400}}
	if !needsRehide(WinSnapshot{Rect: version.Rect{Left: -100, Top: 50, Right: 10, Bottom: 200}}, offEntry, vscreen) {
		t.Fatalf("expected partially intersecting offscreen window to require rehide")
	}
	if needsRehide(WinSnapshot{Rect: version.Rect{Left: -2000, Top: -2000, Right: -1500, Bottom: -1600}}, offEntry, vscreen) {
		t.Fatalf("expected fully offscreen window not to require rehide")
	}

	// legacy_rgn：非空区域需重藏；NULLREGION 不重藏。
	rgnEntry := ledger.Entry{Method: "legacy_rgn"}
	if !needsRehide(WinSnapshot{HasEmptyRegion: false}, rgnEntry, vscreen) {
		t.Fatalf("expected non-empty region to require rehide")
	}
	if needsRehide(WinSnapshot{HasEmptyRegion: true}, rgnEntry, vscreen) {
		t.Fatalf("expected empty region not to require rehide")
	}
}
