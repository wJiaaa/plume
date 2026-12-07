// stage_view.go 负责主窗口对话舞台宽度计算与多窗格分屏顶栏/内容渲染器。
package shell

import (
	"math"
	"runtime"

	"github.com/egoist/mygo/ui"

	chattranscript "plume/internal/app/chat/transcript"
	deskoverlays "plume/internal/app/desktop/overlays"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *app) computeStageWidth(winW, curSidebarW, curPanelW, leftInset float32) float32 {
	if winW <= 0 {
		return 1
	}
	actualSideW := curSidebarW
	if actualSideW < 0.5 {
		actualSideW = 0
	}
	frameInnerW := max(float32(0), winW-actualSideW-leftInset-kit.CardInset-2)
	if a.PluginSurfaces != nil && a.PluginSurfaces.HasSurfaces() {
		frameInnerW = max(float32(0), frameInnerW-pluginSurfaceDockWidth)
	}
	actualPanelW := curPanelW
	if actualPanelW < 0.5 && !a.Panels.PanelOpen {
		actualPanelW = 0
	}
	return max(float32(1), frameInnerW-actualPanelW)
}

func (a *app) stageColumnSigSlot(stageActive bool) float32 {
	base := a.ChatMaxWidth()
	if !stageActive && !a.Composer.Panes.IsSplit() {
		return base
	}
	var mode float32
	if stageActive {
		mode += 10000
	}
	if a.Composer.Panes.IsSplit() {
		mode += 20000
	}
	share := a.ChatSplit.Share
	if share <= 0 {
		share = 0.5
	}
	return base + mode + float32(math.Round(float64(share)*1000))
}

func (a *app) resolveStagePane(req stateplugins.PaneRenderReq) *pane.ChatPane {
	m := a.EnsurePanes()
	id := req.PaneID
	if id == "" || id == "left" {
		id = pane.PrimaryID
	} else if id == "right" {
		id = pane.SecondaryID
	}
	cp := m.PaneByID(id)
	if cp == nil {
		cp = pane.NewChatPane(id, pane.ModeFull)
		if id == pane.SecondaryID {
			m.Secondary = cp
		}
	}
	cp.Mode = pane.ModeFull
	if req.IsChild {
		cp.Mode = pane.ModeChild
	}
	cp.SessionID = req.SessionID
	if req.Width > 0 {
		cp.StageW = req.Width
	}
	return cp
}

// buildStagePaneTitleControls 为分屏顶栏渲染完整会话控件：标题 + 「更多」菜单 + 环境卡片开关 + 关闭分屏按钮。
func (a *app) buildStagePaneTitleControls(c *ui.Context, p theme.Palette, req stateplugins.StagePaneTopRowReq) {
	cp := a.resolveStagePane(stateplugins.PaneRenderReq{PaneID: req.PaneID, SessionID: req.SessionID})
	keySuffix := req.PaneID
	if keySuffix == "" {
		keySuffix = req.Side
	}
	a.sessions.BuildChatTitleControlForPane(c, p, req.SessionID, cp)
	ui.Spacer(c).MinWidth(4)
	if req.SessionID != "" {
		if req.Focused && cp.StageW > 0 {
			a.Overlays.EnvCard.SyncStageWidth(cp.StageW)
		}
		deskoverlays.BuildEnvironmentToggleFor(&a.App, &a.desktop.overlays, c, p, req.SessionID, "split-"+keySuffix+"-", req.Focused)
	}
	if req.Split && req.OnClose != nil {
		kit.IconButton(c, p, kit.IconButtonSpec{
			Key:        "split-close-" + keySuffix,
			Icon:       icons.Close,
			Label:      req.CloseTip,
			Tooltip:    req.CloseTip,
			Size:       28,
			IconSize:   13,
			Radius:     p.RBtn,
			ShrinkZero: true,
			OnClick: func() {
				req.OnClose(c)
			},
		})
	}
}

func (a *app) makeStageTitleRenderer(c *ui.Context, p theme.Palette) func(stateplugins.StagePaneTopRowReq) {
	return func(req stateplugins.StagePaneTopRowReq) {
		keyPrefix := "split-" + req.PaneID + "-"
		ui.Row(c.Key(keyPrefix+"top-full")).Grow(1).MinWidth(0).FillHeight().
			AlignItems(ui.Center).Gap(6).Padding(0, req.PadRight, 0, req.PadLeft).DragWindow().Children(func() {
			a.buildStagePaneTitleControls(c, p, req)
		})
	}
}

func (a *app) makeStagePaneRenderer(c *ui.Context, p theme.Palette, rightPad float32) func(stateplugins.PaneRenderReq) {
	return func(req stateplugins.PaneRenderReq) {
		cp := a.resolveStagePane(req)
		if req.SessionID != "" && a.Views[req.SessionID] == nil && a.RT != nil && a.RT.Store != nil {
			a.sessions.ShowSession(req.SessionID)
		}
		prevRender, prevStageW := a.Overlays.RenderPane, a.ChatSplit.StageW
		a.Overlays.RenderPane = cp
		defer func() {
			a.Overlays.RenderPane, a.ChatSplit.StageW = prevRender, prevStageW
		}()

		if req.Width > 0 {
			cp.StageW = req.Width
			a.ChatSplit.StageW = req.Width
		}
		if !req.Split || runtime.GOOS == "darwin" {
			chattranscript.BuildChatPaneFor(&a.App, &a.chat.transcript, c, p, cp)
			return
		}

		keyPrefix := "split-" + cp.ID + "-"
		padRight := float32(8)
		if cp.ID == pane.SecondaryID && rightPad > padRight {
			padRight = rightPad
		}
		ui.Column(c.Key(keyPrefix + "card-col")).Fill().Children(func() {
			topRow := ui.Row(c.Key(keyPrefix+"card-top")).Height(kit.MainToolbarHeight).Shrink(0).FillWidth().
				AlignItems(ui.Center).Gap(6).Padding(0, padRight, 0, 10).
				BorderWidth(0, 0, 1, 0).BorderColor(p.LineFloat)
			if !req.Focused {
				topRow.Opacity(0.6)
			}
			topRow.Children(func() {
				a.buildStagePaneTitleControls(c, p, stateplugins.StagePaneTopRowReq{
					PaneID: cp.ID, SessionID: req.SessionID, Focused: req.Focused, Split: true,
					Width: req.Width, Height: req.Height, CloseTip: req.HeaderSlot.CloseTip,
					OnClose: req.HeaderSlot.OnClose, OnFocus: req.OnFocus,
				})
			})
			ui.Box(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
				chattranscript.BuildChatPaneFor(&a.App, &a.chat.transcript, c, p, cp)
			})
		})
	}
}
