// card.go 实现 plume.preview 的 ChatCardContributor：
// 流式参数生成期显示无脚本静态草稿、预检诊断卡、已发布交互卡（静帧→点击激活、移入右侧面板停对话流、
// 应用失焦停帧、0.14s 拖宽防抖重排、旋钮栏与复制整页）。
package preview

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/web/preview"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// MatchToolCard 声明接管对话流内 preview 工具调用卡片渲染。
func (p *Plugin) MatchToolCard(req stateplugins.ToolCardReq) bool {
	return p.enabled.Load() && req.ToolName == domain.ToolName
}

// MatchDeliveryRow 本插件不覆盖投递行。
func (*Plugin) MatchDeliveryRow(_ stateplugins.DeliveryRowReq) bool { return false }

// BuildDeliveryRow 无操作。
func (*Plugin) BuildDeliveryRow(_ *ui.Context, _ theme.Palette, _ locales.Messages, _ stateplugins.DeliveryRowReq) {
}

// BuildToolCard 根据流式草稿 / 离屏预检 / 已发布交互卡片三种阶段渲染对应原生卡片。
func (p *Plugin) BuildToolCard(c *ui.Context, pal theme.Palette, m locales.Messages, req stateplugins.ToolCardReq) {
	if c == nil || !p.enabled.Load() {
		return
	}
	p.RefreshSessionStatesOnMain()
	cardKey := fmt.Sprintf("preview-card-%s-%s", req.PaneID, req.CallID)

	// 1. 流式参数生成期：展示无脚本静态草稿，绝不执行任何脚本或拉起 WebView。
	if req.Pending && !req.Done {
		p.buildStreamingDraftCard(c, pal, m, cardKey, req)
		return
	}

	var details domain.CardDetails
	_ = json.Unmarshal(req.Details, &details)
	if details.Check {
		p.buildCheckDiagnosticCard(c, pal, m, cardKey, details, req)
		return
	}
	snap, ok := p.store.Get(details.SnapshotID)
	if !ok {
		p.buildFallbackSummaryCard(c, pal, m, cardKey, details.Title, req.Summary, req.IsError)
		return
	}
	p.buildPublishedCard(c, pal, m, cardKey, snap, req)
}

func (p *Plugin) buildStreamingDraftCard(c *ui.Context, pal theme.Palette, m locales.Messages, cardKey string, req stateplugins.ToolCardReq) {
	raw := strings.TrimSpace(req.Partial)
	if raw == "" {
		raw = strings.TrimSpace(string(req.Input))
	}
	title := extractPartialStringField(raw, "title")
	if title == "" {
		title = m.PreviewWebPanelTitle()
	}
	htmlFrag := extractPartialStringField(raw, "html")
	if htmlFrag == "" {
		htmlFrag = raw
	}
	safeText := domain.StripScriptsForDraft(htmlFrag, 320)

	ui.Column(c.Key(cardKey+"-draft")).FillWidth().Padding(theme.Space12).Gap(theme.Space8).
		Radius(pal.RCard).Background(pal.Card).Border(1, pal.LineSoft).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			ui.Icon(c, icons.LayoutGrid).Size(14, 14).TextColor(pal.Accent).Shrink(0)
			ui.Text(c, title).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(pal.Ink).Grow(1).MinWidth(0)
			display.Badge(c, pal, display.BadgeSpec{Key: cardKey + "-draft-badge", Text: m.PreviewWebDraftBadge(), Tone: display.BadgeInfo, Dot: true})
		})
		if safeText != "" {
			ui.Text(c, safeText).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(pal.InkMuted)
		}
	})
}

