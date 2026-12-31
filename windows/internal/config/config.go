package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/UnALDH/codex-overlay-hider/windows/internal/version"
	"github.com/UnALDH/codex-overlay-hider/windows/internal/win32"
)

// Config 表示用户持久化运行配置（%APPDATA%\codex-overlay-hider\config.json）。
type Config struct {
	Version        string           `json:"version"`
	Enabled        bool             `json:"enabled"`
	Strategy       version.Strategy `json:"strategy"`
	Hotkey         string           `json:"hotkey"`
	Autostart      bool             `json:"autostart"`
	ScanIntervalMs int              `json:"scan_interval_ms"`
}

// Rules 表示外置目标识别规则（%APPDATA%\codex-overlay-hider\rules.json）。
// 注意：加载已存在的 rules.json 时绝不强行补回用户删除/关闭的默认项。
type Rules struct {
	Version            string   `json:"version"`
	TargetProcesses    []string `json:"target_processes"`
	TargetPathMarkers  []string `json:"target_path_markers"`
	ExcludeProcesses   []string `json:"exclude_processes"`
	ExcludeClassNames  []string `json:"exclude_class_names"`
	ExcludeTitles      []string `json:"exclude_titles"`
	DisabledProcesses  []string `json:"disabled_processes,omitempty"`
	AllowHiddenMatches bool     `json:"allow_hidden_matches,omitempty"`
}

// Paths 汇总配置、规则、账本与日志路径。
type Paths struct {
	Dir        string
	ConfigFile string
	RulesFile  string
	LedgerFile string
	LogFile    string
}

// DefaultPaths 返回标准 %APPDATA%\codex-overlay-hider 路径集合。
func DefaultPaths() Paths {
	base := os.Getenv("APPDATA")
	if base == "" {
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, "AppData", "Roaming")
	}
	dir := filepath.Join(base, version.AppName)
	return PathsFromDir(dir)
}

// PathsFromDir 基于指定根目录构造路径集合（便于测试隔离）。
func PathsFromDir(dir string) Paths {
	return Paths{
		Dir:        dir,
		ConfigFile: filepath.Join(dir, "config.json"),
		RulesFile:  filepath.Join(dir, "rules.json"),
		LedgerFile: filepath.Join(dir, "ledger.json"),
		LogFile:    filepath.Join(dir, "logs", "codex-overlay-hider.log"),
	}
}

// DefaultConfig 返回默认配置。
func DefaultConfig() Config {
	return Config{
		Version:        version.Version,
		Enabled:        true,
		Strategy:       version.StrategyAuto,
		Hotkey:         "Ctrl+Alt+H",
		Autostart:      false,
		ScanIntervalMs: 1500,
	}
}

