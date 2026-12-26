// card_actions.go 实现对话流生图卡片的控制器、卸载清理守卫、受控媒体窄回调动作
// （复制、附加草稿、另存为、访达定位、标签页打开与批注回填）以及窗口隔离的多图全屏灯箱状态与飞行集成。
package image

import (
	"math"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/molecules/overlay/lightbox"
	"plume/internal/ui/tokens/theme"
)

type cardController struct {
	c         *ui.Context
	r         ui.Reader[theme.Palette]
	v         pluginsurface.View
	deps      Deps
	cardKey   string
	reducedOf func() bool
	disposed  bool

	stateSig     *ui.Signal[*cardState]
	actionErrSig *ui.Signal[string]

	// 多图灯箱状态（归属当前卡片所在窗口 ui.Context，独立副窗绝不串弹主窗）。
	lbOpenSig        *ui.Signal[bool]
	lbIdxSig         *ui.Signal[int]
	lbScaleSig       *ui.Signal[float32]
	lbOffXSig        *ui.Signal[float32]
	lbOffYSig        *ui.Signal[float32]
	lbFitScaleSig    *ui.Signal[float32]
	lbTransformedSig *ui.Signal[bool]
	lbAnimSig        *ui.Signal[bool]
	lbSlideSig       *ui.Signal[bool]
	lbCopiedSig      *ui.Signal[bool]
	lbRevSig         *ui.Signal[uint64]
	lbFlight         lightbox.FlightController
	lbSlide          lightbox.SlideTrack
	lbLastSrc        ui.ImageSource
	lbLastRest       ui.Rect
	lbOpenRect       ui.Rect
	lbOpenSent       bool
	cancelLBCopy     func()
	tileEls          map[int]ui.Element
	ctxMenu          *overlay.PointMenuController[cardShotMenuPayload]
}

func newCardController(
	c *ui.Context,
	r ui.Reader[theme.Palette],
	v pluginsurface.View,
	deps Deps,
	initState cardState,
) *cardController {
	st := initState
	reducedOf := func() bool { return false }
	if r != nil {
		reducedOf = theme.ReducedOf(r)
	}
	return &cardController{
		c:                c,
		r:                r,
		v:                v,
		deps:             deps,
		cardKey:          buildCardRootKey(v, st),
		reducedOf:        reducedOf,
		stateSig:         ui.NewSignal(&st),
		actionErrSig:     ui.NewSignal(""),
		lbOpenSig:        ui.NewSignal(false),
		lbIdxSig:         ui.NewSignal(0),
		lbScaleSig:       ui.NewSignal[float32](1),
		lbOffXSig:        ui.NewSignal[float32](0),
		lbOffYSig:        ui.NewSignal[float32](0),
		lbFitScaleSig:    ui.NewSignal[float32](1),
		lbTransformedSig: ui.NewSignal(false),
		lbAnimSig:        ui.NewSignal(false),
		lbSlideSig:       ui.NewSignal(false),
		lbCopiedSig:      ui.NewSignal(false),
		lbRevSig:         ui.NewSignal[uint64](0),
		tileEls:          make(map[int]ui.Element),
		ctxMenu:          overlay.NewPointMenuController[cardShotMenuPayload](),
	}
}

func (ctrl *cardController) dispose() {
	ctrl.disposed = true
	ctrl.cancelCopyTimer()
}

func (ctrl *cardController) cancelCopyTimer() {
	if ctrl.cancelLBCopy != nil {
		ctrl.cancelLBCopy()
		ctrl.cancelLBCopy = nil
	}
}

func (ctrl *cardController) requireActiveShot(shot cardShot) bool {
	if ctrl.disposed {
		return false
	}
	st := ctrl.stateSig.Peek()
	if st.sessionDeleted || !shot.ValidMedia || !pluginapi.IsSafeMediaRef(shot.MediaRef) {
		ctrl.setActionError(cardPeekMessages(ctrl.c).ImgGenLoadFailed())
		return false
	}
	return true
}

