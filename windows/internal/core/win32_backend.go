package core

import (
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"github.com/UnALDH/codex-overlay-hider/windows/internal/ledger"
	"github.com/UnALDH/codex-overlay-hider/windows/internal/version"
	"github.com/UnALDH/codex-overlay-hider/windows/internal/win32"
)

type cachedProcMeta struct {
	startTime uint64
	path      string
	name      string
	token     win32.ProcessTokenInfo
	fetchedAt time.Time
}

// Win32Backend 是生产环境与真实集成测试使用的 Win32 后端实现。
type Win32Backend struct {
	selfPID      uint32
	selfToken    win32.ProcessTokenInfo
	mu           sync.Mutex
	procCache    map[uint32]cachedProcMeta
	cacheTTL     time.Duration
}

// NewWin32Backend 初始化真实 Win32 后端。
func NewWin32Backend() *Win32Backend {
	pid := win32.CurrentPID()
	return &Win32Backend{
		selfPID:   pid,
		selfToken: win32.QueryProcessTokenInfo(pid),
		procCache: make(map[uint32]cachedProcMeta),
		cacheTTL:  2 * time.Second,
	}
}

func (b *Win32Backend) SelfPID() uint32          { return b.selfPID }
func (b *Win32Backend) SelfIntegrityRID() uint32 { return b.selfToken.IntegrityRID }
func (b *Win32Backend) SelfUIAccess() bool       { return b.selfToken.UIAccess }

func (b *Win32Backend) VirtualScreenRect() version.Rect {
	vr := win32.VirtualScreenRect()
	return version.Rect{Left: vr.Left, Top: vr.Top, Right: vr.Right, Bottom: vr.Bottom}
}

func (b *Win32Backend) getProcMeta(pid uint32) cachedProcMeta {
	startTime, _ := win32.QueryProcessCreationTime(pid)
	now := time.Now()
	b.mu.Lock()
	if m, ok := b.procCache[pid]; ok && m.startTime == startTime && startTime != 0 && now.Sub(m.fetchedAt) < b.cacheTTL {
		b.mu.Unlock()
		return m
	}
	b.mu.Unlock()

	path, _ := win32.QueryProcessImagePath(pid)
	name := ""
	if path != "" {
		name = filepath.Base(path)
	}
	tok := win32.QueryProcessTokenInfo(pid)
	meta := cachedProcMeta{
		startTime: startTime,
		path:      path,
		name:      name,
		token:     tok,
		fetchedAt: now,
	}
	b.mu.Lock()
	if len(b.procCache) > 512 {
		clear(b.procCache)
	}
	b.procCache[pid] = meta
	b.mu.Unlock()
	return meta
}

func (b *Win32Backend) EnumWindows() []WinSnapshot {
	hwnds := win32.EnumTopLevelWindows()
	out := make([]WinSnapshot, 0, len(hwnds))
	for _, h := range hwnds {
		if snap, ok := b.InspectWindow(uint64(h)); ok {
			out = append(out, snap)
		}
	}
	return out
}

func (b *Win32Backend) InspectWindow(hwnd uint64) (WinSnapshot, bool) {
	h := uintptr(hwnd)
	if !win32.IsWindow(h) {
		return WinSnapshot{}, false
	}
	pid := win32.GetWindowPID(h)
	if pid == 0 {
		return WinSnapshot{}, false
	}
	rc, ok := win32.GetWindowRect(h)
	if !ok {
		return WinSnapshot{}, false
	}
	exStyle := win32.GetWindowLongPtr(h, win32.GWL_EXSTYLE)
	isLayered := exStyle&win32.WS_EX_LAYERED != 0
	var hasLayerAttrs bool
	var layerAlpha uint8
	var layerFlags uint32
	if isLayered && exStyle&win32.WS_EX_NOREDIRECTIONBITMAP == 0 {
		_, layerAlpha, layerFlags, hasLayerAttrs = win32.GetLayeredWindowAttributes(h)
	}
	meta := b.getProcMeta(pid)
	return WinSnapshot{
		HWND:          hwnd,
		PID:           pid,
		ProcStartTime: meta.startTime,
		ExePath:       meta.path,
		ExeName:       meta.name,
		ClassName:     win32.GetClassName(h),
		Title:         win32.GetWindowText(h),
		Rect: version.Rect{
			Left:   rc.Left,
			Top:    rc.Top,
			Right:  rc.Right,
			Bottom: rc.Bottom,
		},
		Visible:       win32.IsWindowVisible(h),
		Cloaked:       win32.IsWindowCloaked(h),
		ExStyle:       exStyle,
		IsLayered:      isLayered,
		NoRedirBitmap:  exStyle&win32.WS_EX_NOREDIRECTIONBITMAP != 0,
		HasLayerAttrs:  hasLayerAttrs,
		LayerAlpha:     layerAlpha,
		LayerFlags:     layerFlags,
		HasEmptyRegion: win32.IsWindowRegionEmpty(h),
		UIAccess:       meta.token.UIAccess,
		IntegrityRID:  meta.token.IntegrityRID,
		IntegrityName: meta.token.IntegrityLabel,
		TokenReadable: meta.token.Accessible,
	}, true
}

