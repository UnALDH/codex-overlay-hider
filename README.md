# codex-overlay-hider

零侵入隐藏 Codex Computer Use 的**蓝色边框（display overlay）**和**虚拟鼠标（cursor overlay）**，不修改 Codex 的任何文件、能力或逻辑。

## 做这个项目的原因

因为平时让 Codex 干活和帮忙截图时，蓝框和虚拟鼠标太显眼、一眼能看出来，所以做了这个零侵入小工具。

## 项目结构

- 根目录（Windows v0.2）：零依赖 Python 标准库（`ctypes` + Win32 API），支持系统托盘开关与 CLI 控制
- [`macos/`](macos/)（macOS MVP）：原生 Swift Package Manager 菜单栏与 CLI 工程（零第三方依赖）
- [`ROADMAP.md`](ROADMAP.md)：后续规划（含本地 Codex Marketplace 插件封装方案）
- [`LICENSE`](LICENSE)：MIT License

## Windows v0.2

### 特性与原理
- **零第三方依赖**：仅使用 Python 标准库（`ctypes`），通过纯 Win32 `Shell_NotifyIconW` 提供系统托盘图标（左键一键切换启用/暂停，右键菜单提供开启/暂停、强力模式、退出并恢复）。
- **事件驱动 + 幂等隐藏**：使用 `SetWinEventHook`（`CREATE` / `SHOW` / `REORDER` / `LOCATIONCHANGE` / `FOREGROUND` 等）配合轻量兜底扫描实时监测 `codex-computer-use.exe` 的覆盖层窗口，并做幂等抑制减少重复重绘与抖动。
- **无痕双保险隐藏**：
  1. 对适用 `WS_EX_LAYERED` 分层窗口调用 `SetLayeredWindowAttributes(alpha=0)`；
  2. 调用 `SetWindowRgn(hwnd, 空区域 0x0, TRUE)`（对 DirectComposition、边框与虚拟鼠标均生效）。
  - 尽量不改变窗口 `IsWindowVisible` 状态，避免触发 `codex-computer-use.exe` 报错或重建循环。
- **可选 `--aggressive` 强力模式**：额外调用 `ShowWindow(SW_HIDE)`。
- **优雅开关与恢复**：通过本地命名管道 IPC 控制运行中的守护实例（`on` / `off` / `toggle` / `status` / `quit`）；暂停或退出时自动恢复已记录窗口。

### 使用方法
- **后台无黑框启动**：双击 `start_silent.bat`
- **带日志调试启动**：双击 `start_debug.bat`
- **停止并恢复**：双击 `stop.bat`（优先发送 `--quit` 优雅恢复）
- **CLI 控制运行中实例**：
  ```powershell
  python hider.py --on       # 开启隐藏
  python hider.py --off      # 暂停隐藏并恢复窗口（保留托盘与守护）
  python hider.py --toggle   # 切换隐藏状态
  python hider.py --status   # 查看运行状态
  python hider.py --quit     # 退出守护并恢复窗口
  ```
- **兼容参数**：
  ```powershell
  python hider.py --list        # 查看当前检测到的窗口
  python hider.py --once        # 仅执行一次扫描
  python hider.py --restore     # 尝试恢复窗口
  python hider.py --aggressive  # 强力模式启动
  ```

### 说明
- 只针对 `codex-computer-use.exe` 的覆盖层窗口，不影响其他程序，也不改变 Codex 任何操作逻辑。
- 若实际运行时发现蓝色边框是独立窗口且未被 `rgn+alpha` 隐藏，可运行 `python hider.py --list` 查看窗口信息并调优匹配规则，或改用 `--aggressive`。

## macOS MVP（`macos/`）

`macos/` 提供基于 Swift Package Manager 的原生轻量菜单栏应用（`CodexOverlayHiderApp`）与 CLI（`codex-overlay-hider`），零第三方依赖，包含：
- `CGWindowListCopyWindowInfo` 覆盖层与残留虚拟光标探测；
- `AXIsProcessTrusted` / `CGPreflightScreenCaptureAccess` 权限状态检测；
- `--list` / `--status` / `--cleanup` / `--help` 等命令与菜单栏快捷入口。

> **重要限制说明**：
> - **默认开启 SIP 的标准 macOS 上，无法像 Windows 的 `SetLayeredWindowAttributes` + `SetWindowRgn` 那样零侵入、按单窗口将其他进程的覆盖层设为透明或裁剪掉**（跨进程 `SLSSetWindowAlpha` / `SLSOrderWindow` 受 WindowServer 权限、Entitlements 与 SIP 强约束）。
> - 因此 macOS MVP 当前定位为**公开 API 安全后端**：负责覆盖层探测、权限提示、辅助进程/残留光标清理，以及为自定义录屏场景预留 `ScreenCaptureKit` 排除接口说明；不包含任何关闭 SIP 或未授权注入代码。
> - **验证状态**：当前开发与验证环境为 Windows，`macos/` 下的 Swift 源码**尚未在 macOS 真机编译与运行验证**。

详见 [`macos/README.md`](macos/README.md)。

## 下一步规划

计划封装为本地 **Codex Marketplace 插件**（`.agents/plugins/marketplace.json` + `.codex-plugin/plugin.json` + MCP 工具开关 `overlay_hide` / `overlay_show` / `overlay_toggle` / `overlay_status` + Skill），让用户也能在 Codex 对话中直接切换隐藏状态。

由于官方 `openai-curated-remote` 对涉及隐藏 Codex 自身 `computer-use` 安全提示覆盖层的插件大概率存在审核限制，插件将以开源本地 marketplace 形式分发。完整路线图见 [`ROADMAP.md`](ROADMAP.md)。

## 开源协议

本项目基于 [MIT License](LICENSE) 开源。
