"""纯 Win32 系统托盘图标与可选全局热键（Shell_NotifyIconW + RegisterHotKey，零第三方依赖）。"""

from __future__ import annotations

import ctypes
import ctypes.wintypes as wt
from typing import Callable, Optional, Tuple

from win32_api import (
    ERROR_HOTKEY_ALREADY_REGISTERED,
    IS_WINDOWS,
    MF_CHECKED,
    MF_GRAYED,
    MF_SEPARATOR,
    MF_STRING,
    MOD_ALT,
    MOD_CONTROL,
    MOD_NOREPEAT,
    MOD_SHIFT,
    MOD_WIN,
    NIF_ICON,
    NIF_INFO,
    NIF_MESSAGE,
    NIF_TIP,
    NIIF_WARNING,
    NIM_ADD,
    NIM_DELETE,
    NIM_MODIFY,
    TPM_BOTTOMALIGN,
    TPM_NONOTIFY,
    TPM_RETURNCMD,
    TPM_RIGHTBUTTON,
    WM_DESTROY,
    WM_DISPLAYCHANGE,
    WM_DPICHANGED,
    WM_HOTKEY,
    WM_LBUTTONUP,
    WM_RBUTTONUP,
    WM_TRAYICON,
    create_status_icon,
)

if IS_WINDOWS:
    from win32_api import NOTIFYICONDATAW, WNDCLASSEXW, WNDPROC, kernel32, shell32, user32

# 托盘菜单命令 ID
CMD_STATUS = 1000
CMD_TOGGLE = 1001
CMD_AGGRESSIVE = 1002
CMD_QUIT = 1003

HOTKEY_ID_TOGGLE = 1
_WINDOW_CLASS = "CodexOverlayHiderTrayMsgWindow"


def parse_hotkey(hotkey_str: str) -> Optional[Tuple[int, int]]:
    """将 'Ctrl+Alt+H' 解析为 (modifiers, vk_code)；无法解析时返回 None。"""
    text = (hotkey_str or "").strip()
    if not text:
        return None
    parts = [p.strip().upper() for p in text.split("+") if p.strip()]
    if not parts:
        return None

    mods = MOD_NOREPEAT
    key_token = parts[-1]
    for token in parts[:-1]:
        if token in ("CTRL", "CONTROL"):
            mods |= MOD_CONTROL
        elif token == "ALT":
            mods |= MOD_ALT
        elif token == "SHIFT":
            mods |= MOD_SHIFT
        elif token in ("WIN", "SUPER", "META"):
            mods |= MOD_WIN
        else:
            return None

    if len(key_token) == 1 and ("A" <= key_token <= "Z" or "0" <= key_token <= "9"):
        return (mods, ord(key_token))
    if key_token.startswith("F") and key_token[1:].isdigit():
        num = int(key_token[1:])
        if 1 <= num <= 24:
            return (mods, 0x6F + num)  # VK_F1 = 0x70
    return None


