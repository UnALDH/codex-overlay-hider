#!/usr/bin/env python3
"""Zero-dependency stdio MCP server for codex-overlay-hider (v0.4.0)."""

from __future__ import annotations

from dataclasses import dataclass
import json
import math
import os
from pathlib import Path
import re
import shutil
import stat
import subprocess
import sys
import time
from typing import Any, Iterable

SERVER_NAME = "codex-overlay-hider"
SERVER_VERSION = "0.4.0"
DEFAULT_PROTOCOL_VERSION = "2024-11-05"
SUPPORTED_PROTOCOL_VERSIONS = (
    "2025-06-18",
    "2025-03-26",
    "2024-11-05",
)

MAX_LINE_BYTES = 1_048_576  # 1 MiB per JSON-RPC message line
MAX_PATH_LENGTH = 4096
MAX_DURATION_SECONDS = 3600.0
MIN_DURATION_SECONDS = 0.5
MACOS_RECORD_TIMEOUT_SLACK_SECONDS = 45.0
FILE_ATTRIBUTE_REPARSE_POINT = 0x0400
IO_REPARSE_TAG_APPEXECLINK = 0x8000001B

CREATE_NO_WINDOW = 0x08000000
DETACHED_PROCESS = 0x00000008
CREATE_NEW_PROCESS_GROUP = 0x00000200

MACOS_LIMITATION_NOTE = (
    "Default SIP-enabled macOS does not allow zero-intrusion cross-process "
    "per-window alpha/region hiding like Windows. Use overlay_clean_capture "
    "for ScreenCaptureKit capture excluding overlays, or overlay_cleanup_ghost "
    "to terminate stale SkyComputerUseService helper processes."
)

WINDOWS_UIPI_HINT = (
    "Target overlay requires higher integrity (e.g. Skydive.exe with uiAccess='true'). "
    "Medium-integrity processes are blocked by Windows UIPI; run the daemon elevated "
    "or inspect overlay_diagnose for details."
)
WINDOWS_IPC_ELEVATED_ERROR = "ipc_access_denied_daemon_elevated"
WINDOWS_IPC_ELEVATED_HINT = (
    "守护进程可能正在以管理员权限运行，请通过托盘/全局热键控制，或以管理员权限启动 Codex/CLI。"
)

WINDOWS_CLI_NAME = "codex-overlay-hider-cli.exe"
WINDOWS_GUI_NAME = "codex-overlay-hider.exe"
MACOS_CLI_NAME = "codex-overlay-hider"

_REDACT_WIN_USERS_RE = re.compile(
    r"([A-Za-z]:[\\/]+Users[\\/]+)([^\\/\"'\r\n]+?)(?=[\\/]|[\"'\r\n]|$)",
    re.IGNORECASE,
)
_REDACT_POSIX_USERS_RE = re.compile(
    r"(/(?:Users|home)/)([^/\"'\r\n]+?)(?=/|[\"'\r\n]|$)"
)
_REDACT_BEARER_RE = re.compile(r"(Bearer\s+)[^\s\"',;]+", re.IGNORECASE)
_REDACT_KV_SECRET_RE = re.compile(
    r"((?:token|api[_-]?key|secret|password)\s*[=:]\s*)([^\s\"',;&]+)",
    re.IGNORECASE,
)
_REDACT_SK_TOKEN_RE = re.compile(r"\bsk-[A-Za-z0-9_\-]{12,}")
_UNKNOWN_JSON_FLAG_RE = re.compile(
    r"(unknown flag|flag provided but not defined|unrecognized arguments?|unknown option).{0,40}--?json",
    re.IGNORECASE,
)
_LEGACY_HIDDEN_COUNT_RE = re.compile(r"已隐藏\s+(\d+)\s+个")

TOOLS: list[dict[str, Any]] = [
    {
        "name": "overlay_status",
        "description": "Query whether codex-overlay-hider is running, whether hiding is enabled, and any UIPI degradation status.",
        "inputSchema": {
            "type": "object",
            "properties": {},
            "additionalProperties": False,
        },
        "annotations": {
            "readOnlyHint": True,
            "destructiveHint": False,
            "idempotentHint": True,
            "openWorldHint": False,
        },
    },
    {
        "name": "overlay_hide",
        "description": "Enable hiding of the Codex Computer Use blue border and virtual cursor overlay (Windows).",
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
        "annotations": {
            "readOnlyHint": False,
            "destructiveHint": False,
            "idempotentHint": True,
            "openWorldHint": False,
        },
    },
    {
        "name": "overlay_show",
        "description": "Pause hiding and restore the Codex Computer Use overlay windows without exiting the daemon (Windows).",
        "inputSchema": {
            "type": "object",
            "properties": {},
            "additionalProperties": False,
        },
        "annotations": {
            "readOnlyHint": False,
            "destructiveHint": False,
            "idempotentHint": True,
            "openWorldHint": False,
        },
    },
    {
        "name": "overlay_toggle",
        "description": "Toggle the current hiding state of the running codex-overlay-hider daemon (Windows).",
        "inputSchema": {
            "type": "object",
            "properties": {},
            "additionalProperties": False,
        },
        "annotations": {
            "readOnlyHint": False,
            "destructiveHint": False,
            "idempotentHint": False,
            "openWorldHint": False,
        },
    },
    {
        "name": "overlay_restore",
        "description": "Safely restore any leftover hidden overlay windows using persisted restore state or target matching (Windows).",
        "inputSchema": {
            "type": "object",
            "properties": {},
            "additionalProperties": False,
        },
        "annotations": {
            "readOnlyHint": False,
            "destructiveHint": False,
            "idempotentHint": True,
            "openWorldHint": False,
        },
    },
    {
        "name": "overlay_diagnose",
        "description": "Return a redacted diagnostic snapshot (backend, permissions, target overlays, and UIPI degradation hints).",
        "inputSchema": {
            "type": "object",
            "properties": {},
            "additionalProperties": False,
        },
        "annotations": {
            "readOnlyHint": True,
            "destructiveHint": False,
            "idempotentHint": True,
            "openWorldHint": False,
        },
    },
    {
        "name": "overlay_clean_capture",
        "description": (
            "On macOS, capture a clean screenshot (.png via --capture) or recording (.mp4 via --record "
            "when duration_seconds is provided) with ScreenCaptureKit excluding Codex overlays. "
            "Not supported on Windows."
        ),
        "inputSchema": {
            "type": "object",
            "properties": {
                "output_path": {
                    "type": "string",
                    "description": "Destination file path (.png for screenshot, or .mp4 when duration_seconds is set).",
                },
                "duration_seconds": {
                    "type": "number",
                    "description": (
                        "Optional recording duration in seconds (0.5 to 3600) for .mp4 clean recording "
                        "on macOS. Recordings longer than .mcp.json tool_timeout_sec (120s) should raise "
                        "tool_timeout_sec or invoke the CLI directly."
                    ),
                    "minimum": MIN_DURATION_SECONDS,
                    "maximum": MAX_DURATION_SECONDS,
                },
            },
            "required": ["output_path"],
            "additionalProperties": False,
        },
        "annotations": {
            "readOnlyHint": False,
            "destructiveHint": False,
            "idempotentHint": False,
            "openWorldHint": False,
        },
    },
    {
        "name": "overlay_cleanup_ghost",
        "description": (
            "On macOS, terminate stale SkyComputerUseService helper processes causing ghost overlays "
            "(--cleanup or --force-cleanup). Not applicable on Windows."
        ),
        "inputSchema": {
            "type": "object",
            "properties": {
                "force": {
                    "type": "boolean",
                    "description": "If true, pass --force-cleanup instead of graceful --cleanup (default false).",
                    "default": False,
                }
            },
            "additionalProperties": False,
        },
        "annotations": {
            "readOnlyHint": False,
            "destructiveHint": True,
            "idempotentHint": True,
            "openWorldHint": False,
        },
    },
]

