// list_row.go 把会话行的外壳、状态点、滚动标题、相对时间、悬停按钮、悬停卡片与拖拽排序开放给插件侧栏，
// 拍档等插件列表与主对话的会话列表同款；数据与菜单由插件经 pluginsurface.ListRowSpec 提供。
package rail

import (
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// ListRow 返回注入给插件视图的侧栏行绘制函数，外观与交互和 sessionRow 共用同一套外壳、状态点与按钮；
// sessions 是会话列表的宿主，插件行的悬停卡片与拖拽沿用它的状态机。
func ListRow(app *state.App, sessions *sidebarsess.Host) func(pluginsurface.ListRowSpec) {
	return func(spec pluginsurface.ListRowSpec) { buildListRow(app, sessions, spec) }
}

func buildListRow(app *state.App, sessions *sidebarsess.Host, spec pluginsurface.ListRowSpec) {
	r := theme.Reader()
	hovered, pressed := ui.NewSignal(false), ui.NewSignal(false)
	hasCard := spec.Card != nil
	if hasCard {
		ui.OnCleanup(sidebarsess.RegisterRowCard(app, sessions, spec.Key, spec.Card))
	}
	drag := listRowDrag{app: app, sessions: sessions, spec: spec.Drag}
	selected := func() bool { return spec.Selected != nil && spec.Selected() }
	var shell ui.Element
	build := func() {
		shell = ui.Box().Key(spec.Key).Style(
			s.Width(s.Fill), s.Height(32), s.Align(s.Center), s.Justify(s.Center),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(sidebarRowShellAttr(pluginsurface.SessionRowDecoration{}, selected(), hovered.Get(), pressed.Get(), cur), theme.HoverAttr(cur.Animating))
			}),
			s.Opacity(drag.opacity),
		)
		shell.OnHover(func(in bool) {
			hovered.Set(in)
			switch {
			case !hasCard:
			case !in:
				sidebarsess.LeaveSidebarHoverCard(app, sessions, statenav.HoverCardRow, spec.Key)
			case !sidebarsess.IsSidebarDragging(app):
				sidebarsess.TrackSidebarHoverCard(app, sessions, statenav.HoverCardRow, spec.Key, shell.Bounds())
			}
		})
		if hasCard {
			shell.OnPointerMove(func(x, y float32) {
				if !sidebarsess.IsSidebarDragging(app) {
					b := shell.Bounds()
					sidebarsess.MoveSidebarHoverCard(app, sessions, statenav.HoverCardRow, spec.Key, b, ui.Point{X: b.X + x, Y: b.Y + y})
				}
			})
		}
		shell.Children(func() { buildListRowBody(app, sessions, spec, &shell, hovered, pressed, drag) })
	}
	if spec.Drag == nil {
		build()
		return
	}
	// 拖拽时在落点处画一条线：往上拖画在目标行上方，往下拖画在下方，与会话行一致。
	ui.Column().Key(spec.Key+"-wrap").Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
		ui.Show(drag.dropAt(true), func() { sessionDropLine(spec.Key+"-drop-before", r) })
		build()
		ui.Show(drag.dropAt(false), func() { sessionDropLine(spec.Key+"-drop-after", r) })
	})
}

