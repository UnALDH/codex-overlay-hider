package ledger

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/UnALDH/codex-overlay-hider/windows/internal/version"
)

type fakeRestorer struct {
	windows  map[uint64]fakeWin
	restored []Entry
	failHWND uint64
}

type fakeWin struct {
	pid   uint32
	start uint64
	cls   string
}

func (f *fakeRestorer) IsWindow(hwnd uint64) bool {
	_, ok := f.windows[hwnd]
	return ok
}

func (f *fakeRestorer) GetWindowIdentity(hwnd uint64) (uint32, uint64, string, bool) {
	w, ok := f.windows[hwnd]
	return w.pid, w.start, w.cls, ok
}

func (f *fakeRestorer) RestoreWindow(e Entry) error {
	if e.HWND == f.failHWND {
		return errors.New("access denied")
	}
	f.restored = append(f.restored, e)
	return nil
}

func TestLedgerPersistenceAndTupleProtection(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.json")
	store, err := Load(path)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	base := Entry{
		HWND:          0x1001,
		PID:           500,
		ProcStartTime: 133000000000000000,
		ClassName:     "OverlayWnd",
		OrigVisible:   true,
		OrigExStyle:   0x00080088,
		OrigAlpha:     255,
		HadAlpha:      true,
		OrigRect:      version.Rect{Right: 800, Bottom: 600},
		Method:        "alpha",
	}
	reused := Entry{
		HWND:          0x1002,
		PID:           600,
		ProcStartTime: 133000000000000001,
		ClassName:     "OverlayWnd",
		OrigVisible:   true,
		Method:        "swp_hide",
	}
	wrongClass := Entry{
		HWND:          0x1003,
		PID:           700,
		ProcStartTime: 133000000000000002,
		ClassName:     "OverlayWnd",
		OrigVisible:   true,
		Method:        "swp_hide",
	}
	for _, e := range []Entry{base, reused, wrongClass} {
		if err := store.Record(e); err != nil {
			t.Fatalf("Record failed: %v", err)
		}
	}

	// 模拟进程崩溃重启后重新从磁盘加载。
	reloaded, err := Load(path)
	if err != nil {
		t.Fatalf("Reload failed: %v", err)
	}
	if reloaded.Count() != 3 {
		t.Fatalf("expected 3 entries after reload, got %d", reloaded.Count())
	}

	fr := &fakeRestorer{
		windows: map[uint64]fakeWin{
			0x1001: {pid: 500, start: 133000000000000000, cls: "OverlayWnd"}, // 精确匹配
			0x1002: {pid: 600, start: 999999999999999999, cls: "OverlayWnd"}, // start time 不一致
			0x1003: {pid: 700, start: 133000000000000002, cls: "Notepad"},    // class 不一致
		},
	}
	sum := reloaded.RestoreAll(fr)
	if sum.Total != 3 || sum.Restored != 1 || sum.Skipped != 2 || len(sum.Errors) != 0 {
		t.Fatalf("unexpected RestoreSummary: %+v", sum)
	}
	if len(fr.restored) != 1 || fr.restored[0].HWND != 0x1001 {
		t.Fatalf("wrong windows restored: %+v", fr.restored)
	}
	if reloaded.Count() != 0 {
		t.Fatalf("expected ledger cleaned after restore, remaining=%d", reloaded.Count())
	}

	// 窗口仍存在但 GetWindowIdentity 返回 ok=false（可能目标已升权无法 OpenProcess）：必须保留记录。
	_ = reloaded.Record(Entry{
		HWND:          0x9001,
		PID:           900,
		ProcStartTime: 133000000000000009,
		ClassName:     "ElevatedOverlay",
		OrigVisible:   true,
		Method:        "swp_hide",
	})
	frUnreadable := &unreadableIdentityRestorer{hwnd: 0x9001}
	sumUnread := reloaded.RestoreAll(frUnreadable)
	if sumUnread.Skipped != 1 || sumUnread.Restored != 0 {
		t.Fatalf("expected unreadable identity skipped, got %+v", sumUnread)
	}
	if reloaded.Count() != 1 {
		t.Fatalf("expected unreadable identity entry preserved for elevated retry, count=%d", reloaded.Count())
	}
}

type unreadableIdentityRestorer struct{ hwnd uint64 }

func (u *unreadableIdentityRestorer) IsWindow(hwnd uint64) bool { return hwnd == u.hwnd }
func (u *unreadableIdentityRestorer) GetWindowIdentity(uint64) (uint32, uint64, string, bool) {
	return 0, 0, "", false
}
func (u *unreadableIdentityRestorer) RestoreWindow(Entry) error { return nil }
