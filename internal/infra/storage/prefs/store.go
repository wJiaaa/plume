// store.go 实现 preferences.json 路径解析、基于 atomicfile 的 0600 原子写盘与 FIFO 顺序后台写盘队列。
package prefs

import (
	"os"
	"path/filepath"

	"plume/internal/infra/storage/actor"
	"plume/internal/infra/storage/atomicfile"
)

// Path 返回数据目录内的偏好文件路径（preferences.json）。
func Path(dataDir string) string {
	return filepath.Join(dataDir, "preferences.json")
}

// WriteRaw 通过同目录 0600 私有临时文件（写后 fsync + Windows 退避重试）原子替换 preferences.json。
func WriteRaw(dataDir string, body []byte) error {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	return atomicfile.WritePrivate(Path(dataDir), body)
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
