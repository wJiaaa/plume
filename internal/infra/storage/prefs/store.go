package prefs

import (
	"os"
	"path/filepath"

	"plume/internal/infra/storage/actor"
)

// Path 返回数据目录内的偏好文件路径（preferences.json）。
func Path(dataDir string) string {
	return filepath.Join(dataDir, "preferences.json")
}

// WriteRaw 通过唯一 0600 临时文件再原子替换目标文件，避免半写残片和临时名软链劫持。
func WriteRaw(dataDir string, body []byte) error {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dataDir, ".preferences-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(body); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, Path(dataDir)); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

// Writer 维护串行 FIFO 写入队列，保证连续多次保存按提交顺序落盘、不会后发先至。
type Writer struct {
	dataDir string
	onError func(error)
	q       *actor.SerialQueue
}

// NewWriter 启动后台顺序写盘协程；写入失败时通过 onError 回报（若非 nil）。
func NewWriter(dataDir string, onError func(error)) *Writer {
	return &Writer{
		dataDir: dataDir,
		onError: onError,
		q:       actor.NewSerialQueue(),
	}
}

// Write 将序列化后的偏好 JSON 快照按提交顺序入队落盘；Close 后静默忽略，永不 panic。
func (w *Writer) Write(body []byte) {
	if w == nil || w.q == nil {
		return
	}
	snap := append([]byte(nil), body...)
	w.q.Submit(func() {
		if err := WriteRaw(w.dataDir, snap); err != nil && w.onError != nil {
			w.onError(err)
		}
	})
}

// Close 关闭写入队列并等待所有已入队快照完成落盘；可安全重复或并发调用。
func (w *Writer) Close() {
	if w == nil || w.q == nil {
		return
	}
	w.q.Close()
}
