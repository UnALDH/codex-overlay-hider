# Roadmap

本文档记录 `codex-overlay-hider` 的版本里程碑、验证边界与后续规划。

## 已完成里程碑

- **Windows v0.1**：基于 `ctypes` + `SetWinEventHook` + 兜底扫描的命令行原型。
- **Windows v0.2 / v0.2.1**：零依赖 Python 模块化、纯 Win32 托盘、命名管道 IPC、CLI 开关，并在历史版本实测兼容 `codex-computer-use.exe` 与 `codex-computer-use-swift.exe`（`WS_EX_NOREDIRECTIONBITMAP`）。
- **macOS MVP**：基于 SwiftPM 的原生菜单栏与 CLI 工程（零第三方依赖），在 `macos-latest` CI Runner 验证历史版本编译通过。
- **v0.3 / v0.3.1**：落地 Codex 本地 Marketplace 插件（4 工具 + 显式 Skill）、GitHub CI/Releases 双平台自动化发布与 `build_release_windows.ps1`。
- **v0.4.0（架构质变与双轨发布）**：
  - **Windows 原生零依赖双二进制（`windows/`，Go 1.24）**：产出免 Python 单文件守护 `codex-overlay-hider.exe`（`3.15 MB`，常驻实测 `13.02 MB`）与控制台 `codex-overlay-hider-cli.exe`（`3.02 MB`）；默认对 `NOREDIRECTIONBITMAP` 走 `SWP_HIDEWINDOW|SWP_ASYNCWINDOWPOS` 避免盲加 `WS_EX_LAYERED`；纳入 `Skydive.exe`（`uiAccess="true"`）与 `openai-skydive-taskbar.exe` 识别及 UIPI 显式 `DEGRADED(elevation_required)` 降级提示；四元组持久化原子 Restore Ledger；`SessionId + UserSID` SDDL 管道 + 并发超时保护；`MsgWaitForMultipleObjects` + 拓扑/电源/WTS/`TaskbarCreated` 事件；2MB×3 轮转脱敏日志；内置 `--mcp-stdio`。**已通过本机 `go vet`、`go test`（含 4 项真实 Win32 合成靶子像素/行为集成测试）及端到端冒烟验证。**
  - **macOS 洁净采集与加固（`macos/`，SwiftPM）**：新增 `ScreenCaptureKit` 洁净截图（PNG，macOS 14+ `SCScreenshotManager` / macOS 13 `SCStream` 回退）与 H.264 MP4 录屏；迁至 `0700` + `O_NOFOLLOW` 私有单实例锁；补充 `skydive` 变体识别、外置 `rules.json` 与 `CodexOverlayHiderCoreTests` 单测；`Info.plist` 升至 `0.4.0`（build `4`）。**静态检查通过；待 `macos-latest` CI 编译测试与真机实拍验证。**
  - **Codex 本地插件升级加固（`plugins/`）**：升至 `0.4.0`，扩展为 8 工具（含 `overlay_restore`、`overlay_diagnose`、`overlay_clean_capture`、`overlay_cleanup_ghost`）；原生二进制优先探测并跳过 `WindowsApps` 0 字节 / `AppExecLink` 别名；修复 Windows 守护进程互斥 flags；严格 JSON-RPC 1MB 行长限制、协议协商、路径脱敏与 `default_tools_approval_mode: "writes"`；新增默认未启用的 `hooks.example.json` 与 `scripts/install_codex_plugin.ps1`。**已通过 24 项插件单测与 WP1↔WP3 联调。**
  - **双轨 CI / Release 与完整性校验**：`ci.yml` 新增 Windows Go job 与 macOS `swift test`；`release.yml` 与 `scripts/build_release_windows.ps1` 产出双原生 exe + 旧 Python 根目录兜底包、macOS `.app`/CLI + 内置插件包及 **`SHA256SUMS.txt`**。

## 待验证事项（发布前/发布后诚实跟进）

1. **Windows 真实运行态回归**：在运行 Codex 的环境中实测 `Skydive.exe`（`uiAccess="true"` + WinUI3/DComp）与新版 `codex-computer-use-swift.exe` 的实际窗口属性、Medium IL vs 提权 UIPI 行为、隐藏后 Codex 自身 WGC 自截图/坐标/焦点无损性，以及多屏/异构 DPI/休眠/重启 `explorer.exe` 自愈。
2. **macOS CI 与 SIP 开启下真机实测**：确认 GitHub Actions `macos-latest` 通过 `swift build -c release && swift test`；在 macOS 13/14/15 真机验证 TCC 授权弹窗、`ScreenCaptureKit` 排窗实拍效果、MP4 录屏画质/丢帧与中断收尾。
3. **旧 Python 脚本去留评估**：在原生 Go 版经过多轮真实 Codex 回归后，再决定后续版本是否逐步将根目录旧 Python 迁至独立分支或归档。

## 后续规划（P2 生态终局）

- **代码签名与可信分发**：探索 Windows 代码签名证书 / macOS Developer ID 签名与公证、SBOM 生成，消除 SmartScreen / Gatekeeper 未知发布者提示。
- **规则抗漂移与跨平台 Schema 演进**：持续维护外置 `rules.json`，保持跨小版本 IPC / MCP JSON v1 向后兼容。
- **关于官方 `openai-curated-remote`**：本项目核心用途涉及隐藏 Codex `computer-use` 安全提示覆盖层，大概率无法通过官方远端市场审核，持续采用开源 Git 仓库 + 本地 Marketplace（配合 `scripts/install_codex_plugin.ps1`）自助注册方式分发。
