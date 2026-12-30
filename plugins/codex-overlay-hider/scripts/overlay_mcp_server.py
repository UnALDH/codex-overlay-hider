#!/usr/bin/env python3
"""Zero-dependency stdio MCP server for codex-overlay-hider."""

from __future__ import annotations

import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import time
from typing import Any

SERVER_NAME = "codex-overlay-hider"
SERVER_VERSION = "0.3.0"
DEFAULT_PROTOCOL_VERSION = "2024-11-05"

CREATE_NO_WINDOW = 0x08000000
DETACHED_PROCESS = 0x00000008
CREATE_NEW_PROCESS_GROUP = 0x00000200

MACOS_LIMITATION_NOTE = (
    "Default SIP-enabled macOS does not allow zero-intrusion cross-process "
    "per-window alpha/region hiding like Windows. The macOS CLI only provides "
    "detection, permission checks, and stale helper cleanup."
)

TOOLS: list[dict[str, Any]] = [
    {
        "name": "overlay_status",
        "description": "Query whether the codex-overlay-hider daemon is running and whether hiding is enabled.",
        "inputSchema": {
            "type": "object",
            "properties": {},
            "additionalProperties": False,
        },
    },
    {
        "name": "overlay_hide",
        "description": "Enable hiding of the Codex Computer Use blue border and virtual cursor overlay.",
        "inputSchema": {
            "type": "object",
            "properties": {
                "start_if_stopped": {
                    "type": "boolean",
                    "description": "If true (default), start the background daemon when it is not running before enabling hiding.",
                    "default": True,
                }
            },
            "additionalProperties": False,
        },
    },
    {
        "name": "overlay_show",
        "description": "Pause hiding and restore the Codex Computer Use overlay windows without exiting the daemon.",
        "inputSchema": {
            "type": "object",
            "properties": {},
            "additionalProperties": False,
        },
    },
    {
        "name": "overlay_toggle",
        "description": "Toggle the current hiding state of the running codex-overlay-hider daemon.",
        "inputSchema": {
            "type": "object",
            "properties": {},
            "additionalProperties": False,
        },
    },
]


def log_stderr(message: str) -> None:
    sys.stderr.write(f"[{SERVER_NAME}] {message}\n")
    sys.stderr.flush()


def find_repo_root(start_file: Path | None = None) -> Path | None:
    env_root = os.environ.get("CODEX_OVERLAY_HIDER_ROOT", "").strip()
    if env_root:
        candidate = Path(env_root).expanduser().resolve()
        if (candidate / "hider.py").is_file() or (candidate / "macos").is_dir():
            return candidate

    origin = (start_file or Path(__file__)).resolve()
    for parent in origin.parents:
        if (parent / "hider.py").is_file():
            return parent
    return None


def _subprocess_no_window_kwargs() -> dict[str, Any]:
    if sys.platform == "win32":
        return {"creationflags": CREATE_NO_WINDOW}
    return {}


def _parse_json_output(raw: str) -> dict[str, Any] | None:
    text = raw.strip()
    if not text:
        return None
    try:
        parsed = json.loads(text)
    except json.JSONDecodeError:
        return None
    return parsed if isinstance(parsed, dict) else {"value": parsed}


def _run_hider_cli(repo_root: Path, flag: str, timeout: float = 10.0) -> dict[str, Any]:
    hider_py = repo_root / "hider.py"
    if not hider_py.is_file():
        return {
            "ok": False,
            "error": f"hider.py not found under repo root: {repo_root}",
        }

    cmd = [sys.executable, str(hider_py), flag]
    try:
        proc = subprocess.run(
            cmd,
            cwd=str(repo_root),
            capture_output=True,
            text=True,
            encoding="utf-8",
            errors="replace",
            timeout=timeout,
            **_subprocess_no_window_kwargs(),
        )
    except Exception as exc:
        return {"ok": False, "error": f"Failed to run {flag}: {exc}"}

    parsed = _parse_json_output(proc.stdout)
    if parsed is not None:
        parsed.setdefault("exit_code", proc.returncode)
        return parsed

    return {
        "ok": proc.returncode == 0,
        "exit_code": proc.returncode,
        "stdout": proc.stdout.strip(),
        "stderr": proc.stderr.strip(),
    }


