import Foundation
import AppKit
import CoreGraphics

/// 后端能力描述，供 CLI 与菜单栏诚实展示当前 macOS 平台的能力边界。
public struct HideBackendCapabilities: Codable, Equatable, Sendable {
    public let canDetectWindows: Bool
    public let canHideSingleWindowCrossProcess: Bool
    public let canCleanupStaleHelpers: Bool
    public let canProvideScreenCaptureExclusions: Bool
    public let canCaptureCleanMedia: Bool

    public init(
        canDetectWindows: Bool,
        canHideSingleWindowCrossProcess: Bool,
        canCleanupStaleHelpers: Bool,
        canProvideScreenCaptureExclusions: Bool,
        canCaptureCleanMedia: Bool = false
    ) {
        self.canDetectWindows = canDetectWindows
        self.canHideSingleWindowCrossProcess = canHideSingleWindowCrossProcess
        self.canCleanupStaleHelpers = canCleanupStaleHelpers
        self.canProvideScreenCaptureExclusions = canProvideScreenCaptureExclusions
        self.canCaptureCleanMedia = canCaptureCleanMedia
    }
}

/// 供外部 `ScreenCaptureKit` 消费的排除窗口 ID 导出载荷。
public struct ExclusionExportPayload: Codable, Equatable, Sendable {
    public let version: String
    public let platform: String
    public let overlayCount: Int
    public let windowIDs: [UInt32]
    public let note: String

    public init(
        version: String,
        platform: String,
        overlayCount: Int,
        windowIDs: [UInt32],
        note: String
    ) {
        self.version = version
        self.platform = platform
        self.overlayCount = overlayCount
        self.windowIDs = windowIDs
        self.note = note
    }
}

/// 后端执行结果。
public struct BackendActionResult: Codable, Equatable, Sendable {
    public let success: Bool
    public let message: String
    public let affectedPIDs: [pid_t]
    public let excludedWindowIDs: [UInt32]

    public init(
        success: Bool,
        message: String,
        affectedPIDs: [pid_t] = [],
        excludedWindowIDs: [UInt32] = []
    ) {
        self.success = success
        self.message = message
        self.affectedPIDs = affectedPIDs
        self.excludedWindowIDs = excludedWindowIDs
    }
}

/// 覆盖层隐藏/管理后端协议抽象。
///
/// 设计说明：
/// 默认提供的 `PublicFallbackBackend` 严格仅使用 macOS 公开 API（不要求关闭 SIP，也不进行任何代码注入）。
public protocol OverlayHideBackend {
    var name: String { get }
    var requiresSIPDisabled: Bool { get }
    var cleanCaptureSupported: Bool { get }
    var capabilities: HideBackendCapabilities { get }
    var statusSummary: String { get }

    /// 尝试跨进程隐藏或恢复单个覆盖层窗口。
    func setOverlayHidden(_ hidden: Bool, targets: [OverlayWindowInfo]) -> BackendActionResult

    /// 清理/重启残留的 Codex Computer Use 辅助进程（如 SkyComputerUseService / skydive）。
    func cleanupStaleHelpers(force: Bool) -> BackendActionResult

    /// 提取适用于 ScreenCaptureKit `SCContentFilter(display:excludingWindows:)` 的目标窗口 ID 列表。
    func screenCaptureExclusionWindowIDs(from windows: [OverlayWindowInfo]) -> [CGWindowID]
}

/// 默认公开 API 后端（SIP 安全、零注入、无需额外内核或系统改动）。
public final class PublicFallbackBackend: OverlayHideBackend, Sendable {
    public static let version = MacOSAppInfo.version

    public let name = "PublicFallbackBackend"
    public let requiresSIPDisabled = false
    public let cleanCaptureSupported: Bool
    public let capabilities: HideBackendCapabilities

    public var statusSummary: String {
        "公开 API 安全模式 v\(Self.version)（SIP 保持开启，不注入进程）：支持探测覆盖层、清理残留辅助进程、导出 CGWindowID 排除列表，并通过 ScreenCaptureKit 提供洁净截图/MP4 录屏；不支持跨进程将其他应用单窗设为透明。"
    }

    public let detector: OverlayDetector

    public init(detector: OverlayDetector = OverlayDetector()) {
        self.detector = detector
        let captureSupported = PermissionChecker.isCleanCaptureSupported()
        self.cleanCaptureSupported = captureSupported
        self.capabilities = HideBackendCapabilities(
            canDetectWindows: true,
            canHideSingleWindowCrossProcess: false,
            canCleanupStaleHelpers: true,
            canProvideScreenCaptureExclusions: true,
            canCaptureCleanMedia: captureSupported
        )
    }

    public func setOverlayHidden(_ hidden: Bool, targets: [OverlayWindowInfo]) -> BackendActionResult {
        let windowIDs = targets.map { $0.windowID }
        let actionLabel = hidden ? "隐藏" : "恢复"
        let message = """
        当前处于 macOS 公开 API 安全模式 v\(Self.version)（默认开启 SIP）：无法跨进程\(actionLabel)其他应用的单个悬浮覆盖层窗口（命中 \(targets.count) 个候选窗口）。
        原因：WindowServer / SkyLight 对跨进程窗口透明度与层序修改有 SIP 与 Entitlements 强限制；AXUIElement 亦无法修改无边框悬浮覆盖层的 alpha。自 macOS 15 起 ScreenCaptureKit 已忽略 NSWindow.sharingType = .none，排窗权位于采集端。
        可用替代方案：
        1) 使用 --capture <png> 或 --record <mp4> 通过 ScreenCaptureKit 生成排除覆盖层窗口的洁净截图/录屏；
        2) 使用 --cleanup 终止残留的 SkyComputerUseService / skydive 辅助进程（处理任务结束后的幽灵光标）；
        3) 在自定义采集流中使用本工具导出的 CGWindowID 列表构建 SCContentFilter(display:excludingWindows:)。
        """
        return BackendActionResult(
            success: false,
            message: message,
            affectedPIDs: [],
            excludedWindowIDs: windowIDs
        )
    }

