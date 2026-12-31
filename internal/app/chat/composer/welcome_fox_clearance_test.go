// welcome_fox_clearance_test.go 提供首页小狐狸问候语像素比对辅助函数，并验证动作途中缩窄窗口的即时打断回座（高成本多场景逐帧扫图已移至 //go:build visual）。
package composer

import (
	"image"
	"image/color"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/ui/atoms/mascot/pixelfox"
)

func cropRectRGBA(img *image.RGBA, r ui.Rect, scale float32) *image.RGBA {
	if img == nil {
		return nil
	}
	b := img.Bounds()
	x0 := max(b.Min.X, int(math.Floor(float64(r.X*scale))))
	y0 := max(b.Min.Y, int(math.Floor(float64(r.Y*scale))))
	x1 := min(b.Max.X, int(math.Ceil(float64((r.X+r.W)*scale))))
	y1 := min(b.Max.Y, int(math.Ceil(float64((r.Y+r.H)*scale))))
	if x1 <= x0 || y1 <= y0 {
		return nil
	}
	out := image.NewRGBA(image.Rect(0, 0, x1-x0, y1-y0))
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			out.SetRGBA(x-x0, y-y0, img.RGBAAt(x, y))
		}
	}
	return out
}

func countDiffPixelsInRect(img *image.RGBA, r ui.Rect, scale float32, baseline *image.RGBA) (int, int) {
	if img == nil || baseline == nil {
		return 0, 0
	}
	cur := cropRectRGBA(img, r, scale)
	if cur == nil || cur.Bounds() != baseline.Bounds() {
		return -1, 0
	}
	diffCnt := 0
	maxChDiff := 0
	b := cur.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			a := cur.RGBAAt(x, y)
			c := baseline.RGBAAt(x, y)
			d := maxRGBADiff(a, c)
			if d > 2 {
				diffCnt++
				if d > maxChDiff {
					maxChDiff = d
				}
			}
		}
	}
	return diffCnt, maxChDiff
}

// pixelSampleEvery 是整窗像素比对的抽帧间隔。拍一张 2 倍整窗图要几十毫秒，逐帧拍会让整包测试跑上几分钟；
// 狐狸的边界框仍逐帧检查，抽帧只用来发现边界框没算进去的道具和粒子。
const pixelSampleEvery = 16

// greetingGuard 抽帧比对问候语矩形与没有狐狸时的基准图。
type greetingGuard struct {
	h       *welcomeFoxHarness
	ctrl    *pixelfox.Controller
	greet   ui.Rect
	scale   float32
	base    *image.RGBA
	lastSig uint64
	changed int
}

// diff 返回当前帧问候语内的差异像素数与最大通道差，狐狸画面每变化 pixelSampleEvery 次才拍一张；
// 竞态检测构建只为查数据竞争，像素比对留给常规构建。
func (g *greetingGuard) diff() (int, int) {
	if raceDetectorEnabled {
		return 0, 0
	}
	sig := g.ctrl.VisualSignature()
	if sig == g.lastSig {
		return 0, 0
	}
	g.lastSig = sig
	if g.changed++; g.changed%pixelSampleEvery != 1 {
		return 0, 0
	}
	return countDiffPixelsInRect(g.h.tt.Image(), g.greet, g.scale, g.base)
}

func maxRGBADiff(a, b color.RGBA) int {
	d := absIntDiff(int(a.R), int(b.R))
	if v := absIntDiff(int(a.G), int(b.G)); v > d {
		d = v
	}
	if v := absIntDiff(int(a.B), int(b.B)); v > d {
		d = v
	}
	if v := absIntDiff(int(a.A), int(b.A)); v > d {
		d = v
	}
	return d
}

func absIntDiff(a, b int) int {
	if a < b {
		return b - a
	}
	return a - b
}

// captureGreetingBaseline 临时抑制狐狸，采下问候语矩形内纯粹的文字与背景基准像素。
func (h *welcomeFoxHarness) captureGreetingBaseline(scale float32) (*image.RGBA, ui.Rect) {
	greet := h.greetingRect()
	prevRed := h.reducedSig.Peek()
	h.reducedSig.Set(true)
	intro := &h.app.MainWindow().Intro
	intro.SetFoxSuppressed(true)
	h.pumpFrames(4, 16*time.Millisecond)

	base := cropRectRGBA(h.tt.Image(), greet, scale)

	intro.SetFoxSuppressed(false)
	h.pumpFrames(4, 16*time.Millisecond)
	h.reducedSig.Set(prevRed)
	h.pumpFrames(4, 16*time.Millisecond)
	return base, greet
}

