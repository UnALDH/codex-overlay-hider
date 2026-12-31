"""Validation and unit tests for the Codex marketplace plugin and MCP server (v0.4.0)."""

from __future__ import annotations

import importlib.util
import io
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest import mock

REPO_ROOT = Path(__file__).resolve().parent.parent
MARKETPLACE_JSON = REPO_ROOT / ".agents" / "plugins" / "marketplace.json"
PLUGIN_DIR = REPO_ROOT / "plugins" / "codex-overlay-hider"
PLUGIN_JSON = PLUGIN_DIR / ".codex-plugin" / "plugin.json"
MCP_JSON = PLUGIN_DIR / ".mcp.json"
HOOKS_EXAMPLE_JSON = PLUGIN_DIR / "hooks.example.json"
SERVER_PY = PLUGIN_DIR / "scripts" / "overlay_mcp_server.py"
SKILL_MD = PLUGIN_DIR / "skills" / "overlay-hider" / "SKILL.md"
OPENAI_YAML = PLUGIN_DIR / "skills" / "overlay-hider" / "agents" / "openai.yaml"

EXPECTED_VERSION = "0.4.0"
EXPECTED_TOOLS = [
    "overlay_status",
    "overlay_hide",
    "overlay_show",
    "overlay_toggle",
    "overlay_restore",
    "overlay_diagnose",
    "overlay_clean_capture",
    "overlay_cleanup_ghost",
]


def _load_server_module():
    spec = importlib.util.spec_from_file_location("overlay_mcp_server_test", SERVER_PY)
    assert spec and spec.loader
    mod = importlib.util.module_from_spec(spec)
    sys.modules[spec.name] = mod
    spec.loader.exec_module(mod)
    return mod


srv_mod = _load_server_module()


class TestPluginManifests(unittest.TestCase):
    def test_marketplace_json_schema(self) -> None:
        data = json.loads(MARKETPLACE_JSON.read_text(encoding="utf-8"))
        self.assertEqual(data["name"], "codex-overlay-hider")
        self.assertIsInstance(data.get("plugins"), list)
        self.assertEqual(len(data["plugins"]), 1)
        entry = data["plugins"][0]
        self.assertEqual(entry["name"], "codex-overlay-hider")
        self.assertEqual(entry["source"]["source"], "local")
        self.assertEqual(entry["source"]["path"], "./plugins/codex-overlay-hider")
        self.assertEqual(entry["policy"]["installation"], "AVAILABLE")

    def test_plugin_json_schema_version_and_no_fake_fields(self) -> None:
        data = json.loads(PLUGIN_JSON.read_text(encoding="utf-8"))
        self.assertEqual(data["name"], "codex-overlay-hider")
        self.assertEqual(data["version"], EXPECTED_VERSION)
        self.assertEqual(srv_mod.SERVER_VERSION, EXPECTED_VERSION)
        self.assertEqual(data["skills"], "./skills/")
        self.assertEqual(data["mcpServers"], "./.mcp.json")
        self.assertIn("interface", data)
        for forbidden in ("settings", "commands", "ui", "keybindings", "hooks"):
            self.assertNotIn(forbidden, data)

    def test_mcp_json_schema_and_approval_mode(self) -> None:
        raw = MCP_JSON.read_text(encoding="utf-8")
        self.assertNotIn("C:\\Users\\", raw)
        self.assertNotIn("C:/Users/", raw)
        data = json.loads(raw)
        srv = data["mcpServers"]["codex_overlay_hider"]
        self.assertEqual(srv["command"], "python")
        self.assertEqual(srv["args"], ["./scripts/overlay_mcp_server.py"])
        self.assertEqual(srv["default_tools_approval_mode"], "writes")
        self.assertEqual(srv["enabled_tools"], EXPECTED_TOOLS)
        self.assertIn("CODEX_OVERLAY_HIDER_BIN", srv["env_vars"])
        self.assertIn("CODEX_OVERLAY_HIDER_ROOT", srv["env_vars"])

    def test_hooks_example_json_schema_and_not_enabled(self) -> None:
        self.assertFalse((PLUGIN_DIR / "hooks.json").exists())
        data = json.loads(HOOKS_EXAMPLE_JSON.read_text(encoding="utf-8"))
        self.assertIn("NOT enabled by default", data["description"])
        hooks = data["hooks"]
        self.assertIn("SessionStart", hooks)
        self.assertIn("SessionEnd", hooks)
        for event_name in ("SessionStart", "SessionEnd"):
            groups = hooks[event_name]
            self.assertIsInstance(groups, list)
            self.assertGreater(len(groups), 0)
            for group in groups:
                for handler in group["hooks"]:
                    self.assertEqual(handler["type"], "command")
                    self.assertIsInstance(handler["command"], str)
                    self.assertTrue(handler["command"].strip())
                    self.assertIsInstance(handler["timeout"], int)
                    self.assertGreater(handler["timeout"], 0)
        self.assertLessEqual(hooks["SessionEnd"][0]["hooks"][0]["timeout"], 3)

    def test_skill_and_openai_yaml_sync_and_disable_implicit(self) -> None:
        skill = SKILL_MD.read_text(encoding="utf-8")
        self.assertIn("name: overlay-hider", skill)
        self.assertIn(EXPECTED_VERSION, skill)
        self.assertIn("Skydive.exe", skill)
        self.assertIn("ScreenCaptureKit", skill)
        self.assertIn("hooks.example.json", skill)
        for tool_name in EXPECTED_TOOLS:
            self.assertIn(tool_name, skill)

        yaml_text = OPENAI_YAML.read_text(encoding="utf-8")
        self.assertIn("allow_implicit_invocation: false", yaml_text)
        self.assertIn('display_name: "Overlay Hider"', yaml_text)


