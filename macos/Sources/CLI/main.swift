import Foundation
import CoreGraphics
import CodexOverlayHiderCore

private struct StatusPayload: Codable {
    let version: String
    let platform: String
    let backend: String
    let requiresSIPDisabled: Bool
    let cleanCaptureSupported: Bool
    let cleanCaptureStrategy: String
    let capabilities: HideBackendCapabilities
    let permissions: PermissionStatus
    let rulesSource: String
    let rulesWarning: String?
    let relatedProcessCount: Int
    let helperProcesses: [HelperProcessInfo]
    let detectedOverlayCount: Int
    let exclusionWindowIDs: [UInt32]
    let notes: [String]
}

private struct VersionPayload: Codable {
    let version: String
    let platform: String
}

private struct ErrorPayload: Codable {
    let ok: Bool
    let error: String
    let exitCode: Int32
}

private final class AsyncResultBox<T>: @unchecked Sendable {
    private let lock = NSLock()
    private var storedResult: Result<T, Error>?

    func set(_ result: Result<T, Error>) {
        lock.lock()
        storedResult = result
        lock.unlock()
    }

    func get() -> Result<T, Error>? {
        lock.lock()
        defer { lock.unlock() }
        return storedResult
    }
}

private func runAsyncBlocking<T>(
    timeoutSeconds: TimeInterval,
    operation: @escaping @Sendable () async throws -> T
) throws -> T {
    let semaphore = DispatchSemaphore(value: 0)
    let box = AsyncResultBox<T>()

    Task.detached(priority: .userInitiated) {
        do {
            let value = try await operation()
            box.set(.success(value))
        } catch {
            box.set(.failure(error))
        }
        semaphore.signal()
    }

    let waitResult = semaphore.wait(timeout: .now() + max(1.0, timeoutSeconds))
    if waitResult == .timedOut {
        throw CleanCaptureError.timeout("CLI 等待后台采集任务超过 \(Int(timeoutSeconds)) 秒")
    }
    guard let result = box.get() else {
        throw CleanCaptureError.streamStopped("未收到异步采集结果")
    }
    return try result.get()
}

