// store.go 实现 preferences.json 路径解析、基于 atomicfile 的 0600 原子写盘与 FIFO 顺序后台写盘队列。
package prefs

import (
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
	if err := atomicfile.EnsurePrivateDir(dataDir); err != nil {
		return err
	}
	return atomicfile.WritePrivate(Path(dataDir), body)
}

// Writer 维护合并最新快照的后台串行写入协程，突发连写仅落盘最新偏好且不会后发先至。
type Writer struct {
	dataDir string
	onError func(error)
	worker  *actor.LatestWorker[[]byte]
}

// NewWriter 启动后台防抖合并写盘协程；写入失败时通过 onError 回报（若非 nil）。
func NewWriter(dataDir string, onError func(error)) *Writer {
	w := &Writer{
		dataDir: dataDir,
		onError: onError,
	}
	w.worker = actor.NewLatestWorker(func(snap []byte) {
		if err := WriteRaw(w.dataDir, snap); err != nil && w.onError != nil {
			w.onError(err)
		}
	})
	return w
}

// Write 将序列化后的偏好 JSON 快照提交到合并槽异步落盘；Close 后静默忽略，永不 panic。
func (w *Writer) Write(body []byte) {
	if w == nil || w.worker == nil {
		return
	}
	snap := append([]byte(nil), body...)
	w.worker.Trigger(snap)
}

// Close 关闭写入协程并等待当前及最新一份待落盘快照写完；可安全重复或并发调用。
func (w *Writer) Close() {
	if w == nil || w.worker == nil {
		return
	}
	w.worker.Close()
}
