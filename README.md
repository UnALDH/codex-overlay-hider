# codex-overlay-hider

零侵入隐藏 Codex Computer Use 的**蓝色边框（display overlay）**和**虚拟鼠标（cursor overlay）**，不修改 Codex 的任何文件、能力或逻辑。

## 原理
- 使用 Windows 标准 `SetWinEventHook` 事件钩子（`CREATE` / `SHOW` / `REORDER` / `LOCATIONCHANGE` / `FOREGROUND`）+ 轻量兜底扫描（默认 `120ms`）实时监测 `codex-computer-use.exe` 的覆盖层窗口。
- 命中目标后，采用 **无痕双保险隐藏**：
  1. 对 `WS_EX_LAYERED` 分层窗口调用 `SetLayeredWindowAttributes(alpha=0)`；
  2. 调用 `SetWindowRgn(hwnd, 空区域 0x0, TRUE)`（对 DirectComposition / 边框与虚拟鼠标均生效）。
  - 这样做不会改变窗口的 `IsWindowVisible` 状态，尽量避免触发 `codex-computer-use.exe` 的报错或重建循环。
- 可选 `--aggressive` 强力模式：额外调用 `ShowWindow(SW_HIDE)`。
- 退出时自动恢复所有已记录窗口。

## 使用方法
- **后台无黑框启动**：双击 `start_silent.bat`
- **带日志调试启动**：双击 `start_debug.bat`
- **停止并恢复**：双击 `stop.bat`
- **查看当前检测到的窗口**：
  ```powershell
  python hider.py --list
  ```
- **强力模式启动**：
  ```powershell
  python hider.py --aggressive
  ```

## 说明
- 零第三方依赖，仅需 Python 标准库（`ctypes`）。
- 只针对 `codex-computer-use.exe` 的覆盖层窗口，不影响其他程序，也不改变 Codex 任何操作逻辑。
- 如果在 Codex 实际运行时发现蓝色边框是独立窗口且未被 `rgn+alpha` 隐藏，可运行 `python hider.py --list` 把输出贴出来调优匹配规则，或改用 `--aggressive`。
