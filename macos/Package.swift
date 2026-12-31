// swift-tools-version: 5.9
import PackageDescription

let macOSFrameworks: [LinkerSetting] = [
    .linkedFramework("AppKit", .when(platforms: [.macOS])),
    .linkedFramework("ApplicationServices", .when(platforms: [.macOS])),
    .linkedFramework("AVFoundation", .when(platforms: [.macOS])),
    .linkedFramework("CoreGraphics", .when(platforms: [.macOS])),
    .linkedFramework("CoreImage", .when(platforms: [.macOS])),
    .linkedFramework("CoreMedia", .when(platforms: [.macOS])),
    .linkedFramework("CoreVideo", .when(platforms: [.macOS])),
    .linkedFramework("ImageIO", .when(platforms: [.macOS])),
    .linkedFramework("ScreenCaptureKit", .when(platforms: [.macOS])),
    .linkedFramework("UniformTypeIdentifiers", .when(platforms: [.macOS]))
]

let package = Package(
    name: "CodexOverlayHiderMacOS",
    platforms: [
        .macOS(.v13)
    ],
    products: [
        .library(
            name: "CodexOverlayHiderCore",
            targets: ["CodexOverlayHiderCore"]
        ),
        .executable(
            name: "codex-overlay-hider",
            targets: ["codex-overlay-hider"]
        ),
        .executable(
            name: "CodexOverlayHiderApp",
            targets: ["CodexOverlayHiderApp"]
        )
    ],
    dependencies: [],
    targets: [
        .target(
            name: "CodexOverlayHiderCore",
            path: "Sources/Core",
            linkerSettings: macOSFrameworks
        ),
        .executableTarget(
            name: "codex-overlay-hider",
            dependencies: ["CodexOverlayHiderCore"],
            path: "Sources/CLI"
        ),
        .executableTarget(
            name: "CodexOverlayHiderApp",
            dependencies: ["CodexOverlayHiderCore"],
            path: "Sources/App"
        ),
        .testTarget(
            name: "CodexOverlayHiderCoreTests",
            dependencies: ["CodexOverlayHiderCore"],
            path: "Tests/CodexOverlayHiderCoreTests"
        )
    ]
)
