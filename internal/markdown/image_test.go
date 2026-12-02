package markdown

import (
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"
)

const tinySVG = `<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16"><rect width="16" height="16"/></svg>`

func TestFileImagesRejectsTraversalAndAbsolutePaths(t *testing.T) {
	base := t.TempDir()
	outside := t.TempDir()
	insideFile := filepath.Join(base, "ok.svg")
	outsideFile := filepath.Join(outside, "secret.svg")
	if err := os.WriteFile(insideFile, []byte(tinySVG), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outsideFile, []byte(tinySVG), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Symlink(outsideFile, filepath.Join(base, "escape.svg"))

	load := FileImages(base)
	if src, err := load("ok.svg"); err != nil || src == nil {
		t.Fatalf("目录内合法 SVG 应加载成功：src=%v err=%v", src, err)
	}
	for _, bad := range []string{outsideFile, "../" + filepath.Base(outside) + "/secret.svg", "escape.svg"} {
		if _, err := load(bad); !errors.Is(err, os.ErrPermission) {
			t.Errorf("FileImages(%q) err = %v, want os.ErrPermission", bad, err)
		}
	}
}

func TestPendingImageDoesNotTriggerLoadImage(t *testing.T) {
	var calls atomic.Int32
	opts := &Options{
		LoadImage: func(url string) (ui.ImageSource, error) {
			calls.Add(1)
			return nil, os.ErrNotExist
		},
	}
	src := "![preview](pic.sv"
	tt := ui.NewTester(func(c *ui.Context) { View(c, src, opts) }, 400, 300)
	tt.Frame()
	if calls.Load() != 0 {
		t.Fatalf("流式未闭合图片语法不应触发 LoadImage，实际调用 %d 次", calls.Load())
	}

	src = "![preview](pic.svg)"
	tt.Frame()
	if calls.Load() != 1 {
		t.Fatalf("图片语法闭合后应触发 1 次 LoadImage，实际 %d 次", calls.Load())
	}
}
