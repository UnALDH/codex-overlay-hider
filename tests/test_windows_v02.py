"""Windows v0.2 单元测试（纯标准库 unittest，使用模拟后端，不影响桌面窗口）。"""

from __future__ import annotations

import os
import sys
import tempfile
import unittest
from pathlib import Path
from typing import Dict, List, Optional, Tuple

# 确保可直接导入项目根目录模块
ROOT = Path(__file__).resolve().parent.parent
if str(ROOT) not in sys.path:
    sys.path.insert(0, str(ROOT))

from config import Config, load_config, save_config
from core import OverlayHider
from ipc import PipeServer, send_command
from matcher import is_overlay_candidate
from tray import parse_hotkey
from win32_api import (
    IS_WINDOWS,
    LWA_ALPHA,
    MOD_ALT,
    MOD_CONTROL,
    MOD_NOREPEAT,
    MOD_SHIFT,
    SW_HIDE,
    SW_SHOWNOACTIVATE,
    WS_CAPTION,
    WS_EX_LAYERED,
    WS_EX_NOACTIVATE,
    WS_EX_TOOLWINDOW,
    WS_EX_TOPMOST,
    WS_EX_TRANSPARENT,
    WS_THICKFRAME,
    WindowInfo,
)

TARGET = "codex-computer-use.exe"


class FakeBackend:
    """模拟 Win32 后端，用于验证幂等隐藏、精确恢复与防 HWND 复用。"""

    def __init__(self, windows: List[WindowInfo]) -> None:
        self.windows: Dict[int, WindowInfo] = {w.hwnd: w for w in windows}
        self.layered_attrs: Dict[int, Optional[Tuple[int, int, int]]] = {}
        self.region_calls: List[Tuple[int, bool]] = []
        self.clear_region_calls: List[int] = []
        self.alpha_calls: List[Tuple[int, int, int, int]] = []
        self.show_calls: List[Tuple[int, int]] = []

    def is_window(self, hwnd: int) -> bool:
        return hwnd in self.windows

    def get_window_pid(self, hwnd: int) -> int:
        w = self.windows.get(hwnd)
        return w.pid if w else 0

    def get_window_info(self, hwnd: int) -> Optional[WindowInfo]:
        return self.windows.get(hwnd)

    def enum_windows(self) -> List[WindowInfo]:
        return list(self.windows.values())

    def get_layered_attributes(self, hwnd: int) -> Optional[Tuple[int, int, int]]:
        return self.layered_attrs.get(hwnd, None)

    def set_layered_alpha(self, hwnd: int, color_key: int, alpha: int, flags: int) -> bool:
        self.alpha_calls.append((hwnd, color_key, alpha, flags))
        if self.layered_attrs.get(hwnd) is None and hwnd in self.layered_attrs:
            return False
        self.layered_attrs[hwnd] = (color_key, alpha, flags)
        return True

    def set_empty_region(self, hwnd: int, redraw: bool = True) -> bool:
        self.region_calls.append((hwnd, redraw))
        return hwnd in self.windows

    def clear_region(self, hwnd: int, redraw: bool = True) -> bool:
        self.clear_region_calls.append(hwnd)
        return hwnd in self.windows

    def show_window(self, hwnd: int, cmd: int) -> bool:
        self.show_calls.append((hwnd, cmd))
        w = self.windows.get(hwnd)
        if w:
            w.visible = cmd != SW_HIDE
        return True


def _make_win(
    hwnd: int,
    *,
    pid: int = 1001,
    proc: str = TARGET,
    cls: str = "OverlayClass",
    title: str = "",
    visible: bool = True,
    ex_style: int = 0,
    style: int = 0,
    rect: Tuple[int, int, int, int] = (0, 0, 200, 100),
) -> WindowInfo:
    return WindowInfo(
        hwnd=hwnd,
        pid=pid,
        process_name=proc,
        class_name=cls,
        title=title,
        visible=visible,
        ex_style=ex_style,
        style=style,
        rect=rect,
    )


