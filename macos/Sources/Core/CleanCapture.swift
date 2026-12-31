import Foundation
import CoreGraphics
import CoreImage
import CoreMedia
import CoreVideo
import ImageIO
import UniformTypeIdentifiers
import AVFoundation
import ScreenCaptureKit

/// 轻量可捕获窗口引用（便于无 TCC 权限环境下对过滤逻辑进行单元测试）。
public struct CapturableWindowRef: Codable, Equatable, Sendable {
    public let windowID: CGWindowID
    public let title: String?
    public let owningBundleIdentifier: String?

    public init(windowID: CGWindowID, title: String? = nil, owningBundleIdentifier: String? = nil) {
        self.windowID = windowID
        self.title = title
        self.owningBundleIdentifier = owningBundleIdentifier
    }
}

/// 洁净截图/录屏错误类型。
public enum CleanCaptureError: Error, LocalizedError, Equatable, Sendable {
    case screenRecordingPermissionDenied
    case unsupportedOS
    case noDisplayFound(CGDirectDisplayID?)
    case timeout(String)
    case invalidOutputPath(String)
    case imageConversionFailed(String)
    case writerSetupFailed(String)
    case writerFailed(String)
    case noFramesCaptured
    case streamStopped(String)

    /// 是否属于权限缺失或平台能力受限（用于 CLI 映射退出码 `3`）。
    public var isPermissionOrCapabilityIssue: Bool {
        switch self {
        case .screenRecordingPermissionDenied, .unsupportedOS:
            return true
        default:
            return false
        }
    }

    public var errorDescription: String? {
        switch self {
        case .screenRecordingPermissionDenied:
            return "缺少「屏幕与系统音频录制」权限：请在「系统设置 → 隐私与安全性 → 屏幕与系统音频录制」中授权后重试（必要时重启应用）。"
        case .unsupportedOS:
            return "当前 macOS 版本不支持 ScreenCaptureKit（需要 macOS 13.0 及以上）。"
        case .noDisplayFound(let displayID):
            if let displayID = displayID {
                return "未找到指定显示器 (displayID=\(displayID))。"
            }
            return "未检测到可供 ScreenCaptureKit 捕获的显示器。"
        case .timeout(let detail):
            return "ScreenCaptureKit 采集超时: \(detail)"
        case .invalidOutputPath(let path):
            return "无效的输出路径: \(path)"
        case .imageConversionFailed(let detail):
            return "PNG 图像编码失败: \(detail)"
        case .writerSetupFailed(let detail):
            return "AVAssetWriter 初始化失败: \(detail)"
        case .writerFailed(let detail):
            return "MP4 写入失败: \(detail)"
        case .noFramesCaptured:
            return "未捕获到任何完整视频帧，未生成有效 MP4 文件。"
        case .streamStopped(let detail):
            return "ScreenCaptureKit 采集流异常停止: \(detail)"
        }
    }
}

/// 单帧洁净截图结果。
public struct CleanCaptureResult: Codable, Equatable, Sendable {
    public let outputPath: String
    public let width: Int
    public let height: Int
    public let displayID: UInt32
    public let excludedWindowIDs: [UInt32]
    public let matchedExcludedCount: Int
    public let strategy: String
    public let note: String

    public init(
        outputPath: String,
        width: Int,
        height: Int,
        displayID: UInt32,
        excludedWindowIDs: [UInt32],
        matchedExcludedCount: Int,
        strategy: String,
        note: String
    ) {
        self.outputPath = outputPath
        self.width = width
        self.height = height
        self.displayID = displayID
        self.excludedWindowIDs = excludedWindowIDs
        self.matchedExcludedCount = matchedExcludedCount
        self.strategy = strategy
        self.note = note
    }
}

/// 洁净 MP4 录屏结果。
public struct CleanRecordingResult: Codable, Equatable, Sendable {
    public let outputPath: String
    public let width: Int
    public let height: Int
    public let displayID: UInt32
    public let durationSeconds: Double
    public let frameCount: Int
    public let excludedWindowIDs: [UInt32]
    public let matchedExcludedCount: Int
    public let strategy: String
    public let note: String

