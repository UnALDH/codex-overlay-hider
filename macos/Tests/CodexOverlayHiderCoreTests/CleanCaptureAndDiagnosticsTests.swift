import XCTest
import Foundation
@testable import CodexOverlayHiderCore

final class CleanCaptureAndDiagnosticsTests: XCTestCase {
    func testFilterExcludedWindowsByIDsAndOverlaysDeduplicatesPreservingOrder() {
        let available: [CapturableWindowRef] = [
            CapturableWindowRef(windowID: 10, title: "Overlay A", owningBundleIdentifier: "com.openai.sky"),
            CapturableWindowRef(windowID: 20, title: "Main Window", owningBundleIdentifier: "com.openai.codex"),
            CapturableWindowRef(windowID: 30, title: "Cursor", owningBundleIdentifier: "com.openai.sky"),
            CapturableWindowRef(windowID: 10, title: "Overlay A duplicate", owningBundleIdentifier: "com.openai.sky")
        ]

        let byID = CleanCaptureManager.filterExcludedWindows(available: available, excludedIDs: [30, 10, 999])
        XCTAssertEqual(byID.map(\.windowID), [10, 30])

        let overlays: [OverlayWindowInfo] = [
            OverlayWindowInfo(
                windowID: 10,
                ownerPID: 1,
                ownerName: "skydive",
                bundleIdentifier: "com.openai.sky",
                windowName: "overlay",
                x: 0, y: 0, width: 100, height: 100,
                layer: 25, alpha: 1.0, isOnScreen: true,
                isLikelyOverlay: true, isLikelyStaleCursor: false,
                overlayScore: 5, matchReason: "helper-process"
            ),
            OverlayWindowInfo(
                windowID: 20,
                ownerPID: 2,
                ownerName: "Codex",
                bundleIdentifier: "com.openai.codex",
                windowName: "Codex",
                x: 0, y: 0, width: 1200, height: 800,
                layer: 0, alpha: 1.0, isOnScreen: true,
                isLikelyOverlay: false, isLikelyStaleCursor: false,
                overlayScore: 0, matchReason: "codex-main-process"
            )
        ]

        let byOverlay = CleanCaptureManager.filterExcludedWindows(available: available, overlays: overlays)
        XCTAssertEqual(byOverlay.map(\.windowID), [10])
    }

    func testPixelDimensionAlignmentAndEvenRounding() {
        XCTAssertEqual(CleanCaptureManager.evenDimension(1), 2)
        XCTAssertEqual(CleanCaptureManager.evenDimension(0), 2)
        XCTAssertEqual(CleanCaptureManager.evenDimension(1921), 1920)
        XCTAssertEqual(CleanCaptureManager.evenDimension(1080), 1080)

        let retina = CleanCaptureManager.resolvePixelDimensions(
            pointWidth: 1512,
            pointHeight: 982,
            modePixelWidth: 3025,
            modePixelHeight: 1963
        )
        XCTAssertEqual(retina.width, 3024)
        XCTAssertEqual(retina.height, 1962)

        let fallback = CleanCaptureManager.resolvePixelDimensions(
            pointWidth: 1441,
            pointHeight: 901,
            modePixelWidth: nil,
            modePixelHeight: nil
        )
        XCTAssertEqual(fallback.width, 1440)
        XCTAssertEqual(fallback.height, 900)
    }

