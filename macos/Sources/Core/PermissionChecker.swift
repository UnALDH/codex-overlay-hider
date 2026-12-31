import Foundation
import ApplicationServices
import CoreGraphics

/// TCC 隐私权限当前状态快照。
public struct PermissionStatus: Codable, Equatable, Sendable {
    public let accessibilityGranted: Bool
    public let screenRecordingGranted: Bool

    public init(accessibilityGranted: Bool, screenRecordingGranted: Bool) {
        self.accessibilityGranted = accessibilityGranted
        self.screenRecordingGranted = screenRecordingGranted
    }

    public var summaryText: String {
        let ax = accessibilityGranted ? "已授权" : "未授权"
        let sr = screenRecordingGranted ? "已授权" : "未授权"
        return "辅助功能: \(ax) | 屏幕录制: \(sr)"
    }
}

/// 供 `--diagnose --json` 与菜单栏排障使用的结构化诊断快照。
public struct DiagnoseReport: Codable, Equatable, Sendable {
    public let version: String
    public let platform: String
    public let osVersion: String
    public let timestampISO8601: String
    public let backend: String
    public let requiresSIPDisabled: Bool
    public let cleanCaptureSupported: Bool
    public let cleanCaptureStrategy: String
    public let capabilities: HideBackendCapabilities
    public let permissions: PermissionStatus
    public let rulesSource: String
    public let rulesPath: String
    public let rulesWarning: String?
    public let lockPath: String
    public let lockPathSafe: Bool
    public let relatedProcessCount: Int
    public let helperProcesses: [HelperProcessInfo]
    public let detectedOverlayCount: Int
    public let exclusionWindowIDs: [UInt32]
    public let overlays: [OverlayWindowInfo]
    public let notes: [String]

    public init(
        version: String,
        platform: String,
        osVersion: String,
        timestampISO8601: String,
        backend: String,
        requiresSIPDisabled: Bool,
        cleanCaptureSupported: Bool,
        cleanCaptureStrategy: String,
        capabilities: HideBackendCapabilities,
        permissions: PermissionStatus,
        rulesSource: String,
        rulesPath: String,
        rulesWarning: String?,
        lockPath: String,
        lockPathSafe: Bool,
        relatedProcessCount: Int,
        helperProcesses: [HelperProcessInfo],
        detectedOverlayCount: Int,
        exclusionWindowIDs: [UInt32],
        overlays: [OverlayWindowInfo],
        notes: [String]
    ) {
        self.version = version
        self.platform = platform
        self.osVersion = osVersion
        self.timestampISO8601 = timestampISO8601
        self.backend = backend
        self.requiresSIPDisabled = requiresSIPDisabled
        self.cleanCaptureSupported = cleanCaptureSupported
        self.cleanCaptureStrategy = cleanCaptureStrategy
        self.capabilities = capabilities
        self.permissions = permissions
        self.rulesSource = rulesSource
        self.rulesPath = rulesPath
        self.rulesWarning = rulesWarning
        self.lockPath = lockPath
        self.lockPathSafe = lockPathSafe
        self.relatedProcessCount = relatedProcessCount
        self.helperProcesses = helperProcesses
        self.detectedOverlayCount = detectedOverlayCount
        self.exclusionWindowIDs = exclusionWindowIDs
        self.overlays = overlays
        self.notes = notes
    }
}

/// 探测与引导 macOS TCC 权限（仅调用公开 API）。
public enum PermissionChecker {
    /// 获取当前进程的两项关键权限状态。
    public static func currentStatus() -> PermissionStatus {
        let ax = AXIsProcessTrusted()
        let sr = CGPreflightScreenCaptureAccess()
        return PermissionStatus(
            accessibilityGranted: ax,
            screenRecordingGranted: sr
        )
    }

    /// 当前运行系统是否支持 ScreenCaptureKit 洁净截图/录屏（macOS 13.0+）。
    public static func isCleanCaptureSupported() -> Bool {
        if #available(macOS 13.0, *) {
            return true
        }
        return false
    }

    /// 当前 macOS 版本字符串。
    public static func macOSVersionString() -> String {
        let ver = ProcessInfo.processInfo.operatingSystemVersion
        return "\(ver.majorVersion).\(ver.minorVersion).\(ver.patchVersion)"
    }

    /// 触发系统“辅助功能”授权提示。
    /// - Returns: 调用后当前是否已获得辅助功能权限。
    @discardableResult
    public static func requestAccessibilityPrompt() -> Bool {
        let options = [kAXTrustedCheckOptionPrompt.takeUnretainedValue() as String: true] as CFDictionary
        return AXIsProcessTrustedWithOptions(options)
    }

    /// 触发系统“屏幕与系统音频录制”授权提示。
    /// - Returns: 调用时系统返回的授权结果（macOS 上通常需重启应用后完全生效）。
    @discardableResult
    public static func requestScreenRecordingPrompt() -> Bool {
        return CGRequestScreenCaptureAccess()
    }

    /// 生成面向用户的权限说明文案。
    public static func guidanceLines(for status: PermissionStatus) -> [String] {
        var lines: [String] = []
        if !status.screenRecordingGranted {
            lines.append(
                "未授予「屏幕与系统音频录制」权限：CGWindowListCopyWindowInfo 将无法读取其他进程窗口标题（kCGWindowName），且 ScreenCaptureKit 洁净截图/录屏将被阻止。"
            )
        }
        if !status.accessibilityGranted {
            lines.append(
                "未授予「辅助功能」权限：无法使用 AXUIElement 检查或操作目标应用的标准窗口（注意：即使授权，macOS 公开 API 仍不能跨进程修改悬浮覆盖层透明度）。"
            )
        }
        if lines.isEmpty {
            lines.append("必要 TCC 权限均已就绪。")
        }
        return lines
    }
}
