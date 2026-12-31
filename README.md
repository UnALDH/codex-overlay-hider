# codex-overlay-hider (v0.4.0)

零侵入隐藏 Codex Computer Use 的**蓝色边框（display overlay）**和**虚拟鼠标（cursor overlay）**，不修改 Codex 客户端的任何文件或签名，也不关闭 macOS SIP。

## v0.4.0 核心升级

- **Windows 免 Python 原生单文件双二进制（Go 零依赖）**：
  - `codex-overlay-hider.exe`（约 `3.15 MB`，GUI 子系统零黑框，常驻内存实测约 `13.0 MB`，托盘 + 热键 + `--mcp-stdio` 直通管道）；
  - `codex-overlay-hider-cli.exe`（约 `3.02 MB`，Console 子系统，规范输出 JSON v1 与退出码）。
  - 双轨兼容：发布包同时原位保留旧版 Python 脚本与 `.bat`，方便过渡回退。
- **目标扩展与 UIPI 降级提示**：纳入 **`Skydive.exe`**（`uiAccess="true"` / WinUI3 + DirectComposition）与 `openai-skydive-taskbar.exe` 识别；当 Medium IL 进程被 Windows UIPI 拦截时，显式进入 `DEGRADED` 并返回 `elevation_required: true` 与提权提示（拒绝静默失败）。
- **四元组持久化 Restore Ledger**：基于 `(hwnd, pid, proc_start_time, class_name)` 记录原始样式/区域/可见态，支持强杀/异常退出后安全对账恢复并防 HWND 复用误显。
- **macOS `ScreenCaptureKit` 内置洁净采集**：在默认开启 SIP 的 macOS 13+ 上提供内置**洁净截图（PNG）**与**洁净录屏（H.264 MP4）**（macOS 14+ 用 `SCScreenshotManager`，macOS 13 回退 `SCStream`），并迁至用户私有单实例锁与支持外置 `rules.json`。
- **加固版 Codex 本地插件（8 个工具）**：优先探测原生 CLI/GUI（缺失时回退旧 `hider.py`），启用 `default_tools_approval_mode: "writes"`，新增 `scripts/install_codex_plugin.ps1`（备份后幂等注册/卸载）与默认未启用的 `hooks.example.json`。
- **供应链与完整性校验**：Release 产物附带 `SHA256SUMS.txt` 供用户校验压缩包完整性。

## 验证状态（诚实声明）

| 维度 | 当前状态 | 说明 |
| --- | --- | --- |
| Windows Go 核心编译与单测 | **已本机实测** | `go vet ./...`、`go test -v -count=1 ./...` 全绿；含 4 项真实 Win32 合成靶子像素/行为集成测试（Layered `BitBlt` `4900→0→4900`、`NOREDIRECTIONBITMAP` 走 `swp_hide` 不加 `WS_EX_LAYERED`、乒乓退避、四元组防复用恢复） |
| 双原生 exe 冒烟与 WP1↔WP3 联调 | **已本机实测** | CLI 离线 JSON v1、守护启停/热键/IPC（`13.02 MB` WorkingSet）、`overlay_mcp_server.py` 探测与调用真实 `codex-overlay-hider-cli.exe` 通过 |
| Codex 插件与旧 Python 回归 | **已本机实测** | `tests/test_plugin_mcp.py`（24 项）与 `tests/test_windows_v02.py` 全绿；`scripts/install_codex_plugin.ps1` 仅在临时文件完成闭环演练 |
| 真实 `Skydive.exe` / 新版 `codex-computer-use-swift.exe` | **待真机验证** | 本机采集时无 Codex 覆盖层运行；真实 UIPI 拦截/提权行为、WGC 自截图与坐标/焦点回归、多屏/异构 DPI/休眠/重启 `explorer.exe` 需在运行态实机验证 |
| macOS Swift 构建、单测与实拍 | **待 CI / 真机验证** | 当前开发机为 Windows（无 Swift 编译器）；待 `macos-latest` CI 跑通 `swift build -c release && swift test`，并在开启 SIP 的 macOS 13/14/15 真机实测 TCC 弹窗与 `ScreenCaptureKit` 排窗效果 |
| Windows / macOS 代码签名 | **未签名** | 当前构建无商业代码签名与 Apple 公证；Windows 首次运行可能弹出 SmartScreen“未知发布者”提示，macOS 需在系统设置手动放行 |

---

## 快速开始

### 1. 选择并校验 Release 包

前往 GitHub **Releases** 下载对应平台压缩包及 `SHA256SUMS.txt`：

| 平台 | 文件名 | 说明 |
| --- | --- | --- |
| **Windows** | `codex-overlay-hider-windows-*.zip` | 免 Python 原生双 exe（`codex-overlay-hider.exe` + `codex-overlay-hider-cli.exe`）+ 插件与安装脚本 + 根目录旧版 Python 双轨兜底 |
| **macOS** | `codex-overlay-hider-macos-*.zip` | `CodexOverlayHider.app`（`0.4.0`）+ `codex-overlay-hider` CLI + 本地插件与 `README.md` |

