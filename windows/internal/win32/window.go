package win32

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"
)

const (
	gwChild    uint32 = 5
	gwHwndNext uint32 = 2
	gaRoot     uint32 = 2
)

// EnumTopLevelWindows 无回调安全枚举所有顶层窗口 HWND，
// 遵守本包全局仅注册 2 个 syscall.NewCallback 的约束。
func EnumTopLevelWindows() []uintptr {
	var out []uintptr
	seen := make(map[uintptr]struct{}, 256)
	hwnd, _, _ := procGetWindow.Call(0, uintptr(gwChild))
	for hwnd != 0 {
		if _, dup := seen[hwnd]; dup {
			break // 防止极罕见 Z-Order 并发成环导致死循环。
		}
		seen[hwnd] = struct{}{}
		out = append(out, hwnd)
		if len(out) > 16384 {
			break
		}
		hwnd, _, _ = procGetWindow.Call(hwnd, uintptr(gwHwndNext))
	}
	return out
}

// IsWindow 检查 HWND 是否仍有效。
func IsWindow(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	r, _, _ := procIsWindow.Call(hwnd)
	return r != 0
}

// IsWindowVisible 检查 HWND 的 WS_VISIBLE 可见态。
func IsWindowVisible(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	r, _, _ := procIsWindowVisible.Call(hwnd)
	return r != 0
}

// GetWindowPID 返回窗口所属进程 PID。
func GetWindowPID(hwnd uintptr) uint32 {
	var pid uint32
	_, _, _ = procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	return pid
}

// GetRootWindow 返回窗口的顶层根窗口。
func GetRootWindow(hwnd uintptr) uintptr {
	r, _, _ := procGetAncestor.Call(hwnd, uintptr(gaRoot))
	if r == 0 {
		return hwnd
	}
	return r
}

// GetClassName 读取窗口类名。
func GetClassName(hwnd uintptr) string {
	var buf [256]uint16
	n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}

// GetWindowText 读取窗口标题（仅限少量文字，无跨进程挂死风险的普通标题）。
func GetWindowText(hwnd uintptr) string {
	var buf [256]uint16
	n, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}

// GetWindowRect 读取窗口屏幕坐标矩形。
func GetWindowRect(hwnd uintptr) (RECT, bool) {
	var rc RECT
	r, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	return rc, r != 0
}

// GetWindowLongPtr 读取窗口样式或扩展样式。
func GetWindowLongPtr(hwnd uintptr, index int32) uint32 {
	r, _, _ := procGetWindowLongPtrW.Call(hwnd, uintptr(index))
	return uint32(r)
}

// SetWindowLongPtr 修改窗口样式或扩展样式，准确返回 (prevValue, errno)。
func SetWindowLongPtr(hwnd uintptr, index int32, val uint32) (uint32, uint32) {
	r, _, code := withLastErrorCleared(func() (uintptr, uintptr, error) {
		return procSetWindowLongPtrW.Call(hwnd, uintptr(index), uintptr(val))
	})
	return uint32(r), code
}

// SetWindowPos 调用 SetWindowPos 并准确捕获错误码。
func SetWindowPos(hwnd, insertAfter uintptr, x, y, cx, cy int32, flags uint32) (bool, uint32) {
	r, _, code := withLastErrorCleared(func() (uintptr, uintptr, error) {
		return procSetWindowPos.Call(
			hwnd,
			insertAfter,
			uintptr(int64(x)),
			uintptr(int64(y)),
			uintptr(int64(cx)),
			uintptr(int64(cy)),
			uintptr(flags),
		)
	})
	return r != 0, code
}

// ShowWindow 调用 ShowWindow（注意其返回值是原可见状态，仅在失败时结合 code 判断）。
func ShowWindow(hwnd uintptr, cmd int32) (prevVisible bool, code uint32) {
	r, _, errCode := withLastErrorCleared(func() (uintptr, uintptr, error) {
		return procShowWindow.Call(hwnd, uintptr(cmd))
	})
	return r != 0, errCode
}

