// Package applog 提供 Plume 桌面宿主运行日志持久化（<DataDir>/logs/plume.log）：
// 启动时若日志超过 5 MiB 自动原子轮转为 plume.log.1，追加写入带时间戳与来源标记的诊断条目，
// 并显式过滤网页内报错源（不记录 webview 内部控制台异常）。
package applog

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultMaxBytes 是 plume.log 启动轮转阈值（5 MiB）。
	DefaultMaxBytes int64 = 5 * 1024 * 1024
	logFileName           = "plume.log"
	rotatedFileName       = "plume.log.1"
)

// Logger 管理单个追加打开的宿主运行日志文件。
type Logger struct {
	mu      sync.Mutex
	path    string
	file    *os.File
	closed  bool
	nowFunc func() time.Time
}

// Open 在 <dataDir>/logs/plume.log 打开运行日志；
// 若现有日志文件大于 maxBytes（≤0 时采用默认 5 MiB），先原子轮转为 plume.log.1 再新建 plume.log。
func Open(dataDir string, maxBytes int64) (*Logger, error) {
	if strings.TrimSpace(dataDir) == "" {
		return nil, fmt.Errorf("applog: dataDir is empty")
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	logsDir := filepath.Join(filepath.Clean(dataDir), "logs")
	if err := os.MkdirAll(logsDir, 0o700); err != nil {
		return nil, fmt.Errorf("applog: create logs dir: %w", err)
	}
	logPath := filepath.Join(logsDir, logFileName)
	rotatedPath := filepath.Join(logsDir, rotatedFileName)

	if info, err := os.Stat(logPath); err == nil && !info.IsDir() && info.Size() > maxBytes {
		_ = os.Remove(rotatedPath)
		if rerr := os.Rename(logPath, rotatedPath); rerr != nil {
			return nil, fmt.Errorf("applog: rotate plume.log: %w", rerr)
		}
	}

	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("applog: open plume.log: %w", err)
	}
	return &Logger{
		path:    logPath,
		file:    f,
		nowFunc: time.Now,
	}, nil
}

// Path 返回当前主日志文件的绝对路径。
func (l *Logger) Path() string {
	if l == nil {
		return ""
	}
	return l.path
}

// WriteEntry 记录一条带 UTC 时间戳与来源标签的宿主运行日志；自动忽略网页内报错源（webview/renderer）。
func (l *Logger) WriteEntry(source, message string) {
	if l == nil {
		return
	}
	src := strings.TrimSpace(source)
	if isIgnoredWebSource(src) {
		return
	}
	if src == "" {
		src = "host"
	}
	msg := strings.TrimRight(message, "\r\n")
	if strings.TrimSpace(msg) == "" {
		return
	}
	ts := l.nowFunc().UTC().Format(time.RFC3339)
	line := fmt.Sprintf("%s [%s] %s\n", ts, src, msg)

	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed || l.file == nil {
		return
	}
	_, _ = io.WriteString(l.file, line)
}

// StandardWriter 返回可挂入标准库 log.SetOutput 的线程安全 io.Writer 适配器。
func (l *Logger) StandardWriter() io.Writer {
	return stdLogWriter{logger: l}
}

// Close 幂等关闭底层日志文件句柄。
func (l *Logger) Close() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed || l.file == nil {
		return nil
	}
	l.closed = true
	err := l.file.Close()
	l.file = nil
	return err
}

type stdLogWriter struct {
	logger *Logger
}

func (w stdLogWriter) Write(p []byte) (int, error) {
	if w.logger == nil {
		return len(p), nil
	}
	text := strings.TrimRight(string(p), "\r\n")
	if text != "" {
		w.logger.WriteEntry("host", text)
	}
	return len(p), nil
}

func isIgnoredWebSource(source string) bool {
	s := strings.ToLower(strings.TrimSpace(source))
	switch s {
	case "webview", "web", "browser", "renderer", "page", "webview-console":
		return true
	default:
		return strings.HasPrefix(s, "webview:")
	}
}
