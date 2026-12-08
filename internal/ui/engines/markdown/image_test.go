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
	src := ui.NewSignal("![preview](pic.sv")
	tt := ui.NewTester(func() { View(src, opts) }, 400, 300)
	tt.Frame()
	if calls.Load() != 0 {
		t.Fatalf("流式未闭合图片语法不应触发 LoadImage，实际调用 %d 次", calls.Load())
	}

	src.Set("![preview](pic.svg)")
	tt.Frame()
	waitCall(1)

	opts.ClearImages()
	tt.Frame()
	waitCall(2)
	assertCleanTester(t, tt)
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
	tt := ui.NewTester(func() {
		c := ui.Current()
		rs.Last = c.Now().Add(5 * time.Second)
		shown, _ := rs.Step("hello world", true, &Reveal{Unit: ByCharacter})
		if shown < 0 || shown > 11 {
			t.Errorf("时钟回拨后 shown 越界：%d", shown)
		}
	}, 400, 300)
	tt.Frame()
}

func TestLocalFileImagesAndRemotePolicySwitch(t *testing.T) {
	base := t.TempDir()
	outside := t.TempDir()
	extFile := filepath.Join(outside, "ext.svg")
	if err := os.WriteFile(extFile, []byte(tinySVG), 0o644); err != nil {
		t.Fatal(err)
	}
	symFile := filepath.Join(base, "sym.svg")
	_ = os.Symlink(extFile, symFile)

	denyPath := filepath.Join(outside, "blocked.svg")
	_ = os.WriteFile(denyPath, []byte(tinySVG), 0o644)
	validate := func(p string) error {
		if filepath.Base(p) == "blocked.svg" {
			return os.ErrPermission
		}
		return nil
	}

	loader := LocalFileImages(base, validate)
	if src, err := loader(extFile); err != nil || src == nil {
		t.Fatalf("LocalFileImages 应允许通过校验的本机绝对路径：src=%v err=%v", src, err)
	}
	if src, err := loader("sym.svg"); err != nil || src == nil {
		t.Fatalf("LocalFileImages 应允许通过校验的本机软链：src=%v err=%v", src, err)
	}
	if _, err := loader(denyPath); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("未通过 validate 的路径应返回 ErrPermission，got=%v", err)
	}

	// 验证远程图片策略：默认关闭（回复态保持链接胶囊、不触发 LoadImage），开启后 HTTPS 触发 LoadImage。
	var remoteCalls atomic.Int32
	called := make(chan struct{}, 2)
	opts := &Options{
		LoadImage: func(raw string) (ui.ImageSource, error) {
			remoteCalls.Add(1)
			select {
			case called <- struct{}{}:
			default:
			}
			return ui.ParseSVG([]byte(tinySVG))
		},
	}
	ttReply := ui.NewTester(func() {
		View("![远程图](https://example.com/a.svg)", opts)
	}, 400, 200)
	ttReply.Frame()
	if remoteCalls.Load() != 0 {
		t.Fatalf("默认回复态远程图不应调用 LoadImage，actual=%d", remoteCalls.Load())
	}
	if !ttReply.HasText("远程图") {
		t.Fatalf("回复态远程图应渲染链接胶囊文本，画面=%q", ttReply.Texts())
	}
	assertCleanTester(t, ttReply)

	opts.SetAllowRemoteImages(true)
	ttDoc := ui.NewTester(func() {
		View("![文档远图](https://example.com/b.svg)", opts)
	}, 400, 200)
	ttDoc.Frame()
	select {
	case <-called:
	case <-time.After(2 * time.Second):
		t.Fatalf("开启 AllowRemoteImages 后 HTTPS 图片应触发 LoadImage")
	}
	assertCleanTester(t, ttDoc)
}
