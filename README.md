# codex-overlay-hider

零侵入隐藏 Codex Computer Use 的**蓝色边框（display overlay）**和**虚拟鼠标（cursor overlay）**，不修改 Codex 的任何文件，完整地保留其逻辑与能力。

## 做这个项目的原因

平时让 Codex 帮忙截图时，蓝框和虚拟鼠标太显眼、别人一眼就能看出来，所以做了这个零侵入小工具。

## 当前支持状态

- **Windows（v0.2.1 / v0.3）**：零第三方依赖 Python 标准库（`ctypes` + Win32 API），**已实测支持 `codex-computer-use.exe` 和 `codex-computer-use-swift.exe`（含 `WS_EX_NOREDIRECTIONBITMAP` 覆盖层隐藏）**，提供系统托盘图标开关、全局热键、命名管道 IPC 与 CLI 控制。
- **macOS（MVP）**：[`macos/`](macos/) 提供基于 Swift Package Manager 的原生菜单栏与 CLI 工程（零第三方依赖），由 GitHub Actions `macos-latest` runner 验证真实编译。受默认开启 SIP 与 WindowServer 限制，目前采用公开 API 安全模式（检测覆盖层、清理残留光标辅助进程、导出录屏排除 `CGWindowID`）。
- **Codex 客户端本地插件（v0.3）**：仓库内置本地 Marketplace（`.agents/plugins/marketplace.json`）与零依赖 Python stdio MCP 服务（`plugins/codex-overlay-hider/`），支持在 Codex 对话中直接调用开关工具。
- **GitHub CI / Releases**：`.github/workflows/ci.yml` 与 `release.yml` 提供 Windows / macOS 双平台自动化构建与分包发布。

---

## 使用方法：

### 1. 怎么选下载包（GitHub Releases）

前往本仓库的 **Releases** 页面，按你的系统选择对应的压缩包：

| 平台 | 文件名 | 说明 |
| --- | --- | --- |
| **Windows** | `codex-overlay-hider-windows-*.zip` | 免编译便携包（需要本机已安装 Python 3），内含全部 `.py`、`.bat` 启动脚本以及 Codex 本地插件目录 |
| **macOS** | `codex-overlay-hider-macos-*.zip` | 原生 Swift 构建包（含 `CodexOverlayHider.app` / `CodexOverlayHiderApp` 与 `codex-overlay-hider` CLI）；也可从源码 `macos/` 自行构建 |

### 2. Windows 使用步骤

1. **解压** `codex-overlay-hider-windows-*.zip` 到任意无权限限制目录（或直接克隆本仓库）。
2. **启动**：
   - 双击 **`start_silent.bat`**（推荐，后台无黑框运行，自动在系统托盘显示图标）；
   - 或双击 **`start_debug.bat`**（保留命令行窗口，方便查看实时日志）。
3. **日常开关**：
   - **系统托盘图标**：**左键单击**一键开启/暂停隐藏；**右键菜单**提供开启/暂停、强力模式（`--aggressive`）、退出并恢复。
   - **全局热键**：如已启用热键配置，默认按 **`Ctrl+Alt+H`** 一键切换隐藏状态。
4. **停止并恢复窗口**：
   - 双击 **`stop.bat`**（优先发送 `--quit` 通知运行中实例优雅恢复全部窗口，超时后再兜底结束进程），或直接在托盘图标右键选择**退出并恢复**。

**常用 CLI 参数表（在仓库/解压目录打开 PowerShell 或 CMD 运行）：**

| 命令 | 作用 |
| --- | --- |
| `python hider.py --on` | 开启隐藏（通知运行中的守护实例） |
| `python hider.py --off` | 暂停隐藏并恢复蓝框与虚拟鼠标（保留托盘与守护） |
| `python hider.py --toggle` | 切换当前隐藏状态 |
| `python hider.py --status` | 查看守护进程是否运行、当前启用状态与已隐藏窗口数 |
| `python hider.py --quit` | 优雅退出守护进程并恢复所有已记录窗口 |
| `python hider.py --list` | 查看当前检测到的目标进程与覆盖层窗口详情 |
| `python hider.py --aggressive` | 强力模式启动（额外调用 `ShowWindow(SW_HIDE)`） |

> 兼容提示：旧参数 `--once`、`--restore`、`--all-visible`、`--interval`、`--quiet`、`--process` 仍保持可用。

### 3. macOS 使用步骤

1. **获取或构建**：
   - 直接下载并解压 `codex-overlay-hider-macos-*.zip`；
   - 或在 macOS 13+（Xcode 15+ / Swift 5.9+ Command Line Tools）上从源码构建：
     ```bash
     cd macos
     swift build -c release
     ```
