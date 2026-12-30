"""Win32 / GDI / Shell / Kernel 常量、ctypes 绑定与基础窗口查询辅助。"""

from __future__ import annotations

import ctypes
import ctypes.wintypes as wt
import os
import sys
import time
from dataclasses import dataclass
from typing import Dict, Optional, Tuple

# ---------------------------------------------------------------------------
# Win32 常量
# ---------------------------------------------------------------------------
PROCESS_QUERY_LIMITED_INFORMATION = 0x1000

GWL_STYLE = -16
GWL_EXSTYLE = -20

WS_CAPTION = 0x00C00000
WS_THICKFRAME = 0x00040000
WS_EX_TOPMOST = 0x00000008
WS_EX_TRANSPARENT = 0x00000020
WS_EX_TOOLWINDOW = 0x00000080
WS_EX_LAYERED = 0x00080000
WS_EX_NOREDIRECTIONBITMAP = 0x00200000
WS_EX_NOACTIVATE = 0x08000000

RGN_ERROR = 0
NULLREGION = 1

LWA_ALPHA = 0x00000002
SW_HIDE = 0
SW_SHOWNOACTIVATE = 4

EVENT_SYSTEM_FOREGROUND = 0x0003
EVENT_OBJECT_CREATE = 0x8000
EVENT_OBJECT_DESTROY = 0x8001
EVENT_OBJECT_SHOW = 0x8002
EVENT_OBJECT_HIDE = 0x8003
EVENT_OBJECT_REORDER = 0x8004
EVENT_OBJECT_LOCATIONCHANGE = 0x800B
WINEVENT_OUTOFCONTEXT = 0x0000
WINEVENT_SKIPOWNPROCESS = 0x0002

OBJID_WINDOW = 0
PM_REMOVE = 0x0001

# 窗口消息
WM_DESTROY = 0x0002
WM_CLOSE = 0x0010
WM_QUIT = 0x0012
WM_DISPLAYCHANGE = 0x007E
WM_COMMAND = 0x0111
WM_LBUTTONUP = 0x0202
WM_RBUTTONUP = 0x0205
WM_DPICHANGED = 0x02E0
WM_HOTKEY = 0x0312
WM_APP = 0x8000
WM_TRAYICON = WM_APP + 101

# 托盘常量
NIM_ADD = 0x00000000
NIM_MODIFY = 0x00000001
NIM_DELETE = 0x00000002
NIF_MESSAGE = 0x00000001
NIF_ICON = 0x00000002
NIF_TIP = 0x00000004
NIF_INFO = 0x00000010
NIIF_WARNING = 0x00000002
NIIF_INFO = 0x00000001

# 菜单常量
MF_STRING = 0x00000000
MF_GRAYED = 0x00000001
MF_CHECKED = 0x00000008
MF_SEPARATOR = 0x00000800
TPM_RETURNCMD = 0x0100
TPM_NONOTIFY = 0x0080
TPM_BOTTOMALIGN = 0x0020
TPM_RIGHTBUTTON = 0x0002

# 热键修饰符
MOD_ALT = 0x0001
MOD_CONTROL = 0x0002
MOD_SHIFT = 0x0004
MOD_WIN = 0x0008
MOD_NOREPEAT = 0x4000
ERROR_HOTKEY_ALREADY_REGISTERED = 1409

# 单实例 / 错误码
ERROR_ALREADY_EXISTS = 183
ERROR_BROKEN_PIPE = 109
ERROR_PIPE_BUSY = 231
ERROR_NO_DATA = 232
ERROR_PIPE_CONNECTED = 535

# DPI 感知
DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = ctypes.c_void_p(-4)

# 命名管道
PIPE_ACCESS_DUPLEX = 0x00000003
PIPE_TYPE_BYTE = 0x00000000
PIPE_READMODE_BYTE = 0x00000000
PIPE_WAIT = 0x00000000
PIPE_UNLIMITED_INSTANCES = 255
GENERIC_READ = 0x80000000
GENERIC_WRITE = 0x40000000
OPEN_EXISTING = 3
INVALID_HANDLE_VALUE = ctypes.c_void_p(-1).value


