// panel.go 实现 V22 右侧交互预览面板 BuildPanel：
// 面板空态、38px 顶栏（标题/复制整页/返回对话流）、受控视口挂载、隐藏时让出视口、
// 弹出副窗移交（v.Popout/WindowID/MountSeq）与错误恢复。
package preview

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type panelStageKey struct {
	snapID      string
	viewportGen uint64
	visible     bool
	hasViewport bool
	posterBmp   *ui.Bitmap
}

// BuildPanel 渲染右侧或独立副窗中的交互网页预览面板（V22）。
// 面板经 web_surface.{state,sync_mount,action} 与插件服务端同步状态，
// 通过 deps.BuildViewport(resourceID) 绘制受控网页视口；切走窗口时照常保留，看不见时才让出视口。
func BuildPanel(v pluginsurface.View, deps Deps) {
	sid := firstNonEmpty(v.SessionID, v.OwnerSessionID)
	panelKey := buildPanelViewKey(v, sid)
	initResID, initTitle := parsePanelInitContext(v.InitialContext)

	var seedArt *pluginapi.PreviewArtifactView
	if initResID != "" {
		seedArt = &pluginapi.PreviewArtifactView{
			SnapshotID: initResID,
			SessionID:  sid,
			Title:      firstNonEmpty(initTitle, initResID),
			Published:  true,
			InPanel:    true,
		}
	}

	sc := newSurfaceController(v, deps, panelKey, true, seedArt, "", initTitle)
	sc.bindLifecycle()
	buildPanelRoot(sc, panelKey)
}

func buildPanelViewKey(v pluginsurface.View, sid string) string {
	sidSeg := sanitizeKey(sid)
	if v.TabID > 0 {
		return fmt.Sprintf("preview-panel-%d-%s", v.TabID, sidSeg)
	}
	if surf := strings.TrimSpace(v.SurfaceID); surf != "" {
		return "preview-panel-" + sanitizeKey(surf)
	}
	return "preview-panel-" + sidSeg
}

func buildPanelRoot(sc *surfaceController, panelKey string) {
	r := sc.r
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })

	hasActiveMemo := ui.NewMemo(func() bool {
		_ = sc.revSig.Get()
		return !sc.returnedToChat && sc.activeArtifact() != nil
	})

	stageMemo := ui.NewMemo(func() panelStageKey {
		_ = sc.revSig.Get()
		art := sc.activeArtifact()
		if art == nil || sc.returnedToChat {
			return panelStageKey{}
		}
		vis := sc.readVisible()
		hasVP := sc.hasViewport()
		showLive := vis && hasVP
		var posterBmp *ui.Bitmap
		if !showLive && sc.deps.Poster != nil {
			posterBmp = sc.deps.Poster(art.SnapshotID)
		}
		return panelStageKey{
			snapID:      art.SnapshotID,
			viewportGen: sc.viewportGen,
			visible:     vis,
			hasViewport: hasVP,
			posterBmp:   posterBmp,
		}
	})

	ui.Column().Key(panelKey).Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
		s.Background(s.Palette.Background), s.Overflow(s.Clip),
	).Children(func() {
		ui.Show(func() bool { return !hasActiveMemo.Get() }, func() {
			sc.buildErrorBar(panelKey + "-empty")
			feedback.EmptyState(feedback.EmptySpec{
				Key:      panelKey + "-empty",
				Icon:     icons.LayoutGrid,
				Title:    locales.PreviewWebPanelTitle,
				Subtitle: locales.PreviewWebPanelDesc,
			})
		})

		ui.Show(hasActiveMemo.Get, func() {
			sc.buildErrorBar(panelKey)

			ui.DynamicOn(stageMemo.Get, func(sk panelStageKey) {
				if sk.snapID == "" {
					return
				}
				buildPanelStage(sc, panelKey, sk, inkMuted)
			})
		})
	})
}

func buildPanelStage(
	sc *surfaceController,
	panelKey string,
	sk panelStageKey,
	inkMuted func() s.Color,
) {
	seg := sanitizeKey(sk.snapID)
	if sk.visible && sk.hasViewport {
		markGesture := sc.observeLiveGesture(sk.snapID)
		wvWidthFn := func() s.Length {
			ws := sc.widthSig.Get()
			if ws.debouncing && ws.effectiveW > 0 {
				return s.Px(max(ws.effectiveW-2*theme.Space20, 0))
			}
			return s.Fill
		}
		ui.Column().Key(fmt.Sprintf("%s-wv-wrap-%s-%d", panelKey, seg, sk.viewportGen)).Style(
			s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Padding(theme.Space20), s.Overflow(s.Clip),
		).Children(func() {
			ui.Column().Key(fmt.Sprintf("%s-wv-%s-%d", panelKey, seg, sk.viewportGen)).Style(
				s.Grow(1), s.MinHeight(0), s.Width(wvWidthFn),
			).ObserveInput(markGesture).Children(func() {
				sc.deps.BuildViewport(sk.snapID)
			})
		})
		return
	}

	ui.Column().Key(panelKey+"-fb-"+seg).Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
		s.Justify(s.Center), s.Align(s.Center), s.Padding(theme.Space20), s.Gap(theme.Space8),
	).Children(func() {
		if sk.posterBmp != nil {
			bmp := sk.posterBmp
			ui.Image(func() ui.ImageSource { return bmp }).Fit(ui.Contain).Style(
				s.MaxWidth(func() s.Length {
					return s.Px(max(sc.readWidth()-32, 240))
				}),
			)
		}
		ui.Text(locales.PreviewWebUnavailable).Style(s.FontSize(theme.FontCaption), s.TextColor(inkMuted))
	})
}