// buildListRowBody 画行内的主按钮（状态点、头像、滚动标题、相对时间）与悬停浮出的置顶、归档、更多按钮。
func buildListRowBody(
	app *state.App, sessions *sidebarsess.Host, spec pluginsurface.ListRowSpec,
	shell *ui.Element, hovered, pressed *ui.Signal[bool], drag listRowDrag,
) {
	r := theme.Reader()
	hasCard := spec.Card != nil
	title := func() string { return cmpTitle(spec.Title) }
	canPin := spec.Pinned != nil && spec.OnPin != nil
	canArchive := spec.Archived != nil && spec.OnArchive != nil
	acts := 0
	for _, on := range []bool{canPin, canArchive, spec.OnMenu != nil} {
		if on {
			acts++
		}
	}
	reserve := float32(22*acts + 2*max(acts-1, 0) + 4 + 8)
	pressCard := func(hasPt bool, pt ui.Point) {
		if hasCard {
			sidebarsess.PressSidebarHoverCard(app, sessions, statenav.HoverCardRow, spec.Key, hasPt, pt)
		}
	}
	openAt := func(pt ui.Point) {
		if spec.OnMenu != nil {
			app.DismissSidebarHoverCard()
			spec.OnMenu(pt)
		}
	}
	openBelow := func(el ui.Element) {
		b := el.Bounds()
		openAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H})
	}
	tooltip := spec.Tooltip
	if hasCard {
		tooltip = nil
	}
	consumeDrag := func() bool { return false }
	main := primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key: spec.Key + "-btn", Label: title, Tooltip: tooltip, TooltipPlacement: theme.TooltipRight,
		Tone: primitive.ToneBare, Radius: primitive.RadiusBtn, FillWidth: true, Align: s.Center,
		Padding: s.Padding(0, 8, 0, 10), ExtraStyle: []s.Attr{s.Height(s.Fill)},
		OnClick: func() {
			if consumeDrag() {
				return
			}
			pressCard(false, ui.Point{})
			if spec.OnClick != nil {
				spec.OnClick()
			}
		},
		Children: func(primitive.InteractiveState) {
			ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				listRowLead(app, spec, r)
				ui.DynamicOn(title, func(t string) {
					anim.PlumeScrollTextWithClear(
						spec.Key+"-title", t, 14, theme.WeightRegular,
						func() s.Color { return r.Get().Ink },
						hovered.Get, hovered.Get, reserve-6, false,
					)
				})
				ui.Show(func() bool { return !hovered.Get() }, func() { listRowTail(app, sessions, spec, r) })
			})
		},
	})
	main.OnPress(func(down bool) {
		pressed.Set(down)
		if down {
			pressCard(false, ui.Point{})
		}
	})
	main.OnPointer(func(ev ui.PointerEvent) {
		switch {
		case ev.Kind != ui.PointerPress:
		case ev.Button == 1:
			openAt(ev.Window)
		case ev.Button == 0:
			pressCard(true, ev.Window)
		}
	})
	openByKey := func() {
		b := shell.Bounds()
		openAt(ui.Point{X: b.X + 12, Y: b.Y + b.H})
	}
	main.OnShortcut(0, ui.KeyContextMenu, openByKey)
	main.OnShortcut(ui.Shift, ui.KeyF10, openByKey)
	if spec.Drag != nil {
		consumeDrag = drag.bind(main, func() ui.Element { return *shell }, ui.Untrack(title))
	}
	ui.Show(func() bool { return hovered.Get() && acts > 0 }, func() {
		theme.ApplyMotion(
			ui.Row().Key(spec.Key+"-actions").Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Right(4), s.Gap(2), s.Align(s.Center)),
			anim.HoverRevealTransition(),
		).Children(func() {
			if canPin {
				ui.DynamicOn(spec.Pinned, func(pinned bool) {
					listRowToggle(spec.Key+"-pin", pinned, rowPin, rowUnpin, title, spec.OnPin, openBelow)
				})
			}
			if canArchive {
				ui.DynamicOn(spec.Archived, func(archived bool) {
					listRowToggle(spec.Key+"-archive", archived, rowArchive, rowUnarchive, title, spec.OnArchive, openBelow)
				})
			}
			if spec.OnMenu != nil {
				var more ui.Element
				more = kit.SidebarSmallMenuButton(
					spec.Key+"-more",
					func() string { return locales.SidebarSessionActionsLabel(title()) },
					locales.SidebarSessionActions, icons.MoreHorizontal,
					func() bool { return false },
					func() { openBelow(more) },
					openBelow,
				)
			}
		})
	})
}

// rowToggle 是置顶、归档这类悬停按钮的一种样子：图标、提示与带行标题的无障碍名称。
type rowToggle struct {
	icon  *ui.SVG
	tip   func() string
	label func(title string) string
}

