package overlay_test

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/molecules/overlay"
)

func TestP2CommandMenuResize20StepsZeroRebuild(t *testing.T) {
	cardMounts := 0
	var anchor ui.Element
	activeSig := ui.NewSignal(0)

	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(200, 20, 20, 20)).Children(func() {
			anchor = ui.Box().Key("cmd-anchor").Style(s.Width(120), s.Height(28))
			overlay.CommandMenu(overlay.CommandMenuSpec{
				Key:         "p2-cmd-menu",
				Anchor:      anchor,
				HeaderTitle: "Commands",
				FooterHints: "↑/↓ move · Enter run",
				Active:      activeSig.Get,
				Items: func() []overlay.CommandMenuItem {
					return []overlay.CommandMenuItem{
						{Key: "help", Prefix: "/", Name: "help", Description: "Show help"},
						{Key: "clear", Prefix: "/", Name: "clear", Description: "Clear chat"},
					}
				},
				OnCard: func(ui.Element) { cardMounts++ },
			})
		})
	}, 720, 500)
	defer tt.Close()
	tt.Frame()

	if cardMounts != 1 {
		t.Fatalf("expected 1 initial CommandMenu card mount, got %d", cardMounts)
	}
	// 在桌面单行断点以上连续缩放窗口 20 次 + 切换高亮项，Popover 与卡片绝不得重建。
	for i := range 20 {
		tt.Resize(float32(720-i*10), 500)
		activeSig.Set(i % 2)
		tt.Frame()
	}
	if cardMounts != 1 {
		t.Fatalf("resizing CommandMenu 20 times must not remount Popover card: mounts=%d", cardMounts)
	}
	// 跨过 460px 窄断点切双行，仍不重建外层 Popover 卡片。
	tt.Resize(380, 500)
	tt.Frame()
	if cardMounts != 1 {
		t.Fatalf("crossing compact breakpoint must keep Popover card mounted: mounts=%d", cardMounts)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected static effects: %v", se)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("unexpected owned writes: %v", ow)
	}
}
