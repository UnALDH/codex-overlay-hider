package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/UnALDH/codex-overlay-hider/windows/internal/config"
	"github.com/UnALDH/codex-overlay-hider/windows/internal/core"
	"github.com/UnALDH/codex-overlay-hider/windows/internal/ipc"
	"github.com/UnALDH/codex-overlay-hider/windows/internal/ledger"
	"github.com/UnALDH/codex-overlay-hider/windows/internal/logging"
	"github.com/UnALDH/codex-overlay-hider/windows/internal/mcp"
	"github.com/UnALDH/codex-overlay-hider/windows/internal/tray"
	"github.com/UnALDH/codex-overlay-hider/windows/internal/version"
)

// RunDaemon 启动带托盘/热键/IPC 的守护进程。
func RunDaemon() int {
	paths := config.DefaultPaths()
	logger, err := logging.New(paths.LogFile, logging.DefaultMaxBytes, logging.DefaultMaxBackups)
	if err != nil {
		return 1
	}
	defer logger.Close()

	cfg, err := config.LoadConfig(paths.ConfigFile)
	if err != nil {
		logger.Error("load config failed: %v", err)
		return 1
	}
	rules, err := config.LoadRules(paths.RulesFile)
	if err != nil {
		logger.Error("load rules failed: %v", err)
		return 1
	}
	store, err := ledger.Load(paths.LedgerFile)
	if err != nil {
		logger.Warn("load ledger had warning: %v", err)
	}
	backend := core.NewWin32Backend()
	eng := core.NewEngine(backend, paths, cfg, rules, store, logger)
	if err := tray.Run(paths, cfg, rules, eng, logger); err != nil {
		if err.Error() == "daemon_already_running" {
			return 0
		}
		logger.Error("daemon exited with error: %v", err)
		return 1
	}
	return 0
}

// RunMCPStdio 运行标准 IO MCP Server（不依赖终端窗口，适合 -H=windowsgui 直通管道）。
func RunMCPStdio(in io.Reader, out io.Writer) int {
	srv := mcp.NewServer(callToolViaIPC)
	if err := srv.Serve(in, out); err != nil {
		return 1
	}
	return 0
}

func elevatedDeniedStatus() version.StatusResponse {
	paths := config.DefaultPaths()
	cfg, _ := config.LoadConfigReadOnly(paths.ConfigFile)
	return version.StatusResponse{
		OK:                false,
		Running:           true,
		Enabled:           cfg.Enabled,
		State:             string(version.StateDegraded),
		Strategy:          string(cfg.Strategy),
		DegradedReason:    "elevation_required",
		ElevationRequired: true,
		Hotkey:            cfg.Hotkey,
		HotkeyRegistered:  false,
		Targets:           []version.TargetInfo{},
		UIAccessTargets:   []version.UIAccessTarget{},
		Version:           version.Version,
		Error:             "ipc_access_denied_daemon_elevated",
		Message:           "守护进程可能以管理员权限运行，请以相同权限运行 CLI 或通过托盘/热键控制",
		Autostart:         config.IsAutostartEnabled(),
	}
}

func callToolViaIPC(name string, _ map[string]any) (any, bool) {
	switch name {
	case "overlay_status":
		resp, err := ipc.Send("", ipc.Request{Cmd: "status"}, 1500*time.Millisecond)
		if err != nil {
			if errors.Is(err, ipc.ErrAccessDenied) {
				return elevatedDeniedStatus(), false
			}
			return offlineStatus("daemon_not_running"), true
		}
		return resp, resp.OK
	case "overlay_hide":
		resp, err := ipc.Send("", ipc.Request{Cmd: "hide"}, 2000*time.Millisecond)
		if err != nil {
			if errors.Is(err, ipc.ErrAccessDenied) {
				return elevatedDeniedStatus(), false
			}
			return offlineStatus(err.Error()), false
		}
		return resp, resp.OK
	case "overlay_show":
		resp, err := ipc.Send("", ipc.Request{Cmd: "show"}, 2000*time.Millisecond)
		if err != nil {
			if errors.Is(err, ipc.ErrAccessDenied) {
				return elevatedDeniedStatus(), false
			}
			return offlineStatus(err.Error()), false
		}
		return resp, resp.OK
	case "overlay_toggle":
		resp, err := ipc.Send("", ipc.Request{Cmd: "toggle"}, 2000*time.Millisecond)
		if err != nil {
			if errors.Is(err, ipc.ErrAccessDenied) {
				return elevatedDeniedStatus(), false
			}
			return offlineStatus(err.Error()), false
		}
		return resp, resp.OK
	case "overlay_restore":
		resp, err := ipc.Send("", ipc.Request{Cmd: "restore"}, 2000*time.Millisecond)
		if err != nil {
			if errors.Is(err, ipc.ErrAccessDenied) {
				return elevatedDeniedStatus(), false
			}
			// 守护未运行时离线通过四元组账本安全恢复。
			sum := offlineRestore()
			st := offlineStatus(fmt.Sprintf("offline_restore restored=%d skipped=%d errors=%d", sum.Restored, sum.Skipped, len(sum.Errors)))
			st.OK = len(sum.Errors) == 0
			return st, st.OK
		}
		return resp, resp.OK
	case "overlay_diagnose":
		resp, err := ipc.Send("", ipc.Request{Cmd: "diagnose"}, 2500*time.Millisecond)
		if err != nil {
			if errors.Is(err, ipc.ErrAccessDenied) {
				return elevatedDeniedStatus(), false
			}
			return offlineDiagnose(), true
		}
		return resp, resp.OK
	default:
		return offlineStatus("unknown_tool:" + name), false
	}
}

