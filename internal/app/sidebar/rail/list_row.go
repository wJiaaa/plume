// list_row.go 把会话行的外壳、状态点、滚动标题、相对时间与悬停「更多」按钮开放给插件侧栏，
// 拍档等插件列表与主对话的会话列表同款；数据与菜单由插件经 pluginsurface.ListRowSpec 提供。
package rail

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// ListRow 返回注入给插件视图的侧栏行绘制函数，外观与交互和 sessionRow 共用同一套外壳、状态点与按钮。
func ListRow(app *state.App) func(pluginsurface.ListRowSpec) {
	return func(spec pluginsurface.ListRowSpec) { buildListRow(app, spec) }
}

func buildListRow(app *state.App, spec pluginsurface.ListRowSpec) {
	const reserve float32 = 22 + 4 + 8
	c, r := ui.Current(), theme.Reader()
	hovered, pressed := ui.NewSignal(false), ui.NewSignal(false)
	selected := func() bool { return spec.Selected != nil && spec.Selected() }
	title := func() string { return cmpTitle(spec.Title) }
	openAt := func(pt ui.Point) {
		if spec.OnMenu != nil {
			spec.OnMenu(pt)
		}
	}
	openBelow := func(el ui.Element) {
		b := el.Bounds()
		openAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H})
	}
	shell := ui.Box().Key(spec.Key).Style(
		s.Width(s.Fill), s.Height(32), s.Align(s.Center), s.Justify(s.Center),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(sidebarRowShellAttr(pluginsurface.SessionRowDecoration{}, selected(), hovered.Get(), pressed.Get(), cur), theme.HoverAttr(cur.Animating))
		}),
	)
	shell.OnHover(func(in bool) { hovered.Set(in) })
	shell.Children(func() {
		main := primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key: spec.Key + "-btn", Label: title, Tooltip: spec.Tooltip, TooltipPlacement: theme.TooltipRight,
			Tone: primitive.ToneBare, Radius: primitive.RadiusBtn, FillWidth: true, Align: s.Center,
			Padding: s.Padding(0, 8, 0, 10), ExtraStyle: []s.Attr{s.Height(s.Fill)},
			OnClick: spec.OnClick,
			Children: func(primitive.InteractiveState) {
				ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
					if spec.Status != nil {
						ui.DynamicOn(spec.Status, func(st pluginsurface.RowStatus) { listRowStatus(app, st, r) })
					}
					if spec.Leading != nil {
						spec.Leading()
					}
					ui.DynamicOn(title, func(t string) {
						anim.PlumeScrollTextWithClear(
							spec.Key+"-title", t, 14, theme.WeightRegular,
							func() s.Color { return sidebarRowTitleColor(pluginsurface.SessionRowDecoration{}, r.Get()) },
							hovered.Get, hovered.Get, reserve-6, false,
						)
					})
					ui.Show(func() bool { return !hovered.Get() && spec.UpdatedAt != nil && spec.UpdatedAt() > 0 }, func() {
						listRowAge(app, c, spec.UpdatedAt, r)
					})
				})
			},
		})
		main.OnPress(func(down bool) { pressed.Set(down) })
		main.OnPointer(func(ev ui.PointerEvent) {
			if ev.Kind == ui.PointerPress && ev.Button == 1 {
				openAt(ev.Window)
			}
		})
		openByKey := func() {
			b := shell.Bounds()
			openAt(ui.Point{X: b.X + 12, Y: b.Y + b.H})
		}
		main.OnShortcut(0, ui.KeyContextMenu, openByKey)
		main.OnShortcut(ui.Shift, ui.KeyF10, openByKey)
		ui.Show(func() bool { return hovered.Get() && spec.OnMenu != nil }, func() {
			theme.ApplyMotion(
				ui.Row().Key(spec.Key+"-actions").Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Right(4), s.Gap(2), s.Align(s.Center)),
				anim.HoverRevealTransition(),
			).Children(func() {
				var more ui.Element
				more = kit.SidebarSmallMenuButton(
					spec.Key+"-more",
					func() string { return locales.SidebarSessionActionsLabel(title()) },
					locales.SidebarSessionActions, icons.MoreHorizontal,
					func() bool { return false },
					func() { openBelow(more) },
					openBelow,
				)
			})
		})
	})
}

func cmpTitle(title func() string) string {
	if title == nil {
		return ""
	}
	return title()
}

// listRowStatus 画 14×14 状态点，颜色与提示和 sessionStatusMark 一致。
func listRowStatus(app *state.App, st pluginsurface.RowStatus, r ui.Reader[theme.Palette]) {
	m := locales.In(ui.Untrack(ui.Current().Locale))
	slot := ui.Box().Style(s.Width(14), s.Height(14), s.NoShrink(true), s.Justify(s.Center), s.Align(s.Center))
	dot := func(tip string, col func(theme.Palette) s.Color, hollow bool) {
		slot.Tooltip(tip).Children(func() { reactiveStatusDot(7, theme.ColorOf(r, col), hollow) })
	}
	switch st {
	case pluginsurface.RowWaiting:
		dot(m.SidebarStatusApproval(), func(p theme.Palette) s.Color { return p.Warning }, false)
	case pluginsurface.RowRunning:
		reduced, tip := app.ReduceMotion() || r.Peek().Reduced, m.SidebarStatusRunning()
		accent := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })
		violet := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Violet })
		slot.Label(tip).Tooltip(tip).Children(func() {
			if app.Prefs.RunningIndicatorStyle() == "spinner" {
				anim.DrawActionSpinner(12, accent, reduced)
				return
			}
			anim.DrawPlumeBreathe(12, accent, violet, reduced)
		})
	case pluginsurface.RowFailed:
		dot(m.SidebarStatusFailedUnread(), func(p theme.Palette) s.Color { return p.Danger }, false)
	case pluginsurface.RowUnread:
		dot(m.SidebarStatusUnread(), func(p theme.Palette) s.Color { return p.Accent }, false)
	default:
		slot.Children(func() {
			reactiveStatusDot(7, theme.ColorOf(r, func(cur theme.Palette) s.Color {
				return cur.InkFaint.Alpha(theme.Lerp(0.58, 0.52, cur.DarkMix))
			}), true)
		})
	}
}

// listRowAge 画右侧相对时间，跟随侧栏的分钟刷新，样式与会话行一致。
func listRowAge(app *state.App, c *ui.Context, updatedAt func() int64, r ui.Reader[theme.Palette]) {
	at := func() time.Time { return time.UnixMilli(updatedAt()) }
	ui.Text(func() string {
		if sig := app.SessionList.TimeTickSig; sig != nil {
			_ = sig.Get()
		}
		return kit.SessionAgeFor(locales.In(c.Locale()), at(), kit.WallNow(c))
	}).Style(
		s.FontSize(12), s.LineHeight(1.2), s.FontFeatures("tnum"),
		s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
		s.Margin(0, 0, 0, 4), s.SingleLine(true), s.NoShrink(true),
	).Tooltip(func() string { return sidebarsess.SessionExactTime(at()) })
}