# ---------------------------------------------------------------------------
# 数据结构
# ---------------------------------------------------------------------------
@dataclass
class WindowInfo:
    hwnd: int
    pid: int
    process_name: str
    class_name: str
    title: str
    visible: bool
    ex_style: int
    rect: Tuple[int, int, int, int]
    style: int = 0

    @property
    def width(self) -> int:
        return self.rect[2] - self.rect[0]

    @property
    def height(self) -> int:
        return self.rect[3] - self.rect[1]


@dataclass
class SavedState:
    hwnd: int
    pid: int
    had_alpha: bool = False
    orig_alpha: int = 255
    orig_flags: int = 0
    orig_color_key: int = 0
    layered_unsupported: bool = False
    added_layered: bool = False
    orig_ex_style: int = 0
    applied_alpha: bool = False
    applied_rgn: bool = False
    applied_hide: bool = False
    last_rect: Tuple[int, int, int, int] = (0, 0, 0, 0)
    last_ex_style: int = 0
    last_visible: bool = False
    last_aggressive: bool = False
    last_apply_ts: float = 0.0


# ---------------------------------------------------------------------------
# Win32 结构体与回调签名
# ---------------------------------------------------------------------------
IS_WINDOWS = sys.platform == "win32"

if IS_WINDOWS:
    user32 = ctypes.windll.user32
    kernel32 = ctypes.windll.kernel32
    gdi32 = ctypes.windll.gdi32
    shell32 = ctypes.windll.shell32

    LRESULT = ctypes.c_ssize_t
    WPARAM = wt.WPARAM
    LPARAM = wt.LPARAM
    HCURSOR = wt.HANDLE
    HBRUSH = wt.HANDLE

    WINEVENTPROC = ctypes.WINFUNCTYPE(
        None,
        wt.HANDLE,
        wt.DWORD,
        wt.HWND,
        wt.LONG,
        wt.LONG,
        wt.DWORD,
        wt.DWORD,
    )
    ENUMWINDOWSPROC = ctypes.WINFUNCTYPE(wt.BOOL, wt.HWND, wt.LPARAM)
    WNDPROC = ctypes.WINFUNCTYPE(LRESULT, wt.HWND, wt.UINT, WPARAM, LPARAM)

    class WNDCLASSEXW(ctypes.Structure):
        _fields_ = [
            ("cbSize", wt.UINT),
            ("style", wt.UINT),
            ("lpfnWndProc", WNDPROC),
            ("cbClsExtra", ctypes.c_int),
            ("cbWndExtra", ctypes.c_int),
            ("hInstance", wt.HINSTANCE),
            ("hIcon", wt.HICON),
            ("hCursor", HCURSOR),
            ("hbrBackground", HBRUSH),
            ("lpszMenuName", wt.LPCWSTR),
            ("lpszClassName", wt.LPCWSTR),
            ("hIconSm", wt.HICON),
        ]

    class GUID(ctypes.Structure):
        _fields_ = [
            ("Data1", wt.DWORD),
            ("Data2", wt.WORD),
            ("Data3", wt.WORD),
            ("Data4", ctypes.c_ubyte * 8),
        ]

    class NOTIFYICONDATAW(ctypes.Structure):
        _fields_ = [
            ("cbSize", wt.DWORD),
            ("hWnd", wt.HWND),
            ("uID", wt.UINT),
            ("uFlags", wt.UINT),
            ("uCallbackMessage", wt.UINT),
            ("hIcon", wt.HICON),
            ("szTip", wt.WCHAR * 128),
            ("dwState", wt.DWORD),
            ("dwStateMask", wt.DWORD),
            ("szInfo", wt.WCHAR * 256),
            ("uTimeoutOrVersion", wt.UINT),
            ("szInfoTitle", wt.WCHAR * 64),
            ("dwInfoFlags", wt.DWORD),
            ("guidItem", GUID),
            ("hBalloonIcon", wt.HICON),
        ]

    class ICONINFO(ctypes.Structure):
        _fields_ = [
            ("fIcon", wt.BOOL),
            ("xHotspot", wt.DWORD),
            ("yHotspot", wt.DWORD),
            ("hbmMask", wt.HBITMAP),
            ("hbmColor", wt.HBITMAP),
        ]

    # user32 绑定
    user32.EnumWindows.argtypes = [ENUMWINDOWSPROC, wt.LPARAM]
    user32.EnumWindows.restype = wt.BOOL
    user32.IsWindow.argtypes = [wt.HWND]
    user32.IsWindow.restype = wt.BOOL
    user32.IsWindowVisible.argtypes = [wt.HWND]
    user32.IsWindowVisible.restype = wt.BOOL
    user32.GetWindowThreadProcessId.argtypes = [wt.HWND, ctypes.POINTER(wt.DWORD)]
    user32.GetWindowThreadProcessId.restype = wt.DWORD
    user32.GetClassNameW.argtypes = [wt.HWND, wt.LPWSTR, ctypes.c_int]
    user32.GetClassNameW.restype = ctypes.c_int
    user32.GetWindowTextW.argtypes = [wt.HWND, wt.LPWSTR, ctypes.c_int]
    user32.GetWindowTextW.restype = ctypes.c_int
    user32.GetWindowRect.argtypes = [wt.HWND, ctypes.POINTER(wt.RECT)]
    user32.GetWindowRect.restype = wt.BOOL

    if ctypes.sizeof(ctypes.c_void_p) == 8:
        user32.GetWindowLongPtrW.argtypes = [wt.HWND, ctypes.c_int]
        user32.GetWindowLongPtrW.restype = ctypes.c_ssize_t
        get_window_long_ptr = user32.GetWindowLongPtrW
        user32.SetWindowLongPtrW.argtypes = [wt.HWND, ctypes.c_int, ctypes.c_ssize_t]
        user32.SetWindowLongPtrW.restype = ctypes.c_ssize_t
        set_window_long_ptr = user32.SetWindowLongPtrW
    else:
        user32.GetWindowLongW.argtypes = [wt.HWND, ctypes.c_int]
        user32.GetWindowLongW.restype = ctypes.c_long
        get_window_long_ptr = user32.GetWindowLongW
        user32.SetWindowLongW.argtypes = [wt.HWND, ctypes.c_int, ctypes.c_long]
        user32.SetWindowLongW.restype = ctypes.c_long
        set_window_long_ptr = user32.SetWindowLongW

    user32.SetLayeredWindowAttributes.argtypes = [wt.HWND, wt.COLORREF, wt.BYTE, wt.DWORD]
    user32.SetLayeredWindowAttributes.restype = wt.BOOL
    user32.GetLayeredWindowAttributes.argtypes = [
        wt.HWND,
        ctypes.POINTER(wt.COLORREF),
        ctypes.POINTER(wt.BYTE),
        ctypes.POINTER(wt.DWORD),
    ]
    user32.GetLayeredWindowAttributes.restype = wt.BOOL
    user32.SetWindowRgn.argtypes = [wt.HWND, wt.HRGN, wt.BOOL]
    user32.SetWindowRgn.restype = ctypes.c_int
    user32.GetWindowRgn.argtypes = [wt.HWND, wt.HRGN]
    user32.GetWindowRgn.restype = ctypes.c_int
    user32.ShowWindow.argtypes = [wt.HWND, ctypes.c_int]
    user32.ShowWindow.restype = wt.BOOL
    user32.SetWinEventHook.argtypes = [
        wt.DWORD,
        wt.DWORD,
        wt.HMODULE,
        WINEVENTPROC,
        wt.DWORD,
        wt.DWORD,
        wt.DWORD,
    ]
    user32.SetWinEventHook.restype = wt.HANDLE
    user32.UnhookWinEvent.argtypes = [wt.HANDLE]
    user32.UnhookWinEvent.restype = wt.BOOL
    user32.PeekMessageW.argtypes = [ctypes.POINTER(wt.MSG), wt.HWND, wt.UINT, wt.UINT, wt.UINT]
    user32.PeekMessageW.restype = wt.BOOL
    user32.TranslateMessage.argtypes = [ctypes.POINTER(wt.MSG)]
    user32.TranslateMessage.restype = wt.BOOL
    user32.DispatchMessageW.argtypes = [ctypes.POINTER(wt.MSG)]
    user32.DispatchMessageW.restype = LRESULT
    user32.DefWindowProcW.argtypes = [wt.HWND, wt.UINT, WPARAM, LPARAM]
    user32.DefWindowProcW.restype = LRESULT
    user32.RegisterClassExW.argtypes = [ctypes.POINTER(WNDCLASSEXW)]
    user32.RegisterClassExW.restype = wt.ATOM
    user32.UnregisterClassW.argtypes = [wt.LPCWSTR, wt.HINSTANCE]
    user32.UnregisterClassW.restype = wt.BOOL
    user32.CreateWindowExW.argtypes = [
        wt.DWORD,
        wt.LPCWSTR,
        wt.LPCWSTR,
        wt.DWORD,
        ctypes.c_int,
        ctypes.c_int,
        ctypes.c_int,
        ctypes.c_int,
        wt.HWND,
        wt.HMENU,
        wt.HINSTANCE,
        ctypes.c_void_p,
    ]
    user32.CreateWindowExW.restype = wt.HWND
    user32.DestroyWindow.argtypes = [wt.HWND]
    user32.DestroyWindow.restype = wt.BOOL
    user32.RegisterWindowMessageW.argtypes = [wt.LPCWSTR]
    user32.RegisterWindowMessageW.restype = wt.UINT
    user32.CreatePopupMenu.argtypes = []
    user32.CreatePopupMenu.restype = wt.HMENU
    user32.AppendMenuW.argtypes = [wt.HMENU, wt.UINT, ctypes.c_size_t, wt.LPCWSTR]
    user32.AppendMenuW.restype = wt.BOOL
    user32.DestroyMenu.argtypes = [wt.HMENU]
    user32.DestroyMenu.restype = wt.BOOL
    user32.GetCursorPos.argtypes = [ctypes.POINTER(wt.POINT)]
    user32.GetCursorPos.restype = wt.BOOL
    user32.SetForegroundWindow.argtypes = [wt.HWND]
    user32.SetForegroundWindow.restype = wt.BOOL
    user32.TrackPopupMenu.argtypes = [
        wt.HMENU,
        wt.UINT,
        ctypes.c_int,
        ctypes.c_int,
        ctypes.c_int,
        wt.HWND,
        ctypes.POINTER(wt.RECT),
    ]
    user32.TrackPopupMenu.restype = wt.UINT
    user32.PostMessageW.argtypes = [wt.HWND, wt.UINT, WPARAM, LPARAM]
    user32.PostMessageW.restype = wt.BOOL
    user32.RegisterHotKey.argtypes = [wt.HWND, ctypes.c_int, wt.UINT, wt.UINT]
    user32.RegisterHotKey.restype = wt.BOOL
    user32.UnregisterHotKey.argtypes = [wt.HWND, ctypes.c_int]
    user32.UnregisterHotKey.restype = wt.BOOL
    user32.CreateIconIndirect.argtypes = [ctypes.POINTER(ICONINFO)]
    user32.CreateIconIndirect.restype = wt.HICON
    user32.DestroyIcon.argtypes = [wt.HICON]
    user32.DestroyIcon.restype = wt.BOOL

    # gdi32 绑定
    gdi32.CreateRectRgn.argtypes = [ctypes.c_int, ctypes.c_int, ctypes.c_int, ctypes.c_int]
    gdi32.CreateRectRgn.restype = wt.HRGN
    gdi32.GetRgnBox.argtypes = [wt.HRGN, ctypes.POINTER(wt.RECT)]
    gdi32.GetRgnBox.restype = ctypes.c_int
    gdi32.DeleteObject.argtypes = [wt.HGDIOBJ]
    gdi32.DeleteObject.restype = wt.BOOL
    gdi32.CreateBitmap.argtypes = [
        ctypes.c_int,
        ctypes.c_int,
        wt.UINT,
        wt.UINT,
        ctypes.c_void_p,
    ]
    gdi32.CreateBitmap.restype = wt.HBITMAP

    # shell32 绑定
    shell32.Shell_NotifyIconW.argtypes = [wt.DWORD, ctypes.POINTER(NOTIFYICONDATAW)]
    shell32.Shell_NotifyIconW.restype = wt.BOOL

    # kernel32 绑定
    kernel32.GetModuleHandleW.argtypes = [wt.LPCWSTR]
    kernel32.GetModuleHandleW.restype = wt.HMODULE
    kernel32.GetCurrentProcessId.argtypes = []
    kernel32.GetCurrentProcessId.restype = wt.DWORD
    kernel32.ProcessIdToSessionId.argtypes = [wt.DWORD, ctypes.POINTER(wt.DWORD)]
    kernel32.ProcessIdToSessionId.restype = wt.BOOL
    kernel32.OpenProcess.argtypes = [wt.DWORD, wt.BOOL, wt.DWORD]
    kernel32.OpenProcess.restype = wt.HANDLE
    kernel32.QueryFullProcessImageNameW.argtypes = [
        wt.HANDLE,
        wt.DWORD,
        wt.LPWSTR,
        ctypes.POINTER(wt.DWORD),
    ]
    kernel32.QueryFullProcessImageNameW.restype = wt.BOOL
    kernel32.CloseHandle.argtypes = [wt.HANDLE]
    kernel32.CloseHandle.restype = wt.BOOL
    kernel32.CreateMutexW.argtypes = [ctypes.c_void_p, wt.BOOL, wt.LPCWSTR]
    kernel32.CreateMutexW.restype = wt.HANDLE
    kernel32.GetLastError.argtypes = []
    kernel32.GetLastError.restype = wt.DWORD
    kernel32.CreateNamedPipeW.argtypes = [
        wt.LPCWSTR,
        wt.DWORD,
        wt.DWORD,
        wt.DWORD,
        wt.DWORD,
        wt.DWORD,
        wt.DWORD,
        ctypes.c_void_p,
    ]
    kernel32.CreateNamedPipeW.restype = wt.HANDLE
    kernel32.ConnectNamedPipe.argtypes = [wt.HANDLE, ctypes.c_void_p]
    kernel32.ConnectNamedPipe.restype = wt.BOOL
    kernel32.DisconnectNamedPipe.argtypes = [wt.HANDLE]
    kernel32.DisconnectNamedPipe.restype = wt.BOOL
    kernel32.FlushFileBuffers.argtypes = [wt.HANDLE]
    kernel32.FlushFileBuffers.restype = wt.BOOL
    kernel32.CreateFileW.argtypes = [
        wt.LPCWSTR,
        wt.DWORD,
        wt.DWORD,
        ctypes.c_void_p,
        wt.DWORD,
        wt.DWORD,
        wt.HANDLE,
    ]
    kernel32.CreateFileW.restype = wt.HANDLE
    kernel32.ReadFile.argtypes = [
        wt.HANDLE,
        ctypes.c_void_p,
        wt.DWORD,
        ctypes.POINTER(wt.DWORD),
        ctypes.c_void_p,
    ]
    kernel32.ReadFile.restype = wt.BOOL
    kernel32.WriteFile.argtypes = [
        wt.HANDLE,
        ctypes.c_void_p,
        wt.DWORD,
        ctypes.POINTER(wt.DWORD),
        ctypes.c_void_p,
    ]
    kernel32.WriteFile.restype = wt.BOOL
    kernel32.WaitNamedPipeW.argtypes = [wt.LPCWSTR, wt.DWORD]
    kernel32.WaitNamedPipeW.restype = wt.BOOL


