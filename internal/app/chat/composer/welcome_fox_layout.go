// welcome_fox_layout.go 承载输入框像素狐狸的常量参数、窗格级运行态存取、问候语避让布局与输入光标宽度换算。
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
	welcomeFoxLayerHeight     float32 = float32(88 * pixelfox.DefaultCellSize)
	welcomeFoxLayerPadBottom  float32 = float32(14 * pixelfox.DefaultCellSize)
	welcomeFoxTailMarginRight float64 = pixelfox.DefaultTailMarginRight
	welcomeFoxRefCompWidth    float64 = 690
	welcomeFoxClearancePad    float64 = 2
	welcomeFoxYieldFadeDur    float64 = 0.12
	welcomeFoxInitialIdleSec  float64 = 6.0
	welcomeFoxMaxStepSec      float64 = 0.05
	welcomeFoxMaxCatchupSec   float64 = 0.50
	welcomeFoxSendReducedDur          = 1600 * time.Millisecond
	// 正文底边离输入框不足这么高时，对话页里只做坐姿高度以内的小动作，不拿大道具挡字。
	welcomeFoxSendMessageGap float32 = float32(56 * pixelfox.DefaultCellSize)
	// 正文被输入框压住超过这么多时狐狸往下缩，缩下去的格数刚好露出耳朵和眼睛。
	welcomeFoxDuckBelow float32 = 8
	welcomeFoxDuckCells float64 = 14
	// 露出来的部分底下正好是能点的内容时，再往下缩到整只看不见；多留几格给竖起的耳朵和小动作。
	welcomeFoxHideCells             float64 = pixelfox.SittingHeightCells + 6
	welcomeFoxDuckDur               float64 = 0.22
	welcomeFoxReducedSwapRestoreDur         = 360 * time.Millisecond
	welcomeFoxReducedTypingIdleDur          = 1400 * time.Millisecond
	// 窗口失焦超过该时长后暂停狐狸帧与定时唤醒，让 MyGo 尽快进入空闲归还显存。
	welcomeFoxInactivePause = 10 * time.Second
)

type welcomeFoxRuntime struct {
	ctrl  *pixelfox.Controller
	alpha float64
	// onSent 由当前挂着的狐狸图层登记，发送反应选好后叫它动起来。
	onSent func()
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
			ctrl:  pixelfox.NewController(pixelfox.WithInitialIdleDelay(welcomeFoxInitialIdleSec)),
			alpha: 1,
		}
	}
	if ps == nil {
		return newRT()
	}
	if rt, ok := ps.WelcomeFox.(*welcomeFoxRuntime); ok && rt != nil && rt.ctrl != nil {
		return rt
	}
	rt := newRT()
	ps.WelcomeFox = rt
	return rt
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

// triggerWelcomeFoxSendReaction 在点发送的一刻用纯本地规则选出反应。
// 从首页发出时先随输入框落到对话页底部再演；对话里接着发时原地演，正文挨得近就换成小动作。
// 必须在 SubmitComposer 之后调用，保证选反应不占用发送前的时间。
func triggerWelcomeFoxSendReaction(app *state.App, cp *pane.ChatPane, in pixelfox.SendInput, fromHome bool) (pixelfox.SendCategory, string, bool) {
	if app == nil || cp == nil || cp.IsChild() || cp.IsPopout() {
		return "", "", false
	}
	if !app.Prefs.HomePixelFoxEnabled() || !app.IsActivePane(cp) {
		return "", "", false
	}
	if win := app.WindowForPane(cp); win != nil && win.Intro.FoxHidden() {
		return "", "", false
	}
	ps := app.PaneScopeFor(cp)
	if ps == nil {
		return "", "", false
	}
	rt := ensureWelcomeFoxRuntime(ps)
	rt.ctrl.SetReducedMotion(app.ReduceMotion())
	comp := cp.EnsureComposer()
	var kind pixelfox.SendCategory
	var act string
	if !fromHome && transcriptNearsFox(app, cp, rt.ctrl.Layout().CompY) {
		kind, act = rt.ctrl.SendMessageInput(in)
	} else {
		// 发送后头顶没有问候语，清掉左侧空隙约束，大反应才演得完整。
		if cur := rt.ctrl.Layout(); cur.LeftClearance > 0 {
			cur.LeftClearance, cur.SafeMinX = 0, 0
			rt.ctrl.SetLayout(cur)
		}
		// 对话页可能在 SubmitComposer 里就同步挂好了，那时飞行已从「待起飞」变成「飞行中」，两种都算要下落。
		kind, act = rt.ctrl.BeginSendShow(in, fromHome && (comp.ComposerFlightPending || comp.ComposerFlightActive))
	}
	rt.alpha = 1
	recordWelcomeFoxTrace(rt.ctrl, 1)
	if rt.onSent != nil {
		rt.onSent()
	}
	return kind, act, true
}

// transcriptNearsFox 判断对话正文的底边是否已经挨近狐狸头顶；compY 是输入框上沿的窗口纵坐标。
func transcriptNearsFox(app *state.App, cp *pane.ChatPane, compY float64) bool {
	vp := app.TranscriptViewportFor(cp, app.ViewForPane(cp))
	return vp != nil && vp.ContentBottomY > float32(compY)-welcomeFoxSendMessageGap
}