// DefaultRules 返回覆盖已知全部 Codex Computer Use 目标的默认规则。
func DefaultRules() Rules {
	return Rules{
		Version: version.Version,
		TargetProcesses: []string{
			"codex-computer-use.exe",
			"codex-computer-use-swift.exe",
			"skydive.exe",
			"openai-skydive-taskbar.exe",
		},
		TargetPathMarkers: []string{
			"@oai/cua",
			"@oai/sky",
			`\skydive\`,
			"/skydive/",
		},
		ExcludeProcesses: []string{
			"chatgpt.exe",
			"codex.exe",
			"explorer.exe",
			"cua-driver.exe",
		},
		ExcludeClassNames: []string{
			"Chrome_WidgetWin_1",
			"CabinetWClass",
			"Shell_TrayWnd",
			"Progman",
			"WorkerW",
			"PseudoConsoleWindow",
			"CodexOverlayHiderTrayWnd",
		},
		ExcludeTitles: []string{
			"Codex",
			"ChatGPT",
		},
	}
}

// AtomicWriteJSON 先写入同目录临时文件并 fsync，再原子替换目标文件。
func AtomicWriteJSON(path string, v any) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(dir, ".tmp-"+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// Windows 下 os.Rename 已原子覆盖目标（Go os.Rename 调 MoveFileExW REPLACE_EXISTING）。
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// LoadConfigReadOnly 只读读取 config.json；若不存在则返回默认配置而不写入磁盘（供离线只读诊断使用）。
func LoadConfigReadOnly(path string) (Config, error) {
	cfg := DefaultConfig()
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return cfg, err
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return cfg, fmt.Errorf("parse config %s failed: %w", path, err)
	}
	normalizeConfig(&cfg)
	return cfg, nil
}

// LoadConfig 读取 config.json；若不存在则创建默认文件并落盘。
func LoadConfig(path string) (Config, error) {
	cfg := DefaultConfig()
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if saveErr := AtomicWriteJSON(path, cfg); saveErr != nil {
				return cfg, saveErr
			}
			return cfg, nil
		}
		return cfg, err
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return cfg, fmt.Errorf("parse config %s failed: %w", path, err)
	}
	normalizeConfig(&cfg)
	return cfg, nil
}

func normalizeConfig(cfg *Config) {
	if !cfg.Strategy.IsValid() {
		cfg.Strategy = version.StrategyAuto
	}
	if cfg.ScanIntervalMs < 250 {
		cfg.ScanIntervalMs = 250
	} else if cfg.ScanIntervalMs > 30000 {
		cfg.ScanIntervalMs = 30000
	}
	if cfg.Hotkey == "" {
		cfg.Hotkey = "Ctrl+Alt+H"
	}
	cfg.Version = version.Version
}

// SaveConfig 原子写入配置文件。
func SaveConfig(path string, cfg Config) error {
	cfg.Version = version.Version
	if !cfg.Strategy.IsValid() {
		return fmt.Errorf("invalid strategy: %s", cfg.Strategy)
	}
	return AtomicWriteJSON(path, cfg)
}

// LoadRulesReadOnly 只读读取 rules.json；若不存在则返回默认规则而不写入磁盘。
func LoadRulesReadOnly(path string) (Rules, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return DefaultRules(), nil
		}
		return DefaultRules(), err
	}
	var rules Rules
	if err := json.Unmarshal(raw, &rules); err != nil {
		return DefaultRules(), fmt.Errorf("parse rules %s failed: %w", path, err)
	}
	return rules, nil
}

// LoadRules 读取 rules.json；若文件已存在，绝不强行补回用户移除或关闭的默认规则。
func LoadRules(path string) (Rules, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			def := DefaultRules()
			if saveErr := AtomicWriteJSON(path, def); saveErr != nil {
				return def, saveErr
			}
			return def, nil
		}
		return DefaultRules(), err
	}
	var rules Rules
	if err := json.Unmarshal(raw, &rules); err != nil {
		return Rules{}, fmt.Errorf("parse rules %s failed: %w", path, err)
	}
	return rules, nil
}

// SaveRules 原子写入规则文件。
func SaveRules(path string, rules Rules) error {
	if rules.Version == "" {
		rules.Version = version.Version
	}
	return AtomicWriteJSON(path, rules)
}

// ParsedHotkey 表示解析后的 Win32 RegisterHotKey 参数。
type ParsedHotkey struct {
	Modifiers uint32
	VK        uint32
	Display   string
}

// ParseHotkey 解析类似 "Ctrl+Alt+H"、"Ctrl+Shift+F9"、"Win+Alt+O" 的热键字符串。
func ParseHotkey(spec string) (ParsedHotkey, error) {
	trimmed := strings.TrimSpace(spec)
	if trimmed == "" {
		return ParsedHotkey{}, fmt.Errorf("hotkey cannot be empty")
	}
	parts := strings.Split(trimmed, "+")
	var mods uint32 = win32.MOD_NOREPEAT
	var vk uint32
	var normParts []string

	for _, raw := range parts {
		tok := strings.ToUpper(strings.TrimSpace(raw))
		if tok == "" {
			continue
		}
		switch tok {
		case "CTRL", "CONTROL":
			mods |= win32.MOD_CONTROL
			normParts = append(normParts, "Ctrl")
		case "ALT":
			mods |= win32.MOD_ALT
			normParts = append(normParts, "Alt")
		case "SHIFT":
			mods |= win32.MOD_SHIFT
			normParts = append(normParts, "Shift")
		case "WIN", "SUPER", "META":
			mods |= win32.MOD_WIN
			normParts = append(normParts, "Win")
		default:
			if vk != 0 {
				return ParsedHotkey{}, fmt.Errorf("multiple main keys in hotkey: %s", spec)
			}
			keyVK, label, ok := parseMainKey(tok)
			if !ok {
				return ParsedHotkey{}, fmt.Errorf("unsupported hotkey key: %s", raw)
			}
			vk = keyVK
			normParts = append(normParts, label)
		}
	}
	if mods == win32.MOD_NOREPEAT {
		return ParsedHotkey{}, fmt.Errorf("hotkey must include at least one modifier: %s", spec)
	}
	if vk == 0 {
		return ParsedHotkey{}, fmt.Errorf("hotkey must include a main key: %s", spec)
	}
	return ParsedHotkey{
		Modifiers: mods,
		VK:        vk,
		Display:   strings.Join(normParts, "+"),
	}, nil
}

func parseMainKey(tok string) (uint32, string, bool) {
	if len(tok) == 1 {
		ch := tok[0]
		if ch >= 'A' && ch <= 'Z' {
			return uint32(ch), tok, true
		}
		if ch >= '0' && ch <= '9' {
			return uint32(ch), tok, true
		}
	}
	if strings.HasPrefix(tok, "F") && len(tok) >= 2 && len(tok) <= 3 {
		var n int
		if _, err := fmt.Sscanf(tok[1:], "%d", &n); err == nil && n >= 1 && n <= 24 {
			return uint32(0x70 + n - 1), fmt.Sprintf("F%d", n), true
		}
	}
	switch tok {
	case "SPACE":
		return 0x20, "Space", true
	case "TAB":
		return 0x09, "Tab", true
	case "ESC", "ESCAPE":
		return 0x1B, "Esc", true
	case "INSERT", "INS":
		return 0x2D, "Insert", true
	case "DELETE", "DEL":
		return 0x2E, "Delete", true
	case "HOME":
		return 0x24, "Home", true
	case "END":
		return 0x23, "End", true
	case "PGUP", "PAGEUP":
		return 0x21, "PageUp", true
	case "PGDN", "PAGEDOWN":
		return 0x22, "PageDown", true
	case "PAUSE":
		return 0x13, "Pause", true
	}
	return 0, "", false
}

// IsAutostartEnabled 查询当前用户开机自启注册表状态。
func IsAutostartEnabled() bool {
	_, ok := win32.GetAutostartCommand(version.AppName)
	return ok
}

// SetAutostart 切换 HKCU Run 开机自启。
func SetAutostart(exePath string, enabled bool) error {
	if enabled {
		if exePath == "" {
			var err error
			exePath, err = os.Executable()
			if err != nil {
				return err
			}
		}
		cmd := fmt.Sprintf(`"%s"`, exePath)
		return win32.SetAutostartCommand(version.AppName, cmd, true)
	}
	return win32.SetAutostartCommand(version.AppName, "", false)
}