func (p *Plugin) buildCheckDiagnosticCard(c *ui.Context, pal theme.Palette, m locales.Messages, cardKey string, details domain.CardDetails, req stateplugins.ToolCardReq) {
	tone := display.BadgeSuccess
	badgeText := m.PreviewWebCheckPassed()
	if !details.CheckedOK || req.IsError {
		tone = display.BadgeDanger
		badgeText = m.PreviewWebCheckFailed()
	}
	ui.Column(c.Key(cardKey+"-check")).FillWidth().Padding(theme.Space10, theme.Space12).Gap(theme.Space6).
		Radius(pal.RCard).Background(pal.Card).Border(1, pal.LineSoft).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			ui.Icon(c, icons.LayoutGrid).Size(14, 14).TextColor(pal.InkMuted).Shrink(0)
			title := strings.TrimSpace(details.Title)
			if title == "" {
				title = details.SnapshotID
			}
			ui.Text(c, title).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(pal.Ink).Grow(1).MinWidth(0)
			display.Badge(c, pal, display.BadgeSpec{Key: cardKey + "-chk-badge", Text: badgeText, Tone: tone, Dot: true})
		})
		for i, errMsg := range append(append([]string(nil), details.Exceptions...), details.ConsoleErrors...) {
			if i >= 4 {
				break
			}
			ui.Text(c, "• "+errMsg).FontSize(theme.FontCaption).TextColor(pal.Danger)
		}
	})
}

func (p *Plugin) buildPublishedCard(c *ui.Context, pal theme.Palette, m locales.Messages, cardKey string, snap domain.Snapshot, req stateplugins.ToolCardReq) {
	sid := strings.TrimSpace(req.SessionID)
	if sid == "" {
		sid = strings.TrimSpace(snap.SessionID)
	}
	if sid == "" && p.app != nil {
		sid = p.app.ActiveSessionID()
	}
	sessionSnaps := p.store.ListForSession(sid)
	snapIDs := make([]string, 0, len(sessionSnaps)+1)
	seenSelf := false
	for _, s := range sessionSnaps {
		snapIDs = append(snapIDs, s.ID)
		if s.ID == snap.ID {
			seenSelf = true
		}
	}
	if !seenSelf {
		snapIDs = append(snapIDs, snap.ID)
	}
	popout, windowID, reqFactory := resolveChatWebViewTarget(p.app, req)
	factoryChanged := p.hostMgr.SyncChatFactory(sid, popout, windowID, reqFactory, snapIDs)

	blurred := p.hostMgr.IsAppBlurred()
	rt := p.hostMgr.cardSnapshot(snap.ID)
	movedToPanel := rt.movedToPanel
	activeInChat := rt.activeInChat
	chatWV := rt.chatWV
	posterBmp := rt.posterBmp
	tweakOpen := rt.tweakOpen
	lastErr := rt.lastErr

	// 应用失焦时暂停实时 WebView 渲染并保留静帧缓存；跨主窗/独立会话窗切换时按目标窗工厂重建。
	if blurred && chatWV != nil && !chatWV.IsDestroyed() {
		p.hostMgr.DeactivateChatToPoster(snap.ID, true)
		chatWV = nil
	} else if !blurred && activeInChat && !movedToPanel && (factoryChanged || chatWV == nil || chatWV.IsDestroyed()) {
		p.hostMgr.ActivateInChatForSession(sid, snap.ID)
		chatWV = p.hostMgr.cardSnapshot(snap.ID).chatWV
	}

	// 仅对活跃的实时 WebView 执行 0.14s 拖宽防抖重排；外层卡片与非活 WebView 状态始终贴合对话列宽，杜绝滞后与横向溢出。
	liveChatWV := activeInChat && !blurred && !movedToPanel && chatWV != nil && !chatWV.IsDestroyed() && chatWV.WebView() != nil
	var (
		effW       float32
		debouncing bool
	)
	if liveChatWV {
		effW, debouncing = p.hostMgr.ResolveDebouncedWidth(snap.ID, false, req.Width, c.Now())
		if debouncing {
			c.AnimationFrame()
		}
	} else {
		p.hostMgr.CommitWidth(snap.ID, false, req.Width)
	}

	cardH := float32(max(snap.Height, 320))
	if cardH > 640 {
		cardH = 640
	}
	hasTweaks := snap.Tweak != nil && len(snap.Tweak.Groups) > 0

	col := ui.Column(c.Key(cardKey)).FillWidth().Radius(pal.RCard).Background(pal.Card).Border(1, pal.LineSoft).Clip()
	col.Children(func() {
		// 卡片顶栏：标题 + 参数旋钮开关 + 移入右侧面板 + 复制整页 + 刷新。
		ui.Row(c.Key(cardKey+"-hdr")).FillWidth().Height(36).Padding(0, theme.Space10).Gap(theme.Space6).
			AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(pal.LineSoft).Children(func() {
			ui.Icon(c, icons.LayoutGrid).Size(14, 14).TextColor(pal.Accent).Shrink(0)
			ui.Text(c, snap.Title).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).
				TextColor(pal.Ink).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
			if hasTweaks {
				action.Button(c, pal, action.ButtonSpec{
					Key: cardKey + "-tweak-btn", Label: m.PreviewWebTweakToggle(),
					Icon: icons.Sliders, Tone: action.ToneGhost, Size: action.SizeXS,
					OnClick: func() {
						p.hostMgr.setTweakOpen(snap.ID, !tweakOpen)
						c.Invalidate()
					},
				})
			}
			action.IconButton(c, pal, action.IconSpec{
				Key: cardKey + "-copy-png", Icon: icons.Copy,
				Label: m.PreviewWebCopyFullPage(), Tooltip: m.PreviewWebCopyFullPage(),
				Size: theme.HeightSM, IconSize: 13, ShrinkZero: true,
				OnClick: func() { p.copyFullPageAsync(snap.ID, m) },
			})
			action.IconButton(c, pal, action.IconSpec{
				Key: cardKey + "-move-panel", Icon: icons.SquareArrowOutUpRight,
				Label: m.PreviewWebMoveToPanel(), Tooltip: m.PreviewWebMoveToPanel(),
				Size: theme.HeightSM, IconSize: 13, ShrinkZero: true,
				OnClick: func() { p.openInRightPanel(c, snap) },
			})
		})

		// 卡片主体：移入右侧面板态 / 实时激活 WebView / 静帧点击激活态。
		p.buildCardStage(c, pal, m, cardKey, sid, snap, cardH, effW, debouncing, movedToPanel, blurred, activeInChat, chatWV, posterBmp)

		if lastErr != "" {
			ui.Row(c.Key(cardKey+"-err")).FillWidth().Padding(theme.Space6, theme.Space10).
				Background(pal.Danger.Alpha(0.10)).Children(func() {
				ui.Text(c, lastErr).FontSize(theme.FontCaption).TextColor(pal.Danger)
			})
		}
		if hasTweaks && tweakOpen && !movedToPanel {
			p.buildTweakBar(c, pal, m, cardKey, snap)
		}
	})
}

