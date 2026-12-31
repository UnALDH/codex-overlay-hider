package win32

import (
	"fmt"
	"syscall"
	"unsafe"
)

const (
	hkeyCurrentUser uintptr = 0x80000001
	keyRead         uint32  = 0x20019
	keyWrite        uint32  = 0x20006
	regSZ           uint32  = 1
)

var (
	procRegOpenKeyExW     = modAdvapi32.NewProc("RegOpenKeyExW")
	procRegQueryValueExW  = modAdvapi32.NewProc("RegQueryValueExW")
	procRegSetValueExW    = modAdvapi32.NewProc("RegSetValueExW")
	procRegDeleteValueW   = modAdvapi32.NewProc("RegDeleteValueW")
	procRegCloseKey       = modAdvapi32.NewProc("RegCloseKey")
)

const runSubKey = `Software\Microsoft\Windows\CurrentVersion\Run`

// GetAutostartCommand 读取 HKCU Run 项中指定名称的自启命令。
func GetAutostartCommand(appName string) (string, bool) {
	subPtr, _ := syscall.UTF16PtrFromString(runSubKey)
	var hKey uintptr
	r, _, _ := procRegOpenKeyExW.Call(hkeyCurrentUser, uintptr(unsafe.Pointer(subPtr)), 0, uintptr(keyRead), uintptr(unsafe.Pointer(&hKey)))
	if r != 0 {
		return "", false
	}
	defer procRegCloseKey.Call(hKey)

	valPtr, _ := syscall.UTF16PtrFromString(appName)
	var valType uint32
	var dataLen uint32
	r, _, _ = procRegQueryValueExW.Call(hKey, uintptr(unsafe.Pointer(valPtr)), 0, uintptr(unsafe.Pointer(&valType)), 0, uintptr(unsafe.Pointer(&dataLen)))
	if r != 0 || dataLen == 0 || valType != regSZ {
		return "", false
	}
	buf := make([]uint16, (dataLen+1)/2)
	r, _, _ = procRegQueryValueExW.Call(
		hKey,
		uintptr(unsafe.Pointer(valPtr)),
		0,
		uintptr(unsafe.Pointer(&valType)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&dataLen)),
	)
	if r != 0 {
		return "", false
	}
	return syscall.UTF16ToString(buf), true
}

// SetAutostartCommand 在 HKCU Run 项写入或移除开机自启命令。
func SetAutostartCommand(appName, command string, enabled bool) error {
	subPtr, _ := syscall.UTF16PtrFromString(runSubKey)
	var hKey uintptr
	r, _, _ := procRegOpenKeyExW.Call(hkeyCurrentUser, uintptr(unsafe.Pointer(subPtr)), 0, uintptr(keyWrite), uintptr(unsafe.Pointer(&hKey)))
	if r != 0 {
		return fmt.Errorf("RegOpenKeyExW failed with code %d", r)
	}
	defer procRegCloseKey.Call(hKey)

	valPtr, _ := syscall.UTF16PtrFromString(appName)
	if !enabled {
		r, _, _ = procRegDeleteValueW.Call(hKey, uintptr(unsafe.Pointer(valPtr)))
		if r != 0 && r != ERROR_FILE_NOT_FOUND {
			return fmt.Errorf("RegDeleteValueW failed with code %d", r)
		}
		return nil
	}
	data, err := syscall.UTF16FromString(command)
	if err != nil {
		return err
	}
	byteLen := uint32(len(data) * 2)
	r, _, _ = procRegSetValueExW.Call(
		hKey,
		uintptr(unsafe.Pointer(valPtr)),
		0,
		uintptr(regSZ),
		uintptr(unsafe.Pointer(&data[0])),
		uintptr(byteLen),
	)
	if r != 0 {
		return fmt.Errorf("RegSetValueExW failed with code %d", r)
	}
	return nil
}