class TestMatcher(unittest.TestCase):
    def test_whitelist_cursor_matches_even_when_hidden(self) -> None:
        w = _make_win(1, cls="CodexComputerUseCursorOverlay", visible=False)
        self.assertTrue(is_overlay_candidate(w, TARGET))

    def test_denylist_dialog_not_matched(self) -> None:
        w = _make_win(2, cls="#32770", ex_style=WS_EX_TOPMOST | WS_EX_LAYERED | WS_EX_NOACTIVATE)
        self.assertFalse(is_overlay_candidate(w, TARGET))

    def test_single_toolwindow_or_layered_not_matched(self) -> None:
        w_tool = _make_win(3, title="设置", ex_style=WS_EX_TOOLWINDOW)
        w_layered = _make_win(4, title="提示", ex_style=WS_EX_LAYERED, style=WS_CAPTION)
        w_top = _make_win(5, title="主窗口", ex_style=WS_EX_TOPMOST, style=WS_CAPTION | WS_THICKFRAME)
        self.assertFalse(is_overlay_candidate(w_tool, TARGET))
        self.assertFalse(is_overlay_candidate(w_layered, TARGET))
        self.assertFalse(is_overlay_candidate(w_top, TARGET))

    def test_overlay_style_combinations_match(self) -> None:
        w_cursor = _make_win(6, ex_style=WS_EX_TOPMOST | WS_EX_TRANSPARENT)
        w_border = _make_win(7, ex_style=WS_EX_TOPMOST | WS_EX_LAYERED, title="", style=0)
        w_noact = _make_win(8, ex_style=WS_EX_LAYERED | WS_EX_NOACTIVATE)
        w_capsule = _make_win(9, ex_style=WS_EX_TOPMOST | WS_EX_TOOLWINDOW, title="", style=0)
        for w in (w_cursor, w_border, w_noact, w_capsule):
            self.assertTrue(is_overlay_candidate(w, TARGET), f"should match {w}")

    def test_other_process_ignored(self) -> None:
        w = _make_win(10, proc="notepad.exe", ex_style=WS_EX_TOPMOST | WS_EX_TRANSPARENT)
        self.assertFalse(is_overlay_candidate(w, TARGET))


class TestOverlayHiderCore(unittest.TestCase):
    def test_idempotent_hide_suppresses_location_jitter(self) -> None:
        w = _make_win(
            100,
            cls="CodexComputerUseCursorOverlay",
            ex_style=WS_EX_TOPMOST | WS_EX_LAYERED | WS_EX_TRANSPARENT,
            rect=(10, 10, 42, 42),
        )
        backend = FakeBackend([w])
        backend.layered_attrs[100] = (0, 200, LWA_ALPHA)
        hider = OverlayHider(backend=backend, quiet=True, reassert_interval_sec=10.0)

        self.assertTrue(hider.hide_window(w))
        self.assertEqual(len(backend.region_calls), 1)
        self.assertEqual(len(backend.alpha_calls), 1)

        # 仅移动位置、尺寸与样式不变：应被幂等抑制
        moved = _make_win(
            100,
            cls="CodexComputerUseCursorOverlay",
            ex_style=WS_EX_TOPMOST | WS_EX_LAYERED | WS_EX_TRANSPARENT,
            rect=(50, 80, 82, 112),
        )
        self.assertFalse(hider.hide_window(moved))
        self.assertEqual(len(backend.region_calls), 1)
        self.assertEqual(len(backend.alpha_calls), 1)

        # 尺寸改变：应重新应用
        resized = _make_win(
            100,
            cls="CodexComputerUseCursorOverlay",
            ex_style=WS_EX_TOPMOST | WS_EX_LAYERED | WS_EX_TRANSPARENT,
            rect=(50, 80, 120, 160),
        )
        self.assertTrue(hider.hide_window(resized))
        self.assertEqual(len(backend.region_calls), 2)

    def test_pause_restores_original_alpha_and_hwnd_reuse_guard(self) -> None:
        w = _make_win(
            200,
            pid=2222,
            cls="CodexComputerUseCursorOverlay",
            ex_style=WS_EX_TOPMOST | WS_EX_LAYERED | WS_EX_TRANSPARENT,
        )
        backend = FakeBackend([w])
        backend.layered_attrs[200] = (0x001122, 180, LWA_ALPHA)
        hider = OverlayHider(backend=backend, quiet=True)

        self.assertEqual(hider.scan_once(force=True), 1)
        self.assertEqual(backend.layered_attrs[200], (0, 0, LWA_ALPHA))

        # 暂停（off）：应恢复原始 color_key=0x001122, alpha=180
        st = hider.set_enabled(False)
        self.assertFalse(st["enabled"])
        self.assertEqual(st["hidden_count"], 0)
        self.assertEqual(backend.layered_attrs[200], (0x001122, 180, LWA_ALPHA))
        self.assertIn(200, backend.clear_region_calls)

        # 重新开启后模拟 HWND 复用（PID 变化），restore 不应误操作新窗口
        hider.set_enabled(True)
        backend.clear_region_calls.clear()
        backend.windows[200] = _make_win(200, pid=9999, proc="explorer.exe")
        restored = hider.restore_all()
        self.assertEqual(restored, 0)
        self.assertEqual(backend.clear_region_calls, [])

    def test_ulw_window_skips_alpha_retries(self) -> None:
        w = _make_win(
            300,
            cls="CodexComputerUseCursorOverlay",
            ex_style=WS_EX_TOPMOST | WS_EX_LAYERED | WS_EX_TRANSPARENT,
        )
        backend = FakeBackend([w])
        backend.layered_attrs[300] = None  # 模拟 GetLayeredWindowAttributes 失败
        hider = OverlayHider(backend=backend, quiet=True)

        self.assertTrue(hider.hide_window(w))
        self.assertEqual(len(backend.alpha_calls), 0)
        self.assertEqual(len(backend.region_calls), 1)

    def test_aggressive_toggle_restores_visibility(self) -> None:
        w = _make_win(
            400,
            cls="CodexComputerUseCursorOverlay",
            ex_style=WS_EX_TOPMOST | WS_EX_TRANSPARENT,
        )
        backend = FakeBackend([w])
        hider = OverlayHider(backend=backend, aggressive=True, quiet=True)

        hider.scan_once(force=True)
        self.assertFalse(backend.windows[400].visible)
        self.assertIn((400, SW_HIDE), backend.show_calls)

        hider.set_aggressive(False)
        self.assertIn((400, SW_SHOWNOACTIVATE), backend.show_calls)
        self.assertTrue(backend.windows[400].visible)


