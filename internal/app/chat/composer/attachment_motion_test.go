package composer

import (
	"slices"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/ui/tokens/theme"
)

func TestTileBatchTrackerAssignsStaggerAndResetsOnRemove(t *testing.T) {
	tr := newTileBatchTracker([]string{"a", "b"})
	if got := tr.takeStaggerIdx("a", []string{"a", "b"}); got != -1 {
		t.Fatalf("首帧既有附件不应错峰延迟，got=%d", got)
	}
	if got := tr.takeStaggerIdx("b", []string{"a", "b"}); got != -1 {
		t.Fatalf("首帧既有附件不应错峰延迟，got=%d", got)
	}

	batch := []string{"a", "b", "c", "d", "e"}
	want := []int{0, 1, 2}
	var got []int
	for _, id := range []string{"c", "d", "e"} {
		got = append(got, tr.takeStaggerIdx(id, batch))
	}
	if !slices.Equal(got, want) {
		t.Fatalf("同批新增附件错峰序号不符: got=%v want=%v", got, want)
	}

	// 删除 c 后再重新加入，应视为新附件再次获得 0 号弹入。
	tr.syncAlive([]string{"a", "b", "d", "e"})
	if reIdx := tr.takeStaggerIdx("c", []string{"a", "b", "d", "e", "c"}); reIdx != 0 {
		t.Fatalf("移除后再添加的附件应重新弹入，got=%d", reIdx)
	}
}

func TestPathAttachmentStripAddsBatchAndReflowsOnDelete(t *testing.T) {
	app := &state.App{}
	pathsSig := ui.NewSignalFunc([]string{"/tmp/one.txt"}, slices.Equal)
	p := theme.Compute(false, theme.AccentBlue, 0)

	tt := ui.NewTester(func() {
		theme.Bind(ui.NewSignal(p))
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
			BuildPathAttachmentStrip(app, &Host{}, "att-reflow", pathsSig.Get, func(string) {})
		})
	}, 520, 120)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()

	pathsSig.Set([]string{"/tmp/one.txt", "/tmp/two.go", "/tmp/three.md"})
	tt.Advance(350 * time.Millisecond)
	rTwoBefore, ok := tt.Find("two.go")
	if !ok {
		t.Fatalf("批量加入后未找到 two.go，texts=%q", tt.Texts())
	}

	// 删除第 1 项，确认 two.go 经原生 Position 过渡补位到更靠左位置。
	pathsSig.Set([]string{"/tmp/two.go", "/tmp/three.md"})
	tt.Advance(350 * time.Millisecond)
	rTwoAfter, ok := tt.Find("two.go")
	if !ok {
		t.Fatalf("删除首项后未找到 two.go，texts=%q", tt.Texts())
	}
	if rTwoAfter.X >= rTwoBefore.X {
		t.Fatalf("删除首项后 two.go 应向左补位，before=%.1f after=%.1f", rTwoBefore.X, rTwoAfter.X)
	}
	if len(tt.Untracked()) != 0 || len(tt.StaticEffects()) != 0 {
		t.Fatalf("附件条存在响应诊断异常: untracked=%v static=%v", tt.Untracked(), tt.StaticEffects())
	}
}
