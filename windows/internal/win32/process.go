package win32

import (
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

// ProcessTokenInfo 保存进程的完整性级别与 UIAccess 标记。
type ProcessTokenInfo struct {
	IntegrityRID   uint32
	IntegrityLabel string
	UIAccess       bool
	Accessible     bool
	ErrorCode      uint32
}

// IntegrityLabelFromRID 将 Windows Mandatory Level RID 转换为可读名称。
func IntegrityLabelFromRID(rid uint32) string {
	switch {
	case rid >= SECURITY_MANDATORY_PROTECTED_RID:
		return "Protected"
	case rid >= SECURITY_MANDATORY_SYSTEM_RID:
		return "System"
	case rid >= SECURITY_MANDATORY_HIGH_RID:
		return "High"
	case rid >= SECURITY_MANDATORY_MEDIUM_RID+0x10:
		return "MediumPlus"
	case rid >= SECURITY_MANDATORY_MEDIUM_RID:
		return "Medium"
	case rid >= SECURITY_MANDATORY_LOW_RID:
		return "Low"
	default:
		return "Untrusted"
	}
}

// CurrentPID 返回当前进程 ID。
func CurrentPID() uint32 {
	r, _, _ := procGetCurrentProcessId.Call()
	return uint32(r)
}

// CurrentSessionID 返回当前进程所属 Windows SessionId。
func CurrentSessionID() (uint32, error) {
	var sid uint32
	r, _, err := procProcessIdToSessionId.Call(uintptr(CurrentPID()), uintptr(unsafe.Pointer(&sid)))
	if r == 0 {
		return 0, fmt.Errorf("ProcessIdToSessionId failed: %w", err)
	}
	return sid, nil
}

// CurrentUserSID 返回当前进程用户的字符串 SID（例如 S-1-5-21-...）。
func CurrentUserSID() (string, error) {
	var hToken uintptr
	hProc, _, _ := procGetCurrentProcess.Call()
	r, _, err := procOpenProcessToken.Call(hProc, uintptr(TOKEN_QUERY), uintptr(unsafe.Pointer(&hToken)))
	if r == 0 {
		return "", fmt.Errorf("OpenProcessToken failed: %w", err)
	}
	defer procCloseHandle.Call(hToken)

	var needed uint32
	_, _, _ = procGetTokenInformation.Call(hToken, uintptr(TokenUser), 0, 0, uintptr(unsafe.Pointer(&needed)))
	if needed == 0 {
		return "", fmt.Errorf("GetTokenInformation(TokenUser) returned zero length")
	}
	buf := make([]byte, needed)
	r, _, err = procGetTokenInformation.Call(
		hToken,
		uintptr(TokenUser),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(needed),
		uintptr(unsafe.Pointer(&needed)),
	)
	if r == 0 {
		return "", fmt.Errorf("GetTokenInformation(TokenUser) failed: %w", err)
	}
	tu := (*TOKEN_USER)(unsafe.Pointer(&buf[0]))
	sidStr, err := sidPtrToString(tu.User.Sid)
	runtime.KeepAlive(buf)
	if err != nil {
		return "", err
	}
	return sidStr, nil
}

func sidPtrToString(sid uintptr) (string, error) {
	var strPtr *uint16
	r, _, err := procConvertSidToStringSidW.Call(sid, uintptr(unsafe.Pointer(&strPtr)))
	if r == 0 || strPtr == nil {
		return "", fmt.Errorf("ConvertSidToStringSidW failed: %w", err)
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(strPtr)))
	n := 0
	for {
		c := *(*uint16)(unsafe.Add(unsafe.Pointer(strPtr), uintptr(n)*2))
		if c == 0 {
			break
		}
		n++
	}
	return syscall.UTF16ToString(unsafe.Slice(strPtr, n)), nil
}