# ---------------------------------------------------------------------------
# 辅助函数
# ---------------------------------------------------------------------------
_pid_name_cache: Dict[int, Tuple[float, str]] = {}
_CACHE_TTL_SEC = 5.0
_CACHE_MAX_AGE_SEC = 30.0


def init_dpi_awareness() -> str:
    """初始化 Per-Monitor V2 DPI 感知（失败则逐级回退，不抛异常）。"""
    if not IS_WINDOWS:
        return "unsupported"
    try:
        fn = getattr(user32, "SetProcessDpiAwarenessContext", None)
        if fn is not None:
            fn.argtypes = [ctypes.c_void_p]
            fn.restype = wt.BOOL
            if fn(DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2):
                return "per_monitor_v2"
    except Exception:
        pass
    try:
        shcore = ctypes.windll.shcore
        shcore.SetProcessDpiAwareness.argtypes = [ctypes.c_int]
        shcore.SetProcessDpiAwareness.restype = wt.LONG
        if shcore.SetProcessDpiAwareness(2) == 0:
            return "per_monitor"
    except Exception:
        pass
    try:
        user32.SetProcessDPIAware.argtypes = []
        user32.SetProcessDPIAware.restype = wt.BOOL
        if user32.SetProcessDPIAware():
            return "system"
    except Exception:
        pass
    return "unaware"


