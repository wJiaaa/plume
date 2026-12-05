// stage.go 实现 StageLayoutContributor：渲染稳定左右双窗格、紧凑顶栏与非焦点纯色压淡蒙层。
package splitview

import (
	"runtime"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	splitdomain "plume/internal/plugin/builtin/splitview"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	splitPaneHeaderHeight float32 = 36
	splitUnfocusedVeilMax float32 = 0.45
	splitHeaderDimOpacity float32 = 0.6
)

// IsStageActive 报告分屏插件当前是否接管主聊天舞台（含窄屏临时退化保活期，确保不重挂聚焦窗格）。
func (p *Plugin) IsStageActive() bool {
	return p.enabled.Load() && p.ctrl.Active()
}

// ActiveSessionID 返回当前激活窗格绑定的会话 ID。
func (p *Plugin) ActiveSessionID() string {
	if p.app == nil {
		return ""
	}
	return p.app.CurrentID
}

// VisibleSessionIDs 返回当前屏上实际可见的非空会话 ID（窄屏退化单屏时仅返回焦点会话）。
func (p *Plugin) VisibleSessionIDs() []string {
	if !p.enabled.Load() || p.app == nil {
		return nil
	}
	if !p.ctrl.Active() {
		if p.app.CurrentID == "" {
			return nil
		}
		return []string{p.app.CurrentID}
	}
	if !p.isSplitVisibleNow() {
		if p.app.CurrentID == "" {
			return nil
		}
		return []string{p.app.CurrentID}
	}
	return p.ctrl.VisibleSessionIDs(p.app.CurrentID)
}

func (p *Plugin) isSplitVisibleNow() bool {
	if !p.ctrl.Active() || p.app == nil {
		return false
	}
	winW := p.app.LastWinW
	if winW <= 0 {
		winW = splitdomain.CompactMaxWidth
	}
	stageW := p.recordedStageW()
	if stageW <= 0 {
		stageW = splitdomain.MinSplitStageWidth
	}
	return p.ctrl.ComputeLayout(p.app.CurrentID, winW, stageW).SplitRendered
}

// BuildStageBody 接管主聊天舞台布局：渲染稳定键控左右双屏、紧凑顶栏、1px 竖线 + 9px 拖拽热区与非焦点纯色压淡蒙层。
func (p *Plugin) BuildStageBody(
	c *ui.Context,
	pal theme.Palette,
	width, height float32,
	renderPane func(req stateplugins.PaneRenderReq),
) bool {
	if !p.enabled.Load() || !p.ctrl.Active() || p.app == nil || renderPane == nil {
		return false
	}
	p.setRecordedStageW(width)
	winW := p.windowWidth(c)
	if winW <= 0 {
		winW = width
	}
	lay := p.ctrl.ComputeLayout(p.app.CurrentID, winW, width)
	p.syncPanesFromController()

	m := p.messages(c)
	reduced := p.app.ReduceMotion(c)

	if !lay.SplitRendered {
		p.drag.reset()
		if len(lay.Panes) == 0 {
			return false
		}
		slot := lay.Panes[0]
		ui.Box(c.Key("split-stage")).Fill().Grow(1).MinWidth(0).Background(pal.Shell).Children(func() {
			ui.Row(c.Key("split-row")).Fill().AlignItems(ui.Stretch).Children(func() {
				p.buildSplitPane(c, pal, m, slot, height, false, reduced, renderPane)
			})
		})
		return true
	}

	ui.Box(c.Key("split-stage")).Fill().Grow(1).MinWidth(0).Background(pal.Shell).Children(func() {
		ui.Row(c.Key("split-row")).Fill().AlignItems(ui.Stretch).Children(func() {
			p.buildSplitPane(c, pal, m, lay.Panes[0], height, true, reduced, renderPane)
			ui.Box(c.Key("split-divider-line")).Width(splitdomain.DividerWidth).Shrink(0).FillHeight().Background(pal.LineFloat)
			p.buildSplitPane(c, pal, m, lay.Panes[1], height, true, reduced, renderPane)
		})
		p.buildDividerHitZone(c, pal, m, lay, width, reduced)
	})
	return true
}