def _find_background_python() -> str:
    if sys.platform == "win32":
        exe = Path(sys.executable)
        pythonw = exe.with_name("pythonw.exe")
        if pythonw.is_file():
            return str(pythonw)
        found = shutil.which("pythonw")
        if found:
            return found
    return sys.executable


def _start_windows_daemon(repo_root: Path) -> tuple[bool, str]:
    hider_py = repo_root / "hider.py"
    if not hider_py.is_file():
        return False, f"hider.py not found under repo root: {repo_root}"

    python_bin = _find_background_python()
    cmd = [python_bin, str(hider_py)]
    flags = DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP | CREATE_NO_WINDOW
    try:
        subprocess.Popen(
            cmd,
            cwd=str(repo_root),
            stdin=subprocess.DEVNULL,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
            close_fds=True,
            creationflags=flags,
        )
    except Exception as exc:
        return False, f"Failed to start daemon: {exc}"

    deadline = time.monotonic() + 3.0
    while time.monotonic() < deadline:
        status = _run_hider_cli(repo_root, "--status", timeout=2.0)
        if status.get("running") is True:
            return True, "started"
        time.sleep(0.15)
    return False, "Daemon launched but IPC did not become ready within 3s."


def _find_macos_cli(repo_root: Path | None) -> str | None:
    if repo_root:
        candidates = [
            repo_root / "macos" / ".build" / "release" / "codex-overlay-hider",
            repo_root / "macos" / ".build" / "debug" / "codex-overlay-hider",
            repo_root / "codex-overlay-hider",
        ]
        for candidate in candidates:
            if candidate.is_file() and os.access(candidate, os.X_OK):
                return str(candidate)
    return shutil.which("codex-overlay-hider")


def _handle_non_windows(name: str, repo_root: Path | None) -> dict[str, Any]:
    cli = _find_macos_cli(repo_root)
    result: dict[str, Any] = {
        "ok": True,
        "platform": sys.platform,
        "supported": False,
        "message": MACOS_LIMITATION_NOTE,
        "tool": name,
    }
    if name == "overlay_status" and cli:
        try:
            proc = subprocess.run(
                [cli, "--status", "--json"],
                capture_output=True,
                text=True,
                encoding="utf-8",
                errors="replace",
                timeout=10.0,
            )
            parsed = _parse_json_output(proc.stdout)
            result["cli_path"] = cli
            result["cli_exit_code"] = proc.returncode
            result["cli_status"] = parsed if parsed is not None else proc.stdout.strip()
        except Exception as exc:
            result["cli_error"] = str(exc)
    elif name != "overlay_status":
        result["ok"] = False
        result["error"] = f"{name} is only supported on Windows. {MACOS_LIMITATION_NOTE}"
    return result