校验下载包完整性：

```powershell
# Windows (PowerShell)
Get-FileHash .\codex-overlay-hider-windows-v0.4.0.zip -Algorithm SHA256
# 对照 SHA256SUMS.txt 中对应行的 64 位小写哈希
```

```bash
# macOS
shasum -a 256 -c SHA256SUMS.txt --ignore-missing
```

### 2. Windows 原生版（推荐，免安装 Python）

1. 解压 `codex-overlay-hider-windows-*.zip` 到无权限限制目录。
2. 双击 **`codex-overlay-hider.exe`**（无黑框后台常驻，托盘左键一键开启/暂停，右键切换策略/强力/退出并恢复；默认全局热键 `Ctrl+Alt+H`）。
3. 常用控制台命令（在解压目录打开 PowerShell）：

```powershell
.\codex-overlay-hider-cli.exe --status --json       # 查看守护状态、隐藏数与 UIPI 降级信息
.\codex-overlay-hider-cli.exe --hide                # 开启隐藏（兼容别名 --on）
.\codex-overlay-hider-cli.exe --show                # 暂停隐藏并恢复（兼容别名 --off）
.\codex-overlay-hider-cli.exe --toggle              # 切换开启/暂停
.\codex-overlay-hider-cli.exe --restore             # 按四元组恢复账本安全恢复全部窗口
.\codex-overlay-hider-cli.exe --diagnose --json     # 导出脱敏诊断快照
.\codex-overlay-hider-cli.exe --strategy auto       # 可选: auto|swp_hide|alpha|offscreen|legacy_rgn
.\codex-overlay-hider-cli.exe --hotkey "Ctrl+Alt+H" # 修改全局热键
.\codex-overlay-hider-cli.exe --autostart on        # 开关 HKCU Run 开机自启
.\codex-overlay-hider-cli.exe --quit                # 优雅退出并恢复窗口
```

> **UIPI 提示**：若 `--status` / `--diagnose` 返回 `elevation_required: true`，表示检测到高完整性目标（如嵌入 `uiAccess="true"` 的 `Skydive.exe`）。详情与应对步骤见下方 **「Skydive.exe 与 UIPI 权限限制」** 专节；**注意：当前尚未在真实运行态 `Skydive.exe` 上完成实测。**

> **旧版 Python 双轨兜底**：解压根目录仍原位保留 `hider.py`、`start_silent.bat`、`start_debug.bat`、`stop.bat`（需本机安装真实 Python 3，注意避开 `WindowsApps\python.exe` 0 字节商店别名）。

### 3. `Skydive.exe` 与 UIPI 权限限制（Windows）

新版 Codex 客户端引入了独立覆盖层进程，其技术特征与权限壁垒与旧版不同：

1. **别名关系**：`openai-skydive-taskbar.exe` 是 **`Skydive.exe`** 的已知别名/变体，v0.4.0 已同时纳入匹配规则。
2. **技术架构**：`Skydive.exe` 采用 **`Swift + WinUI 3 + DirectComposition + MAGNIFICATION.dll`**（伴随资源含 `CUACursor.tiff` 与 `CursorOverlay`、`SetWindowDisplayAffinity`、`Windows.Graphics.Capture` 特征），不再是传统的单一分层窗口。
3. **`uiAccess="true"` 带来的 UIPI 壁垒与命名管道边界**：
   - `Skydive.exe` 内嵌清单声明了 `uiAccess="true"`，运行于更高 UIPI 完整性层级。普通（Medium IL）权限守护进程对其调用 `SetWindowPos` / `SetWindowLongPtr` 时，会被 Windows UIPI 拦截返回 `ERROR_ACCESS_DENIED (5)` 或在异步模式下静默丢弃。
   - **安全边界说明**：若你以管理员（High IL）权限启动 `codex-overlay-hider.exe`，其命名管道按安全原则默认受 Windows MIC `NO_WRITE_UP` 保护（拒绝向普通权限进程开放提权控制口子）。此时普通权限的 CLI 或 Codex 插件 MCP 会收到 `ipc_access_denied_daemon_elevated` 错误（而非静默假报未运行）。
4. **应对步骤**：
   1. 先执行诊断查看是否命中高完整性目标：
      ```powershell
      .\codex-overlay-hider-cli.exe --diagnose --json
      ```
      重点关注输出中的 `ui_access_targets` 与 `elevation_required` 字段。
   2. 若需尝试隐藏受 UIPI 保护的目标，请右键**以管理员身份运行** `codex-overlay-hider.exe`，并使用**托盘 / 全局热键**控制，或**同样以管理员权限**运行 CLI / Codex 客户端来调用 MCP。
   3. 若你不愿提权，则受 UIPI 保护的 `Skydive.exe` 覆盖层无法被普通权限进程隐藏（守护会保持 `DEGRADED` 状态并显式提示，而非假报成功）。
