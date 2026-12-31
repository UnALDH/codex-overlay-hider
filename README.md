# codex-overlay-hider

零侵入隐藏 Windows 上 Codex Computer Use 的**蓝色边框（display overlay）**和**虚拟鼠标（cursor overlay）**，不修改 Codex 的任何文件。

## 做这个项目的原因

平时让 Codex 帮忙截图时，蓝框和虚拟鼠标太显眼、别人一眼就能看出来，所以做了这个零侵入小工具。

## 使用方法（无需装 Go 或 Python）

1. 到 GitHub **Releases** 下载 `codex-overlay-hider-windows-*.zip` 并解压（内含原生静态编译 `.exe`，双击即用，无需安装任何运行环境）。
2. 双击 **`codex-overlay-hider.exe`**（无黑框常驻系统托盘）。
3. 日常控制：
   - **托盘左键**：一键开启 / 暂停隐藏；
   - **全局热键**：默认 **`Ctrl+Alt+H`**；
   - **托盘右键**：切换开启/暂停、策略、恢复窗口、退出并恢复；
   - **命令行（可选）**：`codex-overlay-hider-cli.exe --on | --off | --toggle | --status | --restore | --quit`。

> 程序内置四元组持久化恢复账本（`%APPDATA%\codex-overlay-hider\ledger.json`），异常退出/强杀后重启可安全恢复窗口，不会因句柄复用误动其他窗口。运行日志位于 `%APPDATA%\codex-overlay-hider\logs\codex-overlay-hider.log`（超过 1MB 自动清空）。

## 关于 `Skydive.exe` 与权限限制（Windows UIPI）

除 `codex-computer-use.exe`（`@oai/cua`、`@oai/sky`）和 `codex-computer-use-swift.exe` 外，新版 Codex 客户端还包含 **`Skydive.exe`**（别名 `openai-skydive-taskbar.exe`，基于 `Swift + WinUI 3 + DirectComposition + MAGNIFICATION.dll`），且内嵌 `uiAccess="true"`。

- **为什么普通权限可能藏不住**：Windows UIPI 会拦截普通权限（Medium IL）进程修改 `uiAccess="true"` / 高完整性窗口（报 `ERROR_ACCESS_DENIED` 或异步静默丢弃）。
- **怎么排查与处理**：
  1. 若托盘提示需提权，或 `codex-overlay-hider-cli.exe --status` 返回 `elevation_required: true`，请**右键以管理员身份运行** `codex-overlay-hider.exe`。
  2. 管理员模式下命名管道受 Windows `NO_WRITE_UP` 保护，直接用**托盘或热键**控制，或用同样以管理员权限打开的终端运行 CLI。
- **诚实说明**：目前已在真实 Win32 合成窗口（含 `WS_EX_NOREDIRECTIONBITMAP` 与 `WS_EX_LAYERED`）完成像素级自动测试；**尚未在真实运行态 `Skydive.exe` 上实测**。此外，可执行文件未做商业代码签名，首次运行可能弹出 SmartScreen 提示（可对照 `SHA256SUMS.txt` 校验压缩包）。

## 开发者从源码构建（仅改代码需要 Go）

```powershell
cd windows
go vet ./...
go test -v -count=1 ./...
go build -trimpath -ldflags="-s -w -H=windowsgui" -o bin\codex-overlay-hider.exe .\cmd\codex-overlay-hider
go build -trimpath -ldflags="-s -w" -o bin\codex-overlay-hider-cli.exe .\cmd\codex-overlay-hider-cli
```

打完整发布包与 `SHA256SUMS.txt`：`powershell -ExecutionPolicy Bypass -File scripts\build_release_windows.ps1 -Version 0.4.0`。

## 历史版本存档

为了保持主干极简、专注隐藏蓝色边框与虚拟鼠标，已移除旧版 Python 双轨脚本、macOS 实验工程和 Codex 插件。完整三端版本保留在 git tag **`archive-v0.4.0-full`** 中，随时可回查或恢复。

## License

[MIT](LICENSE)