func (ctrl *cardController) copyShot(shot cardShot, onApplied func()) {
	if !ctrl.requireActiveShot(shot) {
		return
	}
	if ctrl.deps.CopyMedia == nil {
		ctrl.setActionError(cardPeekMessages(ctrl.c).ImgGenLoadFailed())
		return
	}
	if err := ctrl.deps.CopyMedia(shot.MediaRef); err != nil {
		ctrl.setActionError(err.Error())
		return
	}
	ctrl.clearActionError()
	if onApplied != nil {
		onApplied()
	}
}

func (ctrl *cardController) attachShot(shot cardShot) {
	if !ctrl.requireActiveShot(shot) {
		return
	}
	sid := cardFirstNonEmpty(shot.SessionID, ctrl.stateSig.Peek().sessionID)
	ctrl.attachMediaRef(sid, shot.MediaRef)
}

func (ctrl *cardController) attachMediaRef(sessionID, mediaRef string) {
	if ctrl.disposed {
		return
	}
	if ctrl.deps.AttachMedia == nil {
		ctrl.setActionError(cardPeekMessages(ctrl.c).ImgGenLoadFailed())
		return
	}
	if err := ctrl.deps.AttachMedia(sessionID, mediaRef); err != nil {
		ctrl.setActionError(err.Error())
		return
	}
	ctrl.clearActionError()
}

// downloadShot 经 deps.SaveMedia 唤起宿主受控另存为（原子写盘）。
func (ctrl *cardController) downloadShot(shot cardShot) {
	if !ctrl.requireActiveShot(shot) {
		return
	}
	if ctrl.deps.SaveMedia == nil {
		ctrl.setActionError(cardPeekMessages(ctrl.c).ImgGenLoadFailed())
		return
	}
	if err := ctrl.deps.SaveMedia(shot.MediaRef); err != nil {
		ctrl.setActionError(err.Error())
		return
	}
	ctrl.clearActionError()
}

// revealShot 经 deps.RevealMedia 在系统文件管理器中定位当前受授权图片。
func (ctrl *cardController) revealShot(shot cardShot) {
	if !ctrl.requireActiveShot(shot) {
		return
	}
	if ctrl.deps.RevealMedia == nil {
		ctrl.setActionError(cardPeekMessages(ctrl.c).ImgGenLoadFailed())
		return
	}
	if err := ctrl.deps.RevealMedia(shot.MediaRef); err != nil {
		ctrl.setActionError(err.Error())
		return
	}
	ctrl.clearActionError()
}

// openShotInTab 优先在宿主文件预览标签页打开图片，不可用时无缝回退至多图全屏灯箱。
func (ctrl *cardController) openShotInTab(idx int, shot cardShot, originRect ui.Rect, originRadius float32) {
	if !ctrl.requireActiveShot(shot) {
		return
	}
	if ctrl.deps.OpenInTab != nil && ctrl.deps.OpenInTab(shot.MediaRef) {
		ctrl.clearActionError()
		return
	}
	ctrl.openLightboxAt(idx, originRect, originRadius)
}

// triggerAnnotate 经 deps.Annotate 打开宿主批注浮层；保存回调返回安全派生 media:// 后直接附回来源会话草稿
// （资产与血缘已由宿主 Annotate 回调内原子落库）；宿主未接线 Annotate 时安全降级为附加原图。
func (ctrl *cardController) triggerAnnotate(shot cardShot) {
	if !ctrl.requireActiveShot(shot) {
		return
	}
	if ctrl.deps.Annotate == nil {
		ctrl.attachShot(shot)
		return
	}
	targetShot := shot
	ctrl.deps.Annotate(targetShot.MediaRef, func(derivedRef string) {
		if ctrl.disposed {
			return
		}
		cleanRef := strings.TrimSpace(derivedRef)
		if !pluginapi.IsSafeMediaRef(cleanRef) {
			ctrl.setActionError(cardPeekMessages(ctrl.c).ImgGenLoadFailed())
			return
		}
		sid := cardFirstNonEmpty(targetShot.SessionID, ctrl.stateSig.Peek().sessionID)
		ctrl.attachMediaRef(sid, cleanRef)
	})
}

