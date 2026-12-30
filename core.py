"""OverlayHider 核心状态机与隐藏/恢复引擎（支持后端注入以便单元测试）。"""

from __future__ import annotations

import ctypes
import ctypes.wintypes as wt
import os
import threading
import time
from typing import Dict, List, Optional, Protocol, Sequence, Tuple

from config import Config
from matcher import is_overlay_candidate
from win32_api import (
    EVENT_OBJECT_CREATE,
    EVENT_OBJECT_DESTROY,
    EVENT_OBJECT_LOCATIONCHANGE,
    EVENT_OBJECT_REORDER,
    EVENT_OBJECT_SHOW,
    EVENT_SYSTEM_FOREGROUND,
    IS_WINDOWS,
    LWA_ALPHA,
    OBJID_WINDOW,
    SW_HIDE,
    SW_SHOWNOACTIVATE,
    WINEVENT_OUTOFCONTEXT,
    WINEVENT_SKIPOWNPROCESS,
    WS_EX_LAYERED,
    SavedState,
    WindowInfo,
    cleanup_pid_cache,
    get_window_info,
    get_window_pid,
)

if IS_WINDOWS:
    from win32_api import ENUMWINDOWSPROC, WINEVENTPROC, gdi32, user32


class WindowBackend(Protocol):
    def is_window(self, hwnd: int) -> bool: ...
    def get_window_pid(self, hwnd: int) -> int: ...
    def get_window_info(self, hwnd: int) -> Optional[WindowInfo]: ...
    def enum_windows(self) -> List[WindowInfo]: ...
    def get_layered_attributes(self, hwnd: int) -> Optional[Tuple[int, int, int]]: ...
    def set_layered_alpha(self, hwnd: int, color_key: int, alpha: int, flags: int) -> bool: ...
    def set_empty_region(self, hwnd: int, redraw: bool = True) -> bool: ...
    def clear_region(self, hwnd: int, redraw: bool = True) -> bool: ...
    def show_window(self, hwnd: int, cmd: int) -> bool: ...


class Win32Backend:
    """真实 Win32 后端实现。"""

    def is_window(self, hwnd: int) -> bool:
        return bool(IS_WINDOWS and hwnd and user32.IsWindow(hwnd))

    def get_window_pid(self, hwnd: int) -> int:
        return get_window_pid(hwnd)

    def get_window_info(self, hwnd: int) -> Optional[WindowInfo]:
        return get_window_info(hwnd)

    def enum_windows(self) -> List[WindowInfo]:
        results: List[WindowInfo] = []
        if not IS_WINDOWS:
            return results

        @ENUMWINDOWSPROC
        def cb(hwnd: int, lparam: int) -> bool:
            info = get_window_info(hwnd)
            if info:
                results.append(info)
            return True

        user32.EnumWindows(cb, 0)
        return results

    def get_layered_attributes(self, hwnd: int) -> Optional[Tuple[int, int, int]]:
        if not IS_WINDOWS:
            return None
        ck = wt.COLORREF(0)
        alpha = wt.BYTE(255)
        flags = wt.DWORD(0)
        ok = user32.GetLayeredWindowAttributes(
            hwnd, ctypes.byref(ck), ctypes.byref(alpha), ctypes.byref(flags)
        )
        if not ok:
            return None
        return (int(ck.value), int(alpha.value), int(flags.value))

    def set_layered_alpha(self, hwnd: int, color_key: int, alpha: int, flags: int) -> bool:
        if not IS_WINDOWS:
            return False
        return bool(user32.SetLayeredWindowAttributes(hwnd, color_key, alpha, flags))

    def set_empty_region(self, hwnd: int, redraw: bool = True) -> bool:
        if not IS_WINDOWS:
            return False
        rgn = gdi32.CreateRectRgn(0, 0, 0, 0)
        if not rgn:
            return False
        res = user32.SetWindowRgn(hwnd, rgn, redraw)
        if res != 0:
            # 成功后 Region 所有权归系统，禁止 DeleteObject
            return True
        gdi32.DeleteObject(rgn)
        return False

    def clear_region(self, hwnd: int, redraw: bool = True) -> bool:
        if not IS_WINDOWS:
            return False
        return user32.SetWindowRgn(hwnd, None, redraw) != 0

    def show_window(self, hwnd: int, cmd: int) -> bool:
        if not IS_WINDOWS:
            return False
        return bool(user32.ShowWindow(hwnd, cmd))


