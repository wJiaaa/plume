// stage_view.go 负责主窗口对话舞台宽度计算、多窗格分屏顶栏/内容渲染器及壳层外部引擎运行器。
package shell

import (
	"context"
	"math"
	"runtime"

	"github.com/egoist/mygo/ui"

	chattranscript "plume/internal/app/chat/transcript"
	deskoverlays "plume/internal/app/desktop/overlays"
	"plume/internal/app/shell/turnctl"
	"plume/internal/app/state/anim"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent"
	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const splitProgressSnapEps float32 = 0.002

// snapSplitProgress 钳制弹簧滑行进度并吸附极小尾帧，消除回弹亚像素抖动导致的尾帧重排。
func snapSplitProgress(raw float32, open bool) (progress float32, moving bool) {
	progress = min(float32(1), max(float32(0), raw))
	if open {
		if progress >= 1-splitProgressSnapEps {
			return 1, false
		}
		return progress, true
	}
	if progress <= splitProgressSnapEps {
		return 0, false
	}
	return progress, true
}

func (a *app) resolvePanelSlideLayout(root ui.Element, panelTarget, maxTarget float32, wantPanelMax, baseStacked bool, slideAnim ui.Animation, reduced bool) panelSlideLayout {
	panelProgress, _ := snapSplitProgress(anim.AnimateToOrJump(root, "panel-open", panelTarget, slideAnim, reduced), a.Panels.PanelOpen)
	// 窄窗在全屏态点击收起面板时直接归零全屏进度，保持在底部向下收起而不泄漏到顶栏。
	maxReduced := reduced || (!a.Panels.PanelOpen && baseStacked)
	maxProgress, maxMoving := snapSplitProgress(anim.AnimateToOrJump(root, "panel-maximized", maxTarget, slideAnim, maxReduced), wantPanelMax)
	fullyMaximized := wantPanelMax && maxProgress >= 1 && panelProgress >= 1
	return panelSlideLayout{
		open:           a.Panels.PanelOpen,
		wantMax:        wantPanelMax,
		panelProgress:  panelProgress,
		maxProgress:    maxProgress,
		maxMoving:      maxMoving,
		fullyMaximized: fullyMaximized,
		singleStacked:  baseStacked && !fullyMaximized,
	}
}

func (a *app) computeStageWidth(winW, curSidebarW, curPanelW, leftInset float32) float32 {
	if winW <= 0 {
		return 1
	}
	actualSideW := curSidebarW
	if actualSideW < 0.5 {
		actualSideW = 0
	}
	frameInnerW := max(float32(0), winW-actualSideW-leftInset-kit.CardInset-2)
	actualPanelW := curPanelW
	if actualPanelW < 0.5 && !a.Panels.PanelOpen {
		actualPanelW = 0
	}
	return max(float32(1), frameInnerW-actualPanelW)
}

// panelSlideLayout 收敛右侧面板在开关滑行与全屏展开/折叠过渡期间的统一几何态，
// 避免主卡片、macOS 顶行与窄窗堆叠各自维护彼此失步的布尔条件。
type panelSlideLayout struct {
	open           bool
	wantMax        bool
	panelProgress  float32
	maxProgress    float32
	maxMoving      bool
	fullyMaximized bool
	singleStacked  bool
}

type panelHorizontalGeometry struct {
	regularInnerW  float32
	fullInnerW     float32
	targetInnerW   float32
	curPanelW      float32
	basePanelW     float32
	chatRemainingW float32
}

func (s panelSlideLayout) horizontalGeometry(frameInnerW, curSidebarW, panelW float32) panelHorizontalGeometry {
	if s.singleStacked {
		return panelHorizontalGeometry{}
	}
	regularInnerW := max(float32(0), panelW-1)
	fullInnerW := regularInnerW
	if frameInnerW > 0 {
		fullInnerW = max(regularInnerW, frameInnerW-curSidebarW)
	}
	targetInnerW := kit.LerpFloat32(regularInnerW, fullInnerW, s.maxProgress)
	if s.maxProgress > 0 && s.maxProgress < 1 {
		targetInnerW = float32(math.Round(float64(targetInnerW)))
	}
	curPanelW := kit.SplitShellWidth(targetInnerW, s.panelProgress)
	basePanelW := kit.SplitShellWidth(regularInnerW, s.panelProgress)
	chatRemainingW := max(float32(0), fullInnerW-curPanelW)
	return panelHorizontalGeometry{
		regularInnerW:  regularInnerW,
		fullInnerW:     fullInnerW,
		targetInnerW:   targetInnerW,
		curPanelW:      curPanelW,
		basePanelW:     basePanelW,
		chatRemainingW: chatRemainingW,
	}
}

// buildStageBodySlot 为主聊天舞台包一层稳定键控槽位：横排面板全屏展开/折叠途中冻结舞台宽度并叠加同底色遮罩，
// 避免主对话流和双分屏在覆盖动画期间被挤窄折行或中途塌缩为单屏。
func (a *app) buildStageBodySlot(c *ui.Context, p theme.Palette, baseStageW float32, freeze bool, maxProgress float32, content func()) {
	clip := ui.Row(c.Key("main-stage-clip")).Grow(1).MinWidth(0).FillHeight().AlignItems(ui.Stretch)
	if freeze {
		clip.Clip().IgnoreInput(true)
	}
	clip.Children(func() {
		inner := ui.Row(c.Key("main-stage-inner")).FillHeight().AlignItems(ui.Stretch)
		if freeze && baseStageW > 0 {
			inner.Width(baseStageW).Shrink(0)
			scrim := p.Shell.Alpha(min(float32(1), maxProgress))
			inner.DrawOver(func(painter *ui.Painter, r ui.Rect) {
				painter.Fill(r, scrim, 0)
			})
		} else {
			inner.Grow(1).MinWidth(0)
		}
		inner.Children(content)
	})
}

// buildStageTopSlot 为 macOS 顶行对话标题区包一层稳定键控槽位：全屏展开/折叠途中保持定宽裁剪并柔和淡隐，避免标题控件挤压重叠。
func (a *app) buildStageTopSlot(c *ui.Context, p theme.Palette, baseTopW float32, freeze bool, maxProgress float32, content func()) {
	clip := ui.Row(c.Key("stage-top-clip")).Grow(1).MinWidth(0).FillHeight().AlignItems(ui.Stretch)
	if freeze || maxProgress > 0 {
		clip.Clip().IgnoreInput(true)
	}
	clip.Children(func() {
		inner := ui.Row(c.Key("stage-top-inner")).FillHeight().AlignItems(ui.Stretch)
		if freeze && baseTopW > 0 {
			inner.Width(baseTopW).Shrink(0)
		} else {
			inner.Grow(1).MinWidth(0)
		}
		if !c.Vibrancy() && maxProgress > 0 {
			scrim := p.WindowOuterColor(false).Alpha(min(float32(1), maxProgress))
			inner.DrawOver(func(painter *ui.Painter, r ui.Rect) {
				painter.Fill(r, scrim, 0)
			})
		}
		inner.Children(content)
	})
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
	if req.Height > 0 {
		cp.StageH = req.Height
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
		prevRender, prevStageW, prevStageH := a.Overlays.RenderPane, a.ChatSplit.StageW, a.ChatSplit.StageH
		a.Overlays.RenderPane = cp
		defer func() {
			a.Overlays.RenderPane, a.ChatSplit.StageW, a.ChatSplit.StageH = prevRender, prevStageW, prevStageH
		}()

		if req.Width > 0 {
			cp.StageW = req.Width
			a.ChatSplit.StageW = req.Width
		}
		if req.Height > 0 {
			cp.StageH = req.Height
			a.ChatSplit.StageH = req.Height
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

type pluginEngineBackend interface {
	ResolveEngineProvider(providerID, managedBy string) (string, string, bool)
	BindTurnToolContext(turnID string, tc *agent.ToolContext)
	UnbindTurnToolContext(turnID string)
	RunEngineTurn(ctx context.Context, pluginID string, in pluginruntime.EngineTurnInput, onEvent func(pluginruntime.EngineTurnEvent)) (pluginruntime.EngineTurnOutput, error)
	SteerEngineTurn(ctx context.Context, pluginID string, in pluginruntime.EngineTurnSteerInput) (bool, string, error)
	CancelEngineTurn(pluginID, turnID, sessionID, reason string) error
	BindTurnMCPBridge(sessionID, turnID string, isTopLevel, readOnly bool, tc *agent.ToolContext) (pluginruntime.EngineMCPServer, bool, error)
	UnbindTurnMCPBridge(sessionID, turnID string)
	ClearPluginSessionStore(ctx context.Context, sessionID string) error
}

var (
	_ pluginEngineBackend           = (*pluginruntime.Runtime)(nil)
	_ turnctl.EngineRunner          = (*pluginEngineRunner)(nil)
	_ turnctl.EngineMCPBridge       = (*pluginEngineRunner)(nil)
	_ turnctl.EngineActionRunner    = (*pluginEngineRunner)(nil)
	_ turnctl.EngineSessionResetter = (*pluginEngineRunner)(nil)
)

type pluginEngineRunner struct{ rt pluginEngineBackend }

func newPluginEngineRunner(rt *pluginruntime.Runtime) turnctl.EngineRunner {
	if rt == nil {
		return nil
	}
	return &pluginEngineRunner{rt: rt}
}
func (r *pluginEngineRunner) ResolveEngine(p, m string) (string, string, bool) {
	return r.rt.ResolveEngineProvider(p, m)
}
func (r *pluginEngineRunner) BindTurnToolContext(id string, tc *agent.ToolContext) {
	r.rt.BindTurnToolContext(id, tc)
}
func (r *pluginEngineRunner) UnbindTurnToolContext(id string) { r.rt.UnbindTurnToolContext(id) }
func (r *pluginEngineRunner) RunEngineTurn(ctx context.Context, pid string, req turnctl.EngineTurnRequest, onEv func(turnctl.EngineTurnEvent)) (turnctl.EngineTurnResult, error) {
	atts := make([]pluginruntime.EngineMediaRef, len(req.Attachments))
	for i, a := range req.Attachments {
		atts[i] = pluginruntime.EngineMediaRef(a)
	}
	mcps := make([]pluginruntime.EngineMCPServer, len(req.MCPServers))
	for i, s := range req.MCPServers {
		mcps[i] = pluginruntime.EngineMCPServer(s)
	}
	var emit func(pluginruntime.EngineTurnEvent)
	if onEv != nil {
		emit = func(ev pluginruntime.EngineTurnEvent) {
			onEv(turnctl.EngineTurnEvent{
				TurnID: ev.TurnID, SessionID: ev.SessionID, Kind: ev.Kind, Text: ev.Text,
				ToolCallID: ev.ToolCallID, ToolName: ev.ToolName, ToolInput: ev.ToolInput, ToolOutput: ev.ToolOutput,
				DiffPath: ev.DiffPath, DiffOld: ev.DiffOld, DiffNew: ev.DiffNew, IsError: ev.IsError,
				Attempt: ev.Attempt, MaxAttempts: ev.MaxAttempts, RetryAfterMs: ev.RetryAfterMs,
				UsedTokens: ev.UsedTokens, WindowTokens: ev.WindowTokens,
			})
		}
	}
	res, err := r.rt.RunEngineTurn(ctx, pid, pluginruntime.EngineTurnInput{
		TurnID: req.TurnID, SessionID: req.SessionID, EngineID: req.EngineID, ModelID: req.ModelID,
		Text: req.Text, DisplayText: req.DisplayText, CWD: req.CWD, ExtraRoots: req.ExtraRoots, PermissionMode: req.PermissionMode,
		ThinkingEffort: req.ThinkingEffort, ReadOnly: req.ReadOnly, Continue: req.Continue,
		Action: req.Action, ResetSession: req.ResetSession, KeepTurns: req.KeepTurns, SourceSessionID: req.SourceSessionID, Attachments: atts,
		SystemPromptAppend: req.SystemPromptAppend, Briefing: req.Briefing, MCPServers: mcps,
	}, emit)
	return turnctl.EngineTurnResult(res), err
}
func (r *pluginEngineRunner) RunEngineActionTurn(ctx context.Context, pid string, req turnctl.EngineTurnRequest, action string, resetSession bool, onEv func(turnctl.EngineTurnEvent)) (turnctl.EngineTurnResult, error) {
	req.Action, req.ResetSession = action, resetSession
	return r.RunEngineTurn(ctx, pid, req, onEv)
}
func (r *pluginEngineRunner) ClearPluginSessionStore(ctx context.Context, sessionID string) error {
	return r.rt.ClearPluginSessionStore(ctx, sessionID)
}
func (r *pluginEngineRunner) SteerEngineTurn(ctx context.Context, pid string, req turnctl.EngineTurnSteerRequest) (bool, string, error) {
	return r.rt.SteerEngineTurn(ctx, pid, pluginruntime.EngineTurnSteerInput(req))
}
func (r *pluginEngineRunner) CancelEngineTurn(pid, tid, sid, reason string) error {
	return r.rt.CancelEngineTurn(pid, tid, sid, reason)
}
func (r *pluginEngineRunner) BindTurnMCPBridge(sid, tid string, top, ro bool, tc *agent.ToolContext) (turnctl.EngineMCPServer, bool, error) {
	srv, ok, err := r.rt.BindTurnMCPBridge(sid, tid, top, ro, tc)
	return turnctl.EngineMCPServer(srv), ok, err
}
func (r *pluginEngineRunner) UnbindTurnMCPBridge(sid, tid string) {
	r.rt.UnbindTurnMCPBridge(sid, tid)
}
