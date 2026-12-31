package config

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/UnALDH/codex-overlay-hider/windows/internal/version"
)

func TestLoadRulesRespectsUserRemovals(t *testing.T) {
	dir := t.TempDir()
	rulesPath := filepath.Join(dir, "rules.json")

	// 初次加载生成默认项，须包含 skydive.exe 与 openai-skydive-taskbar.exe。
	r1, err := LoadRules(rulesPath)
	if err != nil {
		t.Fatalf("LoadRules initial failed: %v", err)
	}
	if !slices.Contains(r1.TargetProcesses, "skydive.exe") {
		t.Fatalf("default rules missing skydive.exe: %+v", r1.TargetProcesses)
	}
	if !slices.Contains(r1.TargetProcesses, "openai-skydive-taskbar.exe") {
		t.Fatalf("default rules missing openai-skydive-taskbar.exe: %+v", r1.TargetProcesses)
	}

	// 用户手动删除某个默认目标并清空一个排除项，重新加载时绝不可强行补回。
	r1.TargetProcesses = []string{"custom-overlay.exe"}
	r1.ExcludeClassNames = []string{}
	r1.DisabledProcesses = []string{"skydive.exe"}
	if err := SaveRules(rulesPath, r1); err != nil {
		t.Fatalf("SaveRules failed: %v", err)
	}

	r2, err := LoadRules(rulesPath)
	if err != nil {
		t.Fatalf("LoadRules reload failed: %v", err)
	}
	if len(r2.TargetProcesses) != 1 || r2.TargetProcesses[0] != "custom-overlay.exe" {
		t.Fatalf("LoadRules forcibly restored removed target processes: %+v", r2.TargetProcesses)
	}
	if len(r2.ExcludeClassNames) != 0 {
		t.Fatalf("LoadRules forcibly restored removed exclude class names: %+v", r2.ExcludeClassNames)
	}
	if !slices.Contains(r2.DisabledProcesses, "skydive.exe") {
		t.Fatalf("disabled_processes lost: %+v", r2.DisabledProcesses)
	}
}

func TestConfigAtomicWriteAndReload(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")

	cfg, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}
	if cfg.Strategy != version.StrategyAuto {
		t.Fatalf("expected default strategy auto, got %s", cfg.Strategy)
	}
	cfg.Strategy = version.StrategySWPHide
	cfg.Hotkey = "Ctrl+Shift+F10"
	cfg.Enabled = false
	if err := SaveConfig(cfgPath, cfg); err != nil {
		t.Fatalf("SaveConfig failed: %v", err)
	}
	reloaded, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig reload failed: %v", err)
	}
	if reloaded.Strategy != version.StrategySWPHide || reloaded.Hotkey != "Ctrl+Shift+F10" || reloaded.Enabled {
		t.Fatalf("unexpected reloaded config: %+v", reloaded)
	}
	// 确认未残留临时文件。
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("expected only config.json, found %d files", len(entries))
	}
}

func TestParseHotkey(t *testing.T) {
	hk, err := ParseHotkey("ctrl + alt + h")
	if err != nil {
		t.Fatalf("ParseHotkey valid failed: %v", err)
	}
	if hk.Display != "Ctrl+Alt+H" || hk.VK != 'H' {
		t.Fatalf("unexpected parsed hotkey: %+v", hk)
	}
	for _, bad := range []string{"", "H", "Ctrl+", "Ctrl+Alt+A+B", "Ctrl+UnknownKey"} {
		if _, err := ParseHotkey(bad); err == nil {
			t.Fatalf("expected error for invalid hotkey %q", bad)
		}
	}
}
