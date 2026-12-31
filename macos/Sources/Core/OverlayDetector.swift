import Foundation
import AppKit
import CoreGraphics

/// 外置/内置覆盖层识别规则配置。
public struct DetectionRules: Codable, Equatable, Sendable {
    public let processKeywords: [String]
    public let bundlePrefixes: [String]
    public let helperBundlePrefixes: [String]
    public let mainAppKeywords: [String]
    public let overlayNameKeywords: [String]
    public let staleCursorMaxDimension: Double
    public let minOverlayScore: Int

    public init(
        processKeywords: [String],
        bundlePrefixes: [String],
        helperBundlePrefixes: [String] = ["com.openai.sky"],
        mainAppKeywords: [String],
        overlayNameKeywords: [String],
        staleCursorMaxDimension: Double = 160,
        minOverlayScore: Int = 2
    ) {
        self.processKeywords = processKeywords
        self.bundlePrefixes = bundlePrefixes
        self.helperBundlePrefixes = helperBundlePrefixes
        self.mainAppKeywords = mainAppKeywords
        self.overlayNameKeywords = overlayNameKeywords
        self.staleCursorMaxDimension = staleCursorMaxDimension
        self.minOverlayScore = minOverlayScore
    }

    /// 内置默认规则（含 SkyComputerUseService / skydive 等 helper 变体）。
    public static let builtIn = DetectionRules(
        processKeywords: [
            "skycomputeruseservice",
            "skycomputeruseclient",
            "skycua",
            "skydive",
            "openai-skydive",
            "openai-skydive-taskbar",
            "codex-computer-use",
            "codex computer use"
        ],
        bundlePrefixes: [
            "com.openai.sky",
            "com.openai.codex"
        ],
        helperBundlePrefixes: [
            "com.openai.sky"
        ],
        mainAppKeywords: [
            "codex"
        ],
        overlayNameKeywords: [
            "cursor",
            "overlay",
            "border",
            "pip",
            "indicator",
            "frame",
            "hud",
            "highlight",
            "computer use"
        ],
        staleCursorMaxDimension: 160,
        minOverlayScore: 2
    )

    /// 默认外置规则文件路径：`~/.config/codex-overlay-hider/rules.json`。
    public static func defaultRulesURL(
        homeDirectoryURL: URL = FileManager.default.homeDirectoryForCurrentUser
    ) -> URL {
        homeDirectoryURL.appendingPathComponent(MacOSAppInfo.defaultRulesRelativePath, isDirectory: false)
    }

    /// 供部分字段覆盖解析使用的中间结构。
    private struct PartialRules: Decodable {
        let processKeywords: [String]?
        let bundlePrefixes: [String]?
        let helperBundlePrefixes: [String]?
        let mainAppKeywords: [String]?
        let overlayNameKeywords: [String]?
        let staleCursorMaxDimension: Double?
        let minOverlayScore: Int?
    }

    /// 从 JSON 数据解析规则；缺失字段保留内置默认值，格式错误时安全回退内置规则。
    public static func load(from data: Data, path: String = "<memory>") -> DetectionRulesLoadResult {
        do {
            let partial = try JSONDecoder().decode(PartialRules.self, from: data)
            let mergedProcess = normalizedNonEmpty(partial.processKeywords) ?? builtIn.processKeywords
            let mergedBundles = normalizedNonEmpty(partial.bundlePrefixes) ?? builtIn.bundlePrefixes
            let mergedHelperBundles = partial.helperBundlePrefixes.map {
                $0.map { $0.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() }.filter { !$0.isEmpty }
            } ?? builtIn.helperBundlePrefixes
            let mergedMainApps = normalizedNonEmpty(partial.mainAppKeywords) ?? builtIn.mainAppKeywords
            let mergedOverlayNames = normalizedNonEmpty(partial.overlayNameKeywords) ?? builtIn.overlayNameKeywords

            let mergedMaxDim: Double
            if let value = partial.staleCursorMaxDimension, value > 0, value.isFinite {
                mergedMaxDim = value
            } else {
                mergedMaxDim = builtIn.staleCursorMaxDimension
            }

            let mergedMinScore: Int
            if let value = partial.minOverlayScore, value >= 1 && value <= 10 {
                mergedMinScore = value
            } else {
                mergedMinScore = builtIn.minOverlayScore
            }

            let merged = DetectionRules(
                processKeywords: mergedProcess,
                bundlePrefixes: mergedBundles,
                helperBundlePrefixes: mergedHelperBundles,
                mainAppKeywords: mergedMainApps,
                overlayNameKeywords: mergedOverlayNames,
                staleCursorMaxDimension: mergedMaxDim,
                minOverlayScore: mergedMinScore
            )
            return DetectionRulesLoadResult(
                rules: merged,
                source: "external",
                path: path,
                usedFallback: false,
                warning: nil
            )
        } catch {
            return DetectionRulesLoadResult(
                rules: builtIn,
                source: "built-in-fallback",
                path: path,
                usedFallback: true,
                warning: "外置规则 JSON 解析失败，已回退内置规则: \(error.localizedDescription)"
            )
        }
    }