func (b *Win32Backend) IsWindow(hwnd uint64) bool {
	return win32.IsWindow(uintptr(hwnd))
}

func (b *Win32Backend) GetWindowIdentity(hwnd uint64) (pid uint32, procStartTime uint64, className string, ok bool) {
	h := uintptr(hwnd)
	if !win32.IsWindow(h) {
		return 0, 0, "", false
	}
	pid = win32.GetWindowPID(h)
	if pid == 0 {
		return 0, 0, "", false
	}
	procStartTime, _ = win32.QueryProcessCreationTime(pid)
	if procStartTime == 0 {
		return 0, 0, "", false
	}
	return pid, procStartTime, win32.GetClassName(h), true
}

// SelectEffectiveMethod 根据策略与窗口样式选择安全隐藏原语。
// 铁律：对 WS_EX_NOREDIRECTIONBITMAP 窗口绝不强加 WS_EX_LAYERED，也不在 auto 模式使用 SetWindowRgn。
func SelectEffectiveMethod(snap WinSnapshot, strategy version.Strategy) string {
	switch strategy {
	case version.StrategySWPHide:
		return "swp_hide"
	case version.StrategyOffscreen:
		return "offscreen"
	case version.StrategyLegacyRgn:
		return "legacy_rgn"
	case version.StrategyAlpha:
		if snap.NoRedirBitmap {
			// 架构冲突保护：NOREDIRECTIONBITMAP 不可叠加/依赖 LWA_ALPHA。
			return "swp_hide"
		}
		return "alpha"
	default: // auto
		if snap.IsLayered && !snap.NoRedirBitmap {
			return "alpha"
		}
		return "swp_hide"
	}
}

func (b *Win32Backend) HideWindow(snap WinSnapshot, strategy version.Strategy) HideOutcome {
	h := uintptr(snap.HWND)
	method := SelectEffectiveMethod(snap, strategy)
	out := HideOutcome{Method: method}

	switch method {
	case "alpha":
		if snap.IsLayered {
			ck, a, flg, ok := win32.GetLayeredWindowAttributes(h)
			if ok {
				out.HadAlpha = true
				out.SavedAlpha = a
				out.SavedColorKey = ck
				out.SavedLayerFlg = flg
			}
			// 若纯 WS_EX_LAYERED 却属于 UpdateLayeredWindow（GetLayeredWindowAttributes 返回 false），
			// 一律回退 SWP_HIDEWINDOW 以免损坏 per-pixel alpha 状态且无法无损恢复。
			if !ok {
				out.Method = "swp_hide"
				okSWP, code := win32.SetWindowPos(h, 0, 0, 0, 0, 0, win32.SWP_HIDE_SAFE)
				out.Applied = okSWP
				out.ErrCode = code
				if !okSWP {
					out.ErrMsg = fmt.Sprintf("SetWindowPos(SWP_HIDEWINDOW) failed code=%d", code)
				}
				return out
			}
			newFlags := win32.LWA_ALPHA
			var ckApply uint32
			if out.SavedLayerFlg&win32.LWA_COLORKEY != 0 {
				newFlags |= win32.LWA_COLORKEY
				ckApply = out.SavedColorKey
			}
			okSet, code := win32.SetLayeredWindowAttributes(h, ckApply, 0, newFlags)
			out.Applied = okSet
			out.ErrCode = code
			if !okSet {
				out.ErrMsg = fmt.Sprintf("SetLayeredWindowAttributes failed code=%d", code)
			}
			return out
		}
		// 仅在显式 alpha 且不含 WS_EX_NOREDIRECTIONBITMAP 时才临时添加 WS_EX_LAYERED。
		if snap.NoRedirBitmap {
			okSWP, code := win32.SetWindowPos(h, 0, 0, 0, 0, 0, win32.SWP_HIDE_SAFE)
			out.Method = "swp_hide"
			out.Applied = okSWP
			out.ErrCode = code
			return out
		}
		prev, code := win32.SetWindowLongPtr(h, win32.GWL_EXSTYLE, snap.ExStyle|win32.WS_EX_LAYERED)
		if prev == 0 && code != 0 {
			out.ErrCode = code
			out.ErrMsg = fmt.Sprintf("SetWindowLongPtr(+WS_EX_LAYERED) failed code=%d", code)
			return out
		}
		out.AddedLayered = true
		okSet, code := win32.SetLayeredWindowAttributes(h, 0, 0, win32.LWA_ALPHA)
		out.Applied = okSet
		out.ErrCode = code
		if !okSet {
			// 回滚刚刚添加的 WS_EX_LAYERED。
			_, _ = win32.SetWindowLongPtr(h, win32.GWL_EXSTYLE, snap.ExStyle)
			out.AddedLayered = false
			out.ErrMsg = fmt.Sprintf("SetLayeredWindowAttributes failed code=%d", code)
		}
		return out

	case "offscreen":
		vr := win32.VirtualScreenRect()
		w := snap.Rect.Width()
		if w <= 0 {
			w = 100
		}
		hh := snap.Rect.Height()
		if hh <= 0 {
			hh = 100
		}
		targetX := vr.Left - w - 1024
		targetY := vr.Top - hh - 1024
		okSWP, code := win32.SetWindowPos(
			h, 0, targetX, targetY, 0, 0,
			win32.SWP_NOSIZE|win32.SWP_NOZORDER|win32.SWP_NOACTIVATE|win32.SWP_ASYNCWINDOWPOS,
		)
		out.Applied = okSWP
		out.ErrCode = code
		if !okSWP {
			out.ErrMsg = fmt.Sprintf("SetWindowPos(offscreen) failed code=%d", code)
		}
		return out

	case "legacy_rgn":
		if rgnData, hasRgn := win32.GetWindowRegionData(h); hasRgn {
			out.HadRgn = true
			out.OrigRgnData = rgnData
		}
		okRgn, code := win32.ApplyEmptyRegion(h)
		out.Applied = okRgn
		out.ErrCode = code
		if !okRgn {
			out.ErrMsg = fmt.Sprintf("SetWindowRgn(empty) failed code=%d", code)
		}
		return out

	default: // swp_hide
		okSWP, code := win32.SetWindowPos(h, 0, 0, 0, 0, 0, win32.SWP_HIDE_SAFE)
		out.Method = "swp_hide"
		out.Applied = okSWP
		out.ErrCode = code
		if !okSWP {
			out.ErrMsg = fmt.Sprintf("SetWindowPos(SWP_HIDEWINDOW) failed code=%d", code)
		}
		return out
	}
}