2. **授予隐私权限（TCC）**：
   - 前往 **系统设置 → 隐私与安全性**，按需为应用/终端授予：
     - **屏幕与系统音频录制**（用于读取 `kCGWindowName` 窗口标题元数据）；
     - **辅助功能**（用于检查与辅助管理标准窗口状态）。
3. **启动**：
   - **菜单栏应用**：运行 `CodexOverlayHider.app` 或执行 `swift run CodexOverlayHiderApp`；
   - **命令行工具**：
     ```bash
     swift run codex-overlay-hider --status    # 查看后端能力与权限状态
     swift run codex-overlay-hider --list      # 列出当前在屏疑似覆盖层窗口
     swift run codex-overlay-hider --cleanup   # 优雅清理残留 SkyComputerUseService（处理幽灵光标）
     ```

> **macOS 重要限制说明（SIP / WindowServer）**：
> 在**默认开启 SIP** 的标准 macOS 上，第三方工具**无法像 Windows 的 `SetLayeredWindowAttributes` + `SetWindowRgn` 那样零侵入地把其他进程的单个悬浮覆盖层窗口设为透明或裁剪掉**（跨进程 `SLSSetWindowAlpha` / `SLSOrderWindow` 受 WindowServer 权限、Entitlements 与 SIP 强约束）。因此 macOS MVP 严格保持公开 API 安全模式，用于覆盖层探测、清理残留光标辅助进程，以及导出可供 `ScreenCaptureKit`（`SCContentFilter(display:excludingWindows:)`）在**自定义录屏流**中排除的 `CGWindowID`。详见 [`macos/README.md`](macos/README.md)。

### 4. Codex 客户端本地插件使用方法

如果你希望在 Codex 对话内直接开关隐藏状态，可以注册仓库内置的本地 Marketplace 插件（零第三方依赖，通过 stdio MCP 转发到本机 `hider.py` / macOS CLI）：

1. 打开 `~/.codex/config.toml`（Windows 下为 `%USERPROFILE%\.codex\config.toml`），添加：
   ```toml
   [marketplaces.codex-overlay-hider]
   source_type = "local"
   source = "<你的仓库或解压目录绝对路径>"

   [plugins."codex-overlay-hider@codex-overlay-hider"]
   enabled = true
   ```
2. 重启 Codex 客户端后，即可在对话中通过 MCP 工具或显式调用 Skill（`@overlay-hider`）控制：
   - `overlay_hide`：开启覆盖层隐藏（Windows 下支持 `start_if_stopped=true` 自动在后台拉起无黑框守护）
   - `overlay_show`：暂停隐藏并恢复蓝框与虚拟鼠标
   - `overlay_toggle`：切换当前隐藏状态
   - `overlay_status`：查询运行状态、启用状态与窗口统计

> **提示**：由于官方 `openai-curated-remote` 对涉及隐藏 Codex 自身 `computer-use` 安全提示覆盖层的插件大概率存在安全审核限制，该插件仅以开源本地 Marketplace 形式分发。

### 5. 常见问题排查

- **查看运行日志（Windows）**：检查 `%APPDATA%\codex-overlay-hider\hider.log`（或直接双击 `start_debug.bat` 前台查看实时输出）。
- **蓝框或虚拟鼠标未被隐藏 / 疑似有漏网窗口**：运行 `python hider.py --list`，确认 `codex-computer-use.exe` 或 `codex-computer-use-swift.exe` 的窗口类名、样式（如 `WS_EX_NOREDIRECTIONBITMAP`）和尺寸是否被命中。
- **个别新版本覆盖层使用无痕模式仍可见**：尝试使用强力模式启动：
  ```powershell
  python hider.py --aggressive
  ```
  或在系统托盘右键菜单中切换强力模式。
- **停止后托盘图标残留**：鼠标滑过托盘区域即可刷新，或用 `python hider.py --status` 确认进程已退出。

---

## 项目结构

- 根目录（Windows）：`hider.py`、`win32_api.py`、`matcher.py`、`core.py`、`ipc.py`、`tray.py`、`config.py` 及 `.bat` 脚本
- [`macos/`](macos/)（macOS）：Swift Package Manager 原生菜单栏与 CLI 工程
- `.agents/plugins/` 与 `plugins/codex-overlay-hider/`：Codex 本地 Marketplace 插件、MCP 服务与 Skill
- `.github/workflows/` 与 `scripts/`：GitHub CI / Releases 自动化构建与打包脚本
- [`ROADMAP.md`](ROADMAP.md)：版本里程碑与后续规划
- [`LICENSE`](LICENSE)：MIT License

## 开源协议

本项目基于 [MIT License](LICENSE) 开源。