    /// 从磁盘加载外置规则文件；不存在时静默使用内置规则，损坏时安全回退。
    public static func loadFromDisk(url: URL? = nil) -> DetectionRulesLoadResult {
        let targetURL = url ?? defaultRulesURL()
        let path = targetURL.path

        guard FileManager.default.fileExists(atPath: path) else {
            return DetectionRulesLoadResult(
                rules: builtIn,
                source: "built-in",
                path: path,
                usedFallback: false,
                warning: nil
            )
        }

        do {
            let data = try Data(contentsOf: targetURL)
            return load(from: data, path: path)
        } catch {
            return DetectionRulesLoadResult(
                rules: builtIn,
                source: "built-in-fallback",
                path: path,
                usedFallback: true,
                warning: "无法读取外置规则文件，已回退内置规则: \(error.localizedDescription)"
            )
        }
    }

    private static func normalizedNonEmpty(_ items: [String]?) -> [String]? {
        guard let items = items else { return nil }
        let cleaned = items
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() }
            .filter { !$0.isEmpty }
        return cleaned.isEmpty ? nil : cleaned
    }
}

/// 规则加载结果描述。
public struct DetectionRulesLoadResult: Equatable, Sendable {
    public let rules: DetectionRules
    public let source: String
    public let path: String
    public let usedFallback: Bool
    public let warning: String?

    public init(
        rules: DetectionRules,
        source: String,
        path: String,
        usedFallback: Bool,
        warning: String?
    ) {
        self.rules = rules
        self.source = source
        self.path = path
        self.usedFallback = usedFallback
        self.warning = warning
    }
}

/// 纯值类型窗口原始快照，便于脱离 WindowServer 进行单元测试。
public struct RawWindowSnapshot: Codable, Equatable, Sendable {
    public let windowID: CGWindowID
    public let ownerPID: pid_t
    public let ownerName: String
    public let executableName: String
    public let bundleIdentifier: String?
    public let windowName: String?
    public let x: Double
    public let y: Double
    public let width: Double
    public let height: Double
    public let layer: Int
    public let alpha: Double
    public let isOnScreen: Bool

    public init(
        windowID: CGWindowID,
        ownerPID: pid_t,
        ownerName: String,
        executableName: String = "",
        bundleIdentifier: String? = nil,
        windowName: String? = nil,
        x: Double = 0,
        y: Double = 0,
        width: Double,
        height: Double,
        layer: Int,
        alpha: Double = 1.0,
        isOnScreen: Bool = true
    ) {
        self.windowID = windowID
        self.ownerPID = ownerPID
        self.ownerName = ownerName
        self.executableName = executableName
        self.bundleIdentifier = bundleIdentifier
        self.windowName = windowName
        self.x = x
        self.y = y
        self.width = width
        self.height = height
        self.layer = layer
        self.alpha = alpha
        self.isOnScreen = isOnScreen
    }
}

