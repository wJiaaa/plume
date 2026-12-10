// t3_fields_boundary_test.go 覆盖 display 包全部 3 个单入口结构体（AvatarPileOptions、BadgeSpec、DividerRowSpec）的静态、热更新、nil、空串与 false 边界。
package display

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestT3DisplaySpecsBoundaries(t *testing.T) {
	pal := theme.Compute(false, s.Hex("#339cff"), 0.5)
	expanded := ui.NewSignal(false)
	badgeText := ui.NewSignal("草稿")
	divText := ui.NewSignal("今天")

	items := []AvatarPileItem{
		{ID: "a1", Avatar: Avatar{Shape: "pebble", Color: "blue"}},
		{ID: "a2", Avatar: Avatar{Shape: "ghost", Color: "green"}},
	}

	tt := ui.NewTester(func() {
		theme.With(pal, func() {
			ui.Column().Style(s.Width(320), s.Gap(8)).Children(func() {
				// 1. AvatarPileOptions: Expanded 动态 + nil 边界
				AvatarPile(AvatarPileOptions{
					Key:      "t3-pile-dyn",
					Items:    items,
					Size:     20,
					Max:      3,
					Expanded: expanded.Get,
				})
				AvatarPile(AvatarPileOptions{
					Key:   "t3-pile-nil",
					Items: items,
					Size:  20,
				})
				// 2. BadgeSpec: Text 动态 + 空串 + nil 边界
				Badge(BadgeSpec{Key: "t3-badge-dyn", Text: badgeText.Get, Tone: BadgeInfo})
				Badge(BadgeSpec{Key: "t3-badge-nil", Tone: BadgeNeutral})
				// 3. DividerRowSpec: Text 动态 + 空串 + nil 边界
				DividerRow(DividerRowSpec{Key: "t3-div-dyn", Text: divText.Get})
				DividerRow(DividerRowSpec{Key: "t3-div-nil"})
			})
		})
	}, 360, 260)
	defer tt.Close()
	tt.Frame()

	if !tt.HasText("草稿") || !tt.HasText("今天") {
		t.Fatalf("Badge/DividerRow 初始文案未渲染: %v", tt.Texts())
	}

	expanded.Set(true)
	badgeText.Set("运行中")
	divText.Set("昨天")
	tt.Frame()
	if !tt.HasText("运行中") || !tt.HasText("昨天") {
		t.Fatalf("热更新后 Badge/DividerRow 文案未刷新: %v", tt.Texts())
	}

	// 空串与 false 边界
	expanded.Set(false)
	badgeText.Set("")
	divText.Set("")
	tt.Frame()
	if tt.HasText("运行中") || tt.HasText("昨天") {
		t.Fatalf("置空后旧文案不应残留: %v", tt.Texts())
	}

	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("Untracked: %v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("OwnedWrites: %v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("StaticEffects: %v", got)
	}
}
