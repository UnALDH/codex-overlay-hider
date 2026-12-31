import XCTest
import Foundation
import CoreGraphics
@testable import CodexOverlayHiderCore

final class OverlayDetectorTests: XCTestCase {
    func testSkyComputerUseServiceElevatedLayerIsOverlay() {
        let snapshot = RawWindowSnapshot(
            windowID: 101,
            ownerPID: 5001,
            ownerName: "SkyComputerUseService",
            executableName: "SkyComputerUseService",
            bundleIdentifier: "com.openai.sky.service",
            windowName: "Border",
            width: 1920,
            height: 1080,
            layer: 25,
            alpha: 1.0,
            isOnScreen: true
        )

        let info = OverlayDetector.classifyWindow(snapshot)
        XCTAssertNotNil(info)
        XCTAssertTrue(info?.isLikelyOverlay == true)
        XCTAssertFalse(info?.isLikelyStaleCursor == true)
        XCTAssertGreaterThanOrEqual(info?.overlayScore ?? 0, 3)
    }

    func testSkydiveVariantsMatchedAndScored() {
        let skydiveSnapshot = RawWindowSnapshot(
            windowID: 102,
            ownerPID: 5002,
            ownerName: "openai-skydive-taskbar",
            executableName: "skydive",
            bundleIdentifier: nil,
            windowName: nil,
            width: 48,
            height: 48,
            layer: 1000,
            alpha: 0.95,
            isOnScreen: true
        )

        let info = OverlayDetector.classifyWindow(skydiveSnapshot)
        XCTAssertNotNil(info)
        XCTAssertTrue(info?.isLikelyOverlay == true)
        XCTAssertTrue(info?.isLikelyStaleCursor == true)
    }

    func testHelperNormalWindowNoLongerUnconditionallyOverlay() {
        let settingsWindow = RawWindowSnapshot(
            windowID: 103,
            ownerPID: 5003,
            ownerName: "SkyComputerUseService",
            executableName: "SkyComputerUseService",
            bundleIdentifier: "com.openai.sky.service",
            windowName: "Preferences",
            width: 640,
            height: 480,
            layer: 0,
            alpha: 1.0,
            isOnScreen: true
        )

        let info = OverlayDetector.classifyWindow(settingsWindow)
        XCTAssertNotNil(info)
        XCTAssertFalse(info?.isLikelyOverlay == true, "普通 layer=0 且无覆盖层标题的 helper 窗口不应被无条件判为覆盖层")
        XCTAssertEqual(info?.overlayScore, 1)
    }

    func testFullyTransparentElevatedHelperWindowIgnoredAsActiveOverlay() {
        let hiddenOverlay = RawWindowSnapshot(
            windowID: 104,
            ownerPID: 5004,
            ownerName: "skydive",
            executableName: "skydive",
            bundleIdentifier: nil,
            windowName: "overlay",
            width: 1280,
            height: 720,
            layer: 25,
            alpha: 0.0,
            isOnScreen: true
        )

        let info = OverlayDetector.classifyWindow(hiddenOverlay)
        XCTAssertNotNil(info)
        XCTAssertFalse(info?.isLikelyOverlay == true)
    }

    func testRegularBrowserWindowReturnsNil() {
        let chromeWindow = RawWindowSnapshot(
            windowID: 201,
            ownerPID: 6001,
            ownerName: "Google Chrome",
            executableName: "Google Chrome",
            bundleIdentifier: "com.google.Chrome",
            windowName: "Codex Overlay Cursor Guide",
            width: 1440,
            height: 900,
            layer: 0,
            alpha: 1.0,
            isOnScreen: true
        )

        XCTAssertNil(OverlayDetector.classifyWindow(chromeWindow))
    }

    func testCodexMainWindowIsNotOverlayWhileElevatedCodexWindowIs() {
        let mainWin = RawWindowSnapshot(
            windowID: 301,
            ownerPID: 7001,
            ownerName: "Codex",
            executableName: "Codex",
            bundleIdentifier: "com.openai.codex",
            windowName: "Codex",
            width: 1200,
            height: 800,
            layer: 0,
            alpha: 1.0,
            isOnScreen: true
        )
        let elevatedWin = RawWindowSnapshot(
            windowID: 302,
            ownerPID: 7001,
            ownerName: "Codex",
            executableName: "Codex",
            bundleIdentifier: "com.openai.codex",
            windowName: nil,
            width: 32,
            height: 32,
            layer: 100,
            alpha: 1.0,
            isOnScreen: true
        )

        let mainInfo = OverlayDetector.classifyWindow(mainWin)
        let elevatedInfo = OverlayDetector.classifyWindow(elevatedWin)
        XCTAssertNotNil(mainInfo)
        XCTAssertFalse(mainInfo?.isLikelyOverlay == true)
        XCTAssertNotNil(elevatedInfo)
        XCTAssertTrue(elevatedInfo?.isLikelyOverlay == true)
    }

