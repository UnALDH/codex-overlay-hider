"""codex-overlay-hider: 零侵入隐藏 Codex Computer Use 的蓝色边框与虚拟鼠标覆盖层。

完全不修改 Codex 或 codex-computer-use.exe 的任何文件、能力与逻辑，
仅通过标准 Win32 窗口 API（SetWindowRgn / SetLayeredWindowAttributes / 可选 ShowWindow）
在运行时将属于 codex-computer-use.exe 的覆盖层窗口隐藏起来。

使用示例:
    python hider.py --list          # 查看当前检测到的 codex-computer-use 窗口
    python hider.py                 # 启动实时监控（默认模式: rgn+alpha）
    python hider.py --aggressive    # 强力模式（额外调用 ShowWindow(SW_HIDE)）
    python hider.py --restore       # 恢复当前被隐藏的窗口
"""

from __future__ import annotations

import argparse
import ctypes
import ctypes.wintypes as wt
import os
import signal
import sys
import time
from dataclasses import dataclass
from typing import Dict, List, Optional, Set, Tuple

# ---------------------------------------------------------------------------
# Win32 常量
# ---------------------------------------------------------------------------
PROCESS_QUERY_LIMITED_INFORMATION = 0x1000

GWL_EXSTYLE = -20
WS_EX_TOPMOST = 0x00000008
WS_EX_TRANSPARENT = 0x00000020
WS_EX_TOOLWINDOW = 0x00000080
WS_EX_LAYERED = 0x00080000
WS_EX_NOACTIVATE = 0x08000000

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
WM_QUIT = 0x0012
PM_REMOVE = 0x0001

DEFAULT_PROCESS_NAME = "codex-computer-use.exe"
KNOWN_CURSOR_CLASS = "CodexComputerUseCursorOverlay"

# ---------------------------------------------------------------------------
# Win32 API 绑定
# ---------------------------------------------------------------------------
user32 = ctypes.windll.user32
kernel32 = ctypes.windll.kernel32
gdi32 = ctypes.windll.gdi32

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
else:
    user32.GetWindowLongW.argtypes = [wt.HWND, ctypes.c_int]
    user32.GetWindowLongW.restype = ctypes.c_long
    get_window_long_ptr = user32.GetWindowLongW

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
user32.DispatchMessageW.restype = ctypes.c_ssize_t

gdi32.CreateRectRgn.argtypes = [ctypes.c_int, ctypes.c_int, ctypes.c_int, ctypes.c_int]
gdi32.CreateRectRgn.restype = wt.HRGN

gdi32.DeleteObject.argtypes = [wt.HGDIOBJ]
gdi32.DeleteObject.restype = wt.BOOL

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

ERROR_ALREADY_EXISTS = 183


# ---------------------------------------------------------------------------
# 数据结构与辅助函数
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

    @property
    def width(self) -> int:
        return self.rect[2] - self.rect[0]

    @property
    def height(self) -> int:
        return self.rect[3] - self.rect[1]


@dataclass
class SavedState:
    hwnd: int
    had_alpha: bool = False
    orig_alpha: int = 255
    orig_flags: int = 0
    orig_color_key: int = 0
    applied_rgn: bool = False
    applied_hide: bool = False


_pid_name_cache: Dict[int, Tuple[float, str]] = {}
_CACHE_TTL_SEC = 5.0


def get_process_name(pid: int) -> str:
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


def get_window_info(hwnd: int) -> Optional[WindowInfo]:
    if not hwnd or not user32.IsWindow(hwnd):
        return None
    pid_dw = wt.DWORD(0)
    user32.GetWindowThreadProcessId(hwnd, ctypes.byref(pid_dw))
    pid = pid_dw.value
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

    return WindowInfo(
        hwnd=int(hwnd),
        pid=pid,
        process_name=proc_name,
        class_name=cls_buf.value,
        title=txt_buf.value,
        visible=visible,
        ex_style=ex_style,
        rect=(rect.left, rect.top, rect.right, rect.bottom),
    )


