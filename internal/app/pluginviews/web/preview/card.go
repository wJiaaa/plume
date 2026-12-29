// card.go 渲染对话中的网页内容 BuildCard：与正文同宽、没有外壳，出现即可用；
// 生成时只占一行，检查过程和结果不给用户看，操作按钮在悬停时出现在上方窄边的右端。
package preview

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/engines/nativeui"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type cardStageKey struct {
	snapID       string
	viewportGen  uint64
	movedToPanel bool
	live         bool
	posterBmp    *ui.Bitmap
}

// BuildCard 渲染对话中的网页内容（V21）。
// 流式阶段（pending && !done）严禁挂载任何网页视口实例或发起 RPC；
// 检查用的调用与没能发布的调用由模型自己处理，不在对话里留下痕迹。
func BuildCard(v pluginsurface.View, deps Deps) {
	initCtx := parseCardInitContext(v.InitialContext)
	paneSeg := sanitizeKey(firstNonEmpty(v.PaneID, initCtx.PaneID, "main"))
	idSeg := sanitizeKey(firstNonEmpty(initCtx.CallID, v.SurfaceID, initCtx.Details.SnapshotID))
	cardKey := "preview-card-" + paneSeg + "-" + idSeg

	if initCtx.Pending && !initCtx.Done {
		ui.DynamicOn(locales.RichUiStreaming, func(text string) {
			nativeui.RenderStreamingPlaceholder(cardKey, nativeui.Labels{Streaming: text}, false)
		})
		return
	}
	snapID := strings.TrimSpace(initCtx.Details.SnapshotID)
	if initCtx.Details.Check || !pluginapi.IsValidWebPreviewSnapshotID(snapID) || (initCtx.IsError && !initCtx.Details.Published) {
		return
	}

	seedArt := pluginapi.PreviewArtifactView{
		SnapshotID:     snapID,
		SessionID:      firstNonEmpty(v.SessionID, v.OwnerSessionID, initCtx.SessionID),
		Title:          firstNonEmpty(initCtx.Details.Title, snapID),
		SourceKind:     initCtx.Details.SourceKind,
		Height:         initCtx.Details.Height,
		CheckedOK:      initCtx.Details.CheckedOK,
		Published:      true,
		PosterMediaRef: initCtx.Details.ScreenshotRef,
	}
	sc := newSurfaceController(v, deps, cardKey, false, &seedArt, snapID, seedArt.Title)
	sc.bindLifecycle()
	buildPublishedCard(sc, cardKey, snapID)
}

func buildPublishedCard(sc *surfaceController, cardKey, snapID string) {
	stageMemo := ui.NewMemo(func() cardStageKey {
		_ = sc.revSig.Get()
		moved := sc.isMovedToPanel()
		live := !moved && sc.isLive()
		var posterBmp *ui.Bitmap
		if !live && !moved && sc.deps.Poster != nil {
			posterBmp = sc.deps.Poster(snapID)
		}
		return cardStageKey{snapID: snapID, viewportGen: sc.viewportGen, movedToPanel: moved, live: live, posterBmp: posterBmp}
	})
	overlay.InlineFrame(overlay.InlineFrameSpec{
		Key: cardKey,
		Ready: func() bool {
			_ = sc.revSig.Get()
			return !sc.isMovedToPanel()
		},
		Hovered: sc.hoverSig.Get,
		Actions: []overlay.InlineAction{
			{
				Key: "copy", Icon: icons.Image, Label: locales.ChatAttachmentMenuCopyImage, DoneLabel: locales.CommonCopied,
				Run: func(done func(bool)) { sc.sendActionThen(actionCaptureCopy, snapID, nil, false, done) },
			},
			{
				Key: "panel", Icon: icons.Columns, Label: locales.RichUiOpenInPanel,
				Run: func(func(bool)) { sc.sendAction(actionMoveToPanel, snapID, nil, true) },
			},
		},
		MoreLabel: locales.CommonMore,
		More: []overlay.InlineMenuItem{{
			Key: "reload", Icon: icons.RefreshCw, Title: locales.PreviewWebReload,
			Run: func() { sc.sendAction(actionReload, snapID, nil, false) },
		}},
		Body: func() {
			ui.DynamicOn(stageMemo.Get, func(sk cardStageKey) { buildCardStage(sc, cardKey, sk) })
			sc.buildErrorBar(cardKey)
		},
	})
}

func buildCardStage(sc *surfaceController, cardKey string, sk cardStageKey) {
	height := func() s.Length { return s.Px(sc.heightSig.Get()) }
	switch {
	case sk.movedToPanel:
		buildMovedNotice(sc, cardKey, sk.snapID)
	case sk.live:
		width := func() s.Length {
			ws := sc.widthSig.Get()
			if ws.debouncing && ws.effectiveW > 0 {
				return s.Px(ws.effectiveW)
			}
			return s.Fill
		}
		ui.Column().Key(fmt.Sprintf("%s-wv-wrap-%d", cardKey, sk.viewportGen)).Style(
			s.Width(s.Fill), s.Height(height), s.Overflow(s.Clip),
		).Children(func() {
			ui.Column().Key(fmt.Sprintf("%s-wv-%d", cardKey, sk.viewportGen)).Style(
				s.Width(width), s.Height(height),
			).ObserveInput(sc.observeLiveGesture(sk.snapID)).Children(func() {
				ui.OnCleanup(sc.forgetHover)
				sc.deps.BuildViewport(sk.snapID)
			})
		})
	default:
		buildStillPage(sc, cardKey, sk, height)
	}
}

// buildMovedNotice 在网页移到侧栏后只留一行说明和放回的入口。
func buildMovedNotice(sc *surfaceController, cardKey, snapID string) {
	ui.Row().Key(cardKey+"-moved").Style(s.Width(s.Fill), s.Gap(theme.Space10), s.Align(s.Center)).Children(func() {
		ui.Text(locales.PreviewWebMovedToPanelNotice).Style(
			s.FontSize(theme.FontControl), s.TextColor(s.Palette.TextMuted), s.MinWidth(0),
		)
		action.Button(action.ButtonSpec{
			Key: cardKey + "-return", Label: locales.PreviewWebReturnToChat, Tone: action.ToneOutline, Size: action.SizeXS,
			Disabled: func() bool {
				_ = sc.revSig.Get()
				return sc.busyAction == actionReturnFromPanel
			},
			OnClick: func() { sc.sendAction(actionReturnFromPanel, snapID, nil, false) },
		})
	})
}

// buildStillPage 在网页还没打开或已让位时显示最近一次画面；点它就接着用，点击本身不授予页面任何权限。
func buildStillPage(sc *surfaceController, cardKey string, sk cardStageKey, height func() s.Length) {
	if !sc.hasViewport() && sk.posterBmp == nil {
		ui.Text(locales.PreviewWebUnavailable).Style(s.FontSize(theme.FontControl), s.TextColor(s.Palette.TextMuted))
		return
	}
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key: cardKey + "-poster", Label: locales.PreviewWebClickToActivate, Tone: primitive.ToneBare, FillWidth: true,
		ExtraStyle: []s.Attr{s.Height(height), s.Overflow(s.Clip), s.Align(s.Start)},
		OnClick:    sc.activateInPlace,
		Children: func(primitive.InteractiveState) {
			if bmp := sk.posterBmp; bmp != nil {
				ui.Image(func() ui.ImageSource { return bmp }).Fit(ui.Contain).Style(s.Width(s.Fill)).IgnoreInput(true)
			}
		},
	})
}