func (ctrl *cardController) syncLightboxTransform() {
	if ctrl.disposed {
		return
	}
	ctrl.lbTransformedSig.Set(lightbox.IsTransformed(ctrl.lbScaleSig.Peek(), ctrl.lbOffXSig.Peek(), ctrl.lbOffYSig.Peek()))
}

func (ctrl *cardController) resetLightboxTransform() {
	if ctrl.disposed {
		return
	}
	ctrl.lbScaleSig.Set(1)
	ctrl.lbOffXSig.Set(0)
	ctrl.lbOffYSig.Set(0)
	ctrl.lbTransformedSig.Set(false)
}

func (ctrl *cardController) markLightboxCopied() {
	if ctrl.disposed {
		return
	}
	ctrl.lbCopiedSig.Set(true)
	ctrl.cancelCopyTimer()
	if ctrl.c != nil {
		ctrl.cancelLBCopy = ctrl.c.After(1500*time.Millisecond, func() {
			ctrl.cancelLBCopy = nil
			if !ctrl.disposed {
				ctrl.lbCopiedSig.Set(false)
			}
		})
	}
}

func (ctrl *cardController) openLightboxAt(idx int, originRect ui.Rect, originRadius float32) {
	if ctrl.disposed {
		return
	}
	st := ctrl.stateSig.Peek()
	if st.sessionDeleted || len(st.shots) == 0 {
		return
	}
	if idx < 0 || idx >= len(st.shots) {
		idx = 0
	}
	sh := st.shots[idx]
	if !sh.ValidMedia {
		ctrl.setActionError(cardPeekMessages(ctrl.c).ImgGenLoadFailed())
		return
	}
	ctrl.cancelCopyTimer()
	ctrl.lbCopiedSig.Set(false)
	ctrl.lbIdxSig.Set(idx)
	ctrl.lbFitScaleSig.Set(1)
	ctrl.resetLightboxTransform()
	ctrl.lbSlide.Reset()
	ctrl.lbSlideSig.Set(false)
	ctrl.lbLastRest = ui.Rect{}
	ctrl.lbOpenRect = originRect
	ctrl.lbOpenSent = false
	origin := lightbox.OriginFromRect(originRect, ui.Rect{}, originRadius)
	ctrl.lbFlight.StartOpen(ctrl.c.Now(), origin, ui.Untrack(ctrl.reducedOf))
	ctrl.lbAnimSig.Set(ctrl.lbFlight.Animating())
	ctrl.lbOpenSig.Set(true)
	ctrl.lbRevSig.Set(ctrl.lbRevSig.Peek() + 1)
}

func (ctrl *cardController) closeLightbox() {
	if ctrl.disposed || !ctrl.lbOpenSig.Peek() {
		return
	}
	ctrl.cancelCopyTimer()
	ctrl.lbCopiedSig.Set(false)
	ctrl.lbOpenSent = false
	idx := ctrl.lbIdxSig.Peek()
	var targetRect ui.Rect
	var mediaRef, shotID string
	st := ctrl.stateSig.Peek()
	if idx >= 0 && idx < len(st.shots) {
		mediaRef = st.shots[idx].MediaRef
		shotID = st.shots[idx].ID
	}
	if el, ok := ctrl.tileEls[idx]; ok && el.Valid() {
		targetRect = el.Bounds()
	}
	if ctrl.deps.Flight != nil && mediaRef != "" {
		ctrl.deps.Flight(ctrl.cardKey+"-flight-"+shotID, mediaRef, ctrl.lbLastRest, targetRect, false)
	}
	targetOrigin := lightbox.OriginFromRect(targetRect, ui.Rect{}, ctrl.r.Peek().RCard)
	ctrl.lbOpenSig.Set(false)
	ctrl.lbFlight.StartClose(
		ctrl.c.Now(), ctrl.lbLastRest, ctrl.r.Peek().RCard,
		ctrl.lbScaleSig.Peek(), ctrl.lbOffXSig.Peek(), ctrl.lbOffYSig.Peek(),
		targetOrigin, ui.Untrack(ctrl.reducedOf),
	)
	ctrl.lbAnimSig.Set(ctrl.lbFlight.Animating())
}

