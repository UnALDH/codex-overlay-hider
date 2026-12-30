import Foundation
import AppKit
import CodexOverlayHiderCore

/// 菜单栏控制器：提供探测开关、状态展示、权限引导与一键清理残留辅助进程。
final class MenuBarController: NSObject {
    private let statusItem: NSStatusItem
    private let menu = NSMenu()
    private let detector = OverlayDetector()
    private let backend = PublicFallbackBackend()

    private var monitoringEnabled = true
    private var scanTimer: Timer?
    private var lastOverlayCount = 0
    private var lastHelperCount = 0

    // 动态菜单项
    private let summaryItem = NSMenuItem(title: "状态: 初始化中...", action: nil, keyEquivalent: "")
    private let toggleItem = NSMenuItem(title: "暂停实时探测", action: #selector(toggleMonitoring), keyEquivalent: "t")
    private let permissionItem = NSMenuItem(title: "权限: 检查中...", action: nil, keyEquivalent: "")
    private let cleanupItem = NSMenuItem(title: "清理残留辅助进程 (SkyCUA)", action: #selector(cleanupHelpers), keyEquivalent: "k")

    override init() {
        self.statusItem = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)
        super.init()
        configureStatusItem()
        buildMenu()
        refreshState()
        startTimer()
    }

    deinit {
        scanTimer?.invalidate()
    }

    private func configureStatusItem() {
        guard let button = statusItem.button else { return }
        button.image = NSImage(
            systemSymbolName: monitoringEnabled ? "eye.slash" : "eye",
            accessibilityDescription: "Codex Overlay Hider"
        )
        button.image?.isTemplate = true
        button.toolTip = "Codex Overlay Hider (macOS 公开 API 安全模式)"
    }

    private func buildMenu() {
        summaryItem.isEnabled = false
        permissionItem.isEnabled = false

        toggleItem.target = self
        cleanupItem.target = self

        let scanNowItem = NSMenuItem(title: "立即扫描覆盖层", action: #selector(scanNow), keyEquivalent: "r")
        scanNowItem.target = self

        let axItem = NSMenuItem(title: "请求/查看「辅助功能」权限…", action: #selector(openAccessibilitySettings), keyEquivalent: "")
        axItem.target = self

        let srItem = NSMenuItem(title: "请求/查看「屏幕录制」权限…", action: #selector(openScreenRecordingSettings), keyEquivalent: "")
        srItem.target = self

        let aboutItem = NSMenuItem(title: "关于 SIP 与公开 API 限制…", action: #selector(showLimitationsAlert), keyEquivalent: "")
        aboutItem.target = self

        let quitItem = NSMenuItem(title: "退出", action: #selector(quitApp), keyEquivalent: "q")
        quitItem.target = self

        menu.addItem(summaryItem)
        menu.addItem(permissionItem)
        menu.addItem(.separator())
        menu.addItem(toggleItem)
        menu.addItem(scanNowItem)
        menu.addItem(cleanupItem)
        menu.addItem(.separator())
        menu.addItem(axItem)
        menu.addItem(srItem)
        menu.addItem(aboutItem)
        menu.addItem(.separator())
        menu.addItem(quitItem)

        statusItem.menu = menu
    }

    private func startTimer() {
        scanTimer?.invalidate()
        scanTimer = Timer.scheduledTimer(withTimeInterval: 2.0, repeats: true) { [weak self] _ in
            guard let self = self, self.monitoringEnabled else { return }
            self.refreshState()
        }
    }

    private func refreshState() {
        let perms = PermissionChecker.currentStatus()
        let helpers = detector.findRelatedProcesses().filter { $0.isHelperService }
        let overlays = detector.detectOverlays(includeOffscreen: false)

        lastHelperCount = helpers.count
        lastOverlayCount = overlays.count

        let modeText = monitoringEnabled ? "探测中" : "已暂停"
        summaryItem.title = "状态: \(modeText) | 辅助进程: \(lastHelperCount) | 覆盖层: \(lastOverlayCount)"
        permissionItem.title = perms.summaryText
        toggleItem.title = monitoringEnabled ? "暂停实时探测" : "恢复实时探测"
        cleanupItem.isEnabled = lastHelperCount > 0

        if let button = statusItem.button {
            let symbolName = monitoringEnabled ? "eye.slash" : "eye"
            button.image = NSImage(systemSymbolName: symbolName, accessibilityDescription: "Codex Overlay Hider")
            button.image?.isTemplate = true
        }
    }

    @objc private func toggleMonitoring() {
        monitoringEnabled.toggle()
        refreshState()
    }

    @objc private func scanNow() {
        refreshState()
        let overlays = detector.detectOverlays(includeOffscreen: false)
        let message: String
        if overlays.isEmpty {
            message = "当前未检测到在屏的 Codex / SkyCUA 疑似覆盖层窗口。"
        } else {
            let lines = overlays.prefix(10).map { win in
                let title = win.windowName ?? "<无标题>"
                return "• wid=\(win.windowID) pid=\(win.ownerPID) layer=\(win.layer) \(Int(win.width))x\(Int(win.height)) \(title)"
            }
            message = "检测到 \(overlays.count) 个疑似覆盖层窗口：\n" + lines.joined(separator: "\n")
        }
        showInfoAlert(title: "扫描结果", message: message)
    }

    @objc private func cleanupHelpers() {
        let result = backend.cleanupStaleHelpers(force: false)
        refreshState()
        showInfoAlert(title: result.success ? "清理完成" : "清理提示", message: result.message)
    }

    @objc private func openAccessibilitySettings() {
        _ = PermissionChecker.requestAccessibilityPrompt()
        if let url = URL(string: "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility") {
            NSWorkspace.shared.open(url)
        }
        refreshState()
    }

    @objc private func openScreenRecordingSettings() {
        _ = PermissionChecker.requestScreenRecordingPrompt()
        if let url = URL(string: "x-apple.systempreferences:com.apple.preference.security?Privacy_ScreenCapture") {
            NSWorkspace.shared.open(url)
        }
        refreshState()
    }

    @objc private func showLimitationsAlert() {
        let message = """
        本工具当前使用 macOS 公开 API 安全模式（保持 SIP 开启，无代码注入）：

        • 支持：探测 Codex / SkyCUA 覆盖层窗口、展示 TCC 权限状态、一键优雅清理残留辅助进程（处理幽灵光标）、在 CLI 中导出可供 ScreenCaptureKit 排除的 CGWindowID。
        • 限制：无法像 Windows 版那样零侵入地将其他进程的单个悬浮覆盖层窗口设为透明（受 WindowServer / SkyLight / SIP 限制）。
        """
        showInfoAlert(title: "关于 macOS 平台限制", message: message)
    }

    @objc private func quitApp() {
        NSApplication.shared.terminate(nil)
    }

    private func showInfoAlert(title: String, message: String) {
        let alert = NSAlert()
        alert.alertStyle = .informational
        alert.messageText = title
        alert.informativeText = message
        alert.addButton(withTitle: "好")
        NSApplication.shared.activate(ignoringOtherApps: true)
        alert.runModal()
    }
}