    public init(
        outputPath: String,
        width: Int,
        height: Int,
        displayID: UInt32,
        durationSeconds: Double,
        frameCount: Int,
        excludedWindowIDs: [UInt32],
        matchedExcludedCount: Int,
        strategy: String,
        note: String
    ) {
        self.outputPath = outputPath
        self.width = width
        self.height = height
        self.displayID = displayID
        self.durationSeconds = durationSeconds
        self.frameCount = frameCount
        self.excludedWindowIDs = excludedWindowIDs
        self.matchedExcludedCount = matchedExcludedCount
        self.strategy = strategy
        self.note = note
    }
}

/// 基于 `ScreenCaptureKit` 的洁净截图/录屏管理器。
///
/// 诚实边界：仅排除本工具发起的截图/录屏流中的 Codex 覆盖层窗口，不关闭 SIP、不注入进程。
/// 自 macOS 15 (Sequoia) 起，`SCContentFilter` 忽略 `NSWindow.sharingType = .none`，排窗权位于采集端。
public final class CleanCaptureManager {
    public static let honestyNote =
        "仅排除本工具通过 ScreenCaptureKit 发起的截图/录屏流中的 Codex 覆盖层窗口，不关闭 SIP，也不会影响系统自带截图或其他录屏软件。自 macOS 15 起，SCContentFilter 忽略 NSWindow.sharingType = .none，排窗权位于采集端。"

    /// 纯函数：从可用窗口引用中过滤出需要被 `SCContentFilter` 排除的窗口子集（去重并保持原顺序）。
    public static func filterExcludedWindows(
        available: [CapturableWindowRef],
        excludedIDs: Set<CGWindowID>
    ) -> [CapturableWindowRef] {
        guard !excludedIDs.isEmpty else { return [] }
        var seen = Set<CGWindowID>()
        var result: [CapturableWindowRef] = []
        for item in available where excludedIDs.contains(item.windowID) {
            if seen.insert(item.windowID).inserted {
                result.append(item)
            }
        }
        return result
    }

    /// 纯函数：仅根据判定为 `isLikelyOverlay` 的窗口信息筛选需要排除的窗口引用。
    public static func filterExcludedWindows(
        available: [CapturableWindowRef],
        overlays: [OverlayWindowInfo]
    ) -> [CapturableWindowRef] {
        let excludedIDs = Set(overlays.filter { $0.isLikelyOverlay }.map { $0.windowID })
        return filterExcludedWindows(available: available, excludedIDs: excludedIDs)
    }

    /// 纯函数：将宽高对齐到偶数像素（H.264 编码器要求偶数尺寸，最小为 2）。
    public static func evenDimension(_ value: Int) -> Int {
        let clamped = max(2, value)
        return clamped % 2 == 0 ? clamped : clamped - 1
    }

    /// 纯函数：计算采集像素尺寸，优先采用 `CGDisplayMode` 的物理像素宽高，回退点尺寸并做偶数对齐。
    public static func resolvePixelDimensions(
        pointWidth: Int,
        pointHeight: Int,
        modePixelWidth: Int?,
        modePixelHeight: Int?
    ) -> (width: Int, height: Int) {
        let rawWidth: Int
        let rawHeight: Int
        if let pw = modePixelWidth, let ph = modePixelHeight, pw > 0, ph > 0 {
            rawWidth = pw
            rawHeight = ph
        } else {
            rawWidth = pointWidth
            rawHeight = pointHeight
        }
        return (evenDimension(rawWidth), evenDimension(rawHeight))
    }

