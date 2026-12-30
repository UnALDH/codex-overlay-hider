# codex-overlay-hider (macOS MVP)

零第三方依赖的 Swift 原生 macOS 菜单栏与 CLI 工具，用于探测 Codex Computer Use（`@oai/sky` / `SkyComputerUseService`）的覆盖层窗口与残留虚拟鼠标，并在**不关闭 SIP、不注入进程**的前提下提供安全管理能力。

> **验证状态说明**：当前开发环境为 Windows，本目录下的 Swift 源码**尚未在 macOS 真机上执行编译与运行验证**。请在 macOS 13+（Xcode 15+ 或 Swift 5.9+ Command Line Tools）环境中执行下方命令构建与测试。

## 与 Windows 版的本质差异（SIP / WindowServer 限制）

| 能力 | Windows (`hider.py`) | macOS（本 MVP，默认开启 SIP） |
| --- | --- | --- |
| 跨进程按单窗设透明 / 裁剪 | 支持（`SetLayeredWindowAttributes` + `SetWindowRgn`） | **不支持**（受 WindowServer / SkyLight / SIP 限制） |
| 探测覆盖层窗口 | 支持（`EnumWindows` + `SetWinEventHook`） | 支持（`CGWindowListCopyWindowInfo`） |
| 清理残留幽灵光标辅助进程 | 支持（恢复或强力隐藏） | 支持（优雅/强制终止 `SkyComputerUseService`） |
| 录屏流中排除覆盖层 | 系统层面直接隐藏 | 可通过 `ScreenCaptureKit` 的 `SCContentFilter(display:excludingWindows:)` 在**自己发起的录屏流**中排除本工具输出的 `CGWindowID` |

- 本项目**不包含**任何关闭 SIP、修改 `nvram boot-args` 或向 `Dock.app` 注入代码（如 `yabai` scripting addition）的实现。
- `AXUIElement`（辅助功能 API）仅能操作标准窗口（最小化/关闭/移动），不能修改其他进程无边框悬浮覆盖层的 `alpha`。

## 目录结构

```text
macos/
├── Package.swift                  # macOS 13+，零第三方依赖
├── Info.plist                     # LSUIElement 菜单栏应用配置与 TCC 文案
├── Sources/
│   ├── Core/
│   │   ├── OverlayDetector.swift  # CGWindowListCopyWindowInfo 探测覆盖层与辅助进程
│   │   ├── HideBackend.swift      # 协议抽象 + PublicFallbackBackend
│   │   └── PermissionChecker.swift # 辅助功能 / 屏幕录制权限探测与引导
│   ├── CLI/
│   │   └── main.swift             # --list / --status / --cleanup / --help
│   └── App/
│       ├── main.swift             # NSApplication (.accessory) + 单实例文件锁
│       └── MenuBarController.swift # NSStatusItem 开关、扫描、权限引导与清理
└── README.md
```

## 构建与运行（需在 macOS 上执行）

```bash
cd macos

# 编译全部目标
swift build

# 查看状态、权限与后端能力
swift run codex-overlay-hider --status

# 列出当前检测到的在屏疑似覆盖层窗口（加 --all 包含主窗口与离屏窗口）
swift run codex-overlay-hider --list

# 清理残留的 SkyComputerUseService 辅助进程（处理任务结束后的幽灵光标）
swift run codex-overlay-hider --cleanup

# 启动菜单栏工具
swift run CodexOverlayHiderApp
```

## TCC 权限说明

- **屏幕与系统音频录制（Screen Recording）**：`CGWindowListCopyWindowInfo` 在 macOS 10.15+ 下读取其他进程的 `kCGWindowName`（窗口标题）需要此权限。未授权时仍可获取 `PID`、`layer` 与 `bounds`，但标题将显示为空/不可见。
- **辅助功能（Accessibility）**：仅用于未来扩展或检查标准窗口状态；菜单栏中点击对应条目可触发系统引导并打开「系统设置 → 隐私与安全性」。

## 可选打包为 `.app`

如希望双击启动并嵌入 `Info.plist`：

```bash
swift build -c release
mkdir -p CodexOverlayHider.app/Contents/MacOS
cp .build/release/CodexOverlayHiderApp CodexOverlayHider.app/Contents/MacOS/
cp Info.plist CodexOverlayHider.app/Contents/Info.plist
```

> 说明：未签名/未公证的本地 `.app` 在 macOS 上首次打开时可能需要在「系统设置 → 隐私与安全性」中允许运行。
