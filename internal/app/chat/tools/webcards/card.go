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
	"plume/internal/ui/tokens/theme"
)

type cardStageKey struct {
	viewportGen uint64
	inPanel     bool
	live        bool
	poster      *ui.Bitmap
}

// BuildCard 渲染对话中的网页内容（须在 UI 主线程调用）。
// 流式阶段严禁挂载任何网页视口或调用宿主；检查用的调用与没能发布的调用由模型自己处理，不在对话里留下痕迹。
func BuildCard(spec CardSpec, host Host) {
	det := webpage.ParseCardDetails(spec.Details)
	paneSeg := webpage.SanitizeKey(cmp.Or(strings.TrimSpace(spec.PaneID), "main"))
	idSeg := webpage.SanitizeKey(cmp.Or(strings.TrimSpace(spec.CallID), det.SnapshotID))
	cardKey := "webpreview-card-" + paneSeg + "-" + idSeg

	if spec.Pending && !spec.Done {
		// 网页展示前会先检查、量高度；趁还在生成就告诉它一屏多高，量出来的才是最后的高度，展示时不会先高后矮。
		if h := ui.Untrack(spec.fitHeight); h > 0 && host.SetFitHeight != nil {
			host.SetFitHeight("", h)
		}
		ui.DynamicOn(locales.RichUiStreaming, func(text string) {
			nativeui.RenderStreamingPlaceholder(cardKey, nativeui.Labels{Streaming: text}, false)
		})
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
	stage := ui.NewMemo(func() cardStageKey {
		_ = cc.revSig.Get()
		sk := cardStageKey{viewportGen: cc.viewportGen, inPanel: cc.snap.InPanel, live: cc.isLive()}
		if !sk.live && !sk.inPanel && cc.host.Poster != nil {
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
		width := func() s.Length {
			if ws := cc.widthSig.Get(); ws.debouncing && ws.effectiveW > 0 {
				return s.Px(ws.effectiveW)
			}
			return s.Fill
		}
		ui.Column().Key(fmt.Sprintf("%s-wv-wrap-%d", cc.cardKey, sk.viewportGen)).Style(
			s.Width(s.Fill), s.Height(height), s.Overflow(s.Clip),
		).Children(func() {
			ui.Column().Key(fmt.Sprintf("%s-wv-%d", cc.cardKey, sk.viewportGen)).Style(
				s.Width(width), s.Height(height),
			).ObserveInput(cc.observeLiveGesture).Children(func() {
				ui.OnCleanup(cc.forgetHover)
				cc.host.BuildViewport(cc.snapID)
			})
		})
	default:
		cc.buildStillPage(sk.poster, height)
	}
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
