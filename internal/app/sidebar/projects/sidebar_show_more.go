// sidebar_show_more.go 实现项目内会话分页计数状态与侧栏拖拽跟随胶囊渲染。
package projects

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const sidebarSessionPage = 5

func (a *view) projectShownCount(projectID string) int {
	return a.host.ViewState().ShownCount(projectID, sidebarSessionPage)
}

func (a *view) expandProjectSessions(projectID string) {
	a.host.ViewState().SetShownCount(projectID, a.projectShownCount(projectID)+sidebarSessionPage)
	a.app.SidebarSignals().BumpProjects()
}

func (a *view) collapseProjectSessions(projectID string) {
	st := a.host.ViewState()
	if st.shownByProject == nil {
		return
	}
	st.SetShownCount(projectID, sidebarSessionPage)
	a.app.SidebarSignals().BumpProjects()
}

type carriedPillKey struct {
	active       bool
	kind         string // "project" | "group" | "session"
	title        string
	targetHint   string
	hoverUngroup bool
}

// buildSidebarCarriedPill 在拖拽侧栏项目、逻辑分组或会话时挂载单次 Overlay，并经独立 DragY 信号实时平滑跟随指针。
func (a *view) buildSidebarCarriedPill() {
	c := ui.Current()
	r := theme.Reader()
	winSize := c.Size()
	accent := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })
	projDragY := sidebarsess.EnsureDragY(&a.app.SessionList.ProjDragRef().DragY, 0)
	grpDragY := sidebarsess.EnsureDragY(&a.app.SessionList.Groups.Drag.DragY, 0)
	sessDragY := sidebarsess.EnsureDragY(&a.app.SessionList.SessDragRef().DragY, 0)

	ui.DynamicOn(func() carriedPillKey {
		_ = a.app.SidebarSignals().WatchDrag()
		pd := a.app.SessionList.ProjDrag()
		sd := a.app.SessionList.SessDrag()
		switch {
		case pd.Started && pd.Title != "":
			return carriedPillKey{active: true, kind: "project", title: pd.Title}
		case a.app.SessionList.Groups.Drag.Started && a.app.SessionList.Groups.Drag.Title != "":
			return carriedPillKey{active: true, kind: "group", title: a.app.SessionList.Groups.Drag.Title}
		case sd.Started && sd.Title != "":
			hint := ""
			hoverUngroup := false
			if sd.HoverGroupID != "" {
				if grp, _ := a.app.FindGroup(sd.HoverGroupID); grp != nil {
					hint = "→ " + grp.Name
				}
			} else if sd.HoverUngroup != "" {
				hoverUngroup = true
			}
			return carriedPillKey{active: true, kind: "session", title: sd.Title, targetHint: hint, hoverUngroup: hoverUngroup}
		default:
			return carriedPillKey{}
		}
	}, func(k carriedPillKey) {
		if !k.active {
			return
		}
		dragY := sessDragY
		ic := icons.MessageSquare
		switch k.kind {
		case "project":
			dragY = projDragY
			ic = icons.Folder
		case "group":
			dragY = grpDragY
			ic = icons.Layers
		}
		readPos := func() (float32, float32) {
			py := dragY.Get()
			px := a.app.SessionList.SessDrag().PointerX
			switch k.kind {
			case "project":
				px = a.app.SessionList.ProjDrag().PointerX
			case "group":
				px = a.app.SessionList.Groups.Drag.PointerX
			}
			ws := winSize.Get()
			x, y := px+12, py+12
			if ws.Width > 0 {
				x = min(max(float32(8), x), max(float32(8), ws.Width-240))
			}
			if ws.Height > 0 {
				y = min(max(float32(8), y), max(float32(8), ws.Height-40))
			}
			return x, y
		}
		ui.Overlay(func() {
			pill := ui.Row().Key("sidebar-carried-pill").Style(
				s.Position(s.Absolute),
				s.Left(func() s.Length {
					x, _ := readPos()
					return s.Px(x)
				}),
				s.Top(func() s.Length {
					_, y := readPos()
					return s.Px(y)
				}),
				s.MaxWidth(240), s.Padding(6, 10), s.Gap(8), s.Align(s.Center), s.BorderWidth(1),
				theme.StyleOf(r, func(cur theme.Palette) s.Attr {
					return s.Of(s.Radius(cur.RBtn), s.Background(cur.Float), s.BorderColor(cur.LineSoft))
				}),
			).IgnoreInput(true)
			pill.Style(theme.LivePopoverShadow())
			pill.Children(func() {
				ui.Icon(ic).Style(s.Width(14), s.Height(14), s.TextColor(accent), s.NoShrink(true))
				ui.Text(k.title).Style(s.FontSize(13), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
				if k.targetHint != "" {
					ui.Text(k.targetHint).Style(s.FontSize(11.5), s.FontWeight(theme.WeightMedium), s.TextColor(accent), s.SingleLine(true), s.NoShrink(true))
				} else if k.hoverUngroup {
					ui.Text(locales.SidebarGroupDragUngroupPill).Style(s.FontSize(11.5), s.FontWeight(theme.WeightMedium), s.TextColor(accent), s.SingleLine(true), s.NoShrink(true))
				}
			})
		})
	})
}