    func testExternalRulesPartialOverrideAndFallbackOnInvalidJSON() {
        let validJSON = """
        {
          "processKeywords": ["custom-cua-agent"],
          "minOverlayScore": 2
        }
        """.data(using: .utf8)!

        let loaded = DetectionRules.load(from: validJSON, path: "/fake/rules.json")
        XCTAssertFalse(loaded.usedFallback)
        XCTAssertEqual(loaded.source, "external")
        XCTAssertEqual(loaded.rules.processKeywords, ["custom-cua-agent"])
        XCTAssertEqual(loaded.rules.bundlePrefixes, DetectionRules.builtIn.bundlePrefixes)

        let customSnapshot = RawWindowSnapshot(
            windowID: 401,
            ownerPID: 8001,
            ownerName: "custom-cua-agent",
            width: 100,
            height: 100,
            layer: 10
        )
        XCTAssertTrue(OverlayDetector.classifyWindow(customSnapshot, rules: loaded.rules)?.isLikelyOverlay == true)

        let brokenJSON = "{ invalid json".data(using: .utf8)!
        let fallback = DetectionRules.load(from: brokenJSON, path: "/fake/broken.json")
        XCTAssertTrue(fallback.usedFallback)
        XCTAssertEqual(fallback.source, "built-in-fallback")
        XCTAssertNotNil(fallback.warning)
        XCTAssertEqual(fallback.rules, DetectionRules.builtIn)
    }

    func testCodexMainElevatedTooltipNotMisclassifiedAsOverlay() {
        let tooltip = RawWindowSnapshot(
            windowID: 303,
            ownerPID: 7001,
            ownerName: "Codex",
            executableName: "Codex",
            bundleIdentifier: "com.openai.codex",
            windowName: "Tooltip",
            width: 320,
            height: 120,
            layer: 3,
            alpha: 1.0,
            isOnScreen: true
        )
        let info = OverlayDetector.classifyWindow(tooltip)
        XCTAssertNotNil(info)
        XCTAssertFalse(info?.isLikelyOverlay == true, "主进程普通中等尺寸 tooltip 不应被误判为覆盖层")
        XCTAssertEqual(info?.overlayScore, 1)

        let fullBorder = RawWindowSnapshot(
            windowID: 304,
            ownerPID: 7001,
            ownerName: "Codex",
            executableName: "Codex",
            bundleIdentifier: "com.openai.codex",
            windowName: nil,
            width: 1920,
            height: 1080,
            layer: 25,
            alpha: 1.0,
            isOnScreen: true
        )
        let borderInfo = OverlayDetector.classifyWindow(fullBorder)
        XCTAssertTrue(borderInfo?.isLikelyOverlay == true)
    }

    func testHelperBundlePrefixesCanBeRemovedByExternalRules() {
        let json = """
        {
          "processKeywords": ["custom-helper-only"],
          "helperBundlePrefixes": []
        }
        """.data(using: .utf8)!
        let loaded = DetectionRules.load(from: json)
        let identity = OverlayDetector.matchProcessIdentity(
            localizedName: "OtherApp",
            executableName: "OtherApp",
            bundleIdentifier: "com.openai.sky.custom",
            rules: loaded.rules
        )
        XCTAssertFalse(identity.isHelper)
    }

    func testParseWindowEntryBridgesNSNumberValues() {
        let rawEntry: [String: Any] = [
            kCGWindowOwnerPID as String: NSNumber(value: Int32(4321)),
            kCGWindowNumber as String: NSNumber(value: UInt32(9876)),
            kCGWindowOwnerName as String: "skydive",
            kCGWindowLayer as String: NSNumber(value: Int(25)),
            kCGWindowAlpha as String: NSNumber(value: Double(0.85)),
            kCGWindowIsOnscreen as String: NSNumber(value: true),
            kCGWindowBounds as String: [
                "X": NSNumber(value: 10.0),
                "Y": NSNumber(value: 20.0),
                "Width": NSNumber(value: 48.0),
                "Height": NSNumber(value: 48.0)
            ]
        ]

        let snapshot = OverlayDetector.parseWindowEntry(rawEntry, executableName: "skydive")
        XCTAssertNotNil(snapshot)
        XCTAssertEqual(snapshot?.ownerPID, 4321)
        XCTAssertEqual(snapshot?.windowID, 9876)
        XCTAssertEqual(snapshot?.layer, 25)
        XCTAssertEqual(snapshot?.alpha, 0.85)
        XCTAssertEqual(snapshot?.isOnScreen, true)
        XCTAssertEqual(snapshot?.width, 48.0)
        XCTAssertEqual(snapshot?.height, 48.0)
    }
}
