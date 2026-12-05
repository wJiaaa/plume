// stage.go 实现 StageLayoutContributor 与 StageTopRowContributor：
// macOS 下将双屏标题栏与 20px 居中竖线渲染在窗口顶行，卡片内仅留正文与 1px 分割线（对齐 Electron Chat.tsx）。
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
	splitUnfocusedVeilMax float32 = 0.45
	splitHeaderDimOpacity float32 = 0.6
	splitTopDividerHeight float32 = 20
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
	winW := p.app.Overlays.LastWinW
	if winW <= 0 {
		winW = splitdomain.CompactMaxWidth
	}
	stageW := p.recordedStageW()
	if stageW <= 0 {
		stageW = splitdomain.MinSplitStageWidth
	}
	return p.ctrl.ComputeLayout(p.app.CurrentID, winW, stageW).SplitRendered
}

// IsSplitRendered 报告在给定窗口与舞台宽度下当前帧是否实际并排渲染双屏（未因窄窗退化）。
func (p *Plugin) IsSplitRendered(winW, stageW float32) bool {
	if !p.enabled.Load() || !p.ctrl.Active() || p.app == nil {
		return false
	}
	if winW <= 0 {
		winW = stageW
	}
	return p.ctrl.ComputeLayout(p.app.CurrentID, winW, stageW).SplitRendered
}

// BuildStageTopRow 在 macOS 窗口顶行绘制左右双屏标题栏与居中 20px 竖向分隔线；
// 窄屏退化单屏时返回 false，由宿主回落到标准单屏顶行（避免出现双层标题栏）。
func (p *Plugin) BuildStageTopRow(
	c *ui.Context,
	pal theme.Palette,
	width, stageH, leftPad, rightPad float32,
	renderTitle func(req stateplugins.StagePaneTopRowReq),
) bool {
	if !p.enabled.Load() || !p.ctrl.Active() || p.app == nil {
		return false
	}
	winW := p.windowWidth(c)
	if winW <= 0 {
		winW = width
	}
	lay := p.ctrl.ComputeLayout(p.app.CurrentID, winW, width)
	if !lay.SplitRendered || len(lay.Panes) < 2 {
		return false
	}
	m := p.messages(c)
	ui.Row(c.Key("split-top-row")).Grow(1).MinWidth(0).FillHeight().AlignItems(ui.Stretch).Children(func() {
		p.buildTopRowPane(c, pal, m, lay.Panes[0], stageH, leftPad, 10, renderTitle)
		ui.Box(c.Key("split-top-divider")).Width(splitdomain.DividerWidth).Shrink(0).FillHeight().Center().Children(func() {
			ui.Box(c).Width(splitdomain.DividerWidth).Height(splitTopDividerHeight).Background(pal.LineFloat)
		})
		p.buildTopRowPane(c, pal, m, lay.Panes[1], stageH, 10, rightPad, renderTitle)
	})
	return true
}

func (p *Plugin) buildTopRowPane(
	c *ui.Context,
	pal theme.Palette,
	m locales.Messages,
	slot splitdomain.PaneSlot,
	stageH, padLeft, padRight float32,
	renderTitle func(req stateplugins.StagePaneTopRowReq),
) {
	slotID := slot.PaneID
	sessionID := slot.SessionID
	row := ui.Row(c.Key("split-top-" + slotID)).FillHeight().AlignItems(ui.Stretch)
	if renderTitle == nil {
		row.AlignItems(ui.Center).Gap(theme.Space6).Padding(0, padRight, 0, padLeft).DragWindow()
	}
	if slot.Side == splitdomain.SideLeft {
		row.Width(slot.Width).Shrink(0)
	} else {
		row.Grow(1).MinWidth(0)
	}
	focusPane := func() {
		p.FocusPane(nil, slotID)
	}
	if !slot.Focused {
		row.Opacity(splitHeaderDimOpacity)
		row.ObserveInput(func(ev ui.InputEvent) {
			if ev.Kind == ui.InputPointerDown || ev.Kind == ui.InputKeyDown {
				focusPane()
			}
		})
	}
	req := stateplugins.StagePaneTopRowReq{
		PaneID:    sideToPaneID(slot.Side),
		SessionID: sessionID,
		Focused:   slot.Focused,
		Split:     true,
		Side:      slot.Side.String(),
		Width:     slot.Width,
		Height:    stageH,
		PadLeft:   padLeft,
		PadRight:  padRight,
		CloseTip:  m.SplitClosePane(),
		OnClose: func(ctx *ui.Context) {
			p.CloseScreen(ctx, sessionID)
		},
		OnFocus: focusPane,
	}
	row.Children(func() {
		if renderTitle != nil {
			renderTitle(req)
			return
		}
		p.buildFallbackTopTitle(c, pal, m, slot, req)
	})
}