// ShowWindowAsync 异步调用 ShowWindow。
func ShowWindowAsync(hwnd uintptr, cmd int32) (bool, uint32) {
	r, _, errCode := withLastErrorCleared(func() (uintptr, uintptr, error) {
		return procShowWindowAsync.Call(hwnd, uintptr(cmd))
	})
	return r != 0, errCode
}

// GetLayeredWindowAttributes 读取分层窗口透明度与颜色键。
func GetLayeredWindowAttributes(hwnd uintptr) (colorKey uint32, alpha uint8, flags uint32, ok bool) {
	r, _, _ := procGetLayeredWindowAttributes.Call(
		hwnd,
		uintptr(unsafe.Pointer(&colorKey)),
		uintptr(unsafe.Pointer(&alpha)),
		uintptr(unsafe.Pointer(&flags)),
	)
	return colorKey, alpha, flags, r != 0
}

// SetLayeredWindowAttributes 设置分层窗口属性，返回 (ok, errno)。
func SetLayeredWindowAttributes(hwnd uintptr, colorKey uint32, alpha uint8, flags uint32) (bool, uint32) {
	r, _, code := withLastErrorCleared(func() (uintptr, uintptr, error) {
		return procSetLayeredWindowAttributes.Call(hwnd, uintptr(colorKey), uintptr(alpha), uintptr(flags))
	})
	return r != 0, code
}

// IsWindowRegionEmpty 检查窗口当前是否被设置为 NULLREGION（空裁剪区域）。
func IsWindowRegionEmpty(hwnd uintptr) bool {
	hrgn, _, _ := procCreateRectRgn.Call(0, 0, 0, 0)
	if hrgn == 0 {
		return false
	}
	defer procDeleteObject.Call(hrgn)
	rgnType, _, _ := procGetWindowRgn.Call(hwnd, hrgn)
	return rgnType == NULLREGION
}

// GetWindowRegionData 读取窗口当前自定义 Region 的矩形序列化字节（无自定义 Region 时返回 nil, false）。
func GetWindowRegionData(hwnd uintptr) ([]byte, bool) {
	hrgn, _, _ := procCreateRectRgn.Call(0, 0, 0, 0)
	if hrgn == 0 {
		return nil, false
	}
	defer procDeleteObject.Call(hrgn)

	rgnType, _, _ := procGetWindowRgn.Call(hwnd, hrgn)
	if rgnType == RGN_ERROR {
		return nil, false
	}
	size, _, _ := procGetRegionData.Call(hrgn, 0, 0)
	if size == 0 {
		return nil, false
	}
	buf := make([]byte, size)
	got, _, _ := procGetRegionData.Call(hrgn, size, uintptr(unsafe.Pointer(&buf[0])))
	if got == 0 {
		return nil, false
	}
	return buf, true
}

// ApplyEmptyRegion 设置 0x0 空裁剪区域（仅用于显式 legacy_rgn 策略）。
func ApplyEmptyRegion(hwnd uintptr) (bool, uint32) {
	hrgn, _, _ := procCreateRectRgn.Call(0, 0, 0, 0)
	if hrgn == 0 {
		return false, ERROR_INVALID_HANDLE
	}
	r, _, code := withLastErrorCleared(func() (uintptr, uintptr, error) {
		return procSetWindowRgn.Call(hwnd, hrgn, 1)
	})
	if r == 0 {
		_, _, _ = procDeleteObject.Call(hrgn)
		return false, code
	}
	// SetWindowRgn 成功后系统接管 hrgn 生命周期，严禁 DeleteObject。
	return true, ERROR_SUCCESS
}