var (
	rowPin       = rowToggle{icon: icons.Pin, tip: locales.SessionMenuPin, label: locales.SidebarRowPinLabel}
	rowUnpin     = rowToggle{icon: icons.PinOff, tip: locales.SessionMenuUnpin, label: locales.SidebarUnpinSessionLabel}
	rowArchive   = rowToggle{icon: icons.Archive, tip: locales.SessionMenuArchive, label: locales.SidebarRowArchiveLabel}
	rowUnarchive = rowToggle{icon: icons.ArchiveRestore, tip: locales.SidebarRowUnarchive, label: locales.SidebarRowUnarchiveLabel}
)

// listRowToggle 画一个开关按钮：now 为真时显示 off 的样子（取消置顶、取消归档），点按以相反的值回调 set。
func listRowToggle(key string, now bool, on, off rowToggle, title func() string, set func(bool), openBelow func(ui.Element)) {
	st := on
	if now {
		st = off
	}
	label := func() string { return st.label(title()) }
	kit.SidebarSmallIconButton(key, label, st.tip, st.icon, false, func() { set(!now) }, openBelow)
}

// listRowDrag 把插件行接到会话行的拖拽状态机上：分组键加 row: 前缀，免得和项目 ID 撞在一起。
type listRowDrag struct {
	app      *state.App
	sessions *sidebarsess.Host
	spec     *pluginsurface.ListRowDrag
}

func (d listRowDrag) group() string { return "row:" + d.spec.Group }

// active 返回正在进行的拖拽是不是这一组的。
func (d listRowDrag) active() (statenav.SidebarSessionDragState, bool) {
	if d.spec == nil {
		return statenav.SidebarSessionDragState{}, false
	}
	_ = d.app.SidebarSignals().WatchDrag()
	sd := d.app.SessionList.SessDrag()
	return sd, sd.Started && sd.ProjectID == d.group()
}

// opacity 让被拖着的那一行变淡，与会话行一致。
func (d listRowDrag) opacity() float32 {
	if sd, ok := d.active(); ok && sd.SessionID == d.spec.ID {
		return 0.4
	}
	return 1
}

// dropAt 返回落点线是否画在这一行的上方（before）或下方：落点正是这一行时，往上拖画上方，往下拖画下方。
func (d listRowDrag) dropAt(before bool) func() bool {
	return func() bool {
		sd, ok := d.active()
		if !ok || sd.To < 0 || sd.To >= len(sd.RootIDs) || sd.RootIDs[sd.To] != d.spec.ID {
			return false
		}
		if before {
			return sd.From > sd.To
		}
		return sd.From < sd.To
	}
}

// bind 在主按钮上绑定拖拽，返回松手后用来吞掉那一下单击的判断。
func (d listRowDrag) bind(el ui.Element, shell func() ui.Element, title string) func() bool {
	spec := d.spec
	return sidebarsess.BindSessionRowDrag(d.app, d.sessions, el, sidebarsess.SessionRowDragSpec{
		ProjectID: d.group(), SessionID: spec.ID, Title: title, Shell: shell,
		Live: func() (int, []string) {
			ids := spec.IDs()
			return slices.Index(ids, spec.ID), ids
		},
		OnReorder: func(_ string, ids []string, from, to int) {
			if spec.OnReorder != nil {
				spec.OnReorder(moveID(ids, from, to))
			}
		},
	})
}

// moveID 把 ids[from] 挪到 to 的位置，返回新的切片；位置不合法时原样返回副本。
func moveID(ids []string, from, to int) []string {
	out := slices.Clone(ids)
	if from < 0 || from >= len(out) || to < 0 || to >= len(out) || from == to {
		return out
	}
	id := out[from]
	out = slices.Delete(out, from, from+1)
	return slices.Insert(out, to, id)
}

func cmpTitle(title func() string) string {
	if title == nil {
		return ""
	}
	return title()
}