    public func cleanupStaleHelpers(force: Bool = false) -> BackendActionResult {
        let helpers = detector.findRelatedProcesses().filter { $0.isHelperService }
        guard !helpers.isEmpty else {
            return BackendActionResult(
                success: true,
                message: "未检测到运行中的 Codex Computer Use 辅助进程（如 SkyComputerUseService / skydive）。",
                affectedPIDs: []
            )
        }

        var affected: [pid_t] = []
        var failed: [String] = []

        for helper in helpers {
            guard let app = NSRunningApplication(processIdentifier: helper.pid) else {
                failed.append("\(helper.name)(pid=\(helper.pid), 无法获取进程句柄)")
                continue
            }
            let terminated = force ? app.forceTerminate() : app.terminate()
            if terminated {
                affected.append(helper.pid)
            } else {
                failed.append("\(helper.name)(pid=\(helper.pid))")
            }
        }

        if failed.isEmpty {
            let mode = force ? "强制" : "优雅"
            return BackendActionResult(
                success: true,
                message: "已\(mode)请求终止 \(affected.count) 个辅助进程，以清理可能的残留覆盖层/虚拟鼠标。",
                affectedPIDs: affected
            )
        } else {
            let mode = force ? "强制" : "优雅"
            return BackendActionResult(
                success: false,
                message: "已\(mode)请求终止 \(affected.count) 个辅助进程；以下进程未响应：\(failed.joined(separator: ", "))。可重试 --force-cleanup 或重启 Codex。",
                affectedPIDs: affected
            )
        }
    }

    public func screenCaptureExclusionWindowIDs(from windows: [OverlayWindowInfo]) -> [CGWindowID] {
        var seen = Set<CGWindowID>()
        var result: [CGWindowID] = []
        for win in windows where win.isLikelyOverlay {
            if seen.insert(win.windowID).inserted {
                result.append(win.windowID)
            }
        }
        return result
    }

    /// 导出适用于外部 `ScreenCaptureKit` 排窗的 JSON 载荷。
    public func exportExclusionPayload(from windows: [OverlayWindowInfo]) -> ExclusionExportPayload {
        let ids = screenCaptureExclusionWindowIDs(from: windows)
        return ExclusionExportPayload(
            version: Self.version,
            platform: MacOSAppInfo.platform,
            overlayCount: ids.count,
            windowIDs: ids,
            note: CleanCaptureManager.honestyNote
        )
    }

    /// 构建结构化诊断报告（供 `--diagnose --json` 与菜单栏排障使用）。
    public func buildDiagnoseReport(includeAllWindows: Bool = true) -> DiagnoseReport {
        let perms = PermissionChecker.currentStatus()
        let procs = detector.findRelatedProcesses()
        let helpers = procs.filter { $0.isHelperService }
        let relatedWindows = includeAllWindows
            ? detector.detectRelatedWindows(includeOffscreen: true)
            : detector.detectOverlays(includeOffscreen: false)
        let overlays = relatedWindows.filter { $0.isLikelyOverlay }
        let exclusionIDs = screenCaptureExclusionWindowIDs(from: overlays)

        let lockURL = SingleInstanceLockPath.defaultLockFileURL()
        let lockDir = SingleInstanceLockPath.defaultLockDirectory()
        let lockSafe = SingleInstanceLockPath.isPrivateLockPathSafe(lockURL, expectedDirectory: lockDir)

        let redactedRulesPath = SingleInstanceLockPath.redactHomePath(detector.rulesLoadResult.path)
        let redactedLockPath = SingleInstanceLockPath.redactHomePath(lockURL.path)
        let redactedRulesWarning = detector.rulesLoadResult.warning.map {
            SingleInstanceLockPath.redactHomePath($0)
        }

        var notes = [statusSummary, CleanCaptureManager.honestyNote]
        notes.append(contentsOf: PermissionChecker.guidanceLines(for: perms))
        if let ruleWarn = redactedRulesWarning {
            notes.append(ruleWarn)
        }

        let formatter = ISO8601DateFormatter()
        return DiagnoseReport(
            version: Self.version,
            platform: MacOSAppInfo.platform,
            osVersion: PermissionChecker.macOSVersionString(),
            timestampISO8601: formatter.string(from: Date()),
            backend: name,
            requiresSIPDisabled: requiresSIPDisabled,
            cleanCaptureSupported: cleanCaptureSupported,
            cleanCaptureStrategy: CleanCaptureManager.currentStrategyDescription(),
            capabilities: capabilities,
            permissions: perms,
            rulesSource: detector.rulesLoadResult.source,
            rulesPath: redactedRulesPath,
            rulesWarning: redactedRulesWarning,
            lockPath: redactedLockPath,
            lockPathSafe: lockSafe,
            relatedProcessCount: procs.count,
            helperProcesses: helpers,
            detectedOverlayCount: overlays.count,
            exclusionWindowIDs: exclusionIDs,
            overlays: overlays,
            notes: notes
        )
    }
}
