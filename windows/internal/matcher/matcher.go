package matcher

import (
	"path/filepath"
	"strings"

	"github.com/UnALDH/codex-overlay-hider/windows/internal/config"
	"github.com/UnALDH/codex-overlay-hider/windows/internal/version"
)

// WindowCandidate 是待规则匹配评估的窗口快照（与 Win32 解耦，便于单测）。
type WindowCandidate struct {
	HWND                uint64
	PID                 uint32
	SelfPID             uint32
	ExePath             string
	ExeName             string
	ClassName           string
	Title               string
	Visible             bool
	Cloaked             bool
	ExStyle             uint32
	Rect                version.Rect
	IsAlreadyHiddenByUs bool
}

// Decision 表示匹配结论与原因。
type Decision struct {
	Matched bool
	Reason  string
}

// Matcher 根据外置规则判断窗口是否为 Codex Computer Use 覆盖层。
// 规则绝不依赖空的 FileVersion/ProductVersion。
type Matcher struct {
	targetProcs   map[string]struct{}
	disabledProcs map[string]struct{}
	excludeProcs  map[string]struct{}
	excludeClass  map[string]struct{}
	excludeTitles []string
	pathMarkers   []string
	allowHidden   bool
}

// New 根据规则集合构建 Matcher。
func New(rules config.Rules) *Matcher {
	m := &Matcher{
		targetProcs:   toLowerSet(rules.TargetProcesses),
		disabledProcs: toLowerSet(rules.DisabledProcesses),
		excludeProcs:  toLowerSet(rules.ExcludeProcesses),
		excludeClass:  toLowerSet(rules.ExcludeClassNames),
		allowHidden:   rules.AllowHiddenMatches,
	}
	for _, t := range rules.ExcludeTitles {
		if tt := strings.ToLower(strings.TrimSpace(t)); tt != "" {
			m.excludeTitles = append(m.excludeTitles, tt)
		}
	}
	for _, p := range rules.TargetPathMarkers {
		if pp := normalizePath(p); pp != "" {
			m.pathMarkers = append(m.pathMarkers, pp)
		}
	}
	return m
}

// Match 评估窗口候选是否应被视为目标覆盖层。
func (m *Matcher) Match(c WindowCandidate) Decision {
	if c.HWND == 0 || c.PID == 0 {
		return Decision{false, "invalid_window"}
	}
	if c.SelfPID != 0 && c.PID == c.SelfPID {
		return Decision{false, "self_process"}
	}
	if c.Cloaked && !c.IsAlreadyHiddenByUs {
		return Decision{false, "dwm_cloaked"}
	}
	if !c.Visible && !c.IsAlreadyHiddenByUs && !m.allowHidden {
		return Decision{false, "not_visible"}
	}
	if c.Rect.Width() <= 0 || c.Rect.Height() <= 0 {
		if !c.IsAlreadyHiddenByUs {
			return Decision{false, "empty_rect"}
		}
	}

	exeName := strings.ToLower(strings.TrimSpace(c.ExeName))
	if exeName == "" && c.ExePath != "" {
		exeName = strings.ToLower(filepath.Base(c.ExePath))
	}
	if _, off := m.disabledProcs[exeName]; off {
		return Decision{false, "disabled_process"}
	}
	if _, ex := m.excludeProcs[exeName]; ex {
		return Decision{false, "excluded_process"}
	}
	classLower := strings.ToLower(strings.TrimSpace(c.ClassName))
	if _, ex := m.excludeClass[classLower]; ex {
		return Decision{false, "excluded_class"}
	}

	// 检查进程名或路径特征命中。
	matchedBy := ""
	matchedByExactProc := false
	if _, ok := m.targetProcs[exeName]; ok {
		matchedBy = "process:" + exeName
		matchedByExactProc = true
	} else if c.ExePath != "" {
		norm := normalizePath(c.ExePath)
		for _, mk := range m.pathMarkers {
			if strings.Contains(norm, mk) {
				matchedBy = "path_marker:" + mk
				break
			}
		}
	}
	if matchedBy == "" {
		return Decision{false, "no_rule_match"}
	}

	// 主窗口标题排除仅作用于路径特征兜底命中的未知进程，
	// 避免已知覆盖层助手（如 Skydive.exe）的标题恰好为 "Codex" 时被误排除。
	if !matchedByExactProc {
		titleLower := strings.ToLower(strings.TrimSpace(c.Title))
		for _, exTitle := range m.excludeTitles {
			if titleLower == exTitle {
				return Decision{false, "excluded_main_title"}
			}
		}
	}
	return Decision{true, matchedBy}
}

func toLowerSet(items []string) map[string]struct{} {
	out := make(map[string]struct{}, len(items))
	for _, it := range items {
		k := strings.ToLower(strings.TrimSpace(it))
		if k != "" {
			out[k] = struct{}{}
		}
	}
	return out
}

func normalizePath(p string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(p)), "\\", "/")
}