def call_tool(name: str, arguments: dict[str, Any] | None) -> tuple[dict[str, Any], bool]:
    args = arguments if isinstance(arguments, dict) else {}
    repo_root = find_repo_root()

    if sys.platform != "win32":
        payload = _handle_non_windows(name, repo_root)
        return payload, not payload.get("ok", False)

    if repo_root is None:
        return (
            {
                "ok": False,
                "error": (
                    "Could not locate codex-overlay-hider repo root (hider.py). "
                    "Set CODEX_OVERLAY_HIDER_ROOT environment variable."
                ),
            },
            True,
        )

    if name == "overlay_status":
        payload = _run_hider_cli(repo_root, "--status")
        # Not running is a valid status response, not an MCP tool error.
        is_error = not payload.get("ok", False) and payload.get("running") is not False
        return payload, is_error

    if name == "overlay_hide":
        start_if_stopped = bool(args.get("start_if_stopped", True))
        status = _run_hider_cli(repo_root, "--status")
        started = False
        if not status.get("running"):
            if not start_if_stopped:
                return (
                    {
                        "ok": False,
                        "running": False,
                        "error": "Daemon is not running and start_if_stopped is false.",
                    },
                    True,
                )
            ok, msg = _start_windows_daemon(repo_root)
            if not ok:
                return {"ok": False, "running": False, "error": msg}, True
            started = True
        payload = _run_hider_cli(repo_root, "--on")
        if started:
            payload["daemon_started"] = True
        return payload, not payload.get("ok", False)

    if name == "overlay_show":
        payload = _run_hider_cli(repo_root, "--off")
        return payload, not payload.get("ok", False)

    if name == "overlay_toggle":
        payload = _run_hider_cli(repo_root, "--toggle")
        return payload, not payload.get("ok", False)

    return {"ok": False, "error": f"Unknown tool: {name}"}, True


def _jsonrpc_result(req_id: Any, result: dict[str, Any]) -> dict[str, Any]:
    return {"jsonrpc": "2.0", "id": req_id, "result": result}


def _jsonrpc_error(req_id: Any, code: int, message: str) -> dict[str, Any]:
    return {"jsonrpc": "2.0", "id": req_id, "error": {"code": code, "message": message}}


def handle_message(msg: dict[str, Any]) -> dict[str, Any] | None:
    req_id = msg.get("id")
    method = msg.get("method")
    params = msg.get("params") if isinstance(msg.get("params"), dict) else {}

    # Notifications have no id and expect no response.
    if req_id is None:
        return None

    if method == "initialize":
        client_version = params.get("protocolVersion")
        protocol_version = (
            client_version if isinstance(client_version, str) and client_version else DEFAULT_PROTOCOL_VERSION
        )
        return _jsonrpc_result(
            req_id,
            {
                "protocolVersion": protocol_version,
                "capabilities": {"tools": {}},
                "serverInfo": {"name": SERVER_NAME, "version": SERVER_VERSION},
            },
        )

    if method == "ping":
        return _jsonrpc_result(req_id, {})

    if method == "tools/list":
        return _jsonrpc_result(req_id, {"tools": TOOLS})

    if method == "tools/call":
        name = params.get("name")
        if not isinstance(name, str) or not name:
            return _jsonrpc_error(req_id, -32602, "Missing tool name in tools/call.")
        arguments = params.get("arguments")
        payload, is_error = call_tool(name, arguments if isinstance(arguments, dict) else {})
        return _jsonrpc_result(
            req_id,
            {
                "content": [
                    {
                        "type": "text",
                        "text": json.dumps(payload, ensure_ascii=False, indent=2),
                    }
                ],
                "structuredContent": payload,
                "isError": is_error,
            },
        )

    return _jsonrpc_error(req_id, -32601, f"Method not found: {method}")


def write_response(payload: dict[str, Any]) -> None:
    raw = (json.dumps(payload, ensure_ascii=False) + "\n").encode("utf-8")
    sys.stdout.buffer.write(raw)
    sys.stdout.buffer.flush()


def serve_stdio() -> int:
    while True:
        raw_line = sys.stdin.buffer.readline()
        if not raw_line:
            break
        line = raw_line.rstrip(b"\r\n")
        if not line:
            continue
        try:
            decoded = line.decode("utf-8")
            msg = json.loads(decoded)
        except (UnicodeDecodeError, json.JSONDecodeError) as exc:
            log_stderr(f"Invalid JSON input: {exc}")
            write_response(_jsonrpc_error(None, -32700, f"Parse error: {exc}"))
            continue
        if not isinstance(msg, dict):
            write_response(_jsonrpc_error(None, -32600, "Invalid Request: expected JSON object"))
            continue
        response = handle_message(msg)
        if response is not None:
            write_response(response)
    return 0


if __name__ == "__main__":
    raise SystemExit(serve_stdio())
