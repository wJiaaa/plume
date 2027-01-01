// stale_popover_owned_writes_test.go 回归验证引文预览、粘贴文本预览与上下文弹层在构建期目标失效时异步收口，避免 OwnedWrites 与弹层聚合信号卡死。
package overlays

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statediag "plume/internal/app/state/interaction/diagnostics"
	"plume/internal/app/state/kit/pane"
	"plume/internal/ui/tokens/theme"
)

func TestStaleQuotePreviewPopoverDefersCleanupWithoutOwnedWrites(t *testing.T) {
	a := &state.App{}
	win := a.MainWindow()
	ps := win.EnsurePane(a.ActivePane())
	comp := ps.Pane.EnsureComposer()
	comp.Quotes = nil
	comp.QuotePreviewID = "missing-quote"
	comp.QuoteChips.AnchorRect = ui.Rect{X: 120, Y: 240, W: 160, H: 20}
	win.SetAnchorPane(ps.Pane)
	ps.SyncTransientComposerPopovers()

	p := theme.Compute(true, theme.AccentBlue, 0.5)
	v := newView(a, nil)
	anyOpen := false
	tt := ui.NewTester(func() {
		idsMemo := ui.NewMemoFunc(win.WatchActiveOverlayPaneIDs, nil)
		anyMemo := ui.NewMemo(win.WatchAnyPanePopoverOpen)
		ui.Effect(func() {
			_ = idsMemo.Get()
			anyOpen = anyMemo.Get()
		})
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
			v.buildQuotePreviewPopoverFor(win, ps)
		})
	}, 640, 360)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("引文预览目标失效时构建期不得同步写信号，OwnedWrites=%v", w)
	}
	for range 2 {
		tt.Frame()
	}
	assertReactiveClean(t, tt)
	if comp.QuotePreviewID != "" || comp.QuoteChips.AnchorRect != (ui.Rect{}) {
		t.Fatalf("引文预览异步清理后应清空预览 ID 与锚点矩形：id=%q rect=%+v", comp.QuotePreviewID, comp.QuoteChips.AnchorRect)
	}
	if win.AnchorPaneID != "" {
		t.Fatalf("引文预览异步清理后应清空 AnchorPaneID，实际=%q", win.AnchorPaneID)
	}
	if anyOpen || ui.Untrack(win.WatchAnyPanePopoverOpen) {
		t.Fatalf("引文预览异步清理后 anyPanePopoverSig 必须复位 false：anyOpen=%v sig=%v", anyOpen, ui.Untrack(win.WatchAnyPanePopoverOpen))
	}
}

func TestStalePastedTextPreviewPopoverDefersCleanupWithoutOwnedWrites(t *testing.T) {
	a := &state.App{}
	win := a.MainWindow()
	ps := win.EnsurePane(a.ActivePane())
	comp := ps.Pane.EnsureComposer()
	comp.Attachments = []pane.PendingAttachment{{Id: "img-1", Kind: "image", IsImage: true}}
	comp.PastePreviewID = "img-1"
	comp.AttachmentChips.AnchorRect = ui.Rect{X: 120, Y: 240, W: 160, H: 20}
	win.SetAnchorPane(ps.Pane)
	ps.SyncTransientComposerPopovers()

	p := theme.Compute(true, theme.AccentBlue, 0.5)
	v := newView(a, nil)
	anyOpen := false
	tt := ui.NewTester(func() {
		idsMemo := ui.NewMemoFunc(win.WatchActiveOverlayPaneIDs, nil)
		anyMemo := ui.NewMemo(win.WatchAnyPanePopoverOpen)
		ui.Effect(func() {
			_ = idsMemo.Get()
			anyOpen = anyMemo.Get()
		})
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
			v.buildPastedTextPreviewPopoverFor(win, ps)
		})
	}, 640, 360)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("粘贴文本预览目标失效时构建期不得同步写信号，OwnedWrites=%v", w)
	}
	for range 2 {
		tt.Frame()
	}
	assertReactiveClean(t, tt)
	if comp.PastePreviewID != "" || comp.AttachmentChips.AnchorRect != (ui.Rect{}) {
		t.Fatalf("粘贴文本预览异步清理后应清空预览 ID 与锚点矩形：id=%q rect=%+v", comp.PastePreviewID, comp.AttachmentChips.AnchorRect)
	}
	if win.AnchorPaneID != "" {
		t.Fatalf("粘贴文本预览异步清理后应清空 AnchorPaneID，实际=%q", win.AnchorPaneID)
	}
	if anyOpen || ui.Untrack(win.WatchAnyPanePopoverOpen) {
		t.Fatalf("粘贴文本预览异步清理后 anyPanePopoverSig 必须复位 false：anyOpen=%v sig=%v", anyOpen, ui.Untrack(win.WatchAnyPanePopoverOpen))
	}
}

func TestStaleContextPopoverDefersCleanupWithoutOwnedWrites(t *testing.T) {
	a := &state.App{}
	win := a.MainWindow()
	ps := win.EnsurePane(a.ActivePane())
	win.SetAnchorPane(ps.Pane)
	ps.SetContextOpen(true)

	h := &Host{
		Deps: Deps{
			SessionActionsHost: SessionActionsHost{
				CurrentContextUsage: func() (statediag.ContextUsageInfo, bool) {
					return statediag.ContextUsageInfo{}, false
				},
			},
		},
	}
	p := theme.Compute(true, theme.AccentBlue, 0.5)
	v := newView(a, h)
	anyOpen := false
	tt := ui.NewTester(func() {
		idsMemo := ui.NewMemoFunc(win.WatchActiveOverlayPaneIDs, nil)
		anyMemo := ui.NewMemo(win.WatchAnyPanePopoverOpen)
		ui.Effect(func() {
			_ = idsMemo.Get()
			anyOpen = anyMemo.Get()
		})
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
			v.buildContextPopoverFor(win, ps)
		})
	}, 640, 360)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("上下文弹层目标失效时构建期不得同步写信号，OwnedWrites=%v", w)
	}
	for range 2 {
		tt.Frame()
	}
	assertReactiveClean(t, tt)
	if ps.ContextOpen {
		t.Fatal("上下文弹层异步清理后应关闭 ContextOpen")
	}
	if win.AnchorPaneID != "" {
		t.Fatalf("上下文弹层异步清理后应清空 AnchorPaneID，实际=%q", win.AnchorPaneID)
	}
	if anyOpen || ui.Untrack(win.WatchAnyPanePopoverOpen) {
		t.Fatalf("上下文弹层异步清理后 anyPanePopoverSig 必须复位 false：anyOpen=%v sig=%v", anyOpen, ui.Untrack(win.WatchAnyPanePopoverOpen))
	}
}