5. **实测状态诚实声明**：由于本轮开发与验证环境未运行 Codex 客户端及 `Skydive.exe`，以上适配基于对本机已安装客户端静态二进制/清单的分析与 Win32 合成靶子测试；**真实运行态 `Skydive.exe` 的窗口属性、UIPI 拦截/提权效果及 Codex 自身 WGC 截图无损性均尚未实测，待真机验证。**

### 4. macOS 原生版（SIP 开启下内置洁净采集）

在 macOS 13+ 上解压运行或从源码构建：

```bash
cd macos
swift build -c release
swift test

swift run codex-overlay-hider --status --json
swift run codex-overlay-hider --diagnose --json
swift run codex-overlay-hider --capture ~/Desktop/clean.png
swift run codex-overlay-hider --record ~/Movies/clean.mp4 --duration 10 --fps 30
swift run codex-overlay-hider --cleanup            # 清理残留 SkyComputerUseService / skydive
swift run CodexOverlayHiderApp                     # 启动菜单栏应用
```

> **SIP 限制说明**：默认开启 SIP 的标准 macOS 不允许跨进程零侵入修改其他进程的覆盖层透明度；自 macOS 15 起 `ScreenCaptureKit` 亦忽略 `NSWindow.sharingType = .none`。本工具的排窗能力**仅限自身发起的 `ScreenCaptureKit` 截图/录屏流**，无法阻止 `Cmd+Shift+4`、OBS、Zoom 等外部全屏录屏捕获覆盖层。详见 [`macos/README.md`](macos/README.md)。

### 5. Codex 客户端本地插件（8 个工具）

使用内置脚本一键备份并幂等注册到 `%USERPROFILE%\.codex\config.toml`（不破坏其他任何段落）：

```powershell
# 查看状态
powershell -ExecutionPolicy Bypass -File .\scripts\install_codex_plugin.ps1 -Action status

# 安装注册（自动创建带时间戳备份）
powershell -ExecutionPolicy Bypass -File .\scripts\install_codex_plugin.ps1 -Action install

# 卸载移除（自动创建带时间戳备份）
powershell -ExecutionPolicy Bypass -File .\scripts\install_codex_plugin.ps1 -Action uninstall
```

重启 Codex 客户端后可通过 MCP 或显式 `@overlay-hider` 使用以下工具（`default_tools_approval_mode: "writes"`，只读工具可自动放行，变更工具需确认；默认禁用隐式调用防误触）：

- **通用/诊断**：`overlay_status`、`overlay_diagnose`
- **Windows**：`overlay_hide`、`overlay_show`、`overlay_toggle`、`overlay_restore`
- **macOS**：`overlay_clean_capture`（PNG/MP4）、`overlay_cleanup_ghost`（清理残留辅助进程）

> 可选本地生命周期 Hook 示例见 [`plugins/codex-overlay-hider/hooks.example.json`](plugins/codex-overlay-hider/hooks.example.json)（故意未命名为 `hooks.json`，默认未启用）。插件细节见 [`plugins/codex-overlay-hider/README.md`](plugins/codex-overlay-hider/README.md)。

### 6. 常用路径与排查

- **Windows 配置、规则、账本与轮转日志**：`%APPDATA%\codex-overlay-hider\`：
  - 配置与外置规则：`config.json`、`rules.json`
  - 四元组持久化恢复账本：`ledger.json`
  - Go 原生版轮转日志：`logs\codex-overlay-hider.log`（2MB×3 轮转，脱敏）
  - 旧版 Python 回退日志：`hider.log`（仅使用 `hider.py` 时生成）
- **macOS 可选外置规则与私有锁**：`~/.config/codex-overlay-hider/rules.json` 与 `~/Library/Application Support/codex-overlay-hider/app.lock`（`0700` 目录 + `O_NOFOLLOW`）。
- **源码构建 Windows 发布包与校验文件**：`powershell -ExecutionPolicy Bypass -File .\scripts\build_release_windows.ps1 -Version 0.4.0`。

## 项目结构

- [`windows/`](windows/)：Go 零依赖原生守护与 CLI 源码及 Win32 像素级集成测试
- [`macos/`](macos/)：SwiftPM 原生菜单栏、CLI、`ScreenCaptureKit` 洁净采集与单元测试
- [`.agents/plugins/`](.agents/plugins/) 与 [`plugins/codex-overlay-hider/`](plugins/codex-overlay-hider/)：Codex 本地 Marketplace 插件、MCP 服务、Skill 与 Hooks 示例
- [`scripts/`](scripts/)：`build_release_windows.ps1` 与 `install_codex_plugin.ps1`
- [`.github/workflows/`](.github/workflows/)：双轨 CI 与 Release（含 `SHA256SUMS.txt`）工作流
- 根目录 `*.py` / `*.bat`：旧版 Windows Python 双轨过渡脚本
- [`ROADMAP.md`](ROADMAP.md)：里程碑与后续规划 · [`LICENSE`](LICENSE)：MIT License

## 开源协议

本项目基于 [MIT License](LICENSE) 开源。
