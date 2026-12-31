package win32

import (
	"sync"
	"sync/atomic"
	"syscall"
)

// WndProcHandler 处理某个窗口或默认消息窗的 Win32 消息。
type WndProcHandler func(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr

// WinEventHandler 处理 WinEventHook 事件通知。
type WinEventHandler func(event uint32, hwnd uintptr, idObject, idChild int32, eventThread, eventTime uint32)

// 本包全局严格只注册 2 个 syscall.NewCallback（wndProcCB、winEventProcCB），
// 杜绝在运行期动态创建回调导致 Go 全局 callback 槽位泄露。
var (
	callbackOnce sync.Once

	wndProcCB      uintptr
	winEventProcCB uintptr

	hwndHandlers       sync.Map // map[uintptr]WndProcHandler
	defaultWndHandler  atomic.Pointer[WndProcHandler]
	activeWinEventFunc atomic.Pointer[WinEventHandler]
)

// 注：EnumWindows 回调和 SetConsoleCtrlHandler 仅在需要时使用吗？
// 严格遵守“最多 2 个顶层 syscall.NewCallback（WndProc 与 WinEventProc）”！
// 因此 EnumWindows 改用 GetWindow(GetTopWindow) 或无需 NewCallback 的遍历；
// SetConsoleCtrlHandler 改为仅在需要时用 os/signal 或 Wait? 等等：
// 我们核对一下 Go 1.24 标准库 os/signal 在 Windows 上已内置 SetConsoleCtrlHandler（处理 CTRL_C/CTRL_BREAK/SIGTERM 等），
// 并且 EnumWindows 可以用 GetTopWindow(0) + GetWindow(hwnd, GW_HWNDNEXT) 无回调遍历顶层窗口！
// 这样顶层 syscall.NewCallback 数量严格 == 2！

func initCallbacks() {
	callbackOnce.Do(func() {
		wndProcCB = syscall.NewCallback(dispatchWndProc)
		winEventProcCB = syscall.NewCallback(dispatchWinEvent)
	})
}

func dispatchWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	if v, ok := hwndHandlers.Load(hwnd); ok {
		if h, ok := v.(WndProcHandler); ok && h != nil {
			return h(hwnd, msg, wParam, lParam)
		}
	}
	if ptr := defaultWndHandler.Load(); ptr != nil && *ptr != nil {
		return (*ptr)(hwnd, msg, wParam, lParam)
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

func dispatchWinEvent(hHook uintptr, event uint32, hwnd uintptr, idObject, idChild int32, eventThread, eventTime uint32) uintptr {
	// 严格过滤非顶层窗口事件与子元素噪声风暴。
	if idObject != OBJID_WINDOW || idChild != CHILDID_SELF || hwnd == 0 {
		return 0
	}
	if ptr := activeWinEventFunc.Load(); ptr != nil && *ptr != nil {
		(*ptr)(event, hwnd, idObject, idChild, eventThread, eventTime)
	}
	return 0
}

// WndProcCallback 返回全局唯一的 WndProc 回调指针。
func WndProcCallback() uintptr {
	initCallbacks()
	return wndProcCB
}

// WinEventProcCallback 返回全局唯一的 WinEventProc 回调指针。
func WinEventProcCallback() uintptr {
	initCallbacks()
	return winEventProcCB
}

// SetDefaultWndProcHandler 设置默认窗口过程处理器（用于托盘隐藏消息窗）。
func SetDefaultWndProcHandler(h WndProcHandler) {
	initCallbacks()
	if h == nil {
		defaultWndHandler.Store(nil)
		return
	}
	defaultWndHandler.Store(&h)
}

// RegisterHWNDHandler 为指定 HWND 注册独立窗口过程处理器（如合成测试窗口）。
func RegisterHWNDHandler(hwnd uintptr, h WndProcHandler) {
	initCallbacks()
	if h == nil {
		hwndHandlers.Delete(hwnd)
		return
	}
	hwndHandlers.Store(hwnd, h)
}

// UnregisterHWNDHandler 移除指定 HWND 的专属窗口过程处理器。
func UnregisterHWNDHandler(hwnd uintptr) {
	hwndHandlers.Delete(hwnd)
}

// SetWinEventHandler 设置当前活跃的 WinEvent 处理器。
func SetWinEventHandler(h WinEventHandler) {
	initCallbacks()
	if h == nil {
		activeWinEventFunc.Store(nil)
		return
	}
	activeWinEventFunc.Store(&h)
}

// DefWindowProc 调用默认窗口过程。
func DefWindowProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}
