"""单实例 Mutex 与本地命名管道 IPC（纯 Win32 ctypes，零第三方依赖）。"""

from __future__ import annotations

import ctypes
import ctypes.wintypes as wt
import json
import threading
import time
from typing import Any, Callable, Dict, Optional

from win32_api import (
    ERROR_ALREADY_EXISTS,
    ERROR_BROKEN_PIPE,
    ERROR_NO_DATA,
    ERROR_PIPE_BUSY,
    ERROR_PIPE_CONNECTED,
    GENERIC_READ,
    GENERIC_WRITE,
    INVALID_HANDLE_VALUE,
    IS_WINDOWS,
    OPEN_EXISTING,
    PIPE_ACCESS_DUPLEX,
    PIPE_READMODE_BYTE,
    PIPE_TYPE_BYTE,
    PIPE_UNLIMITED_INSTANCES,
    PIPE_WAIT,
    get_session_id,
)

if IS_WINDOWS:
    from win32_api import kernel32


def default_mutex_name(session_id: Optional[int] = None) -> str:
    sid = get_session_id() if session_id is None else session_id
    return f"Local\\CodexOverlayHiderSingleton.{sid}"


def default_pipe_name(session_id: Optional[int] = None) -> str:
    sid = get_session_id() if session_id is None else session_id
    return f"\\\\.\\pipe\\CodexOverlayHider.{sid}"


def ensure_single_instance(mutex_name: Optional[str] = None) -> Optional[int]:
    """尝试获取单实例互斥体；若已在运行则返回 None。"""
    if not IS_WINDOWS:
        return 0
    name = mutex_name or default_mutex_name()
    handle = kernel32.CreateMutexW(None, False, name)
    if not handle:
        return None
    if kernel32.GetLastError() == ERROR_ALREADY_EXISTS:
        kernel32.CloseHandle(handle)
        return None
    return int(handle)


def close_mutex(handle: Optional[int]) -> None:
    if IS_WINDOWS and handle:
        kernel32.CloseHandle(handle)


def _read_line(handle: int, max_bytes: int = 16384) -> bytes:
    buf = bytearray()
    chunk = ctypes.create_string_buffer(1024)
    bytes_read = wt.DWORD(0)
    while len(buf) < max_bytes:
        ok = kernel32.ReadFile(handle, chunk, 1024, ctypes.byref(bytes_read), None)
        if not ok:
            err = kernel32.GetLastError()
            if err in (ERROR_BROKEN_PIPE, ERROR_NO_DATA):
                break
            break
        if bytes_read.value == 0:
            break
        data = chunk.raw[: bytes_read.value]
        nl = data.find(b"\n")
        if nl >= 0:
            buf.extend(data[:nl])
            break
        buf.extend(data)
    return bytes(buf)


def _write_line(handle: int, payload: Dict[str, Any]) -> bool:
    raw = (json.dumps(payload, ensure_ascii=False) + "\n").encode("utf-8")
    written = wt.DWORD(0)
    ok = kernel32.WriteFile(handle, raw, len(raw), ctypes.byref(written), None)
    kernel32.FlushFileBuffers(handle)
    return bool(ok) and written.value == len(raw)


def send_command(
    command: str,
    pipe_name: Optional[str] = None,
    timeout_ms: int = 3000,
    extra: Optional[Dict[str, Any]] = None,
) -> Optional[Dict[str, Any]]:
    """向运行中的守护进程发送 JSON 行指令；未运行或超时返回 None。"""
    if not IS_WINDOWS:
        return None
    name = pipe_name or default_pipe_name()
    deadline = time.monotonic() + max(0.2, timeout_ms / 1000.0)
    handle = INVALID_HANDLE_VALUE

    while time.monotonic() < deadline:
        h = kernel32.CreateFileW(
            name,
            GENERIC_READ | GENERIC_WRITE,
            0,
            None,
            OPEN_EXISTING,
            0,
            None,
        )
        h_val = ctypes.c_void_p(h).value if h is not None else INVALID_HANDLE_VALUE
        if h_val not in (None, 0, INVALID_HANDLE_VALUE):
            handle = h
            break
        err = kernel32.GetLastError()
        if err == ERROR_PIPE_BUSY:
            kernel32.WaitNamedPipeW(name, 200)
            continue
        return None

    if handle == INVALID_HANDLE_VALUE:
        return None

    try:
        req: Dict[str, Any] = {"cmd": command}
        if extra:
            req.update(extra)
        if not _write_line(handle, req):
            return None
        line = _read_line(handle)
        if not line:
            return None
        resp = json.loads(line.decode("utf-8"))
        return resp if isinstance(resp, dict) else {"ok": True, "result": resp}
    except (ValueError, UnicodeDecodeError):
        return None
    finally:
        kernel32.CloseHandle(handle)


