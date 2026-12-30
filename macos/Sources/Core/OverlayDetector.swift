import Foundation
import AppKit
import CoreGraphics

/// 被检测到的窗口信息快照。
public struct OverlayWindowInfo: Codable, Equatable, Identifiable {
    public var id: UInt32 { windowID }

    public let windowID: CGWindowID
    public let ownerPID: pid_t
    public let ownerName: String
    public let bundleIdentifier: String?
    public let windowName: String?
    public let x: Double
    public let y: Double
    public let width: Double
    public let height: Double
    public let layer: Int
    public let alpha: Double
    public let isOnScreen: Bool
    public let isLikelyOverlay: Bool
    public let isLikelyStaleCursor: Bool
    public let matchReason: String

    public var bounds: CGRect {
        CGRect(x: x, y: y, width: width, height: height)
    }
}

/// 正在运行的 Codex Computer Use 辅助进程快照。
public struct HelperProcessInfo: Codable, Equatable, Identifiable {
    public var id: pid_t { pid }

    public let pid: pid_t
    public let name: String
    public let bundleIdentifier: String?
    public let isHelperService: Bool
}

/// 基于公开 CoreGraphics API（`CGWindowListCopyWindowInfo`）探测 Codex / SkyCUA 覆盖层窗口。
public final class OverlayDetector {
    /// 已知或高概率关联 Codex Computer Use / SkyCUA 的进程名关键字（小写比较）。
    public static let defaultProcessKeywords: [String] = [
        "skycomputeruseservice",
        "skycomputeruseclient",
        "skycua",
        "codex-computer-use",
        "codex computer use"
    ]

    /// 已知或高概率关联的 Bundle ID 前缀（小写比较）。
    public static let defaultBundlePrefixes: [String] = [
        "com.openai.sky",
        "com.openai.codex"
    ]

    /// 主应用进程名关键词（命中后仅在高图层或覆盖层特征时判定为覆盖层）。
    public static let mainAppKeywords: [String] = [
        "codex"
    ]

    /// 覆盖层窗口标题常见关键字（仅在有 Screen Recording 权限时可读到 kCGWindowName）。
    public static let overlayNameKeywords: [String] = [
        "cursor",
        "overlay",
        "border",
        "pip",
        "indicator",
        "frame"
    ]

    public init() {}

    /// 枚举当前系统中所有关联 Codex / SkyCUA 的运行中进程。
    public func findRelatedProcesses() -> [HelperProcessInfo] {
        var results: [HelperProcessInfo] = []
        for app in NSWorkspace.shared.runningApplications {
            let localized = app.localizedName ?? ""
            let execName = app.executableURL?.lastPathComponent ?? ""
            let bundleID = app.bundleIdentifier ?? ""

            let lowerLocalized = localized.lowercased()
            let lowerExec = execName.lowercased()
            let lowerBundle = bundleID.lowercased()

            let isHelper = Self.defaultProcessKeywords.contains { key in
                lowerLocalized.contains(key) || lowerExec.contains(key) || lowerBundle.contains(key)
            } || lowerBundle.hasPrefix("com.openai.sky")

            let isMainApp = Self.mainAppKeywords.contains { key in
                lowerLocalized == key || lowerExec == key
            } || lowerBundle.hasPrefix("com.openai.codex")

            if isHelper || isMainApp {
                results.append(
                    HelperProcessInfo(
                        pid: app.processIdentifier,
                        name: localized.isEmpty ? execName : localized,
                        bundleIdentifier: bundleID.isEmpty ? nil : bundleID,
                        isHelperService: isHelper
                    )
                )
            }
        }
        return results
    }

