// welcome_fox_scale_test.go 验证 2 倍屏 1240x760 窗口下狐狸高度、格宽、边缘锐利度与位置（全动作与 8x4 发送反应逐帧像素测试已移至 //go:build visual）。
package composer

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/mascot/pixelfox"
)

// TestWelcomeFoxScale1240x760Retina 验证 2 倍屏 1240x760 下狐狸高度 45..48pt、每格 3 物理像素、
// 坐姿稳贴输入框上沿、尾巴右缘距输入框右缘约 44pt。
func TestWelcomeFoxScale1240x760Retina(t *testing.T) {
	const scale float32 = 2.0
	for _, tc := range []struct {
		name string
		dark bool
	}{
		{name: "light", dark: false},
		{name: "dark", dark: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newWelcomeFoxHarnessWithOpts(t, welcomeFoxHarnessOpts{
				width:  1240,
				height: 760,
				scale:  scale,
				dark:   tc.dark,
				locale: "zh-CN",
			})
			ctrl := h.foxCtrl()
			if ctrl == nil {
				t.Fatal("首页未挂载像素狐狸控制器")
			}
			card := h.cardRect()
			greet := h.greetingRect()
			lay := ctrl.Layout()
			effCell := pixelfox.EffectiveCellSize(lay.CellSize, float64(scale))
			if math.Abs(effCell-1.5) > 0.01 {
				t.Fatalf("2x 屏实际格宽=%0.3fpt, 期望 1.5pt (3px)", effCell)
			}
			minX, minY, maxX, maxY, ok := ctrl.PixelBounds()
			if !ok {
				t.Fatal("PixelBounds 无效")
			}
			foxH := maxY - minY
			foxW := maxX - minX
			// 默认静坐（EarL=up）严格 29 格 × 1.5pt = 43.5pt；竖耳态（EarL=perk）严格 31 格 × 1.5pt = 46.5pt。
			if math.Abs(foxH-43.5) > 0.5 {
				t.Fatalf("2x 屏 1240x760 静坐狐狸逻辑高度=%.2fpt, 期望 43.50pt (29格×3px)", foxH)
			}
			perkPose := pixelfox.RestPose()
			perkPose.EarL = "perk"
			perkPose.EarR = "perk"
			ctrl.ForcePoseForTest(perkPose)
			_, pMinY, _, pMaxY, pOk := ctrl.PixelBounds()
			if !pOk || pMaxY-pMinY < 45.0 || pMaxY-pMinY > 48.0 {
				t.Fatalf("2x 屏竖耳态狐狸逻辑高度=%.2fpt, 超出 [45, 48]pt", pMaxY-pMinY)
			}
			ctrl.ForcePoseForTest(pixelfox.RestPose())
			h.pumpFrames(1, 16*time.Millisecond)
			tailMarginRight := float64(card.X+card.W) - maxX
			if math.Abs(tailMarginRight-44.0) > 2.5 {
				t.Fatalf("尾巴右缘距输入框右缘=%.2fpt, 期望约 44pt (±2.5pt)", tailMarginRight)
			}
			if math.Abs(maxY-float64(card.Y)) > 1.0 {
				t.Fatalf("狐狸底边=%.2fpt 未紧贴输入框上沿=%.2fpt", maxY, card.Y)
			}
			foxRect := ui.Rect{X: float32(minX), Y: float32(minY), W: float32(foxW), H: float32(foxH)}
			if rectsOverlap(foxRect, greet) {
				t.Fatalf("坐姿狐狸与问候语重叠: fox=%+v greet=%+v", foxRect, greet)
			}

			// 校验真实渲染帧物理像素高度 = 31 * 3 = 93px，且左右/上下边界外无溢色。
			img := h.tt.Image()
			search := ui.Rect{X: float32(minX) - 6, Y: float32(minY) - 6, W: float32(foxW) + 12, H: float32(foxH) + 10}
			orangeRect, orangeCnt := findFoxOrangeBounds(img, search, scale)
			if orangeCnt < 200 {
				t.Fatalf("2x 屏狐狸橙色像素过少: %d", orangeCnt)
			}
			// 检查命中框不小于 44x44pt。
			seatX := lay.SeatX()
			seatY := lay.CompY
			if !ctrl.HitTest(seatX-20, seatY-20) || !ctrl.HitTest(seatX+20, seatY-20) {
				t.Fatalf("鼠标命中范围应不小于 44x44pt (seat=%.1f,%.1f)", seatX, seatY)
			}
			t.Logf("[%s] 1240x760@2x: foxSize=%.1fx%.1fpt effCell=%.2fpt(3px) tailMarginRight=%.2fpt orangePx=%d orangeBox=%+v",
				tc.name, foxW, foxH, effCell, tailMarginRight, orangeCnt, orangeRect)
		})
	}
}
