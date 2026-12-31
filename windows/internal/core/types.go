package core

import (
	"github.com/UnALDH/codex-overlay-hider/windows/internal/ledger"
	"github.com/UnALDH/codex-overlay-hider/windows/internal/version"
)

// WinSnapshot 表示后端枚举到的单个真实或模拟窗口完整只读快照。
type WinSnapshot struct {
	HWND          uint64
	PID           uint32
	ProcStartTime uint64
	ExePath       string
	ExeName       string
	ClassName     string
	Title         string
	Rect          version.Rect
	Visible       bool
	Cloaked       bool
	ExStyle       uint32
	IsLayered     bool
	NoRedirBitmap bool
	HasLayerAttrs  bool
	LayerAlpha     uint8
	LayerFlags     uint32
	HasEmptyRegion bool
	UIAccess       bool
	IntegrityRID   uint32
	IntegrityName  string
	TokenReadable  bool
}

// HideOutcome 描述单次隐藏原语的执行结果。
type HideOutcome struct {
	Applied       bool
	Method        string
	ErrCode       uint32
	ErrMsg        string
	AddedLayered  bool
	SavedAlpha    uint8
	SavedColorKey uint32
	SavedLayerFlg uint32
	HadAlpha      bool
	HadRgn        bool
	OrigRgnData   []byte
}

// WindowBackend 抽象 Win32 窗口枚举与操控接口，便于单元测试与真实 Win32 集成测试解耦。
type WindowBackend interface {
	SelfPID() uint32
	SelfIntegrityRID() uint32
	SelfUIAccess() bool
	VirtualScreenRect() version.Rect
	EnumWindows() []WinSnapshot
	InspectWindow(hwnd uint64) (WinSnapshot, bool)
	IsWindow(hwnd uint64) bool
	GetWindowIdentity(hwnd uint64) (pid uint32, procStartTime uint64, className string, ok bool)
	HideWindow(snap WinSnapshot, strategy version.Strategy) HideOutcome
	RestoreWindow(entry ledger.Entry) error
}

// DiagnosticsSnapshot 是 --diagnose（含 --json）输出的脱敏快照结构。
type DiagnosticsSnapshot struct {
	OK                bool                     `json:"ok"`
	Running           bool                     `json:"running"`
	Version           string                   `json:"version"`
	GeneratedAt       string                   `json:"generated_at"`
	PID               int                      `json:"pid"`
	SessionID         uint32                   `json:"session_id"`
	SelfIntegrity     string                   `json:"self_integrity"`
	SelfUIAccess      bool                     `json:"self_ui_access"`
	OSArch            string                   `json:"os_arch"`
	Strategy          string                   `json:"strategy"`
	State             string                   `json:"state"`
	Enabled           bool                     `json:"enabled"`
	DegradedReason    string                   `json:"degraded_reason"`
	ElevationRequired bool                     `json:"elevation_required"`
	Hotkey            string                   `json:"hotkey"`
	HotkeyRegistered  bool                     `json:"hotkey_registered"`
	HotkeyError       string                   `json:"hotkey_error"`
	Autostart         bool                     `json:"autostart"`
	ConfigPath        string                   `json:"config_path"`
	RulesPath         string                   `json:"rules_path"`
	LedgerPath        string                   `json:"ledger_path"`
	LogPath           string                   `json:"log_path"`
	LedgerEntries     int                      `json:"ledger_entries"`
	HookErrors        []string                 `json:"hook_errors,omitempty"`
	Targets           []version.TargetInfo     `json:"targets"`
	UIAccessTargets   []version.UIAccessTarget `json:"ui_access_targets"`
	RecentLogs        []string                 `json:"recent_logs,omitempty"`
	LastRestore       *ledger.RestoreSummary   `json:"last_restore,omitempty"`
}