func (p *Plugin) buildSplitPane(
	c *ui.Context,
	pal theme.Palette,
	m locales.Messages,
	slot splitdomain.PaneSlot,
	totalH float32,
	isSplit bool,
	reduced bool,
	renderPane func(req stateplugins.PaneRenderReq),
) {
	paneKey := "split-pane-" + slot.PaneID
	paneBox := ui.Column(c.Key(paneKey)).FillHeight().Background(pal.Shell).Clip()
	if isSplit && slot.Side == splitdomain.SideLeft {
		paneBox.Width(slot.Width).Shrink(0)
	} else {
		paneBox.Grow(1).MinWidth(0)
	}

	targetVeil := float32(0)
	if isSplit && !slot.Focused {
		targetVeil = 1
	}
	veilProgress := theme.AnimateToOrJump(paneBox, "split-veil-progress", targetVeil, ui.Animation{
		Duration: anim.PlumeDurationBase,
		Ease:     anim.EasePlumeOut,
	}, reduced)
	veilAlpha := theme.Lerp(0, splitUnfocusedVeilMax, veilProgress)

	paneID := sideToPaneID(slot.Side)
	slotID := slot.PaneID
	sessionID := slot.SessionID
	headerSlot := stateplugins.StageHeaderSlot{
		ShowClose: isSplit,
		CloseTip:  m.SplitClosePane(),
		OnClose: func(ctx *ui.Context) {
			p.CloseScreen(ctx, sessionID)
		},
	}

	paneBox.Children(func() {
		p.buildPaneHeader(c, pal, m, slot, isSplit)

		bodyH := max(float32(0), totalH-splitPaneHeaderHeight)
		bodyWrap := ui.Box(c.Key("split-body-" + slotID)).Grow(1).MinHeight(0).FillWidth()
		if isSplit && !slot.Focused {
			// 非焦点屏通过捕获阶段输入监听切换焦点（不靠被动 Focus 避免弹窗关闭误抢焦）。
			bodyWrap.ObserveInput(func(ev ui.InputEvent) {
				if ev.Kind == ui.InputPointerDown || ev.Kind == ui.InputKeyDown {
					p.FocusPane(nil, slotID)
				}
			})
			if bodyWrap.Pressed() {
				p.FocusPane(c, slotID)
			}
		}

		bodyWrap.Children(func() {
			renderPane(stateplugins.PaneRenderReq{
				PaneID:     paneID,
				SessionID:  sessionID,
				Focused:    slot.Focused,
				Split:      isSplit,
				IsChild:    false,
				Width:      slot.Width,
				Height:     bodyH,
				HeaderSlot: headerSlot,
			})

			// 非焦点纯色压淡蒙层：严禁模糊特效，不截断指针交互。
			if veilAlpha > 0.002 {
				ui.Box(c.Key("split-veil-" + slotID)).Absolute().Left(0).Top(0).Right(0).Bottom(0).
					Background(pal.Shell.Alpha(veilAlpha)).IgnoreInput(true).AccessHidden(true)
			}
		})
	})
}

func (p *Plugin) buildPaneHeader(
	c *ui.Context,
	pal theme.Palette,
	m locales.Messages,
	slot splitdomain.PaneSlot,
	isSplit bool,
) {
	title := p.resolveSessionTitle(slot.SessionID, m)
	slotID := slot.PaneID
	sessionID := slot.SessionID

	padRight := theme.Space10
	// Windows/Linux 面板收起时，右上角浮动面板开关位于卡片顶行右侧，需为最右分屏顶栏让位防遮挡关闭按钮。
	if runtime.GOOS != "darwin" && p.app != nil && !p.app.PanelOpen && (!isSplit || slot.Side == splitdomain.SideRight) {
		padRight = kit.PanelToggleRoom
	}
	header := ui.Row(c.Key("split-header-"+slotID)).Height(splitPaneHeaderHeight).Shrink(0).FillWidth().
		Padding(0, padRight, 0, theme.Space12).Gap(theme.Space6).AlignItems(ui.Center).
		BorderWidth(0, 0, 1, 0).BorderColor(pal.LineFloat)

	header.Children(func() {
		titleArea := ui.Row(c.Key("split-title-" + slotID)).Grow(1).MinWidth(0).FillHeight().
			AlignItems(ui.Center).Gap(theme.Space6)
		if isSplit && !slot.Focused {
			titleArea.Opacity(splitHeaderDimOpacity)
			titleArea.ObserveInput(func(ev ui.InputEvent) {
				if ev.Kind == ui.InputPointerDown || ev.Kind == ui.InputKeyDown {
					p.FocusPane(nil, slotID)
				}
			})
			if titleArea.Pressed() {
				p.FocusPane(c, slotID)
			}
		}
		titleArea.Children(func() {
			ui.Icon(c, icons.Folder).Size(14, 14).TextColor(pal.InkFaint).Shrink(0)
			ui.Text(c, title).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).
				TextColor(pal.Ink).SingleLine().Shrink(1).MinWidth(0)
		})

		if isSplit {
			kit.IconButton(c, pal, kit.IconButtonSpec{
				Key:        "split-close-" + slotID,
				Icon:       icons.Close,
				Label:      m.SplitClosePane(),
				Tooltip:    m.SplitClosePane(),
				Size:       24,
				IconSize:   13,
				Radius:     pal.RSM,
				ShrinkZero: true,
				OnClick: func() {
					p.CloseScreen(nil, sessionID)
				},
			})
		}
	})
}

func (p *Plugin) resolveSessionTitle(sessionID string, m locales.Messages) string {
	if sessionID == "" {
		return m.TrayNewSessionFallback()
	}
	if p.app != nil {
		if p.app.Bus.SessionTitleByID != nil {
			if t := p.app.Bus.SessionTitleByID(sessionID); t != "" {
				return t
			}
		}
		if s, ok := p.app.FindSession(sessionID); ok && s.Title != "" {
			return s.Title
		}
	}
	return m.TrayNewSessionFallback()
}