class TestConfigAndHotkey(unittest.TestCase):
    def test_config_roundtrip_and_corrupt_fallback(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            p = Path(tmp) / "config.json"
            cfg = Config(aggressive=True, scan_interval_ms=250, hotkey="Ctrl+Shift+O")
            save_config(cfg, p)
            loaded = load_config(p)
            self.assertTrue(loaded.aggressive)
            self.assertEqual(loaded.scan_interval_ms, 250)
            self.assertEqual(loaded.hotkey, "Ctrl+Shift+O")

            p.write_text("{not valid json", encoding="utf-8")
            fallback = load_config(p)
            self.assertEqual(fallback.scan_interval_ms, 120)

    def test_parse_hotkey(self) -> None:
        self.assertEqual(parse_hotkey("Ctrl+Alt+H"), (MOD_NOREPEAT | MOD_CONTROL | MOD_ALT, ord("H")))
        self.assertEqual(parse_hotkey("Ctrl+Shift+F9"), (MOD_NOREPEAT | MOD_CONTROL | MOD_SHIFT, 0x78))
        self.assertIsNone(parse_hotkey(""))
        self.assertIsNone(parse_hotkey("BadMod+H"))


@unittest.skipUnless(IS_WINDOWS, "命名管道 IPC 仅在 Windows 下测试")
class TestIPC(unittest.TestCase):
    def test_named_pipe_roundtrip(self) -> None:
        pipe_name = f"\\\\.\\pipe\\CodexOverlayHiderTest.{os.getpid()}"
        state = {"enabled": True}

        def handler(req: dict) -> dict:
            cmd = req.get("cmd")
            if cmd == "status":
                return {"ok": True, "enabled": state["enabled"]}
            if cmd == "toggle":
                state["enabled"] = not state["enabled"]
                return {"ok": True, "enabled": state["enabled"]}
            return {"ok": False, "error": "unknown"}

        server = PipeServer(handler, pipe_name=pipe_name)
        self.assertTrue(server.start())
        try:
            self.assertEqual(send_command("status", pipe_name=pipe_name), {"ok": True, "enabled": True})
            self.assertEqual(send_command("toggle", pipe_name=pipe_name), {"ok": True, "enabled": False})
            self.assertEqual(send_command("status", pipe_name=pipe_name), {"ok": True, "enabled": False})
        finally:
            server.stop()

        self.assertIsNone(send_command("status", pipe_name=pipe_name, timeout_ms=300))


if __name__ == "__main__":
    unittest.main(verbosity=2)
