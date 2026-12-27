// welcome_fox_layout.go 承载首页像素狐狸的常量参数、窗格级运行态存取、问候语避让布局与输入光标宽度换算。
package composer

import (
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
	"plume/internal/ui/atoms/mascot/pixelfox"
)

const (
	// 图层高度按当前默认格宽动态留足顶部小道具与跳跃空间（约 88 格 = 132pt），不裁切感叹号/灯泡/拱光。
	welcomeFoxLayerHeight           float32 = float32(88 * pixelfox.DefaultCellSize)
	welcomeFoxLayerPadBottom        float32 = float32(14 * pixelfox.DefaultCellSize)
	welcomeFoxTailMarginRight       float64 = pixelfox.DefaultTailMarginRight
	welcomeFoxRefCompWidth          float64 = 690
	welcomeFoxClearancePad          float64 = 2
	welcomeFoxYieldFadeDur          float64 = 0.12
	welcomeFoxInitialIdleSec        float64 = 6.0
	welcomeFoxMaxStepSec            float64 = 0.05
	welcomeFoxMaxCatchupSec         float64 = 0.50
	welcomeFoxSendReducedDur                = 1600 * time.Millisecond
	welcomeFoxSendMessageGap        float32 = float32(56 * pixelfox.DefaultCellSize)
	welcomeFoxReducedSwapRestoreDur         = 360 * time.Millisecond
	welcomeFoxReducedTypingIdleDur          = 1400 * time.Millisecond
)

type welcomeFoxRuntime struct {
	ctrl              *pixelfox.Controller
	alpha             float64
	farewellArmed     bool
	farewellStart     time.Time
	farewellUntil     time.Time
	farewellCategory  pixelfox.SendCategory
	farewellAction    string
	farewellReduced   bool
	farewellView      *state.SessionView
	farewellActiveSig *ui.Signal[bool]
	wakeLoop          func()
}

func welcomeFoxRuntimeFor(app *state.App, cp *pane.ChatPane) *welcomeFoxRuntime {
	if app == nil || cp == nil {
		return nil
	}
	ps := app.PaneScopeFor(cp)
	if ps == nil {
		return nil
	}
	rt, _ := ps.WelcomeFox.(*welcomeFoxRuntime)
	return rt
}

func welcomeFoxControllerFor(app *state.App, cp *pane.ChatPane) *pixelfox.Controller {
	if rt := welcomeFoxRuntimeFor(app, cp); rt != nil {
		return rt.ctrl
	}
	return nil
}

func welcomeFoxAlphaFor(app *state.App, cp *pane.ChatPane) float64 {
	if rt := welcomeFoxRuntimeFor(app, cp); rt != nil {
		return rt.alpha
	}
	return 0
}

func ensureWelcomeFoxRuntime(ps *state.PaneScope) *welcomeFoxRuntime {
	newRT := func() *welcomeFoxRuntime {
		return &welcomeFoxRuntime{
			ctrl:              pixelfox.NewController(pixelfox.WithInitialIdleDelay(welcomeFoxInitialIdleSec)),
			alpha:             1,
			farewellActiveSig: ui.NewSignal(false),
		}
	}
	if ps == nil {
		return newRT()
	}
	if rt, ok := ps.WelcomeFox.(*welcomeFoxRuntime); ok && rt != nil && rt.ctrl != nil {
		if rt.farewellActiveSig == nil {
			rt.farewellActiveSig = ui.NewSignal(false)
		}
		return rt
	}
	rt := newRT()
	ps.WelcomeFox = rt
	return rt
}

func clearWelcomeFoxFarewell(rt *welcomeFoxRuntime) {
	if rt == nil {
		return
	}
	rt.disarmFarewell()
	if rt.farewellActiveSig != nil && rt.farewellActiveSig.Peek() {
		rt.farewellActiveSig.Set(false)
	}
}

// clearWelcomeFoxFarewellInBuild 供组件构建期调用：构建体内不能同步写信号，所以状态当场作废、信号挪到帧外关。
func clearWelcomeFoxFarewellInBuild(c *ui.Context, rt *welcomeFoxRuntime) {
	if rt == nil {
		return
	}
	rt.disarmFarewell()
	c.Post(func() {
		// 等到帧外时用户可能已经又发了一条，那次演出不能被这里关掉。
		if !rt.farewellArmed {
			clearWelcomeFoxFarewell(rt)
		}
	})
}

func (rt *welcomeFoxRuntime) disarmFarewell() {
	rt.farewellArmed = false
	rt.farewellStart = time.Time{}
	rt.farewellUntil = time.Time{}
	rt.farewellView = nil
}

func buildWelcomeFoxSendInput(pc paneComposer) pixelfox.SendInput {
	imgCount := 0
	for _, att := range pc.draft.Attachments {
		if att.IsImage {
			imgCount++
		}
	}
	return pixelfox.SendInput{
		Text:            pc.draft.Input,
		AttachmentCount: len(pc.draft.Attachments),
		ImageCount:      imgCount,
	}
}

