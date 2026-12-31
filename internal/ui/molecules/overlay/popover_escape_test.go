// popover_escape_test.go 验证 Popover、CommandMenu 与 InlineFrame 浮层的 Escape 拦截矩阵：
// 覆盖默认关闭、SwallowOutside 正交、OnEscape 先消费后关闭、DisableDefaultEscape 放行以及杜绝穿透全局 Shortcut。
package overlay

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestPopoverEscapeMatrixCoversSwallowCustomAndDisabled(t *testing.T) {
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	p.Reduced = true

	cases := []struct {
		name           string
		swallowOutside bool
		disableDefault bool
		customFirst    bool
	}{
		{name: "default_attach", swallowOutside: false, disableDefault: false, customFirst: false},
		{name: "swallow_outside", swallowOutside: true, disableDefault: false, customFirst: false},
		{name: "attach_custom_then_close", swallowOutside: false, disableDefault: false, customFirst: true},
		{name: "swallow_custom_blocks_layer_escape", swallowOutside: true, disableDefault: false, customFirst: true},
		{name: "disabled_default_escape", swallowOutside: false, disableDefault: true, customFirst: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var anchor ui.Element
			open := ui.NewSignal(true)
			query := ui.NewSignal("search")
			closeCalls := 0
			globalEsc := 0

			tt := ui.NewTester(func() {
				c := ui.Current()
				theme.Bind(theme.StaticReader(p))
				c.Root().Style(s.Background(p.Shell))
				ui.Shortcut(0, ui.KeyEscape, func() { globalEsc++ })
				ui.Box().Key("root").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20)).Children(func() {
					ui.ButtonBase().Key("anchor-btn").Style(s.Width(140), s.Height(28)).Label("触发器").Ref(&anchor)
				})
				spec := PopoverSpec{
					Key:                  "esc-matrix-pop",
					Open:                 open.Get,
					Anchor:               anchor,
					Placement:            PlacementBottom,
					Width:                200,
					MotionPreset:         MotionInstant,
					SwallowOutside:       tc.swallowOutside,
					DisableDefaultEscape: tc.disableDefault,
					Label:                func() string { return "测试浮层" },
					OnClose: func() {
						closeCalls++
						open.Set(false)
					},
					Body: func(_ ui.Element) {
						ui.Text("浮层内容")
					},
				}
				if tc.customFirst {
					spec.OnEscape = func() bool {
						if query.Peek() != "" {
							query.Set("")
							return true
						}
						return false
					}
				}
				Popover(spec)
			}, 480, 320)
			defer tt.Close()
			tt.Frame()

			if !tt.HasText("浮层内容") {
				t.Fatal("浮层打开后应显示正文内容")
			}

			if tc.disableDefault {
				tt.Key(0, ui.KeyEscape)
				tt.Frame()
				if !open.Peek() || closeCalls != 0 || globalEsc != 1 {
					t.Fatalf("DisableDefaultEscape=true 时不应关闭浮层且应放行 Esc：open=%v close=%d globalEsc=%d",
						open.Peek(), closeCalls, globalEsc)
				}
				assertNoReactiveIssues(t, tt)
				return
			}

			if tc.customFirst {
				// 第一次按 Esc：OnEscape 清空 query 并返回 true，必须阻断默认关闭、PopoverBase layerEscape 与全局 Esc。
				tt.Key(0, ui.KeyEscape)
				tt.Frame()
				if query.Peek() != "" {
					t.Fatalf("第一次按 Esc 应由 OnEscape 清空 query，got=%q", query.Peek())
				}
				if !open.Peek() || closeCalls != 0 || globalEsc != 0 {
					t.Fatalf("OnEscape 返回 true 后浮层应保持打开且不穿透全局 Esc：open=%v close=%d globalEsc=%d",
						open.Peek(), closeCalls, globalEsc)
				}
			}

			// 再次（或默认首次）按 Esc：执行默认关闭且绝不穿透至全局 Shortcut。
			tt.Key(0, ui.KeyEscape)
			tt.Frame()
			if open.Peek() || closeCalls != 1 {
				t.Fatalf("按 Esc 应精确关闭浮层一次：open=%v close=%d", open.Peek(), closeCalls)
			}
			if globalEsc != 0 {
				t.Fatalf("浮层承接 Esc 时绝不得穿透全局 Shortcut，got globalEsc=%d", globalEsc)
			}
			assertNoReactiveIssues(t, tt)
		})
	}
}

