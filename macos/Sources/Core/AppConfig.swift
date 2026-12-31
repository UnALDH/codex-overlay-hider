import Foundation
import Darwin

/// macOS 端全局元数据常量。
public enum MacOSAppInfo {
    public static let version = "0.4.0"
    public static let platform = "macOS"
    public static let bundleIdentifier = "com.codex-overlay-hider.macos"
    public static let appSupportSubdirectory = "codex-overlay-hider"
    public static let lockFileName = "app.lock"
    public static let defaultRulesRelativePath = ".config/codex-overlay-hider/rules.json"
}

/// CLI 统一退出码。
public enum CLIExitCode {
    public static let success: Int32 = 0
    public static let runtimeError: Int32 = 1
    public static let usageError: Int32 = 2
    public static let permissionOrUnsupported: Int32 = 3
}

/// 单实例锁路径与安全初始化错误。
public enum SingleInstanceLockError: Error, LocalizedError, Equatable, Sendable {
    case unsafePath(String)
    case symlinkDetected(String)
    case directoryCreationFailed(String)
    case permissionUpdateFailed(String)
    case openFailed(String)
    case notRegularFile(String)

    public var errorDescription: String? {
        switch self {
        case .unsafePath(let path):
            return "拒绝使用不安全的单实例锁路径: \(path)"
        case .symlinkDetected(let path):
            return "检测到单实例锁目录或文件为符号链接，已拒绝访问: \(path)"
        case .directoryCreationFailed(let detail):
            return "无法创建用户私有锁目录: \(detail)"
        case .permissionUpdateFailed(let detail):
            return "无法将锁目录/文件权限收紧为私有权限: \(detail)"
        case .openFailed(let detail):
            return "无法打开单实例锁文件: \(detail)"
        case .notRegularFile(let path):
            return "单实例锁目标不是常规文件，已拒绝: \(path)"
        }
    }
}

/// 单实例私有锁路径计算与安全校验辅助（纯函数部分便于单元测试）。
public enum SingleInstanceLockPath {
    /// 用户私有锁目录：`~/Library/Application Support/codex-overlay-hider`。
    public static func defaultLockDirectory(
        homeDirectoryURL: URL = FileManager.default.homeDirectoryForCurrentUser
    ) -> URL {
        homeDirectoryURL
            .appendingPathComponent("Library", isDirectory: true)
            .appendingPathComponent("Application Support", isDirectory: true)
            .appendingPathComponent(MacOSAppInfo.appSupportSubdirectory, isDirectory: true)
    }

    /// 用户私有锁文件：`~/Library/Application Support/codex-overlay-hider/app.lock`。
    public static func defaultLockFileURL(
        homeDirectoryURL: URL = FileManager.default.homeDirectoryForCurrentUser
    ) -> URL {
        defaultLockDirectory(homeDirectoryURL: homeDirectoryURL)
            .appendingPathComponent(MacOSAppInfo.lockFileName, isDirectory: false)
    }

    /// 校验锁路径是否位于用户私有目录（拒绝 `/tmp`、`/var/tmp`、相对路径、`..` 穿越等）。
    public static func isPrivateLockPathSafe(
        _ url: URL,
        expectedDirectory: URL? = nil
    ) -> Bool {
        let rawPath = url.path
        guard !rawPath.isEmpty, rawPath.hasPrefix("/") else {
            return false
        }

        let rawComponents = rawPath.split(separator: "/").map(String.init)
        guard !rawComponents.contains(".."), !rawComponents.contains(".") else {
            return false
        }

        let fileName = url.lastPathComponent
        guard !fileName.isEmpty, fileName != "/" else {
            return false
        }

        let standardizedPath = url.standardizedFileURL.path
        let forbiddenPrefixes = [
            "/tmp",
            "/private/tmp",
            "/var/tmp",
            "/private/var/tmp"
        ]
        for prefix in forbiddenPrefixes {
            if standardizedPath == prefix || standardizedPath.hasPrefix(prefix + "/") {
                return false
            }
        }

        if let expectedDirectory = expectedDirectory {
            let expectedPath = expectedDirectory.standardizedFileURL.path
            let parentPath = url.deletingLastPathComponent().standardizedFileURL.path
            if parentPath != expectedPath {
                return false
            }
        }

        return true
    }