    /// 当前系统可用的洁净采集策略说明。
    public static func currentStrategyDescription() -> String {
        if #available(macOS 14.0, *) {
            return "SCScreenshotManager (macOS 14+) / SCStream+AVAssetWriter H.264 (MP4)"
        }
        return "SCStream single-frame fallback (macOS 13) / SCStream+AVAssetWriter H.264 (MP4)"
    }

    /// 生成默认洁净截图路径（优先桌面，其次图片目录）。
    public static func defaultScreenshotURL(
        now: Date = Date(),
        homeDirectoryURL: URL = FileManager.default.homeDirectoryForCurrentUser
    ) -> URL {
        let fm = FileManager.default
        let desktop = homeDirectoryURL.appendingPathComponent("Desktop", isDirectory: true)
        let pictures = homeDirectoryURL.appendingPathComponent("Pictures", isDirectory: true)
        let baseDir = fm.fileExists(atPath: desktop.path) ? desktop : pictures
        let fileName = "codex-clean-capture-\(timestampToken(now)).png"
        return baseDir.appendingPathComponent(fileName, isDirectory: false)
    }

    /// 生成默认洁净录屏路径（优先影片目录，其次桌面）。
    public static func defaultRecordingURL(
        now: Date = Date(),
        homeDirectoryURL: URL = FileManager.default.homeDirectoryForCurrentUser
    ) -> URL {
        let fm = FileManager.default
        let movies = homeDirectoryURL.appendingPathComponent("Movies", isDirectory: true)
        let desktop = homeDirectoryURL.appendingPathComponent("Desktop", isDirectory: true)
        let baseDir = fm.fileExists(atPath: movies.path) ? movies : desktop
        let fileName = "codex-clean-record-\(timestampToken(now)).mp4"
        return baseDir.appendingPathComponent(fileName, isDirectory: false)
    }

    private static func timestampToken(_ date: Date) -> String {
        let formatter = DateFormatter()
        formatter.locale = Locale(identifier: "en_US_POSIX")
        formatter.dateFormat = "yyyyMMdd-HHmmss"
        return formatter.string(from: date)
    }

    /// 执行一次排除 Codex 覆盖层窗口的洁净截图，写入 PNG。
    /// - Parameters:
    ///   - outputURL: 目标 PNG 文件 URL。
    ///   - excludedWindowIDs: 需要排除的 `CGWindowID` 集合。
    ///   - displayID: 目标显示器 ID，为 `nil` 时默认主显示器。
    ///   - timeoutSeconds: macOS 13 `SCStream` 单帧回退超时秒数。
    public static func captureCleanPNG(
        to outputURL: URL,
        excludedWindowIDs: Set<CGWindowID>,
        displayID: CGDirectDisplayID? = nil,
        timeoutSeconds: TimeInterval = 10.0
    ) async throws -> CleanCaptureResult {
        guard PermissionChecker.isCleanCaptureSupported() else {
            throw CleanCaptureError.unsupportedOS
        }
        guard PermissionChecker.currentStatus().screenRecordingGranted else {
            throw CleanCaptureError.screenRecordingPermissionDenied
        }

        let targetURL = try prepareOutputURL(outputURL, removeExisting: false)
        let context = try await resolveCaptureContext(
            excludedWindowIDs: excludedWindowIDs,
            displayID: displayID
        )

        let config = SCStreamConfiguration()
        config.width = context.pixelWidth
        config.height = context.pixelHeight
        config.pixelFormat = kCVPixelFormatType_32BGRA
        config.showsCursor = true
        config.colorSpaceName = CGColorSpace.sRGB
        config.queueDepth = 3

        let cgImage: CGImage
        let strategy: String

        if #available(macOS 14.0, *) {
            strategy = "SCScreenshotManager (macOS 14+)"
            cgImage = try await SCScreenshotManager.captureImage(
                contentFilter: context.filter,
                configuration: config
            )
        } else {
            strategy = "SCStream single-frame fallback (macOS 13)"
            let capturer = SingleFrameStreamCapture(
                filter: context.filter,
                configuration: config,
                timeoutSeconds: max(2.0, timeoutSeconds)
            )
            cgImage = try await capturer.captureFirstFrame()
        }

        try writePNG(cgImage: cgImage, to: targetURL)

        return CleanCaptureResult(
            outputPath: targetURL.path,
            width: cgImage.width,
            height: cgImage.height,
            displayID: context.display.displayID,
            excludedWindowIDs: excludedWindowIDs.sorted(),
            matchedExcludedCount: context.excludedWindows.count,
            strategy: strategy,
            note: honestyNote
        )
    }

    /// 按指定时长录制排除 Codex 覆盖层窗口的洁净 H.264 MP4。
    public static func recordCleanMP4(
        to outputURL: URL,
        excludedWindowIDs: Set<CGWindowID>,
        durationSeconds: TimeInterval,
        displayID: CGDirectDisplayID? = nil,
        fps: Int = 30
    ) async throws -> CleanRecordingResult {
        let safeDuration = durationSeconds.isFinite ? durationSeconds : 5.0
        let clampedDuration = min(3600.0, max(0.5, safeDuration))
        let session = CleanRecordingSession(
            outputURL: outputURL,
            excludedWindowIDs: excludedWindowIDs,
            displayID: displayID,
            fps: fps
        )
        try await session.start()
        let sleepNanoseconds = UInt64(clampedDuration * 1_000_000_000.0)
        do {
            try await Task.sleep(nanoseconds: sleepNanoseconds)
        } catch {
            // 若调用方取消任务，仍优雅结束录制并 flush MP4 索引头。
        }
        return try await session.stop()
    }

    fileprivate struct CaptureContext {
        let display: SCDisplay
        let excludedWindows: [SCWindow]
        let filter: SCContentFilter
        let pixelWidth: Int
        let pixelHeight: Int
    }

    fileprivate static func resolveCaptureContext(
        excludedWindowIDs: Set<CGWindowID>,
        displayID: CGDirectDisplayID?
    ) async throws -> CaptureContext {
        let content = try await SCShareableContent.excludingDesktopWindows(
            false,
            onScreenWindowsOnly: true
        )

        let selectedDisplay: SCDisplay?
        if let displayID = displayID {
            selectedDisplay = content.displays.first { $0.displayID == displayID }
        } else {
            let mainID = CGMainDisplayID()
            selectedDisplay = content.displays.first { $0.displayID == mainID } ?? content.displays.first
        }

        guard let display = selectedDisplay else {
            throw CleanCaptureError.noDisplayFound(displayID)
        }

        let refs = content.windows.map { win in
            CapturableWindowRef(
                windowID: win.windowID,
                title: win.title,
                owningBundleIdentifier: win.owningApplication?.bundleIdentifier
            )
        }
        let filteredIDs = Set(
            filterExcludedWindows(available: refs, excludedIDs: excludedWindowIDs).map { $0.windowID }
        )
        let excludedWindows = content.windows.filter { filteredIDs.contains($0.windowID) }
        let filter = SCContentFilter(display: display, excludingWindows: excludedWindows)

        let mode = CGDisplayCopyDisplayMode(display.displayID)
        let dims = resolvePixelDimensions(
            pointWidth: display.width,
            pointHeight: display.height,
            modePixelWidth: mode?.pixelWidth,
            modePixelHeight: mode?.pixelHeight
        )

        return CaptureContext(
            display: display,
            excludedWindows: excludedWindows,
            filter: filter,
            pixelWidth: dims.width,
            pixelHeight: dims.height
        )
    }

    fileprivate static func prepareOutputURL(_ url: URL, removeExisting: Bool) throws -> URL {
        let standardized = url.standardizedFileURL
        guard !standardized.path.isEmpty, standardized.lastPathComponent != "/" else {
            throw CleanCaptureError.invalidOutputPath(url.path)
        }
        let parentURL = standardized.deletingLastPathComponent()
        let fm = FileManager.default
        if !fm.fileExists(atPath: parentURL.path) {
            do {
                try fm.createDirectory(at: parentURL, withIntermediateDirectories: true)
            } catch {
                throw CleanCaptureError.invalidOutputPath("无法创建目录 \(parentURL.path): \(error.localizedDescription)")
            }
        }
        if removeExisting && fm.fileExists(atPath: standardized.path) {
            do {
                try fm.removeItem(at: standardized)
            } catch {
                throw CleanCaptureError.invalidOutputPath("无法覆盖已存在文件 \(standardized.path): \(error.localizedDescription)")
            }
        }
        return standardized
    }

    private static func writePNG(cgImage: CGImage, to url: URL) throws {
        let fileType = UTType.png.identifier as CFString
        guard let destination = CGImageDestinationCreateWithURL(url as CFURL, fileType, 1, nil) else {
            throw CleanCaptureError.imageConversionFailed("无法创建 CGImageDestination: \(url.path)")
        }
        CGImageDestinationAddImage(destination, cgImage, nil)
        guard CGImageDestinationFinalize(destination) else {
            throw CleanCaptureError.imageConversionFailed("CGImageDestinationFinalize 返回 false: \(url.path)")
        }
    }

    /// 校验 `SCStream` 回调帧是否为完整帧。
    /// 注：macOS 13 上 `SCStream` 在启动流后即使桌面静止通常也会推首帧 `.complete`；
    /// 若系统锁屏或 TCC 未生效导致无完整帧，将由 `SingleFrameStreamCapture` 的超时机制兜底返回。
    fileprivate static func isCompleteVideoSample(_ sampleBuffer: CMSampleBuffer) -> Bool {
        guard CMSampleBufferIsValid(sampleBuffer) else { return false }
        guard let attachmentsArray = CMSampleBufferGetSampleAttachmentsArray(
            sampleBuffer,
            createIfNecessary: false
        ) as? [[SCStreamFrameInfo: Any]],
              let attachments = attachmentsArray.first,
              let statusRaw = attachments[.status] as? Int,
              let status = SCFrameStatus(rawValue: statusRaw) else {
            return false
        }
        return status == .complete
    }
}

