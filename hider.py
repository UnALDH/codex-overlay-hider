"""codex-overlay-hider: 零侵入隐藏 Codex Computer Use 的蓝色边框与虚拟鼠标覆盖层。

同时覆盖 Rust 后端 (codex-computer-use.exe) 与 Swift 后端 (codex-computer-use-swift.exe)，
仅通过标准 Win32 窗口 API（SetWindowRgn / SetLayeredWindowAttributes / 可选 ShowWindow）
在运行时将覆盖层窗口隐藏起来，不修改 Codex 的任何文件、能力与逻辑。
"""

from __future__ import annotations

import argparse
import ctypes
import ctypes.wintypes as wt
import json
import os
import queue
import signal
import sys
import threading
import time
import traceback
from pathlib import Path
from typing import Any, Callable, Dict, Iterable, Optional, Tuple

from config import DEFAULT_TARGET_PROCESSES, get_log_path, load_config
from core import OverlayHider
from ipc import PipeServer, close_mutex, ensure_single_instance, send_command
from matcher import is_overlay_candidate
from tray import TrayController
from win32_api import (
    IS_WINDOWS,
    LWA_ALPHA,
    PM_REMOVE,
    SW_SHOWNOACTIVATE,
    WM_QUIT,
    WS_EX_LAYERED,
    init_dpi_awareness,
)

if IS_WINDOWS:
    from win32_api import user32

_MAX_LOG_BYTES = 2 * 1024 * 1024  # 2MB 自动截断保留最近内容