private func printHelp() {
    let text = """
    codex-overlay-hider v\(MacOSAppInfo.version) (macOS 公开 API 安全模式)

    用法:
      codex-overlay-hider --status [--json]                          查看版本、能力、TCC 权限与统计
      codex-overlay-hider --diagnose [--all] [--json]                导出结构化诊断报告
      codex-overlay-hider --list [--all] [--json]                    列出检测到的 Codex / SkyCUA / Skydive 窗口
      codex-overlay-hider --capture <pngPath> [--display <id>] [--json]
                                                                     使用 ScreenCaptureKit 拍摄排除覆盖层的洁净 PNG
      codex-overlay-hider --record <mp4Path> [--duration <sec>] [--fps <n>] [--display <id>] [--json]
                                                                     使用 ScreenCaptureKit 录制排除覆盖层的洁净 MP4（默认 5s / 30fps）
      codex-overlay-hider --cleanup [--json]                         优雅终止残留的 SkyComputerUseService / skydive 辅助进程
      codex-overlay-hider --force-cleanup [--json]                   强制终止残留辅助进程（慎用）
      codex-overlay-hider --version                                  打印版本号
      codex-overlay-hider --help                                     显示此帮助

    退出码:
      0  成功
      1  运行或系统错误
      2  参数错误
      3  权限缺失或当前系统能力受限

    重要说明:
      本工具保持 SIP 开启、不注入任何进程。洁净截图/录屏仅排除本工具发起的 ScreenCaptureKit 采集流中的覆盖层窗口，
      不影响系统自带截图或其他录屏软件。自 macOS 15 起 SCContentFilter 忽略 NSWindow.sharingType = .none，排窗权位于采集端。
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

private func emitError(_ message: String, code: Int32, asJSON: Bool) -> Int32 {
    if asJSON {
        printJSON(ErrorPayload(ok: false, error: message, exitCode: code))
    } else {
        fputs("错误: \(message)\n", stderr)
    }
    return code
}

private func optionValue(after flag: String, in args: [String]) -> (present: Bool, value: String?) {
    guard let idx = args.firstIndex(of: flag) else {
        return (false, nil)
    }
    let nextIdx = idx + 1
    guard nextIdx < args.count else {
        return (true, nil)
    }
    let candidate = args[nextIdx]
    if candidate.hasPrefix("--") || candidate == "-h" || candidate == "-v" {
        return (true, nil)
    }
    return (true, candidate)
}

private func validateKnownFlags(_ args: [String]) -> String? {
    let booleanFlags: Set<String> = [
        "--status", "--diagnose", "--list", "--cleanup", "--force-cleanup",
        "--all", "--json", "--help", "-h", "--version", "-v"
    ]
    let valueFlags: Set<String> = [
        "--capture", "--record", "--duration", "--fps", "--display"
    ]

    var i = 0
    while i < args.count {
        let token = args[i]
        if booleanFlags.contains(token) {
            i += 1
            continue
        }
        if valueFlags.contains(token) {
            if i + 1 >= args.count {
                return "参数 \(token) 缺少取值"
            }
            let nextToken = args[i + 1]
            if nextToken.hasPrefix("--") || nextToken == "-h" || nextToken == "-v" {
                return "参数 \(token) 缺少取值（紧跟了选项 \(nextToken)）"
            }
            i += 2
            continue
        }
        return "未知参数: \(token)"
    }
    return nil
}

private func run() -> Int32 {
    let args = Array(CommandLine.arguments.dropFirst())
    let asJSON = args.contains("--json")
    let includeAll = args.contains("--all")

    if args.isEmpty || args.contains("--help") || args.contains("-h") {
        printHelp()
        return CLIExitCode.success
    }

    if let validationError = validateKnownFlags(args) {
        if !asJSON {
            fputs("错误: \(validationError)\n\n", stderr)
            printHelp()
            return CLIExitCode.usageError
        }
        return emitError(validationError, code: CLIExitCode.usageError, asJSON: true)
    }

    let primaryActions = [
        args.contains("--version") || args.contains("-v"),
        args.contains("--status"),
        args.contains("--diagnose"),
        args.contains("--list"),
        args.contains("--cleanup"),
        args.contains("--force-cleanup"),
        args.contains("--capture"),
        args.contains("--record")
    ].filter { $0 }.count

    if primaryActions == 0 {
        return emitError("未指定有效操作命令，请使用 --help 查看用法。", code: CLIExitCode.usageError, asJSON: asJSON)
    }
    if primaryActions > 1 {
        return emitError("一次只能执行一个主命令（如 --version / --status / --list / --capture / --record / --cleanup / --diagnose）。", code: CLIExitCode.usageError, asJSON: asJSON)
    }

    if args.contains("--version") || args.contains("-v") {
        if asJSON {
            printJSON(VersionPayload(version: MacOSAppInfo.version, platform: MacOSAppInfo.platform))
        } else {
            print(MacOSAppInfo.version)
        }
        return CLIExitCode.success
    }

    let detector = OverlayDetector()
    let backend = PublicFallbackBackend(detector: detector)

    if args.contains("--status") {
        let perms = PermissionChecker.currentStatus()
        let procs = detector.findRelatedProcesses()
        let helpers = procs.filter { $0.isHelperService }
        let overlays = detector.detectOverlays(includeOffscreen: false)
        let exclusionIDs = backend.screenCaptureExclusionWindowIDs(from: overlays)

        var notes = [backend.statusSummary, CleanCaptureManager.honestyNote]
        notes.append(contentsOf: PermissionChecker.guidanceLines(for: perms))
        if let ruleWarn = detector.rulesLoadResult.warning {
            notes.append(ruleWarn)
        }

        let payload = StatusPayload(
            version: MacOSAppInfo.version,
            platform: MacOSAppInfo.platform,
            backend: backend.name,
            requiresSIPDisabled: backend.requiresSIPDisabled,
            cleanCaptureSupported: backend.cleanCaptureSupported,
            cleanCaptureStrategy: CleanCaptureManager.currentStrategyDescription(),
            capabilities: backend.capabilities,
            permissions: perms,
            rulesSource: detector.rulesLoadResult.source,
            rulesWarning: detector.rulesLoadResult.warning,
            relatedProcessCount: procs.count,
            helperProcesses: helpers,
            detectedOverlayCount: overlays.count,
            exclusionWindowIDs: exclusionIDs,
            notes: notes
        )

        if asJSON {
            printJSON(payload)
        } else {
            print("=== Codex Overlay Hider v\(payload.version) (macOS) ===")
            print("后端: \(payload.backend) (需要关闭 SIP: \(payload.requiresSIPDisabled ? "是" : "否"))")
            print("洁净截图/录屏支持: \(payload.cleanCaptureSupported ? "是" : "否") (\(payload.cleanCaptureStrategy))")
            print("规则来源: \(payload.rulesSource)")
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
        return CLIExitCode.success
    }

    if args.contains("--diagnose") {
        let report = backend.buildDiagnoseReport(includeAllWindows: includeAll)
        if asJSON {
            printJSON(report)
        } else {
            print("=== Codex Overlay Hider 诊断报告 v\(report.version) ===")
            print("系统: macOS \(report.osVersion) | 时间: \(report.timestampISO8601)")
            print("后端: \(report.backend) | SIP 保持开启: \(!report.requiresSIPDisabled)")
            print("洁净采集支持: \(report.cleanCaptureSupported ? "是" : "否") | 策略: \(report.cleanCaptureStrategy)")
            print("规则: \(report.rulesSource) (\(report.rulesPath))")
            print("锁路径安全: \(report.lockPathSafe ? "通过" : "异常") (\(report.lockPath))")
            print("权限: \(report.permissions.summaryText)")
            print("辅助进程: \(report.helperProcesses.count) | 疑似覆盖层: \(report.detectedOverlayCount)")
            if !report.exclusionWindowIDs.isEmpty {
                print("可排除 CGWindowID: \(report.exclusionWindowIDs)")
            }
            for note in report.notes {
                print("- \(note)")
            }
        }
        return CLIExitCode.success
    }

    if args.contains("--list") {
        let windows = includeAll
            ? detector.detectRelatedWindows(includeOffscreen: true)
            : detector.detectOverlays(includeOffscreen: false)

        if asJSON {
            printJSON(windows)
        } else if windows.isEmpty {
            print("未检测到匹配的 Codex / SkyCUA / Skydive 窗口。")
            let perms = PermissionChecker.currentStatus()
            if !perms.screenRecordingGranted {
                print("提示: 当前未授予「屏幕与系统音频录制」权限，部分窗口标题可能不可见。")
            }
        } else {
            print("检测到 \(windows.count) 个匹配窗口:")
            for win in windows {
                let tag = win.isLikelyStaleCursor
                    ? "[疑似残留光标]"
                    : (win.isLikelyOverlay ? "[疑似覆盖层]" : "[普通/主窗口]")
                let title = win.windowName ?? "<无标题/无录屏权限>"
                print(
                    "\(tag) wid=\(win.windowID) pid=\(win.ownerPID) owner=\"\(win.ownerName)\" " +
                    "layer=\(win.layer) score=\(win.overlayScore) alpha=\(String(format: "%.2f", win.alpha)) " +
                    "onScreen=\(win.isOnScreen) " +
                    "bounds=(\(Int(win.x)),\(Int(win.y)),\(Int(win.width))x\(Int(win.height))) " +
                    "title=\"\(title)\" reason=[\(win.matchReason)]"
                )
            }
        }
        return CLIExitCode.success
    }

    if args.contains("--cleanup") || args.contains("--force-cleanup") {
        let force = args.contains("--force-cleanup")
        let result = backend.cleanupStaleHelpers(force: force)
        if asJSON {
            printJSON(result)
        } else {
            print(result.message)
        }
        return result.success ? CLIExitCode.success : CLIExitCode.runtimeError
    }

    // 解析可选 --display 参数（--capture / --record 共用）
    let displayOpt = optionValue(after: "--display", in: args)
    var parsedDisplayID: CGDirectDisplayID?
    if displayOpt.present {
        guard let raw = displayOpt.value, let id = UInt32(raw) else {
            return emitError("--display 参数必须是合法的无符号整数 displayID。", code: CLIExitCode.usageError, asJSON: asJSON)
        }
        parsedDisplayID = id
    }

    if args.contains("--capture") {
        let captureOpt = optionValue(after: "--capture", in: args)
        guard let path = captureOpt.value, !path.isEmpty else {
            return emitError("--capture 需要指定输出 PNG 路径。", code: CLIExitCode.usageError, asJSON: asJSON)
        }

        let overlays = detector.detectOverlays(includeOffscreen: false)
        let excludedIDs = Set(backend.screenCaptureExclusionWindowIDs(from: overlays))
        let expandedPath = (path as NSString).expandingTildeInPath
        let outputURL = URL(fileURLWithPath: expandedPath).standardizedFileURL
        guard outputURL.pathExtension.lowercased() == "png" else {
            return emitError("--capture 输出文件必须使用 .png 扩展名。", code: CLIExitCode.usageError, asJSON: asJSON)
        }
        let displayFilter = parsedDisplayID

        do {
            let result = try runAsyncBlocking(timeoutSeconds: 25.0) {
                try await CleanCaptureManager.captureCleanPNG(
                    to: outputURL,
                    excludedWindowIDs: excludedIDs,
                    displayID: displayFilter
                )
            }
            if asJSON {
                printJSON(result)
            } else {
                print("洁净截图已保存: \(result.outputPath)")
                print("分辨率: \(result.width)x\(result.height) | 显示器: \(result.displayID)")
                print("策略: \(result.strategy) | 排除覆盖层窗口: \(result.matchedExcludedCount) 个")
                print("说明: \(result.note)")
            }
            return CLIExitCode.success
        } catch let capErr as CleanCaptureError {
            let code = capErr.isPermissionOrCapabilityIssue ? CLIExitCode.permissionOrUnsupported : CLIExitCode.runtimeError
            return emitError(capErr.localizedDescription, code: code, asJSON: asJSON)
        } catch {
            return emitError(error.localizedDescription, code: CLIExitCode.runtimeError, asJSON: asJSON)
        }
    }

    if args.contains("--record") {
        let recordOpt = optionValue(after: "--record", in: args)
        guard let path = recordOpt.value, !path.isEmpty else {
            return emitError("--record 需要指定输出 MP4 路径。", code: CLIExitCode.usageError, asJSON: asJSON)
        }

        var durationSeconds: TimeInterval = 5.0
        let durationOpt = optionValue(after: "--duration", in: args)
        if durationOpt.present {
            guard let raw = durationOpt.value, let parsed = Double(raw), parsed.isFinite, parsed > 0, parsed <= 3600 else {
                return emitError("--duration 必须是 (0, 3600] 范围内的秒数。", code: CLIExitCode.usageError, asJSON: asJSON)
            }
            durationSeconds = parsed
        }

        var fps = 30
        let fpsOpt = optionValue(after: "--fps", in: args)
        if fpsOpt.present {
            guard let raw = fpsOpt.value, let parsed = Int(raw), parsed >= 1 && parsed <= 60 else {
                return emitError("--fps 必须是 1 到 60 之间的整数。", code: CLIExitCode.usageError, asJSON: asJSON)
            }
            fps = parsed
        }

        let overlays = detector.detectOverlays(includeOffscreen: false)
        let excludedIDs = Set(backend.screenCaptureExclusionWindowIDs(from: overlays))
        let expandedPath = (path as NSString).expandingTildeInPath
        let outputURL = URL(fileURLWithPath: expandedPath).standardizedFileURL
        guard outputURL.pathExtension.lowercased() == "mp4" else {
            return emitError("--record 输出文件必须使用 .mp4 扩展名。", code: CLIExitCode.usageError, asJSON: asJSON)
        }
        let displayFilter = parsedDisplayID
        let recordDuration = durationSeconds
        let recordFPS = fps

        do {
            let result = try runAsyncBlocking(timeoutSeconds: recordDuration + 30.0) {
                try await CleanCaptureManager.recordCleanMP4(
                    to: outputURL,
                    excludedWindowIDs: excludedIDs,
                    durationSeconds: recordDuration,
                    displayID: displayFilter,
                    fps: recordFPS
                )
            }
            if asJSON {
                printJSON(result)
            } else {
                let durStr = String(format: "%.2f", result.durationSeconds)
                print("洁净录屏已保存: \(result.outputPath)")
                print("时长: \(durStr)s | 帧数: \(result.frameCount) | 分辨率: \(result.width)x\(result.height)")
                print("策略: \(result.strategy) | 排除覆盖层窗口: \(result.matchedExcludedCount) 个")
                print("说明: \(result.note)")
            }
            return CLIExitCode.success
        } catch let capErr as CleanCaptureError {
            let code = capErr.isPermissionOrCapabilityIssue ? CLIExitCode.permissionOrUnsupported : CLIExitCode.runtimeError
            return emitError(capErr.localizedDescription, code: code, asJSON: asJSON)
        } catch {
            return emitError(error.localizedDescription, code: CLIExitCode.runtimeError, asJSON: asJSON)
        }
    }

    return emitError("未处理的命令参数。", code: CLIExitCode.usageError, asJSON: asJSON)
}

exit(run())