// RestoreRegionData 从序列化的 RGNDATA 字节无损恢复窗口 Region（data 为空则清空 Region）。
func RestoreRegionData(hwnd uintptr, data []byte) (bool, uint32) {
	if len(data) == 0 {
		r, _, code := withLastErrorCleared(func() (uintptr, uintptr, error) {
			return procSetWindowRgn.Call(hwnd, 0, 1)
		})
		return r != 0, code
	}
	hrgn, _, _ := procExtCreateRegion.Call(0, uintptr(len(data)), uintptr(unsafe.Pointer(&data[0])))
	if hrgn == 0 {
		return false, ERROR_INVALID_HANDLE
	}
	r, _, code := withLastErrorCleared(func() (uintptr, uintptr, error) {
		return procSetWindowRgn.Call(hwnd, hrgn, 1)
	})
	if r == 0 {
		_, _, _ = procDeleteObject.Call(hrgn)
		return false, code
	}
	return true, ERROR_SUCCESS
}

// IsWindowCloaked 只读查询 DWMWA_CLOAKED 状态，过滤虚拟桌面/系统挂起窗口假阳性。
func IsWindowCloaked(hwnd uintptr) bool {
	var cloaked uint32
	hr, _, _ := procDwmGetWindowAttribute.Call(
		hwnd,
		uintptr(DWMWA_CLOAKED),
		uintptr(unsafe.Pointer(&cloaked)),
		uintptr(unsafe.Sizeof(cloaked)),
	)
	return hr == 0 && cloaked != 0
}

// DwmFlush 等待 DWM 完成下一帧合成（测试像素断言前调用）。
func DwmFlush() {
	_, _, _ = procDwmFlush.Call()
	_, _, _ = procGdiFlush.Call()
}

// VirtualScreenRect 返回多屏虚拟桌面外接矩形。
func VirtualScreenRect() RECT {
	x, _, _ := procGetSystemMetrics.Call(uintptr(SM_XVIRTUALSCREEN))
	y, _, _ := procGetSystemMetrics.Call(uintptr(SM_YVIRTUALSCREEN))
	w, _, _ := procGetSystemMetrics.Call(uintptr(SM_CXVIRTUALSCREEN))
	h, _, _ := procGetSystemMetrics.Call(uintptr(SM_CYVIRTUALSCREEN))
	return RECT{
		Left:   int32(x),
		Top:    int32(y),
		Right:  int32(x) + int32(w),
		Bottom: int32(y) + int32(h),
	}
}

// SetWinEventHook 安装带 WINEVENT_OUTOFCONTEXT | WINEVENT_SKIPOWNPROCESS 的事件钩子。
func SetWinEventHook(minEvent, maxEvent uint32) (uintptr, uint32) {
	h, _, code := withLastErrorCleared(func() (uintptr, uintptr, error) {
		return procSetWinEventHook.Call(
			uintptr(minEvent),
			uintptr(maxEvent),
			0,
			WinEventProcCallback(),
			0,
			0,
			uintptr(WINEVENT_OUTOFCONTEXT|WINEVENT_SKIPOWNPROCESS),
		)
	})
	return h, code
}

// UnhookWinEvent 卸载事件钩子。
func UnhookWinEvent(hHook uintptr) {
	if hHook != 0 {
		_, _, _ = procUnhookWinEvent.Call(hHook)
	}
}

// GetModuleHandle 获取当前模块句柄。
func GetModuleHandle() uintptr {
	h, _, _ := procGetModuleHandleW.Call(0)
	return h
}

// RegisterWindowClass 注册窗口类（复用全局唯一 WndProcCallback）。
func RegisterWindowClass(className string, style uint32, bgBrush uintptr) error {
	clsPtr, err := syscall.UTF16PtrFromString(className)
	if err != nil {
		return err
	}
	cursor, _, _ := procLoadCursorW.Call(0, IDC_ARROW)
	wc := WNDCLASSEXW{
		CbSize:        uint32(unsafe.Sizeof(WNDCLASSEXW{})),
		Style:         style,
		LpfnWndProc:   WndProcCallback(),
		HInstance:     GetModuleHandle(),
		HCursor:       cursor,
		HbrBackground: bgBrush,
		LpszClassName: clsPtr,
	}
	atom, _, code := withLastErrorCleared(func() (uintptr, uintptr, error) {
		return procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	})
	runtime.KeepAlive(clsPtr)
	if atom == 0 && code != 1410 { // ERROR_CLASS_ALREADY_EXISTS
		return fmt.Errorf("RegisterClassExW(%s) failed with code %d", className, code)
	}
	return nil
}