func (p *Plugin) buildFallbackTopTitle(
	c *ui.Context,
	pal theme.Palette,
	m locales.Messages,
	slot splitdomain.PaneSlot,
	req stateplugins.StagePaneTopRowReq,
) {
	if slot.SessionID != "" {
		ui.Icon(c, icons.Folder).Size(15, 15).TextColor(pal.InkFaint).Shrink(0)
	}
	ui.Text(c, p.resolveSessionTitle(slot.SessionID, m)).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).
		TextColor(pal.Ink).SingleLine().Shrink(1).MinWidth(0)
	ui.Spacer(c).MinWidth(4)
	kit.IconButton(c, pal, kit.IconButtonSpec{
		Key:        "split-close-" + slot.PaneID,
		Icon:       icons.Close,
		Label:      req.CloseTip,
		Tooltip:    req.CloseTip,
		Size:       28,
		IconSize:   13,
		Radius:     pal.RBtn,
		ShrinkZero: true,
		OnClick: func() {
			if req.OnClose != nil {
				req.OnClose(nil)
			}
		},
	})
}

// BuildStageBody 接管主聊天舞台布局：渲染稳定键控左右双屏、1px 竖线 + 9px 拖拽热区与非焦点纯色压淡蒙层。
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

	inCardHeaderH := float32(0)
	if runtime.GOOS != "darwin" {
		inCardHeaderH = kit.MainToolbarHeight
	}

	paneBox.Children(func() {
		bodyH := max(float32(0), totalH-inCardHeaderH)
		bodyWrap := ui.Box(c.Key("split-body-" + slotID)).Grow(1).MinHeight(0).FillWidth()
		if isSplit && !slot.Focused {
			// 非焦点屏通过捕获阶段输入监听切换焦点（不靠被动 Focus 避免弹窗关闭误抢焦）。
			bodyWrap.ObserveInput(func(ev ui.InputEvent) {
				if ev.Kind == ui.InputPointerDown || ev.Kind == ui.InputKeyDown {
					p.FocusPane(nil, slotID)
				}
			})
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
				OnFocus: func() {
					p.FocusPane(nil, slotID)
				},
			})

			// 非焦点纯色压淡蒙层：macOS 覆满整个卡片身子（含该屏独立面板），Windows/Linux 覆在卡片首行标题栏下方。
			if veilAlpha > 0.002 {
				ui.Box(c.Key("split-veil-" + slotID)).Absolute().Left(0).Top(inCardHeaderH).Right(0).Bottom(0).
					Background(pal.Shell.Alpha(veilAlpha)).IgnoreInput(true).AccessHidden(true)
			}
		})
	})
}

func (p *Plugin) resolveSessionTitle(sessionID string, m locales.Messages) string {
	if sessionID == "" {
		return m.TrayNewSessionFallback()
	}
	if p.app != nil {
		if p.shellHost.SessionTitleByID != nil {
			if t := p.shellHost.SessionTitleByID(sessionID); t != "" {
				return t
			}
		}
		if s, ok := p.app.FindSession(sessionID); ok && s.Title != "" {
			return s.Title
		}
	}
	return m.TrayNewSessionFallback()
}