    /// 扫描当前系统中所有属于 Codex / SkyCUA 的窗口（包括主窗口与疑似覆盖层窗口）。
    /// - Parameter includeOffscreen: 是否包含当前不在屏幕上的窗口。
    public func detectRelatedWindows(includeOffscreen: Bool = true) -> [OverlayWindowInfo] {
        let options: CGWindowListOption = includeOffscreen
            ? [.optionAll]
            : [.optionOnScreenOnly, .excludeDesktopElements]

        guard let rawList = CGWindowListCopyWindowInfo(options, kCGNullWindowID) as? [[String: Any]] else {
            return []
        }

        // 建立 PID -> NSRunningApplication 缓存，避免重复查询。
        var appByPID: [pid_t: NSRunningApplication] = [:]
        for app in NSWorkspace.shared.runningApplications {
            appByPID[app.processIdentifier] = app
        }

        var results: [OverlayWindowInfo] = []
        for entry in rawList {
            guard let pidValue = entry[kCGWindowOwnerPID as String] as? pid_t,
                  let windowIDValue = entry[kCGWindowNumber as String] as? UInt32 else {
                continue
            }

            let ownerName = (entry[kCGWindowOwnerName as String] as? String) ?? ""
            let windowName = entry[kCGWindowName as String] as? String
            let layer = (entry[kCGWindowLayer as String] as? Int) ?? 0
            let alpha = (entry[kCGWindowAlpha as String] as? Double) ?? 1.0
            let isOnScreen = (entry[kCGWindowIsOnscreen as String] as? Bool) ?? false

            let runningApp = appByPID[pidValue]
            let bundleID = runningApp?.bundleIdentifier
            let execName = runningApp?.executableURL?.lastPathComponent ?? ""

            let lowerOwner = ownerName.lowercased()
            let lowerExec = execName.lowercased()
            let lowerBundle = (bundleID ?? "").lowercased()

            let matchedHelper = Self.defaultProcessKeywords.contains { key in
                lowerOwner.contains(key) || lowerExec.contains(key) || lowerBundle.contains(key)
            } || lowerBundle.hasPrefix("com.openai.sky")

            let matchedBundle = Self.defaultBundlePrefixes.contains { prefix in
                lowerBundle.hasPrefix(prefix)
            }

            let matchedMainApp = Self.mainAppKeywords.contains { key in
                lowerOwner == key || lowerExec == key || lowerOwner.hasPrefix("codex ")
            }

            guard matchedHelper || matchedBundle || matchedMainApp else {
                continue
            }

            var boundsRect = CGRect.zero
            if let boundsDict = entry[kCGWindowBounds as String] as? [String: Any] {
                boundsRect = CGRect(dictionaryRepresentation: boundsDict as CFDictionary) ?? .zero
            }

            let lowerTitle = (windowName ?? "").lowercased()
            let titleLooksLikeOverlay = Self.overlayNameKeywords.contains { key in
                lowerTitle.contains(key)
            }

            let isSmallFloating = layer > 0
                && boundsRect.width > 0
                && boundsRect.height > 0
                && boundsRect.width <= 160
                && boundsRect.height <= 160

            var reasons: [String] = []
            if matchedHelper { reasons.append("helper-process") }
            if matchedBundle { reasons.append("bundle-id") }
            if matchedMainApp && !matchedHelper { reasons.append("codex-main-process") }
            if layer > 0 { reasons.append("elevated-layer(\(layer))") }
            if titleLooksLikeOverlay { reasons.append("overlay-title") }
            if isSmallFloating { reasons.append("small-floating-cursor-candidate") }

            let isLikelyOverlay = layer > 0 || titleLooksLikeOverlay || (matchedHelper && alpha > 0)
            let isLikelyStaleCursor = isOnScreen && isSmallFloating && (matchedHelper || lowerTitle.contains("cursor"))

            results.append(
                OverlayWindowInfo(
                    windowID: windowIDValue,
                    ownerPID: pidValue,
                    ownerName: ownerName.isEmpty ? execName : ownerName,
                    bundleIdentifier: bundleID,
                    windowName: windowName,
                    x: boundsRect.origin.x,
                    y: boundsRect.origin.y,
                    width: boundsRect.size.width,
                    height: boundsRect.size.height,
                    layer: layer,
                    alpha: alpha,
                    isOnScreen: isOnScreen,
                    isLikelyOverlay: isLikelyOverlay,
                    isLikelyStaleCursor: isLikelyStaleCursor,
                    matchReason: reasons.joined(separator: ",")
                )
            )
        }

        // 将疑似覆盖层、高图层、在屏窗口排在前面。
        return results.sorted { lhs, rhs in
            if lhs.isLikelyOverlay != rhs.isLikelyOverlay {
                return lhs.isLikelyOverlay && !rhs.isLikelyOverlay
            }
            if lhs.layer != rhs.layer {
                return lhs.layer > rhs.layer
            }
            if lhs.isOnScreen != rhs.isOnScreen {
                return lhs.isOnScreen && !rhs.isOnScreen
            }
            return lhs.windowID < rhs.windowID
        }
    }

    /// 仅返回疑似覆盖层窗口（蓝色边框 / 虚拟鼠标 / PiP 悬浮层）。
    public func detectOverlays(includeOffscreen: Bool = false) -> [OverlayWindowInfo] {
        return detectRelatedWindows(includeOffscreen: includeOffscreen).filter { $0.isLikelyOverlay }
    }
}