_TOOL_SCHEMAS: dict[str, dict[str, Any]] = {
    t["name"]: t["inputSchema"] for t in TOOLS
}


@dataclass(frozen=True)
class BackendInfo:
    kind: str  # "native_cli" | "native_gui" | "legacy_python" | "macos_cli" | "none"
    cli_path: Path | None = None
    daemon_path: Path | None = None
    repo_root: Path | None = None

    @property
    def is_native(self) -> bool:
        return self.kind in ("native_cli", "native_gui", "macos_cli")


def log_stderr(message: str) -> None:
    sys.stderr.write(f"[{SERVER_NAME}] {message}\n")
    sys.stderr.flush()


def _is_windows(platform: str | None = None) -> bool:
    return (platform or sys.platform) == "win32"


def _is_windowsapps_path(path: Path) -> bool:
    return any(part.lower() == "windowsapps" for part in path.parts)


def _is_usable_binary(path: Path, *, platform: str | None = None) -> bool:
    """Return True only if path is a real non-empty executable (skipping WindowsApps 0-byte stubs)."""
    try:
        st = path.stat()
    except OSError:
        return False
    if not stat.S_ISREG(st.st_mode):
        return False
    if st.st_size <= 0:
        return False
    if not _is_windows(platform) and not os.access(path, os.X_OK):
        return False
    return True


def _is_windowsapps_alias(path: Path) -> bool:
    """Detect WindowsApps Python App Execution Aliases (0-byte or reparse-point stubs)."""
    if not _is_windowsapps_path(path):
        return False
    low_name = path.name.lower()
    is_python_stub_name = low_name.startswith("python") and low_name.endswith(".exe")
    try:
        lst = path.lstat()
    except OSError:
        return True
    if stat.S_ISLNK(lst.st_mode):
        return True
    reparse_tag = getattr(lst, "st_reparse_tag", 0) or 0
    file_attrs = getattr(lst, "st_file_attributes", 0) or 0
    if reparse_tag == IO_REPARSE_TAG_APPEXECLINK or (reparse_tag != 0 and is_python_stub_name):
        return True
    if (file_attrs & FILE_ATTRIBUTE_REPARSE_POINT) and is_python_stub_name:
        return True
    if lst.st_size <= 0:
        return True
    return False


def _is_usable_python(path: Path, *, platform: str | None = None) -> bool:
    if _is_windowsapps_alias(path):
        return False
    return _is_usable_binary(path, platform=platform)


def _iter_path_candidates(names: Iterable[str], *, platform: str | None = None) -> Iterable[Path]:
    raw_path = os.environ.get("PATH", "")
    if not raw_path:
        return
    dirs = [entry.strip().strip('"') for entry in raw_path.split(os.pathsep) if entry.strip()]
    win = _is_windows(platform)
    pathext_raw = os.environ.get("PATHEXT", ".EXE;.CMD;.BAT;.COM") if win else ""
    pathexts = [ext.strip() for ext in pathext_raw.split(";") if ext.strip()] if win else []

    seen: set[str] = set()
    for directory in dirs:
        base = Path(directory)
        for name in names:
            candidates = [base / name]
            if win and not Path(name).suffix:
                for ext in pathexts:
                    candidates.append(base / f"{name}{ext.lower()}")
            for candidate in candidates:
                key = os.path.normcase(str(candidate))
                if key in seen:
                    continue
                seen.add(key)
                yield candidate


def _dedupe_paths(paths: Iterable[Path]) -> list[Path]:
    out: list[Path] = []
    seen: set[str] = set()
    for p in paths:
        key = os.path.normcase(str(p))
        if key not in seen:
            seen.add(key)
            out.append(p)
    return out