/// macOS 13 单帧截图回退采集器（使用 `SCStream` + `SCStreamOutput` + 超时保护）。
private final class SingleFrameStreamCapture: NSObject, SCStreamOutput, SCStreamDelegate, @unchecked Sendable {
    private let filter: SCContentFilter
    private let configuration: SCStreamConfiguration
    private let timeoutSeconds: TimeInterval
    private let sampleQueue = DispatchQueue(label: "com.codex-overlay-hider.singleframe", qos: .userInitiated)
    private let stateLock = NSLock()
    private let ciContext = CIContext(options: nil)

    private var stream: SCStream?
    private var continuation: CheckedContinuation<CGImage, Error>?
    private var completed = false

    init(filter: SCContentFilter, configuration: SCStreamConfiguration, timeoutSeconds: TimeInterval) {
        self.filter = filter
        self.configuration = configuration
        self.timeoutSeconds = timeoutSeconds
        super.init()
    }

    func captureFirstFrame() async throws -> CGImage {
        let streamInstance = SCStream(filter: filter, configuration: configuration, delegate: self)
        self.stream = streamInstance
        try streamInstance.addStreamOutput(self, type: .screen, sampleHandlerQueue: sampleQueue)

        return try await withCheckedThrowingContinuation { (cont: CheckedContinuation<CGImage, Error>) in
            stateLock.withLock {
                self.continuation = cont
            }

            DispatchQueue.global(qos: .userInitiated).asyncAfter(deadline: .now() + timeoutSeconds) { [weak self] in
                self?.finish(with: .failure(CleanCaptureError.timeout("等待 ScreenCaptureKit 首帧超过 \(Int(self?.timeoutSeconds ?? 0)) 秒")))
            }

            Task.detached { [weak self] in
                do {
                    try await streamInstance.startCapture()
                } catch {
                    self?.finish(with: .failure(error))
                }
            }
        }
    }

