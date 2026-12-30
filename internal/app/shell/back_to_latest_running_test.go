// back_to_latest_running_test.go 在完整主壳里验证「回到最新」按钮的执行中状态：三点与强调色描边、悬停变回箭头、结束后复原且不再耗帧。
package shell

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/infra/locales"
)

func TestBackToLatestButtonShowsRunningState(t *testing.T) {
	outDir := strings.TrimSpace(os.Getenv("PLUME_BACK_TO_LATEST_DIR"))
	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprintf("dark=%v", dark), func(t *testing.T) {
			h := newHarness(t)
			h.tester.SetDark(dark)
			view := &state.SessionView{Id: "running-chat"}
			for i := range 24 {
				view.Messages = append(view.Messages, &statetranscript.ChatMessage{
					Id: i + 1, Mine: i%2 == 0, Done: true, CreatedAt: time.Now(),
					Text: "用来撑开高度的历史消息，保证对话远超一屏。\n第二行内容继续撑开高度。\n第三行内容。",
				})
			}
			attachTestSessionView(&h.app.App, view.Id, view)
			h.app.CommitActiveSession(view.Id)
			h.app.SyncStageNav()
			h.notifyAll()
			h.settle()
			h.tester.Scroll(ui.Point{X: 760, Y: 320}, 0, -900)
			h.tester.Advance(300 * time.Millisecond)
			btn, ok := h.tester.Find("回到底部")
			if !ok {
				t.Fatal("离底后应出现按钮")
			}
			// 统计按钮内偏蓝（强调色）的像素，区分三点与灰色箭头。
			inner := image.Rect(int(btn.X)+6, int(btn.Y)+6, int(btn.X)+26, int(btn.Y)+26)
			accent := func() int {
				img, n := h.tester.Image(), 0
				for y := inner.Min.Y; y < inner.Max.Y; y++ {
					for x := inner.Min.X; x < inner.Max.X; x++ {
						if p := img.RGBAAt(x, y); int(p.B)-int(p.R) > 60 {
							n++
						}
					}
				}
				return n
			}
			snap := func(name string) {
				if outDir == "" {
					return
				}
				mode := "light"
				if dark {
					mode = "dark"
				}
				h.tester.SetScale(4)
				h.tester.Frame()
				crop := h.tester.Image().SubImage(image.Rect(int(btn.X-24)*4, int(btn.Y-14)*4, int(btn.X+56)*4, int(btn.Y+46)*4))
				h.tester.SetScale(1)
				h.tester.Frame()
				f, err := os.Create(filepath.Join(outDir, "latest-"+mode+"-"+name+".png"))
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
				if err := png.Encode(f, crop); err != nil {
					t.Fatal(err)
				}
			}
			if accent() != 0 {
				t.Fatal("没有在执行时应是普通灰色箭头")
			}
			snap("idle")

			view.Cancel = func() {}
			h.app.SessionSignal(view.Id).BumpRunning()
			h.tester.Frame()
			h.tester.Advance(200 * time.Millisecond)
			if accent() == 0 {
				t.Fatal("执行中应显示强调色三点")
			}
			for i := range 6 {
				snap(fmt.Sprintf("run%d", i))
				h.tester.Advance(230 * time.Millisecond)
			}
			first := pixelSum(h.tester.Image(), inner)
			h.tester.Advance(400 * time.Millisecond)
			if pixelSum(h.tester.Image(), inner) == first {
				t.Fatal("执行中三点应有明暗流动")
			}

			h.tester.MoveTo(ui.Point{X: btn.X + 16, Y: btn.Y + 16})
			h.tester.Frame()
			h.tester.Advance(80 * time.Millisecond)
			snap("hover-mid")
			h.tester.Advance(200 * time.Millisecond)
			if accent() != 0 {
				t.Fatal("悬停时应连回箭头，不再显示三点")
			}
			snap("hover")
			h.tester.Advance(900 * time.Millisecond)
			if tip := locales.In("zh-Hans").ChatScrollRunning(); !h.tester.HasText(tip) {
				t.Fatalf("悬停提示应为 %q，画面=%q", tip, h.tester.Texts())
			}
			h.tester.MoveTo(ui.Point{X: 760, Y: 200})
			h.tester.Advance(300 * time.Millisecond)

			view.Cancel = nil
			h.app.SessionSignal(view.Id).BumpRunning()
			h.tester.Frame()
			h.tester.Advance(300 * time.Millisecond)
			if accent() != 0 {
				t.Fatal("执行结束后应变回普通箭头")
			}
		})
	}
}

func pixelSum(img *image.RGBA, r image.Rectangle) int {
	sum := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			p := img.RGBAAt(x, y)
			sum += int(p.R)*3 + int(p.G)*5 + int(p.B)*7
		}
	}
	return sum
}