// QueryProcessCreationTime 读取进程创建时间 FILETIME（100ns 单位，防 PID/HWND 复用）。
func QueryProcessCreationTime(pid uint32) (uint64, uint32) {
	if pid == 0 {
		return 0, ERROR_INVALID_HANDLE
	}
	hProc, _, code := withLastErrorCleared(func() (uintptr, uintptr, error) {
		return procOpenProcess.Call(uintptr(PROCESS_QUERY_LIMITED_INFORMATION), 0, uintptr(pid))
	})
	if hProc == 0 {
		return 0, code
	}
	defer procCloseHandle.Call(hProc)
	var ct, et, kt, ut FILETIME
	r, _, code := withLastErrorCleared(func() (uintptr, uintptr, error) {
		return procGetProcessTimes.Call(
			hProc,
			uintptr(unsafe.Pointer(&ct)),
			uintptr(unsafe.Pointer(&et)),
			uintptr(unsafe.Pointer(&kt)),
			uintptr(unsafe.Pointer(&ut)),
		)
	})
	if r == 0 {
		return 0, code
	}
	return ct.Uint64(), ERROR_SUCCESS
}

// QueryProcessImagePath 读取进程完整可执行文件路径（仅需 PROCESS_QUERY_LIMITED_INFORMATION）。
func QueryProcessImagePath(pid uint32) (string, uint32) {
	if pid == 0 {
		return "", ERROR_INVALID_HANDLE
	}
	hProc, _, code := withLastErrorCleared(func() (uintptr, uintptr, error) {
		return procOpenProcess.Call(uintptr(PROCESS_QUERY_LIMITED_INFORMATION), 0, uintptr(pid))
	})
	if hProc == 0 {
		return "", code
	}
	defer procCloseHandle.Call(hProc)

	size := uint32(1024)
	for range 3 {
		buf := make([]uint16, size)
		n := size
		r, _, errCode := withLastErrorCleared(func() (uintptr, uintptr, error) {
			return procQueryFullProcessImageNameW.Call(hProc, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)))
		})
		if r != 0 {
			return syscall.UTF16ToString(buf[:n]), ERROR_SUCCESS
		}
		if errCode == 122 { // ERROR_INSUFFICIENT_BUFFER
			size *= 2
			continue
		}
		return "", errCode
	}
	return "", 122
}

// QueryProcessTokenInfo 读取目标进程的完整性级别与 TokenUIAccess 状态。
func QueryProcessTokenInfo(pid uint32) ProcessTokenInfo {
	var hProc uintptr
	var errCode uint32
	if pid == CurrentPID() {
		hProc, _, _ = procGetCurrentProcess.Call()
	} else {
		hProc, _, errCode = withLastErrorCleared(func() (uintptr, uintptr, error) {
			return procOpenProcess.Call(uintptr(PROCESS_QUERY_LIMITED_INFORMATION), 0, uintptr(pid))
		})
		if hProc == 0 {
			return ProcessTokenInfo{Accessible: false, ErrorCode: errCode, IntegrityLabel: "Unknown"}
		}
		defer procCloseHandle.Call(hProc)
	}

	var hToken uintptr
	r, _, code := withLastErrorCleared(func() (uintptr, uintptr, error) {
		return procOpenProcessToken.Call(hProc, uintptr(TOKEN_QUERY), uintptr(unsafe.Pointer(&hToken)))
	})
	if r == 0 {
		return ProcessTokenInfo{Accessible: false, ErrorCode: code, IntegrityLabel: "Unknown"}
	}
	defer procCloseHandle.Call(hToken)

	info := ProcessTokenInfo{Accessible: true, IntegrityLabel: "Unknown"}

	// TokenUIAccess
	var uiAccess uint32
	var retLen uint32
	r, _, _ = procGetTokenInformation.Call(
		hToken,
		uintptr(TokenUIAccess),
		uintptr(unsafe.Pointer(&uiAccess)),
		uintptr(unsafe.Sizeof(uiAccess)),
		uintptr(unsafe.Pointer(&retLen)),
	)
	if r != 0 {
		info.UIAccess = uiAccess != 0
	}

	// TokenIntegrityLevel
	retLen = 0
	_, _, _ = procGetTokenInformation.Call(hToken, uintptr(TokenIntegrityLevel), 0, 0, uintptr(unsafe.Pointer(&retLen)))
	if retLen > 0 {
		buf := make([]byte, retLen)
		r, _, _ = procGetTokenInformation.Call(
			hToken,
			uintptr(TokenIntegrityLevel),
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(retLen),
			uintptr(unsafe.Pointer(&retLen)),
		)
		if r != 0 {
			tml := (*TOKEN_MANDATORY_LABEL)(unsafe.Pointer(&buf[0]))
			if tml.Label.Sid != 0 {
				// 使用 ConvertSidToStringSidW 解析 S-1-16-<RID>，规避对原始指针的 unsafe 算术转换。
				if sidStr, err := sidPtrToString(tml.Label.Sid); err == nil {
					if idx := strings.LastIndexByte(sidStr, '-'); idx >= 0 && idx+1 < len(sidStr) {
						if rid, parseErr := strconv.ParseUint(sidStr[idx+1:], 10, 32); parseErr == nil {
							info.IntegrityRID = uint32(rid)
							info.IntegrityLabel = IntegrityLabelFromRID(uint32(rid))
						}
					}
				}
			}
			runtime.KeepAlive(buf)
		}
	}
	return info
}

