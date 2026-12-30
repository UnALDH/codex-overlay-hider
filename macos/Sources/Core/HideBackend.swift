import Foundation
import AppKit
import CoreGraphics

/// 后端能力描述，供 CLI 与菜单栏诚实展示当前 macOS 平台的能力边界。
public struct HideBackendCapabilities: Codable, Equatable {
    public let canDetectWindows: Bool
    public let canHideSingleWindowCrossProcess: Bool
    public let canCleanupStaleHelpers: Bool
    public let canProvideScreenCaptureExclusions: Bool

    public init(
        canDetectWindows: Bool,
        canHideSingleWindowCrossProcess: Bool,
        canCleanupStaleHelpers: Bool,
        canProvideScreenCaptureExclusions: Bool
    ) {
        self.canDetectWindows = canDetectWindows
        self.canHideSingleWindowCrossProcess = canHideSingleWindowCrossProcess
        self.canCleanupStaleHelpers = canCleanupStaleHelpers
        self.canProvideScreenCaptureExclusions = canProvideScreenCaptureExclusions
    }
}

/// 后端执行结果。
public struct BackendActionResult: Codable, Equatable {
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
/// 若未来用户希望在已自行关闭 SIP 的本机环境试验受限窗口层操作，应通过独立的可选扩展模块实现此协议，
/// 而非污染核心 MVP 目标。
public protocol OverlayHideBackend {
    var name: String { get }
    var requiresSIPDisabled: Bool { get }
    var capabilities: HideBackendCapabilities { get }
    var statusSummary: String { get }

    /// 尝试跨进程隐藏或恢复单个覆盖层窗口。
    func setOverlayHidden(_ hidden: Bool, targets: [OverlayWindowInfo]) -> BackendActionResult

    /// 清理/重启残留的 Codex Computer Use 辅助进程（如 SkyComputerUseService）。
    func cleanupStaleHelpers(force: Bool) -> BackendActionResult

    /// 提取适用于 ScreenCaptureKit `SCContentFilter(display:excludingWindows:)` 的目标窗口 ID 列表。
    func screenCaptureExclusionWindowIDs(from windows: [OverlayWindowInfo]) -> [CGWindowID]
}

/// 默认公开 API 后端（SIP 安全、零注入、无需额外内核或系统改动）。
public final class PublicFallbackBackend: OverlayHideBackend {
    public let name = "PublicFallbackBackend"
    public let requiresSIPDisabled = false

    public let capabilities = HideBackendCapabilities(
        canDetectWindows: true,
        canHideSingleWindowCrossProcess: false,
        canCleanupStaleHelpers: true,
        canProvideScreenCaptureExclusions: true
    )

    public var statusSummary: String {
        "公开 API 安全模式（SIP 保持开启）：支持检测覆盖层、清理残留辅助进程与导出 ScreenCaptureKit 排除列表；不支持跨进程按单窗设为透明。"
    }

    private let detector: OverlayDetector

    public init(detector: OverlayDetector = OverlayDetector()) {
        self.detector = detector
    }

    public func setOverlayHidden(_ hidden: Bool, targets: [OverlayWindowInfo]) -> BackendActionResult {
        let windowIDs = targets.map { $0.windowID }
        let actionLabel = hidden ? "隐藏" : "恢复"
        let message = """
        当前处于 macOS 公开 API 安全模式（默认开启 SIP）：无法跨进程\(actionLabel)其他应用的单个悬浮覆盖层窗口（命中 \(targets.count) 个候选窗口）。
        原因：WindowServer / SkyLight 对跨进程窗口透明度与层序修改有 SIP 与 Entitlements 强限制；AXUIElement 亦无法修改无边框悬浮覆盖层的 alpha。
        可用替代方案：
        1) 使用 --cleanup 终止残留的 SkyComputerUseService / SkyComputerUseClient 辅助进程（处理任务结束后的幽灵光标）；
        2) 在自定义录屏/截图流中使用 ScreenCaptureKit 的 SCContentFilter(display:excludingWindows:) 排除目标 CGWindowID。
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
                message: "未检测到运行中的 Codex Computer Use 辅助进程（如 SkyComputerUseService）。",
                affectedPIDs: []
            )
        }

        var affected: [pid_t] = []
        var failed: [String] = []

        for helper in helpers {
            guard let app = NSRunningApplication(processIdentifier: helper.pid) else {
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
        return windows.filter { $0.isLikelyOverlay }.map { $0.windowID }
    }
}
