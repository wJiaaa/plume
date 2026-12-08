// card.go 实现 plume.preview 的 ChatCardContributor：
// 流式参数生成期显示无脚本静态草稿、预检诊断卡、已发布交互卡（静帧→点击激活、移入右侧面板停对话流、
// 应用失焦停帧、0.14s 拖宽防抖重排、旋钮栏与复制整页）。
package preview

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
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
func (*Plugin) BuildDeliveryRow(_ theme.Palette, _ locales.Messages, _ stateplugins.DeliveryRowReq) {
}

// BuildToolCard 根据流式草稿 / 离屏预检 / 已发布交互卡片三种阶段渲染对应原生卡片。
func (p *Plugin) BuildToolCard(pal theme.Palette, m locales.Messages, req stateplugins.ToolCardReq) {
	if !p.enabled.Load() {
		return
	}
	p.ensureSignals()
	p.RefreshSessionStatesOnMain()
	cardKey := fmt.Sprintf("preview-card-%s-%s", req.PaneID, req.CallID)

	// 1. 流式参数生成期：展示无脚本静态草稿，绝不执行任何脚本或拉起 WebView。
	if req.Pending && !req.Done {
		p.buildStreamingDraftCard(pal, m, cardKey, req)
		return
	}

	var details domain.CardDetails
	_ = json.Unmarshal(req.Details, &details)
	if details.Check {
		p.buildCheckDiagnosticCard(pal, m, cardKey, details, req)
		return
	}
	snap, ok := p.store.Get(details.SnapshotID)
	if !ok {
		p.buildFallbackSummaryCard(pal, m, cardKey, details.Title, req.Summary, req.IsError)
		return
	}
	p.buildPublishedCard(pal, m, cardKey, snap, req)
}

func (p *Plugin) buildStreamingDraftCard(pal theme.Palette, m locales.Messages, cardKey string, req stateplugins.ToolCardReq) {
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

	ui.Column().Key(cardKey+"-draft").Style(
		s.Width(s.Fill), s.Padding(theme.Space12), s.Gap(theme.Space8),
		s.Radius(pal.RCard), s.Background(pal.Card), s.BorderWidth(1), s.BorderColor(pal.LineSoft),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
			ui.Icon(icons.LayoutGrid).Style(s.Width(14), s.Height(14), s.TextColor(pal.Accent), s.NoShrink(true))
			ui.Text(title).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(pal.Ink), s.Grow(1), s.MinWidth(0))
			display.Badge(pal, display.BadgeSpec{Key: cardKey + "-draft-badge", Text: m.PreviewWebDraftBadge(), Tone: display.BadgeInfo, Dot: true})
		})
		if safeText != "" {
			ui.Text(safeText).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(pal.InkMuted))
		}
	})
}

func (p *Plugin) buildCheckDiagnosticCard(pal theme.Palette, m locales.Messages, cardKey string, details domain.CardDetails, req stateplugins.ToolCardReq) {
	tone := display.BadgeSuccess
	badgeText := m.PreviewWebCheckPassed()
	if !details.CheckedOK || req.IsError {
		tone = display.BadgeDanger
		badgeText = m.PreviewWebCheckFailed()
	}
	ui.Column().Key(cardKey+"-check").Style(
		s.Width(s.Fill), s.Padding(theme.Space10, theme.Space12), s.Gap(theme.Space6),
		s.Radius(pal.RCard), s.Background(pal.Card), s.BorderWidth(1), s.BorderColor(pal.LineSoft),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
			ui.Icon(icons.LayoutGrid).Style(s.Width(14), s.Height(14), s.TextColor(pal.InkMuted), s.NoShrink(true))
			title := strings.TrimSpace(details.Title)
			if title == "" {
				title = details.SnapshotID
			}
			ui.Text(title).Style(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(pal.Ink), s.Grow(1), s.MinWidth(0))
			display.Badge(pal, display.BadgeSpec{Key: cardKey + "-chk-badge", Text: badgeText, Tone: tone, Dot: true})
		})
		for i, errMsg := range append(append([]string(nil), details.Exceptions...), details.ConsoleErrors...) {
			if i >= 4 {
				break
			}
			ui.Text("• "+errMsg).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.Danger))
		}
	})
}