// CreateWindowEx 创建 Win32 窗口。
func CreateWindowEx(exStyle uint32, className, windowName string, style uint32, x, y, w, h int32, parent uintptr) (uintptr, error) {
	clsPtr, err := syscall.UTF16PtrFromString(className)
	if err != nil {
		return 0, err
	}
	var titlePtr *uint16
	if windowName != "" {
		titlePtr, err = syscall.UTF16PtrFromString(windowName)
		if err != nil {
			return 0, err
		}
	}
	hwnd, _, code := withLastErrorCleared(func() (uintptr, uintptr, error) {
		return procCreateWindowExW.Call(
			uintptr(exStyle),
			uintptr(unsafe.Pointer(clsPtr)),
			uintptr(unsafe.Pointer(titlePtr)),
			uintptr(style),
			uintptr(int64(x)),
			uintptr(int64(y)),
			uintptr(int64(w)),
			uintptr(int64(h)),
			parent,
			0,
			GetModuleHandle(),
			0,
		)
	})
	if hwnd == 0 {
		return 0, fmt.Errorf("CreateWindowExW(%s) failed with code %d", className, code)
	}
	return hwnd, nil
}

// DestroyWindow 销毁窗口并在 WM_DESTROY/WM_NCDESTROY 派发完毕后再清理专属 handler。
func DestroyWindow(hwnd uintptr) {
	if hwnd != 0 {
		_, _, _ = procDestroyWindow.Call(hwnd)
		UnregisterHWNDHandler(hwnd)
	}
}

// UpdateWindow 强制刷新客户区绘制。
func UpdateWindow(hwnd uintptr) {
	_, _, _ = procUpdateWindow.Call(hwnd)
}

// RegisterWindowMessage 注册全局唯一窗口消息（如 TaskbarCreated）。
func RegisterWindowMessage(name string) uint32 {
	ptr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return 0
	}
	r, _, _ := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(ptr)))
	return uint32(r)
}

// AllowWindowMessage 提权场景放行来自低权限进程（如 explorer.exe）的指定窗口消息。
func AllowWindowMessage(hwnd uintptr, msg uint32) bool {
	cfs := CHANGEFILTERSTRUCT{CbSize: uint32(unsafe.Sizeof(CHANGEFILTERSTRUCT{}))}
	r, _, _ := procChangeWindowMessageFilterEx.Call(hwnd, uintptr(msg), uintptr(MSGFLT_ALLOW), uintptr(unsafe.Pointer(&cfs)))
	return r != 0
}

// RegisterHotKey 注册全局热键，返回 (ok, errno)。
func RegisterHotKey(hwnd uintptr, id int32, modifiers, vk uint32) (bool, uint32) {
	r, _, code := withLastErrorCleared(func() (uintptr, uintptr, error) {
		return procRegisterHotKey.Call(hwnd, uintptr(id), uintptr(modifiers), uintptr(vk))
	})
	return r != 0, code
}

// UnregisterHotKey 注销全局热键。
func UnregisterHotKey(hwnd uintptr, id int32) {
	_, _, _ = procUnregisterHotKey.Call(hwnd, uintptr(id))
}

// PostMessage 异步投递窗口消息。
func PostMessage(hwnd uintptr, msg uint32, wParam, lParam uintptr) bool {
	r, _, _ := procPostMessageW.Call(hwnd, uintptr(msg), wParam, lParam)
	return r != 0
}

// PostQuitMessage 发送退出消息。
func PostQuitMessage(exitCode int32) {
	_, _, _ = procPostQuitMessage.Call(uintptr(exitCode))
}

// PeekMessageRemove 非阻塞取出消息。
func PeekMessageRemove(msg *MSG) bool {
	r, _, _ := procPeekMessageW.Call(uintptr(unsafe.Pointer(msg)), 0, 0, 0, uintptr(PM_REMOVE))
	return r != 0
}