// CreatePipeSecurityDescriptor 构造仅允许 SYSTEM 与当前用户 SID 完全访问的 DACL。
// 调用方须在使用完毕后调用 LocalFree(sd)。
func CreatePipeSecurityDescriptor(userSID string) (uintptr, error) {
	if !strings.HasPrefix(userSID, "S-") {
		return 0, fmt.Errorf("invalid user SID: %q", userSID)
	}
	sddl := fmt.Sprintf("D:P(A;;GA;;;SY)(A;;GA;;;%s)", userSID)
	sddlPtr, err := syscall.UTF16PtrFromString(sddl)
	if err != nil {
		return 0, err
	}
	var sd uintptr
	var sdSize uint32
	r, _, errno := procConvertStringSecurityDescriptorToSecurityDescriptorW.Call(
		uintptr(unsafe.Pointer(sddlPtr)),
		uintptr(SDDL_REVISION_1),
		uintptr(unsafe.Pointer(&sd)),
		uintptr(unsafe.Pointer(&sdSize)),
	)
	if r == 0 || sd == 0 {
		return 0, fmt.Errorf("ConvertStringSecurityDescriptorToSecurityDescriptorW failed: %w", errno)
	}
	return sd, nil
}

// LocalFree 释放由 Win32 LocalAlloc 系列函数分配的内存。
func LocalFree(ptr uintptr) {
	if ptr != 0 {
		_, _, _ = procLocalFree.Call(ptr)
	}
}

// CloseHandle 关闭内核句柄。
func CloseHandle(h uintptr) {
	if h != 0 && h != ^uintptr(0) {
		_, _, _ = procCloseHandle.Call(h)
	}
}

// CreateSingleInstanceMutex 创建或打开命名互斥体，返回 (handle, alreadyExists, error)。
func CreateSingleInstanceMutex(name string) (uintptr, bool, error) {
	ptr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return 0, false, err
	}
	h, _, code := withLastErrorCleared(func() (uintptr, uintptr, error) {
		return procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(ptr)))
	})
	if h == 0 {
		return 0, false, fmt.Errorf("CreateMutexW(%s) failed with code %d", name, code)
	}
	return h, code == ERROR_ALREADY_EXISTS, nil
}

// OpenNamedPipeServer 创建支持异步超时、拒绝远程客户端且带 DACL 的命名管道实例。
func OpenNamedPipeServer(pipeName string, sd uintptr, firstInstance bool) (uintptr, error) {
	namePtr, err := syscall.UTF16PtrFromString(pipeName)
	if err != nil {
		return 0, err
	}
	openMode := PIPE_ACCESS_DUPLEX | FILE_FLAG_OVERLAPPED
	if firstInstance {
		openMode |= FILE_FLAG_FIRST_PIPE_INST
	}
	pipeMode := PIPE_TYPE_BYTE | PIPE_READMODE_BYTE | PIPE_WAIT | PIPE_REJECT_REMOTE_CLIENTS
	var sa *SECURITY_ATTRIBUTES
	if sd != 0 {
		sa = &SECURITY_ATTRIBUTES{
			NLength:              uint32(unsafe.Sizeof(SECURITY_ATTRIBUTES{})),
			LpSecurityDescriptor: sd,
			BInheritHandle:       0,
		}
	}
	h, _, code := withLastErrorCleared(func() (uintptr, uintptr, error) {
		return procCreateNamedPipeW.Call(
			uintptr(unsafe.Pointer(namePtr)),
			uintptr(openMode),
			uintptr(pipeMode),
			uintptr(PIPE_UNLIMITED_INSTANCES),
			65536,
			65536,
			2000,
			uintptr(unsafe.Pointer(sa)),
		)
	})
	if h == ^uintptr(0) || h == 0 {
		return 0, fmt.Errorf("CreateNamedPipeW failed with code %d", code)
	}
	return h, nil
}

