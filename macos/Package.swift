// swift-tools-version: 5.9
import PackageDescription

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
            path: "Sources/Core"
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
        )
    ]
)
