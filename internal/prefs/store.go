package prefs

import (
	"os"
	"path/filepath"
	"sync"
)

// Path 返回数据目录内的偏好文件路径（preferences.json）。
func Path(dataDir string) string {
	return filepath.Join(dataDir, "preferences.json")
}

// WriteRaw 先写 0600 临时文件再原子替换目标文件，写到一半退出也不会留下半份。
func WriteRaw(dataDir string, body []byte) error {
	path := Path(dataDir)
	temporary := path + ".tmp"
	if err := os.WriteFile(temporary, body, 0o600); err != nil {
		return err
	}
	return os.Rename(temporary, path)
}

// Writer 维护串行 FIFO 写入队列，保证连续多次保存按提交顺序落盘、不会后发先至。
type Writer struct {
	dataDir string
	mu      sync.Mutex
	closed  bool
	writes  chan []byte
	done    chan struct{}
}

// NewWriter 启动后台顺序写盘协程；写入失败时通过 onError 回报（若非 nil）。
func NewWriter(dataDir string, onError func(error)) *Writer {
	w := &Writer{
		dataDir: dataDir,
		writes:  make(chan []byte, 16),
		done:    make(chan struct{}),
	}
	go func() {
		defer close(w.done)
		for body := range w.writes {
			if err := WriteRaw(w.dataDir, body); err != nil && onError != nil {
				onError(err)
			}
		}
	}()
	return w
}

// Write 将序列化后的偏好 JSON 快照按提交顺序入队落盘。
func (w *Writer) Write(body []byte) {
	if w == nil {
		return
	}
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	ch := w.writes
	w.mu.Unlock()
	ch <- append([]byte(nil), body...)
}

// Close 关闭写入队列并等待所有已入队快照完成落盘。
func (w *Writer) Close() {
	if w == nil {
		return
	}
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	w.closed = true
	close(w.writes)
	w.mu.Unlock()
	<-w.done
}