    /// 确保锁目录存在、非符号链接，并将权限收紧为 `0700`。
    public static func ensurePrivateDirectory(at directoryURL: URL) throws {
        guard isPrivateLockPathSafe(directoryURL.appendingPathComponent(MacOSAppInfo.lockFileName)) else {
            throw SingleInstanceLockError.unsafePath(directoryURL.path)
        }

        let path = directoryURL.path
        let fileManager = FileManager.default

        var existingStat = stat()
        if lstat(path, &existingStat) == 0 {
            if (existingStat.st_mode & S_IFMT) == S_IFLNK {
                throw SingleInstanceLockError.symlinkDetected(path)
            }
            if (existingStat.st_mode & S_IFMT) != S_IFDIR {
                throw SingleInstanceLockError.directoryCreationFailed("目标路径已存在但不是目录: \(path)")
            }
        } else {
            do {
                try fileManager.createDirectory(
                    at: directoryURL,
                    withIntermediateDirectories: true,
                    attributes: [.posixPermissions: 0o700]
                )
            } catch {
                throw SingleInstanceLockError.directoryCreationFailed(error.localizedDescription)
            }

            if lstat(path, &existingStat) == 0 && (existingStat.st_mode & S_IFMT) == S_IFLNK {
                throw SingleInstanceLockError.symlinkDetected(path)
            }
        }

        let dirFD = open(path, O_RDONLY | O_DIRECTORY | O_NOFOLLOW)
        guard dirFD >= 0 else {
            if errno == ELOOP {
                throw SingleInstanceLockError.symlinkDetected(path)
            }
            let errText = String(cString: strerror(errno))
            throw SingleInstanceLockError.directoryCreationFailed("\(path): \(errText)")
        }
        defer { close(dirFD) }

        if fchmod(dirFD, mode_t(0o700)) != 0 {
            let errText = String(cString: strerror(errno))
            throw SingleInstanceLockError.permissionUpdateFailed("\(path): \(errText)")
        }
    }

    /// 对用户主目录前缀进行脱敏，便于诊断报告安全分享。
    public static func redactHomePath(
        _ path: String,
        homeDirectoryURL: URL = FileManager.default.homeDirectoryForCurrentUser
    ) -> String {
        let homePath = homeDirectoryURL.standardizedFileURL.path
        guard !homePath.isEmpty, homePath != "/" else { return path }
        let normalizedHome = homePath.hasSuffix("/") ? String(homePath.dropLast()) : homePath
        if path == normalizedHome {
            return "<user>"
        }
        if path.hasPrefix(normalizedHome + "/") {
            return "<user>" + path.dropFirst(normalizedHome.count)
        }
        return path
    }
}

/// 基于私有目录 + `O_NOFOLLOW` + `flock` 的进程单实例锁。
public final class PrivateFileLock {
    public let lockFileURL: URL
    private var fd: Int32

    private init(lockFileURL: URL, fd: Int32) {
        self.lockFileURL = lockFileURL
        self.fd = fd
    }

    /// 获取默认私有路径的单实例锁。
    /// - Returns: 若成功获取锁返回实例；若已有另一实例持锁返回 `nil`；路径/权限异常则抛错。
    public static func acquireDefault(
        homeDirectoryURL: URL = FileManager.default.homeDirectoryForCurrentUser
    ) throws -> PrivateFileLock? {
        let directoryURL = SingleInstanceLockPath.defaultLockDirectory(homeDirectoryURL: homeDirectoryURL)
        let lockURL = SingleInstanceLockPath.defaultLockFileURL(homeDirectoryURL: homeDirectoryURL)
        return try acquire(at: lockURL, expectedDirectory: directoryURL)
    }

    /// 获取指定安全路径的单实例锁。
    public static func acquire(
        at lockURL: URL,
        expectedDirectory: URL? = nil
    ) throws -> PrivateFileLock? {
        guard SingleInstanceLockPath.isPrivateLockPathSafe(lockURL, expectedDirectory: expectedDirectory) else {
            throw SingleInstanceLockError.unsafePath(lockURL.path)
        }

        let directoryURL = lockURL.deletingLastPathComponent()
        try SingleInstanceLockPath.ensurePrivateDirectory(at: directoryURL)

        let path = lockURL.path
        let descriptor = open(path, O_CREAT | O_RDWR | O_NOFOLLOW, mode_t(0o600))
        guard descriptor >= 0 else {
            if errno == ELOOP {
                throw SingleInstanceLockError.symlinkDetected(path)
            }
            let errText = String(cString: strerror(errno))
            throw SingleInstanceLockError.openFailed("\(path): \(errText)")
        }

        var fileStat = stat()
        if fstat(descriptor, &fileStat) != 0 || (fileStat.st_mode & S_IFMT) != S_IFREG {
            close(descriptor)
            throw SingleInstanceLockError.notRegularFile(path)
        }

        _ = fchmod(descriptor, mode_t(0o600))

        if flock(descriptor, LOCK_EX | LOCK_NB) != 0 {
            let lockErr = errno
            close(descriptor)
            if lockErr == EWOULDBLOCK || lockErr == EAGAIN {
                return nil
            }
            let errText = String(cString: strerror(lockErr))
            throw SingleInstanceLockError.openFailed("flock 失败 (\(path)): \(errText)")
        }

        return PrivateFileLock(lockFileURL: lockURL, fd: descriptor)
    }

    deinit {
        if fd >= 0 {
            flock(fd, LOCK_UN)
            close(fd)
            fd = -1
        }
    }
}