def get_session_id() -> int:
    """获取当前 Windows 会话 ID，用于隔离 Mutex 与命名管道。"""
    if not IS_WINDOWS:
        return 0
    sid = wt.DWORD(0)
    if kernel32.ProcessIdToSessionId(kernel32.GetCurrentProcessId(), ctypes.byref(sid)):
        return int(sid.value)
    return 0


def get_last_error() -> int:
    if not IS_WINDOWS:
        return 0
    return int(kernel32.GetLastError())


def is_empty_region(hwnd: int) -> Optional[bool]:
    """检测窗口当前真实裁剪区域是否为空 (0x0)。

    返回 True 表示为空区域；False 表示非空或未设置自定义区域；None 表示检测失败。
    """
    if not IS_WINDOWS or not hwnd or not user32.IsWindow(hwnd):
        return None
    rgn = gdi32.CreateRectRgn(0, 0, 0, 0)
    if not rgn:
        return None
    try:
        rgn_type = user32.GetWindowRgn(hwnd, rgn)
        if rgn_type == RGN_ERROR:
            return False
        if rgn_type == NULLREGION:
            return True
        rect = wt.RECT()
        box_type = gdi32.GetRgnBox(rgn, ctypes.byref(rect))
        if box_type == NULLREGION:
            return True
        return (rect.right - rect.left) <= 0 or (rect.bottom - rect.top) <= 0
    finally:
        gdi32.DeleteObject(rgn)