    func testDiagnoseReportAndExclusionPayloadJSONFields() throws {
        let caps = HideBackendCapabilities(
            canDetectWindows: true,
            canHideSingleWindowCrossProcess: false,
            canCleanupStaleHelpers: true,
            canProvideScreenCaptureExclusions: true,
            canCaptureCleanMedia: true
        )
        let report = DiagnoseReport(
            version: MacOSAppInfo.version,
            platform: "macOS",
            osVersion: "15.0.0",
            timestampISO8601: "2026-12-31T00:00:00Z",
            backend: "PublicFallbackBackend",
            requiresSIPDisabled: false,
            cleanCaptureSupported: true,
            cleanCaptureStrategy: "SCScreenshotManager (macOS 14+)",
            capabilities: caps,
            permissions: PermissionStatus(accessibilityGranted: false, screenRecordingGranted: true),
            rulesSource: "built-in",
            rulesPath: "/Users/demo/.config/codex-overlay-hider/rules.json",
            rulesWarning: nil,
            lockPath: "/Users/demo/Library/Application Support/codex-overlay-hider/app.lock",
            lockPathSafe: true,
            relatedProcessCount: 1,
            helperProcesses: [],
            detectedOverlayCount: 1,
            exclusionWindowIDs: [42],
            overlays: [],
            notes: ["honest note"]
        )

        let data = try JSONEncoder().encode(report)
        let jsonObject = try XCTUnwrap(JSONSerialization.jsonObject(with: data) as? [String: Any])
        XCTAssertEqual(jsonObject["version"] as? String, "0.4.0")
        XCTAssertEqual(jsonObject["cleanCaptureSupported"] as? Bool, true)
        XCTAssertEqual(jsonObject["requiresSIPDisabled"] as? Bool, false)
        XCTAssertEqual(jsonObject["lockPathSafe"] as? Bool, true)
        XCTAssertEqual(jsonObject["exclusionWindowIDs"] as? [Int], [42])

        let payload = ExclusionExportPayload(
            version: MacOSAppInfo.version,
            platform: "macOS",
            overlayCount: 1,
            windowIDs: [42],
            note: CleanCaptureManager.honestyNote
        )
        let payloadData = try JSONEncoder().encode(payload)
        let payloadJSON = try XCTUnwrap(JSONSerialization.jsonObject(with: payloadData) as? [String: Any])
        XCTAssertEqual(payloadJSON["version"] as? String, "0.4.0")
        XCTAssertEqual(payloadJSON["overlayCount"] as? Int, 1)
        XCTAssertEqual(payloadJSON["windowIDs"] as? [Int], [42])
    }

    func testPrivateLockPathSafetyChecks() {
        let fakeHome = URL(fileURLWithPath: "/Users/alice", isDirectory: true)
        let lockDir = SingleInstanceLockPath.defaultLockDirectory(homeDirectoryURL: fakeHome)
        let lockFile = SingleInstanceLockPath.defaultLockFileURL(homeDirectoryURL: fakeHome)

        XCTAssertEqual(
            lockFile.path,
            "/Users/alice/Library/Application Support/codex-overlay-hider/app.lock"
        )
        XCTAssertTrue(SingleInstanceLockPath.isPrivateLockPathSafe(lockFile, expectedDirectory: lockDir))

        XCTAssertFalse(SingleInstanceLockPath.isPrivateLockPathSafe(URL(fileURLWithPath: "/tmp/codex-overlay-hider-macos.lock")))
        XCTAssertFalse(SingleInstanceLockPath.isPrivateLockPathSafe(URL(fileURLWithPath: "/private/tmp/app.lock")))
        XCTAssertFalse(SingleInstanceLockPath.isPrivateLockPathSafe(URL(fileURLWithPath: "/var/tmp/app.lock")))
        if let relativeURL = URL(string: "relative/app.lock") {
            XCTAssertFalse(SingleInstanceLockPath.isPrivateLockPathSafe(relativeURL))
        } else {
            XCTFail("未能构造相对路径测试 URL")
        }
        XCTAssertFalse(
            SingleInstanceLockPath.isPrivateLockPathSafe(
                URL(fileURLWithPath: "/Users/alice/Library/../tmp/app.lock"),
                expectedDirectory: lockDir
            )
        )
        XCTAssertFalse(
            SingleInstanceLockPath.isPrivateLockPathSafe(
                URL(fileURLWithPath: "/Users/alice/Desktop/app.lock"),
                expectedDirectory: lockDir
            )
        )
    }

    func testCleanCaptureErrorPermissionClassification() {
        XCTAssertTrue(CleanCaptureError.screenRecordingPermissionDenied.isPermissionOrCapabilityIssue)
        XCTAssertTrue(CleanCaptureError.unsupportedOS.isPermissionOrCapabilityIssue)
        XCTAssertFalse(CleanCaptureError.noFramesCaptured.isPermissionOrCapabilityIssue)
        XCTAssertFalse(CleanCaptureError.timeout("t").isPermissionOrCapabilityIssue)
    }

    func testRedactHomePath() {
        let home = URL(fileURLWithPath: "/Users/alice", isDirectory: true)
        XCTAssertEqual(
            SingleInstanceLockPath.redactHomePath(
                "/Users/alice/Library/Application Support/codex-overlay-hider/app.lock",
                homeDirectoryURL: home
            ),
            "<user>/Library/Application Support/codex-overlay-hider/app.lock"
        )
        XCTAssertEqual(
            SingleInstanceLockPath.redactHomePath("/Users/alice", homeDirectoryURL: home),
            "<user>"
        )
        XCTAssertEqual(
            SingleInstanceLockPath.redactHomePath("/Users/alice_other/file", homeDirectoryURL: home),
            "/Users/alice_other/file"
        )
    }
}
