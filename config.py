"""配置读写与默认值管理（纯标准库，零第三方依赖）。"""

from __future__ import annotations

import json
import os
from dataclasses import asdict, dataclass, field
from pathlib import Path
from typing import Any, Dict, List

DEFAULT_PROCESS_NAME = "codex-computer-use.exe"
DEFAULT_WHITELIST_CLASSES = ["CodexComputerUseCursorOverlay"]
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
    target_process: str = DEFAULT_PROCESS_NAME
    enabled_on_start: bool = True
    aggressive: bool = False
    match_all_visible: bool = False
    scan_interval_ms: int = 120
    enable_tray: bool = True
    hotkey: str = DEFAULT_HOTKEY
    whitelist_classes: List[str] = field(default_factory=lambda: list(DEFAULT_WHITELIST_CLASSES))
    denylist_classes: List[str] = field(default_factory=lambda: list(DEFAULT_DENYLIST_CLASSES))

    def to_dict(self) -> Dict[str, Any]:
        return asdict(self)


def get_config_path() -> Path:
    """获取默认配置文件路径（优先 %APPDATA%，无则回退用户主目录）。"""
    appdata = os.environ.get("APPDATA")
    if appdata:
        return Path(appdata) / "codex-overlay-hider" / "config.json"
    return Path.home() / ".codex-overlay-hider" / "config.json"


def _as_str_list(value: Any, fallback: List[str]) -> List[str]:
    if isinstance(value, list) and all(isinstance(item, str) for item in value):
        return [item.strip() for item in value if item.strip()]
    return list(fallback)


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

    target_process = raw.get("target_process", defaults.target_process)
    if not isinstance(target_process, str) or not target_process.strip():
        target_process = defaults.target_process

    hotkey = raw.get("hotkey", defaults.hotkey)
    if not isinstance(hotkey, str):
        hotkey = defaults.hotkey

    return Config(
        target_process=target_process.strip().lower(),
        enabled_on_start=bool(raw.get("enabled_on_start", defaults.enabled_on_start)),
        aggressive=bool(raw.get("aggressive", defaults.aggressive)),
        match_all_visible=bool(raw.get("match_all_visible", defaults.match_all_visible)),
        scan_interval_ms=interval,
        enable_tray=bool(raw.get("enable_tray", defaults.enable_tray)),
        hotkey=hotkey.strip(),
        whitelist_classes=_as_str_list(raw.get("whitelist_classes"), defaults.whitelist_classes),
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