// prepareWelcomeFoxSend 在提交前记下选反应要用的内容，返回提交后要做的事：确实发出去了才让狐狸演反应。
func prepareWelcomeFoxSend(app *state.App, pc paneComposer, hasPayload bool) (afterSubmit func()) {
	if !hasPayload {
		return func() {}
	}
	in, input, attachments := buildWelcomeFoxSendInput(pc), pc.draft.Input, len(pc.draft.Attachments)
	fromHome := pc.draft.ComposerLastCentered
	return func() {
		sent := pc.draft.ComposerFlightPending || pc.draft.Input != input || len(pc.draft.Attachments) < attachments
		if sent && !isWelcomeFoxLocalSlashCommand(strings.TrimSpace(input)) {
			triggerWelcomeFoxSendReaction(app, pc.cp, in, fromHome)
		}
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

// ---- 往上翻看时缩到输入框后面 ----

// duckTarget 返回该缩下去多少：0 坐好；1 往上翻看、正文压到输入框后面，缩到只露耳朵和眼睛；
// 2 露出来的部分底下正好是按钮、图表这类能点的内容，整只躲到输入框后面。
func (f *homeFox) duckTarget() float64 {
	if f.atHome() || f.flying() {
		return 0
	}
	vp := f.a.app.TranscriptViewportFor(f.pc.cp, f.a.app.ViewForPane(f.pc.cp))
	if vp == nil {
		return 0
	}
	if vp.ContentBelowView <= welcomeFoxDuckBelow && !vp.InlineBlockUnder(f.shownRect(0)) {
		return 0
	}
	if vp.InlineBlockUnder(f.shownRect(1)) {
		return 2
	}
	return 1
}

// shownRect 返回狐狸缩到 duck 时还露在输入框上方的那块地方（窗口坐标）。
func (f *homeFox) shownRect(duck float64) ui.Rect {
	if f.card.W <= 0 {
		return ui.Rect{}
	}
	cell := pixelfox.EffectiveCellSize(pixelfox.DefaultCellSize, f.scale)
	h := float32(math.Max(0, (pixelfox.SittingHeightCells-duck*welcomeFoxDuckCells)*cell))
	return ui.Rect{
		X: float32(f.ctrl.Layout().SeatX() - pixelfox.SitLeftCells*cell), Y: f.card.Y - h,
		W: float32((pixelfox.SitLeftCells + pixelfox.TailRightCells) * cell), H: h,
	}
}

// duckOffset 是缩下去的像素距离，对齐到物理像素，不让像素格糊掉。
func (f *homeFox) duckOffset() float64 {
	if f.duck <= 0 {
		return 0
	}
	ease := func(k float64) float64 { return k * k * (3 - 2*k) }
	cells := ease(math.Min(f.duck, 1)) * welcomeFoxDuckCells
	if f.duck > 1 {
		cells += ease(f.duck-1) * (welcomeFoxHideCells - welcomeFoxDuckCells)
	}
	return math.Round(cells*pixelfox.EffectiveCellSize(pixelfox.DefaultCellSize, f.scale)*f.scale) / f.scale
}

// duckToward 按时间往目标推进一步；减弱动态效果时一步到位。
func (f *homeFox) duckToward(target, dt float64) {
	step := dt / welcomeFoxDuckDur
	if ui.Untrack(f.readRed) {
		step = 2
	}
	f.duck += math.Max(-step, math.Min(step, target-f.duck))
}

// hit 判断指针是否点在露出来的狐狸身上；缩到输入框后面的部分不算。
func (f *homeFox) hit(x, y float64) bool {
	off := f.duckOffset()
	return (off == 0 || y < float64(f.card.Y)) && f.ctrl.HitTest(x, y-off)
}

// foxHitboxState 描述像素狐狸独立点击热区的离散几何边界（相对 composer-card-anchor）。
type foxHitboxState struct {
	active    bool
	fullWidth bool
	right     float32
	w         float32
	h         float32
}

// computeHitbox 计算小狐狸独立点击热区：对话态紧贴 shownRect(duckTarget) 并在 duckTarget==2、
// 禁用或被抑制时隐藏热区，避免全宽 132pt 绘制画布或不可见狐狸进入 MyGo WebViewPlacement.Covers。
func (f *homeFox) computeHitbox() foxHitboxState {
	if f.suppressed() || f.alpha < 0.25 || f.card.W <= 0 {
		return foxHitboxState{}
	}
	if f.atHome() {
		h := float32(math.Ceil(f.ctrl.HeadCenterY() + f.ctrl.HitRadius()))
		return foxHitboxState{active: h > 0.5, fullWidth: true, h: h}
	}
	target := f.duckTarget()
	if target >= 2 {
		return foxHitboxState{}
	}
	cell := pixelfox.EffectiveCellSize(pixelfox.DefaultCellSize, f.scale)
	h := float32(math.Max(0, (pixelfox.SittingHeightCells-target*welcomeFoxDuckCells)*cell))
	if h <= 0.5 {
		return foxHitboxState{}
	}
	lay := f.ctrl.Layout()
	right := float32(math.Max(0, lay.SeatOffsetFromRight-pixelfox.TailRightCells*cell))
	w := float32((pixelfox.SitLeftCells + pixelfox.TailRightCells) * cell)
	return foxHitboxState{active: true, right: right, w: w, h: h}
}

func (f *homeFox) syncHitbox(inDraw bool) {
	if f.hitboxSig == nil {
		return
	}
	next := f.computeHitbox()
	if next == f.hitboxSig.Peek() {
		return
	}
	if inDraw {
		f.c.Post(func() { f.syncHitbox(false) })
		return
	}
	f.hitboxSig.Set(next)
}

// followScroll 在翻页让正文压到或离开狐狸时叫它动起来；减弱动态效果时直接换位置。
func (f *homeFox) followScroll() {
	f.syncHitbox(false)
	if f.duck == f.duckTarget() || f.alpha <= 0.001 || f.frameLoop.Running() {
		return
	}
	if f.paused() {
		f.duck = f.duckTarget()
		f.showNow()
		return
	}
	f.startLoop()
}
