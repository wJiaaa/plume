// card.go 渲染对话中的网页内容 BuildCard：与正文同宽、没有外壳，出现即可用；
// 生成时只占一行，检查过程和结果不给用户看，操作按钮在悬停时出现在上方窄边的右端。
package webcards

import (
	"cmp"
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit/webpage"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/engines/nativeui"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

type cardPhase uint8

const (
	cardPhaseWaiting cardPhase = iota
	cardPhaseRevealing
	cardPhaseSettled
)

type cardStageKey struct {
	viewportGen uint64
	inPanel     bool
	live        bool
	poster      *ui.Bitmap
}

func renderWebStreamingPlaceholder(cardKey string, reduced bool) {
	ui.DynamicOn(locales.RichUiStreaming, func(text string) {
		nativeui.RenderStreamingPlaceholder(cardKey, nativeui.Labels{Streaming: text}, reduced)
	})
}

// BuildCard 渲染对话中的网页内容（须在 UI 主线程调用）。
// 生成与检查阶段保持同一条安静占位，不挂载网页视口也不闪空；检查用的调用与没能发布的调用由模型自己处理，不在对话里留下痕迹。
func BuildCard(spec CardSpec, host Host) {
	det := webpage.ParseCardDetails(spec.Details)
	paneSeg := webpage.SanitizeKey(cmp.Or(strings.TrimSpace(spec.PaneID), "main"))
	idSeg := webpage.SanitizeKey(cmp.Or(strings.TrimSpace(spec.CallID), det.SnapshotID))
	cardKey := "webpreview-card-" + paneSeg + "-" + idSeg

	if !spec.Done {
		// 网页展示前会先检查、量高度；趁还在生成就告诉它一屏多高，量出来的才是最后的高度，展示时不会先高后矮。
		if h := ui.Untrack(spec.fitHeight); h > 0 && host.SetFitHeight != nil {
			host.SetFitHeight("", h)
		}
		renderWebStreamingPlaceholder(cardKey, false)
		return
	}
	if det.Check || !webpage.IsValidSnapshotID(det.SnapshotID) || (spec.IsError && !det.Published) {
		return
	}
	cc := newCardController(spec, host, cardKey, Snapshot{
		ID: det.SnapshotID, SessionID: strings.TrimSpace(spec.SessionID), Title: det.Title,
		SourceKind: det.SourceKind, Height: det.Height, Published: true,
	})
	cc.bindLifecycle()
	cc.build()
}

func (cc *cardController) build() {
	phase := ui.NewMemo(func() cardPhase {
		_ = cc.revSig.Get()
		if cc.snap.InPanel || cc.revealDone {
			return cardPhaseSettled
		}
		if cc.revealStarted {
			return cardPhaseRevealing
		}
		return cardPhaseWaiting
	})
	ui.DynamicOn(phase.Get, func(p cardPhase) {
		switch p {
		case cardPhaseWaiting:
			renderWebStreamingPlaceholder(cc.cardKey, false)
		case cardPhaseRevealing:
			cc.buildRevealingStage()
		default:
			cc.buildSettledFrame()
		}
	})
}

func (cc *cardController) buildSettledFrame() {
	stage := ui.NewMemo(func() cardStageKey {
		_ = cc.revSig.Get()
		sk := cardStageKey{
			viewportGen: cc.viewportGen,
			inPanel:     cc.snap.InPanel,
			live:        cc.isLive(),
		}
		if !sk.inPanel && !sk.live && cc.host.Poster != nil {
			sk.poster = cc.host.Poster(cc.snapID)
		}
		return sk
	})
	frame := overlay.InlineFrame(overlay.InlineFrameSpec{
		Key: cc.cardKey,
		Ready: func() bool {
			_ = cc.revSig.Get()
			return !cc.snap.InPanel
		},
		Hovered: cc.hoverSig.Get,
		Actions: []overlay.InlineAction{
			{Key: "copy", Icon: icons.Image, Label: locales.ChatAttachmentMenuCopyImage, DoneLabel: locales.CommonCopied, Run: cc.copyPicture},
			{Key: "panel", Icon: icons.Columns, Label: locales.RichUiOpenInPanel, Run: func(func(bool)) { cc.moveToPanel() }},
		},
		MoreLabel: locales.CommonMore,
		More: []overlay.InlineMenuItem{
			{Key: "reload", Icon: icons.RefreshCw, Title: locales.PreviewWebReload, Run: cc.reload},
		},
		Body: func() {
			ui.DynamicOn(stage.Get, cc.buildStage)
			cc.buildErrorLine()
		},
	})
	if cc.spec.TrackBlock != nil {
		ui.OnCleanup(cc.spec.TrackBlock(elementRect(frame)))
	}
}

func elementRect(el ui.Element) func() ui.Rect {
	return func() ui.Rect {
		if !el.Valid() {
			return ui.Rect{}
		}
		return el.Bounds()
	}
}

func (cc *cardController) buildStage(sk cardStageKey) {
	height := func() s.Length { return s.Px(cc.heightSig.Get()) }
	switch {
	case sk.inPanel:
		cc.buildMovedNotice()
	case sk.live:
		cc.buildLiveViewport(sk.viewportGen, height)
	default:
		cc.buildStillPage(sk.poster, height)
	}
}

func (cc *cardController) buildLiveViewport(viewportGen uint64, height func() s.Length) {
	width := func() s.Length {
		if ws := cc.width.State(); ws.Debouncing && ws.EffectiveW > 0 {
			return s.Px(ws.EffectiveW)
		}
		return s.Fill
	}
	ui.Column().Key(fmt.Sprintf("%s-wv-wrap-%d", cc.cardKey, viewportGen)).Style(
		s.Width(s.Fill), s.Height(height), s.Overflow(s.Clip),
	).Children(func() {
		ui.Column().Key(fmt.Sprintf("%s-wv-%d", cc.cardKey, viewportGen)).Style(
			s.Width(width), s.Height(height),
		).ObserveInput(cc.observeLiveGesture).Children(func() {
			ui.OnCleanup(cc.forgetHover)
			cc.host.BuildViewport(cc.snapID)
		})
	})
}

// buildRevealingStage 在 overlay.InlineFrame 外层将 32px 占位条平滑展开至 34px 顶栏 + 目标内容高度：
// 占位条在顶部 34px 留白区内原地淡出、绝不与下方正文重叠，优先用 GPU 海报图做 120fps 展开并后台预热真实 WebView，落定后像素级零跳变接棒。
func (cc *cardController) buildRevealingStage() {
	var poster *ui.Bitmap
	if cc.host.Poster != nil {
		poster = cc.host.Poster(cc.snapID)
	}
	height := func() s.Length { return s.Px(cc.heightSig.Get()) }
	revealHeight := func() s.Length {
		eased := motion.EaseOpen(cc.revealProg.Get())
		target := overlay.InlineFrameBar + cc.heightSig.Get()
		return s.Px(theme.Lerp(nativeui.StreamingPlaceholderHeight, target, eased))
	}
	contentOpacity := func() float32 {
		return revealSmoothstep(cc.revealProg.Get() / 0.58)
	}
	phOpacity := func() float32 {
		return 1 - revealSmoothstep(cc.revealProg.Get()/0.34)
	}
	ui.Column().Key(cc.cardKey+"-reveal").Style(
		s.Position(s.Relative), s.Width(s.Fill), s.Height(revealHeight), s.MinHeight(0), s.Overflow(s.Clip),
	).Children(func() {
		ui.Column().Key(cc.cardKey+"-reveal-body").Style(
			s.Width(s.Fill), s.Padding(overlay.InlineFrameBar, 0, 0, 0), s.NoShrink(true),
		).Children(func() {
			if poster != nil {
				ui.Column().Key(cc.cardKey+"-reveal-poster").Style(
					s.Width(s.Fill), s.Height(height), s.Overflow(s.Clip), s.Align(s.Start), s.NoShrink(true),
					ui.LiveOpacity(contentOpacity),
					ui.LivePose(func() s.Transform {
						return s.Transform{Y: (1 - contentOpacity()) * 4}
					}),
				).Children(func() {
					ui.Image(func() ui.ImageSource { return poster }).Fit(ui.Contain).Style(s.Width(s.Fill)).IgnoreInput(true)
				})
			} else {
				ui.Column().Key(cc.cardKey+"-reveal-live").Style(
					s.Width(s.Fill), s.Height(height), s.NoShrink(true),
					ui.LiveOpacity(contentOpacity),
				).Children(func() {
					cc.buildLiveViewport(cc.viewportGen, height)
				})
			}
		})
		ui.Box().Key(cc.cardKey+"-reveal-ph").Style(
			s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0),
			ui.LiveOpacity(phOpacity),
		).IgnoreInput(true).AccessHidden(true).Children(func() {
			renderWebStreamingPlaceholder(cc.cardKey+"-exit", false)
		})
	})
}