func offlineStatus(msg string) version.StatusResponse {
	paths := config.DefaultPaths()
	cfg, _ := config.LoadConfigReadOnly(paths.ConfigFile)
	state := version.StateIdle
	if !cfg.Enabled {
		state = version.StatePaused
	}
	return version.StatusResponse{
		OK:                true,
		Running:           false,
		Enabled:           cfg.Enabled,
		State:             string(state),
		Strategy:          string(cfg.Strategy),
		DegradedReason:    "",
		ElevationRequired: false,
		Hotkey:            cfg.Hotkey,
		HotkeyRegistered:  false,
		HotkeyError:       "",
		HiddenCount:       0,
		Targets:           []version.TargetInfo{},
		UIAccessTargets:   []version.UIAccessTarget{},
		PID:               0,
		Version:           version.Version,
		Message:           msg,
		Autostart:         config.IsAutostartEnabled(),
	}
}

func offlineRestore() ledger.RestoreSummary {
	paths := config.DefaultPaths()
	cfg, _ := config.LoadConfigReadOnly(paths.ConfigFile)
	cfg.Enabled = false
	_ = config.SaveConfig(paths.ConfigFile, cfg)
	store, _ := ledger.Load(paths.LedgerFile)
	return store.RestoreAll(core.NewWin32Backend())
}

func offlineDiagnose() core.DiagnosticsSnapshot {
	paths := config.DefaultPaths()
	// 严格只读：不创建默认 config/rules/log 文件，也不修改窗口或账本。
	cfg, _ := config.LoadConfigReadOnly(paths.ConfigFile)
	rules, _ := config.LoadRulesReadOnly(paths.RulesFile)
	store, ledgerErr := ledger.Load(paths.LedgerFile)
	eng := core.NewEngine(core.NewWin32Backend(), paths, cfg, rules, store, nil)
	snap := eng.DiagnoseOffline()
	if ledgerErr != nil {
		snap.HookErrors = append(snap.HookErrors, "ledger_load_error: "+ledgerErr.Error())
	}
	return snap
}