func (ctrl *cardController) stepLightbox(delta int) {
	if ctrl.disposed {
		return
	}
	st := ctrl.stateSig.Peek()
	n := len(st.shots)
	if n < 2 || delta == 0 {
		return
	}
	next := (ctrl.lbIdxSig.Peek() + delta + n) % n
	now, rCard := ctrl.c.Now(), ctrl.r.Peek().RCard
	partingRect := ctrl.lbSlide.PartingRectAt(now, ctrl.lbLastRest, rCard, ctrl.lbScaleSig.Peek(), ctrl.lbOffXSig.Peek(), ctrl.lbOffYSig.Peek())
	ctrl.lbSlide.Start(now, delta, ctrl.c.Size().Peek().Width, ctrl.lbLastSrc, partingRect, rCard, ui.Untrack(ctrl.reducedOf))
	ctrl.lbFlight.Settle()
	ctrl.lbAnimSig.Set(false)
	ctrl.lbLastRest = ui.Rect{}
	ctrl.lbSlideSig.Set(ctrl.lbSlide.Active)
	ctrl.lbIdxSig.Set(next)
	ctrl.resetLightboxTransform()
}

func (ctrl *cardController) setLightboxScale(next float32) {
	if ctrl.disposed || math.IsNaN(float64(next)) || math.IsInf(float64(next), 0) {
		return
	}
	if ctrl.lbSlide.Active {
		ctrl.lbSlide.Reset()
		ctrl.lbSlideSig.Set(false)
	}
	clamped := min(cardLBMaxScale, max(cardLBMinScale, next))
	ctrl.lbScaleSig.Set(clamped)
	if clamped <= 1.01 {
		ctrl.lbOffXSig.Set(0)
		ctrl.lbOffYSig.Set(0)
	}
	ctrl.syncLightboxTransform()
}

