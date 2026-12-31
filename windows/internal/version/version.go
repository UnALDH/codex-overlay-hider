package version

// Version 是 Windows 原生守护与 CLI 的统一版本号。
const Version = "0.4.0"

// AppName 是配置目录、命名管道与互斥体使用的统一标识。
const AppName = "codex-overlay-hider"

// Strategy 定义覆盖层隐藏策略枚举。
type Strategy string

const (
	StrategyAuto      Strategy = "auto"
	StrategySWPHide   Strategy = "swp_hide"
	StrategyAlpha     Strategy = "alpha"
	StrategyOffscreen Strategy = "offscreen"
	StrategyLegacyRgn Strategy = "legacy_rgn"
)

// IsValid 判断策略名是否合法。
func (s Strategy) IsValid() bool {
	switch s {
	case StrategyAuto, StrategySWPHide, StrategyAlpha, StrategyOffscreen, StrategyLegacyRgn:
		return true
	default:
		return false
	}
}

// ParseStrategy 解析并规范化隐藏策略字符串。
func ParseStrategy(raw string) (Strategy, bool) {
	s := Strategy(raw)
	return s, s.IsValid()
}

// EngineState 定义单一真源状态机的全部状态。
type EngineState string

const (
	StateIdle           EngineState = "IDLE"
	StateWatchingActive EngineState = "WATCHING_ACTIVE"
	StatePaused         EngineState = "PAUSED"
	StateAggressive     EngineState = "AGGRESSIVE"
	StateDegraded       EngineState = "DEGRADED"
	StateRecovering     EngineState = "RECOVERING"
	StateShuttingDown   EngineState = "SHUTTING_DOWN"
)

// Rect 表示屏幕像素矩形。
type Rect struct {
	Left   int32 `json:"left"`
	Top    int32 `json:"top"`
	Right  int32 `json:"right"`
	Bottom int32 `json:"bottom"`
}

// Width 返回矩形宽度。
func (r Rect) Width() int32 {
	if r.Right <= r.Left {
		return 0
	}
	return r.Right - r.Left
}

// Height 返回矩形高度。
func (r Rect) Height() int32 {
	if r.Bottom <= r.Top {
		return 0
	}
	return r.Bottom - r.Top
}

// TargetInfo 表示一个被识别的覆盖层目标窗口摘要。
type TargetInfo struct {
	HWND                uint64 `json:"hwnd"`
	PID                 uint32 `json:"pid"`
	ExeName             string `json:"exe_name"`
	Path                string `json:"path"`
	ClassName           string `json:"class_name"`
	Title               string `json:"title"`
	Rect                Rect   `json:"rect"`
	Visible             bool   `json:"visible"`
	Cloaked             bool   `json:"cloaked"`
	ExStyle             uint32 `json:"ex_style"`
	IsLayered           bool   `json:"is_layered"`
	NoRedirectionBitmap bool   `json:"no_redirection_bitmap"`
	UIAccess            bool   `json:"ui_access"`
	IntegrityLevel      string `json:"integrity_level"`
	Hidden              bool   `json:"hidden"`
	HideMethod          string `json:"hide_method,omitempty"`
	LastError           uint32 `json:"last_error,omitempty"`
	SuppressedCount     int    `json:"suppressed_count"`
	BackoffUntil        string `json:"backoff_until,omitempty"`
}

// UIAccessTarget 汇总受 uiAccess 或高完整性级别保护的目标。
type UIAccessTarget struct {
	HWND           uint64 `json:"hwnd"`
	PID            uint32 `json:"pid"`
	ExeName        string `json:"exe_name"`
	IntegrityLevel string `json:"integrity_level"`
	UIAccess       bool   `json:"ui_access"`
	Reason         string `json:"reason"`
}

// StatusResponse 是 IPC/CLI/MCP 统一遵循的 JSON v1 响应结构。
type StatusResponse struct {
	OK                bool             `json:"ok"`
	Running           bool             `json:"running"`
	Enabled           bool             `json:"enabled"`
	State             string           `json:"state"`
	Strategy          string           `json:"strategy"`
	DegradedReason    string           `json:"degraded_reason"`
	ElevationRequired bool             `json:"elevation_required"`
	Hotkey            string           `json:"hotkey"`
	HotkeyRegistered  bool             `json:"hotkey_registered"`
	HotkeyError       string           `json:"hotkey_error"`
	HiddenCount       int              `json:"hidden_count"`
	Targets           []TargetInfo     `json:"targets"`
	UIAccessTargets   []UIAccessTarget `json:"ui_access_targets"`
	PID               int              `json:"pid"`
	Version           string           `json:"version"`
	Message           string           `json:"message,omitempty"`
	Error             string           `json:"error,omitempty"`
	Autostart         bool             `json:"autostart,omitempty"`
	HookErrors        []string         `json:"hook_errors,omitempty"`
	Diagnostics       any              `json:"diagnostics,omitempty"`
}