def is_overlay_candidate(info: WindowInfo, target_process: str, match_all_visible: bool = False) -> bool:
    if info.process_name != target_process.lower():
        return False

    # 1. 已知虚拟鼠标覆盖层类名
    if info.class_name == KNOWN_CURSOR_CLASS:
        return True

    if not info.visible:
        return False

    if match_all_visible:
        return True

    # 2. 覆盖层窗口典型扩展样式特征（蓝框 / 状态胶囊 / 透明鼠标穿透层）
    overlay_style_mask = (
        WS_EX_TOPMOST
        | WS_EX_LAYERED
        | WS_EX_TRANSPARENT
        | WS_EX_TOOLWINDOW
        | WS_EX_NOACTIVATE
    )
    if (info.ex_style & overlay_style_mask) and info.width > 0 and info.height > 0:
        return True

    return False


# ---------------------------------------------------------------------------
# 核心隐藏器
# ---------------------------------------------------------------------------
class OverlayHider:
    def __init__(
        self,
        target_process: str = DEFAULT_PROCESS_NAME,
        aggressive: bool = False,
        match_all_visible: bool = False,
        quiet: bool = False,
    ) -> None:
        self.target_process = target_process.lower()
        self.aggressive = aggressive
        self.match_all_visible = match_all_visible
        self.quiet = quiet
        self.saved_states: Dict[int, SavedState] = {}
        self.running = True
        self._hook_handles: List[int] = []
        self._callback_ref: Optional[WINEVENTPROC] = None

    def log(self, msg: str) -> None:
        if not self.quiet:
            ts = time.strftime("%H:%M:%S")
            print(f"[{ts}] {msg}", flush=True)

    def hide_window(self, info: WindowInfo) -> bool:
        hwnd = info.hwnd
        state = self.saved_states.get(hwnd)
        is_new = state is None
        if state is None:
            state = SavedState(hwnd=hwnd)
            # 记录原本的分层透明度
            if info.ex_style & WS_EX_LAYERED:
                ck = wt.COLORREF(0)
                alpha = wt.BYTE(255)
                flags = wt.DWORD(0)
                if user32.GetLayeredWindowAttributes(
                    hwnd, ctypes.byref(ck), ctypes.byref(alpha), ctypes.byref(flags)
                ):
                    state.had_alpha = True
                    state.orig_color_key = int(ck.value)
                    state.orig_alpha = int(alpha.value)
                    state.orig_flags = int(flags.value)
            self.saved_states[hwnd] = state

        changed = False

        # 策略 1: 如果是分层窗口，将 Alpha 置为 0（不破坏 IsWindowVisible 状态）
        if info.ex_style & WS_EX_LAYERED:
            if user32.SetLayeredWindowAttributes(hwnd, 0, 0, LWA_ALPHA):
                changed = True

        # 策略 2: 将窗口裁剪区域设为空 (0x0)，对 DirectComposition / 边框同样生效
        rgn = gdi32.CreateRectRgn(0, 0, 0, 0)
        if rgn:
            res = user32.SetWindowRgn(hwnd, rgn, True)
            if res != 0:
                # 成功后 rgn 所有权归系统，不要 DeleteObject
                state.applied_rgn = True
                changed = True
            else:
                gdi32.DeleteObject(rgn)

        # 策略 3（可选强力模式）: 直接隐藏窗口
        if self.aggressive and info.visible:
            user32.ShowWindow(hwnd, SW_HIDE)
            state.applied_hide = True
            changed = True

        if is_new and changed:
            self.log(
                f"已隐藏 HWND=0x{hwnd:X} PID={info.pid} CLS='{info.class_name}' "
                f"EX=0x{info.ex_style:X} SIZE={info.width}x{info.height}"
            )
        return changed

    def restore_window(self, hwnd: int) -> None:
        state = self.saved_states.pop(hwnd, None)
        if not state or not user32.IsWindow(hwnd):
            return

        if state.applied_rgn:
            user32.SetWindowRgn(hwnd, None, True)

        if state.had_alpha:
            user32.SetLayeredWindowAttributes(
                hwnd, state.orig_color_key, state.orig_alpha, state.orig_flags or LWA_ALPHA
            )
        else:
            info = get_window_info(hwnd)
            if info and (info.ex_style & WS_EX_LAYERED):
                user32.SetLayeredWindowAttributes(hwnd, 0, 255, LWA_ALPHA)

        if state.applied_hide:
            user32.ShowWindow(hwnd, SW_SHOWNOACTIVATE)

        self.log(f"已恢复 HWND=0x{hwnd:X}")

    def restore_all(self) -> None:
        for hwnd in list(self.saved_states.keys()):
            self.restore_window(hwnd)

    def cleanup_dead_windows(self) -> None:
        dead = [hwnd for hwnd in self.saved_states if not user32.IsWindow(hwnd)]
        for hwnd in dead:
            self.saved_states.pop(hwnd, None)

    def handle_hwnd(self, hwnd: int) -> None:
        info = get_window_info(hwnd)
        if not info:
            return
        if is_overlay_candidate(info, self.target_process, self.match_all_visible):
            self.hide_window(info)

    def enum_windows(self, only_target: bool = True) -> List[WindowInfo]:
        results: List[WindowInfo] = []

        @ENUMWINDOWSPROC
        def cb(hwnd: int, lparam: int) -> bool:
            info = get_window_info(hwnd)
            if info and (not only_target or info.process_name == self.target_process):
                results.append(info)
            return True

        user32.EnumWindows(cb, 0)
        return results

    def scan_once(self) -> int:
        hidden_count = 0
        for info in self.enum_windows(only_target=True):
            if is_overlay_candidate(info, self.target_process, self.match_all_visible):
                if self.hide_window(info):
                    hidden_count += 1
        return hidden_count

    def _install_hooks(self) -> None:
        @WINEVENTPROC
        def on_event(
            h_hook: int,
            event: int,
            hwnd: int,
            id_object: int,
            id_child: int,
            dw_event_thread: int,
            dwms_event_time: int,
        ) -> None:
            if not hwnd or id_object != OBJID_WINDOW:
                return
            if event in (
                EVENT_OBJECT_CREATE,
                EVENT_OBJECT_SHOW,
                EVENT_OBJECT_REORDER,
                EVENT_OBJECT_LOCATIONCHANGE,
                EVENT_SYSTEM_FOREGROUND,
            ):
                self.handle_hwnd(hwnd)

        self._callback_ref = on_event
        flags = WINEVENT_OUTOFCONTEXT | WINEVENT_SKIPOWNPROCESS

        ranges = [
            (EVENT_SYSTEM_FOREGROUND, EVENT_SYSTEM_FOREGROUND),
            (EVENT_OBJECT_CREATE, EVENT_OBJECT_SHOW),
            (EVENT_OBJECT_REORDER, EVENT_OBJECT_REORDER),
            (EVENT_OBJECT_LOCATIONCHANGE, EVENT_OBJECT_LOCATIONCHANGE),
        ]
        for start, end in ranges:
            h = user32.SetWinEventHook(start, end, None, self._callback_ref, 0, 0, flags)
            if h:
                self._hook_handles.append(h)

    def _uninstall_hooks(self) -> None:
        for h in self._hook_handles:
            user32.UnhookWinEvent(h)
        self._hook_handles.clear()
        self._callback_ref = None

    def run(self, scan_interval_ms: int = 120) -> None:
        self.log(
            f"开始监听 '{self.target_process}' "
            f"(模式: {'强力 rgn+alpha+hide' if self.aggressive else '无痕 rgn+alpha'}, "
            f"兜底扫描: {scan_interval_ms}ms)"
        )
        self._install_hooks()
        self.scan_once()

        msg = wt.MSG()
        last_scan = time.monotonic()
        last_cleanup = time.monotonic()
        interval_sec = max(0.02, scan_interval_ms / 1000.0)

        try:
            while self.running:
                while user32.PeekMessageW(ctypes.byref(msg), None, 0, 0, PM_REMOVE):
                    if msg.message == WM_QUIT:
                        self.running = False
                        break
                    user32.TranslateMessage(ctypes.byref(msg))
                    user32.DispatchMessageW(ctypes.byref(msg))

                now = time.monotonic()
                if now - last_scan >= interval_sec:
                    self.scan_once()
                    last_scan = now

                if now - last_cleanup >= 2.0:
                    self.cleanup_dead_windows()
                    last_cleanup = now

                time.sleep(0.015)
        except KeyboardInterrupt:
            pass
        finally:
            self._uninstall_hooks()
            self.restore_all()
            self.log("已停止监听并恢复所有已记录窗口。")