def _make_file_logger(enabled: bool) -> Optional[Callable[[str], None]]:
    if not enabled:
        return None
    log_path: Path = get_log_path()
    lock = threading.Lock()

    def write_line(line: str) -> None:
        with lock:
            try:
                log_path.parent.mkdir(parents=True, exist_ok=True)
                if log_path.exists() and log_path.stat().st_size > _MAX_LOG_BYTES:
                    tail = log_path.read_bytes()[-(_MAX_LOG_BYTES // 2) :]
                    log_path.write_bytes(tail)
                with log_path.open("a", encoding="utf-8") as f:
                    f.write(line + "\n")
            except OSError:
                pass

    return write_line


def _dispatch_ipc_client(command: str, quiet: bool) -> int:
    resp = send_command(command, timeout_ms=3000)
    if resp is None:
        if command == "status":
            if not quiet:
                print(json.dumps({"ok": True, "running": False}, ensure_ascii=False))
            return 1
        if not quiet:
            print("codex-overlay-hider 当前未运行。")
        return 1

    if not quiet:
        if command == "status":
            print(json.dumps(resp, ensure_ascii=False, indent=2))
        else:
            enabled = resp.get("enabled")
            if command == "quit":
                print("已发送退出指令，守护进程将恢复窗口并退出。")
            elif isinstance(enabled, bool):
                state_txt = "隐藏中" if enabled else "已暂停（已恢复显示）"
                print(f"当前状态: {state_txt} (已隐藏 {resp.get('hidden_count', 0)} 个窗口)")
            else:
                print(json.dumps(resp, ensure_ascii=False))
    return 0 if resp.get("ok", False) else 1


def cmd_list(
    target_processes: Iterable[str],
    match_all_visible: bool,
    whitelist_classes=None,
    denylist_classes=None,
) -> int:
    targets = list(target_processes)
    hider = OverlayHider(
        target_processes=targets,
        match_all_visible=match_all_visible,
        whitelist_classes=whitelist_classes,
        denylist_classes=denylist_classes,
    )
    wins = hider.enum_windows(only_target=True)
    if not wins:
        print(f"未找到目标进程 {targets} 的顶层窗口（它们当前可能未运行）。")
        return 0
    print(f"找到 {len(wins)} 个属于 {targets} 的顶层窗口:")
    for w in wins:
        hit = is_overlay_candidate(
            w,
            targets,
            match_all_visible=match_all_visible,
            whitelist_classes=whitelist_classes,
            denylist_classes=denylist_classes,
        )
        tag = "[匹配]" if hit else "[忽略]"
        flags = []
        if w.ex_style & WS_EX_LAYERED:
            flags.append("LAYERED")
        if w.ex_style & 0x00200000:  # WS_EX_NOREDIRECTIONBITMAP
            flags.append("NOREDIRBMP")
        flag_str = f" FLAGS={','.join(flags)}" if flags else ""
        print(
            f"  {tag} PROC='{w.process_name}' HWND=0x{w.hwnd:X} PID={w.pid} VIS={w.visible} "
            f"EX=0x{w.ex_style:X} ST=0x{w.style:X}{flag_str} SIZE={w.width}x{w.height} RECT={w.rect} "
            f"CLS='{w.class_name}' TXT='{w.title}'"
        )
    return 0


def cmd_restore(
    target_processes: Iterable[str],
    match_all_visible: bool,
    aggressive: bool,
    quiet: bool,
    whitelist_classes=None,
    denylist_classes=None,
) -> int:
    resp = send_command("off", timeout_ms=1500)
    if resp is not None and resp.get("ok"):
        if not quiet:
            print("已通过运行中实例恢复所有已记录窗口（隐藏已暂停）。")
        return 0

    hider = OverlayHider(
        target_processes=list(target_processes),
        match_all_visible=match_all_visible,
        quiet=quiet,
        whitelist_classes=whitelist_classes,
        denylist_classes=denylist_classes,
    )
    wl = set(hider.whitelist_classes or [])
    for info in hider.enum_windows(only_target=True):
        if info.class_name in wl or info.visible:
            hider.backend.clear_region(info.hwnd, redraw=True)
            if info.ex_style & WS_EX_LAYERED:
                hider.backend.set_layered_alpha(info.hwnd, 0, 255, LWA_ALPHA)
            if aggressive:
                hider.backend.show_window(info.hwnd, SW_SHOWNOACTIVATE)
            hider.log(f"已尝试恢复 PROC='{info.process_name}' HWND=0x{info.hwnd:X} CLS='{info.class_name}'")
    return 0


def _handle_daemon_command(hider: OverlayHider, req: Dict[str, Any]) -> Dict[str, Any]:
    cmd = str(req.get("cmd", "")).strip().lower()
    if cmd == "on":
        return hider.set_enabled(True)
    if cmd == "off":
        return hider.set_enabled(False)
    if cmd == "toggle":
        return hider.toggle_enabled()
    if cmd == "status":
        return hider.status()
    if cmd == "aggressive":
        val = req.get("value")
        if isinstance(val, bool):
            return hider.set_aggressive(val)
        return hider.set_aggressive(not hider.aggressive)
    if cmd == "quit":
        st = hider.status()
        hider.running = False
        st["quitting"] = True
        return st
    return {"ok": False, "error": f"unknown_command: {cmd}"}


def run_daemon(hider: OverlayHider, scan_interval_ms: int, enable_tray: bool) -> int:
    cmd_queue: "queue.Queue[Tuple[Dict[str, Any], threading.Event, Dict[str, Any]]]" = queue.Queue()

    def ipc_handler(req: Dict[str, Any]) -> Dict[str, Any]:
        if str(req.get("cmd", "")).strip().lower() == "status":
            return hider.status()
        done = threading.Event()
        holder: Dict[str, Any] = {}
        cmd_queue.put((req, done, holder))
        if not done.wait(timeout=3.0):
            return {"ok": False, "error": "timeout"}
        return holder.get("resp", {"ok": False, "error": "no_response"})

    ipc_server = PipeServer(ipc_handler)
    ipc_ok = ipc_server.start()

    tray: Optional[TrayController] = None
    if enable_tray:
        tray = TrayController(
            get_status=hider.status,
            on_toggle=lambda: hider.toggle_enabled(),
            on_toggle_aggressive=lambda: hider.set_aggressive(not hider.aggressive),
            on_quit=lambda: setattr(hider, "running", False),
            on_display_change=hider.on_display_change,
            log=hider.log,
            hotkey=hider.hotkey,
        )
        if not tray.start():
            tray = None

    def sync_tray() -> None:
        if tray is not None:
            tray.update()

    hider.set_state_change_callback(sync_tray)

    mode_desc = "强力 rgn+alpha+hide" if hider.aggressive else "无痕 rgn+alpha(+LAYERED)"
    tray_desc = "托盘已启用" if tray is not None else "无托盘模式"
    ipc_desc = "IPC已就绪" if ipc_ok else "IPC未启动"
    hider.log(
        f"守护启动 PID={os.getpid()} 目标={hider.target_processes} "
        f"(模式: {mode_desc}, 兜底扫描: {scan_interval_ms}ms, {tray_desc}, {ipc_desc})"
    )
    hider.install_hooks()
    if hider.enabled:
        hider.scan_once(force=True)
    sync_tray()

    msg = wt.MSG() if IS_WINDOWS else None
    last_scan = time.monotonic()
    last_cleanup = time.monotonic()
    last_hidden_count = -1
    interval_sec = max(0.02, scan_interval_ms / 1000.0)
    exit_reason = "running_flag_false"

    try:
        while hider.running:
            if IS_WINDOWS:
                while user32.PeekMessageW(ctypes.byref(msg), None, 0, 0, PM_REMOVE):
                    if msg.message == WM_QUIT:
                        exit_reason = "WM_QUIT"
                        hider.running = False
                        break
                    user32.TranslateMessage(ctypes.byref(msg))
                    user32.DispatchMessageW(ctypes.byref(msg))

            while True:
                try:
                    req, done, holder = cmd_queue.get_nowait()
                except queue.Empty:
                    break
                try:
                    holder["resp"] = _handle_daemon_command(hider, req)
                    if str(req.get("cmd", "")).strip().lower() == "quit":
                        exit_reason = "IPC_quit"
                except Exception as exc:
                    holder["resp"] = {"ok": False, "error": str(exc)}
                finally:
                    done.set()

            if not hider.running:
                break

            hider.process_rechecks()

            now = time.monotonic()
            if hider.enabled and (now - last_scan >= interval_sec):
                hider.scan_once(force=False)
                last_scan = now

            if now - last_cleanup >= 2.0:
                hider.cleanup_dead_windows()
                last_cleanup = now
                cur_count = len(hider.saved_states)
                if cur_count != last_hidden_count:
                    last_hidden_count = cur_count
                    sync_tray()

            time.sleep(0.015)
    except KeyboardInterrupt:
        exit_reason = "KeyboardInterrupt"
    except Exception as exc:
        exit_reason = f"Exception: {exc}"
        hider.log(f"守护主循环异常退出: {exc}\n{traceback.format_exc()}")
        return 1
    finally:
        ipc_server.stop()
        hider.uninstall_hooks()
        hider.restore_all()
        if tray is not None:
            tray.stop()
        hider.log(f"已停止监听并恢复所有已记录窗口（原因: {exit_reason}）。")
    return 0


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        description="零侵入隐藏 Codex Computer Use 的蓝色边框与虚拟鼠标覆盖层"
    )
    parser.add_argument(
        "--process",
        default=None,
        help=f"指定单个目标进程名（默认同时监听: {', '.join(DEFAULT_TARGET_PROCESSES)}）",
    )
    parser.add_argument(
        "--list",
        action="store_true",
        help="只列出当前检测到的目标进程窗口，不执行隐藏",
    )
    parser.add_argument(
        "--once",
        action="store_true",
        help="只扫描并隐藏一次后退出（不保持后台监听）",
    )
    parser.add_argument(
        "--restore",
        action="store_true",
        help="尝试恢复当前目标进程被裁剪/透明化的可见覆盖层窗口",
    )
    parser.add_argument(
        "--aggressive",
        action="store_true",
        help="强力模式：除置空区域与透明度归零外，还调用 ShowWindow(SW_HIDE)",
    )
    parser.add_argument(
        "--all-visible",
        action="store_true",
        help="匹配目标进程的所有可见顶层窗口（不仅限覆盖层样式）",
    )
    parser.add_argument(
        "--interval",
        type=int,
        default=None,
        help="兜底扫描间隔（毫秒，默认 120）",
    )
    parser.add_argument(
        "--quiet",
        action="store_true",
        help="静默模式（不打印控制台日志，仍可写入日志文件）",
    )

    ctrl = parser.add_mutually_exclusive_group()
    ctrl.add_argument("--on", action="store_true", help="开启运行中实例的隐藏开关")
    ctrl.add_argument("--off", action="store_true", help="暂停运行中实例的隐藏并恢复窗口")
    ctrl.add_argument("--toggle", action="store_true", help="切换运行中实例的隐藏开关")
    ctrl.add_argument("--status", action="store_true", help="查询运行中实例的 JSON 状态")
    ctrl.add_argument("--quit", action="store_true", help="通知运行中实例优雅退出并恢复窗口")

    tray_group = parser.add_mutually_exclusive_group()
    tray_group.add_argument("--tray", action="store_true", help="强制启用系统托盘图标")
    tray_group.add_argument("--no-tray", action="store_true", help="禁用系统托盘图标")
    return parser


def main() -> int:
    dpi_mode = init_dpi_awareness()
    cfg = load_config()
    file_logger = _make_file_logger(cfg.log_to_file)
    parser = build_parser()
    args = parser.parse_args()

    try:
        # 1. IPC 控制指令
        if args.on:
            return _dispatch_ipc_client("on", args.quiet)
        if args.off:
            return _dispatch_ipc_client("off", args.quiet)
        if args.toggle:
            return _dispatch_ipc_client("toggle", args.quiet)
        if args.status:
            return _dispatch_ipc_client("status", args.quiet)
        if args.quit:
            return _dispatch_ipc_client("quit", args.quiet)

        if args.process:
            target_processes = [p.strip().lower() for p in args.process.split(",") if p.strip()]
        else:
            target_processes = list(cfg.target_processes)
        aggressive = True if args.aggressive else cfg.aggressive
        match_all = True if args.all_visible else cfg.match_all_visible
        interval_ms = args.interval if args.interval is not None else cfg.scan_interval_ms

        # 2. 一次性查询 / 恢复 / 单次隐藏
        if args.list:
            return cmd_list(
                target_processes,
                match_all,
                whitelist_classes=cfg.whitelist_classes,
                denylist_classes=cfg.denylist_classes,
            )

        if args.restore:
            return cmd_restore(
                target_processes,
                match_all,
                aggressive,
                args.quiet,
                whitelist_classes=cfg.whitelist_classes,
                denylist_classes=cfg.denylist_classes,
            )

        if args.once:
            hider = OverlayHider.from_config(
                cfg,
                quiet=args.quiet,
                aggressive_override=aggressive,
                match_all_override=match_all,
                target_override=target_processes,
                enabled_override=True,
                log_sink=file_logger,
            )
            count = hider.scan_once(force=True)
            hider.log(f"单次扫描完成，处理了 {count} 个覆盖层窗口。")
            return 0

        # 3. 守护进程模式
        mutex = ensure_single_instance()
        if mutex is None:
            st = send_command("status", timeout_ms=1000)
            msg = "codex-overlay-hider 已在后台运行（不是闪退）。"
            if st and st.get("ok"):
                msg += (
                    f" PID={st.get('pid')} 状态={'隐藏中' if st.get('enabled') else '已暂停'} "
                    f"已隐藏={st.get('hidden_count', 0)}"
                )
            msg += " 可使用 --status / --toggle / --quit 控制。"
            if file_logger:
                file_logger(f"[{time.strftime('%H:%M:%S')}] {msg}")
            if not args.quiet:
                print(msg)
            return 0

        hider = OverlayHider.from_config(
            cfg,
            quiet=args.quiet,
            aggressive_override=aggressive,
            match_all_override=match_all,
            target_override=target_processes,
            log_sink=file_logger,
        )
        hider.log(f"DPI 感知模式: {dpi_mode}，日志文件: {get_log_path()}")

        def handle_stop(signum, frame):
            hider.log(f"收到停止信号: {signum}")
            hider.running = False

        signal.signal(signal.SIGINT, handle_stop)
        signal.signal(signal.SIGTERM, handle_stop)

        enable_tray = cfg.enable_tray
        if args.tray:
            enable_tray = True
        elif args.no_tray:
            enable_tray = False

        try:
            return run_daemon(hider, scan_interval_ms=interval_ms, enable_tray=enable_tray)
        finally:
            close_mutex(mutex)
    except Exception as exc:
        err_text = f"[{time.strftime('%H:%M:%S')}] 未捕获异常退出: {exc}\n{traceback.format_exc()}"
        if file_logger:
            file_logger(err_text)
        if not args.quiet:
            print(err_text, file=sys.stderr, flush=True)
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