    func stream(
        _ stream: SCStream,
        didOutputSampleBuffer sampleBuffer: CMSampleBuffer,
        of type: SCStreamOutputType
    ) {
        guard type == .screen else { return }
        guard CleanCaptureManager.isCompleteVideoSample(sampleBuffer) else { return }
        guard let pixelBuffer = CMSampleBufferGetImageBuffer(sampleBuffer) else { return }

        let width = CVPixelBufferGetWidth(pixelBuffer)
        let height = CVPixelBufferGetHeight(pixelBuffer)
        let ciImage = CIImage(cvPixelBuffer: pixelBuffer)
        guard let cgImage = ciContext.createCGImage(
            ciImage,
            from: CGRect(x: 0, y: 0, width: width, height: height)
        ) else {
            finish(with: .failure(CleanCaptureError.imageConversionFailed("无法从 CVPixelBuffer 生成 CGImage")))
            return
        }

        finish(with: .success(cgImage))
    }

    func stream(_ stream: SCStream, didStopWithError error: Error) {
        finish(with: .failure(CleanCaptureError.streamStopped(error.localizedDescription)))
    }

    private func finish(with result: Result<CGImage, Error>) {
        stateLock.lock()
        guard !completed else {
            stateLock.unlock()
            return
        }
        completed = true
        let cont = continuation
        continuation = nil
        let activeStream = stream
        stream = nil
        stateLock.unlock()

        // 先 resume 释放调用方，再异步停流，避免 macOS 13 下 stopCapture() 挂起拖死 UI/CLI。
        switch result {
        case .success(let image):
            cont?.resume(returning: image)
        case .failure(let error):
            cont?.resume(throwing: error)
        }

        if let activeStream = activeStream {
            Task.detached(priority: .utility) {
                try? await activeStream.stopCapture()
            }
        }
    }
}

