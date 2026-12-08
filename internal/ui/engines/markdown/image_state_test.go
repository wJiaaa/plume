package markdown

import (
	"errors"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestImageInfoReportsLoadingThenFailure(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	done := make(chan struct{})
	var calls int
	o := &Options{LoadImage: func(string) (ui.ImageSource, error) {
		calls++
		close(started)
		<-release
		close(done)
		return nil, errors.New("broken image")
	}}
	var v *ViewElement
	tt := ui.NewTester(func() { v = View("text", o) }, 400, 120)
	state := v.st.imageInfo("missing.png", "备用文字", "", false).State
	<-started
	if state != ImageLoading {
		t.Fatalf("首次读取状态 = %v，期望 ImageLoading", state)
	}
	close(release)
	<-done
	tt.Frame()
	state = v.st.imageInfo("missing.png", "备用文字", "", false).State
	if state != ImageFailed {
		t.Fatalf("失败读取状态 = %v，期望 ImageFailed", state)
	}
	if calls != 1 {
		t.Fatalf("同一 URL 应只调用一次加载器，实际 %d 次", calls)
	}
	assertCleanTester(t, tt)
}