/// 被检测到的窗口信息快照。
public struct OverlayWindowInfo: Codable, Equatable, Identifiable, Sendable {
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
    public let overlayScore: Int
    public let matchReason: String

    public init(
        windowID: CGWindowID,
        ownerPID: pid_t,
        ownerName: String,
        bundleIdentifier: String?,
        windowName: String?,
        x: Double,
        y: Double,
        width: Double,
        height: Double,
        layer: Int,
        alpha: Double,
        isOnScreen: Bool,
        isLikelyOverlay: Bool,
        isLikelyStaleCursor: Bool,
        overlayScore: Int = 0,
        matchReason: String
    ) {
        self.windowID = windowID
        self.ownerPID = ownerPID
        self.ownerName = ownerName
        self.bundleIdentifier = bundleIdentifier
        self.windowName = windowName
        self.x = x
        self.y = y
        self.width = width
        self.height = height
        self.layer = layer
        self.alpha = alpha
        self.isOnScreen = isOnScreen
        self.isLikelyOverlay = isLikelyOverlay
        self.isLikelyStaleCursor = isLikelyStaleCursor
        self.overlayScore = overlayScore
        self.matchReason = matchReason
    }

    public var bounds: CGRect {
        CGRect(x: x, y: y, width: width, height: height)
    }
}

/// 正在运行的 Codex Computer Use 辅助进程快照。
public struct HelperProcessInfo: Codable, Equatable, Identifiable, Sendable {
    public var id: pid_t { pid }

    public let pid: pid_t
    public let name: String
    public let bundleIdentifier: String?
    public let isHelperService: Bool

    public init(pid: pid_t, name: String, bundleIdentifier: String?, isHelperService: Bool) {
        self.pid = pid
        self.name = name
        self.bundleIdentifier = bundleIdentifier
        self.isHelperService = isHelperService
    }
}

/// 基于公开 CoreGraphics API（`CGWindowListCopyWindowInfo`）探测 Codex / SkyCUA 覆盖层窗口。
public final class OverlayDetector: Sendable {
    /// 保留原有静态常量别名，指向内置规则默认集合。
    public static let defaultProcessKeywords: [String] = DetectionRules.builtIn.processKeywords
    public static let defaultBundlePrefixes: [String] = DetectionRules.builtIn.bundlePrefixes
    public static let mainAppKeywords: [String] = DetectionRules.builtIn.mainAppKeywords
    public static let overlayNameKeywords: [String] = DetectionRules.builtIn.overlayNameKeywords

    public let rules: DetectionRules
    public let rulesLoadResult: DetectionRulesLoadResult

    public init(rules: DetectionRules? = nil, rulesURL: URL? = nil) {
        if let explicitRules = rules {
            self.rules = explicitRules
            self.rulesLoadResult = DetectionRulesLoadResult(
                rules: explicitRules,
                source: "injected",
                path: rulesURL?.path ?? "<in-memory>",
                usedFallback: false,
                warning: nil
            )
        } else {
            let loaded = DetectionRules.loadFromDisk(url: rulesURL)
            self.rules = loaded.rules
            self.rulesLoadResult = loaded
        }
    }

    /// 纯函数：判断给定进程信息是否匹配 helper 或主应用。
    public static func matchProcessIdentity(
        localizedName: String,
        executableName: String,
        bundleIdentifier: String?,
        rules: DetectionRules = .builtIn
    ) -> (isHelper: Bool, isMainApp: Bool, matchedBundle: Bool) {
        let lowerLocalized = localizedName.lowercased()
        let lowerExec = executableName.lowercased()
        let lowerBundle = (bundleIdentifier ?? "").lowercased()

        let isHelper = rules.processKeywords.contains { key in
            lowerLocalized.contains(key) || lowerExec.contains(key) || lowerBundle.contains(key)
        } || rules.helperBundlePrefixes.contains { prefix in
            lowerBundle.hasPrefix(prefix)
        }

        let matchedBundle = rules.bundlePrefixes.contains { prefix in
            lowerBundle.hasPrefix(prefix)
        }

        let isMainApp = rules.mainAppKeywords.contains { key in
            lowerLocalized == key || lowerExec == key || lowerLocalized.hasPrefix(key + " ")
        } || (matchedBundle && !isHelper)

        return (isHelper, isMainApp, matchedBundle)
    }