def _get_plugin_dir(start_file: Path | None = None) -> Path:
    origin = (start_file or Path(__file__)).resolve()
    # Expected layout: <plugin>/scripts/overlay_mcp_server.py
    if origin.parent.name.lower() == "scripts":
        return origin.parent.parent
    return origin.parent


def find_repo_root(start_file: Path | None = None) -> Path | None:
    env_root = os.environ.get("CODEX_OVERLAY_HIDER_ROOT", "").strip()
    if env_root and "\x00" not in env_root:
        candidate = Path(env_root).expanduser().resolve()
        if (
            (candidate / "hider.py").is_file()
            or (candidate / "windows").is_dir()
            or (candidate / "macos").is_dir()
            or (candidate / WINDOWS_CLI_NAME).is_file()
            or (candidate / WINDOWS_GUI_NAME).is_file()
        ):
            return candidate

    origin = (start_file or Path(__file__)).resolve()
    for parent in origin.parents:
        if (
            (parent / "hider.py").is_file()
            or (parent / "windows" / "bin").is_dir()
            or (parent / "macos" / ".build").is_dir()
        ):
            return parent
    return None


def _windows_search_dirs(start_file: Path | None, repo_root: Path | None) -> list[Path]:
    origin = (start_file or Path(__file__)).resolve()
    plugin_dir = _get_plugin_dir(origin)
    dirs: list[Path] = []
    if repo_root is not None:
        dirs.append(repo_root / "windows" / "bin")
        dirs.append(repo_root)
    dirs.extend(
        [
            origin.parent,
            plugin_dir,
            plugin_dir / "bin",
            plugin_dir.parent,
        ]
    )
    return _dedupe_paths(dirs)


def _macos_search_candidates(start_file: Path | None, repo_root: Path | None) -> list[Path]:
    origin = (start_file or Path(__file__)).resolve()
    plugin_dir = _get_plugin_dir(origin)
    candidates: list[Path] = [
        origin.parent / MACOS_CLI_NAME,
        plugin_dir / MACOS_CLI_NAME,
        plugin_dir / "bin" / MACOS_CLI_NAME,
        plugin_dir.parent / MACOS_CLI_NAME,
    ]
    if repo_root is not None:
        candidates.extend(
            [
                repo_root / "macos" / ".build" / "release" / MACOS_CLI_NAME,
                repo_root / "macos" / ".build" / "debug" / MACOS_CLI_NAME,
                repo_root / MACOS_CLI_NAME,
            ]
        )
    return _dedupe_paths(candidates)


def discover_backend(
    start_file: Path | None = None,
    *,
    platform: str | None = None,
    repo_root: Path | None = None,
) -> BackendInfo:
    """Discover the preferred backend (native binary first, legacy hider.py only as fallback)."""
    resolved_root = repo_root if repo_root is not None else find_repo_root(start_file)
    win = _is_windows(platform)

    # 1. Explicit override via CODEX_OVERLAY_HIDER_BIN
    env_bin = os.environ.get("CODEX_OVERLAY_HIDER_BIN", "").strip()
    if env_bin:
        if "\x00" in env_bin:
            log_stderr("Ignoring CODEX_OVERLAY_HIDER_BIN containing NUL byte.")
        else:
            explicit = Path(env_bin).expanduser()
            if win:
                if _is_usable_binary(explicit, platform=platform):
                    low = explicit.name.lower()
                    if low.endswith(".py"):
                        return BackendInfo(
                            kind="legacy_python",
                            cli_path=explicit.resolve(),
                            daemon_path=explicit.resolve(),
                            repo_root=explicit.resolve().parent,
                        )
                    sibling_gui = explicit.with_name(WINDOWS_GUI_NAME)
                    daemon_path: Path | None = None
                    stem = explicit.stem.lower()
                    if stem == Path(WINDOWS_GUI_NAME).stem.lower() or stem.endswith("-gui"):
                        daemon_path = explicit.resolve()
                        kind = "native_gui"
                    else:
                        kind = "native_cli"
                        if _is_usable_binary(sibling_gui, platform=platform):
                            daemon_path = sibling_gui.resolve()
                    return BackendInfo(
                        kind=kind,
                        cli_path=explicit.resolve(),
                        daemon_path=daemon_path,
                        repo_root=resolved_root,
                    )
                log_stderr(f"CODEX_OVERLAY_HIDER_BIN is missing or invalid (0-byte stub?): {explicit}")
            else:
                if _is_usable_binary(explicit, platform=platform):
                    return BackendInfo(
                        kind="macos_cli",
                        cli_path=explicit.resolve(),
                        repo_root=resolved_root,
                    )
                log_stderr(f"CODEX_OVERLAY_HIDER_BIN is missing or not executable: {explicit}")

    # 2. Windows: native CLI -> native GUI -> legacy hider.py
    if win:
        search_dirs = _windows_search_dirs(start_file, resolved_root)
        cli_candidates = [d / WINDOWS_CLI_NAME for d in search_dirs]
        cli_candidates.extend(_iter_path_candidates([WINDOWS_CLI_NAME], platform=platform))

        gui_candidates = [d / WINDOWS_GUI_NAME for d in search_dirs]
        gui_candidates.extend(_iter_path_candidates([WINDOWS_GUI_NAME], platform=platform))

        found_gui: Path | None = None
        for candidate in _dedupe_paths(gui_candidates):
            if _is_usable_binary(candidate, platform=platform):
                found_gui = candidate.resolve()
                break

        for candidate in _dedupe_paths(cli_candidates):
            if _is_usable_binary(candidate, platform=platform):
                resolved_cli = candidate.resolve()
                sibling_gui = resolved_cli.with_name(WINDOWS_GUI_NAME)
                daemon = (
                    sibling_gui.resolve()
                    if _is_usable_binary(sibling_gui, platform=platform)
                    else found_gui
                )
                return BackendInfo(
                    kind="native_cli",
                    cli_path=resolved_cli,
                    daemon_path=daemon,
                    repo_root=resolved_root,
                )

        if found_gui is not None:
            return BackendInfo(
                kind="native_gui",
                cli_path=found_gui,
                daemon_path=found_gui,
                repo_root=resolved_root,
            )

        if resolved_root is not None:
            hider_py = resolved_root / "hider.py"
            if hider_py.is_file():
                return BackendInfo(
                    kind="legacy_python",
                    cli_path=hider_py.resolve(),
                    daemon_path=hider_py.resolve(),
                    repo_root=resolved_root,
                )

        return BackendInfo(kind="none", repo_root=resolved_root)

    # 3. macOS / non-Windows
    mac_candidates = _macos_search_candidates(start_file, resolved_root)
    mac_candidates.extend(_iter_path_candidates([MACOS_CLI_NAME], platform=platform))
    for candidate in _dedupe_paths(mac_candidates):
        if _is_usable_binary(candidate, platform=platform):
            return BackendInfo(
                kind="macos_cli",
                cli_path=candidate.resolve(),
                repo_root=resolved_root,
            )
    return BackendInfo(kind="none", repo_root=resolved_root)