// isWelcomeFoxLocalSlashCommand 判断输入是否为不进入对话态的本地管理命令，避免误触发送大反应。
func isWelcomeFoxLocalSlashCommand(trimmed string) bool {
	if trimmed == "" || trimmed[0] != '/' {
		return false
	}
	lower := strings.ToLower(trimmed)
	for _, cmd := range []string{"/clear", "/commands", "/compact"} {
		if lower == cmd || strings.HasPrefix(lower, cmd+" ") || strings.HasPrefix(lower, cmd+"\t") {
			return true
		}
	}
	return false
}

// triggerWelcomeFoxSendReaction 在首页点发送的一刻用纯本地规则选出反应，并让狐狸随输入框一起留到对话页演完。
// 必须在 SubmitComposer 之后调用，保证选反应不占用发送前的时间。
func triggerWelcomeFoxSendReaction(app *state.App, cp *pane.ChatPane, in pixelfox.SendInput) (pixelfox.SendCategory, string, bool) {
	if app == nil || cp == nil || cp.IsChild() || cp.IsPopout() {
		return "", "", false
	}
	if !app.Prefs.HomePixelFoxEnabled() || !app.IsActivePane(cp) {
		return "", "", false
	}
	if win := app.WindowForPane(cp); win != nil && win.Intro.FoxSuppressed() {
		return "", "", false
	}
	ps := app.PaneScopeFor(cp)
	if ps == nil {
		return "", "", false
	}
	rt := ensureWelcomeFoxRuntime(ps)
	// 发送后即刻切入对话页底部，不再有首页问候语遮挡；清零左侧问候语空隙约束，保证八类大反应完整呈现。
	curLayout := rt.ctrl.Layout()
	if curLayout.LeftClearance > 0 {
		curLayout.LeftClearance = 0
		curLayout.SafeMinX = 0
		rt.ctrl.SetLayout(curLayout)
	}
	reduced := app.ReduceMotion()
	rt.ctrl.SetReducedMotion(reduced)
	// 对话页可能在 SubmitComposer 里就同步挂好了，那时飞行已从「待起飞」变成「飞行中」，两种都算要下落。
	comp := cp.EnsureComposer()
	kind, act := rt.ctrl.BeginSendShow(in, comp.ComposerFlightPending || comp.ComposerFlightActive)
	rt.farewellArmed = true
	rt.farewellStart = time.Time{}
	rt.farewellUntil = time.Time{}
	rt.farewellCategory = kind
	rt.farewellAction = act
	rt.farewellReduced = reduced
	rt.farewellView = nil
	rt.alpha = 1
	if rt.farewellActiveSig != nil {
		rt.farewellActiveSig.Set(true)
	}
	recordWelcomeFoxTrace(rt.ctrl, 1)
	return kind, act, true
}

// prepareWelcomeFoxSend 在提交前记下选反应要用的内容，返回提交后要做的事：首页确实发出去了才让狐狸演反应。
// 对话页里接着发送时没有新反应，只让还没演完的狐狸提前收尾。
func prepareWelcomeFoxSend(app *state.App, pc paneComposer, hasPayload bool) (afterSubmit func()) {
	if !hasPayload {
		return func() {}
	}
	if !pc.draft.ComposerLastCentered {
		dismissWelcomeFoxSendShow(app, pc.cp)
		return func() {}
	}
	in, input, attachments := buildWelcomeFoxSendInput(pc), pc.draft.Input, len(pc.draft.Attachments)
	return func() {
		sent := pc.draft.ComposerFlightPending || pc.draft.Input != input || len(pc.draft.Attachments) < attachments
		if sent && !isWelcomeFoxLocalSlashCommand(strings.TrimSpace(input)) {
			triggerWelcomeFoxSendReaction(app, pc.cp, in)
		}
	}
}

// dismissWelcomeFoxSendShow 在用户接着发下一条时让还没演完的狐狸提前收尾。
func dismissWelcomeFoxSendShow(app *state.App, cp *pane.ChatPane) {
	if rt := welcomeFoxRuntimeFor(app, cp); rt != nil && rt.farewellArmed {
		rt.ctrl.LeaveSendShow()
	}
}

