package ledger

import (
	"encoding/json"
	"errors"
	"os"
	"sync"
	"time"

	"github.com/UnALDH/codex-overlay-hider/windows/internal/config"
	"github.com/UnALDH/codex-overlay-hider/windows/internal/version"
)

// Entry 记录接管一个窗口前捕获的四元组指纹与完整可逆原始状态。
type Entry struct {
	HWND          uint64       `json:"hwnd"`
	PID           uint32       `json:"pid"`
	ProcStartTime uint64       `json:"proc_start_time"`
	ClassName     string       `json:"class_name"`
	OrigVisible   bool         `json:"orig_visible"`
	OrigExStyle   uint32       `json:"orig_ex_style"`
	OrigAlpha     uint8        `json:"orig_alpha"`
	OrigColorKey  uint32       `json:"orig_color_key"`
	OrigLayerFlag uint32       `json:"orig_layer_flag"`
	HadAlpha      bool         `json:"had_alpha"`
	HadRgn        bool         `json:"had_rgn"`
	OrigRgnData   []byte       `json:"orig_rgn_data,omitempty"`
	OrigRect      version.Rect `json:"orig_rect"`
	Method        string       `json:"method"`
	Timestamp     string       `json:"timestamp"`
}

// IdentityMatches 严格校验四元组防 OS 复用 HWND/PID 误伤其他无关窗口。
func (e Entry) IdentityMatches(hwnd uint64, pid uint32, procStartTime uint64, className string) bool {
	if e.HWND == 0 || e.PID == 0 || e.ProcStartTime == 0 {
		return false
	}
	if e.HWND != hwnd || e.PID != pid || e.ProcStartTime != procStartTime {
		return false
	}
	if e.ClassName != "" && e.ClassName != className {
		return false
	}
	return true
}

// Snapshot 持久化到磁盘的 JSON 账本格式。
type Snapshot struct {
	Version string  `json:"version"`
	Entries []Entry `json:"entries"`
}

// RestoreTargetFunc 由 core/win32 backend 提供，用于读取当前真实窗口指纹并执行恢复。
type WindowRestorer interface {
	IsWindow(hwnd uint64) bool
	GetWindowIdentity(hwnd uint64) (pid uint32, procStartTime uint64, className string, ok bool)
	RestoreWindow(entry Entry) error
}

// RestoreSummary 汇总对账恢复结果。
type RestoreSummary struct {
	Total    int      `json:"total"`
	Restored int      `json:"restored"`
	Skipped  int      `json:"skipped"`
	Errors   []string `json:"errors,omitempty"`
}

// Store 线程安全地维护内存与持久化 ledger.json。
type Store struct {
	mu      sync.Mutex
	path    string
	entries map[uint64]Entry
}

// Load 打开或初始化指定路径的恢复账本。
func Load(path string) (*Store, error) {
	s := &Store{
		path:    path,
		entries: make(map[uint64]Entry),
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return s, nil
		}
		return s, err
	}
	var snap Snapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		// 若旧账本损坏，保留空内存表并返回错误供诊断记录。
		return s, err
	}
	for _, e := range snap.Entries {
		if e.HWND != 0 {
			s.entries[e.HWND] = e
		}
	}
	return s, nil
}

// Record 保存或更新某个窗口的原始状态（仅在首次接管时保留原状态，更新时可刷新 method）。
func (s *Store) Record(entry Entry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, ok := s.entries[entry.HWND]; ok &&
		existing.IdentityMatches(entry.HWND, entry.PID, entry.ProcStartTime, entry.ClassName) {
		// 保留最早采集的原始可见态/样式/区域/矩形，仅更新最新 method 与时间戳。
		if entry.Method != "" {
			existing.Method = entry.Method
		}
		existing.Timestamp = time.Now().UTC().Format(time.RFC3339Nano)
		s.entries[entry.HWND] = existing
	} else {
		if entry.Timestamp == "" {
			entry.Timestamp = time.Now().UTC().Format(time.RFC3339Nano)
		}
		s.entries[entry.HWND] = entry
	}
	return s.persistLocked()
}

// Get 查询指定 HWND 的记录副本。
func (s *Store) Get(hwnd uint64) (Entry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[hwnd]
	return e, ok
}

// Delete 移除指定 HWND 的记录并落盘。
func (s *Store) Delete(hwnd uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.entries[hwnd]; !ok {
		return nil
	}
	delete(s.entries, hwnd)
	return s.persistLocked()
}

// DeleteIfIdentityMatches 仅当四元组一致时移除记录（防 EVENT_OBJECT_DESTROY 句柄复用误删新记录）。
func (s *Store) DeleteIfIdentityMatches(hwnd uint64, pid uint32, procStartTime uint64, className string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[hwnd]
	if !ok {
		return nil
	}
	if pid == 0 && procStartTime == 0 && className == "" {
		return nil
	}
	if e.IdentityMatches(hwnd, pid, procStartTime, className) {
		delete(s.entries, hwnd)
		return s.persistLocked()
	}
	return nil
}

// List 返回所有当前记录的快照副本。
func (s *Store) List() []Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Entry, 0, len(s.entries))
	for _, e := range s.entries {
		out = append(out, e)
	}
	return out
}

// Count 返回记录数。
func (s *Store) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.entries)
}

// RestoreAll 严格校对四元组后恢复所有账本窗口，跳过失效或疑似复用的 HWND，并持久化清理结果。
func (s *Store) RestoreAll(restorer WindowRestorer) RestoreSummary {
	entries := s.List()
	summary := RestoreSummary{Total: len(entries)}
	if len(entries) == 0 {
		return summary
	}
	for _, e := range entries {
		if !restorer.IsWindow(e.HWND) {
			summary.Skipped++
			_ = s.Delete(e.HWND)
			continue
		}
		pid, startTime, cls, ok := restorer.GetWindowIdentity(e.HWND)
		if !ok {
			// 窗口仍存在但无法读取身份（可能是目标已升权/临时无权限 OpenProcess）：
			// 保留账本记录，绝不误删也绝不误恢复，待提权后可再次对账。
			summary.Skipped++
			continue
		}
		if !e.IdentityMatches(e.HWND, pid, startTime, cls) {
			// 四元组不一致：判定为句柄复用，绝不误动目标窗口并清理过期条目。
			summary.Skipped++
			_ = s.Delete(e.HWND)
			continue
		}
		if err := restorer.RestoreWindow(e); err != nil {
			summary.Errors = append(summary.Errors, err.Error())
			continue
		}
		summary.Restored++
		_ = s.Delete(e.HWND)
	}
	return summary
}

func (s *Store) persistLocked() error {
	if s.path == "" {
		return nil
	}
	snap := Snapshot{
		Version: version.Version,
		Entries: make([]Entry, 0, len(s.entries)),
	}
	for _, e := range s.entries {
		snap.Entries = append(snap.Entries, e)
	}
	return config.AtomicWriteJSON(s.path, snap)
}