def cleanup_pid_cache(max_age_sec: float = _CACHE_MAX_AGE_SEC) -> int:
    """淘汰过期的 PID 进程名缓存项，避免长期运行缓慢泄漏。"""
    now = time.monotonic()
    expired = [pid for pid, (ts, _) in _pid_name_cache.items() if (now - ts) >= max_age_sec]
    for pid in expired:
        _pid_name_cache.pop(pid, None)
    return len(expired)


def get_process_name(pid: int) -> str:
    if not IS_WINDOWS or pid <= 0:
        return ""
    now = time.monotonic()
    cached = _pid_name_cache.get(pid)
    if cached and (now - cached[0]) < _CACHE_TTL_SEC:
        return cached[1]

    name = ""
    h_proc = kernel32.OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION, False, pid)
    if h_proc:
        try:
            buf_len = wt.DWORD(1024)
            buf = ctypes.create_unicode_buffer(buf_len.value)
            if kernel32.QueryFullProcessImageNameW(h_proc, 0, buf, ctypes.byref(buf_len)):
                name = os.path.basename(buf.value).lower()
        finally:
            kernel32.CloseHandle(h_proc)

    _pid_name_cache[pid] = (now, name)
    return name


def get_window_pid(hwnd: int) -> int:
    if not IS_WINDOWS or not hwnd or not user32.IsWindow(hwnd):
        return 0
    pid_dw = wt.DWORD(0)
    user32.GetWindowThreadProcessId(hwnd, ctypes.byref(pid_dw))
    return int(pid_dw.value)