// TranslateAndDispatch 转换并分发 Win32 消息。
func TranslateAndDispatch(msg *MSG) {
	_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(msg)))
	_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(msg)))
}

// MsgWaitForMultipleObjects 零轮询同时等待内核句柄与窗口消息队列。
func MsgWaitForMultipleObjects(handles []uintptr, timeoutMs uint32) uint32 {
	var ptr uintptr
	if len(handles) > 0 {
		ptr = uintptr(unsafe.Pointer(&handles[0]))
	}
	r, _, _ := procMsgWaitForMultipleObjects.Call(
		uintptr(len(handles)),
		ptr,
		0,
		uintptr(timeoutMs),
		uintptr(QS_ALLINPUT),
	)
	return uint32(r)
}

// SetTimer 启动窗口定时器。
func SetTimer(hwnd uintptr, id uintptr, elapseMs uint32) uintptr {
	r, _, _ := procSetTimer.Call(hwnd, id, uintptr(elapseMs), 0)
	return r
}

// KillTimer 停止窗口定时器。
func KillTimer(hwnd uintptr, id uintptr) {
	_, _, _ = procKillTimer.Call(hwnd, id)
}

// ShellNotifyIcon 调用 Shell_NotifyIconW。
func ShellNotifyIcon(msg uint32, nid *NOTIFYICONDATAW) bool {
	r, _, _ := procShellNotifyIconW.Call(uintptr(msg), uintptr(unsafe.Pointer(nid)))
	return r != 0
}

// CreateSolidColorIcon 在内存中直接绘制 16x16 圆点/盾牌多态托盘图标，无需外部 .ico 文件。
func CreateSolidColorIcon(rCol, gCol, bCol, borderR, borderG, borderB uint8, slashed bool) uintptr {
	const size = 16
	bmi := BITMAPINFO{
		BmiHeader: BITMAPINFOHEADER{
			BiSize:        uint32(unsafe.Sizeof(BITMAPINFOHEADER{})),
			BiWidth:       size,
			BiHeight:      -size, // top-down
			BiPlanes:      1,
			BiBitCount:    32,
			BiCompression: BI_RGB,
		},
	}
	var bits unsafe.Pointer
	hdcScreen, _, _ := procGetDC.Call(0)
	if hdcScreen == 0 {
		return 0
	}
	defer procReleaseDC.Call(0, hdcScreen)

	hColor, _, _ := procCreateDIBSection.Call(
		hdcScreen,
		uintptr(unsafe.Pointer(&bmi)),
		uintptr(DIB_RGB_COLORS),
		uintptr(unsafe.Pointer(&bits)),
		0,
		0,
	)
	if hColor == 0 || bits == nil {
		return 0
	}
	defer procDeleteObject.Call(hColor)

	pixels := unsafe.Slice((*uint32)(bits), size*size)
	for y := range size {
		for x := range size {
			dx := float64(x) - 7.5
			dy := float64(y) - 7.5
			distSq := dx*dx + dy*dy
			idx := y*size + x
			if distSq <= 49.0 {
				var a, rr, gg, bb uint8
				a = 255
				if distSq >= 34.0 {
					rr, gg, bb = borderR, borderG, borderB
				} else {
					rr, gg, bb = rCol, gCol, bCol
				}
				if slashed && (x-y >= -1 && x-y <= 1) && x >= 3 && x <= 12 {
					rr, gg, bb = 255, 255, 255
				}
				pixels[idx] = uint32(a)<<24 | uint32(rr)<<16 | uint32(gg)<<8 | uint32(bb)
			} else {
				pixels[idx] = 0
			}
		}
	}

	var maskBytes [size * 2]byte
	hMask, _, _ := procCreateBitmap.Call(size, size, 1, 1, uintptr(unsafe.Pointer(&maskBytes[0])))
	if hMask == 0 {
		return 0
	}
	defer procDeleteObject.Call(hMask)

	ii := ICONINFO{
		FIcon:    1,
		HbmMask:  hMask,
		HbmColor: hColor,
	}
	hIcon, _, _ := procCreateIconIndirect.Call(uintptr(unsafe.Pointer(&ii)))
	return hIcon
}

