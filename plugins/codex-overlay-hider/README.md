# Codex Overlay Hider 插件说明（v0.4.0）

本目录是 `codex-overlay-hider` 的本地 Codex Marketplace 插件（stdio MCP Server + 显式 Skill）。插件严格遵循零侵入原则，不修改 Codex 客户端本体。

## 后端探测顺序

`scripts/overlay_mcp_server.py` 始终使用 `shell=False` 的参数列表并带有超时保护，优先调用原生二进制：

- **显式覆盖**：若设置了环境变量 `CODEX_OVERLAY_HIDER_BIN` 且文件有效（非空、无空字节），优先使用该路径。
- **Windows**：
  1. `windows/bin/codex-overlay-hider-cli.exe`、插件同级/上级目录及 `PATH` 中的 `codex-overlay-hider-cli.exe`；
  2. 同路径集合中的 `codex-overlay-hider.exe`；
  3. 仅在原生二进制均不存在时回退至旧版 `hider.py`（Windows 原生后端使用 `--hide` / `--show`，旧 `hider.py` 回退保留 `--on` / `--off`；解析 `python.exe` / `pythonw.exe` 时自动跳过 `WindowsApps` 下的 0 字节及重解析点 `AppExecLink` 商店别名）。
- **macOS**：
  1. 插件同级/上级目录、`macos/.build/release/codex-overlay-hider`、`macos/.build/debug/codex-overlay-hider` 及 `PATH` 中的 `codex-overlay-hider`。

## 安全策略与审批模式

- `.mcp.json` 将 `default_tools_approval_mode` 设为 `"writes"`：
  - 只读工具（`overlay_status`、`overlay_diagnose`，均标注 `readOnlyHint: true`）可自动放行；
  - 状态变更、写文件或终止辅助进程工具（`overlay_hide`、`overlay_show`、`overlay_toggle`、`overlay_restore`、`overlay_clean_capture`、`overlay_cleanup_ghost`）会触发用户确认。
- 若需避免在 Windows 上通过 `.mcp.json` 触发 `WindowsApps\python.exe` 0 字节别名，请确保真实 `python.exe` 在 `PATH` 中靠前位置，或在本地配置中将 `command` 改为真实 Python 路径（或将原生 `codex-overlay-hider-cli.exe` 配合 `CODEX_OVERLAY_HIDER_BIN` 使用）。
- `skills/overlay-hider/agents/openai.yaml` 保持 `allow_implicit_invocation: false`，防止日常对话误触隐藏。

## 可选本地 Hooks 示例（默认未启用）

本插件提供 [`hooks.example.json`](./hooks.example.json)（故意未命名为 `hooks.json`，**不会默认启用**），展示如何在本地通过 `SessionStart` 探测状态、`SessionEnd` 轻量恢复窗口。使用前请注意：

1. **公开插件市场限制**：Universal Directory 会忽略/剔除插件内 `hooks.json`，生命周期 Hook 仅适用于本地/手动安装并经用户在 `/hooks` 显式信任的配置。
2. **Windows CUA matcher 差异**：Windows 上部分 CUA 工具通道存在 Hook matcher 覆盖差异；若自行扩展 `PreToolUse` / `PostToolUse`，建议留意 `*` 通配符。
3. **非逐帧机制**：`SessionEnd` 仅适合执行轻量恢复命令（超时上限短），切勿依赖 Hook 执行逐帧窗口隐藏。
4. **路径适配**：示例默认调用 `PATH` 中的 `codex-overlay-hider-cli`；在 macOS 或非 `PATH` 环境下请替换为实际 CLI 绝对路径。

## UIPI 降级与 macOS 能力说明

- **Windows UIPI（`Skydive.exe`）**：部分新版 Codex 覆盖层进程（如 `Skydive.exe`）嵌入了 `uiAccess="true"`。普通（Medium IL）权限守护调用跨进程窗口 API 时可能返回 `elevation_required: true` 或 `degraded_reason`，此时需以管理员权限启动守护进程或先运行 `overlay_diagnose` 检查。
- **macOS**：默认开启 SIP 下不支持跨进程零侵入单窗隐藏。可调用 `overlay_clean_capture`（基于 `ScreenCaptureKit` 排除覆盖层的洁净截图 `.png` / 录屏 `.mp4`，`duration_seconds` 范围 `0.5–3600` 秒；若录屏时长超过 `.mcp.json` 默认 `tool_timeout_sec: 120`，请调高该值或直接调用 CLI）与 `overlay_cleanup_ghost`（清理残留辅助进程）。
