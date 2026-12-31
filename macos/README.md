# codex-overlay-hider (macOS v0.4.0)

零第三方依赖的 Swift 原生 macOS 菜单栏与 CLI 工具，用于探测 Codex Computer Use（`@oai/sky` / `SkyComputerUseService` / `skydive`）覆盖层与残留虚拟鼠标，并在**不关闭 SIP、不注入进程**的前提下提供：

1. **内置 `ScreenCaptureKit` 洁净截图 (PNG) / 洁净录屏 (MP4)**：在采集端通过 `SCContentFilter(display:excludingWindows:)` 排除覆盖层窗口。
2. **残留辅助进程安全清理**：优雅/强制终止滞留的 `SkyComputerUseService` / `skydive` 辅助服务。
3. **结构化诊断与外部规则 JSON**：支持 `--diagnose --json` 与 `~/.config/codex-overlay-hider/rules.json` 外置规则覆盖（缺失或格式损坏时安全回退内置规则）。

> **验证状态说明（诚实声明）**：
> - **本机环境**：当前开发机为 Windows，无 Swift 编译器，因此**本机未执行 Swift 编译或运行测试**。
> - **待 CI 验证**：需在 GitHub Actions `macos-latest` runner 上执行 `swift build -c release && swift test` 验证编译与单元测试通过。
> - **待 macOS 真机验证**：涉及 TCC 权限弹窗（屏幕录制/辅助功能）、`ScreenCaptureKit` 实际排窗视觉效果、macOS 13 `SCStream` 单帧回退、macOS 14+ `SCScreenshotManager` 截图及 MP4 录屏画质/丢帧，均需在开启 SIP 的 macOS 13/14/15 真机上授权实测。

## 与 Windows 版的本质差异（SIP / macOS 13–15 边界）

| 能力 | Windows | macOS（v0.4.0，默认开启 SIP） |
| --- | --- | --- |
| 跨进程按单窗隐藏覆盖层 | 支持（受 UIPI 约束） | **不支持**（受 WindowServer / SkyLight / SIP 限制） |
| 探测覆盖层窗口与虚拟鼠标 | 支持 | 支持（`CGWindowListCopyWindowInfo` + 分数分类） |
| 清理残留幽灵光标辅助进程 | 支持 | 支持（优雅/强制终止 `SkyComputerUseService` / `skydive`） |
| 洁净截图 (PNG) / 录屏 (MP4) | 系统层面直接隐藏 | 支持（**仅限本工具通过 `ScreenCaptureKit` 发起的采集流**） |

- 本项目**不包含**任何关闭 SIP、修改 `nvram boot-args` 或向 `Dock.app` 注入代码的实现。
- **macOS 15 (Sequoia) 重要说明**：自 macOS 15 起，`ScreenCaptureKit` 已忽略 `NSWindow.sharingType = .none`，排窗权完全位于采集端；因此本工具只能保证自身发起的截图/录屏不含覆盖层，**无法**阻止系统 `Cmd+Shift+4`、OBS、Zoom 等外部全屏录屏录到它们。

## 目录结构

```text
macos/
├── Package.swift                                  # macOS 13+，零第三方依赖，含单测 target
├── Info.plist                                     # 版本 0.4.0，LSUIElement 与 TCC 说明文案
├── Sources/
│   ├── Core/
│   │   ├── AppConfig.swift                        # 版本常量、退出码、私有单实例锁 (0700 + O_NOFOLLOW)
│   │   ├── OverlayDetector.swift                  # skydive/SkyCUA 识别、外置 JSON 规则、纯函数打分
│   │   ├── PermissionChecker.swift                # TCC 权限探测与 DiagnoseReport 结构体
│   │   ├── HideBackend.swift                      # PublicFallbackBackend、CGWindowID 导出与诊断快照
│   │   └── CleanCapture.swift                     # ScreenCaptureKit 洁净 PNG 截图与 H.264 MP4 录屏
│   ├── CLI/
│   │   └── main.swift                             # --status/--diagnose/--list/--capture/--record/--cleanup
│   └── App/
│       ├── main.swift                             # NSApplication (.accessory) + 私有单实例锁
│       └── MenuBarController.swift                # 后台串行扫描 + 洁净截图/录屏菜单入口
├── Tests/
│   └── CodexOverlayHiderCoreTests/
│       ├── OverlayDetectorTests.swift             # 规则正负样本、skydive 变体、外置 JSON 回退单测
│       └── CleanCaptureAndDiagnosticsTests.swift  # 排窗过滤、偶数对齐、诊断 JSON、私有锁路径单测
└── README.md
```

## 构建、测试与运行（macOS 13+）

```bash
cd macos

# Release 编译与单元测试
swift build -c release
swift test

# 查看版本、能力（含 cleanCaptureSupported）、TCC 权限与统计
swift run codex-overlay-hider --status --json

# 输出结构化诊断报告（加 --all 纳入全部关联窗口）
swift run codex-overlay-hider --diagnose --json

# 列出在屏疑似覆盖层窗口
swift run codex-overlay-hider --list

# 洁净截图 PNG（macOS 14+ 用 SCScreenshotManager，macOS 13 回退 SCStream 单帧）
swift run codex-overlay-hider --capture ~/Desktop/clean.png

# 洁净录屏 MP4（默认 5s / 30fps，H.264）
swift run codex-overlay-hider --record ~/Movies/clean.mp4 --duration 10 --fps 30

# 优雅 / 强制清理残留辅助进程
swift run codex-overlay-hider --cleanup
swift run codex-overlay-hider --force-cleanup

# 启动菜单栏应用
swift run CodexOverlayHiderApp
```

### CLI 退出码约定

- `0`：成功
- `1`：运行或系统错误
- `2`：参数错误
- `3`：权限缺失或当前系统能力受限（例如未授予「屏幕与系统音频录制」权限）

## 外置规则 JSON（可选）

可在 `~/.config/codex-overlay-hider/rules.json` 覆盖部分或全部识别规则（缺失或 JSON 格式错误时安全回退内置规则并在 `--status`/`--diagnose` 中输出 `rulesWarning`）：

```json
{
  "processKeywords": [
    "skycomputeruseservice",
    "skycomputeruseclient",
    "skycua",
    "skydive",
    "openai-skydive",
    "openai-skydive-taskbar",
    "codex-computer-use",
    "codex computer use"
  ],
  "overlayNameKeywords": ["cursor", "overlay", "border", "pip", "indicator", "frame", "hud"],
  "staleCursorMaxDimension": 160,
  "minOverlayScore": 2
}
```

## 单实例锁与隐私安全性

- 菜单栏应用的单实例锁已迁至用户私有目录：`~/Library/Application Support/codex-overlay-hider/app.lock`（目录权限强制收紧为 `0700`，打开文件使用 `O_NOFOLLOW` 并校验常规文件及 `0600` 权限），避免共享 `/tmp` 目录下的多用户冲突与符号链接风险。

## 可选打包为 `.app`

```bash
swift build -c release
mkdir -p CodexOverlayHider.app/Contents/MacOS
cp .build/release/CodexOverlayHiderApp CodexOverlayHider.app/Contents/MacOS/
cp Info.plist CodexOverlayHider.app/Contents/Info.plist
```

> 说明：未签名/未公证的本地 `.app` 在 macOS 上首次打开时可能需要在「系统设置 → 隐私与安全性」中允许运行。