class PipeServer:
    """后台线程运行的本地命名管道 IPC 服务端。"""

    def __init__(
        self,
        handler: Callable[[Dict[str, Any]], Dict[str, Any]],
        pipe_name: Optional[str] = None,
    ) -> None:
        self.pipe_name = pipe_name or default_pipe_name()
        self._handler = handler
        self._stop_event = threading.Event()
        self._thread: Optional[threading.Thread] = None

    def start(self) -> bool:
        if not IS_WINDOWS:
            return False
        if self._thread and self._thread.is_alive():
            return True
        self._stop_event.clear()
        self._ready_event = threading.Event()
        self._thread = threading.Thread(target=self._serve_loop, name="ipc-pipe", daemon=True)
        self._thread.start()
        return self._ready_event.wait(timeout=1.5)

    def stop(self) -> None:
        self._stop_event.set()
        if IS_WINDOWS:
            # 轻触管道一次，唤醒阻塞在 ConnectNamedPipe 的服务线程
            try:
                send_command("__noop__", pipe_name=self.pipe_name, timeout_ms=300)
            except Exception:
                pass
        if self._thread and self._thread.is_alive():
            self._thread.join(timeout=1.5)

    def _serve_loop(self) -> None:
        h_pipe = kernel32.CreateNamedPipeW(
            self.pipe_name,
            PIPE_ACCESS_DUPLEX,
            PIPE_TYPE_BYTE | PIPE_READMODE_BYTE | PIPE_WAIT,
            PIPE_UNLIMITED_INSTANCES,
            16384,
            16384,
            0,
            None,
        )
        h_val = ctypes.c_void_p(h_pipe).value if h_pipe is not None else INVALID_HANDLE_VALUE
        if h_val in (None, 0, INVALID_HANDLE_VALUE):
            if hasattr(self, "_ready_event"):
                self._ready_event.set()
            return

        if hasattr(self, "_ready_event"):
            self._ready_event.set()

        try:
            while not self._stop_event.is_set():
                connected = bool(kernel32.ConnectNamedPipe(h_pipe, None))
                if not connected:
                    err = kernel32.GetLastError()
                    if err != ERROR_PIPE_CONNECTED:
                        continue

                try:
                    if self._stop_event.is_set():
                        _write_line(h_pipe, {"ok": False, "error": "shutting_down"})
                        break

                    line = _read_line(h_pipe)
                    if not line:
                        continue

                    try:
                        req = json.loads(line.decode("utf-8"))
                    except (ValueError, UnicodeDecodeError):
                        _write_line(h_pipe, {"ok": False, "error": "invalid_json"})
                        continue

                    if not isinstance(req, dict):
                        _write_line(h_pipe, {"ok": False, "error": "invalid_request"})
                        continue

                    if req.get("cmd") == "__noop__":
                        _write_line(h_pipe, {"ok": True})
                        continue

                    try:
                        resp = self._handler(req)
                    except Exception as exc:
                        resp = {"ok": False, "error": str(exc)}
                    _write_line(h_pipe, resp)
                finally:
                    kernel32.DisconnectNamedPipe(h_pipe)
        finally:
            kernel32.CloseHandle(h_pipe)