def _find_usable_python(*, platform: str | None = None) -> str | None:
    """Resolve a real Python interpreter, skipping WindowsApps 0-byte store aliases."""
    win = _is_windows(platform)
    exe = Path(sys.executable) if sys.executable else None
    if exe is not None and _is_usable_python(exe, platform=platform):
        return str(exe)

    names = ("python.exe", "python3.exe") if win else ("python3", "python")
    for candidate in _iter_path_candidates(names, platform=platform):
        if _is_usable_python(candidate, platform=platform):
            return str(candidate)
    return None


def _find_background_python(*, platform: str | None = None) -> str | None:
    """Resolve pythonw.exe on Windows (skipping 0-byte stubs), falling back to a usable python."""
    win = _is_windows(platform)
    if win:
        if sys.executable:
            exe = Path(sys.executable)
            pythonw = exe.with_name("pythonw.exe")
            if _is_usable_python(pythonw, platform=platform):
                return str(pythonw)
        for candidate in _iter_path_candidates(("pythonw.exe",), platform=platform):
            if _is_usable_python(candidate, platform=platform):
                return str(candidate)
    return _find_usable_python(platform=platform)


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


def _is_elevated_ipc_denial(payload: dict[str, Any]) -> bool:
    if payload.get("error") == WINDOWS_IPC_ELEVATED_ERROR:
        return True
    if payload.get("ok") is False and payload.get("elevation_required") is True:
        err_text = str(payload.get("error") or "").lower()
        degraded_text = str(payload.get("degraded_reason") or "").lower()
        if (
            payload.get("running") is not True
            or "ipc" in err_text
            or "access_denied" in err_text
            or "pipe" in err_text
            or "ipc" in degraded_text
        ):
            return True
    return False


def _attach_uipi_hint(payload: dict[str, Any]) -> None:
    if _is_elevated_ipc_denial(payload):
        payload.setdefault("elevation_required", True)
        payload.setdefault("hint", WINDOWS_IPC_ELEVATED_HINT)
        return
    degraded = str(payload.get("degraded_reason") or "").lower()
    if payload.get("elevation_required") is True or any(
        token in degraded for token in ("elevation", "uipi", "access_denied")
    ):
        payload.setdefault("hint", WINDOWS_UIPI_HINT)


def _redact_string(text: str) -> str:
    redacted = _REDACT_WIN_USERS_RE.sub(r"\1<redacted>", text)
    redacted = _REDACT_POSIX_USERS_RE.sub(r"\1<redacted>", redacted)
    redacted = _REDACT_BEARER_RE.sub(r"\1<redacted>", redacted)
    redacted = _REDACT_KV_SECRET_RE.sub(r"\1<redacted>", redacted)
    redacted = _REDACT_SK_TOKEN_RE.sub("sk-<redacted>", redacted)
    return redacted


def _redact_payload(value: Any) -> Any:
    if isinstance(value, str):
        return _redact_string(value)
    if isinstance(value, list):
        return [_redact_payload(item) for item in value]
    if isinstance(value, dict):
        return {k: _redact_payload(v) for k, v in value.items()}
    return value


def _run_subprocess_cmd(
    cmd: list[str],
    *,
    cwd: Path | None = None,
    timeout: float = 10.0,
) -> subprocess.CompletedProcess[str]:
    return subprocess.run(
        cmd,
        cwd=str(cwd) if cwd else None,
        capture_output=True,
        text=True,
        encoding="utf-8",
        errors="replace",
        timeout=timeout,
        shell=False,
        **_subprocess_no_window_kwargs(),
    )


def _run_native_cli(
    cli_path: Path,
    flag: str,
    *,
    extra_args: tuple[str, ...] = (),
    include_json: bool = True,
    backend_kind: str = "native_cli",
    timeout: float = 10.0,
) -> dict[str, Any]:
    cmd = [str(cli_path), flag, *extra_args]
    if include_json:
        cmd.append("--json")
    try:
        proc = _run_subprocess_cmd(cmd, cwd=cli_path.parent, timeout=timeout)
    except Exception as exc:
        return {"ok": False, "backend": backend_kind, "error": f"Failed to run {flag}: {exc}"}

    # Graceful compatibility if a binary always prints JSON without accepting --json.
    if (
        include_json
        and proc.returncode == 2
        and not proc.stdout.strip()
        and _UNKNOWN_JSON_FLAG_RE.search(proc.stderr or "")
    ):
        try:
            proc = _run_subprocess_cmd(
                [str(cli_path), flag, *extra_args],
                cwd=cli_path.parent,
                timeout=timeout,
            )
        except Exception as exc:
            return {"ok": False, "backend": backend_kind, "error": f"Failed to run {flag}: {exc}"}

    parsed = _parse_json_output(proc.stdout)
    if parsed is not None:
        parsed.setdefault("ok", proc.returncode == 0)
        parsed.setdefault("backend", backend_kind)
        parsed.setdefault("exit_code", proc.returncode)
        _attach_uipi_hint(parsed)
        return parsed

    result: dict[str, Any] = {
        "ok": proc.returncode == 0,
        "backend": backend_kind,
        "exit_code": proc.returncode,
        "stdout": proc.stdout.strip(),
        "stderr": proc.stderr.strip(),
    }
    if backend_kind == "native_gui" and not result["stdout"]:
        result["note"] = (
            "Executed GUI executable directly without stdout; place "
            f"{WINDOWS_CLI_NAME} alongside it for structured JSON v1 output."
        )
    return result