def ensure_single_instance(mutex_name: str = "Local\\CodexOverlayHiderSingleton") -> Optional[int]:
    handle = kernel32.CreateMutexW(None, False, mutex_name)
    if handle and kernel32.GetLastError() == ERROR_ALREADY_EXISTS:
        kernel32.CloseHandle(handle)
        return None
    return handle


def cmd_list(target_process: str, match_all_visible: bool) -> int:
    hider = OverlayHider(target_process=target_process, match_all_visible=match_all_visible)
    wins = hider.enum_windows(only_target=True)
    if not wins:
        print(f"未找到进程 '{target_process}' 的顶层窗口（它当前可能未运行）。")
        return 0
    print(f"找到 {len(wins)} 个属于 '{target_process}' 的顶层窗口:")
    for w in wins:
        hit = is_overlay_candidate(w, target_process, match_all_visible)
        tag = "[匹配]" if hit else "[忽略]"
        print(
            f"  {tag} HWND=0x{w.hwnd:X} PID={w.pid} VIS={w.visible} "
            f"EX=0x{w.ex_style:X} SIZE={w.width}x{w.height} RECT={w.rect} "
            f"CLS='{w.class_name}' TXT='{w.title}'"
        )
    return 0


def main() -> int:
    parser = argparse.ArgumentParser(
        description="零侵入隐藏 Codex Computer Use 的蓝色边框与虚拟鼠标覆盖层"
    )
    parser.add_argument(
        "--process",
        default=DEFAULT_PROCESS_NAME,
        help=f"目标进程名（默认: {DEFAULT_PROCESS_NAME}）",
    )
    parser.add_argument(
        "--list",
        action="store_true",
        help="只列出当前检测到的目标进程窗口，不执行隐藏",
    )
    parser.add_argument(
        "--once",
        action="store_true",
        help="只扫描并隐藏一次后退出（不保持后台监听）",
    )
    parser.add_argument(
        "--restore",
        action="store_true",
        help="尝试恢复当前目标进程被裁剪/透明化的可见覆盖层窗口",
    )
    parser.add_argument(
        "--aggressive",
        action="store_true",
        help="强力模式：除置空区域与透明度归零外，还调用 ShowWindow(SW_HIDE)",
    )
    parser.add_argument(
        "--all-visible",
        action="store_true",
        help="匹配目标进程的所有可见顶层窗口（不仅限覆盖层样式）",
    )
    parser.add_argument(
        "--interval",
        type=int,
        default=120,
        help="兜底扫描间隔（毫秒，默认 120）",
    )
    parser.add_argument(
        "--quiet",
        action="store_true",
        help="静默模式（不打印日志）",
    )
    args = parser.parse_args()

    if args.list:
        return cmd_list(args.process, args.all_visible)

    if args.restore:
        hider = OverlayHider(
            target_process=args.process,
            match_all_visible=args.all_visible,
            quiet=args.quiet,
        )
        for info in hider.enum_windows(only_target=True):
            if info.class_name == KNOWN_CURSOR_CLASS or info.visible:
                user32.SetWindowRgn(info.hwnd, None, True)
                if info.ex_style & WS_EX_LAYERED:
                    user32.SetLayeredWindowAttributes(info.hwnd, 0, 255, LWA_ALPHA)
                if args.aggressive:
                    user32.ShowWindow(info.hwnd, SW_SHOWNOACTIVATE)
                hider.log(f"已尝试恢复 HWND=0x{info.hwnd:X} CLS='{info.class_name}'")
        return 0

    if args.once:
        hider = OverlayHider(
            target_process=args.process,
            aggressive=args.aggressive,
            match_all_visible=args.all_visible,
            quiet=args.quiet,
        )
        count = hider.scan_once()
        hider.log(f"单次扫描完成，处理了 {count} 个覆盖层窗口。")
        return 0

    mutex = ensure_single_instance()
    if mutex is None:
        if not args.quiet:
            print("codex-overlay-hider 已在运行中，跳过重复启动。")
        return 0

    hider = OverlayHider(
        target_process=args.process,
        aggressive=args.aggressive,
        match_all_visible=args.all_visible,
        quiet=args.quiet,
    )

    def handle_stop(signum, frame):
        hider.running = False

    signal.signal(signal.SIGINT, handle_stop)
    signal.signal(signal.SIGTERM, handle_stop)

    try:
        hider.run(scan_interval_ms=args.interval)
    finally:
        kernel32.CloseHandle(mutex)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