    /// 纯函数：对单个窗口快照打分并分类，无任何系统调用副作用。
    /// 若窗口不属于 Codex / SkyCUA / Skydive 相关进程，返回 `nil`。
    public static func classifyWindow(
        _ snapshot: RawWindowSnapshot,
        rules: DetectionRules = .builtIn
    ) -> OverlayWindowInfo? {
        let identity = matchProcessIdentity(
            localizedName: snapshot.ownerName,
            executableName: snapshot.executableName,
            bundleIdentifier: snapshot.bundleIdentifier,
            rules: rules
        )

        guard identity.isHelper || identity.matchedBundle || identity.isMainApp else {
            return nil
        }

        let lowerTitle = (snapshot.windowName ?? "").lowercased()
        let titleLooksLikeOverlay = rules.overlayNameKeywords.contains { key in
            lowerTitle.contains(key)
        }

        let isVisibleAlpha = snapshot.alpha > 0.01
        let isPositiveSize = snapshot.width > 0 && snapshot.height > 0
        let isSmallFloating = snapshot.layer > 0
            && isPositiveSize
            && snapshot.width <= rules.staleCursorMaxDimension
            && snapshot.height <= rules.staleCursorMaxDimension
        let isLargeScreenCovering = snapshot.layer > 0
            && snapshot.width >= 640
            && snapshot.height >= 400

        // 显式收窄判定逻辑：
        // 1) 不再无条件将 `matchedHelper && alpha > 0` 视为覆盖层；
        // 2) 对非 helper 主进程的高图层窗口，避免把普通弹窗/tooltip 误判为覆盖层。
        var score = 0
        var reasons: [String] = []

        if identity.isHelper {
            score += 1
            reasons.append("helper-process")
        }
        if identity.matchedBundle {
            reasons.append("bundle-id")
        }
        if identity.isMainApp && !identity.isHelper {
            reasons.append("codex-main-process")
        }
        if snapshot.layer > 0 {
            if identity.isHelper || titleLooksLikeOverlay || isSmallFloating || isLargeScreenCovering {
                score += 2
            } else {
                score += 1
            }
            reasons.append("elevated-layer(\(snapshot.layer))")
        }
        if titleLooksLikeOverlay {
            score += 2
            reasons.append("overlay-title")
        }
        if isSmallFloating {
            score += 1
            reasons.append("small-floating-cursor-candidate")
        }
        if isLargeScreenCovering && identity.isMainApp && !identity.isHelper {
            reasons.append("large-elevated-frame")
        }
        if !isVisibleAlpha {
            reasons.append("fully-transparent")
        }
        if !isPositiveSize {
            reasons.append("zero-size")
        }

        let isLikelyOverlay = isVisibleAlpha && isPositiveSize && score >= rules.minOverlayScore
        let isLikelyStaleCursor = snapshot.isOnScreen
            && isVisibleAlpha
            && isSmallFloating
            && (identity.isHelper || lowerTitle.contains("cursor"))

        reasons.append("score=\(score)")

        return OverlayWindowInfo(
            windowID: snapshot.windowID,
            ownerPID: snapshot.ownerPID,
            ownerName: snapshot.ownerName.isEmpty ? snapshot.executableName : snapshot.ownerName,
            bundleIdentifier: snapshot.bundleIdentifier,
            windowName: snapshot.windowName,
            x: snapshot.x,
            y: snapshot.y,
            width: snapshot.width,
            height: snapshot.height,
            layer: snapshot.layer,
            alpha: snapshot.alpha,
            isOnScreen: snapshot.isOnScreen,
            isLikelyOverlay: isLikelyOverlay,
            isLikelyStaleCursor: isLikelyStaleCursor,
            overlayScore: score,
            matchReason: reasons.joined(separator: ",")
        )
    }