// ConnectNamedPipeOverlapped 发起异步管道等待连接。
func ConnectNamedPipeOverlapped(hPipe uintptr, ol *OVERLAPPED) (bool, uint32) {
	r, _, code := withLastErrorCleared(func() (uintptr, uintptr, error) {
		return procConnectNamedPipe.Call(hPipe, uintptr(unsafe.Pointer(ol)))
	})
	if r != 0 {
		return true, ERROR_SUCCESS
	}
	return false, code
}

// CancelAndWaitOverlapped 取消挂起的异步 IO 并同步等待内核停止引用 OVERLAPPED 结构体，
// 防止函数返回后栈上 OVERLAPPED 悬垂被内核写入。
func CancelAndWaitOverlapped(h uintptr, ol *OVERLAPPED) {
	_, _, _ = procCancelIoEx.Call(h, uintptr(unsafe.Pointer(ol)))
	var ignored uint32
	_, _, _ = procGetOverlappedResult.Call(h, uintptr(unsafe.Pointer(ol)), uintptr(unsafe.Pointer(&ignored)), 1)
}

// DisconnectNamedPipe 断开客户端管道连接。
func DisconnectNamedPipe(hPipe uintptr) {
	_, _, _ = procDisconnectNamedPipe.Call(hPipe)
}

// OpenNamedPipeClient 打开客户端管道句柄（异步模式以便支持读写超时）。
func OpenNamedPipeClient(pipeName string) (uintptr, uint32) {
	namePtr, err := syscall.UTF16PtrFromString(pipeName)
	if err != nil {
		return 0, ERROR_INVALID_HANDLE
	}
	h, _, code := withLastErrorCleared(func() (uintptr, uintptr, error) {
		return procCreateFileW.Call(
			uintptr(unsafe.Pointer(namePtr)),
			uintptr(GENERIC_READ|GENERIC_WRITE),
			0,
			0,
			uintptr(OPEN_EXISTING),
			uintptr(FILE_FLAG_OVERLAPPED),
			0,
		)
	})
	if h == ^uintptr(0) || h == 0 {
		return 0, code
	}
	return h, ERROR_SUCCESS
}

// CreateManualEvent 创建手动重置的未激发内核事件对象。
func CreateManualEvent() (uintptr, error) {
	h, _, code := withLastErrorCleared(func() (uintptr, uintptr, error) {
		return procCreateEventW.Call(0, 1, 0, 0)
	})
	if h == 0 {
		return 0, fmt.Errorf("CreateEventW failed with code %d", code)
	}
	return h, nil
}

// ResetEvent 重置事件状态。
func ResetEvent(ev uintptr) {
	_, _, _ = procResetEvent.Call(ev)
}

// WaitForSingleObject 等待单个内核对象。
func WaitForSingleObject(h uintptr, timeoutMs uint32) uint32 {
	r, _, _ := procWaitForSingleObject.Call(h, uintptr(timeoutMs))
	return uint32(r)
}

