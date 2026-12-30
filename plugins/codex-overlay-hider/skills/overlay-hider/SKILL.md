---
name: overlay-hider
description: Control the local codex-overlay-hider daemon to check status, hide, show, or toggle the Computer Use blue border and virtual cursor overlay.
---

# Overlay Hider Skill

Use this skill only when the user explicitly invokes `@overlay-hider` or asks to check, hide, show, or toggle the Codex Computer Use overlay.

## Available MCP Tools

- `overlay_status`: Check whether the `codex-overlay-hider` daemon is running and whether hiding is currently enabled.
- `overlay_hide`: Enable hiding of the blue border and virtual cursor overlay. Pass `start_if_stopped: true` (default) to start the background daemon if it is not running.
- `overlay_show`: Pause hiding and restore the overlay windows while keeping the daemon alive.
- `overlay_toggle`: Switch the current hiding state of the running daemon.

## Notes

- Do not call these tools proactively during unrelated tasks.
- On macOS with default SIP enabled, zero-intrusion cross-process single-window hiding is not available; `overlay_status` reports the platform limitation and invokes the `codex-overlay-hider` CLI when installed.