func (p *Plugin) buildCardStage(
	c *ui.Context,
	pal theme.Palette,
	m locales.Messages,
	cardKey string,
	sessionID string,
	snap domain.Snapshot,
	cardH, effW float32,
	debouncing, movedToPanel, blurred, activeInChat bool,
	chatWV wvHandle,
	posterBmp *ui.Bitmap,
) {
	if movedToPanel {
		ui.Row(c.Key(cardKey + "-moved")).FillWidth().Padding(theme.Space16).Gap(theme.Space10).
			AlignItems(ui.Center).Background(pal.Sidebar).Children(func() {
			ui.Icon(c, icons.Columns).Size(16, 16).TextColor(pal.Accent).Shrink(0)
			ui.Text(c, m.PreviewWebMovedToPanelNotice()).FontSize(theme.FontCaption).TextColor(pal.InkMuted).Grow(1).MinWidth(0)
			action.Button(c, pal, action.ButtonSpec{
				Key: cardKey + "-return", Label: m.PreviewWebReturnToChat(),
				Tone: action.ToneOutline, Size: action.SizeXS,
				OnClick: func() {
					p.hostMgr.ReturnFromPanel(snap.ID)
					c.Invalidate()
				},
			})
		})
		return
	}

	if activeInChat && !blurred && chatWV != nil && !chatWV.IsDestroyed() {
		if nativeWV := chatWV.WebView(); nativeWV != nil {
			hostBox := ui.Column(c.Key(cardKey + "-wv-wrap")).FillWidth().Height(cardH).Clip()
			hostBox.ObserveInput(func(ev ui.InputEvent) {
				if isRealGestureEvent(ev) {
					p.hostMgr.MarkUserGesture(snap.ID)
				}
			})
			if hostBox.PressedInside() || hostBox.Pressed() || hostBox.Clicked() {
				p.hostMgr.MarkUserGesture(snap.ID)
			}
			hostBox.Children(func() {
				wvEl := ui.WebView(c.Key(cardKey+"-wv"), nativeWV).Height(cardH)
				if effW > 0 && debouncing {
					wvEl.Width(effW)
				} else {
					wvEl.FillWidth()
				}
				if wvEl.PressedInside() || wvEl.Pressed() || wvEl.Clicked() {
					p.hostMgr.MarkUserGesture(snap.ID)
				}
			})
			return
		}
	}

	// 未激活、窗口失焦或无原生 WebView：以绝对铺底静帧 Bitmap + 居中悬浮激活胶囊呈现，防止横向挤出按钮。
	stageH := min(cardH, 300)
	stage := ui.ButtonBase(c.Key(cardKey + "-poster")).FillWidth().Height(stageH).
		Background(pal.Sidebar).Center().Clip().Cursor(ui.CursorPointer).Label(m.PreviewWebClickToActivate())
	pal.Hover(stage)
	stage.Children(func() {
		if posterBmp != nil {
			ui.Image(c, posterBmp).Absolute().Fill().Fit(ui.Contain).ZIndex(-1).IgnoreInput(true)
		}
		ui.Column(c).ZIndex(1).AlignItems(ui.Center).Gap(theme.Space6).Padding(theme.Space12, theme.Space16).
			Radius(pal.RBtn).Background(pal.Card.Alpha(0.92)).Border(1, pal.LineSoft).Children(func() {
			label := m.PreviewWebClickToActivate()
			if blurred && activeInChat {
				label = m.PreviewWebPausedBlur()
			} else if !mygo.WebViewAvailable() {
				label = m.PreviewWebUnavailable()
			}
			ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
				ui.Icon(c, icons.Play).Size(13, 13).TextColor(pal.Accent).Shrink(0)
				ui.Text(c, label).FontSize(theme.FontCaption).FontWeight(theme.WeightMedium).TextColor(pal.Ink)
			})
		})
	})
	stage.OnClick(func() {
		// 静帧激活仅拉起 WebView，绝不授予用户手势；真正交互点击由活 WebView 的 wvEl.PressedInside() 触发。
		p.hostMgr.ActivateInChatForSession(sessionID, snap.ID)
		c.Invalidate()
	})
}

