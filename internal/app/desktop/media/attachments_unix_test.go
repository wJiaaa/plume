//go:build unix

package media

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"plume/internal/app/state"
	"plume/internal/core/session"
)

func TestLoadFileAttachmentUnixFIFOGuard(t *testing.T) {
	root := t.TempDir()
	workspace := filepath.Join(root, "workspace")
	outside := filepath.Join(root, "outside")
	dataDir := filepath.Join(root, "data")
	for _, d := range []string{workspace, outside} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	app := &state.App{
		DataDir:   dataDir,
		CurrentID: "sess-1",
		Sessions:  []session.Summary{{ID: "sess-1", CWD: workspace}},
	}
	mediaDir := MediaDir(app)

	// 非普通文件（Unix FIFO 命名管道）：降级保护，不阻塞、不读取、不导入。
	fifoPath := filepath.Join(outside, "pipe.fifo")
	if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
		t.Fatal(err)
	}
	fifoAtt, err := LoadFileAttachment(app, fifoPath)
	if err != nil {
		t.Fatalf("非普通文件应降级保护而非阻塞报错：%v", err)
	}
	if !fifoAtt.Bodiless || fifoAtt.MediaPath != "" || fifoAtt.SourcePath != filepath.Clean(fifoPath) {
		t.Fatalf("非普通文件不得导入为 media://_session/，got=%+v", fifoAtt)
	}
	if entries, err := os.ReadDir(mediaDir); err == nil && len(entries) != 0 {
		t.Fatalf("非普通文件不得写入 session-media，got=%v", entries)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("读取 session-media 失败：%v", err)
	}
}