func (p *Plugin) buildPublishedCard(pal theme.Palette, m locales.Messages, cardKey string, initialSnap domain.Snapshot, req stateplugins.ToolCardReq) {
	sid := strings.TrimSpace(req.SessionID)
	if sid == "" {
		sid = strings.TrimSpace(initialSnap.SessionID)
	}
	if sid == "" && p.app != nil {
		sid = p.app.ActiveSessionID()
	}
	sessionSnaps := p.store.ListForSession(sid)
	snapIDs := make([]string, 0, len(sessionSnaps)+1)
	seenSelf := false
	for _, sn := range sessionSnaps {
		snapIDs = append(snapIDs, sn.ID)
		if sn.ID == initialSnap.ID {
			seenSelf = true
		}
	}
	if !seenSelf {
		snapIDs = append(snapIDs, initialSnap.ID)
	}
	popout, windowID, reqFactory := resolveChatWebViewTarget(p.app, req)
	pendingFactoryRebuild := p.hostMgr.SyncChatFactory(sid, popout, windowID, reqFactory, snapIDs)

	notifVer := ui.NewSignal(p.uiNotif.Version())
	ui.OnCleanup(p.uiNotif.Watch(ui.Current(), func() { notifVer.Set(p.uiNotif.Version()) }))

	ui.DynamicOn(func() [2]uint64 {
		return [2]uint64{p.uiRev.Get(), notifVer.Get()}
	}, func([2]uint64) {
		p.inBuild = true
		defer func() { p.inBuild = false }()

		snap := initialSnap
		if latest, ok := p.store.Get(initialSnap.ID); ok {
			snap = latest
		}

		blurred := p.hostMgr.IsAppBlurred()
		rt := p.hostMgr.cardSnapshot(snap.ID)
		movedToPanel := rt.movedToPanel
		activeInChat := rt.activeInChat
		chatWV := rt.chatWV
		posterBmp := rt.posterBmp
		tweakOpen := rt.tweakOpen
		lastErr := rt.lastErr

		// 应用失焦时暂停实时 WebView 渲染并保留静帧缓存；跨主窗/独立会话窗切换时按目标窗工厂重建。
		factoryChanged := pendingFactoryRebuild
		pendingFactoryRebuild = false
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
			now := time.Now()
			if cur := ui.Current(); cur != nil {
				now = cur.Now()
			}
			effW, debouncing = p.hostMgr.ResolveDebouncedWidth(snap.ID, false, req.Width, now)
			if debouncing {
				if cur := ui.Current(); cur != nil {
					ui.OnCleanup(cur.After(domain.ResizeDebounce, func() { p.bumpUI() }))
				}
			}
		} else {
			p.hostMgr.CommitWidth(snap.ID, false, req.Width)
		}

		cardH := float32(max(snap.Height, 320))
		if cardH > 640 {
			cardH = 640
		}
		hasTweaks := snap.Tweak != nil && len(snap.Tweak.Groups) > 0

		ui.Column().Key(cardKey).Style(
			s.Width(s.Fill), s.Radius(pal.RCard), s.Background(pal.Card),
			s.BorderWidth(1), s.BorderColor(pal.LineSoft), s.Overflow(s.Clip),
		).Children(func() {
			// 卡片顶栏：标题 + 参数旋钮开关 + 复制整页 + 移入右侧面板。
			ui.Row().Key(cardKey+"-hdr").Style(
				s.Width(s.Fill), s.Height(36), s.Padding(0, theme.Space10), s.Gap(theme.Space6),
				s.Align(s.Center), s.BorderWidth(0, 0, 1, 0), s.BorderColor(pal.LineSoft),
			).Children(func() {
				ui.Icon(icons.LayoutGrid).Style(s.Width(14), s.Height(14), s.TextColor(pal.Accent), s.NoShrink(true))
				ui.Text(snap.Title).Style(
					s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium),
					s.TextColor(pal.Ink), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
				)
				if hasTweaks {
					action.Button(pal, action.ButtonSpec{
						Key: cardKey + "-tweak-btn", Label: m.PreviewWebTweakToggle(),
						Icon: icons.Sliders, Tone: action.ToneGhost, Size: action.SizeXS,
						OnClick: func() {
							p.hostMgr.setTweakOpen(snap.ID, !tweakOpen)
							p.bumpUI()
						},
					})
				}
				action.IconButton(pal, action.IconSpec{
					Key: cardKey + "-copy-png", Icon: icons.Copy,
					Label: m.PreviewWebCopyFullPage(), Tooltip: m.PreviewWebCopyFullPage(),
					Size: theme.HeightSM, IconSize: 13, ShrinkZero: true,
					OnClick: func() { p.copyFullPageAsync(snap.ID, m) },
				})
				action.IconButton(pal, action.IconSpec{
					Key: cardKey + "-move-panel", Icon: icons.SquareArrowOutUpRight,
					Label: m.PreviewWebMoveToPanel(), Tooltip: m.PreviewWebMoveToPanel(),
					Size: theme.HeightSM, IconSize: 13, ShrinkZero: true,
					OnClick: func() { p.openInRightPanel(snap) },
				})
			})

			// 卡片主体：移入右侧面板态 / 实时激活 WebView / 静帧点击激活态。
			p.buildCardStage(pal, m, cardKey, sid, snap, cardH, effW, debouncing, movedToPanel, blurred, activeInChat, chatWV, posterBmp)

			if lastErr != "" {
				ui.Row().Key(cardKey+"-err").Style(
					s.Width(s.Fill), s.Padding(theme.Space6, theme.Space10),
					s.Background(pal.Danger.Alpha(0.10)),
				).Children(func() {
					ui.Text(lastErr).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.Danger))
				})
			}
			if hasTweaks && tweakOpen && !movedToPanel {
				p.buildTweakBar(pal, m, cardKey, snap)
			}
		})
	})
}

