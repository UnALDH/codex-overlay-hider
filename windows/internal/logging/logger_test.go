package logging

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestLoggerRotationUTF8Safe(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "hider.log")
	l, err := New(logPath, 512, 3)
	if err != nil {
		t.Fatalf("New logger failed: %v", err)
	}
	defer l.Close()

	// 写入大量中文多字节日志触发多轮轮转。
	for i := range 80 {
		l.Info("第 %d 条中文测试日志：隐藏蓝色边框与虚拟鼠标 token=abc123secret C:\\Users\\Alice\\test", i)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir failed: %v", err)
	}
	if len(entries) > 3 {
		t.Fatalf("expected at most 3 rotated log files, got %d", len(entries))
	}
	for _, e := range entries {
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatalf("read %s failed: %v", e.Name(), err)
		}
		if !utf8.Valid(raw) {
			t.Fatalf("file %s contains invalid UTF-8 after rotation", e.Name())
		}
		content := string(raw)
		if strings.Contains(content, "abc123secret") {
			t.Fatalf("file %s leaked secret token", e.Name())
		}
		if strings.Contains(content, `\Alice\`) {
			t.Fatalf("file %s leaked username path", e.Name())
		}
	}
	for _, sample := range []string{
		"c:/users/Alice/AppData/Roaming/x",
		"/Users/Bob/Library/Application Support/x",
		"/home/carol/.config/x",
	} {
		red := Redact(sample)
		if strings.Contains(red, "Alice") || strings.Contains(red, "Bob") || strings.Contains(red, "carol") {
			t.Fatalf("Redact failed to scrub %q -> %q", sample, red)
		}
	}
}