class TrayController:
    """管理隐藏消息窗口、托盘图标、右键菜单与全局热键；创建失败时优雅降级。"""

    def __init__(
        self,
        *,
        get_status: Callable[[], dict],
        on_toggle: Callable[[], None],
        on_toggle_aggressive: Callable[[], None],
        on_quit: Callable[[], None],
        on_display_change: Callable[[], None],
        log: Callable[[str], None],
        hotkey: str = "",
    ) -> None:
        self._get_status = get_status
        self._on_toggle = on_toggle
        self._on_toggle_aggressive = on_toggle_aggressive
        self._on_quit = on_quit
        self._on_display_change = on_display_change
        self._log = log
        self._hotkey_str = hotkey

        self.hwnd: int = 0
        self.active: bool = False
        self.hotkey_registered: bool = False
        self._wndproc_ref = None
        self._hinstance = 0
        self._taskbar_created_msg = 0
        self._icon_enabled: int = 0
        self._icon_paused: int = 0
        self._class_registered = False

    def start(self) -> bool:
        if not IS_WINDOWS:
            return False
        try:
            self._hinstance = kernel32.GetModuleHandleW(None)
            self._taskbar_created_msg = user32.RegisterWindowMessageW("TaskbarCreated")

            @WNDPROC
            def wndproc(hwnd: int, msg: int, wparam: int, lparam: int) -> int:
                return self._wndproc(hwnd, msg, wparam, lparam)

            self._wndproc_ref = wndproc

            wc = WNDCLASSEXW()
            wc.cbSize = ctypes.sizeof(WNDCLASSEXW)
            wc.lpfnWndProc = wndproc
            wc.hInstance = self._hinstance
            wc.lpszClassName = _WINDOW_CLASS

            atom = user32.RegisterClassExW(ctypes.byref(wc))
            if not atom:
                # 类可能已注册，仍尝试创建窗口
                pass
            else:
                self._class_registered = True

            hwnd = user32.CreateWindowExW(
                0,
                _WINDOW_CLASS,
                "CodexOverlayHider",
                0,
                0,
                0,
                0,
                0,
                None,
                None,
                self._hinstance,
                None,
            )
            if not hwnd:
                self._log("警告：托盘消息窗口创建失败，已降级为无托盘模式。")
                return False

            self.hwnd = int(hwnd)
            self._icon_enabled = create_status_icon(enabled=True)
            self._icon_paused = create_status_icon(enabled=False)

            if not self._add_tray_icon():
                self._log("警告：Shell_NotifyIconW 添加托盘图标失败，已降级为无托盘模式。")
                self._destroy_window_only()
                return False

            self.active = True
            self._try_register_hotkey()
            return True
        except Exception as exc:
            self._log(f"警告：托盘初始化异常（{exc}），已降级为无托盘模式。")
            self.stop()
            return False

    def _try_register_hotkey(self) -> None:
        if not self._hotkey_str or not self.hwnd:
            return
        parsed = parse_hotkey(self._hotkey_str)
        if not parsed:
            self._log(f"警告：无法解析全局热键 '{self._hotkey_str}'，已跳过注册。")
            return
        mods, vk = parsed
        ok = user32.RegisterHotKey(self.hwnd, HOTKEY_ID_TOGGLE, mods, vk)
        if ok:
            self.hotkey_registered = True
            self._log(f"已注册全局热键: {self._hotkey_str}")
        else:
            err = kernel32.GetLastError()
            if err == ERROR_HOTKEY_ALREADY_REGISTERED:
                msg = f"全局热键 {self._hotkey_str} 已被占用，可通过托盘或 CLI 切换。"
            else:
                msg = f"全局热键 {self._hotkey_str} 注册失败 (err={err})。"
            self._log(f"警告：{msg}")
            self.show_balloon("Codex Overlay Hider", msg, warning=True)

    def _make_nid(self) -> NOTIFYICONDATAW:
        st = self._get_status()
        enabled = bool(st.get("enabled", False))
        aggressive = bool(st.get("aggressive", False))
        hidden_count = int(st.get("hidden_count", 0))

        nid = NOTIFYICONDATAW()
        nid.cbSize = ctypes.sizeof(NOTIFYICONDATAW)
        nid.hWnd = self.hwnd
        nid.uID = 1
        nid.uFlags = NIF_MESSAGE | NIF_ICON | NIF_TIP
        nid.uCallbackMessage = WM_TRAYICON
        nid.hIcon = self._icon_enabled if enabled else self._icon_paused

        state_txt = "隐藏中" if enabled else "已暂停"
        mode_txt = " · 强力模式" if aggressive else ""
        tip = f"Codex Overlay Hider ({state_txt}{mode_txt} | 已隐藏 {hidden_count})"
        nid.szTip = tip[:127]
        return nid

    def _add_tray_icon(self) -> bool:
        nid = self._make_nid()
        return bool(shell32.Shell_NotifyIconW(NIM_ADD, ctypes.byref(nid)))

    def update(self) -> None:
        if not IS_WINDOWS or not self.active or not self.hwnd:
            return
        nid = self._make_nid()
        shell32.Shell_NotifyIconW(NIM_MODIFY, ctypes.byref(nid))

    def show_balloon(self, title: str, text: str, warning: bool = False) -> None:
        if not IS_WINDOWS or not self.active or not self.hwnd:
            return
        nid = self._make_nid()
        nid.uFlags |= NIF_INFO
        nid.szInfoTitle = title[:63]
        nid.szInfo = text[:255]
        nid.dwInfoFlags = NIIF_WARNING if warning else 0x00000001
        shell32.Shell_NotifyIconW(NIM_MODIFY, ctypes.byref(nid))

    def _show_context_menu(self) -> None:
        st = self._get_status()
        enabled = bool(st.get("enabled", False))
        aggressive = bool(st.get("aggressive", False))
        hidden_count = int(st.get("hidden_count", 0))
        hotkey_hint = f" ({self._hotkey_str})" if self.hotkey_registered else ""

        menu = user32.CreatePopupMenu()
        if not menu:
            return
        try:
            label = f"状态：{'隐藏中' if enabled else '已暂停'}（已隐藏 {hidden_count} 个）"
            user32.AppendMenuW(menu, MF_STRING | MF_GRAYED, CMD_STATUS, label)
            user32.AppendMenuW(menu, MF_SEPARATOR, 0, None)

            toggle_label = ("暂停隐藏（恢复显示）" if enabled else "开启隐藏") + hotkey_hint
            user32.AppendMenuW(menu, MF_STRING, CMD_TOGGLE, toggle_label)

            agg_flags = MF_STRING | (MF_CHECKED if aggressive else 0)
            user32.AppendMenuW(menu, agg_flags, CMD_AGGRESSIVE, "强力模式 (SW_HIDE)")

            user32.AppendMenuW(menu, MF_SEPARATOR, 0, None)
            user32.AppendMenuW(menu, MF_STRING, CMD_QUIT, "退出并恢复窗口")

            pt = wt.POINT()
            user32.GetCursorPos(ctypes.byref(pt))
            user32.SetForegroundWindow(self.hwnd)
            cmd = user32.TrackPopupMenu(
                menu,
                TPM_RETURNCMD | TPM_NONOTIFY | TPM_BOTTOMALIGN | TPM_RIGHTBUTTON,
                pt.x,
                pt.y,
                0,
                self.hwnd,
                None,
            )
            user32.PostMessageW(self.hwnd, 0, 0, 0)
        finally:
            user32.DestroyMenu(menu)

        if cmd == CMD_TOGGLE:
            self._on_toggle()
        elif cmd == CMD_AGGRESSIVE:
            self._on_toggle_aggressive()
        elif cmd == CMD_QUIT:
            self._on_quit()

    def _wndproc(self, hwnd: int, msg: int, wparam: int, lparam: int) -> int:
        try:
            if msg == WM_TRAYICON:
                evt = (lparam or 0) & 0xFFFF
                if evt == WM_LBUTTONUP:
                    self._on_toggle()
                    return 0
                if evt == WM_RBUTTONUP:
                    self._show_context_menu()
                    return 0
            elif msg == WM_HOTKEY and wparam == HOTKEY_ID_TOGGLE:
                self._on_toggle()
                return 0
            elif msg in (WM_DISPLAYCHANGE, WM_DPICHANGED):
                self._on_display_change()
                return 0
            elif self._taskbar_created_msg and msg == self._taskbar_created_msg:
                if self.active:
                    self._add_tray_icon()
                return 0
            elif msg == WM_DESTROY:
                return 0
        except Exception as exc:
            self._log(f"警告：托盘窗口回调异常: {exc}")
            return 0
        return int(user32.DefWindowProcW(hwnd, msg, wparam, lparam))

    def _destroy_window_only(self) -> None:
        if IS_WINDOWS:
            if self.hotkey_registered and self.hwnd:
                user32.UnregisterHotKey(self.hwnd, HOTKEY_ID_TOGGLE)
                self.hotkey_registered = False
            if self.hwnd:
                user32.DestroyWindow(self.hwnd)
                self.hwnd = 0
            if self._class_registered:
                user32.UnregisterClassW(_WINDOW_CLASS, self._hinstance)
                self._class_registered = False
            if self._icon_enabled:
                user32.DestroyIcon(self._icon_enabled)
                self._icon_enabled = 0
            if self._icon_paused:
                user32.DestroyIcon(self._icon_paused)
                self._icon_paused = 0
        self._wndproc_ref = None

    def stop(self) -> None:
        if IS_WINDOWS and self.active and self.hwnd:
            nid = NOTIFYICONDATAW()
            nid.cbSize = ctypes.sizeof(NOTIFYICONDATAW)
            nid.hWnd = self.hwnd
            nid.uID = 1
            shell32.Shell_NotifyIconW(NIM_DELETE, ctypes.byref(nid))
        self.active = False
        self._destroy_window_only()
