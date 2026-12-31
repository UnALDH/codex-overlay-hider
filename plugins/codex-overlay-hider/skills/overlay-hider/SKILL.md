---
name: overlay-hider
description: Control the local codex-overlay-hider backend to check status, hide, show, toggle, restore, diagnose, or cleanly capture around the Computer Use blue border and virtual cursor overlay.
---

# Overlay Hider Skill

Use this skill only when the user explicitly invokes `@overlay-hider` or asks to check, hide, show, toggle, restore, diagnose, or cleanly capture around the Codex Computer Use overlay.

## Available MCP Tools (v0.4.0)

- `overlay_status` (read-only): Check whether `codex-overlay-hider` is running, whether hiding is enabled, active backend kind, and any UIPI degradation status.
- `overlay_hide`: Enable hiding of the blue border and virtual cursor overlay on Windows. Pass `start_if_stopped: true` (default) to launch the background daemon when stopped.
- `overlay_show`: Pause hiding and restore overlay windows while keeping the daemon alive (Windows).
- `overlay_toggle`: Toggle the current hiding state of the running daemon (Windows).
- `overlay_restore`: Safely restore any leftover hidden overlay windows (Windows).
- `overlay_diagnose` (read-only): Return a redacted diagnostic snapshot (backend, permissions, detected overlays, and UIPI hints).
- `overlay_clean_capture`: On macOS, invoke `ScreenCaptureKit` to save a clean screenshot (`.png` via `--capture`) or recording (`.mp4` via `--record --duration` when `duration_seconds` in `0.5..3600` is provided; raise `.mcp.json` `tool_timeout_sec` above `120` for longer recordings) excluding overlays. Returns `supported: false` on Windows.
- `overlay_cleanup_ghost`: On macOS, terminate stale `SkyComputerUseService` helper processes (`force: true` uses `--force-cleanup`). Returns `supported: false` on Windows.

## Important Notes

- Keep `allow_implicit_invocation: false`: do not call state-changing tools proactively during unrelated conversations.
- **Native backend priority**: The MCP server prefers native `codex-overlay-hider-cli.exe` / `codex-overlay-hider.exe` (Windows, using `--hide`/`--show`) or `codex-overlay-hider` (macOS), and supports `CODEX_OVERLAY_HIDER_BIN` override. Only when native Windows binaries are absent does it fall back to `hider.py` (`--on`/`--off`), skipping 0-byte and `AppExecLink` reparse-point `WindowsApps` Python store aliases.
- **Windows UIPI (`Skydive.exe`)**: Newer Codex overlay processes such as `Skydive.exe` embed `uiAccess="true"`. If `overlay_status` or `overlay_diagnose` reports `elevation_required: true` or a UIPI `degraded_reason`, a Medium-integrity daemon cannot modify those windows; restart the daemon with administrator privileges or inspect the diagnostic output.
- **macOS SIP boundary**: Under default SIP-enabled macOS, zero-intrusion cross-process single-window hiding is unavailable. Use `overlay_clean_capture` (requires Screen Recording permission) for clean screenshots/recordings or `overlay_cleanup_ghost` to clean up stale helper processes.
- **Optional local hooks**: See `hooks.example.json` (disabled by default). Universal Directory ignores plugin `hooks.json`; on Windows, CUA tool-level hook matchers may need `*` wildcards.
