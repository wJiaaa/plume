// app_actions.go 负责续跑、重试、行内编辑、撤回确认、会话分叉与消息引用的壳层薄委托入口。
package shell

import (
	"fmt"
	"math"
	"runtime"
	"strings"

	"github.com/egoist/mygo/ui"

	chattranscript "plume/internal/app/chat/transcript"
	deskoverlays "plume/internal/app/desktop/overlays"
	panelframe "plume/internal/app/panel/frame"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/shell/turnhost/sessionops"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/llm"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// continueCurrent 接着当前会话中断或失败的回复继续生成，不新增用户气泡。
func (a *app) continueCurrent() {
	a.continueSession(a.CurrentID)
}

// continueSession 接着指定会话中断或失败的回复继续生成（供主窗、分屏与独立会话窗复用）。
func (a *app) continueSession(sessionID string) {
	sessionops.ContinueSession(&a.App, sessionID, a.startTurn)
}

// retryLastTurn 从当前会话最近一条用户消息重新发出。
func (a *app) retryLastTurn() {
	a.retryLastTurnFor(a.CurrentID)
}

// retryLastTurnFor 从指定会话最近一条用户消息重新发出。
func (a *app) retryLastTurnFor(sessionID string) {
	sessionops.RetryLastTurnFor(&a.App, sessionID, a.truncateAndRunTurn)
}

// beginInlineEdit 让用户消息在气泡原地切换成内嵌编辑框（自动按消息归属定位目标会话）。
func (a *app) beginInlineEdit(c *ui.Context, msg *state.ChatMessage) {
	a.beginInlineEditFor(c, "", msg)
}

// beginInlineEditFor 让指定会话的目标用户消息在气泡原地切换成内嵌编辑框。
func (a *app) beginInlineEditFor(c *ui.Context, sessionID string, msg *state.ChatMessage) {
	sessionops.BeginInlineEditFor(&a.App, c, sessionID, msg)
}

func (a *app) cancelInlineEdit(msg *state.ChatMessage) {
	sessionops.CancelInlineEdit(msg)
}

func (a *app) submitInlineEdit(msg *state.ChatMessage) {
	a.submitInlineEditFor("", msg)
}

func (a *app) submitInlineEditFor(sessionID string, msg *state.ChatMessage) {
	sessionops.SubmitInlineEditFor(&a.App, sessionID, msg, turnhost.RequestEditResendWithFilesFor, a.truncateAndRunTurn)
}

// requestRevertMessage 撤回指定用户消息：含文件变更时弹出双按钮预演确认框，否则最后一条直撤、更早弹确认框。
func (a *app) requestRevertMessage(c *ui.Context, msg *state.ChatMessage, isLastUser bool) {
	a.requestRevertMessageFor(c, "", msg, isLastUser)
}

// requestRevertMessageFor 按显式目标会话撤回用户消息。
func (a *app) requestRevertMessageFor(c *ui.Context, sessionID string, msg *state.ChatMessage, isLastUser bool) {
	turnhost.RequestRevertWithFilesFor(&a.App, c, sessionID, msg, isLastUser, a.requestRevertMessageSimpleFor)
}

func (a *app) requestRevertMessageSimple(c *ui.Context, msg *state.ChatMessage, isLastUser bool) {
	a.requestRevertMessageSimpleFor(c, "", msg, isLastUser)
}

func (a *app) requestRevertMessageSimpleFor(c *ui.Context, sessionID string, msg *state.ChatMessage, isLastUser bool) {
	sessionops.RequestRevertMessageSimpleFor(&a.App, c, sessionID, msg, isLastUser, a.confirmRevertMessage)
}

func (a *app) openRevertConfirm(msg *state.ChatMessage) {
	a.openRevertConfirmFor("", msg)
}

func (a *app) openRevertConfirmFor(sessionID string, msg *state.ChatMessage) {
	sessionops.OpenRevertConfirmFor(&a.App, sessionID, msg)
}

func (a *app) confirmRevertMessage(c *ui.Context) {
	sessionops.ConfirmRevertMessage(&a.App, c)
}

func (a *app) truncateAndRunTurn(view *state.SessionView, fromSeq int, text string, images []llm.Content, model state.ComposerModel, fileRefs ...llm.FileAttachment) {
	sessionops.TruncateAndRunTurn(&a.App, view, fromSeq, text, images, model, a.startTurn, fileRefs...)
}

// forkAtMessage 从指定消息分叉出一个新会话并切换过去（自动按消息归属定位目标会话）。
func (a *app) forkAtMessage(msg *state.ChatMessage) {
	a.forkAtMessageFor("", msg)
}

// forkAtMessageFor 从指定会话的目标消息分叉出一个新会话并切换过去。
func (a *app) forkAtMessageFor(sessionID string, msg *state.ChatMessage) {
	sessionops.ForkAtMessageFor(&a.App, sessionID, msg, a.openSession)
}

// addQuote 追加一条对话引用签（支持多引用，来自划词引用或整条消息引用）。
func (a *app) addQuote(c *ui.Context, rawText, from string) {
	text := strings.TrimSpace(rawText)
	if text == "" {
		return
	}
	if r := []rune(text); len(r) > 600 {
		text = string(r[:600]) + "…"
	}
	if from != "user" {
		from = "assistant"
	}
	a.NextQuoteID++
	a.Quotes = append(a.Quotes, state.DraftQuote{
		Id:   fmt.Sprintf("q-%d", a.NextQuoteID),
		Text: text,
		From: from,
	})
	if c != nil {
		a.InputHandle.Focus(c)
	}
}

func (a *app) removeQuote(id string) {
	if a.QuotePreviewID == id {
		a.QuotePreviewID = ""
	}
	next := a.Quotes[:0]
	for _, q := range a.Quotes {
		if q.Id != id {
			next = append(next, q)
		}
	}
	a.Quotes = next
}

// quoteMessage 把一条消息摘要引用到输入框上方。
func (a *app) quoteMessage(c *ui.Context, msg *state.ChatMessage) {
	if msg == nil {
		return
	}
	from := "assistant"
	if msg.Mine {
		from = "user"
	}
	a.addQuote(c, msg.SpokenText(), from)
}

// activeAc 返回当前激活主舞台窗格的自动补全状态（单屏用 a.Ac，分屏用激活窗格 Composer.Ac）。
func (a *app) activeAc() *state.ComposerAutocompleteState {
	if a.Panes.IsSplit() {
		if ap := a.Panes.Active(); ap != nil {
			return &ap.Composer.Ac
		}
	}
	return &a.Ac
}

func (a *app) sendMessage(rawText string, atts []state.PendingAttachment, quote string) {
	var qs []state.DraftQuote
	if q := strings.TrimSpace(quote); q != "" {
		qs = []state.DraftQuote{{Text: q}}
	}
	a.sendMessageWithQuotes(rawText, atts, qs)
}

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
	if actualPanelW < 0.5 && !a.PanelOpen {
		actualPanelW = 0
	}
	return max(float32(1), frameInnerW-actualSideW-actualPanelW)
}