// TestWelcomeFoxStaysAwayBeforeDebut 验证开场还没播成时首页和发送反应都不出现小狐狸，登场后恢复。
func TestWelcomeFoxStaysAwayBeforeDebut(t *testing.T) {
	h := newWelcomeFoxHarness(t, 1180, 800, false)
	h.sidebarSig.Set(kit.SidebarDefaultWidth)
	intro := &h.app.MainWindow().Intro
	intro.SetDebutPending(true)
	h.pumpFrames(12, 16*time.Millisecond)
	if cnt := h.foxOrangeCountNearCard(); cnt != 0 {
		t.Fatalf("还没登场时首页不应出现小狐狸: orange=%d", cnt)
	}
	if _, act, ok := triggerWelcomeFoxSendReaction(h.app, h.cp, pixelfox.SendInput{Text: "你好"}, true); ok {
		t.Fatalf("还没登场时发送也不应演反应，实际=%q", act)
	}
	intro.SetDebutPending(false)
	h.pumpFrames(16, 16*time.Millisecond)
	if cnt := h.foxOrangeCountNearCard(); cnt < 80 {
		t.Fatalf("登场后首页应显示小狐狸: orange=%d", cnt)
	}
}

// TestWelcomeFoxMidActionNarrowInterruptsToSit 验证动作播放途中窗口变窄、空隙不足时立即打断并平滑回到坐姿，不压问候语。
func TestWelcomeFoxMidActionNarrowInterruptsToSit(t *testing.T) {
	const scale float32 = 2.0
	for _, actName := range []string{"chase", "patrol"} {
		t.Run(actName, func(t *testing.T) {
			h := newWelcomeFoxHarnessWithOpts(t, welcomeFoxHarnessOpts{
				width:           1400,
				height:          800,
				scale:           scale,
				locale:          "zh-CN",
				initialSidebarW: 0,
			})
			ctrl := h.foxCtrl()
			if !ctrl.Play(actName) {
				t.Fatalf("宽屏 1400 下应能播放 %s", actName)
			}
			// 推进至动作中段（chase 翻身甩尾 / patrol 奔跑偏离座位），核对真实经过的动作时间。
			reachedMid := false
			for f := 0; f < 40; f++ {
				h.tt.Advance(16 * time.Millisecond)
				h.tt.Frame()
				if act, el := ctrl.Action(); act == actName && el >= 0.85 {
					reachedMid = true
					break
				}
			}
			if !reachedMid {
				act, el := ctrl.Action()
				t.Fatalf("未能到达 %s 中段: act=%q el=%.3f", actName, act, el)
			}

			// 突然展开侧栏并把窗口缩窄到 720（中文问候语下空隙缩至约 32pt，放得下 21pt 坐姿但放不下 42pt 的 chase/patrol）。
			h.sidebarSig.Set(kit.SidebarDefaultWidth)
			h.tt.Resize(720, 800)
			h.pumpFrames(2, 16*time.Millisecond)

			if act, _ := ctrl.Action(); act == actName {
				t.Fatalf("窗口变窄至 720+侧栏后，超空隙的 %s 动作未被立即打断 (clearance=%.1fpt)", actName, ctrl.Layout().LeftClearance)
			}
			baseGreet, greet := h.captureGreetingBaseline(scale)
			guard := &greetingGuard{h: h, ctrl: ctrl, greet: greet, scale: scale, base: baseGreet}
			for f := 0; f < 30; f++ {
				h.tt.Advance(16 * time.Millisecond)
				h.tt.Frame()
				if minX, minY, maxX, maxY, ok := ctrl.PixelBounds(); ok {
					foxRect := ui.Rect{X: float32(minX), Y: float32(minY), W: float32(maxX - minX), H: float32(maxY - minY)}
					if rectsOverlap(foxRect, greet) {
						t.Fatalf("中途变窄打断 %s 后第 %d 帧 PixelBounds 与问候语重叠: fox=%+v greet=%+v", actName, f, foxRect, greet)
					}
				}
				if diffCnt, maxCh := guard.diff(); diffCnt != 0 {
					t.Fatalf("中途变窄打断 %s 后第 %d 帧问候语出现像素侵入: diff=%d maxCh=%d", actName, f, diffCnt, maxCh)
				}
			}
			// 确认最终稳稳回到座位。
			fx, _, _ := ctrl.Pos()
			if math.Abs(fx-ctrl.Layout().SeatX()) > 1.0 {
				t.Fatalf("打断 %s 后未平滑回到座位: fx=%.1f seatX=%.1f", actName, fx, ctrl.Layout().SeatX())
			}
			t.Logf("mid-action narrow interrupt (%s) ok: card=%+v greet=%+v clearance=%.1fpt",
				actName, h.cardRect(), greet, ctrl.Layout().LeftClearance)
		})
	}
}
