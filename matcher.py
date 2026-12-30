"""覆盖层窗口候选识别规则（独立模块，便于单元测试与防误伤调优）。"""

from __future__ import annotations

from typing import Iterable, Optional, Set, Union

from config import DEFAULT_DENYLIST_CLASSES, DEFAULT_WHITELIST_CLASSES
from win32_api import (
    WS_CAPTION,
    WS_EX_LAYERED,
    WS_EX_NOACTIVATE,
    WS_EX_NOREDIRECTIONBITMAP,
    WS_EX_TOOLWINDOW,
    WS_EX_TOPMOST,
    WS_EX_TRANSPARENT,
    WS_THICKFRAME,
    WindowInfo,
)


def _normalize_targets(target_processes: Union[str, Iterable[str]]) -> Set[str]:
    if isinstance(target_processes, str):
        return {target_processes.strip().lower()} if target_processes.strip() else set()
    return {t.strip().lower() for t in target_processes if isinstance(t, str) and t.strip()}


def is_overlay_candidate(
    info: WindowInfo,
    target_process: Union[str, Iterable[str]],
    match_all_visible: bool = False,
    whitelist_classes: Optional[Iterable[str]] = None,
    denylist_classes: Optional[Iterable[str]] = None,
) -> bool:
    """判断给定窗口是否为 Codex Computer Use 覆盖层候选窗口。

    支持同时传入单个进程名 str 或进程名列表 Iterable[str]。

    设计原则（防误伤）：
    1. 进程名必须精确匹配（大小写不敏感）。
    2. 类名白名单（如 CodexComputerUseCursorOverlay / CodexComputerUseSwiftOverlay /
       CodexComputerUseWindowCursor）最高优先，即使暂不可见或带非空标题也命中。
    3. 类名黑名单（对话框/提示框等）排除通用规则，防止误伤弹窗。
    4. 通用规则要求具备「鼠标穿透/无焦点」「无重定向位图合成层」或「无标题置顶悬浮层」等组合特征，
       不凭单一 WS_EX_TOOLWINDOW / WS_EX_LAYERED 放行。
    """
    targets = _normalize_targets(target_process)
    if not info.process_name or info.process_name.lower() not in targets:
        return False

    whitelist: Set[str] = set(
        DEFAULT_WHITELIST_CLASSES if whitelist_classes is None else whitelist_classes
    )
    denylist: Set[str] = set(
        DEFAULT_DENYLIST_CLASSES if denylist_classes is None else denylist_classes
    )

    if info.class_name in whitelist:
        return True

    if info.class_name in denylist:
        return False

    if not info.visible:
        return False

    if info.width <= 0 or info.height <= 0:
        return False

    if match_all_visible:
        return True

    ex = info.ex_style
    st = info.style
    has_topmost = bool(ex & WS_EX_TOPMOST)
    has_layered = bool(ex & WS_EX_LAYERED)
    has_transparent = bool(ex & WS_EX_TRANSPARENT)
    has_noactivate = bool(ex & WS_EX_NOACTIVATE)
    has_tool = bool(ex & WS_EX_TOOLWINDOW)
    has_noredir = bool(ex & WS_EX_NOREDIRECTIONBITMAP)
    has_caption = bool(st & WS_CAPTION)
    has_thickframe = bool(st & WS_THICKFRAME)

    # 规则 A: 置顶 + (鼠标穿透 或 不抢焦点)
    if has_topmost and (has_transparent or has_noactivate):
        return True

    # 规则 B: 分层 + (鼠标穿透 或 不抢焦点)
    if has_layered and (has_transparent or has_noactivate):
        return True

    # 规则 C: DirectComposition / Windows.UI.Composition 无重定向位图合成覆盖层
    if has_noredir and (has_topmost or has_transparent or has_noactivate):
        return True

    # 规则 D: 置顶 + 分层，且无标题栏/无普通可调窗口边框
    if has_topmost and has_layered and not info.title and not has_caption and not has_thickframe:
        return True

    # 规则 E: 置顶 + 工具窗，且无标题栏文字与普通边框（常见状态胶囊/边框层）
    if has_topmost and has_tool and not info.title and not has_caption and not has_thickframe:
        return True

    return False