func (a *app) stageColumnSigSlot(stageActive bool) float32 {
	base := a.ChatMaxWidth()
	if !stageActive && !a.Panes.IsSplit() {
		return base
	}
	var mode float32
	if stageActive {
		mode += 10000
	}
	if a.Panes.IsSplit() {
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
	a.buildChatTitleControlFor(c, p, req.SessionID, keySuffix, &cp.TitleMenuHandle)
	ui.Spacer(c).MinWidth(4)
	if req.SessionID != "" {
		if req.Focused && cp.StageW > 0 {
			a.EnvCard.SyncStageWidth(cp.StageW)
		}
		deskoverlays.BuildEnvironmentToggleFor(&a.App, c, p, req.SessionID, "split-"+keySuffix+"-", req.Focused)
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
		panelframe.BuildPanePanelToggle(&a.App, c, p, req.SessionID, "split-"+keySuffix+"-", req.Focused, req.OnFocus)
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
				panelframe.BuildPanePanelHeader(&a.App, c, p, req.SessionID, keyPrefix, req.Focused, compact, false, fadeBg, req.OnFocus)
				panelframe.BuildPanePanelToggle(&a.App, c, p, req.SessionID, keyPrefix, req.Focused, req.OnFocus)
			})
		case g.Shown && g.Arrangement == panelframe.ArrangeSingle:
			ui.Row(c.Key(keyPrefix+"top-single")).Grow(1).MinWidth(0).FillHeight().
				AlignItems(ui.Center).Gap(4).Padding(0, req.PadRight, 0, req.PadLeft).DragWindow().Children(func() {
				panelframe.BuildPanePanelHeader(&a.App, c, p, req.SessionID, keyPrefix, req.Focused, compact, false, fadeBg, req.OnFocus)
				if req.Split && req.OnClose != nil {
					kit.IconButton(c, p, kit.IconButtonSpec{
						Key: "split-close-" + req.PaneID, Icon: icons.Close,
						Label: req.CloseTip, Tooltip: req.CloseTip, Size: 28, IconSize: 13, Radius: p.RBtn, ShrinkZero: true,
						OnClick: func() { req.OnClose(c) },
					})
				}
				panelframe.BuildPanePanelToggle(&a.App, c, p, req.SessionID, keyPrefix, req.Focused, req.OnFocus)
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
		if req.SessionID != "" && a.Views[req.SessionID] == nil && a.Store != nil {
			a.showSession(req.SessionID)
		}
		prevRender, prevStageW := a.RenderPane, a.ChatSplit.StageW
		a.RenderPane = cp
		defer func() {
			a.RenderPane, a.ChatSplit.StageW = prevRender, prevStageW
		}()

		if !req.Split {
			if req.Width > 0 {
				a.ChatSplit.StageW = req.Width
			}
			chattranscript.BuildChatPaneFor(&a.App, c, p, cp)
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
				chattranscript.BuildChatPaneFor(&a.App, c, p, cp)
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
					chattranscript.BuildChatPaneFor(&a.App, c, p, cp)
				})
			})
		}

		ui.Box(c.Key(keyPrefix + "pane-host")).Fill().Children(func() {
			switch {
			case !g.Shown:
				renderChat(req.Width)
			case g.Arrangement == panelframe.ArrangeSingle:
				panelframe.BuildPanePanelBody(&a.App, c, p, req.SessionID, keyPrefix, req.Focused, g, compact, inCardHeader, req.OnFocus)
			case g.Arrangement == panelframe.ArrangeRow:
				ui.Row(c.Key(keyPrefix + "pane-row")).Fill().AlignItems(ui.Stretch).Children(func() {
					ui.Box(c.Key(keyPrefix + "chat-slot")).Width(g.ChatWidth).Shrink(0).FillHeight().Children(func() {
						renderChat(g.ChatWidth)
					})
					panelframe.BuildPanePanelBody(&a.App, c, p, req.SessionID, keyPrefix, req.Focused, g, compact, inCardHeader, req.OnFocus)
				})
				panelframe.BuildPanePanelResizer(&a.App, c, req.SessionID, keyPrefix, g, req.Width, req.Height, req.Focused, req.OnFocus)
			default:
				ui.Column(c.Key(keyPrefix + "pane-col")).Fill().Children(func() {
					ui.Box(c.Key(keyPrefix + "chat-slot")).Grow(1).MinHeight(0).FillWidth().Children(func() {
						renderChat(req.Width)
					})
					panelframe.BuildPanePanelBody(&a.App, c, p, req.SessionID, keyPrefix, req.Focused, g, compact, true, req.OnFocus)
				})
				panelframe.BuildPanePanelResizer(&a.App, c, req.SessionID, keyPrefix, g, req.Width, req.Height, req.Focused, req.OnFocus)
			}
		})
	}
}