func TestCommandMenuAndInlineFrameEscapeCloseWithoutGlobalLeak(t *testing.T) {
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	p.Reduced = true

	t.Run("command_menu", func(t *testing.T) {
		var anchor ui.Element
		open := ui.NewSignal(true)
		closeCalls := 0
		globalEsc := 0

		tt := ui.NewTester(func() {
			c := ui.Current()
			theme.Bind(theme.StaticReader(p))
			c.Root().Style(s.Background(p.Shell))
			ui.Shortcut(0, ui.KeyEscape, func() { globalEsc++ })
			ui.Box().Key("cm-root").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20)).Children(func() {
				ui.ButtonBase().Key("cm-anchor").Style(s.Width(160), s.Height(28)).Label("输入框").Ref(&anchor)
			})
			CommandMenu(CommandMenuSpec{
				Key:    "cm-esc",
				Open:   open.Get,
				Anchor: anchor,
				Width:  260,
				Label:  func() string { return "命令菜单" },
				Items: func() []CommandMenuItem {
					return []CommandMenuItem{{Key: "k1", Prefix: "/", Name: "compact", Title: "/compact"}}
				},
				OnClose: func() {
					closeCalls++
					open.Set(false)
				},
			})
		}, 480, 320)
		defer tt.Close()
		tt.Frame()

		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		if open.Peek() || closeCalls != 1 || globalEsc != 0 {
			t.Fatalf("CommandMenu 默认按 Esc 应关闭且不穿透全局 Shortcut：open=%v close=%d globalEsc=%d",
				open.Peek(), closeCalls, globalEsc)
		}
		assertNoReactiveIssues(t, tt)
	})

	t.Run("inline_frame_more_menu", func(t *testing.T) {
		globalEsc := 0
		tt := ui.NewTester(func() {
			c := ui.Current()
			theme.Bind(theme.StaticReader(p))
			c.Root().Style(s.Background(p.Shell))
			ui.Shortcut(0, ui.KeyEscape, func() { globalEsc++ })
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20)).Children(func() {
				InlineFrame(InlineFrameSpec{
					Key:       "inline-esc",
					MoreLabel: func() string { return "更多" },
					Body:      func() { ui.Text("块正文").Style(s.Height(120)) },
					More: []InlineMenuItem{
						{Key: "copy", Title: func() string { return "复制源码" }, Run: func() {}},
					},
				})
			})
		}, 600, 420)
		defer tt.Close()
		tt.Frame()

		if err := tt.Click("更多"); err != nil {
			t.Fatalf("打开 InlineFrame 更多菜单失败：%v", err)
		}
		tt.Advance(200 * time.Millisecond)
		tt.Frame()
		if !tt.HasText("复制源码") {
			t.Fatalf("更多菜单应已展开，texts=%q", tt.Texts())
		}

		tt.Key(0, ui.KeyEscape)
		tt.Advance(200 * time.Millisecond)
		tt.Frame()
		if tt.HasText("复制源码") {
			t.Fatalf("InlineFrame 更多菜单按 Esc 后应关闭，texts=%q", tt.Texts())
		}
		if globalEsc != 0 {
			t.Fatalf("InlineFrame 更多菜单按 Esc 不得穿透触发全局 Shortcut，got globalEsc=%d", globalEsc)
		}
		assertNoReactiveIssues(t, tt)
	})
}