def _run_legacy_hider_cli(
    backend: BackendInfo,
    flag: str,
    *,
    extra_args: tuple[str, ...] = (),
    timeout: float = 10.0,
) -> dict[str, Any]:
    hider_py = backend.cli_path
    if hider_py is None or not hider_py.is_file():
        return {"ok": False, "backend": "legacy_python", "error": "hider.py not found."}

    python_bin = _find_usable_python()
    if not python_bin:
        return {
            "ok": False,
            "backend": "legacy_python",
            "error": (
                "No usable Python interpreter found (0-byte WindowsApps stubs were skipped). "
                f"Install the native {WINDOWS_CLI_NAME} or set CODEX_OVERLAY_HIDER_BIN."
            ),
        }

    cmd = [python_bin, str(hider_py), flag, *extra_args]
    cwd = backend.repo_root or hider_py.parent
    try:
        proc = _run_subprocess_cmd(cmd, cwd=cwd, timeout=timeout)
    except Exception as exc:
        return {"ok": False, "backend": "legacy_python", "error": f"Failed to run {flag}: {exc}"}

    parsed = _parse_json_output(proc.stdout)
    if parsed is not None:
        parsed.setdefault("ok", proc.returncode == 0)
        parsed.setdefault("backend", "legacy_python")
        parsed.setdefault("exit_code", proc.returncode)
        _attach_uipi_hint(parsed)
        return parsed

    stdout = proc.stdout.strip()
    stderr = proc.stderr.strip()
    payload: dict[str, Any] = {
        "ok": proc.returncode == 0,
        "backend": "legacy_python",
        "exit_code": proc.returncode,
        "stdout": stdout,
        "stderr": stderr,
    }
    if "隐藏中" in stdout:
        payload["enabled"] = True
    elif "已暂停" in stdout:
        payload["enabled"] = False
    match_count = _LEGACY_HIDDEN_COUNT_RE.search(stdout)
    if match_count:
        payload["hidden_count"] = int(match_count.group(1))
    return payload


def _build_windows_daemon_launch(
    backend: BackendInfo,
    *,
    platform: str | None = None,
) -> tuple[list[str] | None, int, Path | None, str | None]:
    """Return (cmd, creationflags, cwd, error) without mutually exclusive Windows flags."""
    if backend.kind in ("native_cli", "native_gui"):
        if backend.daemon_path is None:
            return (
                None,
                0,
                None,
                (
                    f"Native daemon executable ({WINDOWS_GUI_NAME}) not found alongside "
                    f"{WINDOWS_CLI_NAME}. Start the daemon manually or set CODEX_OVERLAY_HIDER_BIN."
                ),
            )
        # GUI subsystem executable has no console: use CREATE_NEW_PROCESS_GROUP only.
        # Never combine DETACHED_PROCESS with CREATE_NO_WINDOW.
        return [str(backend.daemon_path)], CREATE_NEW_PROCESS_GROUP, backend.daemon_path.parent, None

    if backend.kind == "legacy_python":
        hider_py = backend.cli_path
        if hider_py is None or not hider_py.is_file():
            return None, 0, None, "hider.py not found."
        python_bin = _find_background_python(platform=platform)
        if not python_bin:
            return (
                None,
                0,
                None,
                "No usable Python interpreter found for background daemon (WindowsApps 0-byte stubs skipped).",
            )
        is_gui_python = Path(python_bin).name.lower() == "pythonw.exe"
        flags = CREATE_NEW_PROCESS_GROUP if is_gui_python else (CREATE_NO_WINDOW | CREATE_NEW_PROCESS_GROUP)
        cwd = backend.repo_root or hider_py.parent
        return [python_bin, str(hider_py), "--quiet"], flags, cwd, None

    return None, 0, None, "No codex-overlay-hider backend found."


def _query_windows_status(backend: BackendInfo, timeout: float = 10.0) -> dict[str, Any]:
    if backend.kind in ("native_cli", "native_gui") and backend.cli_path is not None:
        return _run_native_cli(
            backend.cli_path,
            "--status",
            include_json=True,
            backend_kind=backend.kind,
            timeout=timeout,
        )
    if backend.kind == "legacy_python":
        return _run_legacy_hider_cli(backend, "--status", timeout=timeout)
    return {
        "ok": False,
        "error": (
            f"Could not locate {WINDOWS_CLI_NAME}, {WINDOWS_GUI_NAME}, or hider.py. "
            "Set CODEX_OVERLAY_HIDER_BIN or CODEX_OVERLAY_HIDER_ROOT."
        ),
    }


