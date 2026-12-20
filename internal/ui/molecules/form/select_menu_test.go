// select_menu_test.go 验证 form.SelectMenu 的展开态、防重开、方向键导航、Esc/外点关闭与零响应式告警。
package form

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestSelectMenuToggleKeyboardAndDismiss(t *testing.T) {
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	p.Reduced = true
	openSig := ui.NewSignal(false)
	picked := "a"
	tt := ui.NewTester(func() {
		c := ui.Current()
		c.Root().Style(s.Background(p.Shell))
		theme.With(p, func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(24)).Children(func() {
				SelectMenu(SelectMenuSpec{
					Select: SelectSpec{
						Key:   "test-sel",
						Label: "模式选择",
						Value: func() string { return picked },
						Width: 180,
					},
					Open: openSig,
					Options: func() []SelectOption {
						return []SelectOption{
							{Key: "a", Title: "标准模式", Selected: picked == "a", OnClick: func() { picked = "a" }},
							{Separator: true},
							{Key: "dis", Title: "禁用模式", Disabled: true, OnClick: func() { picked = "dis" }},
							{Key: "b", Title: "极速模式", Selected: picked == "b", OnClick: func() { picked = "b" }},
						}
					},
				})
			})
		})
	}, 420, 320)
	t.Cleanup(tt.Close)
	tt.Frame()

	btn, ok := tt.AccessByRole(ui.RoleButton, "模式选择")
	if !ok {
		t.Fatalf("未找到 SelectMenu 触发器，texts=%q", tt.Texts())
	}
	// 1. 点击展开，确认 RoleMenu 与选项出现。
	tt.ClickAt(btn.Bounds.Center())
	tt.Frame()
	if !openSig.Peek() {
		t.Fatal("点击触发器后 SelectMenu 应展开")
	}
	if _, ok := tt.AccessByRole(ui.RoleMenuItem, "极速模式"); !ok {
		t.Fatalf("展开后未找到菜单项「极速模式」，texts=%q", tt.Texts())
	}

	// 2. 再次点击触发器必须关闭且不得瞬间重开。
	tt.ClickAt(btn.Bounds.Center())
	tt.Advance(20 * time.Millisecond)
	tt.Frame()
	if openSig.Peek() {
		t.Fatal("再次点击已展开触发器后应保持关闭，不应被 OnPressOutside+OnClick 瞬间重开")
	}

	// 3. 方向键展开并跳过分隔线与禁用项，回车选中「极速模式」。
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if !openSig.Peek() {
		t.Fatal("按 Down 键应展开 SelectMenu")
	}
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if picked != "b" || openSig.Peek() {
		t.Fatalf("方向键+回车应跳过禁用项选中 b 并关闭：picked=%q open=%v", picked, openSig.Peek())
	}

	// 4. Esc 关闭与外部点击关闭。
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if !openSig.Peek() {
		t.Fatal("按 Up 键应展开 SelectMenu")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if openSig.Peek() {
		t.Fatal("按 Escape 后 SelectMenu 应关闭")
	}

	tt.ClickAt(btn.Bounds.Center())
	tt.Frame()
	tt.ClickAt(ui.Point{X: 390, Y: 290})
	tt.Frame()
	if openSig.Peek() {
		t.Fatal("点击外部空白区域后 SelectMenu 应关闭")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked reads: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned writes: %v", ow)
	}
}
