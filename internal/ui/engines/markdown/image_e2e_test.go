package markdown

import (
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestMarkdownImagesLoadInlineAndBlockThenOpenLightbox(t *testing.T) {
	started := make(chan struct{})
	done := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	var opened ImageInfo
	opts := &Options{
		ImageScope: "workspace-a",
		LoadImage: func(url string) (ui.ImageSource, error) {
			calls.Add(1)
			close(started)
			<-release
			close(done)
			if url != "hero.svg" {
				return nil, errors.New("unexpected image URL")
			}
			return ui.ParseSVG([]byte(tinySVG))
		},
		OpenImage: func(info ImageInfo) { opened = info },
	}
	source := "![hero](hero.svg)\n\ninline ![hero](hero.svg)"
	tt := ui.NewTester(func() { View(source, opts) }, 500, 300)
	tt.Frame()
	<-started
	if calls.Load() != 1 {
		t.Fatalf("同一工作区同一图片应只启动一次加载，实际 %d 次", calls.Load())
	}
	close(release)
	<-done
	var clickErr error
	for attempt := 0; attempt < 100 && opened.State != ImageReady; attempt++ {
		tt.Frame()
		clickErr = tt.Click("hero")
	}
	if clickErr != nil {
		t.Fatalf("加载完成后的图片应可点击打开灯箱：%v", clickErr)
	}
	if opened.URL != "hero.svg" || opened.Alt != "hero" || opened.State != ImageReady {
		t.Fatalf("图片加载完成并刷新后应打开灯箱，回调信息异常：%+v", opened)
	}
	assertCleanTester(t, tt)
}

func TestMarkdownImageFailureKeepsAccessibleFallback(t *testing.T) {
	done := make(chan struct{})
	opts := &Options{LoadImage: func(string) (ui.ImageSource, error) {
		close(done)
		return nil, os.ErrNotExist
	}}
	tt := ui.NewTester(func() { View("![missing](missing.svg)", opts) }, 400, 160)
	tt.Frame()
	<-done
	tt.Frame()
	tt.Frame()
	if !tt.HasText("missing") {
		t.Fatalf("图片失败后应保留 alt 占位文字，画面为 %q", tt.Texts())
	}
	assertCleanTester(t, tt)
}

func TestMarkdownImageInsideLinkKeepsLinkAction(t *testing.T) {
	done := make(chan struct{})
	var linked string
	opts := &Options{
		LoadImage: func(string) (ui.ImageSource, error) {
			defer close(done)
			return ui.ParseSVG([]byte(tinySVG))
		},
		OnLink: func(url string) { linked = url },
	}
	tt := ui.NewTester(func() { View("[![linked](hero.svg)](https://example.com)", opts) }, 500, 160)
	tt.Frame()
	<-done
	var clickErr error
	for attempt := 0; attempt < 100 && linked == ""; attempt++ {
		tt.Frame()
		clickErr = tt.Click("linked")
	}
	if clickErr != nil {
		t.Fatalf("链接中的图片应可点击：%v", clickErr)
	}
	if linked != "https://example.com" {
		t.Fatalf("链接中的图片不应打开灯箱，应触发外层链接：%q", linked)
	}
	assertCleanTester(t, tt)
}

func TestFileImagePathDoesNotAliasSameNameAcrossWorkspaces(t *testing.T) {
	first, second := t.TempDir(), t.TempDir()
	for _, dir := range []string{first, second} {
		if err := os.WriteFile(filepath.Join(dir, "same.svg"), []byte(tinySVG), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	firstPath, err := FileImagePath(first, "same.svg")
	if err != nil {
		t.Fatal(err)
	}
	secondPath, err := FileImagePath(second, "same.svg")
	if err != nil {
		t.Fatal(err)
	}
	if firstPath == secondPath {
		t.Fatalf("不同 workspace 的同名图片不应共享路径：%q", firstPath)
	}
}
