// reply_actions_hover_test.go 在真实壳下验证主对话最后一轮回复的操作行改为悬停才显示且下方内容零跳动；
// 设置 PLUME_DUMP_HOVER_SHOTS 时输出悬停前后关键帧 PNG（主对话浅色）。
package shell

import (
	"image"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func actionRectInk(img image.Image, rect ui.Rect) int {
	ref := img.At(int(rect.X-12), int(rect.Y+rect.H/2))
	rr, rg, rb, _ := ref.RGBA()
	absInt := func(v int) int {
		if v < 0 {
			return -v
		}
		return v
	}
	n := 0
	for y := int(rect.Y) + 2; y < int(rect.Y+rect.H)-2; y++ {
		for x := int(rect.X) + 2; x < int(rect.X+rect.W)-2; x++ {
			cr, cg, cb, _ := img.At(x, y).RGBA()
			n += max(absInt(int(cr>>8)-int(rr>>8)), absInt(int(cg>>8)-int(rg>>8)), absInt(int(cb>>8)-int(rb>>8)))
		}
	}
	return n
}

func TestReplyActionsLastRoundHoverAndShots(t *testing.T) {
	shotDir := strings.TrimSpace(os.Getenv("PLUME_DUMP_HOVER_SHOTS"))

	t.Run("main-chat-light", func(t *testing.T) {
		h, _, m := setupParityMainChat(t, false)
		h.app.Prefs.SetReduceMotion("off")
		h.notifyAll()
		h.tester.MoveTo(ui.Point{X: 10, Y: 10})
		for range 16 {
			h.tester.Advance(16 * time.Millisecond)
			h.tester.Frame()
		}
		copyRect, ok := findMainLastCopy(h.tester, m.CommonCopy())
		if !ok {
			t.Fatal("主对话找不到最后一轮复制按钮")
		}
		replyRect, ok := h.tester.Find("正文走主对话的 Markdown")
		if !ok {
			t.Fatalf("找不到主对话最后一轮回复正文：%q", h.tester.Texts())
		}
		compTopBefore := h.app.ActivePane().EnsureComposer().ComposerHandle.Bounds().Y
		if ink := actionRectInk(h.tester.Image(), copyRect); ink != 0 {
			t.Fatalf("主对话最后一轮未悬停时操作行应隐藏，ink=%d", ink)
		}
		if shotDir != "" {
			dumpMenuShot(t, shotDir, "main-idle-light", h.tester)
		}

		h.tester.MoveTo(replyRect.Center())
		for range 16 {
			h.tester.Advance(16 * time.Millisecond)
			h.tester.Frame()
		}
		if ink := actionRectInk(h.tester.Image(), copyRect); ink == 0 {
			t.Fatal("主对话最后一轮悬停后操作行应可见")
		}
		if compTopAfter := h.app.ActivePane().EnsureComposer().ComposerHandle.Bounds().Y; compTopAfter != compTopBefore {
			t.Fatalf("主对话最后一轮悬停前后输入框纵坐标不应变化：%.2f→%.2f", compTopBefore, compTopAfter)
		}
		if shotDir != "" {
			dumpMenuShot(t, shotDir, "main-hover-light", h.tester)
		}
	})
}