// computeWelcomeFoxLayout 根据输入框、问候语的实时窗口矩形及渲染缩放计算狐狸布局与左侧空隙，
// 并判断是否因极窄屏碰撞而必须让位。
func computeWelcomeFoxLayout(cardRect, greetRect, subRect ui.Rect, scale float64) (pixelfox.Layout, bool) {
	if scale <= 0 {
		scale = 1
	}
	cw := float64(cardRect.W)
	if cw <= 0 {
		cw = welcomeFoxRefCompWidth
	}
	ch := float64(cardRect.H)
	if ch <= 0 {
		ch = 86
	}
	effCell := pixelfox.EffectiveCellSize(pixelfox.DefaultCellSize, scale)
	// 默认坐姿尾巴右缘距输入框右边缘保持 44pt，极窄屏微调时保证尾巴不伸出输入框右缘。
	baseSeatOffset := welcomeFoxTailMarginRight + float64(pixelfox.TailRightCells)*effCell
	minSeatOffset := float64(pixelfox.TailRightCells)*effCell + 8
	seatOffset := baseSeatOffset
	if cw < 560 {
		seatOffset = math.Max(minSeatOffset, baseSeatOffset*(cw/welcomeFoxRefCompWidth))
	}
	layout := pixelfox.Layout{
		CompX:               float64(cardRect.X),
		CompY:               float64(cardRect.Y),
		CompW:               cw,
		CompH:               ch,
		SeatOffsetFromRight: seatOffset,
		CellSize:            pixelfox.DefaultCellSize,
		Scale:               scale,
	}

	// 检查问候语与可选副标题是否落入狐狸活动垂直带；若相交则按实际格宽填写精确左侧空隙与安全左边界。
	avoidRight := 0.0
	hasAvoid := false
	foxHeadHeight := float64(pixelfox.SittingHeightCells+8) * effCell
	foxTop := float64(cardRect.Y) - foxHeadHeight
	foxBottom := float64(cardRect.Y) + 4
	considerAvoid := func(r ui.Rect) {
		if r.W <= 0 || r.H <= 0 {
			return
		}
		if float64(r.Y+r.H) > foxTop && float64(r.Y) < foxBottom {
			right := float64(r.X + r.W)
			if !hasAvoid || right > avoidRight {
				avoidRight = right
				hasAvoid = true
			}
		}
	}
	considerAvoid(greetRect)
	considerAvoid(subRect)

	if hasAvoid {
		sitMinGap := float64(pixelfox.SitLeftCells)*effCell + 4
		minSafeSeat := avoidRight + sitMinGap
		if layout.SeatX() < minSafeSeat {
			// 在不越出输入框右缘的范围内尝试靠右微调。
			tightestOffset := float64(cardRect.X) + cw - minSafeSeat
			if tightestOffset < minSeatOffset {
				return layout, true
			}
			layout.SeatOffsetFromRight = math.Min(seatOffset, tightestOffset)
		}
		layout.LeftClearance = math.Max(0, layout.SeatX()-avoidRight-welcomeFoxClearancePad)
		layout.SafeMinX = avoidRight + float64(pixelfox.RunLeftCells)*effCell + 4
	}
	return layout, false
}

func resolveWelcomeFoxOverlayClipTop(aboveRef *ui.Element, acOpen bool, cardRect ui.Rect) float32 {
	clipTop := float32(0)
	if aboveRef != nil && aboveRef.Valid() {
		if ar := aboveRef.Bounds(); ar.H > 0.5 && ar.W > 0 {
			// 批准条/设置条处于入场半透明或圆角期时，直接裁净其矩形覆盖范围，确保零像素透出。
			clipTop = max(clipTop, float32(math.Ceil(float64(ar.Y+ar.H+1))))
		}
	}
	if acOpen && cardRect.W > 0 {
		// 斜杠/提及补全浮层锚定在输入框上沿上方，整像素向上取整裁净浮层底缘以防亚像素透穿。
		clipTop = max(clipTop, float32(math.Ceil(float64(cardRect.Y-2))))
	}
	return clipTop
}

// watchIntroHandoff 监听 3D 开场落地与淡出完成：落地前锁静坐姿态且完全不透明，淡出完才放开接日常灵性。
func (f *homeFox) watchIntroHandoff() {
	if f.win == nil {
		return
	}
	watchChange(f.win.Intro.WatchLanding, func(_, _ uint64) {
		if f.introHidden.Peek() {
			return
		}
		f.ctrl.PrepareIntroHandoff()
		f.setAlpha(f.targetAlpha())
		recordWelcomeFoxTrace(f.ctrl, f.alpha)
		f.repaint()
	})
	watchChange(f.win.Intro.WatchFadeDone, func(_, _ uint64) {
		f.ctrl.ReleaseIntroHandoff()
		f.lastTick = f.c.Now()
		recordWelcomeFoxTrace(f.ctrl, f.alpha)
		f.repaint()
		if !f.suppressed() && f.alpha > 0.001 {
			f.resume()
		}
	})
}

func resolveTypingCaretWidth(pc paneComposer, cardRect ui.Rect) float64 {
	doc := pc.draft.ComposerField.EnsureDoc()
	if cr, ok := doc.CaretRect(); ok {
		if ed := pc.draft.ComposerField.Editor(); ed.Valid() && cardRect.W > 0 {
			w := float64(ed.Bounds().X+cr.X) - (float64(cardRect.X) + 24)
			if w < 0 {
				w = 0
			}
			return w
		}
		return math.Max(0, float64(cr.X))
	}
	return math.Max(0, float64(len([]rune(pc.draft.Input)))*8.0)
}
