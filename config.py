"""配置读写与默认值管理（纯标准库，零第三方依赖）。"""

from __future__ import annotations

import json
import os
from dataclasses import asdict, dataclass, field
from pathlib import Path
from typing import Any, Dict, List

DEFAULT_PROCESS_NAME = "codex-computer-use.exe"
DEFAULT_TARGET_PROCESSES = [
    "codex-computer-use.exe",
    "codex-computer-use-swift.exe",
]
DEFAULT_WHITELIST_CLASSES = [
    "CodexComputerUseCursorOverlay",
    "CodexComputerUseSwiftOverlay",
    "CodexComputerUseWindowCursor",
]
DEFAULT_DENYLIST_CLASSES = [
    "#32770",
    "tooltips_class32",
    "Shell_TrayWnd",
    "NotifyIconOverflowWindow",
    "IME",
    "MSCTFIME UI",
]
DEFAULT_HOTKEY = "Ctrl+Alt+H"


@dataclass
class Config:
    target_processes: List[str] = field(default_factory=lambda: list(DEFAULT_TARGET_PROCESSES))
    enabled_on_start: bool = True
    aggressive: bool = False
    match_all_visible: bool = False
    scan_interval_ms: int = 120
    enable_tray: bool = True
    enable_layered_fallback: bool = True
    log_to_file: bool = True
    hotkey: str = DEFAULT_HOTKEY
    whitelist_classes: List[str] = field(default_factory=lambda: list(DEFAULT_WHITELIST_CLASSES))
    denylist_classes: List[str] = field(default_factory=lambda: list(DEFAULT_DENYLIST_CLASSES))

    @property
    def target_process(self) -> str:
        """向后兼容属性：返回首个目标进程名。"""
        return self.target_processes[0] if self.target_processes else DEFAULT_PROCESS_NAME

    def to_dict(self) -> Dict[str, Any]:
        return asdict(self)


def get_app_data_dir() -> Path:
    """获取应用数据目录（优先 %APPDATA%，无则回退用户主目录）。"""
    appdata = os.environ.get("APPDATA")
    if appdata:
        return Path(appdata) / "codex-overlay-hider"
    return Path.home() / ".codex-overlay-hider"


def get_config_path() -> Path:
    return get_app_data_dir() / "config.json"


def get_log_path() -> Path:
    return get_app_data_dir() / "hider.log"


def _as_str_list(value: Any, fallback: List[str], lower: bool = False) -> List[str]:
    if isinstance(value, list) and all(isinstance(item, str) for item in value):
        items = [item.strip() for item in value if item.strip()]
        if lower:
            items = [item.lower() for item in items]
        return items
    return list(fallback)


def normalize_target_processes(raw_list: Any, raw_single: Any = None) -> List[str]:
    """统一处理新字段 target_processes 与旧字段 target_process。"""
    items: List[str] = []
    if isinstance(raw_list, list):
        for item in raw_list:
            if isinstance(item, str) and item.strip():
                val = item.strip().lower()
                if val not in items:
                    items.append(val)
    if isinstance(raw_single, str) and raw_single.strip():
        val = raw_single.strip().lower()
        if val not in items:
            items.insert(0, val)
    if not items:
        return list(DEFAULT_TARGET_PROCESSES)
    return items


def load_config(path: Path | None = None) -> Config:
    """加载配置文件；文件不存在或损坏时安全回退到默认配置。"""
    cfg_path = path or get_config_path()
    defaults = Config()
    if not cfg_path.exists():
        return defaults

    try:
        raw = json.loads(cfg_path.read_text(encoding="utf-8"))
    except (OSError, ValueError, TypeError):
        return defaults

    if not isinstance(raw, dict):
        return defaults

    interval = raw.get("scan_interval_ms", defaults.scan_interval_ms)
    if not isinstance(interval, int) or isinstance(interval, bool):
        interval = defaults.scan_interval_ms
    interval = max(20, min(interval, 5000))

    target_processes = normalize_target_processes(
        raw.get("target_processes"),
        raw.get("target_process"),
    )

    hotkey = raw.get("hotkey", defaults.hotkey)
    if not isinstance(hotkey, str):
        hotkey = defaults.hotkey

    whitelist = _as_str_list(raw.get("whitelist_classes"), defaults.whitelist_classes)
    # 兼容旧配置：确保内置已知白名单不会丢失
    for known in DEFAULT_WHITELIST_CLASSES:
        if known not in whitelist:
            whitelist.append(known)

    return Config(
        target_processes=target_processes,
        enabled_on_start=bool(raw.get("enabled_on_start", defaults.enabled_on_start)),
        aggressive=bool(raw.get("aggressive", defaults.aggressive)),
        match_all_visible=bool(raw.get("match_all_visible", defaults.match_all_visible)),
        scan_interval_ms=interval,
        enable_tray=bool(raw.get("enable_tray", defaults.enable_tray)),
        enable_layered_fallback=bool(
            raw.get("enable_layered_fallback", defaults.enable_layered_fallback)
        ),
        log_to_file=bool(raw.get("log_to_file", defaults.log_to_file)),
        hotkey=hotkey.strip(),
        whitelist_classes=whitelist,
        denylist_classes=_as_str_list(raw.get("denylist_classes"), defaults.denylist_classes),
    )


def save_config(cfg: Config, path: Path | None = None) -> Path:
    """将配置持久化为 JSON 文件（自动创建父目录）。"""
    cfg_path = path or get_config_path()
    cfg_path.parent.mkdir(parents=True, exist_ok=True)
    cfg_path.write_text(
        json.dumps(cfg.to_dict(), ensure_ascii=False, indent=2) + "\n",
        encoding="utf-8",
    )
    return cfg_path