// RunCLI 运行控制台子系统 CLI，规范 stdout/stderr 与退出码。
func RunCLI(args []string, stdout, stderr io.Writer) int {
	jsonMode := false
	var cmd string
	var argVal string

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--json":
			jsonMode = true
		case "--help", "-h", "help":
			printHelp(stdout)
			return 0
		case "--version", "-v", "version":
			if jsonMode {
				writeJSON(stdout, map[string]any{"version": version.Version, "ok": true})
			} else {
				fmt.Fprintf(stdout, "%s %s\n", version.AppName, version.Version)
			}
			return 0
		case "--on":
			cmd = "hide"
		case "--off":
			cmd = "show"
		case "--status", "--hide", "--show", "--toggle", "--restore", "--diagnose", "--quit", "--reload":
			cmd = args[i][2:]
		case "--strategy":
			cmd = "set_strategy"
			if i+1 < len(args) {
				i++
				argVal = args[i]
			}
		case "--hotkey":
			cmd = "set_hotkey"
			if i+1 < len(args) {
				i++
				argVal = args[i]
			}
		case "--autostart":
			cmd = "set_autostart"
			if i+1 < len(args) {
				i++
				argVal = args[i]
			}
		case "--mcp-stdio":
			return RunMCPStdio(os.Stdin, stdout)
		default:
			fmt.Fprintf(stderr, "未知参数: %s\n", args[i])
			printHelp(stderr)
			return 2
		}
	}

	if cmd == "" {
		cmd = "status"
	}

	switch cmd {
	case "diagnose":
		resp, err := ipc.Send("", ipc.Request{Cmd: "diagnose"}, 2500*time.Millisecond)
		if err != nil {
			if errors.Is(err, ipc.ErrAccessDenied) {
				emitElevatedError(stdout, stderr, jsonMode)
				return 1
			}
			diag := offlineDiagnose()
			if jsonMode {
				writeJSON(stdout, diag)
			} else {
				fmt.Fprintf(stdout, "版本: %s | 守护状态: 未运行 | 完整性: %s | 策略: %s | 目标数: %d | 账本残留: %d\n",
					diag.Version, diag.SelfIntegrity, diag.Strategy, len(diag.Targets), diag.LedgerEntries)
			}
			return 0
		}
		if jsonMode {
			if resp.Diagnostics != nil {
				writeJSON(stdout, resp.Diagnostics)
			} else {
				writeJSON(stdout, resp)
			}
		} else {
			fmt.Fprintf(stdout, "版本: %s | 守护PID: %d | 状态: %s | 策略: %s | 目标数: %d | UIPI提权需求: %v\n",
				resp.Version, resp.PID, resp.State, resp.Strategy, len(resp.Targets), resp.ElevationRequired)
		}
		return 0

	case "restore":
		resp, err := ipc.Send("", ipc.Request{Cmd: "restore"}, 2500*time.Millisecond)
		if err != nil {
			if errors.Is(err, ipc.ErrAccessDenied) {
				emitElevatedError(stdout, stderr, jsonMode)
				return 1
			}
			sum := offlineRestore()
			st := offlineStatus(fmt.Sprintf("restored=%d skipped=%d errors=%d", sum.Restored, sum.Skipped, len(sum.Errors)))
			st.OK = len(sum.Errors) == 0
			emitStatus(stdout, st, jsonMode)
			if !st.OK {
				return 1
			}
			return 0
		}
		emitStatus(stdout, resp, jsonMode)
		if !resp.OK {
			return 1
		}
		return 0

	case "status":
		resp, err := ipc.Send("", ipc.Request{Cmd: "status"}, 1500*time.Millisecond)
		if err != nil {
			if errors.Is(err, ipc.ErrAccessDenied) {
				emitElevatedError(stdout, stderr, jsonMode)
				return 1
			}
			st := offlineStatus("daemon_not_running")
			emitStatus(stdout, st, jsonMode)
			return 0
		}
		emitStatus(stdout, resp, jsonMode)
		return 0

	case "set_strategy":
		if _, ok := version.ParseStrategy(argVal); !ok {
			fmt.Fprintf(stderr, "无效策略: %s（可选: auto|swp_hide|alpha|offscreen|legacy_rgn）\n", argVal)
			return 2
		}
		resp, err := ipc.Send("", ipc.Request{Cmd: "set_strategy", Strategy: argVal}, 2500*time.Millisecond)
		if err != nil {
			if errors.Is(err, ipc.ErrAccessDenied) {
				emitElevatedError(stdout, stderr, jsonMode)
				return 1
			}
			paths := config.DefaultPaths()
			cfg, _ := config.LoadConfig(paths.ConfigFile)
			cfg.Strategy = version.Strategy(argVal)
			if saveErr := config.SaveConfig(paths.ConfigFile, cfg); saveErr != nil {
				fmt.Fprintf(stderr, "保存策略失败: %v\n", saveErr)
				return 1
			}
			emitStatus(stdout, offlineStatus("strategy_saved_offline"), jsonMode)
			return 0
		}
		emitStatus(stdout, resp, jsonMode)
		if !resp.OK {
			return 1
		}
		return 0

	case "set_hotkey":
		parsed, err := config.ParseHotkey(argVal)
		if err != nil {
			fmt.Fprintf(stderr, "无效热键: %v\n", err)
			return 2
		}
		resp, err := ipc.Send("", ipc.Request{Cmd: "set_hotkey", Hotkey: parsed.Display}, 2500*time.Millisecond)
		if err != nil {
			if errors.Is(err, ipc.ErrAccessDenied) {
				emitElevatedError(stdout, stderr, jsonMode)
				return 1
			}
			paths := config.DefaultPaths()
			cfg, _ := config.LoadConfig(paths.ConfigFile)
			cfg.Hotkey = parsed.Display
			if saveErr := config.SaveConfig(paths.ConfigFile, cfg); saveErr != nil {
				fmt.Fprintf(stderr, "保存热键失败: %v\n", saveErr)
				return 1
			}
			emitStatus(stdout, offlineStatus("hotkey_saved_offline"), jsonMode)
			return 0
		}
		emitStatus(stdout, resp, jsonMode)
		if !resp.OK {
			return 1
		}
		return 0

	case "set_autostart":
		if argVal != "on" && argVal != "off" && argVal != "true" && argVal != "false" {
			fmt.Fprintf(stderr, "无效参数: %s（使用 on|off）\n", argVal)
			return 2
		}
		enabled := argVal == "on" || argVal == "true"
		exePath := findSiblingDaemonExe()
		if err := config.SetAutostart(exePath, enabled); err != nil {
			fmt.Fprintf(stderr, "设置开机自启失败: %v\n", err)
			return 1
		}
		resp, err := ipc.Send("", ipc.Request{Cmd: "status"}, 1000*time.Millisecond)
		if err != nil {
			if errors.Is(err, ipc.ErrAccessDenied) {
				emitElevatedError(stdout, stderr, jsonMode)
				return 1
			}
			emitStatus(stdout, offlineStatus(fmt.Sprintf("autostart=%v", enabled)), jsonMode)
			return 0
		}
		emitStatus(stdout, resp, jsonMode)
		return 0

	default:
		resp, err := ipc.Send("", ipc.Request{Cmd: cmd}, 2500*time.Millisecond)
		if err != nil {
			if errors.Is(err, ipc.ErrAccessDenied) {
				emitElevatedError(stdout, stderr, jsonMode)
				return 1
			}
			if jsonMode {
				st := offlineStatus("daemon_not_running")
				st.OK = false
				st.Error = fmt.Sprintf("daemon_not_running: %v", err)
				emitStatus(stdout, st, true)
			} else {
				fmt.Fprintf(stderr, "守护进程未运行或 IPC 超时: %v\n", err)
			}
			return 1
		}
		emitStatus(stdout, resp, jsonMode)
		if !resp.OK {
			return 1
		}
		return 0
	}
}