// DestroyIcon 销毁内存图标句柄。
func DestroyIcon(hIcon uintptr) {
	if hIcon != 0 {
		_, _, _ = procDestroyIcon.Call(hIcon)
	}
}

// CreatePopupMenu 创建右键菜单。
func CreatePopupMenu() uintptr {
	h, _, _ := procCreatePopupMenu.Call()
	return h
}

// DestroyMenu 销毁菜单句柄。
func DestroyMenu(hMenu uintptr) {
	if hMenu != 0 {
		_, _, _ = procDestroyMenu.Call(hMenu)
	}
}

// AppendMenuString 向菜单追加文字项。
func AppendMenuString(hMenu uintptr, flags uint32, id uintptr, text string) {
	ptr, err := syscall.UTF16PtrFromString(text)
	if err != nil {
		return
	}
	_, _, _ = procAppendMenuW.Call(hMenu, uintptr(flags), id, uintptr(unsafe.Pointer(ptr)))
}

// AppendMenuSeparator 向菜单追加分隔线。
func AppendMenuSeparator(hMenu uintptr) {
	_, _, _ = procAppendMenuW.Call(hMenu, uintptr(MF_SEPARATOR), 0, 0)
}

// TrackPopupMenuAtCursor 在当前光标位置弹出右键菜单并返回选中命令 ID。
func TrackPopupMenuAtCursor(hwnd, hMenu uintptr) uintptr {
	var pt POINT
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	_, _, _ = procSetForegroundWindow.Call(hwnd)
	cmd, _, _ := procTrackPopupMenu.Call(
		hMenu,
		uintptr(TPM_RIGHTBUTTON|TPM_BOTTOMALIGN|TPM_NONOTIFY|TPM_RETURNCMD),
		uintptr(int64(pt.X)),
		uintptr(int64(pt.Y)),
		0,
		hwnd,
		0,
	)
	_, _, _ = procPostMessageW.Call(hwnd, 0, 0, 0) // 按 MSDN 建议清菜单挂起状态。
	return cmd
}

// RegisterSessionNotification 注册 WTS 会话锁屏/解锁/RDP 事件通知。
func RegisterSessionNotification(hwnd uintptr) bool {
	r, _, _ := procWTSRegisterSessionNotification.Call(hwnd, uintptr(NOTIFY_FOR_THIS_SESSION))
	return r != 0
}

// UnregisterSessionNotification 注销 WTS 会话事件通知。
func UnregisterSessionNotification(hwnd uintptr) {
	_, _, _ = procWTSUnRegisterSessionNotification.Call(hwnd)
}

// CreateSolidBrush 创建纯色画刷。
func CreateSolidBrush(bgr uint32) uintptr {
	h, _, _ := procCreateSolidBrush.Call(uintptr(bgr))
	return h
}

// DeleteObject 删除 GDI 对象。
func DeleteObject(h uintptr) {
	if h != 0 {
		_, _, _ = procDeleteObject.Call(h)
	}
}

// BeginPaintSolid 以纯色填充 WM_PAINT 区域（供合成测试窗口使用）。
func BeginPaintSolid(hwnd uintptr, bgr uint32) {
	var ps PAINTSTRUCT
	hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	if hdc != 0 {
		brush := CreateSolidBrush(bgr)
		if brush != 0 {
			_, _, _ = procFillRect.Call(hdc, uintptr(unsafe.Pointer(&ps.RcPaint)), brush)
			DeleteObject(brush)
		}
		_, _, _ = procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	}
}