func (p *Plugin) buildCardStage(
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
		ui.Row().Key(cardKey+"-moved").Style(
			s.Width(s.Fill), s.Padding(theme.Space16), s.Gap(theme.Space10),
			s.Align(s.Center), s.Background(pal.Sidebar),
		).Children(func() {
			ui.Icon(icons.Columns).Style(s.Width(16), s.Height(16), s.TextColor(pal.Accent), s.NoShrink(true))
			ui.Text(m.PreviewWebMovedToPanelNotice()).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.InkMuted), s.Grow(1), s.MinWidth(0))
			action.Button(pal, action.ButtonSpec{
				Key: cardKey + "-return", Label: m.PreviewWebReturnToChat(),
				Tone: action.ToneOutline, Size: action.SizeXS,
				OnClick: func() {
					p.hostMgr.ReturnFromPanel(snap.ID)
					p.bumpUI()
				},
			})
		})
		return
	}

	if activeInChat && !blurred && chatWV != nil && !chatWV.IsDestroyed() {
		if nativeWV := chatWV.WebView(); nativeWV != nil {
			markGesture := func(ev ui.InputEvent) {
				if isRealGestureEvent(ev) {
					p.hostMgr.MarkUserGesture(snap.ID)
				}
			}
			wvWidthAttr := s.Width(s.Fill)
			if effW > 0 && debouncing {
				wvWidthAttr = s.Width(effW)
			}
			ui.Column().Key(cardKey+"-wv-wrap").
				Style(s.Width(s.Fill), s.Height(cardH), s.Overflow(s.Clip)).
				ObserveInput(markGesture).
				Children(func() {
					ui.WebView(nativeWV).Key(cardKey+"-wv").
						Style(wvWidthAttr, s.Height(cardH)).
						ObserveInput(markGesture)
				})
			return
		}
	}

	// 未激活、窗口失焦或无原生 WebView：有静帧海报时全幅清晰居中铺底、右下角叠放轻量悬浮激活胶囊（不遮挡画布中心、不横向推挤溢出）；
	// 无静帧海报时居中展示激活胶囊。
	stageH := min(cardH, 300)
	hoveredSig := ui.NewSignal(false)
	stage := ui.ButtonBase().Key(cardKey+"-poster").Style(
		s.Width(s.Fill), s.Height(stageH), s.Overflow(s.Clip),
		s.Background(pal.Sidebar), s.Justify(s.Center), s.Align(s.Center),
		s.Cursor(s.CursorPointer),
	).Label(m.PreviewWebClickToActivate()).OnHover(hoveredSig.Set).OnClick(func() {
		// 静帧激活仅拉起 WebView，绝不授予用户手势；真正交互点击由活 WebView 的 ObserveInput 触发。
		p.hostMgr.ActivateInChatForSession(sessionID, snap.ID)
		p.bumpUI()
	})
	pal.Hover(stage)
	stage.Children(func() {
		if posterBmp != nil {
			ui.Image(func() ui.ImageSource { return posterBmp }).Fit(ui.Contain).Style(
				s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0), s.ZIndex(-1),
			).IgnoreInput(true)
		}
		label := m.PreviewWebClickToActivate()
		if blurred && activeInChat {
			label = m.PreviewWebPausedBlur()
		} else if !mygo.WebViewAvailable() {
			label = m.PreviewWebUnavailable()
		}
		pillAttrs := []s.Attr{
			s.ZIndex(1), s.Align(s.Center), s.Gap(theme.Space6), s.Padding(theme.Space4, theme.Space10),
			s.Radius(min(pal.RPill, float32(14))), s.BorderWidth(1), s.BorderColor(pal.LineSoft),
			s.Background(func() s.Color {
				if hoveredSig.Get() {
					return pal.Card.Alpha(0.96)
				}
				return pal.Card.Alpha(0.84)
			}),
			theme.HoverAttr(pal.Animating),
		}
		if posterBmp != nil {
			pillAttrs = append(pillAttrs, s.Position(s.Absolute), s.Right(10), s.Bottom(10))
		}
		ui.Row().Key(cardKey + "-poster-badge").Style(pillAttrs...).IgnoreInput(true).Children(func() {
			ui.Icon(icons.Play).Style(s.Width(12), s.Height(12), s.TextColor(pal.Accent), s.NoShrink(true))
			ui.Text(label).Style(s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.TextColor(pal.Ink), s.SingleLine(true))
		})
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

func (p *Plugin) buildFallbackSummaryCard(pal theme.Palette, m locales.Messages, cardKey, title, summary string, isErr bool) {
	if strings.TrimSpace(title) == "" {
		title = m.PreviewWebPanelTitle()
	}
	col := pal.InkMuted
	if isErr {
		col = pal.Danger
	}
	ui.Column().Key(cardKey+"-fb").Style(
		s.Width(s.Fill), s.Padding(theme.Space10, theme.Space12), s.Gap(theme.Space4),
		s.Radius(pal.RCard), s.Background(pal.Card), s.BorderWidth(1), s.BorderColor(pal.LineSoft),
	).Children(func() {
		ui.Text(title).Style(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(pal.Ink))
		if summary != "" {
			ui.Text(summary).Style(s.FontSize(theme.FontCaption), s.TextColor(col))
		}
	})
}
