// sidebar.go 提供「拍档」左栏入口 BuildSidebar：顶部「新建拍档」胶囊与名称搜索，下方按最近对话排序的拍档列表与群组分区。
package bots

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/edgefade"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

type sidebarCtrl struct {
	ws       *botsWorkspace
	deps     hostKit
	disposed bool
	searchEl ui.Element
	menu     *ui.Signal[rowMenu]
	// renaming 是改名框的目标（拍档或群组 ID），空表示关闭；renameDraft 是框里的名字。
	renaming, renameDraft *ui.Signal[string]
	// botIDs、groupIDs 是左栏此刻按顺序显示的拍档与没归档的群组，拖拽排序时取同一段的顺序。
	botIDs, groupIDs func() []string
	// archivedOpen 表示「已归档」的群组展开着。
	archivedOpen *ui.Signal[bool]
}

// BuildSidebar 渲染「拍档」左栏。须在 MyGo UI 主线程调用；与 BuildPage 经同窗口共享工作区实时同步。
func BuildSidebar(v pluginsurface.View, host pluginsurface.NativeHost) {
	c := ui.Current()
	deps := hostKit{host}
	r := theme.Reader()
	ws, release := acquireWorkspace(v, deps)
	ctrl := &sidebarCtrl{
		ws: ws, deps: deps, menu: ui.NewSignal(rowMenu{}), renaming: ui.NewSignal(""), renameDraft: ui.NewSignal(""),
		archivedOpen: ui.NewSignal(false),
	}
	ui.OnCleanup(func() {
		ctrl.disposed = true
		release()
	})
	// 首屏拉取放到 Post 里，避免构建体同步回调写信号。
	if c != nil {
		c.Post(func() {
			if ctrl.disposed {
				return
			}
			if !ws.loaded {
				ws.requestLoad()
			}
			if !ws.groupsLoaded {
				ws.requestGroups()
			}
		})
	}

	idsMemo := ui.NewMemoFunc(func() []string {
		_ = ws.listRev.Get()
		return sortedBotIDs(ws.bots, deps.meta, ws.query.Get())
	}, slices.Equal)
	ctrl.botIDs = idsMemo.Get
	scroll := ui.NewScrollState()

	ui.Column().Key("bots-sidebar-root").Style(
		s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0),
	).Children(func() {
		ui.Column().Key("bots-sidebar-top").Style(
			s.Width(s.Fill), s.NoShrink(true), s.Padding(0, 10, 4, 10), s.Gap(6),
		).Children(func() {
			ctrl.buildNewCapsule()
			ctrl.buildSearchBox()
		})
		layout.NativeScroll("bots-list-scroll", scroll, layout.NativeScrollOptions{
			TopInset:    4,
			BottomInset: func() float32 { return 4 },
			OnScrollElement: func(sc ui.Element) {
				edgefade.AttachVerticalScroll(sc, scroll, 14, 22)
			},
		}, func() {
			ui.Column().Key("bots-list").Style(s.Width(s.Fill), s.Padding(6, 10, 8, 10), s.Gap(2)).Children(func() {
				ui.Show(func() bool { return len(idsMemo.Get()) > 0 }, func() {
					ui.Text(locales.BotsSectionAgents).Style(
						s.Padding(4, 8, 6, 8), s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.SingleLine(true),
						s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
					)
				}, func() {
					ui.Show(ws.readLoaded, func() {
						ui.Text(func() string {
							if ws.query.Get() != "" {
								return locales.BotsNoMatch()
							}
							return locales.BotsSidebarEmpty()
						}).Style(
							s.Padding(24, 8), s.FontSize(13), s.LineHeight(1.6), s.Width(s.Fill), s.TextAlign(s.Center),
							s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
						)
					})
				})
				ui.For(idsMemo, func(id string) string { return id }, func(id string) {
					ctrl.buildRow(id)
				})
				ctrl.buildGroupSection()
			})
		})
	})
	ctrl.buildRowMenu()
	ctrl.buildRenameDialog()
}

