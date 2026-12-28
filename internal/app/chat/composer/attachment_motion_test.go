package composer

import (
	"slices"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/infra/locales"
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

func TestAttachmentStripAddsBatchAndReflowsOnDelete(t *testing.T) {
	a := newComposerTestApp()
	shot := func(id string) state.PendingAttachment {
		return state.PendingAttachment{Id: id, Name: id + ".png", IsImage: true, MediaPath: "/tmp/plume-test/" + id + ".png"}
	}
	v := newView(a, &Host{})
	pc := v.composerBinding(a.ActivePane())
	set := func(ids ...string) {
		pc.draft.Attachments = nil
		for _, id := range ids {
			pc.draft.Attachments = append(pc.draft.Attachments, shot(id))
		}
		pc.draft.AttachmentChips.Version++
		pc.cp.EnsureComposer().ComposerSignals().BumpDraft()
	}
	set("one")
	tt := ui.NewTester(func() {
		theme.Bind(ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0)))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			v.buildAttachmentStripFor(pc, func() float32 { return 560 })
		})
	}, 640, 160)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()
	left := func(name string) float32 {
		t.Helper()
		info, ok := tt.AccessByRole(ui.RoleButton, locales.In("zh-Hans").ChatPreviewImageLabel(name))
		if !ok {
			t.Fatalf("附件条里找不到 %q", name)
		}
		return info.Bounds.X
	}

	set("one", "two", "three")
	tt.Advance(350 * time.Millisecond)
	before := left("two.png")

	// 删掉第 1 张，第 2 张要向左补位。
	set("two", "three")
	tt.Advance(350 * time.Millisecond)
	if after := left("two.png"); after >= before {
		t.Fatalf("删除首项后 two.png 应向左补位，before=%.1f after=%.1f", before, after)
	}
	assertComposerReactiveClean(t, tt)
}