func (b *Win32Backend) RestoreWindow(entry ledger.Entry) error {
	h := uintptr(entry.HWND)
	if !win32.IsWindow(h) {
		return nil
	}
	switch entry.Method {
	case "alpha":
		if entry.HadAlpha {
			flags := entry.OrigLayerFlag
			if flags == 0 {
				flags = win32.LWA_ALPHA
			}
			// 若原窗口仅启用 LWA_COLORKEY（未带 LWA_ALPHA），先显式将 Alpha 重置为 255，
			// 再还原原始 flags，防止部分合成路径残留全透明状态。
			if flags&win32.LWA_ALPHA == 0 && flags&win32.LWA_COLORKEY != 0 {
				_, _ = win32.SetLayeredWindowAttributes(h, entry.OrigColorKey, 255, win32.LWA_COLORKEY|win32.LWA_ALPHA)
			}
			ok, code := win32.SetLayeredWindowAttributes(h, entry.OrigColorKey, entry.OrigAlpha, flags)
			if !ok {
				return fmt.Errorf("restore alpha hwnd=0x%x failed code=%d", entry.HWND, code)
			}
		} else {
			// 我们临时加过 WS_EX_LAYERED 时，恢复原 ExStyle。
			if entry.OrigExStyle&win32.WS_EX_LAYERED == 0 {
				_, code := win32.SetWindowLongPtr(h, win32.GWL_EXSTYLE, entry.OrigExStyle)
				if code != 0 {
					return fmt.Errorf("restore exstyle hwnd=0x%x failed code=%d", entry.HWND, code)
				}
			}
		}
		return nil

	case "offscreen":
		ok, code := win32.SetWindowPos(
			h, 0, entry.OrigRect.Left, entry.OrigRect.Top, 0, 0,
			win32.SWP_NOSIZE|win32.SWP_NOZORDER|win32.SWP_NOACTIVATE|win32.SWP_ASYNCWINDOWPOS,
		)
		if !ok {
			return fmt.Errorf("restore offscreen rect hwnd=0x%x failed code=%d", entry.HWND, code)
		}
		if entry.OrigVisible && !win32.IsWindowVisible(h) {
			_, _ = win32.SetWindowPos(h, 0, 0, 0, 0, 0, win32.SWP_SHOW_SAFE)
		}
		return nil

	case "legacy_rgn":
		var data []byte
		if entry.HadRgn {
			data = entry.OrigRgnData
		}
		ok, code := win32.RestoreRegionData(h, data)
		if !ok {
			return fmt.Errorf("restore region hwnd=0x%x failed code=%d", entry.HWND, code)
		}
		return nil

	default: // swp_hide
		// 严格保护：绝不误显原本隐藏的内部窗口！
		if entry.OrigVisible {
			ok, code := win32.SetWindowPos(h, 0, 0, 0, 0, 0, win32.SWP_SHOW_SAFE)
			if !ok {
				return fmt.Errorf("restore show hwnd=0x%x failed code=%d", entry.HWND, code)
			}
		}
		return nil
	}
}
