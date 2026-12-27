// fox_send_show_test.go 在完整应用里验证首页发送后的狐狸演出：草稿转正式会话时不中断、随输入框下落不脱开、
// 正文快碰到时提前让开。
package shell

import (
	"image"
	"math"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
)

// foxAboveInput 返回输入框上方那一带狐狸橙色像素的个数与底边（窗口坐标）。
func foxAboveInput(img *image.RGBA, card ui.Rect) (count int, bottom float64) {
	x0, x1 := int(card.X+card.W/2), int(card.X+card.W)
	for y := max(0, int(card.Y)-150); y < min(img.Bounds().Max.Y, int(card.Y)+12); y++ {
		for x := x0; x < x1; x++ {
			c := img.RGBAAt(x, y)
			if c.A > 200 && c.R >= 210 && c.G >= 95 && c.G <= 165 && c.B <= 95 {
				count++
				bottom = float64(y + 1)
			}
		}
	}
	return count, bottom
}

func sendFromHomeForFox(t *testing.T, height float32, text string) *harness {
	t.Helper()
	h := newHarness(t)
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/a")
	h.replaceTester(func() *ui.Tester { return ui.NewTester(h.app.view, 1240, height) })
	h.app.Signals.Notify(kit.DomainSettings)
	h.settle()
	h.app.ActivePane().EnsureComposer().Input = text
	h.app.Signals.Notify(kit.DomainComposer)
	h.tester.Frame()
	h.tester.Frame()
	h.model.next = make(chan string)
	t.Cleanup(func() { close(h.model.next) })
	label := locales.In("zh-Hans").CommonSend()
	for _, item := range h.tester.AccessAll() {
		if item.Role == ui.RoleButton && item.Name == label && item.Bounds.W > 0 {
			h.tester.ClickAt(ui.Point{X: item.Bounds.X + item.Bounds.W/2, Y: item.Bounds.Y + item.Bounds.H/2})
			return h
		}
	}
	t.Fatalf("找不到发送按钮 %q", label)
	return nil
}

func (h *harness) foxFrame() (count int, bottom float64, card ui.Rect) {
	for {
		select {
		case u := <-h.updates:
			u()
			continue
		default:
		}
		break
	}
	h.tester.Frame()
	card = h.app.ActivePane().EnsureComposer().ComposerHandle.Bounds()
	count, bottom = foxAboveInput(h.tester.Image(), card)
	return count, bottom, card
}

func TestHomeFoxRidesInputDownAndPlaysInRealSession(t *testing.T) {
	h := sendFromHomeForFox(t, 760, "谢谢")
	startY, landedY := float32(0), float32(0)
	for i := range 150 {
		n, bottom, card := h.foxFrame()
		if n < 60 {
			t.Fatalf("第 %d 帧狐狸不见了 (会话 %q)", i, h.app.CurrentID)
		}
		if i == 0 {
			startY = card.Y
		}
		landedY = card.Y
		// 下落的前 0.2 秒双脚不离地，底边必须始终贴着正在移动的输入框。
		if i < 12 && math.Abs(bottom-float64(card.Y)) > 4 {
			t.Fatalf("第 %d 帧狐狸和输入框脱开: 狐狸底 %.0f 输入框顶 %.1f", i, bottom, card.Y)
		}
	}
	if landedY-startY < 60 {
		t.Fatalf("没有覆盖到输入框下落过程: %.1f → %.1f", startY, landedY)
	}
	if h.app.CurrentID == "" {
		t.Fatal("没有覆盖到草稿转正式会话")
	}
}

func TestHomeFoxMakesWayWhenMessageReachesInput(t *testing.T) {
	h := sendFromHomeForFox(t, 600, strings.Repeat("请帮我梳理这份系统设计文档的核心架构与回归验收清单。", 30))
	sawFox := false
	for range 110 {
		n, _, _ := h.foxFrame()
		sawFox = sawFox || n >= 60
	}
	if !sawFox {
		t.Fatal("发送后狐狸应先随输入框落下")
	}
	n, _, card := h.foxFrame()
	bottom := h.app.CurrentView().TranscriptViewport.ContentBottomY
	if gap := card.Y - bottom; gap > 84 {
		t.Fatalf("这条用例需要正文贴近输入框，实际还差 %.0f", gap)
	}
	if n != 0 {
		t.Fatalf("正文已贴近输入框，狐狸应在 2 秒内让开，仍有 %d 像素", n)
	}
}
