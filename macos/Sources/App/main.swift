import Foundation
import AppKit
import Darwin

/// 使用文件锁防止菜单栏应用被重复启动。
private final class SingleInstanceLock {
    private var fd: Int32 = -1

    init?(lockPath: String = "/tmp/codex-overlay-hider-macos.lock") {
        let descriptor = open(lockPath, O_CREAT | O_RDWR, 0o600)
        guard descriptor >= 0 else { return nil }
        if flock(descriptor, LOCK_EX | LOCK_NB) != 0 {
            close(descriptor)
            return nil
        }
        self.fd = descriptor
    }

    deinit {
        if fd >= 0 {
            flock(fd, LOCK_UN)
            close(fd)
        }
    }
}

private let singleInstanceLock = SingleInstanceLock()
if singleInstanceLock == nil {
    fputs("CodexOverlayHiderApp 已在运行中，退出重复实例。\n", stderr)
    exit(0)
}

final class AppDelegate: NSObject, NSApplicationDelegate {
    private var controller: MenuBarController?

    func applicationDidFinishLaunching(_ notification: Notification) {
        controller = MenuBarController()
    }
}

let app = NSApplication.shared
app.setActivationPolicy(.accessory)
let delegate = AppDelegate()
app.delegate = delegate
app.run()
