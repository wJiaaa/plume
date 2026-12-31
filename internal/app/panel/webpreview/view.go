// view.go 渲染网页内容侧栏 BuildWebPreviewPane：没有标题栏和按钮条，标签页上已有标题；
// 网页四周留白，看不见时让出视口并保留最近一次画面，没有内容时显示空态。
package webpreview

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit/webpage"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// PaneOptions 可选传入外层面板框架提供的响应式显隐与宽度读口，供面板隐藏、缩放时零重建联动。
type PaneOptions struct {
	Shown ui.Reader[bool]
	Width ui.Reader[float32]
}

type panelStageKey struct {
	snapID      string
	viewportGen uint64
	live        bool
	poster      *ui.Bitmap
}

// BuildWebPreviewPane 渲染指定标签的网页内容（须在 UI 主线程调用）。
func BuildWebPreviewPane(a *state.App, h *Host, ref statewf.PanelTabRef, opt PaneOptions) {
	panelKey := fmt.Sprintf("webpreview-panel-%d-%s", ref.ID, webpage.SanitizeKey(ref.Owner.SessionID))
	pc := newPanelController(a, h, ref, panelKey, opt)
	pc.bindLifecycle()
	pc.build()
}

func (pc *panelController) build() {
	stage := ui.NewMemo(func() panelStageKey {
		_ = pc.revSig.Get()
		snap := pc.activeSnapshot()
		if snap == nil {
			return panelStageKey{}
		}
		sk := panelStageKey{snapID: snap.ID, viewportGen: pc.viewportGen, live: pc.readVisible() && pc.isOpen(snap)}
		if !sk.live && pc.host.Poster != nil {
			sk.poster = pc.host.Poster(snap.ID)
		}
		return sk
	})
	ui.Column().Key(pc.panelKey).Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Background(s.Palette.Background), s.Overflow(s.Clip),
	).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(0, theme.Space20)).Children(func() {
			webpage.BuildErrorLine(pc.panelKey, func() func() string {
				_ = pc.revSig.Get()
				return pc.failure
			}, pc.retry)
		})
		ui.DynamicOn(stage.Get, pc.buildStage)
	})
}

func (pc *panelController) buildStage(sk panelStageKey) {
	seg := webpage.SanitizeKey(sk.snapID)
	switch {
	case sk.snapID == "":
		feedback.EmptyState(feedback.EmptySpec{
			Key: pc.panelKey + "-empty", Icon: icons.LayoutGrid, Title: locales.PreviewWebPanelTitle, Subtitle: locales.PreviewWebPanelDesc,
		})
	case sk.live:
		width := func() s.Length {
			if ws := pc.widthDebounce.State(); ws.Debouncing && ws.EffectiveW > 0 {
				return s.Px(max(ws.EffectiveW-2*theme.Space20, 0))
			}
			return s.Fill
		}
		ui.Column().Key(fmt.Sprintf("%s-wv-wrap-%s-%d", pc.panelKey, seg, sk.viewportGen)).Style(
			s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Padding(theme.Space20), s.Overflow(s.Clip),
		).Children(func() {
			ui.Column().Key(fmt.Sprintf("%s-wv-%s-%d", pc.panelKey, seg, sk.viewportGen)).Style(
				s.Grow(1), s.MinHeight(0), s.Width(width),
			).ObserveInput(pc.observeLiveGesture(sk.snapID)).Children(func() {
				pc.host.BuildViewport(sk.snapID)
			})
		})
	default:
		ui.Column().Key(pc.panelKey+"-still-"+seg).Style(
			s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Padding(theme.Space20), s.Gap(theme.Space8), s.Overflow(s.Clip),
		).Children(func() {
			if bmp := sk.poster; bmp != nil {
				ui.Image(func() ui.ImageSource { return bmp }).Fit(ui.Contain).Style(s.Width(s.Fill))
			}
			ui.Show(func() bool { return !pc.hasViewport() }, func() {
				ui.Text(locales.PreviewWebUnavailable).Style(s.FontSize(theme.FontControl), s.TextColor(s.Palette.TextMuted))
			})
		})
	}
}