func (ctrl *sidebarCtrl) buildNewCapsule() {
	r := theme.Reader()
	lbl := locales.BotsNewAgent
	action.RowSurface(primitive.ClickableBoxSpec{
		Key:     "bots-new-btn",
		Label:   lbl,
		Tone:    primitive.ToneBare,
		Radius:  primitive.RadiusBtn,
		Height:  32,
		Padding: s.Padding(0, 10),
		ExtraStyle: []s.Attr{
			s.Dynamic(func() s.Attr {
				cur := r.Get()
				return s.Of(
					s.Background(cur.Ink.Alpha(theme.Lerp(0.045, 0.06, cur.DarkMix))),
					s.TextColor(cur.Ink),
					s.Hover(s.Background(cur.Ink.Alpha(theme.Lerp(0.08, 0.11, cur.DarkMix)))),
					s.Pressed(s.Background(cur.Elevated)),
					theme.HoverWithAttr(motion.ButtonTransitionSpec(), cur.Animating),
				)
			}),
			theme.LivePressMotionState(),
		},
		OnClick: ctrl.ws.openNewBot,
		Children: func(primitive.InteractiveState) {
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				action.AnimatedIconGroup("bots-new-plus", icons.Plus, 15, s.Color{})
				ui.Text(lbl).Style(
					s.FontSize(13.5), s.FontWeight(theme.WeightMedium), s.SingleLine(true),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
				)
			})
		},
	})
}

func (ctrl *sidebarCtrl) buildSearchBox() {
	r := theme.Reader()
	ws := ctrl.ws
	box := ui.Row().Key("bots-search-box").Style(
		s.Width(s.Fill), s.Height(30), s.Padding(0, 8), s.Gap(6),
		s.Align(s.Center), s.BorderWidth(1), s.BorderColor(s.Transparent),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(
				s.Radius(cur.RBtn),
				s.Background(cur.Ink.Alpha(theme.Lerp(0.035, 0.08, cur.DarkMix))),
				s.Hover(s.Background(cur.Ink.Alpha(theme.Lerp(0.05, 0.105, cur.DarkMix)))),
				s.FocusWithin(
					s.Background(cur.Ink.Alpha(theme.Lerp(0.06, 0.12, cur.DarkMix))),
					s.BorderColor(cur.Accent.Alpha(theme.Lerp(0.45, 0.55, cur.DarkMix))),
				),
			)
		}),
		theme.HoverOf(r),
	)
	box.Children(func() {
		ui.Icon(icons.Search).Style(
			s.Width(13.5), s.Height(13.5), s.NoShrink(true),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
		)
		ui.TextInputBase(ws.query).
			Placeholder(locales.BotsSearchPlaceholder).
			OnTextKey(func(k ui.TextKey) bool {
				if k.Mods == 0 && k.Key == ui.KeyEscape && ws.query.Peek() != "" {
					k.SetText("")
					return true
				}
				return false
			}).
			Key("bots-search-in").
			Label(locales.BotsSearchPlaceholder).
			Style(
				s.FontSize(12.5), s.Grow(1), s.MinWidth(0),
				s.PlaceholderColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
			).
			ContextMenu(theme.EditContextMenu).
			Ref(&ctrl.searchEl)
		ui.Show(func() bool { return ws.query.Get() != "" }, func() {
			action.IconButton(action.IconSpec{
				Key:      "bots-search-clr",
				Icon:     icons.Close,
				Label:    locales.CommonClearSearch,
				Tooltip:  locales.CommonClearSearch,
				Size:     22,
				IconSize: 13,
				OnClick: func() {
					ws.query.Set("")
					if ctrl.searchEl.Valid() {
						ctrl.searchEl.Focus()
					}
				},
			})
		})
	})
}
