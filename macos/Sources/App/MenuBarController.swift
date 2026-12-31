import Foundation
import AppKit
import CoreGraphics
import CodexOverlayHiderCore

private struct ScanSnapshot {
    let permissions: PermissionStatus
    let helperCount: Int
    let overlayCount: Int
    let exclusionWindowIDs: [CGWindowID]
    let rulesWarning: String?
}

/// 菜单栏控制器：后台串行扫描状态，提供权限引导、残留辅助进程清理及 ScreenCaptureKit 洁净截图/录屏。
final class MenuBarController: NSObject {
    private let statusItem: NSStatusItem
    private let menu = NSMenu()
    private let detector = OverlayDetector()
    private let backend: PublicFallbackBackend
    private let scanQueue = DispatchQueue(label: "com.codex-overlay-hider.menubar.scanner", qos: .utility)

    private var monitoringEnabled = true
    private var isScanInFlight = false
    private var isCaptureInFlight = false
    private var isRecordingTransitioning = false
    private var scanTimer: Timer?
    private var activeRecordingSession: CleanRecordingSession?
    private var pendingStopTask: Task<Void, Never>?

    private var lastOverlayCount = 0
    private var lastHelperCount = 0

    // 动态菜单项
    private let summaryItem = NSMenuItem(title: "状态: 初始化中...", action: nil, keyEquivalent: "")
    private let permissionItem = NSMenuItem(title: "权限: 检查中...", action: nil, keyEquivalent: "")
    private let rulesWarningItem = NSMenuItem(title: "", action: nil, keyEquivalent: "")
    private let toggleItem = NSMenuItem(title: "暂停实时探测", action: #selector(toggleMonitoring), keyEquivalent: "t")
    private let cleanupItem = NSMenuItem(title: "清理残留辅助进程 (SkyCUA / Skydive)", action: #selector(cleanupHelpers), keyEquivalent: "k")
    private let captureItem = NSMenuItem(title: "洁净截图 (PNG)…", action: #selector(captureCleanScreenshot), keyEquivalent: "s")
    private let recordItem = NSMenuItem(title: "开始洁净录屏 (MP4)", action: #selector(toggleCleanRecording), keyEquivalent: "e")

    override init() {
        self.backend = PublicFallbackBackend(detector: detector)
        self.statusItem = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)
        super.init()
        configureStatusItem()
        buildMenu()
        refreshStateAsync()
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
        button.toolTip = "Codex Overlay Hider v\(MacOSAppInfo.version) (macOS 公开 API 安全模式)"
    }

    private func buildMenu() {
        summaryItem.isEnabled = false
        permissionItem.isEnabled = false
        rulesWarningItem.isEnabled = false
        rulesWarningItem.isHidden = true

        toggleItem.target = self
        cleanupItem.target = self
        captureItem.target = self
        recordItem.target = self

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
        menu.addItem(rulesWarningItem)
        menu.addItem(.separator())
        menu.addItem(captureItem)
        menu.addItem(recordItem)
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
            self.refreshStateAsync()
        }
    }

    /// 在后台串行队列执行状态与窗口扫描，避免阻塞主线程导致菜单栏抖动。
    private func refreshStateAsync() {
        guard !isScanInFlight else { return }
        isScanInFlight = true
        let detectorRef = detector
        let backendRef = backend

        scanQueue.async { [weak self] in
            let perms = PermissionChecker.currentStatus()
            let helpers = detectorRef.findRelatedProcesses().filter { $0.isHelperService }
            let overlays = detectorRef.detectOverlays(includeOffscreen: false)
            let exclusionIDs = backendRef.screenCaptureExclusionWindowIDs(from: overlays)
            let snapshot = ScanSnapshot(
                permissions: perms,
                helperCount: helpers.count,
                overlayCount: overlays.count,
                exclusionWindowIDs: exclusionIDs,
                rulesWarning: detectorRef.rulesLoadResult.warning
            )

            DispatchQueue.main.async {
                guard let self = self else { return }
                self.isScanInFlight = false
                self.applySnapshot(snapshot)
            }
        }
    }

    private func applySnapshot(_ snapshot: ScanSnapshot) {
        lastHelperCount = snapshot.helperCount
        lastOverlayCount = snapshot.overlayCount

        if let warn = snapshot.rulesWarning, !warn.isEmpty {
            rulesWarningItem.title = "规则告警: \(warn)"
            rulesWarningItem.isHidden = false
        } else {
            rulesWarningItem.isHidden = true
        }

        let modeText: String
        if isRecordingTransitioning {
            modeText = activeRecordingSession == nil ? "处理录屏中" : "停止录屏中"
        } else if activeRecordingSession != nil {
            modeText = "录屏中"
        } else {
            modeText = monitoringEnabled ? "探测中" : "已暂停"
        }
        summaryItem.title = "v\(MacOSAppInfo.version) \(modeText) | 辅助: \(lastHelperCount) | 覆盖层: \(lastOverlayCount)"
        permissionItem.title = snapshot.permissions.summaryText
        toggleItem.title = monitoringEnabled ? "暂停实时探测" : "恢复实时探测"
        cleanupItem.isEnabled = lastHelperCount > 0
        captureItem.isEnabled = !isCaptureInFlight && backend.cleanCaptureSupported
        if !isRecordingTransitioning {
            recordItem.title = activeRecordingSession == nil ? "开始洁净录屏 (MP4)" : "停止洁净录屏 (MP4)"
            recordItem.isEnabled = backend.cleanCaptureSupported
        } else {
            recordItem.isEnabled = false
        }

        if let button = statusItem.button {
            let symbolName: String
            if activeRecordingSession != nil {
                symbolName = "record.circle.fill"
            } else {
                symbolName = monitoringEnabled ? "eye.slash" : "eye"
            }
            button.image = NSImage(systemSymbolName: symbolName, accessibilityDescription: "Codex Overlay Hider")
            button.image?.isTemplate = true
        }
    }

    @objc private func toggleMonitoring() {
        monitoringEnabled.toggle()
        refreshStateAsync()
    }

    @objc private func scanNow() {
        let detectorRef = detector
        let backendRef = backend
        scanQueue.async { [weak self] in
            let overlays = detectorRef.detectOverlays(includeOffscreen: false)
            let helpers = detectorRef.findRelatedProcesses().filter { $0.isHelperService }
            let perms = PermissionChecker.currentStatus()
            let exclusionIDs = backendRef.screenCaptureExclusionWindowIDs(from: overlays)
            let snapshot = ScanSnapshot(
                permissions: perms,
                helperCount: helpers.count,
                overlayCount: overlays.count,
                exclusionWindowIDs: exclusionIDs,
                rulesWarning: detectorRef.rulesLoadResult.warning
            )

            DispatchQueue.main.async {
                guard let self = self else { return }
                self.applySnapshot(snapshot)
                let message: String
                if overlays.isEmpty {
                    message = "当前未检测到在屏的 Codex / SkyCUA / Skydive 疑似覆盖层窗口。"
                } else {
                    let lines = overlays.prefix(10).map { win in
                        let title = win.windowName ?? "<无标题>"
                        return "• wid=\(win.windowID) pid=\(win.ownerPID) layer=\(win.layer) score=\(win.overlayScore) \(Int(win.width))x\(Int(win.height)) \(title)"
                    }
                    message = "检测到 \(overlays.count) 个疑似覆盖层窗口：\n" + lines.joined(separator: "\n")
                }
                self.showInfoAlert(title: "扫描结果", message: message)
            }
        }
    }

    @objc private func captureCleanScreenshot() {
        guard !isCaptureInFlight else { return }
        guard PermissionChecker.currentStatus().screenRecordingGranted else {
            showPermissionGuideAlert(for: "洁净截图")
            return
        }

        isCaptureInFlight = true
        captureItem.isEnabled = false
        let outputURL = CleanCaptureManager.defaultScreenshotURL()
        let detectorRef = detector
        let backendRef = backend

        Task {
            let overlays = await Task.detached(priority: .userInitiated) {
                detectorRef.detectOverlays(includeOffscreen: false)
            }.value
            let excluded = Set(backendRef.screenCaptureExclusionWindowIDs(from: overlays))
            do {
                let result = try await CleanCaptureManager.captureCleanPNG(
                    to: outputURL,
                    excludedWindowIDs: excluded
                )
                await MainActor.run { [weak self] in
                    guard let self = self else { return }
                    self.isCaptureInFlight = false
                    self.refreshStateAsync()
                    self.showFileResultAlert(
                        title: "洁净截图已保存",
                        message: "分辨率: \(result.width)x\(result.height)\n已排除覆盖层窗口: \(result.matchedExcludedCount) 个\n策略: \(result.strategy)\n路径: \(result.outputPath)",
                        fileURL: URL(fileURLWithPath: result.outputPath)
                    )
                }
            } catch {
                await MainActor.run { [weak self] in
                    guard let self = self else { return }
                    self.isCaptureInFlight = false
                    self.refreshStateAsync()
                    if let capErr = error as? CleanCaptureError, capErr == .screenRecordingPermissionDenied {
                        self.showPermissionGuideAlert(for: "洁净截图")
                    } else {
                        self.showInfoAlert(title: "洁净截图失败", message: error.localizedDescription)
                    }
                }
            }
        }
    }

    @objc private func toggleCleanRecording() {
        guard !isRecordingTransitioning else { return }

        if let session = activeRecordingSession {
            activeRecordingSession = nil
            isRecordingTransitioning = true
            recordItem.isEnabled = false
            recordItem.title = "正在封装 MP4…"
            pendingStopTask = Task { [weak self] in
                do {
                    let result = try await session.stop()
                    await MainActor.run {
                        guard let self = self else { return }
                        self.isRecordingTransitioning = false
                        self.pendingStopTask = nil
                        self.refreshStateAsync()
                        let durationText = String(format: "%.1f", result.durationSeconds)
                        self.showFileResultAlert(
                            title: "洁净录屏已保存",
                            message: "时长: \(durationText)s | 帧数: \(result.frameCount)\n分辨率: \(result.width)x\(result.height)\n已排除覆盖层窗口: \(result.matchedExcludedCount) 个\n路径: \(result.outputPath)",
                            fileURL: URL(fileURLWithPath: result.outputPath)
                        )
                    }
                } catch {
                    await MainActor.run {
                        guard let self = self else { return }
                        self.isRecordingTransitioning = false
                        self.pendingStopTask = nil
                        self.refreshStateAsync()
                        self.showInfoAlert(title: "洁净录屏结束提示", message: error.localizedDescription)
                    }
                }
            }
            return
        }

        guard PermissionChecker.currentStatus().screenRecordingGranted else {
            showPermissionGuideAlert(for: "洁净录屏")
            return
        }

        let outputURL = CleanCaptureManager.defaultRecordingURL()
        let detectorRef = detector
        let backendRef = backend
        isRecordingTransitioning = true
        recordItem.isEnabled = false
        recordItem.title = "正在启动录屏…"

        Task { [weak self] in
            let overlays = await Task.detached(priority: .userInitiated) {
                detectorRef.detectOverlays(includeOffscreen: false)
            }.value
            let excluded = Set(backendRef.screenCaptureExclusionWindowIDs(from: overlays))
            let session = CleanRecordingSession(
                outputURL: outputURL,
                excludedWindowIDs: excluded,
                fps: 30
            )
            do {
                try await session.start()
                await MainActor.run {
                    guard let self = self else { return }
                    self.activeRecordingSession = session
                    self.isRecordingTransitioning = false
                    self.refreshStateAsync()
                }
            } catch {
                await MainActor.run {
                    guard let self = self else { return }
                    self.activeRecordingSession = nil
                    self.isRecordingTransitioning = false
                    self.refreshStateAsync()
                    if let capErr = error as? CleanCaptureError, capErr == .screenRecordingPermissionDenied {
                        self.showPermissionGuideAlert(for: "洁净录屏")
                    } else {
                        self.showInfoAlert(title: "无法启动洁净录屏", message: error.localizedDescription)
                    }
                }
            }
        }
    }

    @objc private func cleanupHelpers() {
        let backendRef = backend
        scanQueue.async { [weak self] in
            let result = backendRef.cleanupStaleHelpers(force: false)
            DispatchQueue.main.async {
                guard let self = self else { return }
                self.refreshStateAsync()
                self.showInfoAlert(title: result.success ? "清理完成" : "清理提示", message: result.message)
            }
        }
    }

    @objc private func openAccessibilitySettings() {
        _ = PermissionChecker.requestAccessibilityPrompt()
        if let url = URL(string: "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility") {
            NSWorkspace.shared.open(url)
        }
        refreshStateAsync()
    }

    @objc private func openScreenRecordingSettings() {
        _ = PermissionChecker.requestScreenRecordingPrompt()
        if let url = URL(string: "x-apple.systempreferences:com.apple.preference.security?Privacy_ScreenCapture") {
            NSWorkspace.shared.open(url)
        }
        refreshStateAsync()
    }

    @objc private func showLimitationsAlert() {
        let message = """
        Codex Overlay Hider macOS v\(MacOSAppInfo.version)（保持 SIP 开启，无代码注入）：

        • 支持：后台探测 Codex / SkyCUA / Skydive 覆盖层窗口、一键清理残留辅助进程（幽灵光标）、导出 CGWindowID，以及通过 ScreenCaptureKit 生成排除覆盖层窗口的洁净 PNG 截图 / MP4 录屏。
        • 限制：无法跨进程将其他应用的单个悬浮覆盖层窗口设为透明；洁净截图/录屏仅针对本工具发起的采集流，不影响系统截图或其他录屏软件。
        • macOS 15 说明：自 macOS 15 起 ScreenCaptureKit 忽略 NSWindow.sharingType = .none，排窗权位于采集端。
        """
        showInfoAlert(title: "关于 macOS 平台限制", message: message)
    }

    @objc private func quitApp() {
        if let session = activeRecordingSession {
            activeRecordingSession = nil
            isRecordingTransitioning = true
            recordItem.isEnabled = false
            Task {
                _ = try? await session.stop()
                await MainActor.run {
                    NSApplication.shared.terminate(nil)
                }
            }
        } else if let stopTask = pendingStopTask {
            Task {
                await stopTask.value
                await MainActor.run {
                    NSApplication.shared.terminate(nil)
                }
            }
        } else {
            NSApplication.shared.terminate(nil)
        }
    }

    private func showPermissionGuideAlert(for feature: String) {
        let alert = NSAlert()
        alert.alertStyle = .warning
        alert.messageText = "\(feature)需要「屏幕与系统音频录制」权限"
        alert.informativeText = "请在「系统设置 → 隐私与安全性 → 屏幕与系统音频录制」中允许 CodexOverlayHider，完成后重启应用即可使用。"
        alert.addButton(withTitle: "打开系统设置")
        alert.addButton(withTitle: "取消")
        NSApplication.shared.activate(ignoringOtherApps: true)
        if alert.runModal() == .alertFirstButtonReturn {
            openScreenRecordingSettings()
        }
    }

    private func showFileResultAlert(title: String, message: String, fileURL: URL) {
        let alert = NSAlert()
        alert.alertStyle = .informational
        alert.messageText = title
        alert.informativeText = message
        alert.addButton(withTitle: "在 Finder 中显示")
        alert.addButton(withTitle: "好")
        NSApplication.shared.activate(ignoringOtherApps: true)
        if alert.runModal() == .alertFirstButtonReturn {
            NSWorkspace.shared.activateFileViewerSelecting([fileURL])
        }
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
