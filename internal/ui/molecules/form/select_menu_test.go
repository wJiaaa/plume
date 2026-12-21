// select_menu_test.go 验证 form.SelectMenu 的展开态、防重开、方向键导航、Esc/外点关闭与零响应式告警。
package form

import (
	"bytes"
	"fmt"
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
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
}

func TestSelectMenuMenuBaseWidthScrollHoverAndExitMotion(t *testing.T) {
	t.Run("width_scroll_hover_disabled_and_keys", func(t *testing.T) {
		p := theme.Compute(false, s.Hex("#339cff"), 0.5)
		p.Reduced = true
		openMatch := ui.NewSignal(false)
		openMinW := ui.NewSignal(false)
		openFixed := ui.NewSignal(false)
		openDis := ui.NewSignal(false)
		picked := "opt-0"

		tt := ui.NewTester(func() {
			c := ui.Current()
			c.Root().Style(s.Background(p.Shell))
			theme.With(p, func() {
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Gap(10)).Children(func() {
					SelectMenu(SelectMenuSpec{
						Select: SelectSpec{
							Key:   "sel-match",
							Label: "对齐锚点",
							Value: func() string { return picked },
							Width: 180,
						},
						Open:      openMatch,
						MaxHeight: 96,
						Options: func() []SelectOption {
							opts := make([]SelectOption, 0, 12)
							for i := range 10 {
								id := fmt.Sprintf("opt-%d", i)
								title := fmt.Sprintf("选项 %02d", i)
								opts = append(opts, SelectOption{
									Key:      id,
									Title:    title,
									Selected: picked == id,
									Disabled: i == 1,
									OnClick:  func() { picked = id },
								})
							}
							return opts
						},
					})
					SelectMenu(SelectMenuSpec{
						Select: SelectSpec{
							Key:   "sel-minw",
							Label: "最小宽度",
							Value: func() string { return "A" },
							Width: 120,
						},
						Open:     openMinW,
						MinWidth: 210,
						Options: func() []SelectOption {
							return []SelectOption{{Key: "a", Title: "项目 A", Selected: true}}
						},
					})
					SelectMenu(SelectMenuSpec{
						Select: SelectSpec{
							Key:   "sel-fixed",
							Label: "固定宽度",
							Value: func() string { return "X" },
							Width: 120,
						},
						Open:      openFixed,
						MenuWidth: 240,
						Options: func() []SelectOption {
							return []SelectOption{{Key: "x", Title: "项目 X", Selected: true}}
						},
					})
					SelectMenu(SelectMenuSpec{
						Select: SelectSpec{
							Key:      "sel-dis",
							Label:    "禁用菜单",
							Value:    func() string { return "不可选" },
							Width:    140,
							Disabled: true,
						},
						Open: openDis,
						Options: func() []SelectOption {
							return []SelectOption{{Key: "d", Title: "禁用项"}}
						},
					})
				})
			})
		}, 480, 360)
		t.Cleanup(tt.Close)
		tt.Frame()

		// 1. 禁用触发器点击不得展开菜单。
		disBtn, ok := tt.AccessByRole(ui.RoleButton, "禁用菜单")
		if !ok {
			t.Fatal("未找到禁用 SelectMenu 触发器")
		}
		tt.ClickAt(disBtn.Bounds.Center())
		tt.Frame()
		if openDis.Peek() {
			t.Fatal("禁用 SelectMenu 点击后不应展开")
		}

		// 2. MatchAnchor 宽 180px + MaxHeight 96px 约束 + Selected Checked 状态 + Hover 焦点跟随（跳过禁用项）。
		matchBtn, ok := tt.AccessByRole(ui.RoleButton, "对齐锚点")
		if !ok {
			t.Fatal("未找到对齐锚点触发器")
		}
		tt.ClickAt(matchBtn.Bounds.Center())
		tt.Frame()
		menuInfo, ok := tt.AccessByRole(ui.RoleMenu, "对齐锚点")
		if !ok {
			t.Fatalf("展开后未找到 RoleMenu「对齐锚点」，access=%+v", tt.AccessAll())
		}
		if d := menuInfo.Bounds.W - 180; d < -1 || d > 1 {
			t.Fatalf("默认应匹配锚点宽 180px，got=%.1f", menuInfo.Bounds.W)
		}
		if menuInfo.Bounds.H > 97 {
			t.Fatalf("MaxHeight=96 应限制菜单总高，got=%.1f", menuInfo.Bounds.H)
		}
		if opt0, ok := tt.AccessByRole(ui.RoleMenuItem, "选项 00"); !ok || !opt0.Checked {
			t.Fatalf("已选项应暴露 Checked=true：ok=%v info=%+v", ok, opt0)
		}
		if err := tt.Hover("选项 02"); err != nil {
			t.Fatalf("悬停选项 02 失败：%v", err)
		}
		if !tt.Focused("选项 02") {
			t.Fatal("悬停启用菜单项应同步移动焦点高亮")
		}
		if err := tt.Hover("选项 01"); err != nil {
			t.Fatalf("悬停禁用选项 01 失败：%v", err)
		}
		if tt.Focused("选项 01") {
			t.Fatal("悬停禁用菜单项不得获得焦点")
		}
		// End/Home/Space 导航选择与焦点归还。
		tt.Key(0, ui.KeyEnd)
		tt.Frame()
		if !tt.Focused("选项 09") {
			t.Fatal("按 End 键应聚焦最后一项「选项 09」")
		}
		tt.Key(0, ui.KeySpace)
		tt.Frame()
		if picked != "opt-9" || openMatch.Peek() || !tt.Focused("对齐锚点") {
			t.Fatalf("Space 应选中 opt-9、关闭菜单并归还焦点：picked=%q open=%v focused=%v", picked, openMatch.Peek(), tt.Focused("对齐锚点"))
		}

		// 3. MinWidth=210 撑宽于 120px 触发器；Tab 关闭并归还焦点。
		minBtn, _ := tt.AccessByRole(ui.RoleButton, "最小宽度")
		tt.ClickAt(minBtn.Bounds.Center())
		tt.Frame()
		minMenu, ok := tt.AccessByRole(ui.RoleMenu, "最小宽度")
		if !ok {
			t.Fatal("未找到最小宽度 RoleMenu")
		}
		if d := minMenu.Bounds.W - 210; d < -1 || d > 1 {
			t.Fatalf("MinWidth=210 应生效，got=%.1f", minMenu.Bounds.W)
		}
		tt.Key(0, ui.KeyTab)
		tt.Frame()
		if openMinW.Peek() || !tt.Focused("最小宽度") {
			t.Fatalf("Tab 应关闭菜单并归还焦点：open=%v focused=%v", openMinW.Peek(), tt.Focused("最小宽度"))
		}

		// 4. MenuWidth=240 固定宽生效。
		fixedBtn, _ := tt.AccessByRole(ui.RoleButton, "固定宽度")
		tt.ClickAt(fixedBtn.Bounds.Center())
		tt.Frame()
		fixedMenu, ok := tt.AccessByRole(ui.RoleMenu, "固定宽度")
		if !ok {
			t.Fatal("未找到固定宽度 RoleMenu")
		}
		if d := fixedMenu.Bounds.W - 240; d < -1 || d > 1 {
			t.Fatalf("MenuWidth=240 应生效，got=%.1f", fixedMenu.Bounds.W)
		}
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		assertNoReactiveIssues(t, tt)
	})

	t.Run("smooth_exit_motion_no_residual", func(t *testing.T) {
		p := theme.Compute(false, s.Hex("#339cff"), 0.5)
		openSig := ui.NewSignal(false)
		tt := ui.NewTester(func() {
			c := ui.Current()
			c.Root().Style(s.Background(p.Shell))
			theme.With(p, func() {
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20)).Children(func() {
					SelectMenu(SelectMenuSpec{
						Select: SelectSpec{
							Key:   "sel-anim",
							Label: "动效选择",
							Value: func() string { return "默认" },
							Width: 160,
						},
						Open: openSig,
						Options: func() []SelectOption {
							return []SelectOption{
								{Key: "a", Title: "默认", Selected: true},
								{Key: "b", Title: "柔和"},
							}
						},
					})
				})
			})
		}, 360, 260)
		t.Cleanup(tt.Close)
		tt.Frame()
		basePix := bytes.Clone(tt.Image().Pix)

		openSig.Set(true)
		tt.Advance(200 * time.Millisecond)
		tt.Frame()
		if _, ok := tt.Find("柔和"); !ok {
			t.Fatal("展开落定后应显示菜单项「柔和」")
		}
		openSig.Set(false)
		tt.Advance(40 * time.Millisecond)
		if bytes.Equal(basePix, tt.Image().Pix) {
			t.Fatal("非减弱动效关闭 40ms 时应处于平滑退场途中")
		}
		tt.Advance(140 * time.Millisecond)
		tt.Frame()
		if !bytes.Equal(basePix, tt.Image().Pix) {
			t.Fatal("退场结束后应彻底卸载并 100% 还原底图")
		}
		assertNoReactiveIssues(t, tt)
	})
}
