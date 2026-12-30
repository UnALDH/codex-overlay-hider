# Roadmap

本文档记录 `codex-overlay-hider` 的版本里程碑、后续规划与平台/生态边界说明。

## 已完成里程碑

- **Windows v0.1**：基于 `ctypes` + `SetWinEventHook` + 兜底扫描的命令行无痕隐藏原型。
- **Windows v0.2**：零依赖 Python 模块化升级，引入纯 Win32 `Shell_NotifyIconW` 系统托盘图标、本地命名管道 IPC 与 CLI 开关（`--on` / `--off` / `--toggle` / `--status` / `--quit`）、幂等隐藏与安全恢复。
- **Windows v0.2.1（Swift 后端修复实测有效）**：已实测兼容 `codex-computer-use.exe` 与 `codex-computer-use-swift.exe` 双后端，修复并验证 `WS_EX_NOREDIRECTIONBITMAP` 覆盖层隐藏逻辑。
- **macOS MVP（源码已落地，CI 编译验证）**：`macos/` 下的 Swift Package Manager 工程（`CodexOverlayHiderCore`、`codex-overlay-hider`、`CodexOverlayHiderApp`），明确标注默认开启 SIP 的限制与公开 API 边界；**macOS 真实编译通过 GitHub Actions `macos-latest` runner 验证**。
- **v0.3（Codex 本地 Marketplace 插件 + GitHub CI/Releases 工作流）**：
  - 封装本地 Marketplace（`.agents/plugins/marketplace.json`）与插件包（`plugins/codex-overlay-hider/`）：包含 `.codex-plugin/plugin.json`、`.mcp.json`、零依赖 Python stdio MCP 服务（`overlay_status` / `overlay_hide` / `overlay_show` / `overlay_toggle`）以及显式调用 Skill（`skills/overlay-hider/`，`allow_implicit_invocation: false`）。
  - 搭建 `.github/workflows/ci.yml`（Windows 单测与 `py_compile` + macOS `swift build -c release`）与 `.github/workflows/release.yml`（tag `v*` / 手动触发双平台分包发布到 GitHub Releases）。
  - 提供 `scripts/build_release_windows.ps1` 构建干净的 Windows 便携包。

## 近期与后续规划

### 1. Windows 体验增强
- 完善全局热键自定义与冲突提示（基于 `RegisterHotKey` 与 `%APPDATA%\codex-overlay-hider\config.json`）。
- 持续跟进 Codex 版本更新，校准 `codex-computer-use.exe` / `codex-computer-use-swift.exe` 覆盖层匹配规则与 DirectComposition / 重建兜底。
- 可选开机自启（`HKCU\...\Run`）与托盘气泡提示优化。

### 2. macOS 体验与实机回归
- 持续观察 GitHub Actions `macos-latest` runner 的构建结果，按 CI 日志及时修复 Swift 编译或打包细节。
- 在 macOS 13+/14+ 实机环境下校准不同 Codex 版本下 `SkyComputerUseService` / `@oai/sky` 覆盖层窗口的 `kCGWindowLayer` 与 `kCGWindowOwnerPID` 特征。
- 补充 `ScreenCaptureKit`（`SCContentFilter(display:excludingWindows:)`）示例，服务于需要录制/演示且不想露出覆盖层的场景。

### 3. Codex 插件生态说明

基于对本机 OpenAI Codex 客户端插件规范的实测调研，Codex 插件规范目前**没有原生插件设置页、自定义 UI 面板、工具栏 Toggle 或快捷键字段**，但支持通过 **MCP + Skill** 作为对话内配套控制入口，与外部托盘/热键互补。

#### 已落地的插件目录结构
```text
.agents/
└── plugins/
    └── marketplace.json            # 本地 marketplace 清单
plugins/
└── codex-overlay-hider/
    ├── .codex-plugin/
    │   └── plugin.json             # 插件元数据（interface / skills / mcpServers）
    ├── .mcp.json                   # 本地 stdio MCP server 声明
    ├── scripts/
    │   └── overlay_mcp_server.py   # 转发到本地 hider.py / macOS CLI 的 MCP server
    └── skills/
        └── overlay-hider/
            ├── SKILL.md            # 使用说明与触发条件
            └── agents/
                └── openai.yaml     # display_name / short_description / icon_small
```

#### 关于官方 `openai-curated-remote` 的现实限制
- 本机实测可见官方 curated 市场（`openai-curated-remote`）虽收录了部分第三方开源插件，但远端安装受控（带 `.codex-remote-plugin-install.json`、`remote_plugin_id` 与内部 `publicationPolicy` 等字段，且要求隐私政策/服务条款/支持 URL 等审核元数据）。
- 本机 Codex 客户端实测仅见到 `source_type = "local"` 的本地 marketplace 配置，未见公开提交流程说明。
- **本项目核心能力是隐藏 Codex 自身 `computer-use` 的安全提示覆盖层（蓝色边框与虚拟鼠标），大概率无法通过官方 `openai-curated-remote` 的安全审核**。
- 因此，插件分发路径明确采用 **开源 Git 仓库 + 本地 marketplace 自助注册**，不以进入官方 curated 市场为目标。
