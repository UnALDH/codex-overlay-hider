package logging

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultMaxBytes 单个日志文件上限 2 MiB。
	DefaultMaxBytes int64 = 2 * 1024 * 1024
	// DefaultMaxBackups 最多保留 3 份轮转历史（总上限约 2MB × 3）。
	DefaultMaxBackups = 3
)

var (
	reSecret    = regexp.MustCompile(`(?i)(bearer\s+|token["']?\s*[:=]\s*["']?|api[_-]?key["']?\s*[:=]\s*["']?|secret["']?\s*[:=]\s*["']?|password["']?\s*[:=]\s*["']?)([^\s"',;]+)`)
	reUserWin   = regexp.MustCompile(`(?i)([a-z]:[\\/]users[\\/])([^\\/]+)`)
	reUserPosix = regexp.MustCompile(`(/(?:Users|home)/)([^/\s]+)`)
)

// Redact 对日志和诊断快照做基础脱敏（移除令牌/密钥与 Windows/POSIX 用户名路径）。
func Redact(s string) string {
	s = reSecret.ReplaceAllString(s, `${1}<redacted>`)
	s = reUserWin.ReplaceAllString(s, `${1}<user>`)
	s = reUserPosix.ReplaceAllString(s, `${1}<user>`)
	return s
}

// Logger 实现按文件尺寸整文件轮转（绝不截半破坏 UTF-8 多字节字符）的并发安全日志器。
type Logger struct {
	mu         sync.Mutex
	path       string
	maxBytes   int64
	maxBackups int
	file       *os.File
	curSize    int64
}

// New 创建并打开指定路径的轮转日志器。
func New(path string, maxBytes int64, maxBackups int) (*Logger, error) {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	if maxBackups <= 0 {
		maxBackups = DefaultMaxBackups
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	l := &Logger{
		path:       path,
		maxBytes:   maxBytes,
		maxBackups: maxBackups,
	}
	if err := l.openLocked(); err != nil {
		return nil, err
	}
	return l, nil
}

func (l *Logger) openLocked() error {
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return err
	}
	l.file = f
	l.curSize = info.Size()
	return nil
}

// Path 返回当前主日志文件绝对路径。
func (l *Logger) Path() string {
	return l.path
}

// Dir 返回日志所在目录。
func (l *Logger) Dir() string {
	return filepath.Dir(l.path)
}

// Log 写入一条脱敏且带时间戳的结构化文本日志。
func (l *Logger) Log(level, format string, args ...any) {
	if l == nil {
		return
	}
	msg := fmt.Sprintf(format, args...)
	msg = Redact(strings.ReplaceAll(strings.ReplaceAll(msg, "\r", " "), "\n", " "))
	line := fmt.Sprintf("%s [%s] %s\n", time.Now().Format(time.RFC3339Nano), strings.ToUpper(level), msg)
	data := []byte(line)

	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file == nil {
		if err := l.openLocked(); err != nil {
			return
		}
	}
	if l.curSize > 0 && l.curSize+int64(len(data)) > l.maxBytes {
		_ = l.rotateLocked()
	}
	n, err := l.file.Write(data)
	if err == nil {
		l.curSize += int64(n)
	}
}

func (l *Logger) Info(format string, args ...any)  { l.Log("INFO", format, args...) }
func (l *Logger) Warn(format string, args ...any)  { l.Log("WARN", format, args...) }
func (l *Logger) Error(format string, args ...any) { l.Log("ERROR", format, args...) }

// rotateLocked 通过整文件重命名轮转：app.log -> app.1.log -> app.2.log（保留最多 maxBackups 个总文件）。
// 注意：保留主文件 + (maxBackups-1) 份历史文件，总文件数严格不超过 maxBackups，绝不从字节中间截断 UTF-8。
func (l *Logger) rotateLocked() error {
	if l.file != nil {
		_ = l.file.Close()
		l.file = nil
	}
	maxHist := l.maxBackups - 1
	if maxHist < 0 {
		maxHist = 0
	}
	if maxHist == 0 {
		_ = os.Remove(l.path)
		return l.openLocked()
	}
	// 删除最老一份。
	_ = os.Remove(l.backupPath(maxHist))
	for i := maxHist - 1; i >= 1; i-- {
		src := l.backupPath(i)
		dst := l.backupPath(i + 1)
		if _, err := os.Stat(src); err == nil {
			_ = os.Rename(src, dst)
		}
	}
	if _, err := os.Stat(l.path); err == nil {
		_ = os.Rename(l.path, l.backupPath(1))
	}
	return l.openLocked()
}

func (l *Logger) backupPath(idx int) string {
	ext := filepath.Ext(l.path)
	base := strings.TrimSuffix(l.path, ext)
	return fmt.Sprintf("%s.%d%s", base, idx, ext)
}

// Tail 返回主日志文件最后 maxLines 行（UTF-8 安全，用于诊断快照）。
func (l *Logger) Tail(maxLines int) []string {
	if l == nil || maxLines <= 0 {
		return nil
	}
	l.mu.Lock()
	path := l.path
	l.mu.Unlock()
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	text := string(raw)
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return nil
	}
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	for i := range lines {
		lines[i] = Redact(lines[i])
	}
	return lines
}

// Close 关闭底层日志文件句柄。
func (l *Logger) Close() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file != nil {
		err := l.file.Close()
		l.file = nil
		return err
	}
	return nil
}
