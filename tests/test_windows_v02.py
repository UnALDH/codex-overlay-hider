"""Windows v0.2 单元测试（纯标准库 unittest，使用模拟后端，不影响桌面窗口）。"""

from __future__ import annotations

import os
import sys
import tempfile
import unittest
from pathlib import Path
from typing import Dict, List, Optional, Tuple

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
    WS_EX_NOREDIRECTIONBITMAP,
    WS_EX_TOOLWINDOW,
    WS_EX_TOPMOST,
    WS_EX_TRANSPARENT,
    WS_THICKFRAME,
    WindowInfo,
)

TARGET = "codex-computer-use.exe"
SWIFT_TARGET = "codex-computer-use-swift.exe"


class FakeBackend:
    """模拟 Win32 后端，用于验证幂等隐藏、真实状态重置校验、精确恢复与防 HWND 复用。"""

    def __init__(self, windows: List[WindowInfo]) -> None:
        self.windows: Dict[int, WindowInfo] = {w.hwnd: w for w in windows}
        self.layered_attrs: Dict[int, Optional[Tuple[int, int, int]]] = {}
        self.empty_regions: Dict[int, bool] = {}
        self.region_calls: List[Tuple[int, bool]] = []
        self.clear_region_calls: List[int] = []
        self.alpha_calls: List[Tuple[int, int, int, int]] = []
        self.ex_style_calls: List[Tuple[int, int]] = []
        self.show_calls: List[Tuple[int, int]] = []
        self.err: int = 0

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
        if hwnd in self.layered_attrs and self.layered_attrs[hwnd] is None:
            self.err = 87
            return False
        self.layered_attrs[hwnd] = (color_key, alpha, flags)
        return True

    def set_ex_style(self, hwnd: int, ex_style: int) -> bool:
        self.ex_style_calls.append((hwnd, ex_style))
        w = self.windows.get(hwnd)
        if not w:
            return False
        w.ex_style = ex_style
        return True

    def set_empty_region(self, hwnd: int, redraw: bool = True) -> bool:
        self.region_calls.append((hwnd, redraw))
        if hwnd in self.windows:
            self.empty_regions[hwnd] = True
            return True
        return False

    def is_empty_region(self, hwnd: int) -> Optional[bool]:
        return self.empty_regions.get(hwnd, False)

    def clear_region(self, hwnd: int, redraw: bool = True) -> bool:
        self.clear_region_calls.append(hwnd)
        self.empty_regions[hwnd] = False
        return hwnd in self.windows

    def show_window(self, hwnd: int, cmd: int) -> bool:
        self.show_calls.append((hwnd, cmd))
        w = self.windows.get(hwnd)
        if w:
            w.visible = cmd != SW_HIDE
        return True

    def last_error(self) -> int:
        return self.err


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

    def test_swift_backend_overlays_match(self) -> None:
        # 复刻实机取证窗口：非空标题 + WS_EX_NOREDIRECTIONBITMAP + 无 WS_EX_LAYERED
        w_border = _make_win(
            11,
            pid=24060,
            proc=SWIFT_TARGET,
            cls="CodexComputerUseSwiftOverlay",
            title="ChatGPT 正在使用你的电脑. 按 Esc 取消",
            visible=False,
            ex_style=WS_EX_TOPMOST
            | WS_EX_TRANSPARENT
            | WS_EX_TOOLWINDOW
            | WS_EX_NOACTIVATE
            | WS_EX_NOREDIRECTIONBITMAP,
            style=0x84000000,
            rect=(0, 0, 1920, 1200),
        )
        w_cursor = _make_win(
            12,
            pid=24060,
            proc=SWIFT_TARGET,
            cls="CodexComputerUseWindowCursor",
            title="Codex Computer Use Cursor 1",
            visible=True,
        )
        # 模拟未来改类名但仍带 WS_EX_NOREDIRECTIONBITMAP + TOPMOST
        w_generic_dcomp = _make_win(
            13,
            pid=24060,
            proc=SWIFT_TARGET,
            cls="FutureCompositionOverlay",
            title="Some Title",
            visible=True,
            ex_style=WS_EX_NOREDIRECTIONBITMAP | WS_EX_TOPMOST,
        )
        targets = [TARGET, SWIFT_TARGET]
        self.assertTrue(is_overlay_candidate(w_border, targets))
        self.assertTrue(is_overlay_candidate(w_cursor, targets))
        self.assertTrue(is_overlay_candidate(w_generic_dcomp, targets))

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
        self.assertFalse(is_overlay_candidate(w, [TARGET, SWIFT_TARGET]))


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

        moved = _make_win(
            100,
            cls="CodexComputerUseCursorOverlay",
            ex_style=WS_EX_TOPMOST | WS_EX_LAYERED | WS_EX_TRANSPARENT,
            rect=(50, 80, 82, 112),
        )
        self.assertFalse(hider.hide_window(moved))
        self.assertEqual(len(backend.region_calls), 1)
        self.assertEqual(len(backend.alpha_calls), 1)

        resized = _make_win(
            100,
            cls="CodexComputerUseCursorOverlay",
            ex_style=WS_EX_TOPMOST | WS_EX_LAYERED | WS_EX_TRANSPARENT,
            rect=(50, 80, 120, 160),
        )
        self.assertTrue(hider.hide_window(resized))
        self.assertEqual(len(backend.region_calls), 2)

    def test_reapply_immediately_when_target_resets_region_or_alpha(self) -> None:
        w = _make_win(
            150,
            proc=SWIFT_TARGET,
            cls="CodexComputerUseSwiftOverlay",
            ex_style=WS_EX_TOPMOST | WS_EX_LAYERED | WS_EX_TRANSPARENT,
        )
        backend = FakeBackend([w])
        backend.layered_attrs[150] = (0, 255, LWA_ALPHA)
        hider = OverlayHider(backend=backend, quiet=True, reassert_interval_sec=60.0)

        self.assertTrue(hider.hide_window(w))
        self.assertEqual(len(backend.region_calls), 1)

        # 模拟目标进程重置 Region
        backend.empty_regions[150] = False
        self.assertTrue(hider.hide_window(w))
        self.assertEqual(len(backend.region_calls), 2)

        # 模拟目标进程将 alpha 改回 255
        backend.layered_attrs[150] = (0, 255, LWA_ALPHA)
        self.assertTrue(hider.hide_window(w))
        self.assertEqual(backend.layered_attrs[150], (0, 0, LWA_ALPHA))

    def test_swift_noredir_adds_layered_and_restores_ex_style(self) -> None:
        orig_ex = (
            WS_EX_TOPMOST
            | WS_EX_TRANSPARENT
            | WS_EX_TOOLWINDOW
            | WS_EX_NOACTIVATE
            | WS_EX_NOREDIRECTIONBITMAP
        )
        w = _make_win(
            180,
            pid=24060,
            proc=SWIFT_TARGET,
            cls="CodexComputerUseSwiftOverlay",
            title="ChatGPT 正在使用你的电脑. 按 Esc 取消",
            visible=True,
            ex_style=orig_ex,
            rect=(0, 0, 1920, 1200),
        )
        backend = FakeBackend([w])
        hider = OverlayHider(backend=backend, quiet=True)

        self.assertEqual(hider.scan_once(force=True), 1)
        self.assertTrue(bool(backend.windows[180].ex_style & WS_EX_LAYERED))
        self.assertEqual(backend.layered_attrs[180], (0, 0, LWA_ALPHA))
        self.assertTrue(backend.empty_regions[180])

        # 恢复时应精确去除临时添加的 WS_EX_LAYERED
        hider.restore_all()
        self.assertEqual(backend.windows[180].ex_style, orig_ex)
        self.assertFalse(bool(backend.windows[180].ex_style & WS_EX_LAYERED))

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

        st = hider.set_enabled(False)
        self.assertFalse(st["enabled"])
        self.assertEqual(st["hidden_count"], 0)
        self.assertEqual(backend.layered_attrs[200], (0x001122, 180, LWA_ALPHA))
        self.assertIn(200, backend.clear_region_calls)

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
        backend.layered_attrs[300] = None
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
    def test_config_roundtrip_legacy_compat_and_corrupt_fallback(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            p = Path(tmp) / "config.json"
            cfg = Config(aggressive=True, scan_interval_ms=250, hotkey="Ctrl+Shift+O")
            save_config(cfg, p)
            loaded = load_config(p)
            self.assertTrue(loaded.aggressive)
            self.assertEqual(loaded.scan_interval_ms, 250)
            self.assertEqual(loaded.hotkey, "Ctrl+Shift+O")
            self.assertIn(SWIFT_TARGET, loaded.target_processes)

            # 兼容旧配置仅有 target_process 与旧白名单
            p.write_text(
                '{"target_process": "codex-computer-use.exe", "whitelist_classes": ["CodexComputerUseCursorOverlay"]}',
                encoding="utf-8",
            )
            legacy = load_config(p)
            self.assertIn("codex-computer-use.exe", legacy.target_processes)
            self.assertIn("CodexComputerUseSwiftOverlay", legacy.whitelist_classes)

            p.write_text("{not valid json", encoding="utf-8")
            fallback = load_config(p)
            self.assertEqual(fallback.scan_interval_ms, 120)

    def test_parse_hotkey(self) -> None:
        self.assertEqual(parse_hotkey("Ctrl+Alt+H"), (MOD_NOREPEAT | MOD_CONTROL | MOD_ALT, ord("H")))
        self.assertEqual(parse_hotkey("Ctrl+Shift+F9"), (MOD_NOREPEAT | MOD_CONTROL | MOD_SHIFT, 0x78))
        self.assertIsNone(parse_hotkey(""))
        self.assertIsNone(parse_hotkey("BadMod+H"))

    def test_bat_files_ascii_and_crlf(self) -> None:
        for name in ("start_debug.bat", "start_silent.bat", "stop.bat"):
            raw = (ROOT / name).read_bytes()
            # 必须是纯 ASCII，防止 cmd.exe 在 chcp 65001 下字节偏移错位
            raw.decode("ascii")
            # 必须是标准 Windows CRLF，不允许裸 LF
            stripped = raw.replace(b"\r\n", b"")
            self.assertNotIn(b"\n", stripped, f"{name} contains bare LF")
            self.assertNotIn(b"\r", stripped, f"{name} contains bare CR")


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