def _start_windows_daemon(backend: BackendInfo) -> tuple[bool, str]:
    cmd, flags, cwd, err = _build_windows_daemon_launch(backend)
    if err or cmd is None:
        return False, err or "Failed to construct daemon launch command."
    # Defensive invariant against mutually exclusive Windows creation flags.
    if (flags & DETACHED_PROCESS) and (flags & CREATE_NO_WINDOW):
        return False, "Internal error: DETACHED_PROCESS and CREATE_NO_WINDOW are mutually exclusive."
    try:
        subprocess.Popen(
            cmd,
            cwd=str(cwd) if cwd else None,
            stdin=subprocess.DEVNULL,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
            close_fds=True,
            shell=False,
            creationflags=flags,
        )
    except Exception as exc:
        return False, f"Failed to start daemon: {exc}"

    deadline = time.monotonic() + 3.0
    while time.monotonic() < deadline:
        status = _query_windows_status(backend, timeout=2.0)
        if status.get("running") is True:
            return True, "started"
        time.sleep(0.15)
    return False, "Daemon launched but IPC did not become ready within 3s."


def _validate_path_arg(raw: Any, field_name: str) -> tuple[Path | None, str | None]:
    if not isinstance(raw, str):
        return None, f"Parameter '{field_name}' must be a string."
    if "\x00" in raw:
        return None, f"Parameter '{field_name}' must not contain NUL bytes."
    stripped = raw.strip()
    if not stripped:
        return None, f"Parameter '{field_name}' must be a non-empty file path."
    if len(stripped) > MAX_PATH_LENGTH:
        return None, f"Parameter '{field_name}' exceeds maximum length ({MAX_PATH_LENGTH})."
    path = Path(stripped).expanduser()
    if path.exists() and path.is_dir():
        return None, f"Parameter '{field_name}' must point to a file, not a directory."
    return path, None


def _validate_duration_arg(raw: Any) -> tuple[float | None, str | None]:
    if isinstance(raw, bool) or not isinstance(raw, (int, float)):
        return None, "Parameter 'duration_seconds' must be a positive number."
    value = float(raw)
    if not math.isfinite(value) or value < MIN_DURATION_SECONDS:
        return (
            None,
            f"Parameter 'duration_seconds' must be a finite number >= {MIN_DURATION_SECONDS:g}.",
        )
    if value > MAX_DURATION_SECONDS:
        return (
            None,
            f"Parameter 'duration_seconds' exceeds maximum allowed limit ({MAX_DURATION_SECONDS:g}s).",
        )
    return value, None


def _validate_tool_arguments(name: str, arguments: dict[str, Any]) -> tuple[dict[str, Any] | None, str | None]:
    schema = _TOOL_SCHEMAS.get(name)
    if schema is None:
        return None, f"Unknown tool: {name}"

    allowed_props = schema.get("properties", {})
    if schema.get("additionalProperties") is False:
        extra_keys = sorted(k for k in arguments if k not in allowed_props)
        if extra_keys:
            return None, f"Unexpected parameter(s) for {name}: {', '.join(extra_keys)}."

    required = schema.get("required", [])
    for key in required:
        if key not in arguments:
            return None, f"Missing required parameter '{key}' for {name}."

    cleaned: dict[str, Any] = {}
    if name == "overlay_hide":
        if "start_if_stopped" in arguments:
            val = arguments["start_if_stopped"]
            if not isinstance(val, bool):
                return None, "Parameter 'start_if_stopped' must be a boolean."
            cleaned["start_if_stopped"] = val
        else:
            cleaned["start_if_stopped"] = True

    elif name == "overlay_cleanup_ghost":
        if "force" in arguments:
            val = arguments["force"]
            if not isinstance(val, bool):
                return None, "Parameter 'force' must be a boolean."
            cleaned["force"] = val
        else:
            cleaned["force"] = False

    elif name == "overlay_clean_capture":
        out_path, err = _validate_path_arg(arguments["output_path"], "output_path")
        if err or out_path is None:
            return None, err
        suffix = out_path.suffix.lower()
        duration: float | None = None
        if "duration_seconds" in arguments:
            duration, err = _validate_duration_arg(arguments["duration_seconds"])
            if err or duration is None:
                return None, err
            if suffix != ".mp4":
                return (
                    None,
                    "Parameter 'duration_seconds' is only valid when 'output_path' ends with '.mp4'.",
                )
        else:
            if suffix != ".png":
                return (
                    None,
                    "Parameter 'output_path' must end with '.png' for screenshots (or '.mp4' with duration_seconds).",
                )
        cleaned["output_path"] = out_path
        cleaned["duration_seconds"] = duration

    return cleaned, None


