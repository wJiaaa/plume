package markdown

import (
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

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
	called := make(chan struct{}, 4)
	opts := &Options{
		LoadImage: func(url string) (ui.ImageSource, error) {
			calls.Add(1)
			called <- struct{}{}
			return nil, os.ErrNotExist
		},
	}
	waitCall := func(want int32) {
		t.Helper()
		select {
		case <-called:
		case <-time.After(2 * time.Second):
			t.Fatalf("等待第 %d 次 LoadImage 调用超时", want)
		}
		if got := calls.Load(); got != want {
			t.Fatalf("LoadImage 调用次数 = %d, want %d", got, want)
		}
	}
	src := "![preview](pic.sv"
	tt := ui.NewTester(func(c *ui.Context) { View(c, src, opts) }, 400, 300)
	tt.Frame()
	if calls.Load() != 0 {
		t.Fatalf("流式未闭合图片语法不应触发 LoadImage，实际调用 %d 次", calls.Load())
	}

	src = "![preview](pic.svg)"
	tt.Frame()
	waitCall(1)

	opts.ClearImages()
	tt.Frame()
	waitCall(2)
}

func TestFileImagesDirCreatedLaterAndRevealClockRollback(t *testing.T) {
	laterDir := filepath.Join(t.TempDir(), "created-later")
	load := FileImages(laterDir)
	if err := os.MkdirAll(laterDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(laterDir, "ok.svg"), []byte(tinySVG), 0o644); err != nil {
		t.Fatal(err)
	}
	if src, err := load("ok.svg"); err != nil || src == nil {
		t.Fatalf("目录延后创建后合法相对 SVG 应加载成功：src=%v err=%v", src, err)
	}
	if got := itoa(-42); got != "-42" {
		t.Fatalf("itoa(-42) = %q, want -42", got)
	}

	// 验证时钟回拨（now 早于 last）不会导致负下标 Panic。
	rs := &revealState{}
	tt := ui.NewTester(func(c *ui.Context) {
		rs.Last = c.Now().Add(5 * time.Second)
		shown, _ := rs.Step(c, "hello world", true, &Reveal{Unit: ByCharacter})
		if shown < 0 || shown > 11 {
			t.Errorf("时钟回拨后 shown 越界：%d", shown)
		}
	}, 400, 300)
	tt.Frame()
}