/// 可控起止的洁净 MP4 录屏会话（供 CLI 定时录制与菜单栏开始/停止按钮共用）。
public final class CleanRecordingSession: NSObject, SCStreamOutput, SCStreamDelegate, @unchecked Sendable {
    public let outputURL: URL
    public let excludedWindowIDs: Set<CGWindowID>
    public let displayID: CGDirectDisplayID?
    public let fps: Int

    private let videoQueue = DispatchQueue(label: "com.codex-overlay-hider.recorder.video", qos: .userInitiated)
    private let stateLock = NSLock()

    private var stream: SCStream?
    private var assetWriter: AVAssetWriter?
    private var videoInput: AVAssetWriterInput?
    private var activeDisplayID: UInt32 = 0
    private var activeWidth: Int = 0
    private var activeHeight: Int = 0
    private var matchedExcludedCount: Int = 0
    private var startDate: Date?

    private var isRecording = false
    private var isSessionStarted = false
    private var hasStopped = false
    private var frameCount = 0
    private var recordedErrorMessage: String?

    public init(
        outputURL: URL,
        excludedWindowIDs: Set<CGWindowID>,
        displayID: CGDirectDisplayID? = nil,
        fps: Int = 30
    ) {
        self.outputURL = outputURL
        self.excludedWindowIDs = excludedWindowIDs
        self.displayID = displayID
        self.fps = max(1, min(60, fps))
        super.init()
    }