func emitElevatedError(stdout, stderr io.Writer, jsonMode bool) {
	st := elevatedDeniedStatus()
	if jsonMode {
		emitStatus(stdout, st, true)
		return
	}
	fmt.Fprintf(stderr, "%s (%s)\n", st.Message, st.Error)
}

func findSiblingDaemonExe() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	candidate := filepath.Join(filepath.Dir(exe), "codex-overlay-hider.exe")
	if _, err := os.Stat(candidate); err == nil {
		return candidate
	}
	return exe
}

func emitStatus(w io.Writer, st version.StatusResponse, jsonMode bool) {
	if jsonMode {
		writeJSON(w, st)
		return
	}
	fmt.Fprintf(w, "v%s | running=%v enabled=%v state=%s strategy=%s hidden=%d targets=%d elevation_required=%v\n",
		st.Version, st.Running, st.Enabled, st.State, st.Strategy, st.HiddenCount, len(st.Targets), st.ElevationRequired)
	if st.Message != "" {
		fmt.Fprintf(w, "message: %s\n", st.Message)
	}
	if st.Error != "" {
		fmt.Fprintf(w, "error: %s\n", st.Error)
	}
}

func writeJSON(w io.Writer, v any) {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func printHelp(w io.Writer) {
	fmt.Fprintf(w, `codex-overlay-hider-cli v%s - Codex 覆盖层隐藏器控制台工具

用法:
  codex-overlay-hider-cli [命令] [--json]

命令:
  --status                查看守护与覆盖层状态（默认）
  --hide / --on           开启覆盖层隐藏
  --show / --off          暂停隐藏并恢复窗口
  --toggle                切换开启/暂停
  --restore               通过四元组账本立即恢复全部受管窗口
  --diagnose              输出脱敏诊断快照
  --strategy <name>       切换策略 (auto|swp_hide|alpha|offscreen|legacy_rgn)
  --hotkey <spec>         修改全局热键（例如 Ctrl+Alt+H）
  --autostart <on|off>    开关开机自启动（HKCU Run）
  --reload                热重载 config.json 与 rules.json
  --quit                  优雅退出守护并恢复窗口
  --mcp-stdio             直通 stdio MCP Server
  --version               显示版本号
  --help                  显示本帮助
`, version.Version)
}