def _handle_non_windows(name: str, args: dict[str, Any], backend: BackendInfo) -> dict[str, Any]:
    cli = backend.cli_path if backend.kind == "macos_cli" else None

    if name == "overlay_status":
        result: dict[str, Any] = {
            "ok": True,
            "platform": sys.platform,
            "supported": False,
            "backend": backend.kind,
            "message": MACOS_LIMITATION_NOTE,
            "tool": name,
        }
        if cli is not None:
            status_payload = _run_native_cli(cli, "--status", include_json=True, backend_kind="macos_cli")
            result["cli_path"] = str(cli)
            result["cli_exit_code"] = status_payload.get("exit_code")
            result["cli_status"] = status_payload
            if status_payload.get("ok") is False:
                result["ok"] = False
                if "error" in status_payload:
                    result["error"] = status_payload["error"]
            if "cleanCaptureSupported" in status_payload:
                result["clean_capture_supported"] = status_payload["cleanCaptureSupported"]
            if "version" in status_payload:
                result["version"] = status_payload["version"]
        return result

    if name == "overlay_diagnose":
        if cli is None:
            return {
                "ok": False,
                "platform": sys.platform,
                "supported": False,
                "backend": backend.kind,
                "error": (
                    f"{MACOS_CLI_NAME} not found. Build macos/ or set CODEX_OVERLAY_HIDER_BIN."
                ),
            }
        diag = _run_native_cli(cli, "--diagnose", include_json=True, backend_kind="macos_cli")
        if not diag.get("ok") and diag.get("exit_code") == 2:
            # Older macOS CLI without --diagnose: compose redacted snapshot from --status and --list.
            status = _run_native_cli(cli, "--status", include_json=True, backend_kind="macos_cli")
            windows = _run_native_cli(cli, "--list", include_json=True, backend_kind="macos_cli")
            diag = {
                "ok": bool(status.get("ok")),
                "platform": sys.platform,
                "backend": "macos_cli",
                "status": status,
                "windows": windows,
                "note": "CLI does not implement --diagnose yet; composed from --status and --list.",
            }
        return _redact_payload(diag)

    if name == "overlay_clean_capture":
        if cli is None:
            return {
                "ok": False,
                "platform": sys.platform,
                "supported": False,
                "backend": backend.kind,
                "error": (
                    f"{MACOS_CLI_NAME} not found. Build macos/ (ScreenCaptureKit) "
                    "or set CODEX_OVERLAY_HIDER_BIN."
                ),
            }
        out_path: Path = args["output_path"].resolve()
        duration: float | None = args["duration_seconds"]
        if duration is not None:
            flag = "--record"
            duration_str = f"{duration:.6f}".rstrip("0").rstrip(".")
            if not duration_str or duration_str == "0":
                return {
                    "ok": False,
                    "platform": sys.platform,
                    "supported": False,
                    "backend": backend.kind,
                    "error": f"Parameter 'duration_seconds' must be >= {MIN_DURATION_SECONDS:g}.",
                }
            extra = (str(out_path), "--duration", duration_str)
            timeout = min(
                duration + MACOS_RECORD_TIMEOUT_SLACK_SECONDS,
                MAX_DURATION_SECONDS + MACOS_RECORD_TIMEOUT_SLACK_SECONDS,
            )
        else:
            flag = "--capture"
            extra = (str(out_path),)
            timeout = 45.0
        payload = _run_native_cli(
            cli,
            flag,
            extra_args=extra,
            include_json=True,
            backend_kind="macos_cli",
            timeout=timeout,
        )
        payload.setdefault("output_path", str(out_path))
        payload.setdefault("platform", sys.platform)
        payload.setdefault("supported", payload.get("ok", False))
        return payload

    if name == "overlay_cleanup_ghost":
        if cli is None:
            return {
                "ok": False,
                "platform": sys.platform,
                "supported": False,
                "backend": backend.kind,
                "error": f"{MACOS_CLI_NAME} not found. Set CODEX_OVERLAY_HIDER_BIN.",
            }
        flag = "--force-cleanup" if args.get("force") else "--cleanup"
        payload = _run_native_cli(cli, flag, include_json=True, backend_kind="macos_cli")
        payload.setdefault("platform", sys.platform)
        payload.setdefault("supported", True)
        return payload

    return {
        "ok": False,
        "platform": sys.platform,
        "supported": False,
        "backend": backend.kind,
        "tool": name,
        "error": f"{name} is only supported on Windows. {MACOS_LIMITATION_NOTE}",
    }


def _handle_windows(name: str, args: dict[str, Any], backend: BackendInfo) -> tuple[dict[str, Any], bool]:
    if name == "overlay_clean_capture":
        return (
            {
                "ok": False,
                "platform": sys.platform,
                "supported": False,
                "tool": name,
                "message": (
                    "overlay_clean_capture uses macOS ScreenCaptureKit and is not supported on Windows. "
                    "On Windows, use overlay_hide to hide overlay windows directly."
                ),
            },
            True,
        )

    if name == "overlay_cleanup_ghost":
        return (
            {
                "ok": False,
                "platform": sys.platform,
                "supported": False,
                "tool": name,
                "message": (
                    "overlay_cleanup_ghost is only applicable on macOS to clean up stale "
                    "SkyComputerUseService helpers. On Windows, use overlay_restore to restore "
                    "leftover hidden overlay windows."
                ),
            },
            True,
        )

    if backend.kind == "none":
        return (
            {
                "ok": False,
                "error": (
                    f"Could not locate {WINDOWS_CLI_NAME}, {WINDOWS_GUI_NAME}, or hider.py. "
                    "Set CODEX_OVERLAY_HIDER_BIN or CODEX_OVERLAY_HIDER_ROOT."
                ),
            },
            True,
        )

    if name == "overlay_status":
        payload = _query_windows_status(backend)
        _attach_uipi_hint(payload)
        # Not running is a valid status response, except when blocked by an elevated daemon pipe.
        is_error = not payload.get("ok", False) and (
            payload.get("running") is not False or _is_elevated_ipc_denial(payload)
        )
        return payload, is_error

    if name == "overlay_hide":
        start_if_stopped: bool = args["start_if_stopped"]
        status = _query_windows_status(backend)
        if _is_elevated_ipc_denial(status):
            status.setdefault("elevation_required", True)
            status.setdefault("hint", WINDOWS_IPC_ELEVATED_HINT)
            return status, True
        started = False
        if not status.get("running"):
            if not start_if_stopped:
                return (
                    {
                        "ok": False,
                        "running": False,
                        "backend": backend.kind,
                        "error": "Daemon is not running and start_if_stopped is false.",
                    },
                    True,
                )
            ok, msg = _start_windows_daemon(backend)
            if not ok:
                return {"ok": False, "running": False, "backend": backend.kind, "error": msg}, True
            started = True

        if backend.is_native and backend.cli_path is not None:
            payload = _run_native_cli(backend.cli_path, "--hide", include_json=True, backend_kind=backend.kind)
        else:
            payload = _run_legacy_hider_cli(backend, "--on")
        if started:
            payload["daemon_started"] = True
        return payload, not payload.get("ok", False)

    if name == "overlay_show":
        if backend.is_native and backend.cli_path is not None:
            payload = _run_native_cli(backend.cli_path, "--show", include_json=True, backend_kind=backend.kind)
        else:
            payload = _run_legacy_hider_cli(backend, "--off")
        return payload, not payload.get("ok", False)

    if name == "overlay_toggle":
        if backend.is_native and backend.cli_path is not None:
            payload = _run_native_cli(backend.cli_path, "--toggle", include_json=True, backend_kind=backend.kind)
        else:
            payload = _run_legacy_hider_cli(backend, "--toggle")
        return payload, not payload.get("ok", False)

    if name == "overlay_restore":
        if backend.is_native and backend.cli_path is not None:
            payload = _run_native_cli(backend.cli_path, "--restore", include_json=True, backend_kind=backend.kind)
        else:
            payload = _run_legacy_hider_cli(backend, "--restore")
        return payload, not payload.get("ok", False)

    if name == "overlay_diagnose":
        if backend.is_native and backend.cli_path is not None:
            payload = _run_native_cli(backend.cli_path, "--diagnose", include_json=True, backend_kind=backend.kind)
            return _redact_payload(payload), not payload.get("ok", False)
        status = _run_legacy_hider_cli(backend, "--status")
        listing = _run_legacy_hider_cli(backend, "--list")
        diag = {
            "ok": bool(status.get("ok") or status.get("running") is False),
            "backend": "legacy_python",
            "version": SERVER_VERSION,
            "status": status,
            "windows": listing,
            "note": (
                "Legacy hider.py does not provide native --diagnose; snapshot composed from "
                "--status and --list with user paths redacted."
            ),
        }
        return _redact_payload(diag), not diag["ok"]

    return {"ok": False, "error": f"Unknown tool: {name}"}, True


