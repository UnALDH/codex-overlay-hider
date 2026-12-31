package win32

import (
	"syscall"
	"unsafe"
)

type RECT struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

type POINT struct {
	X int32
	Y int32
}

type MSG struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      POINT
}

type WNDCLASSEXW struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

type PAINTSTRUCT struct {
	HDC         uintptr
	FErase      int32
	RcPaint     RECT
	FRestore    int32
	FIncUpdate  int32
	RgbReserved [32]byte
}

type NOTIFYICONDATAW struct {
	CbSize           uint32
	HWnd             uintptr
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            uintptr
	SzTip            [128]uint16
	DwState          uint32
	DwStateMask      uint32
	SzInfo           [256]uint16
	UVersion         uint32
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
	GuidItem         [16]byte
	HBalloonIcon     uintptr
}

type ICONINFO struct {
	FIcon    int32
	XHotspot uint32
	YHotspot uint32
	HbmMask  uintptr
	HbmColor uintptr
}

type BITMAPINFOHEADER struct {
	BiSize          uint32
	BiWidth         int32
	BiHeight        int32
	BiPlanes        uint16
	BiBitCount      uint16
	BiCompression   uint32
	BiSizeImage     uint32
	BiXPelsPerMeter int32
	BiYPelsPerMeter int32
	BiClrUsed       uint32
	BiClrImportant  uint32
}

type BITMAPINFO struct {
	BmiHeader BITMAPINFOHEADER
	BmiColors [1]uint32
}

type FILETIME struct {
	DwLowDateTime  uint32
	DwHighDateTime uint32
}

func (ft FILETIME) Uint64() uint64 {
	return uint64(ft.DwHighDateTime)<<32 | uint64(ft.DwLowDateTime)
}

type SECURITY_ATTRIBUTES struct {
	NLength              uint32
	LpSecurityDescriptor uintptr
	BInheritHandle       int32
}

type OVERLAPPED struct {
	Internal     uintptr
	InternalHigh uintptr
	Offset       uint32
	OffsetHigh   uint32
	HEvent       uintptr
}

type TOKEN_USER struct {
	User SID_AND_ATTRIBUTES
}

type TOKEN_MANDATORY_LABEL struct {
	Label SID_AND_ATTRIBUTES
}

type SID_AND_ATTRIBUTES struct {
	Sid        uintptr
	Attributes uint32
}

type CHANGEFILTERSTRUCT struct {
	CbSize    uint32
	ExtStatus uint32
}

type RGNDATAHEADER struct {
	DwSize   uint32
	IType    uint32
	NCount   uint32
	NRgnSize uint32
	RcBound  RECT
}

// StringToUTF16Slice 将 Go 字符串安全拷贝至定长 UTF-16 数组并确保以 0 结尾。
func StringToUTF16Slice(dst []uint16, s string) {
	if len(dst) == 0 {
		return
	}
	u16, err := syscall.UTF16FromString(s)
	if err != nil {
		dst[0] = 0
		return
	}
	if len(u16) > len(dst) {
		copy(dst, u16[:len(dst)-1])
		dst[len(dst)-1] = 0
		return
	}
	copy(dst, u16)
}

// UTF16PtrString 安全读取以 0 结尾的 UTF-16 字符串。
func UTF16PtrString(buf []uint16) string {
	return syscall.UTF16ToString(buf)
}

// PtrToBytes 不发生逃逸地将结构体指针视为 unsafe.Pointer。
func SizeOfNotifyIconData() uint32 {
	return uint32(unsafe.Sizeof(NOTIFYICONDATAW{}))
}