def get_window_info(hwnd: int) -> Optional[WindowInfo]:
    if not IS_WINDOWS or not hwnd or not user32.IsWindow(hwnd):
        return None
    pid = get_window_pid(hwnd)
    if not pid:
        return None

    proc_name = get_process_name(pid)
    cls_buf = ctypes.create_unicode_buffer(256)
    user32.GetClassNameW(hwnd, cls_buf, 256)
    txt_buf = ctypes.create_unicode_buffer(256)
    user32.GetWindowTextW(hwnd, txt_buf, 256)
    rect = wt.RECT()
    user32.GetWindowRect(hwnd, ctypes.byref(rect))
    visible = bool(user32.IsWindowVisible(hwnd))
    ex_style = int(get_window_long_ptr(hwnd, GWL_EXSTYLE))
    style = int(get_window_long_ptr(hwnd, GWL_STYLE))

    return WindowInfo(
        hwnd=int(hwnd),
        pid=pid,
        process_name=proc_name,
        class_name=cls_buf.value,
        title=txt_buf.value,
        visible=visible,
        ex_style=ex_style,
        style=style,
        rect=(rect.left, rect.top, rect.right, rect.bottom),
    )


def create_status_icon(enabled: bool, size: int = 16) -> int:
    """使用纯 GDI 生成 16x16 状态托盘图标（零第三方依赖）。

    enabled=True: 亮蓝色实心圆点（带深蓝描边）
    enabled=False: 灰色空心圆环/暗灰圆点（已暂停）
    """
    if not IS_WINDOWS:
        return 0

    pixels = (ctypes.c_uint32 * (size * size))()
    mask_stride = ((size + 15) // 16) * 2
    mask = (ctypes.c_ubyte * (mask_stride * size))()

    if enabled:
        fill = 0xFF2B8CFF  # BGRA: 亮蓝 (ARGB 0xFF2B8CFF)
        border = 0xFF104080
        inner = 0xFF7EC0FF
    else:
        fill = 0xFF8C96A0
        border = 0xFF4A525A
        inner = 0xFFC2C8CE

    cx = (size - 1) / 2.0
    cy = (size - 1) / 2.0
    r_outer = size * 0.44
    r_border = size * 0.34
    r_inner = size * 0.14

    for y in range(size):
        for x in range(size):
            dx = x - cx
            dy = y - cy
            dist = (dx * dx + dy * dy) ** 0.5
            idx = y * size + x
            if dist <= r_outer:
                if dist >= r_border:
                    pixels[idx] = border
                elif dist <= r_inner:
                    pixels[idx] = inner
                else:
                    pixels[idx] = fill
            else:
                pixels[idx] = 0x00000000
                # AND 掩码置 1 表示透明像素
                mask[y * mask_stride + (x >> 3)] |= 0x80 >> (x & 7)

    hbm_color = gdi32.CreateBitmap(size, size, 1, 32, pixels)
    hbm_mask = gdi32.CreateBitmap(size, size, 1, 1, mask)
    if not hbm_color or not hbm_mask:
        if hbm_color:
            gdi32.DeleteObject(hbm_color)
        if hbm_mask:
            gdi32.DeleteObject(hbm_mask)
        return 0

    ii = ICONINFO()
    ii.fIcon = True
    ii.xHotspot = 0
    ii.yHotspot = 0
    ii.hbmMask = hbm_mask
    ii.hbmColor = hbm_color
    hicon = user32.CreateIconIndirect(ctypes.byref(ii))
    gdi32.DeleteObject(hbm_color)
    gdi32.DeleteObject(hbm_mask)
    return int(hicon) if hicon else 0
