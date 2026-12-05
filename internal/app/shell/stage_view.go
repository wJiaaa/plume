// stage_view.go 负责主窗口对话舞台宽度计算与多窗格分屏顶栏/内容渲染器。
package shell

import (
	"math"
	"runtime"

	"github.com/egoist/mygo/ui"

	chattranscript "plume/internal/app/chat/transcript"
	deskoverlays "plume/internal/app/desktop/overlays"
	panelframe "plume/internal/app/panel/frame"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *app) computeStageWidth(winW, curSidebarW, curPanelW float32) float32 {
	if winW <= 0 {
		return 1
	}
	frameInnerW := max(float32(0), winW-kit.RailWidth-kit.CardInset-2)
	if a.PluginSurfaces != nil && a.PluginSurfaces.HasSurfaces() {
		frameInnerW = max(float32(0), frameInnerW-pluginSurfaceDockWidth)
	}
	actualSideW := curSidebarW
	if actualSideW < 0.5 {
		actualSideW = 0
	}
	actualPanelW := curPanelW
	if actualPanelW < 0.5 && !a.Panels.PanelOpen {
		actualPanelW = 0
	}
	return max(float32(1), frameInnerW-actualSideW-actualPanelW)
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
func (a *app) buildStagePaneTitleControls(c *ui.Context, p theme.Palette, req stateplugins.StagePaneTopRowReq, showPanelToggle bool) {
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
	if showPanelToggle {
		panelframe.BuildPanePanelToggle(&a.App, &a.panels.frame, c, p, req.SessionID, "split-"+keySuffix+"-", req.Focused, req.OnFocus)
	}
}

func (a *app) makeStageTitleRenderer(c *ui.Context, p theme.Palette, compact bool) func(stateplugins.StagePaneTopRowReq) {
	return func(req stateplugins.StagePaneTopRowReq) {
		g := panelframe.ComputePanePanelGeometry(&a.App, req.SessionID, req.Width, req.Height, compact)
		keyPrefix := "split-" + req.PaneID + "-"
		fadeBg := p.WindowOuterColor(c.Vibrancy())
		switch {
		case g.Shown && g.Arrangement == panelframe.ArrangeRow:
			ui.Row(c.Key(keyPrefix+"top-chat")).Width(g.ChatWidth).Shrink(0).FillHeight().
				AlignItems(ui.Center).Gap(6).Padding(0, 10, 0, req.PadLeft).DragWindow().Children(func() {
				a.buildStagePaneTitleControls(c, p, req, false)
			})
			ui.Box(c.Key(keyPrefix + "top-panel-div")).Width(1).Shrink(0).FillHeight().Center().Children(func() {
				ui.Box(c).Width(1).Height(20).Background(p.LineFloat)
			})
			ui.Row(c.Key(keyPrefix+"top-panel")).Grow(1).MinWidth(0).FillHeight().
				AlignItems(ui.Center).Gap(4).Padding(0, req.PadRight, 0, 10).DragWindow().Children(func() {
				panelframe.BuildPanePanelHeader(&a.App, &a.panels.frame, c, p, req.SessionID, keyPrefix, req.Focused, compact, false, fadeBg, req.OnFocus)
				panelframe.BuildPanePanelToggle(&a.App, &a.panels.frame, c, p, req.SessionID, keyPrefix, req.Focused, req.OnFocus)
			})
		case g.Shown && g.Arrangement == panelframe.ArrangeSingle:
			ui.Row(c.Key(keyPrefix+"top-single")).Grow(1).MinWidth(0).FillHeight().
				AlignItems(ui.Center).Gap(4).Padding(0, req.PadRight, 0, req.PadLeft).DragWindow().Children(func() {
				panelframe.BuildPanePanelHeader(&a.App, &a.panels.frame, c, p, req.SessionID, keyPrefix, req.Focused, compact, false, fadeBg, req.OnFocus)
				if req.Split && req.OnClose != nil {
					kit.IconButton(c, p, kit.IconButtonSpec{
						Key: "split-close-" + req.PaneID, Icon: icons.Close,
						Label: req.CloseTip, Tooltip: req.CloseTip, Size: 28, IconSize: 13, Radius: p.RBtn, ShrinkZero: true,
						OnClick: func() { req.OnClose(c) },
					})
				}
				panelframe.BuildPanePanelToggle(&a.App, &a.panels.frame, c, p, req.SessionID, keyPrefix, req.Focused, req.OnFocus)
			})
		default:
			ui.Row(c.Key(keyPrefix+"top-full")).Grow(1).MinWidth(0).FillHeight().
				AlignItems(ui.Center).Gap(6).Padding(0, req.PadRight, 0, req.PadLeft).DragWindow().Children(func() {
				a.buildStagePaneTitleControls(c, p, req, !g.Shown)
			})
		}
	}
}

func (a *app) makeStagePaneRenderer(c *ui.Context, p theme.Palette, compact bool) func(stateplugins.PaneRenderReq) {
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

		if !req.Split {
			if req.Width > 0 {
				a.ChatSplit.StageW = req.Width
			}
			chattranscript.BuildChatPaneFor(&a.App, &a.chat.transcript, c, p, cp)
			return
		}

		g := panelframe.ComputePanePanelGeometry(&a.App, req.SessionID, req.Width, req.Height, compact)
		keyPrefix := "split-" + cp.ID + "-"
		inCardHeader := runtime.GOOS != "darwin"
		renderChat := func(chatW float32) {
			if chatW > 0 {
				cp.StageW = chatW
				a.ChatSplit.StageW = chatW
			}
			if !inCardHeader {
				chattranscript.BuildChatPaneFor(&a.App, &a.chat.transcript, c, p, cp)
				return
			}
			ui.Column(c.Key(keyPrefix + "card-col")).Fill().Children(func() {
				topRow := ui.Row(c.Key(keyPrefix+"card-top")).Height(kit.MainToolbarHeight).Shrink(0).FillWidth().
					AlignItems(ui.Center).Gap(6).Padding(0, 8, 0, 10).
					BorderWidth(0, 0, 1, 0).BorderColor(p.LineFloat)
				if !req.Focused {
					topRow.Opacity(0.6)
				}
				topRow.Children(func() {
					a.buildStagePaneTitleControls(c, p, stateplugins.StagePaneTopRowReq{
						PaneID: cp.ID, SessionID: req.SessionID, Focused: req.Focused, Split: true,
						Width: chatW, Height: req.Height, CloseTip: req.HeaderSlot.CloseTip,
						OnClose: req.HeaderSlot.OnClose, OnFocus: req.OnFocus,
					}, !g.Shown)
				})
				ui.Box(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
					chattranscript.BuildChatPaneFor(&a.App, &a.chat.transcript, c, p, cp)
				})
			})
		}

		ui.Box(c.Key(keyPrefix + "pane-host")).Fill().Children(func() {
			switch {
			case !g.Shown:
				renderChat(req.Width)
			case g.Arrangement == panelframe.ArrangeSingle:
				panelframe.BuildPanePanelBody(&a.App, &a.panels.frame, c, p, req.SessionID, keyPrefix, req.Focused, g, compact, inCardHeader, req.OnFocus)
			case g.Arrangement == panelframe.ArrangeRow:
				ui.Row(c.Key(keyPrefix + "pane-row")).Fill().AlignItems(ui.Stretch).Children(func() {
					ui.Box(c.Key(keyPrefix + "chat-slot")).Width(g.ChatWidth).Shrink(0).FillHeight().Children(func() {
						renderChat(g.ChatWidth)
					})
					panelframe.BuildPanePanelBody(&a.App, &a.panels.frame, c, p, req.SessionID, keyPrefix, req.Focused, g, compact, inCardHeader, req.OnFocus)
				})
				panelframe.BuildPanePanelResizer(&a.App, &a.panels.frame, c, req.SessionID, keyPrefix, g, req.Width, req.Height, req.Focused, req.OnFocus)
			default:
				ui.Column(c.Key(keyPrefix + "pane-col")).Fill().Children(func() {
					ui.Box(c.Key(keyPrefix + "chat-slot")).Grow(1).MinHeight(0).FillWidth().Children(func() {
						renderChat(req.Width)
					})
					panelframe.BuildPanePanelBody(&a.App, &a.panels.frame, c, p, req.SessionID, keyPrefix, req.Focused, g, compact, true, req.OnFocus)
				})
				panelframe.BuildPanePanelResizer(&a.App, &a.panels.frame, c, req.SessionID, keyPrefix, g, req.Width, req.Height, req.Focused, req.OnFocus)
			}
		})
	}
}