    public func start() async throws {
        guard PermissionChecker.isCleanCaptureSupported() else {
            throw CleanCaptureError.unsupportedOS
        }
        guard PermissionChecker.currentStatus().screenRecordingGranted else {
            throw CleanCaptureError.screenRecordingPermissionDenied
        }

        let alreadyActive = stateLock.withLock {
            isRecording || hasStopped
        }
        if alreadyActive {
            throw CleanCaptureError.writerSetupFailed("录屏会话已启动或已结束，请创建新会话。")
        }

        let targetURL = try CleanCaptureManager.prepareOutputURL(outputURL, removeExisting: true)
        let context = try await CleanCaptureManager.resolveCaptureContext(
            excludedWindowIDs: excludedWindowIDs,
            displayID: displayID
        )

        let width = context.pixelWidth
        let height = context.pixelHeight

        let writer: AVAssetWriter
        do {
            writer = try AVAssetWriter(outputURL: targetURL, fileType: .mp4)
        } catch {
            throw CleanCaptureError.writerSetupFailed(error.localizedDescription)
        }

        let bitrate = min(max(width * height * 4, 2_000_000), 20_000_000)
        let compressionProps: [String: Any] = [
            AVVideoAverageBitRateKey: bitrate,
            AVVideoExpectedSourceFrameRateKey: fps,
            AVVideoMaxKeyFrameIntervalKey: fps
        ]
        let videoSettings: [String: Any] = [
            AVVideoCodecKey: AVVideoCodecType.h264,
            AVVideoWidthKey: width,
            AVVideoHeightKey: height,
            AVVideoCompressionPropertiesKey: compressionProps
        ]

        let input = AVAssetWriterInput(mediaType: .video, outputSettings: videoSettings)
        input.expectsMediaDataInRealTime = true
        guard writer.canAdd(input) else {
            throw CleanCaptureError.writerSetupFailed("AVAssetWriter 拒绝添加 H.264 视频轨。")
        }
        writer.add(input)
        guard writer.startWriting() else {
            let reason = writer.error?.localizedDescription ?? "未知原因"
            throw CleanCaptureError.writerSetupFailed("AVAssetWriter.startWriting() 失败: \(reason)")
        }

        let config = SCStreamConfiguration()
        config.width = width
        config.height = height
        config.minimumFrameInterval = CMTime(value: 1, timescale: CMTimeScale(fps))
        config.pixelFormat = kCVPixelFormatType_32BGRA
        config.showsCursor = true
        config.colorSpaceName = CGColorSpace.sRGB
        config.queueDepth = 5

        let streamInstance = SCStream(filter: context.filter, configuration: config, delegate: self)
        do {
            try streamInstance.addStreamOutput(self, type: .screen, sampleHandlerQueue: videoQueue)
        } catch {
            writer.cancelWriting()
            try? FileManager.default.removeItem(at: targetURL)
            throw error
        }

        stateLock.withLock {
            self.assetWriter = writer
            self.videoInput = input
            self.stream = streamInstance
            self.activeDisplayID = context.display.displayID
            self.activeWidth = width
            self.activeHeight = height
            self.matchedExcludedCount = context.excludedWindows.count
            self.startDate = Date()
            self.isRecording = true
        }

        do {
            try await streamInstance.startCapture()
        } catch {
            stateLock.withLock {
                self.isRecording = false
                self.hasStopped = true
            }
            writer.cancelWriting()
            try? FileManager.default.removeItem(at: targetURL)
            throw error
        }
    }

