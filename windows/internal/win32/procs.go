package win32

import (
	"errors"
	"runtime"
	"syscall"
)

var (
	modUser32   = syscall.NewLazyDLL("user32.dll")
	modKernel32 = syscall.NewLazyDLL("kernel32.dll")
	modDwmapi   = syscall.NewLazyDLL("dwmapi.dll")
	modAdvapi32 = syscall.NewLazyDLL("advapi32.dll")
	modGdi32    = syscall.NewLazyDLL("gdi32.dll")
	modShell32  = syscall.NewLazyDLL("shell32.dll")
	modWtsapi32 = syscall.NewLazyDLL("wtsapi32.dll")

	// user32
	procEnumWindows                = modUser32.NewProc("EnumWindows")
	procIsWindow                   = modUser32.NewProc("IsWindow")
	procIsWindowVisible            = modUser32.NewProc("IsWindowVisible")
	procGetWindowThreadProcessId   = modUser32.NewProc("GetWindowThreadProcessId")
	procGetClassNameW              = modUser32.NewProc("GetClassNameW")
	procGetWindowTextW             = modUser32.NewProc("GetWindowTextW")
	procGetWindowRect              = modUser32.NewProc("GetWindowRect")
	procGetWindowLongPtrW          = modUser32.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtrW          = modUser32.NewProc("SetWindowLongPtrW")
	procSetWindowPos               = modUser32.NewProc("SetWindowPos")
	procShowWindow                 = modUser32.NewProc("ShowWindow")
	procShowWindowAsync            = modUser32.NewProc("ShowWindowAsync")
	procGetLayeredWindowAttributes = modUser32.NewProc("GetLayeredWindowAttributes")
	procSetLayeredWindowAttributes = modUser32.NewProc("SetLayeredWindowAttributes")
	procGetWindowRgn               = modUser32.NewProc("GetWindowRgn")
	procSetWindowRgn               = modUser32.NewProc("SetWindowRgn")
	procGetAncestor                = modUser32.NewProc("GetAncestor")
	procGetWindow                  = modUser32.NewProc("GetWindow")
	procSetWinEventHook            = modUser32.NewProc("SetWinEventHook")
	procUnhookWinEvent             = modUser32.NewProc("UnhookWinEvent")
	procRegisterClassExW           = modUser32.NewProc("RegisterClassExW")
	procCreateWindowExW            = modUser32.NewProc("CreateWindowExW")
	procDestroyWindow              = modUser32.NewProc("DestroyWindow")
	procDefWindowProcW             = modUser32.NewProc("DefWindowProcW")
	procPostMessageW               = modUser32.NewProc("PostMessageW")
	procPostQuitMessage            = modUser32.NewProc("PostQuitMessage")
	procPeekMessageW               = modUser32.NewProc("PeekMessageW")
	procTranslateMessage           = modUser32.NewProc("TranslateMessage")
	procDispatchMessageW           = modUser32.NewProc("DispatchMessageW")
	procMsgWaitForMultipleObjects  = modUser32.NewProc("MsgWaitForMultipleObjects")
	procRegisterWindowMessageW     = modUser32.NewProc("RegisterWindowMessageW")
	procChangeWindowMessageFilterEx = modUser32.NewProc("ChangeWindowMessageFilterEx")
	procRegisterHotKey             = modUser32.NewProc("RegisterHotKey")
	procUnregisterHotKey           = modUser32.NewProc("UnregisterHotKey")
	procSetTimer                   = modUser32.NewProc("SetTimer")
	procKillTimer                  = modUser32.NewProc("KillTimer")
	procCreatePopupMenu            = modUser32.NewProc("CreatePopupMenu")
	procAppendMenuW                = modUser32.NewProc("AppendMenuW")
	procDestroyMenu                = modUser32.NewProc("DestroyMenu")
	procTrackPopupMenu             = modUser32.NewProc("TrackPopupMenu")
	procGetCursorPos               = modUser32.NewProc("GetCursorPos")
	procSetForegroundWindow        = modUser32.NewProc("SetForegroundWindow")
	procLoadCursorW                = modUser32.NewProc("LoadCursorW")
	procCreateIconIndirect         = modUser32.NewProc("CreateIconIndirect")
	procDestroyIcon                = modUser32.NewProc("DestroyIcon")
	procGetSystemMetrics           = modUser32.NewProc("GetSystemMetrics")
	procUpdateWindow               = modUser32.NewProc("UpdateWindow")
	procBeginPaint                 = modUser32.NewProc("BeginPaint")
	procEndPaint                   = modUser32.NewProc("EndPaint")
	procFillRect                   = modUser32.NewProc("FillRect")
	procGetDC                      = modUser32.NewProc("GetDC")
	procReleaseDC                  = modUser32.NewProc("ReleaseDC")
	procPrintWindow                = modUser32.NewProc("PrintWindow")

	// kernel32
	procGetModuleHandleW           = modKernel32.NewProc("GetModuleHandleW")
	procGetCurrentProcess          = modKernel32.NewProc("GetCurrentProcess")
	procGetCurrentProcessId        = modKernel32.NewProc("GetCurrentProcessId")
	procOpenProcess                = modKernel32.NewProc("OpenProcess")
	procCloseHandle                = modKernel32.NewProc("CloseHandle")
	procGetProcessTimes            = modKernel32.NewProc("GetProcessTimes")
	procQueryFullProcessImageNameW = modKernel32.NewProc("QueryFullProcessImageNameW")
	procProcessIdToSessionId       = modKernel32.NewProc("ProcessIdToSessionId")
	procSetLastError               = modKernel32.NewProc("SetLastError")
	procLocalFree                  = modKernel32.NewProc("LocalFree")
	procCreateNamedPipeW           = modKernel32.NewProc("CreateNamedPipeW")
	procConnectNamedPipe           = modKernel32.NewProc("ConnectNamedPipe")
	procDisconnectNamedPipe        = modKernel32.NewProc("DisconnectNamedPipe")
	procCreateFileW                = modKernel32.NewProc("CreateFileW")
	procReadFile                   = modKernel32.NewProc("ReadFile")
	procWriteFile                  = modKernel32.NewProc("WriteFile")
	procCreateEventW               = modKernel32.NewProc("CreateEventW")
	procResetEvent                 = modKernel32.NewProc("ResetEvent")
	procWaitForSingleObject        = modKernel32.NewProc("WaitForSingleObject")
	procGetOverlappedResult        = modKernel32.NewProc("GetOverlappedResult")
	procCancelIoEx                 = modKernel32.NewProc("CancelIoEx")
	procGetNamedPipeClientProcessId = modKernel32.NewProc("GetNamedPipeClientProcessId")
	procCreateMutexW               = modKernel32.NewProc("CreateMutexW")
	procSetConsoleCtrlHandler      = modKernel32.NewProc("SetConsoleCtrlHandler")

	// dwmapi
	procDwmGetWindowAttribute = modDwmapi.NewProc("DwmGetWindowAttribute")
	procDwmFlush              = modDwmapi.NewProc("DwmFlush")

	// advapi32
	procOpenProcessToken                                     = modAdvapi32.NewProc("OpenProcessToken")
	procGetTokenInformation                                  = modAdvapi32.NewProc("GetTokenInformation")
	procConvertSidToStringSidW                               = modAdvapi32.NewProc("ConvertSidToStringSidW")
	procConvertStringSecurityDescriptorToSecurityDescriptorW = modAdvapi32.NewProc("ConvertStringSecurityDescriptorToSecurityDescriptorW")

	// gdi32
	procCreateRectRgn         = modGdi32.NewProc("CreateRectRgn")
	procGetRegionData         = modGdi32.NewProc("GetRegionData")
	procExtCreateRegion       = modGdi32.NewProc("ExtCreateRegion")
	procDeleteObject          = modGdi32.NewProc("DeleteObject")
	procCreateCompatibleDC    = modGdi32.NewProc("CreateCompatibleDC")
	procDeleteDC              = modGdi32.NewProc("DeleteDC")
	procCreateDIBSection      = modGdi32.NewProc("CreateDIBSection")
	procCreateBitmap          = modGdi32.NewProc("CreateBitmap")
	procCreateSolidBrush      = modGdi32.NewProc("CreateSolidBrush")
	procSelectObject          = modGdi32.NewProc("SelectObject")
	procBitBlt                = modGdi32.NewProc("BitBlt")
	procGdiFlush              = modGdi32.NewProc("GdiFlush")

	// shell32
	procShellNotifyIconW = modShell32.NewProc("Shell_NotifyIconW")
	procShellExecuteW    = modShell32.NewProc("ShellExecuteW")

	// wtsapi32
	procWTSRegisterSessionNotification   = modWtsapi32.NewProc("WTSRegisterSessionNotification")
	procWTSUnRegisterSessionNotification = modWtsapi32.NewProc("WTSUnRegisterSessionNotification")
)

// withLastErrorCleared 在锁定 OS 线程的前提下先清零 LastError 再调用目标 API，
// 确保精确获取 Win32 失败错误码（特别是 ERROR_ACCESS_DENIED = 5）。
func withLastErrorCleared(fn func() (uintptr, uintptr, error)) (uintptr, uintptr, uint32) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	_, _, _ = procSetLastError.Call(0)
	r1, r2, err := fn()
	if err == nil {
		return r1, r2, 0
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return r1, r2, uint32(errno)
	}
	return r1, r2, 0
}
