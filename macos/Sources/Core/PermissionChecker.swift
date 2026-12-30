import Foundation
import ApplicationServices
import CoreGraphics

/// TCC 隐私权限当前状态快照。
public struct PermissionStatus: Codable, Equatable {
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
                "未授予「屏幕与系统音频录制」权限：CGWindowListCopyWindowInfo 将无法读取其他进程窗口标题（kCGWindowName），但仍可读取 PID、层级与边界。"
            )
        }
        if !status.accessibilityGranted {
            lines.append(
                "未授予「辅助功能」权限：无法使用 AXUIElement 检查或操作目标应用的标准窗口（注意：即使授权，macOS 公开 API 仍不能跨进程修改悬浮覆盖层透明度）。"
            )
        }
        if lines.isEmpty {
            lines.append("必要权限均已就绪。")
        }
        return lines
    }
}