// CaptureScreenRectRGB 通过屏幕 BitBlt 采样指定矩形的 BGRA 像素数组。
func CaptureScreenRectRGB(x, y, w, h int32) ([]uint32, error) {
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("invalid capture size %dx%d", w, h)
	}
	hdcScreen, _, _ := procGetDC.Call(0)
	if hdcScreen == 0 {
		return nil, fmt.Errorf("GetDC(0) failed")
	}
	defer procReleaseDC.Call(0, hdcScreen)

	hdcMem, _, _ := procCreateCompatibleDC.Call(hdcScreen)
	if hdcMem == 0 {
		return nil, fmt.Errorf("CreateCompatibleDC failed")
	}
	defer procDeleteDC.Call(hdcMem)

	bmi := BITMAPINFO{
		BmiHeader: BITMAPINFOHEADER{
			BiSize:        uint32(unsafe.Sizeof(BITMAPINFOHEADER{})),
			BiWidth:       w,
			BiHeight:      -h,
			BiPlanes:      1,
			BiBitCount:    32,
			BiCompression: BI_RGB,
		},
	}
	var bits unsafe.Pointer
	hBmp, _, _ := procCreateDIBSection.Call(
		hdcScreen,
		uintptr(unsafe.Pointer(&bmi)),
		uintptr(DIB_RGB_COLORS),
		uintptr(unsafe.Pointer(&bits)),
		0,
		0,
	)
	if hBmp == 0 || bits == nil {
		return nil, fmt.Errorf("CreateDIBSection failed")
	}
	defer procDeleteObject.Call(hBmp)

	oldObj, _, _ := procSelectObject.Call(hdcMem, hBmp)
	defer procSelectObject.Call(hdcMem, oldObj)

	ok, _, code := withLastErrorCleared(func() (uintptr, uintptr, error) {
		return procBitBlt.Call(
			hdcMem, 0, 0, uintptr(w), uintptr(h),
			hdcScreen, uintptr(int64(x)), uintptr(int64(y)),
			uintptr(SRCCOPY),
		)
	})
	if ok == 0 {
		return nil, fmt.Errorf("BitBlt failed with code %d", code)
	}
	_, _, _ = procGdiFlush.Call()
	src := unsafe.Slice((*uint32)(bits), int(w)*int(h))
	out := make([]uint32, len(src))
	copy(out, src)
	return out, nil
}

// CapturePrintWindowRGB 通过 PrintWindow 采样窗口内容（用于与 BitBlt 交叉核验）。
func CapturePrintWindowRGB(hwnd uintptr, w, h int32) ([]uint32, bool) {
	if w <= 0 || h <= 0 {
		return nil, false
	}
	hdcScreen, _, _ := procGetDC.Call(0)
	if hdcScreen == 0 {
		return nil, false
	}
	defer procReleaseDC.Call(0, hdcScreen)

	hdcMem, _, _ := procCreateCompatibleDC.Call(hdcScreen)
	if hdcMem == 0 {
		return nil, false
	}
	defer procDeleteDC.Call(hdcMem)

	bmi := BITMAPINFO{
		BmiHeader: BITMAPINFOHEADER{
			BiSize:        uint32(unsafe.Sizeof(BITMAPINFOHEADER{})),
			BiWidth:       w,
			BiHeight:      -h,
			BiPlanes:      1,
			BiBitCount:    32,
			BiCompression: BI_RGB,
		},
	}
	var bits unsafe.Pointer
	hBmp, _, _ := procCreateDIBSection.Call(
		hdcScreen,
		uintptr(unsafe.Pointer(&bmi)),
		uintptr(DIB_RGB_COLORS),
		uintptr(unsafe.Pointer(&bits)),
		0,
		0,
	)
	if hBmp == 0 || bits == nil {
		return nil, false
	}
	defer procDeleteObject.Call(hBmp)

	oldObj, _, _ := procSelectObject.Call(hdcMem, hBmp)
	defer procSelectObject.Call(hdcMem, oldObj)

	ok, _, _ := procPrintWindow.Call(hwnd, hdcMem, uintptr(PW_RENDERFULLCONTENT))
	if ok == 0 {
		return nil, false
	}
	_, _, _ = procGdiFlush.Call()
	src := unsafe.Slice((*uint32)(bits), int(w)*int(h))
	out := make([]uint32, len(src))
	copy(out, src)
	return out, true
}
