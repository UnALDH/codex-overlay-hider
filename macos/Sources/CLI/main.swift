import Foundation
import CodexOverlayHiderCore

private struct StatusPayload: Codable {
    let platform: String
    let backend: String
    let requiresSIPDisabled: Bool
    let capabilities: HideBackendCapabilities
    let permissions: PermissionStatus
    let relatedProcessCount: Int
    let helperProcesses: [HelperProcessInfo]
    let detectedOverlayCount: Int
    let exclusionWindowIDs: [UInt32]
    let notes: [String]
}

private func printHelp() {
    let text = """
    codex-overlay-hider (macOS MVP - 公开 API 安全模式)

    用法:
      codex-overlay-hider --list [--all] [--json]   列出检测到的 Codex / SkyCUA 窗口
      codex-overlay-hider --status [--json]         查看后端能力、TCC 权限与检测统计
      codex-overlay-hider --cleanup                 优雅终止残留的 SkyComputerUseService 辅助进程
      codex-overlay-hider --force-cleanup           强制终止残留辅助进程（慎用）
      codex-overlay-hider --help                    显示此帮助

    重要说明:
      在默认开启 SIP 的标准 macOS 上，公开 API 无法像 Windows 版那样零侵入将其他进程的
      单个覆盖层窗口设为透明。此 MVP 仅使用公开 API，不包含任何关闭 SIP 或代码注入逻辑。
    """
    print(text)
}

private func printJSON<T: Encodable>(_ value: T) {
    let encoder = JSONEncoder()
    encoder.outputFormatting = [.prettyPrinted, .sortedKeys]
    if let data = try? encoder.encode(value), let str = String(data: data, encoding: .utf8) {
        print(str)
    }
}

private func run() -> Int32 {
    let args = Array(CommandLine.arguments.dropFirst())
    let asJSON = args.contains("--json")
    let includeAll = args.contains("--all")

    let detector = OverlayDetector()
    let backend = PublicFallbackBackend(detector: detector)

    if args.isEmpty || args.contains("--help") || args.contains("-h") {
        printHelp()
        return 0
    }

    if args.contains("--status") {
        let perms = PermissionChecker.currentStatus()
        let procs = detector.findRelatedProcesses()
        let helpers = procs.filter { $0.isHelperService }
        let overlays = detector.detectOverlays(includeOffscreen: false)
        let exclusionIDs = backend.screenCaptureExclusionWindowIDs(from: overlays)

        var notes = [backend.statusSummary]
        notes.append(contentsOf: PermissionChecker.guidanceLines(for: perms))

        let payload = StatusPayload(
            platform: "macOS",
            backend: backend.name,
            requiresSIPDisabled: backend.requiresSIPDisabled,
            capabilities: backend.capabilities,
            permissions: perms,
            relatedProcessCount: procs.count,
            helperProcesses: helpers,
            detectedOverlayCount: overlays.count,
            exclusionWindowIDs: exclusionIDs,
            notes: notes
        )

        if asJSON {
            printJSON(payload)
        } else {
            print("=== Codex Overlay Hider (macOS MVP) ===")
            print("后端: \(payload.backend) (需要关闭 SIP: \(payload.requiresSIPDisabled ? "是" : "否"))")
            print("权限: \(payload.permissions.summaryText)")
            print("关联进程: \(payload.relatedProcessCount)（辅助服务: \(payload.helperProcesses.count)）")
            print("当前在屏疑似覆盖层: \(payload.detectedOverlayCount)")
            if !payload.exclusionWindowIDs.isEmpty {
                print("ScreenCaptureKit 可排除 CGWindowID: \(payload.exclusionWindowIDs)")
            }
            print("")
            for note in payload.notes {
                print("- \(note)")
            }
        }
        return 0
    }

    if args.contains("--list") {
        let windows = includeAll
            ? detector.detectRelatedWindows(includeOffscreen: true)
            : detector.detectOverlays(includeOffscreen: false)

        if asJSON {
            printJSON(windows)
        } else if windows.isEmpty {
            print("未检测到匹配的 Codex / SkyCUA 窗口。")
            let perms = PermissionChecker.currentStatus()
            if !perms.screenRecordingGranted {
                print("提示: 当前未授予「屏幕与系统音频录制」权限，部分窗口标题可能不可见。")
            }
        } else {
            print("检测到 \(windows.count) 个匹配窗口:")
            for win in windows {
                let tag = win.isLikelyStaleCursor
                    ? "[疑似残留光标]"
                    : (win.isLikelyOverlay ? "[疑似覆盖层]" : "[主窗口]")
                let title = win.windowName ?? "<无标题/无录屏权限>"
                print(
                    "\(tag) wid=\(win.windowID) pid=\(win.ownerPID) owner=\"\(win.ownerName)\" " +
                    "layer=\(win.layer) alpha=\(String(format: "%.2f", win.alpha)) " +
                    "onScreen=\(win.isOnScreen) " +
                    "bounds=(\(Int(win.x)),\(Int(win.y)),\(Int(win.width))x\(Int(win.height))) " +
                    "title=\"\(title)\" reason=[\(win.matchReason)]"
                )
            }
        }
        return 0
    }

    if args.contains("--cleanup") || args.contains("--force-cleanup") {
        let force = args.contains("--force-cleanup")
        let result = backend.cleanupStaleHelpers(force: force)
        if asJSON {
            printJSON(result)
        } else {
            print(result.message)
        }
        return result.success ? 0 : 1
    }

    print("未知参数: \(args.joined(separator: " "))")
    printHelp()
    return 2
}

exit(run())