// listRowLead 画行首：有头像时只放头像，没有时放状态点。
func listRowLead(app *state.App, spec pluginsurface.ListRowSpec, r ui.Reader[theme.Palette]) {
	switch {
	case spec.Leading != nil:
		spec.Leading()
	case spec.Status != nil:
		ui.DynamicOn(spec.Status, func(st pluginsurface.RowStatus) { listRowStatus(app, st, r) })
	}
}

// listRowTail 画行尾：带头像的行把未读、运行等状态放在这里，空闲时不占位置，头像不会左右移动；再后面是相对时间。
func listRowTail(app *state.App, sessions *sidebarsess.Host, spec pluginsurface.ListRowSpec, r ui.Reader[theme.Palette]) {
	if spec.Leading != nil && spec.Status != nil {
		ui.DynamicOn(spec.Status, func(st pluginsurface.RowStatus) {
			if st != pluginsurface.RowIdle {
				listRowStatus(app, st, r)
			}
		})
	}
	if spec.UpdatedAt != nil {
		ui.Show(func() bool { return spec.UpdatedAt() > 0 }, func() { listRowAge(sessions, spec.UpdatedAt, r) })
	}
}

// listRowStatus 画 14×14 状态点，颜色与提示和 sessionStatusMark 一致。
func listRowStatus(app *state.App, st pluginsurface.RowStatus, r ui.Reader[theme.Palette]) {
	slot := ui.Box().Style(s.Width(14), s.Height(14), s.NoShrink(true), s.Justify(s.Center), s.Align(s.Center))
	dot := func(tip func() string, col func(theme.Palette) s.Color, hollow bool) {
		slot.Tooltip(tip).Children(func() { reactiveStatusDot(7, theme.ColorOf(r, col), hollow) })
	}
	switch st {
	case pluginsurface.RowWaiting:
		dot(locales.SidebarStatusApproval, func(p theme.Palette) s.Color { return p.Warning }, false)
	case pluginsurface.RowRunning:
		reduced := app.ReduceMotion() || r.Peek().Reduced
		accent := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })
		violet := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Violet })
		slot.Label(locales.SidebarStatusRunning).Tooltip(locales.SidebarStatusRunning).Children(func() {
			ui.DynamicOn(app.Prefs.RunningIndicatorStyle, func(runStyle string) {
				if runStyle == "spinner" {
					anim.DrawActionSpinner(12, accent, reduced)
					return
				}
				anim.DrawPlumeBreathe(12, accent, violet, reduced)
			})
		})
	case pluginsurface.RowFailed:
		dot(locales.SidebarStatusFailedUnread, func(p theme.Palette) s.Color { return p.Danger }, false)
	case pluginsurface.RowUnread:
		dot(locales.SidebarStatusUnread, func(p theme.Palette) s.Color { return p.Accent }, false)
	default:
		slot.Children(func() {
			reactiveStatusDot(7, theme.ColorOf(r, func(cur theme.Palette) s.Color {
				return cur.InkFaint.Alpha(theme.Lerp(0.58, 0.52, cur.DarkMix))
			}), true)
		})
	}
}

// listRowAge 画右侧相对时间，跟随侧栏的分钟刷新，样式与会话行一致。
func listRowAge(sessions *sidebarsess.Host, updatedAt func() int64, _ ui.Reader[theme.Palette]) {
	c := ui.Current()
	at := func() time.Time { return time.UnixMilli(updatedAt()) }
	ui.Text(func() string {
		if sig := sessions.TimeTickSignal(); sig != nil {
			_ = sig.Get()
		}
		return kit.SessionAgeFor(locales.In(c.Locale()), at(), kit.WallNow(c))
	}).Style(
		s.FontSize(12), s.LineHeight(1.2), s.FontFeatures("tnum"),
		s.TextColor(s.Palette.TextMuted),
		s.Margin(0, 0, 0, 4), s.SingleLine(true), s.NoShrink(true),
	).Tooltip(func() string { return sidebarsess.SessionExactTime(at()) })
}