class TestBackendDiscoveryAndPythonResolution(unittest.TestCase):
    def test_windows_prefers_native_cli_over_gui_and_legacy(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            win_bin = root / "windows" / "bin"
            win_bin.mkdir(parents=True)
            cli_exe = win_bin / srv_mod.WINDOWS_CLI_NAME
            gui_exe = win_bin / srv_mod.WINDOWS_GUI_NAME
            cli_exe.write_bytes(b"MZcli")
            gui_exe.write_bytes(b"MZgui")
            (root / "hider.py").write_text("# legacy", encoding="utf-8")

            with mock.patch.dict(os.environ, {"CODEX_OVERLAY_HIDER_BIN": "", "PATH": ""}, clear=False):
                info = srv_mod.discover_backend(platform="win32", repo_root=root)
            self.assertEqual(info.kind, "native_cli")
            self.assertEqual(info.cli_path, cli_exe.resolve())
            self.assertEqual(info.daemon_path, gui_exe.resolve())

    def test_windows_falls_back_to_gui_then_legacy(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            win_bin = root / "windows" / "bin"
            win_bin.mkdir(parents=True)
            gui_exe = win_bin / srv_mod.WINDOWS_GUI_NAME
            gui_exe.write_bytes(b"MZgui")
            hider_py = root / "hider.py"
            hider_py.write_text("# legacy", encoding="utf-8")

            with mock.patch.dict(os.environ, {"CODEX_OVERLAY_HIDER_BIN": "", "PATH": ""}, clear=False):
                info_gui = srv_mod.discover_backend(platform="win32", repo_root=root)
            self.assertEqual(info_gui.kind, "native_gui")
            self.assertEqual(info_gui.cli_path, gui_exe.resolve())

            gui_exe.unlink()
            with mock.patch.dict(os.environ, {"CODEX_OVERLAY_HIDER_BIN": "", "PATH": ""}, clear=False):
                info_legacy = srv_mod.discover_backend(platform="win32", repo_root=root)
            self.assertEqual(info_legacy.kind, "legacy_python")
            self.assertEqual(info_legacy.cli_path, hider_py.resolve())

    def test_env_override_and_zero_byte_rejection(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            custom = root / "custom-cli.exe"
            custom.write_bytes(b"MZcustom")
            with mock.patch.dict(os.environ, {"CODEX_OVERLAY_HIDER_BIN": str(custom), "PATH": ""}, clear=False):
                info = srv_mod.discover_backend(platform="win32", repo_root=root)
            self.assertEqual(info.kind, "native_cli")
            self.assertEqual(info.cli_path, custom.resolve())

            # Zero-byte override must be rejected and fall back safely to hider.py.
            custom.write_bytes(b"")
            hider_py = root / "hider.py"
            hider_py.write_text("# legacy", encoding="utf-8")
            with mock.patch.dict(os.environ, {"CODEX_OVERLAY_HIDER_BIN": str(custom), "PATH": ""}, clear=False):
                info2 = srv_mod.discover_backend(platform="win32", repo_root=root)
            self.assertEqual(info2.kind, "legacy_python")

            # Custom exe name containing 'client' must not be misclassified as GUI solely by substring.
            my_client = root / "my-client.exe"
            my_client.write_bytes(b"MZclient")
            with mock.patch.dict(os.environ, {"CODEX_OVERLAY_HIDER_BIN": str(my_client), "PATH": ""}, clear=False):
                info3 = srv_mod.discover_backend(platform="win32", repo_root=root)
            self.assertEqual(info3.kind, "native_cli")

            # Explicit GUI stem must be classified as native_gui.
            gui_exe = root / srv_mod.WINDOWS_GUI_NAME
            gui_exe.write_bytes(b"MZgui")
            with mock.patch.dict(os.environ, {"CODEX_OVERLAY_HIDER_BIN": str(gui_exe), "PATH": ""}, clear=False):
                info4 = srv_mod.discover_backend(platform="win32", repo_root=root)
            self.assertEqual(info4.kind, "native_gui")

    def test_skips_windowsapps_zero_byte_python_alias(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            stub_dir = Path(tmp) / "Microsoft" / "WindowsApps"
            real_dir = Path(tmp) / "RealPython"
            stub_dir.mkdir(parents=True)
            real_dir.mkdir(parents=True)

            stub_py = stub_dir / "python.exe"
            stub_pyw = stub_dir / "pythonw.exe"
            stub_py.write_bytes(b"")
            stub_pyw.write_bytes(b"")

            real_py = real_dir / "python.exe"
            real_pyw = real_dir / "pythonw.exe"
            real_py.write_bytes(b"MZpython")
            real_pyw.write_bytes(b"MZpythonw")

            fake_path = os.pathsep.join([str(stub_dir), str(real_dir)])
            with mock.patch.dict(os.environ, {"PATH": fake_path}, clear=False):
                with mock.patch.object(srv_mod.sys, "executable", str(stub_py)):
                    found_py = srv_mod._find_usable_python(platform="win32")
                    found_pyw = srv_mod._find_background_python(platform="win32")
            self.assertEqual(found_py, str(real_py))
            self.assertEqual(found_pyw, str(real_pyw))

    def test_skips_windowsapps_reparse_point_appexeclink(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            stub_dir = Path(tmp) / "Microsoft" / "WindowsApps"
            stub_dir.mkdir(parents=True)
            alias_py = stub_dir / "python.exe"
            alias_py.write_bytes(b"MZstub")

            fake_lstat = mock.Mock()
            fake_lstat.st_mode = 0o100644
            fake_lstat.st_size = 6
            fake_lstat.st_reparse_tag = srv_mod.IO_REPARSE_TAG_APPEXECLINK
            fake_lstat.st_file_attributes = srv_mod.FILE_ATTRIBUTE_REPARSE_POINT

            with mock.patch.object(Path, "lstat", return_value=fake_lstat):
                self.assertTrue(srv_mod._is_windowsapps_alias(alias_py))
                self.assertFalse(srv_mod._is_usable_python(alias_py, platform="win32"))

    def test_windows_daemon_flags_never_combine_detached_and_no_window(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            gui_exe = root / srv_mod.WINDOWS_GUI_NAME
            cli_exe = root / srv_mod.WINDOWS_CLI_NAME
            hider_py = root / "hider.py"
            gui_exe.write_bytes(b"MZgui")
            cli_exe.write_bytes(b"MZcli")
            hider_py.write_text("# legacy", encoding="utf-8")

            # Native GUI daemon launch
            cmd, flags, _, err = srv_mod._build_windows_daemon_launch(
                srv_mod.BackendInfo(kind="native_cli", cli_path=cli_exe, daemon_path=gui_exe, repo_root=root),
                platform="win32",
            )
            self.assertIsNone(err)
            self.assertEqual(cmd, [str(gui_exe)])
            self.assertFalse((flags & srv_mod.DETACHED_PROCESS) and (flags & srv_mod.CREATE_NO_WINDOW))
            self.assertEqual(flags, srv_mod.CREATE_NEW_PROCESS_GROUP)

            # Native CLI without GUI daemon must return explicit error instead of guessing flags.
            cmd_no_gui, _, _, err_no_gui = srv_mod._build_windows_daemon_launch(
                srv_mod.BackendInfo(kind="native_cli", cli_path=cli_exe, daemon_path=None, repo_root=root),
                platform="win32",
            )
            self.assertIsNone(cmd_no_gui)
            self.assertIsNotNone(err_no_gui)

            # Legacy python.exe fallback: passes --quiet and CREATE_NO_WINDOW | CREATE_NEW_PROCESS_GROUP only.
            fake_py = root / "python.exe"
            fake_py.write_bytes(b"MZpy")
            with mock.patch.object(srv_mod, "_find_background_python", return_value=str(fake_py)):
                cmd_leg, flags_leg, _, err_leg = srv_mod._build_windows_daemon_launch(
                    srv_mod.BackendInfo(kind="legacy_python", cli_path=hider_py, daemon_path=hider_py, repo_root=root),
                    platform="win32",
                )
            self.assertIsNone(err_leg)
            self.assertEqual(cmd_leg, [str(fake_py), str(hider_py), "--quiet"])
            self.assertFalse(bool(flags_leg & srv_mod.DETACHED_PROCESS))
            self.assertTrue(bool(flags_leg & srv_mod.CREATE_NO_WINDOW))

            # Legacy pythonw.exe fallback: GUI subsystem uses CREATE_NEW_PROCESS_GROUP only.
            fake_pyw = root / "pythonw.exe"
            fake_pyw.write_bytes(b"MZpyw")
            with mock.patch.object(srv_mod, "_find_background_python", return_value=str(fake_pyw)):
                _, flags_pyw, _, err_pyw = srv_mod._build_windows_daemon_launch(
                    srv_mod.BackendInfo(kind="legacy_python", cli_path=hider_py, daemon_path=hider_py, repo_root=root),
                    platform="win32",
                )
            self.assertIsNone(err_pyw)
            self.assertEqual(flags_pyw, srv_mod.CREATE_NEW_PROCESS_GROUP)


class TestJsonRpcAndSecurityHardening(unittest.TestCase):
    def test_protocol_version_negotiation(self) -> None:
        for supported in ("2025-06-18", "2025-03-26", "2024-11-05"):
            resp = srv_mod.handle_message(
                {
                    "jsonrpc": "2.0",
                    "id": 1,
                    "method": "initialize",
                    "params": {"protocolVersion": supported},
                }
            )
            assert resp is not None
            self.assertEqual(resp["result"]["protocolVersion"], supported)
            self.assertEqual(resp["result"]["serverInfo"]["version"], EXPECTED_VERSION)

        fallback_resp = srv_mod.handle_message(
            {
                "jsonrpc": "2.0",
                "id": 2,
                "method": "initialize",
                "params": {"protocolVersion": "1999-01-01"},
            }
        )
        assert fallback_resp is not None
        self.assertEqual(fallback_resp["result"]["protocolVersion"], srv_mod.DEFAULT_PROTOCOL_VERSION)

    def test_notification_vs_explicit_null_id(self) -> None:
        notif = srv_mod.handle_message({"jsonrpc": "2.0", "method": "notifications/initialized"})
        self.assertIsNone(notif)

        null_id_resp = srv_mod.handle_message({"jsonrpc": "2.0", "id": None, "method": "ping"})
        assert null_id_resp is not None
        self.assertIn("id", null_id_resp)
        self.assertIsNone(null_id_resp["id"])
        self.assertEqual(null_id_resp["result"], {})

        bad_id_resp = srv_mod.handle_message({"jsonrpc": "2.0", "id": True, "method": "ping"})
        assert bad_id_resp is not None
        self.assertEqual(bad_id_resp["error"]["code"], -32600)

    def test_oversized_line_rejected_and_stream_recovers(self) -> None:
        oversized = b'{"jsonrpc":"2.0","id":1,"method":"ping","pad":"' + (b"x" * (srv_mod.MAX_LINE_BYTES + 128)) + b'"}\n'
        valid = b'{"jsonrpc":"2.0","id":2,"method":"ping"}\n'
        buf_in = io.BytesIO(oversized + valid)
        buf_out = io.BytesIO()

        fake_stdin = mock.Mock()
        fake_stdin.buffer = buf_in
        fake_stdout = mock.Mock()
        fake_stdout.buffer = buf_out

        with mock.patch.object(srv_mod.sys, "stdin", fake_stdin), mock.patch.object(srv_mod.sys, "stdout", fake_stdout):
            rc = srv_mod.serve_stdio()

        self.assertEqual(rc, 0)
        lines = [json.loads(line.decode("utf-8")) for line in buf_out.getvalue().split(b"\n") if line]
        self.assertEqual(len(lines), 2)
        self.assertEqual(lines[0]["error"]["code"], -32600)
        self.assertEqual(lines[1]["id"], 2)
        self.assertEqual(lines[1]["result"], {})

    def test_exact_max_line_bytes_crlf_allowed_and_plus_one_rejected(self) -> None:
        prefix = b'{"jsonrpc":"2.0","id":1,"method":"ping","pad":"'
        suffix = b'"}'
        exact_pad_len = srv_mod.MAX_LINE_BYTES - len(prefix) - len(suffix)
        exact_line = prefix + (b"a" * exact_pad_len) + suffix + b"\r\n"
        too_long_line = prefix + (b"b" * (exact_pad_len + 1)) + suffix + b"\r\n"
        self.assertEqual(len(exact_line.rstrip(b"\r\n")), srv_mod.MAX_LINE_BYTES)
        self.assertEqual(len(too_long_line.rstrip(b"\r\n")), srv_mod.MAX_LINE_BYTES + 1)

        buf = io.BytesIO(exact_line + too_long_line)
        line1, too_large1 = srv_mod._read_bounded_line(buf, srv_mod.MAX_LINE_BYTES)
        self.assertFalse(too_large1)
        assert line1 is not None
        self.assertEqual(len(line1), srv_mod.MAX_LINE_BYTES)

        _, too_large2 = srv_mod._read_bounded_line(buf, srv_mod.MAX_LINE_BYTES)
        self.assertTrue(too_large2)

    def test_serve_stdio_strips_leading_utf8_bom_on_first_line(self) -> None:
        first = b"\xef\xbb\xbf" + b'{"jsonrpc":"2.0","id":1,"method":"ping"}\r\n'
        second = b'{"jsonrpc":"2.0","id":2,"method":"ping"}\n'
        buf_in = io.BytesIO(first + second)
        buf_out = io.BytesIO()

        fake_stdin = mock.Mock()
        fake_stdin.buffer = buf_in
        fake_stdout = mock.Mock()
        fake_stdout.buffer = buf_out

        with mock.patch.object(srv_mod.sys, "stdin", fake_stdin), mock.patch.object(srv_mod.sys, "stdout", fake_stdout):
            rc = srv_mod.serve_stdio()

        self.assertEqual(rc, 0)
        lines = [json.loads(line.decode("utf-8")) for line in buf_out.getvalue().split(b"\n") if line]
        self.assertEqual(len(lines), 2)
        self.assertEqual(lines[0]["id"], 1)
        self.assertEqual(lines[0]["result"], {})
        self.assertEqual(lines[1]["id"], 2)
        self.assertEqual(lines[1]["result"], {})

    def test_serve_stdio_does_not_strip_bom_on_second_line(self) -> None:
        first = b'{"jsonrpc":"2.0","id":1,"method":"ping"}\n'
        second = b"\xef\xbb\xbf" + b'{"jsonrpc":"2.0","id":2,"method":"ping"}\n'
        buf_in = io.BytesIO(first + second)
        buf_out = io.BytesIO()

        fake_stdin = mock.Mock()
        fake_stdin.buffer = buf_in
        fake_stdout = mock.Mock()
        fake_stdout.buffer = buf_out

        with mock.patch.object(srv_mod.sys, "stdin", fake_stdin), mock.patch.object(srv_mod.sys, "stdout", fake_stdout):
            rc = srv_mod.serve_stdio()

        self.assertEqual(rc, 0)
        lines = [json.loads(line.decode("utf-8")) for line in buf_out.getvalue().split(b"\n") if line]
        self.assertEqual(len(lines), 2)
        self.assertEqual(lines[0]["id"], 1)
        self.assertEqual(lines[1]["error"]["code"], -32700)

    def test_redact_spaces_and_secrets(self) -> None:
        raw = (
            r"path=C:\Users\John Doe\AppData\Local\coh "
            "Authorization: Bearer abc.def.ghi token=mysecret123 sk-1234567890abcdef"
        )
        redacted = srv_mod._redact_string(raw)
        self.assertNotIn("John Doe", redacted)
        self.assertNotIn("abc.def.ghi", redacted)
        self.assertNotIn("mysecret123", redacted)
        self.assertNotIn("1234567890abcdef", redacted)
        self.assertIn(r"C:\Users\<redacted>\AppData\Local\coh", redacted)


class TestToolValidationAndCrossPlatformPaths(unittest.TestCase):
    def test_argument_validation_rejects_invalid_types_and_paths(self) -> None:
        # start_if_stopped must be bool
        for bad in ("true", 1, None, []):
            payload, is_err = srv_mod.call_tool("overlay_hide", {"start_if_stopped": bad})
            self.assertTrue(is_err)
            self.assertFalse(payload["ok"])

        # force must be bool
        payload, is_err = srv_mod.call_tool("overlay_cleanup_ghost", {"force": "yes"})
        self.assertTrue(is_err)
        self.assertFalse(payload["ok"])

        # Extra unexpected parameters rejected
        payload, is_err = srv_mod.call_tool("overlay_status", {"shell": "whoami"})
        self.assertTrue(is_err)
        self.assertFalse(payload["ok"])

        # NUL byte in output_path rejected
        payload, is_err = srv_mod.call_tool("overlay_clean_capture", {"output_path": "out\x00.png"})
        self.assertTrue(is_err)
        self.assertFalse(payload["ok"])

        # duration_seconds must be finite number in [0.5, MAX_DURATION_SECONDS] and not bool
        for bad_dur in (0, -5, 1e-7, 0.49, True, "10", float("inf"), float("nan"), srv_mod.MAX_DURATION_SECONDS + 1):
            payload, is_err = srv_mod.call_tool(
                "overlay_clean_capture",
                {"output_path": "clip.mp4", "duration_seconds": bad_dur},
            )
            self.assertTrue(is_err, msg=f"Should reject duration_seconds={bad_dur!r}")
            self.assertFalse(payload["ok"])

        # duration_seconds with .png rejected
        payload, is_err = srv_mod.call_tool(
            "overlay_clean_capture",
            {"output_path": "shot.png", "duration_seconds": 5},
        )
        self.assertTrue(is_err)
        self.assertFalse(payload["ok"])

    def test_windows_all_8_tools_with_native_cli_mock(self) -> None:
        fake_backend = srv_mod.BackendInfo(
            kind="native_cli",
            cli_path=Path("C:/bin/codex-overlay-hider-cli.exe"),
            daemon_path=Path("C:/bin/codex-overlay-hider.exe"),
            repo_root=REPO_ROOT,
        )

        native_flags: list[str] = []

        def fake_run_native(cli_path, flag, **kwargs):
            native_flags.append(flag)
            if flag == "--status":
                return {
                    "ok": True,
                    "running": True,
                    "enabled": True,
                    "state": "DEGRADED",
                    "elevation_required": True,
                    "degraded_reason": "uipi_access_denied",
                    "version": EXPECTED_VERSION,
                }
            if flag == "--diagnose":
                return {
                    "ok": True,
                    "path": r"C:\Users\Alice\AppData\Local\codex-overlay-hider",
                    "elevation_required": True,
                }
            if flag in ("--hide", "--show", "--toggle", "--restore"):
                return {"ok": True, "flag": flag, "enabled": flag == "--hide", "hidden_count": 2}
            return {"ok": False, "error": f"unexpected flag {flag}"}

        with (
            mock.patch.object(srv_mod.sys, "platform", "win32"),
            mock.patch.object(srv_mod, "discover_backend", return_value=fake_backend),
            mock.patch.object(srv_mod, "_run_native_cli", side_effect=fake_run_native),
        ):
            st, is_err = srv_mod.call_tool("overlay_status", {})
            self.assertFalse(is_err)
            self.assertTrue(st["elevation_required"])
            self.assertEqual(st["version"], EXPECTED_VERSION)

            for tool_name in ("overlay_hide", "overlay_show", "overlay_toggle", "overlay_restore"):
                res, err = srv_mod.call_tool(tool_name, {})
                self.assertFalse(err, msg=f"{tool_name} failed: {res}")
                self.assertTrue(res["ok"])

            diag, is_err = srv_mod.call_tool("overlay_diagnose", {})
            self.assertFalse(is_err)
            self.assertIn("<redacted>", diag["path"])
            self.assertNotIn("Alice", diag["path"])

            cap, is_err = srv_mod.call_tool("overlay_clean_capture", {"output_path": "shot.png"})
            self.assertTrue(is_err)
            self.assertFalse(cap["supported"])

            ghost, is_err = srv_mod.call_tool("overlay_cleanup_ghost", {})
            self.assertTrue(is_err)
            self.assertFalse(ghost["supported"])

        self.assertIn("--hide", native_flags)
        self.assertIn("--show", native_flags)
        self.assertNotIn("--on", native_flags)
        self.assertNotIn("--off", native_flags)

    def test_windows_legacy_python_still_uses_on_off(self) -> None:
        fake_backend = srv_mod.BackendInfo(
            kind="legacy_python",
            cli_path=REPO_ROOT / "hider.py",
            daemon_path=REPO_ROOT / "hider.py",
            repo_root=REPO_ROOT,
        )
        legacy_flags: list[str] = []

        def fake_legacy(backend, flag, **kwargs):
            legacy_flags.append(flag)
            if flag == "--status":
                return {"ok": True, "running": True, "enabled": False}
            return {"ok": True, "flag": flag}

        with (
            mock.patch.object(srv_mod.sys, "platform", "win32"),
            mock.patch.object(srv_mod, "discover_backend", return_value=fake_backend),
            mock.patch.object(srv_mod, "_run_legacy_hider_cli", side_effect=fake_legacy),
        ):
            _, err_hide = srv_mod.call_tool("overlay_hide", {})
            _, err_show = srv_mod.call_tool("overlay_show", {})
            self.assertFalse(err_hide)
            self.assertFalse(err_show)

        self.assertIn("--on", legacy_flags)
        self.assertIn("--off", legacy_flags)

    def test_windows_native_cli_real_help_contract_if_built(self) -> None:
        cli_exe = REPO_ROOT / "windows" / "bin" / srv_mod.WINDOWS_CLI_NAME
        if not cli_exe.is_file():
            self.skipTest("windows/bin/codex-overlay-hider-cli.exe not built")
        proc = subprocess.run(
            [str(cli_exe), "--help"],
            capture_output=True,
            text=True,
            encoding="utf-8",
            errors="replace",
            timeout=10,
        )
        self.assertEqual(proc.returncode, 0)
        combined = proc.stdout + proc.stderr
        for flag in ("--status", "--hide", "--show", "--toggle", "--restore", "--diagnose"):
            self.assertIn(flag, combined)

    def test_windows_uipi_hint_attached_on_json_v1_output(self) -> None:
        mock_proc = subprocess.CompletedProcess(
            args=["cli", "--status", "--json"],
            returncode=0,
            stdout=json.dumps(
                {
                    "ok": True,
                    "running": True,
                    "elevation_required": True,
                    "degraded_reason": "uipi_access_denied",
                }
            ),
            stderr="",
        )
        with mock.patch.object(srv_mod, "_run_subprocess_cmd", return_value=mock_proc):
            res = srv_mod._run_native_cli(Path("cli.exe"), "--status")
        self.assertTrue(res["ok"])
        self.assertIn("Skydive.exe", res["hint"])

    def test_windows_elevated_ipc_denial_does_not_restart_daemon(self) -> None:
        fake_backend = srv_mod.BackendInfo(
            kind="native_cli",
            cli_path=Path("C:/bin/codex-overlay-hider-cli.exe"),
            daemon_path=Path("C:/bin/codex-overlay-hider.exe"),
            repo_root=REPO_ROOT,
        )
        cases = [
            {"ok": False, "running": False, "error": srv_mod.WINDOWS_IPC_ELEVATED_ERROR},
            {"ok": False, "running": False, "elevation_required": True, "error": "ipc_access_denied"},
        ]
        for status_payload in cases:
            with (
                mock.patch.object(srv_mod.sys, "platform", "win32"),
                mock.patch.object(srv_mod, "discover_backend", return_value=fake_backend),
                mock.patch.object(srv_mod, "_query_windows_status", return_value=dict(status_payload)),
                mock.patch.object(srv_mod, "_start_windows_daemon") as mock_start,
            ):
                st_res, st_err = srv_mod.call_tool("overlay_status", {})
                self.assertTrue(st_err)
                self.assertTrue(st_res["elevation_required"])
                self.assertIn("管理员权限", st_res["hint"])

                hide_res, hide_err = srv_mod.call_tool("overlay_hide", {"start_if_stopped": True})
                self.assertTrue(hide_err)
                self.assertFalse(hide_res["ok"])
                self.assertTrue(hide_res["elevation_required"])
                self.assertIn("管理员权限", hide_res["hint"])
                mock_start.assert_not_called()

    def test_macos_tools_capture_cleanup_diagnose_and_unsupported(self) -> None:
        fake_mac_backend = srv_mod.BackendInfo(
            kind="macos_cli",
            cli_path=Path("/usr/local/bin/codex-overlay-hider"),
            repo_root=REPO_ROOT,
        )
        recorded_calls: list[tuple[str, tuple[str, ...], float]] = []

        def fake_mac_native(cli_path, flag, *, extra_args=(), timeout=10.0, **kwargs):
            recorded_calls.append((flag, extra_args, timeout))
            if flag == "--status":
                return {"ok": True, "cleanCaptureSupported": True, "version": EXPECTED_VERSION}
            if flag == "--diagnose":
                return {"ok": True, "log": "/Users/bob/Library/Logs/coh.log"}
            if flag == "--capture":
                return {"ok": True, "captured": extra_args[0]}
            if flag == "--record":
                return {"ok": True, "recorded": extra_args[0]}
            if flag in ("--cleanup", "--force-cleanup"):
                return {"ok": True, "action": flag}
            return {"ok": False}

        expected_png = str(Path("clean.png").resolve())
        expected_mp4 = str(Path("clean.mp4").resolve())
        with (
            mock.patch.object(srv_mod.sys, "platform", "darwin"),
            mock.patch.object(srv_mod, "discover_backend", return_value=fake_mac_backend),
            mock.patch.object(srv_mod, "_run_native_cli", side_effect=fake_mac_native),
        ):
            st, is_err = srv_mod.call_tool("overlay_status", {})
            self.assertFalse(is_err)
            self.assertFalse(st["supported"])
            self.assertTrue(st["clean_capture_supported"])

            diag, is_err = srv_mod.call_tool("overlay_diagnose", {})
            self.assertFalse(is_err)
            self.assertIn("<redacted>", diag["log"])
            self.assertNotIn("bob", diag["log"])

            cap, is_err = srv_mod.call_tool("overlay_clean_capture", {"output_path": "clean.png"})
            self.assertFalse(is_err)
            self.assertEqual(cap["captured"], expected_png)

            rec, is_err = srv_mod.call_tool(
                "overlay_clean_capture",
                {"output_path": "clean.mp4", "duration_seconds": 12.5},
            )
            self.assertFalse(is_err)
            self.assertEqual(rec["recorded"], expected_mp4)

            ghost, is_err = srv_mod.call_tool("overlay_cleanup_ghost", {"force": True})
            self.assertFalse(is_err)
            self.assertEqual(ghost["action"], "--force-cleanup")

            for win_only in ("overlay_hide", "overlay_show", "overlay_toggle", "overlay_restore"):
                res, err = srv_mod.call_tool(win_only, {})
                self.assertTrue(err)
                self.assertFalse(res["supported"])

        self.assertIn(("--capture", (expected_png,), 45.0), recorded_calls)
        self.assertIn(("--record", (expected_mp4, "--duration", "12.5"), 57.5), recorded_calls)

    def test_macos_status_cli_failure_propagates_not_ok(self) -> None:
        fake_mac_backend = srv_mod.BackendInfo(
            kind="macos_cli",
            cli_path=Path("/usr/local/bin/codex-overlay-hider"),
            repo_root=REPO_ROOT,
        )
        with (
            mock.patch.object(srv_mod.sys, "platform", "darwin"),
            mock.patch.object(srv_mod, "discover_backend", return_value=fake_mac_backend),
            mock.patch.object(
                srv_mod,
                "_run_native_cli",
                return_value={"ok": False, "exit_code": 3, "error": "permission denied"},
            ),
        ):
            st, is_err = srv_mod.call_tool("overlay_status", {})
        self.assertTrue(is_err)
        self.assertFalse(st["ok"])
        self.assertEqual(st["cli_exit_code"], 3)


class TestOverlayMcpServerRoundTrip(unittest.TestCase):
    def test_stdio_initialize_list_and_status(self) -> None:
        requests = [
            {
                "jsonrpc": "2.0",
                "id": 1,
                "method": "initialize",
                "params": {
                    "protocolVersion": "2025-03-26",
                    "capabilities": {},
                    "clientInfo": {"name": "test-client", "version": "0.1.0"},
                },
            },
            {
                "jsonrpc": "2.0",
                "method": "notifications/initialized",
            },
            {
                "jsonrpc": "2.0",
                "id": None,
                "method": "ping",
            },
            {
                "jsonrpc": "2.0",
                "id": 3,
                "method": "tools/list",
            },
            {
                "jsonrpc": "2.0",
                "id": 4,
                "method": "tools/call",
                "params": {"name": "overlay_status", "arguments": {}},
            },
        ]
        stdin_bytes = b"".join(
            (json.dumps(req) + "\r\n").encode("utf-8") for req in requests
        )
        env = os.environ.copy()
        env["CODEX_OVERLAY_HIDER_ROOT"] = str(REPO_ROOT)

        proc = subprocess.run(
            [sys.executable, str(SERVER_PY)],
            input=stdin_bytes,
            capture_output=True,
            timeout=15,
            env=env,
        )
        self.assertEqual(proc.returncode, 0, msg=proc.stderr.decode("utf-8", errors="replace"))
        self.assertNotIn(b"\r", proc.stdout)

        lines = [line for line in proc.stdout.split(b"\n") if line]
        self.assertEqual(len(lines), 4, msg=f"Unexpected stdout lines: {lines!r}")
        responses = [json.loads(line.decode("utf-8")) for line in lines]

        init_resp, null_ping_resp, list_resp, call_resp = responses
        self.assertEqual(init_resp["id"], 1)
        self.assertEqual(init_resp["result"]["protocolVersion"], "2025-03-26")
        self.assertEqual(init_resp["result"]["serverInfo"]["name"], "codex-overlay-hider")
        self.assertEqual(init_resp["result"]["serverInfo"]["version"], EXPECTED_VERSION)

        self.assertIn("id", null_ping_resp)
        self.assertIsNone(null_ping_resp["id"])
        self.assertEqual(null_ping_resp["result"], {})

        tool_names = [t["name"] for t in list_resp["result"]["tools"]]
        self.assertEqual(tool_names, EXPECTED_TOOLS)

        self.assertEqual(call_resp["id"], 4)
        self.assertFalse(call_resp["result"]["isError"])
        content_text = call_resp["result"]["content"][0]["text"]
        parsed_status = json.loads(content_text)
        self.assertIn("ok", parsed_status)
        if sys.platform == "win32":
            self.assertIn("running", parsed_status)
        else:
            self.assertFalse(parsed_status["supported"])


if __name__ == "__main__":
    unittest.main()