func isRealGestureEvent(ev ui.InputEvent) bool {
	switch ev.Kind {
	case ui.InputPointerDown, ui.InputKeyDown:
		return true
	case ui.InputPointerUp:
		return !ev.Canceled
	default:
		return false
	}
}

func (p *Plugin) buildFallbackSummaryCard(c *ui.Context, pal theme.Palette, m locales.Messages, cardKey, title, summary string, isErr bool) {
	if strings.TrimSpace(title) == "" {
		title = m.PreviewWebPanelTitle()
	}
	col := pal.InkMuted
	if isErr {
		col = pal.Danger
	}
	ui.Column(c.Key(cardKey+"-fb")).FillWidth().Padding(theme.Space10, theme.Space12).Gap(theme.Space4).
		Radius(pal.RCard).Background(pal.Card).Border(1, pal.LineSoft).Children(func() {
		ui.Text(c, title).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(pal.Ink)
		if summary != "" {
			ui.Text(c, summary).FontSize(theme.FontCaption).TextColor(col)
		}
	})
}

func extractPartialStringField(raw, field string) string {
	needle := `"` + field + `"`
	idx := strings.Index(raw, needle)
	if idx < 0 {
		return ""
	}
	rest := raw[idx+len(needle):]
	colon := strings.IndexByte(rest, ':')
	if colon < 0 {
		return ""
	}
	rest = strings.TrimSpace(rest[colon+1:])
	if len(rest) == 0 || rest[0] != '"' {
		return ""
	}
	rest = rest[1:]
	var b strings.Builder
	escaped := false
	for i := 0; i < len(rest); i++ {
		ch := rest[i]
		if escaped {
			switch ch {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			default:
				b.WriteByte(ch)
			}
			escaped = false
			continue
		}
		if ch == '\\' {
			escaped = true
			continue
		}
		if ch == '"' {
			break
		}
		b.WriteByte(ch)
	}
	return b.String()
}