    /// 枚举当前系统中所有关联 Codex / SkyCUA / Skydive 的运行中进程。
    public func findRelatedProcesses() -> [HelperProcessInfo] {
        var results: [HelperProcessInfo] = []
        for app in NSWorkspace.shared.runningApplications {
            let localized = app.localizedName ?? ""
            let execName = app.executableURL?.lastPathComponent ?? ""
            let bundleID = app.bundleIdentifier

            let identity = Self.matchProcessIdentity(
                localizedName: localized,
                executableName: execName,
                bundleIdentifier: bundleID,
                rules: rules
            )

            if identity.isHelper || identity.isMainApp {
                results.append(
                    HelperProcessInfo(
                        pid: app.processIdentifier,
                        name: localized.isEmpty ? execName : localized,
                        bundleIdentifier: (bundleID?.isEmpty == false) ? bundleID : nil,
                        isHelperService: identity.isHelper
                    )
                )
            }
        }
        return results
    }

    /// 纯函数：从 `CGWindowListCopyWindowInfo` 原始字典经 `NSNumber` 安全解析出 `RawWindowSnapshot`，
    /// 规避 `CFNumber` 直接 `as? UInt32` / `as? pid_t` 在 Swift 中桥接失败的隐患。
    public static func parseWindowEntry(
        _ entry: [String: Any],
        executableName: String = "",
        bundleIdentifier: String? = nil
    ) -> RawWindowSnapshot? {
        guard let pidNumber = entry[kCGWindowOwnerPID as String] as? NSNumber,
              let windowIDNumber = entry[kCGWindowNumber as String] as? NSNumber else {
            return nil
        }

        let pidValue = pid_t(pidNumber.int32Value)
        let windowIDValue = CGWindowID(windowIDNumber.uint32Value)
        let ownerName = (entry[kCGWindowOwnerName as String] as? String) ?? ""
        let windowName = entry[kCGWindowName as String] as? String
        let layer = (entry[kCGWindowLayer as String] as? NSNumber)?.intValue ?? 0
        let alpha = (entry[kCGWindowAlpha as String] as? NSNumber)?.doubleValue ?? 1.0
        let isOnScreen = (entry[kCGWindowIsOnscreen as String] as? NSNumber)?.boolValue ?? false

        var boundsRect = CGRect.zero
        if let boundsDict = entry[kCGWindowBounds as String] as? [String: Any] {
            boundsRect = CGRect(dictionaryRepresentation: boundsDict as CFDictionary) ?? .zero
        }

        return RawWindowSnapshot(
            windowID: windowIDValue,
            ownerPID: pidValue,
            ownerName: ownerName,
            executableName: executableName,
            bundleIdentifier: bundleIdentifier,
            windowName: windowName,
            x: boundsRect.origin.x,
            y: boundsRect.origin.y,
            width: boundsRect.size.width,
            height: boundsRect.size.height,
            layer: layer,
            alpha: alpha,
            isOnScreen: isOnScreen
        )
    }

    /// 扫描当前系统中所有属于 Codex / SkyCUA / Skydive 的窗口（包括主窗口与疑似覆盖层窗口）。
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
            guard let pidNumber = entry[kCGWindowOwnerPID as String] as? NSNumber else {
                continue
            }
            let runningApp = appByPID[pid_t(pidNumber.int32Value)]
            let bundleID = runningApp?.bundleIdentifier
            let execName = runningApp?.executableURL?.lastPathComponent ?? ""

            guard let snapshot = Self.parseWindowEntry(
                entry,
                executableName: execName,
                bundleIdentifier: bundleID
            ) else {
                continue
            }

            if let classified = Self.classifyWindow(snapshot, rules: rules) {
                results.append(classified)
            }
        }

        // 将疑似覆盖层、高分、高图层、在屏窗口排在前面。
        return results.sorted { lhs, rhs in
            if lhs.isLikelyOverlay != rhs.isLikelyOverlay {
                return lhs.isLikelyOverlay && !rhs.isLikelyOverlay
            }
            if lhs.overlayScore != rhs.overlayScore {
                return lhs.overlayScore > rhs.overlayScore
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