// buildMovedNotice 在网页移到侧栏后只留一行说明和放回的入口。
func (cc *cardController) buildMovedNotice() {
	ui.Row().Key(cc.cardKey+"-moved").Style(s.Width(s.Fill), s.Gap(theme.Space10), s.Align(s.Center)).Children(func() {
		ui.Text(locales.PreviewWebMovedToPanelNotice).Style(
			s.FontSize(theme.FontControl), s.TextColor(s.Palette.TextMuted), s.MinWidth(0),
		)
		action.Button(action.ButtonSpec{
			Key: cc.cardKey + "-return", Label: locales.PreviewWebReturnToChat, Tone: action.ToneOutline, Size: action.SizeXS,
			Disabled: func() bool {
				_ = cc.revSig.Get()
				return cc.busyAction == actionReturn
			},
			OnClick: cc.returnToChat,
		})
	})
}

// buildStillPage 在网页还没打开或已让位时显示最近一次画面；点它就接着用，点击本身不授予页面任何权限。
func (cc *cardController) buildStillPage(poster *ui.Bitmap, height func() s.Length) {
	if !cc.hasViewport() && poster == nil {
		ui.Text(locales.PreviewWebUnavailable).Style(s.FontSize(theme.FontControl), s.TextColor(s.Palette.TextMuted))
		return
	}
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key: cc.cardKey + "-poster", Label: locales.PreviewWebClickToActivate, Tone: primitive.ToneBare, FillWidth: true,
		ExtraStyle: []s.Attr{s.Height(height), s.Overflow(s.Clip), s.Align(s.Start)},
		OnClick:    cc.activateInPlace,
		Children: func(primitive.InteractiveState) {
			if poster != nil {
				ui.Image(func() ui.ImageSource { return poster }).Fit(ui.Contain).Style(s.Width(s.Fill)).IgnoreInput(true)
			}
		},
	})
}

func (cc *cardController) buildErrorLine() {
	webpage.BuildErrorLine(cc.cardKey, func() func() string {
		_ = cc.revSig.Get()
		return cc.failure
	}, cc.recover)
}