    public func stop() async throws -> CleanRecordingResult {
        let stopContext: (
            activeStream: SCStream?,
            writer: AVAssetWriter?,
            input: AVAssetWriterInput?,
            startedAt: Date,
            displayIDValue: UInt32,
            widthValue: Int,
            heightValue: Int,
            matchedCount: Int
        )? = stateLock.withLock {
            if hasStopped {
                return nil
            }
            hasStopped = true
            isRecording = false
            let activeStream = stream
            stream = nil
            return (
                activeStream,
                assetWriter,
                videoInput,
                startDate ?? Date(),
                activeDisplayID,
                activeWidth,
                activeHeight,
                matchedExcludedCount
            )
        }
        guard let ctx = stopContext else {
            throw CleanCaptureError.writerFailed("录屏会话已停止，不能重复调用 stop()。")
        }

        if let activeStream = ctx.activeStream {
            try? await activeStream.stopCapture()
        }

        // 等待已在 videoQueue 上执行的最后一帧回调退出。
        videoQueue.sync {}

        let finalState: (frames: Int, sessionWasStarted: Bool, errorMsg: String?) = stateLock.withLock {
            (frameCount, isSessionStarted, recordedErrorMessage)
        }
        let frames = finalState.frames
        let sessionWasStarted = finalState.sessionWasStarted
        let errorMsg = finalState.errorMsg
        let startedAt = ctx.startedAt
        let displayIDValue = ctx.displayIDValue
        let widthValue = ctx.widthValue
        let heightValue = ctx.heightValue
        let matchedCount = ctx.matchedCount
        let writer = ctx.writer
        let input = ctx.input

        let elapsed = max(0, Date().timeIntervalSince(startedAt))
        let targetURL = outputURL.standardizedFileURL

        guard let writer = writer, let input = input else {
            throw CleanCaptureError.writerSetupFailed("录屏写入器未就绪。")
        }

        if frames == 0 || !sessionWasStarted {
            writer.cancelWriting()
            try? FileManager.default.removeItem(at: targetURL)
            if let errorMsg = errorMsg {
                throw CleanCaptureError.writerFailed(errorMsg)
            }
            throw CleanCaptureError.noFramesCaptured
        }

        // 若 writer 已处于 .failed/.cancelled，直接调用 markAsFinished() 可能抛出 ObjC 异常。
        if writer.status == .writing {
            input.markAsFinished()
        }
        await withCheckedContinuation { (continuation: CheckedContinuation<Void, Never>) in
            if writer.status == .writing {
                writer.finishWriting {
                    continuation.resume()
                }
            } else {
                continuation.resume()
            }
        }

        if writer.status != .completed {
            let reason = writer.error?.localizedDescription ?? errorMsg ?? "AVAssetWriter 状态异常 (\(writer.status.rawValue))"
            throw CleanCaptureError.writerFailed(reason)
        }

        return CleanRecordingResult(
            outputPath: targetURL.path,
            width: widthValue,
            height: heightValue,
            displayID: displayIDValue,
            durationSeconds: elapsed,
            frameCount: frames,
            excludedWindowIDs: excludedWindowIDs.sorted(),
            matchedExcludedCount: matchedCount,
            strategy: "SCStream + AVAssetWriter (H.264 MP4)",
            note: CleanCaptureManager.honestyNote
        )
    }

    public func stream(
        _ stream: SCStream,
        didOutputSampleBuffer sampleBuffer: CMSampleBuffer,
        of type: SCStreamOutputType
    ) {
        guard type == .screen else { return }
        guard CleanCaptureManager.isCompleteVideoSample(sampleBuffer) else { return }

        stateLock.lock()
        guard isRecording, let writer = assetWriter, let input = videoInput else {
            stateLock.unlock()
            return
        }
        let sessionStartedSnapshot = isSessionStarted
        stateLock.unlock()

        guard writer.status == .writing else { return }
        // 必须先确认 writer input 就绪后再开启 session，避免首个有效帧被丢弃导致黑屏/偏移。
        guard input.isReadyForMoreMediaData else { return }

        if !sessionStartedSnapshot {
            let pts = CMSampleBufferGetPresentationTimeStamp(sampleBuffer)
            writer.startSession(atSourceTime: pts)
            stateLock.lock()
            isSessionStarted = true
            stateLock.unlock()
        }

        if input.append(sampleBuffer) {
            stateLock.lock()
            frameCount += 1
            stateLock.unlock()
        } else {
            stateLock.lock()
            if recordedErrorMessage == nil {
                recordedErrorMessage = writer.error?.localizedDescription ?? "append(sampleBuffer) 返回 false"
            }
            isRecording = false
            stateLock.unlock()
        }
    }

    public func stream(_ stream: SCStream, didStopWithError error: Error) {
        stateLock.lock()
        if recordedErrorMessage == nil {
            recordedErrorMessage = error.localizedDescription
        }
        isRecording = false
        stateLock.unlock()
    }
}