def call_tool(name: str, arguments: dict[str, Any] | None) -> tuple[dict[str, Any], bool]:
    raw_args = {} if arguments is None else arguments
    if not isinstance(raw_args, dict):
        return {"ok": False, "error": "Tool arguments must be a JSON object."}, True

    cleaned, err = _validate_tool_arguments(name, raw_args)
    if err or cleaned is None:
        return {"ok": False, "error": err or "Invalid arguments."}, True

    backend = discover_backend()
    if sys.platform != "win32":
        payload = _handle_non_windows(name, cleaned, backend)
        return payload, not payload.get("ok", False)

    return _handle_windows(name, cleaned, backend)


def _jsonrpc_result(req_id: Any, result: dict[str, Any]) -> dict[str, Any]:
    return {"jsonrpc": "2.0", "id": req_id, "result": result}


def _jsonrpc_error(req_id: Any, code: int, message: str) -> dict[str, Any]:
    return {"jsonrpc": "2.0", "id": req_id, "error": {"code": code, "message": message}}


def _negotiate_protocol_version(client_version: Any) -> str:
    if isinstance(client_version, str) and client_version in SUPPORTED_PROTOCOL_VERSIONS:
        return client_version
    return DEFAULT_PROTOCOL_VERSION


def handle_message(msg: dict[str, Any]) -> dict[str, Any] | None:
    has_id = "id" in msg
    if not has_id:
        # Strict JSON-RPC 2.0: missing 'id' denotes a notification; never respond.
        return None

    req_id = msg["id"]
    # Explicit id: null IS a request and must receive a response with id: null.
    if req_id is not None and (isinstance(req_id, bool) or not isinstance(req_id, (str, int))):
        return _jsonrpc_error(None, -32600, "Invalid Request: 'id' must be a string, integer, or null.")

    if msg.get("jsonrpc") != "2.0":
        return _jsonrpc_error(req_id, -32600, "Invalid Request: 'jsonrpc' must be '2.0'.")

    method = msg.get("method")
    if not isinstance(method, str) or not method:
        return _jsonrpc_error(req_id, -32600, "Invalid Request: 'method' must be a non-empty string.")

    raw_params = msg.get("params")
    if "params" in msg and not isinstance(raw_params, dict):
        return _jsonrpc_error(req_id, -32602, "Invalid params: expected an object.")
    params: dict[str, Any] = raw_params if isinstance(raw_params, dict) else {}

    if method == "initialize":
        protocol_version = _negotiate_protocol_version(params.get("protocolVersion"))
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
        if "arguments" in params and params["arguments"] is not None and not isinstance(params["arguments"], dict):
            return _jsonrpc_error(req_id, -32602, "Tool 'arguments' must be an object.")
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


def _drain_oversized_line(stream: Any) -> None:
    while True:
        chunk = stream.readline(65536)
        if not chunk or chunk.endswith(b"\n"):
            break


def _read_bounded_line(stream: Any, max_bytes: int = MAX_LINE_BYTES) -> tuple[bytes | None, bool]:
    """Read a line up to max_bytes (excluding trailing CRLF/LF).

    Returns (None, False) on EOF, (b"", True) if the line exceeded max_bytes
    (with remaining bytes already drained from stream), or (line_bytes, False).
    """
    raw = stream.readline(max_bytes + 2)
    if not raw:
        return None, False
    if len(raw) > max_bytes and not raw.endswith(b"\n"):
        if not (len(raw) == max_bytes + 1 and raw.endswith(b"\r")):
            _drain_oversized_line(stream)
            return b"", True
    line = raw.rstrip(b"\r\n")
    if len(line) > max_bytes:
        return b"", True
    return line, False


def serve_stdio() -> int:
    stream = sys.stdin.buffer
    first_line = True
    try:
        while True:
            line, too_large = _read_bounded_line(stream, MAX_LINE_BYTES)
            if too_large:
                first_line = False
                log_stderr(f"Rejected oversized request line exceeding {MAX_LINE_BYTES} bytes.")
                write_response(
                    _jsonrpc_error(
                        None,
                        -32600,
                        f"Invalid Request: line exceeds maximum size of {MAX_LINE_BYTES} bytes",
                    )
                )
                continue
            if line is None:
                break
            if first_line:
                first_line = False
                if line.startswith(b"\xef\xbb\xbf"):
                    line = line[3:]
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
    except BrokenPipeError:
        return 0
    return 0


if __name__ == "__main__":
    raise SystemExit(serve_stdio())