func (ctrl *cardController) buildCardLightbox() {
	lightbox.View(lightbox.ViewSpec{
		Key:     ctrl.cardKey + "-lb",
		Flight:  &ctrl.lbFlight,
		Slide:   &ctrl.lbSlide,
		Open:    ctrl.lbOpenSig.Get,
		Reduced: ctrl.reducedOf,
		Index:   ctrl.lbIdxSig.Get,
		Count:   func() int { return len(ctrl.stateSig.Get().shots) },
		Scale:   ctrl.lbScaleSig.Get,
		OffsetX: ctrl.lbOffXSig.Get,
		OffsetY: ctrl.lbOffYSig.Get,
		RenderRevision: func() [2]uint64 {
			st := ctrl.stateSig.Get()
			rev1 := ctrl.lbRevSig.Get()
			idx := ctrl.lbIdxSig.Get()
			var bmpStage uint64
			// 因为 lightbox.View 在 ui.Untrack 中调用 ResolveSource，
			// 所以仅在灯箱展开时于此响应式查询当前图原图/缩略图阶段，后台解码完成后自动刷新。
			if ctrl.lbOpenSig.Get() && idx >= 0 && idx < len(st.shots) {
				sh := st.shots[idx]
				if sh.ValidMedia && ctrl.deps.Bitmap != nil {
					fullBmp, fullLoading := ctrl.deps.Bitmap(sh.MediaRef, 0)
					if fullBmp != nil {
						bmpStage = 3
					} else {
						thumbBmp, thumbLoading := ctrl.deps.Bitmap(sh.MediaRef, 800)
						switch {
						case thumbBmp != nil:
							bmpStage = 2
						case fullLoading || thumbLoading:
							bmpStage = 1
						}
					}
				}
			}
			return [2]uint64{st.rev, (rev1 << 2) | bmpStage}
		},
		ResolveSource: func(idx int) (ui.ImageSource, bool, string) {
			st := ctrl.stateSig.Peek()
			if idx < 0 || idx >= len(st.shots) {
				return nil, false, ""
			}
			sh := st.shots[idx]
			title := cardShotTitle(sh)
			if !sh.ValidMedia || ctrl.deps.Bitmap == nil {
				return nil, false, title
			}
			fullBmp, fullLoading := ctrl.deps.Bitmap(sh.MediaRef, 0)
			if fullBmp != nil {
				return fullBmp, false, title
			}
			thumbBmp, thumbLoading := ctrl.deps.Bitmap(sh.MediaRef, 800)
			if thumbBmp != nil {
				return thumbBmp, false, title
			}
			return nil, fullLoading || thumbLoading, title
		},
		FallbackView: func(loading bool, title string) {
			ui.Box().Style(s.Padding(24, 32), theme.StyleOf(ctrl.r, func(cur theme.Palette) s.Attr {
				return s.Of(s.Radius(cur.RCard), s.Background(cur.Float))
			})).Children(func() {
				ui.Text(func() string {
					lm := cardLiveMessages(ctrl.c)
					if loading {
						return lm.CommonLoading()
					}
					return lm.LightboxLoadFailed(title)
				}).Style(
					s.FontSize(theme.FontControl),
					s.TextColor(s.Palette.TextMuted),
				)
			})
		},
		OnRestRectUpdated: func(rest ui.Rect) {
			if ctrl.disposed || ctrl.lbOpenSent || !ctrl.lbOpenSig.Peek() || rest.W <= 0 || rest.H <= 0 {
				return
			}
			ctrl.lbOpenSent = true
			if ctrl.deps.Flight == nil {
				return
			}
			st := ctrl.stateSig.Peek()
			idx := ctrl.lbIdxSig.Peek()
			if idx >= 0 && idx < len(st.shots) {
				sh := st.shots[idx]
				ctrl.deps.Flight(ctrl.cardKey+"-flight-"+sh.ID, sh.MediaRef, ctrl.lbOpenRect, rest, true)
			}
		},
		OnFitScaleChanged: func(fit float32) {
			if !ctrl.disposed && math.Abs(float64(fit-ctrl.lbFitScaleSig.Peek())) > 0.005 {
				ctrl.lbFitScaleSig.Set(fit)
			}
		},
		OnRequestClose: ctrl.closeLightbox,
		OnSetScale:     ctrl.setLightboxScale,
		OnPanDelta: func(dx, dy float32) {
			if ctrl.disposed {
				return
			}
			ctrl.lbOffXSig.Set(ctrl.lbOffXSig.Peek() + dx)
			ctrl.lbOffYSig.Set(ctrl.lbOffYSig.Peek() + dy)
			ctrl.syncLightboxTransform()
		},
		OnResetTransform: ctrl.resetLightboxTransform,
		OnStepIndex:      ctrl.stepLightbox,
		AnimatingSig:     ctrl.lbAnimSig,
		SlidingSig:       ctrl.lbSlideSig,
		LastSource:       &ctrl.lbLastSrc,
		LastRest:         &ctrl.lbLastRest,
		Labels: lightbox.Labels{
			DialogLabel: func() string {
				st := ctrl.stateSig.Get()
				idx := ctrl.lbIdxSig.Get()
				title := ""
				if idx >= 0 && idx < len(st.shots) {
					title = cardShotTitle(st.shots[idx])
				}
				return cardLiveMessages(ctrl.c).LightboxLabel(title)
			},
		},
		RenderChrome: ctrl.buildLightboxChrome,
	})
}
