"""Validation tests for the local Codex marketplace plugin and MCP server."""

from __future__ import annotations

import json
import os
from pathlib import Path
import subprocess
import sys
import unittest

REPO_ROOT = Path(__file__).resolve().parent.parent
MARKETPLACE_JSON = REPO_ROOT / ".agents" / "plugins" / "marketplace.json"
PLUGIN_DIR = REPO_ROOT / "plugins" / "codex-overlay-hider"
PLUGIN_JSON = PLUGIN_DIR / ".codex-plugin" / "plugin.json"
MCP_JSON = PLUGIN_DIR / ".mcp.json"
SERVER_PY = PLUGIN_DIR / "scripts" / "overlay_mcp_server.py"
SKILL_MD = PLUGIN_DIR / "skills" / "overlay-hider" / "SKILL.md"
OPENAI_YAML = PLUGIN_DIR / "skills" / "overlay-hider" / "agents" / "openai.yaml"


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

    def test_plugin_json_schema_and_no_fake_fields(self) -> None:
        data = json.loads(PLUGIN_JSON.read_text(encoding="utf-8"))
        self.assertEqual(data["name"], "codex-overlay-hider")
        self.assertEqual(data["skills"], "./skills/")
        self.assertEqual(data["mcpServers"], "./.mcp.json")
        self.assertIn("interface", data)
        for forbidden in ("settings", "commands", "ui", "keybindings"):
            self.assertNotIn(forbidden, data)

    def test_mcp_json_uses_relative_portable_paths(self) -> None:
        raw = MCP_JSON.read_text(encoding="utf-8")
        self.assertNotIn("C:\\Users\\", raw)
        self.assertNotIn("C:/Users/", raw)
        data = json.loads(raw)
        srv = data["mcpServers"]["codex_overlay_hider"]
        self.assertEqual(srv["command"], "python")
        self.assertEqual(srv["args"], ["./scripts/overlay_mcp_server.py"])
        self.assertEqual(
            srv["enabled_tools"],
            ["overlay_status", "overlay_hide", "overlay_show", "overlay_toggle"],
        )

    def test_skill_and_openai_yaml_exist_and_disable_implicit(self) -> None:
        skill = SKILL_MD.read_text(encoding="utf-8")
        self.assertIn("name: overlay-hider", skill)
        self.assertIn("overlay_status", skill)
        self.assertIn("overlay_hide", skill)
        self.assertIn("overlay_show", skill)
        self.assertIn("overlay_toggle", skill)

        yaml_text = OPENAI_YAML.read_text(encoding="utf-8")
        self.assertIn("allow_implicit_invocation: false", yaml_text)
        self.assertIn('display_name: "Overlay Hider"', yaml_text)


class TestOverlayMcpServerRoundTrip(unittest.TestCase):
    def test_stdio_initialize_list_and_status(self) -> None:
        requests = [
            {
                "jsonrpc": "2.0",
                "id": 1,
                "method": "initialize",
                "params": {
                    "protocolVersion": "2024-11-05",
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
                "id": 2,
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
        # Deliberately send CRLF input to verify Windows stdin line stripping.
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

        init_resp, ping_resp, list_resp, call_resp = responses
        self.assertEqual(init_resp["id"], 1)
        self.assertEqual(init_resp["result"]["serverInfo"]["name"], "codex-overlay-hider")
        self.assertEqual(ping_resp["id"], 2)
        self.assertEqual(ping_resp["result"], {})

        tool_names = [t["name"] for t in list_resp["result"]["tools"]]
        self.assertEqual(
            tool_names,
            ["overlay_status", "overlay_hide", "overlay_show", "overlay_toggle"],
        )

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
