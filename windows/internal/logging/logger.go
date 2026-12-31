package logging

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	DefaultMaxBytes   int64 = 1 * 1024 * 1024
	DefaultMaxBackups       = 0
)

// Logger 提供极简单文件日志（超限自动截断重置）。
type Logger struct {
	mu       sync.Mutex
	path     string
	maxBytes int64
	f        *os.File
}

// New 打开或创建单文件日志。
func New(path string, maxBytes int64, _ int) (*Logger, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	return &Logger{path: path, maxBytes: maxBytes, f: f}, nil
}

func (l *Logger) Close() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f != nil {
		err := l.f.Close()
		l.f = nil
		return err
	}
	return nil
}

func (l *Logger) logf(level, format string, args ...any) {
	if l == nil {
		return
	}
	line := fmt.Sprintf("%s [%s] %s\n", time.Now().Format(time.RFC3339), level, Redact(fmt.Sprintf(format, args...)))
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return
	}
	if fi, err := l.f.Stat(); err == nil && fi.Size() >= l.maxBytes {
		_ = l.f.Close()
		if nf, oerr := os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600); oerr == nil {
			l.f = nf
		} else {
			l.f = nil
			return
		}
	}
	_, _ = l.f.WriteString(line)
}

func (l *Logger) Debug(format string, args ...any) { l.logf("DEBUG", format, args...) }
func (l *Logger) Info(format string, args ...any)  { l.logf("INFO", format, args...) }
func (l *Logger) Warn(format string, args ...any)  { l.logf("WARN", format, args...) }
func (l *Logger) Error(format string, args ...any) { l.logf("ERROR", format, args...) }

// Dir 返回日志文件所在目录。
func (l *Logger) Dir() string {
	if l == nil {
		return ""
	}
	return filepath.Dir(l.path)
}

// Tail 返回日志末尾最多 n 行。
func (l *Logger) Tail(n int) []string {
	if l == nil || n <= 0 {
		return nil
	}
	b, err := os.ReadFile(l.path)
	if err != nil {
		return nil
	}
	lines := strings.Split(strings.TrimRight(string(b), "\r\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines
}

// Redact 对当前用户主目录路径做轻量脱敏。
func Redact(s string) string {
	home := os.Getenv("USERPROFILE")
	if home == "" {
		return s
	}
	user := filepath.Base(home)
	if user == "" || user == "." {
		return s
	}
	out := strings.ReplaceAll(s, home, strings.ReplaceAll(home, user, "<user>"))
	slashHome := filepath.ToSlash(home)
	return strings.ReplaceAll(out, slashHome, strings.ReplaceAll(slashHome, user, "<user>"))
}
