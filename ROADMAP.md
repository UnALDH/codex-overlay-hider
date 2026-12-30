# Roadmap

本文档记录 `codex-overlay-hider` 的后续规划与平台/生态边界说明。

## 已完成里程碑

- **Windows v0.1**：基于 `ctypes` + `SetWinEventHook` + 兜底扫描的命令行无痕隐藏原型。
- **Windows v0.2**：零依赖 Python 模块化升级，引入纯 Win32 `Shell_NotifyIconW` 系统托盘图标、本地命名管道 IPC 与 CLI 开关（`--on` / `--off` / `--toggle` / `--status` / `--quit`）、幂等隐藏与安全恢复。
- **macOS MVP（源码已落地，待真机编译验证）**：`macos/` 下的 Swift Package Manager 工程（`CodexOverlayHiderCore`、`codex-overlay-hider`、`CodexOverlayHiderApp`），明确标注默认 SIP 限制与公开 API 边界。

## 近期规划

### 1. Windows 体验增强
- 完善全局热键配置（如 `RegisterHotKey` 默认 `Ctrl+Alt+H`、冲突检测与配置文件持久化）。
- 根据真实 Codex 版本更新，持续校准 `codex-computer-use.exe` 覆盖层匹配规则与 DirectComposition 重建兜底。
- 可选开机自启（`HKCU\...\Run`）与托盘状态提示优化。

### 2. macOS 真机验证与完善
- 在 macOS 13+/14+ 真机上完成 `swift build` 与菜单栏应用签名测试。
- 实测不同 Codex macOS 版本下 `SkyComputerUseService` / `@oai/sky` 覆盖层窗口的 `kCGWindowLayer` 与 `kCGWindowOwnerPID` 特征。
- 补充 `ScreenCaptureKit`（`SCContentFilter(display:excludingWindows:)`）示例，服务于需要录制/演示且不想露出覆盖层的场景。

### 3. 本地 Codex Marketplace 插件封装（重点）

基于对本机 OpenAI Codex 客户端插件规范的实测调研，Codex 插件规范目前**没有原生插件设置页、自定义 UI 面板、工具栏 Toggle 或快捷键字段**，但支持通过 **MCP + Skill** 作为对话内配套控制入口，与外部托盘/热键互补。

#### 计划目录结构
```text
.agents/
└── plugins/
    └── marketplace.json            # 本地 marketplace 清单
plugins/
└── codex-overlay-hider/
    ├── .codex-plugin/
    │   └── plugin.json             # 插件元数据（interface / skills / mcpServers）
    ├── .mcp.json                   # 本地 stdio MCP server 声明
    ├── scripts/                    # 转发到本地 hider.py IPC 的 MCP server
    └── skills/
        └── overlay-hider/
            ├── SKILL.md            # 使用说明与触发条件
            └── agents/
                └── openai.yaml     # display_name / short_description / icon_small
```

#### `marketplace.json` 规划字段
- `name`: 本地 marketplace 名称（如 `codex-overlay-hider-local`）
- `interface`: `{ "displayName": "Codex Overlay Hider" }`
- `plugins[]`: 声明 `source: { "source": "local", "path": "./plugins/codex-overlay-hider" }`、`policy: { "installation": "AVAILABLE", "authentication": "ON_INSTALL" }`、`category: "Productivity"`

#### `plugin.json` 与 `.mcp.json` 规划
- `plugin.json` 声明 `name`、`version`、`description`、`skills: "./skills/"`、`mcpServers: "./.mcp.json"` 以及 `interface`（`displayName`、`shortDescription`、`logo`、`defaultPrompt` 等）。
- `.mcp.json` 注册本地 stdio MCP server，暴露 4 个运行期控制工具（直接复用现有 IPC/CLI）：
  - `overlay_hide`：开启覆盖层隐藏
  - `overlay_show`：暂停隐藏并恢复窗口
  - `overlay_toggle`：切换当前隐藏状态
  - `overlay_status`：查询守护进程、隐藏开关、强力模式与已隐藏窗口数量
- 配合 `skills/overlay-hider/agents/openai.yaml` 提供显式 `@` 调用入口（可按需设 `policy.allow_implicit_invocation: false`）。
- 注册方式：用户在 `~/.codex/config.toml` 添加：
  ```toml
  [marketplaces.codex-overlay-hider-local]
  source_type = "local"
  source = '<仓库绝对路径>'

  [plugins."codex-overlay-hider@codex-overlay-hider-local"]
  enabled = true
  ```

#### 关于官方 `openai-curated-remote` 的现实限制
- 本机实测可见官方 curated 市场（`openai-curated-remote`）虽收录了部分第三方开源插件，但远端安装受控（带 `.codex-remote-plugin-install.json`、`remote_plugin_id` 与内部 `publicationPolicy` 等字段，且要求隐私政策/服务条款/支持 URL 等审核元数据）。
- 本机 Codex 客户端实测仅见到 `source_type = "local"` 的本地 marketplace 配置，未见公开提交流程说明。
- **本项目核心能力是隐藏 Codex 自身 `computer-use` 的安全提示覆盖层（蓝色边框与虚拟鼠标），大概率无法通过官方 `openai-curated-remote` 的安全审核**。
- 因此，插件分发路径明确采用 **开源 Git 仓库 + 本地 marketplace 自助注册**，不以进入官方 curated 市场为目标。