// ReadFileOverlapped 读取命名管道（带超时保护，绝不阻塞死锁）。
func ReadFileOverlapped(h uintptr, buf []byte, ol *OVERLAPPED, timeoutMs uint32) (int, uint32) {
	ResetEvent(ol.HEvent)
	ol.Internal, ol.InternalHigh, ol.Offset, ol.OffsetHigh = 0, 0, 0, 0
	var read uint32
	r, _, code := withLastErrorCleared(func() (uintptr, uintptr, error) {
		return procReadFile.Call(
			h,
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(len(buf)),
			uintptr(unsafe.Pointer(&read)),
			uintptr(unsafe.Pointer(ol)),
		)
	})
	if r != 0 {
		runtime.KeepAlive(buf)
		runtime.KeepAlive(ol)
		return int(read), ERROR_SUCCESS
	}
	if code != ERROR_IO_PENDING {
		runtime.KeepAlive(buf)
		runtime.KeepAlive(ol)
		return 0, code
	}
	w := WaitForSingleObject(ol.HEvent, timeoutMs)
	if w != WAIT_OBJECT_0 {
		CancelAndWaitOverlapped(h, ol)
		runtime.KeepAlive(buf)
		runtime.KeepAlive(ol)
		return 0, ERROR_TIMEOUT
	}
	r, _, code = withLastErrorCleared(func() (uintptr, uintptr, error) {
		return procGetOverlappedResult.Call(h, uintptr(unsafe.Pointer(ol)), uintptr(unsafe.Pointer(&read)), 0)
	})
	runtime.KeepAlive(buf)
	runtime.KeepAlive(ol)
	if r == 0 {
		return 0, code
	}
	return int(read), ERROR_SUCCESS
}

// WriteFileOverlapped 写入命名管道（带超时保护）。
func WriteFileOverlapped(h uintptr, data []byte, ol *OVERLAPPED, timeoutMs uint32) (int, uint32) {
	if len(data) == 0 {
		return 0, ERROR_SUCCESS
	}
	ResetEvent(ol.HEvent)
	ol.Internal, ol.InternalHigh, ol.Offset, ol.OffsetHigh = 0, 0, 0, 0
	var written uint32
	r, _, code := withLastErrorCleared(func() (uintptr, uintptr, error) {
		return procWriteFile.Call(
			h,
			uintptr(unsafe.Pointer(&data[0])),
			uintptr(len(data)),
			uintptr(unsafe.Pointer(&written)),
			uintptr(unsafe.Pointer(ol)),
		)
	})
	if r != 0 {
		runtime.KeepAlive(data)
		runtime.KeepAlive(ol)
		return int(written), ERROR_SUCCESS
	}
	if code != ERROR_IO_PENDING {
		runtime.KeepAlive(data)
		runtime.KeepAlive(ol)
		return 0, code
	}
	w := WaitForSingleObject(ol.HEvent, timeoutMs)
	if w != WAIT_OBJECT_0 {
		CancelAndWaitOverlapped(h, ol)
		runtime.KeepAlive(data)
		runtime.KeepAlive(ol)
		return 0, ERROR_TIMEOUT
	}
	r, _, code = withLastErrorCleared(func() (uintptr, uintptr, error) {
		return procGetOverlappedResult.Call(h, uintptr(unsafe.Pointer(ol)), uintptr(unsafe.Pointer(&written)), 0)
	})
	runtime.KeepAlive(data)
	runtime.KeepAlive(ol)
	if r == 0 {
		return 0, code
	}
	return int(written), ERROR_SUCCESS
}

// GetNamedPipeClientProcessId 读取管道客户端 PID，失败返回 0。
func GetNamedPipeClientProcessId(hPipe uintptr) uint32 {
	var pid uint32
	r, _, _ := procGetNamedPipeClientProcessId.Call(hPipe, uintptr(unsafe.Pointer(&pid)))
	if r == 0 {
		return 0
	}
	return pid
}

// ShellOpen 通过 ShellExecuteW 打开文件夹或文件（不弹出控制台）。
func ShellOpen(target string) error {
	verb, _ := syscall.UTF16PtrFromString("open")
	file, err := syscall.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	r, _, _ := procShellExecuteW.Call(0, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(file)), 0, 0, 1)
	if r <= 32 {
		return fmt.Errorf("ShellExecuteW failed with code %d", r)
	}
	return nil
}

// 确保 procSetConsoleCtrlHandler 可供未来扩展引用，避免未使用报警。
var _ = procSetConsoleCtrlHandler
