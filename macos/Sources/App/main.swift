import Foundation
import AppKit
import CodexOverlayHiderCore

private let singleInstanceLock: PrivateFileLock? = {
    do {
        return try PrivateFileLock.acquireDefault()
    } catch {
        fputs("CodexOverlayHiderApp 单实例锁初始化失败: \(error.localizedDescription)\n", stderr)
        exit(CLIExitCode.runtimeError)
    }
}()

if singleInstanceLock == nil {
    fputs("CodexOverlayHiderApp 已在运行中，退出重复实例。\n", stderr)
    exit(CLIExitCode.success)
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
