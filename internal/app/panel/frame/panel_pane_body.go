// panel_pane_body.go 渲染双会话分屏窗格内的独立面板内容容器与横/纵排拖拽调宽调高热区。
package frame

import (
	"math"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// buildPanePanelBody 渲染单个分屏窗格内的独立面板内容（终端/文件树/Git/插件面板/开始页），绝不与另一屏冲突或重挂。
func (a *view) buildPanePanelBody(
	c *ui.Context,
	p theme.Palette,
	sid, keyPrefix string,
	focused bool,
	g PanePanelGeometry,
	compact bool,
	inCardHeader bool,
	onFocus func(),
) {
	if !g.Shown {
		return
	}
	if focused {
		a.pruneDisabledPluginTabs(c)
	}
	snap := a.snapshotSessionPanel(sid)
	tab := activeTabInSnap(snap)
	st := a.ensureSessionPanelState(sid)
	ensureFocus := func() {
		if (!focused || a.CurrentID != sid) && onFocus != nil {
			onFocus()
		}
	}

	shell := ui.Column(c.Key(keyPrefix + "panel-shell")).Background(p.Shell).Clip().Bind(&st.PanelHandle)
	if focused {
		shell.Bind(&a.Panels.PanelHandle)
	}
	switch g.Arrangement {
	case ArrangeSingle:
		shell.Fill()
	case ArrangeColumn:
		shell.Height(g.PanelHeight).Shrink(0).FillWidth().BorderWidth(1, 0, 0, 0).BorderColor(p.LineFloat)
	default:
		shell.Width(g.PanelWidth).Shrink(0).FillHeight().BorderWidth(0, 0, 0, 1).BorderColor(p.LineFloat)
	}
	st.PanelRect = shell.Bounds()
	if focused {
		a.Panels.PanelRect = st.PanelRect
	}

	showInlineHeader := g.Arrangement == ArrangeColumn || inCardHeader
	shell.Children(func() {
		if showInlineHeader {
			ui.Row(c.Key(keyPrefix+"panel-inline-header")).Height(kit.MainToolbarHeight).Shrink(0).FillWidth().
				AlignItems(ui.Center).Gap(4).Padding(0, 8, 0, 10).
				BorderWidth(0, 0, 1, 0).BorderColor(p.LineFloat).Children(func() {
				a.buildPanePanelHeader(c, p, sid, keyPrefix, focused, compact, g.Arrangement == ArrangeColumn, p.Shell, onFocus)
			})
		}
		if tab == nil || tab.Kind == state.PanelStart {
			a.buildPanelStartPaneScoped(c, tab, sid, keyPrefix, p, func(kind state.PanelTabKind) {
				ensureFocus()
				a.launchPanelKind(c, kind)
			})
			return
		}
		a.buildSinglePanelTabContent(c, tab, p, 0)
	})
}

// buildPanePanelResizer 渲染分屏窗格内对话与面板之间的拖拽调宽/调高热区（严格遵守 MyGo v0.10.0 !held 与 PressCanceled 双路径清态）。
func (a *view) buildPanePanelResizer(c *ui.Context, sid, keyPrefix string, g PanePanelGeometry, paneW, paneH float32, focused bool, onFocus func()) {
	if !g.Shown || g.Arrangement == ArrangeSingle {
		return
	}
	st := a.ensureSessionPanelState(sid)
	m := locales.In(c.Locale())
	if g.Arrangement == ArrangeRow {
		hit := ui.Box(c.Key(keyPrefix + "panel-row-resizer")).Absolute().
			Left(max(float32(0), g.ChatWidth-4)).Top(0).Bottom(0).Width(paneSplitterHit).
			ZIndex(20).Cursor(ui.CursorResizeColumn).Role(ui.RoleSplitter).Label(m.PanelResizeLabel())
		dx, _, held := hit.Dragged()
		switch {
		case hit.PressCanceled():
			st.RowDragActive, st.RowDragDeltaX = false, 0
		case hit.DoubleClicked():
			st.RowDragActive, st.RowDragDeltaX = false, 0
			st.Width = paneW * paneDefaultShare
			if focused {
				a.Prefs.PanelWidth = state.NormalizePanelWidth(st.Width)
				a.syncPanelPersistence()
			}
		case held:
			if !st.RowDragActive {
				if (!focused || a.CurrentID != sid) && onFocus != nil {
					onFocus()
				}
				st.RowDragActive = true
				st.RowDragStartW = g.PanelWidth
				st.RowDragDeltaX = 0
			}
			st.RowDragDeltaX += dx
			if math.Abs(float64(st.RowDragDeltaX)) > 1 {
				maxW := max(kit.PanelMinWidth, paneW-kit.ContentMinWidth)
				st.Width = min(maxW, max(kit.PanelMinWidth, st.RowDragStartW-st.RowDragDeltaX))
				if focused {
					a.Prefs.PanelWidth = state.NormalizePanelWidth(st.Width)
				}
			}
		default:
			if st.RowDragActive {
				st.RowDragActive, st.RowDragDeltaX = false, 0
				if focused {
					a.syncPanelPersistence()
				}
			}
		}
		return
	}

	// ArrangeColumn: 水平分割线拖拽调整上下高度比例。
	hit := ui.Box(c.Key(keyPrefix + "panel-col-resizer")).Absolute().
		Left(0).Right(0).Top(max(float32(0), g.ChatHeight-4)).Height(paneSplitterHit).
		ZIndex(20).Cursor(ui.CursorResizeRow).Role(ui.RoleSplitter).Label(m.PanelResizeLabel())
	_, dy, held := hit.Dragged()
	switch {
	case hit.PressCanceled():
		st.VertDragActive, st.VertDragDeltaY = false, 0
	case hit.DoubleClicked():
		st.VertDragActive, st.VertDragDeltaY = false, 0
		st.VerticalShare = 0.5
	case held:
		if !st.VertDragActive {
			if (!focused || a.CurrentID != sid) && onFocus != nil {
				onFocus()
			}
			st.VertDragActive = true
			st.VertDragStartH = g.PanelHeight
			st.VertDragDeltaY = 0
		}
		st.VertDragDeltaY += dy
		if math.Abs(float64(st.VertDragDeltaY)) > 1 && paneH > 0 {
			maxH := max(paneStackedPanelMin, paneH-paneStackedChatMin)
			nextH := min(maxH, max(paneStackedPanelMin, st.VertDragStartH-st.VertDragDeltaY))
			st.VerticalShare = min(paneMaxShare, max(paneMinShare, nextH/paneH))
		}
	default:
		if st.VertDragActive {
			st.VertDragActive, st.VertDragDeltaY = false, 0
		}
	}
}