class OverlayHider:
    """支持运行时开关、幂等隐藏、防 HWND 复用与延迟二次确认的核心隐藏器。"""

    def __init__(
        self,
        target_process: str = "codex-computer-use.exe",
        aggressive: bool = False,
        match_all_visible: bool = False,
        quiet: bool = False,
        enabled: bool = True,
        whitelist_classes: Optional[Sequence[str]] = None,
        denylist_classes: Optional[Sequence[str]] = None,
        reassert_interval_sec: float = 1.5,
        hotkey: str = "",
        backend: Optional[WindowBackend] = None,
    ) -> None:
        self.target_process = target_process.lower()
        self.aggressive = aggressive
        self.match_all_visible = match_all_visible
        self.quiet = quiet
        self.enabled = enabled
        self.whitelist_classes = list(whitelist_classes) if whitelist_classes is not None else None
        self.denylist_classes = list(denylist_classes) if denylist_classes is not None else None
        self.reassert_interval_sec = max(0.2, float(reassert_interval_sec))
        self.hotkey = hotkey
        self.backend: WindowBackend = backend or Win32Backend()

        # 使用 (hwnd, pid) 作为键，防止系统复用 HWND 时误恢复新窗口
        self.saved_states: Dict[Tuple[int, int], SavedState] = {}
        self.running = True
        self._lock = threading.RLock()
        self._hook_handles: List[int] = []
        self._callback_ref = None
        # 延迟二次确认队列：(due_ts, hwnd)
        self._pending_rechecks: List[Tuple[float, int]] = []
        self._last_state_change_cb = None

    @classmethod
    def from_config(
        cls,
        cfg: Config,
        *,
        quiet: bool = False,
        aggressive_override: Optional[bool] = None,
        match_all_override: Optional[bool] = None,
        target_override: Optional[str] = None,
        enabled_override: Optional[bool] = None,
        backend: Optional[WindowBackend] = None,
    ) -> "OverlayHider":
        return cls(
            target_process=target_override or cfg.target_process,
            aggressive=cfg.aggressive if aggressive_override is None else aggressive_override,
            match_all_visible=(
                cfg.match_all_visible if match_all_override is None else match_all_override
            ),
            quiet=quiet,
            enabled=cfg.enabled_on_start if enabled_override is None else enabled_override,
            whitelist_classes=cfg.whitelist_classes,
            denylist_classes=cfg.denylist_classes,
            hotkey=cfg.hotkey,
            backend=backend,
        )

    def set_state_change_callback(self, cb) -> None:
        self._last_state_change_cb = cb

    def _notify_state_change(self) -> None:
        if self._last_state_change_cb is not None:
            try:
                self._last_state_change_cb()
            except Exception:
                pass

    def log(self, msg: str) -> None:
        if not self.quiet:
            ts = time.strftime("%H:%M:%S")
            print(f"[{ts}] {msg}", flush=True)

    def status(self) -> Dict[str, object]:
        with self._lock:
            return {
                "ok": True,
                "running": self.running,
                "enabled": self.enabled,
                "aggressive": self.aggressive,
                "match_all_visible": self.match_all_visible,
                "target_process": self.target_process,
                "hidden_count": len(self.saved_states),
                "pid": os.getpid(),
                "hotkey": self.hotkey,
            }

    def set_enabled(self, enabled: bool) -> Dict[str, object]:
        with self._lock:
            prev = self.enabled
            self.enabled = bool(enabled)
            if not self.enabled:
                self._pending_rechecks.clear()
                self.restore_all()
                if prev:
                    self.log("已暂停隐藏并恢复所有已记录窗口。")
            else:
                count = self.scan_once(force=True)
                if not prev:
                    self.log(f"已开启隐藏，立即处理 {count} 个窗口。")
        self._notify_state_change()
        return self.status()

    def toggle_enabled(self) -> Dict[str, object]:
        with self._lock:
            return self.set_enabled(not self.enabled)

    def set_aggressive(self, aggressive: bool) -> Dict[str, object]:
        with self._lock:
            prev = self.aggressive
            self.aggressive = bool(aggressive)
            if prev and not self.aggressive:
                # 退出强力模式时，先恢复之前 SW_HIDE 的窗口显示态
                for key, state in list(self.saved_states.items()):
                    if state.applied_hide and self._is_same_window(key[0], key[1]):
                        self.backend.show_window(state.hwnd, SW_SHOWNOACTIVATE)
                        state.applied_hide = False
                        state.last_aggressive = False
                if self.enabled:
                    self.scan_once(force=True)
            elif not prev and self.aggressive and self.enabled:
                self.scan_once(force=True)
            self.log(f"强力模式已{'开启' if self.aggressive else '关闭'}。")
        self._notify_state_change()
        return self.status()

    def _is_same_window(self, hwnd: int, pid: int) -> bool:
        if not self.backend.is_window(hwnd):
            return False
        current_pid = self.backend.get_window_pid(hwnd)
        return current_pid == pid

    def _needs_reapply(self, state: SavedState, info: WindowInfo, now: float, force: bool) -> bool:
        if force:
            return True
        if state.last_rect[2] - state.last_rect[0] != info.width:
            return True
        if state.last_rect[3] - state.last_rect[1] != info.height:
            return True
        if state.last_ex_style != info.ex_style:
            return True
        if state.last_visible != info.visible:
            return True
        if state.last_aggressive != self.aggressive:
            return True
        # 周期性低频重申，防御 DComp/DWM 静默重置 Region
        if (now - state.last_apply_ts) >= self.reassert_interval_sec:
            return True
        return False

    def hide_window(self, info: WindowInfo, force: bool = False) -> bool:
        with self._lock:
            if not self.enabled:
                return False

            key = (info.hwnd, info.pid)
            now = time.monotonic()
            state = self.saved_states.get(key)
            is_new = state is None

            if state is not None and not self._needs_reapply(state, info, now, force=force):
                # 仅更新位置记录，不重复触发 GDI/DWM 重绘
                state.last_rect = info.rect
                return False

            if state is None:
                state = SavedState(hwnd=info.hwnd, pid=info.pid)
                if info.ex_style & WS_EX_LAYERED:
                    attrs = self.backend.get_layered_attributes(info.hwnd)
                    if attrs is not None:
                        state.had_alpha = True
                        state.orig_color_key, state.orig_alpha, state.orig_flags = attrs
                    else:
                        # 多见于 UpdateLayeredWindow 驱动，避免无意义重试
                        state.layered_unsupported = True
                self.saved_states[key] = state

            changed = False

            # 策略 1: 分层窗口 Alpha 归零（跳过不支持的属性驱动方式）
            if (info.ex_style & WS_EX_LAYERED) and not state.layered_unsupported:
                if self.backend.set_layered_alpha(info.hwnd, 0, 0, LWA_ALPHA):
                    state.applied_alpha = True
                    changed = True
                else:
                    state.layered_unsupported = True

            # 策略 2: 置空裁剪区域 (0x0)；初次重绘清残影，后续重申可减少闪烁
            if self.backend.set_empty_region(info.hwnd, redraw=is_new or force):
                state.applied_rgn = True
                changed = True

            # 策略 3（可选强力模式）: 调用 SW_HIDE
            if self.aggressive and info.visible:
                self.backend.show_window(info.hwnd, SW_HIDE)
                state.applied_hide = True
                changed = True

            state.last_rect = info.rect
            state.last_ex_style = info.ex_style
            state.last_visible = False if state.applied_hide else info.visible
            state.last_aggressive = self.aggressive
            state.last_apply_ts = now

            if is_new and changed:
                note = " [ULW跳过alpha]" if state.layered_unsupported else ""
                self.log(
                    f"已隐藏 HWND=0x{info.hwnd:X} PID={info.pid} CLS='{info.class_name}' "
                    f"EX=0x{info.ex_style:X} SIZE={info.width}x{info.height}{note}"
                )
            return changed

    def restore_window(self, key: Tuple[int, int]) -> bool:
        with self._lock:
            state = self.saved_states.pop(key, None)
            if not state:
                return False
            hwnd, pid = key
            if not self._is_same_window(hwnd, pid):
                return False

            if state.applied_rgn:
                self.backend.clear_region(hwnd, redraw=True)

            if state.had_alpha:
                self.backend.set_layered_alpha(
                    hwnd,
                    state.orig_color_key,
                    state.orig_alpha,
                    state.orig_flags or LWA_ALPHA,
                )
            elif state.applied_alpha:
                info = self.backend.get_window_info(hwnd)
                if info and (info.ex_style & WS_EX_LAYERED):
                    self.backend.set_layered_alpha(hwnd, 0, 255, LWA_ALPHA)

            if state.applied_hide:
                self.backend.show_window(hwnd, SW_SHOWNOACTIVATE)

            self.log(f"已恢复 HWND=0x{hwnd:X} PID={pid}")
            return True

    def restore_all(self) -> int:
        restored = 0
        with self._lock:
            for key in list(self.saved_states.keys()):
                if self.restore_window(key):
                    restored += 1
        return restored

    def cleanup_dead_windows(self) -> int:
        removed = 0
        with self._lock:
            dead = [key for key in self.saved_states if not self._is_same_window(key[0], key[1])]
            for key in dead:
                self.saved_states.pop(key, None)
                removed += 1
        cleanup_pid_cache()
        return removed

    def _is_candidate(self, info: WindowInfo) -> bool:
        return is_overlay_candidate(
            info,
            self.target_process,
            match_all_visible=self.match_all_visible,
            whitelist_classes=self.whitelist_classes,
            denylist_classes=self.denylist_classes,
        )

    def handle_hwnd(self, hwnd: int, schedule_recheck: bool = False, force: bool = False) -> None:
        if not self.enabled:
            return
        info = self.backend.get_window_info(hwnd)
        if not info:
            return
        if self._is_candidate(info):
            self.hide_window(info, force=force)
        elif schedule_recheck and info.process_name == self.target_process:
            # 覆盖窗口先创建、后修改 ex_style 的时序窗口
            now = time.monotonic()
            with self._lock:
                self._pending_rechecks.append((now + 0.035, hwnd))
                self._pending_rechecks.append((now + 0.120, hwnd))

    def process_rechecks(self) -> None:
        if not self.enabled:
            return
        now = time.monotonic()
        due: List[int] = []
        with self._lock:
            if not self._pending_rechecks:
                return
            remaining: List[Tuple[float, int]] = []
            for ts, hwnd in self._pending_rechecks:
                if ts <= now:
                    due.append(hwnd)
                else:
                    remaining.append((ts, hwnd))
            self._pending_rechecks = remaining

        for hwnd in due:
            self.handle_hwnd(hwnd, schedule_recheck=False, force=True)

    def on_display_change(self) -> None:
        """多显示器变化或 DPI 变更后强制重扫并重新确认。"""
        with self._lock:
            self.cleanup_dead_windows()
            if self.enabled:
                count = self.scan_once(force=True)
                self.log(f"检测到显示/DPI 变化，已重新校验覆盖层（处理 {count} 个）。")

    def enum_windows(self, only_target: bool = True) -> List[WindowInfo]:
        wins = self.backend.enum_windows()
        if only_target:
            return [w for w in wins if w.process_name == self.target_process]
        return wins

    def scan_once(self, force: bool = False) -> int:
        if not self.enabled:
            return 0
        hidden_count = 0
        for info in self.enum_windows(only_target=True):
            if self._is_candidate(info):
                if self.hide_window(info, force=force):
                    hidden_count += 1
        return hidden_count

    def install_hooks(self) -> None:
        if not IS_WINDOWS or self._hook_handles:
            return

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
            if event == EVENT_OBJECT_DESTROY:
                with self._lock:
                    stale = [k for k in self.saved_states if k[0] == int(hwnd)]
                    for k in stale:
                        self.saved_states.pop(k, None)
                return
            if not self.enabled:
                return
            if event in (EVENT_OBJECT_CREATE, EVENT_OBJECT_SHOW):
                self.handle_hwnd(int(hwnd), schedule_recheck=True, force=True)
            elif event in (
                EVENT_OBJECT_REORDER,
                EVENT_OBJECT_LOCATIONCHANGE,
                EVENT_SYSTEM_FOREGROUND,
            ):
                self.handle_hwnd(int(hwnd), schedule_recheck=False, force=False)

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

    def uninstall_hooks(self) -> None:
        if IS_WINDOWS:
            for h in self._hook_handles:
                user32.UnhookWinEvent(h)
        self._hook_handles.clear()
        self._callback_ref = None
