// chat_fox_yields_test.go 在完整界面里验证：翻看到能点的内容时小狐狸整只让开，身后只是文字时仍露出耳朵和眼睛；一屏高度随窗口变化。
package shell

import (
	"image"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/llm"
)

// foxPixels 数输入框上方那一条里小狐狸独有的橙色像素；测试窗口宽 1600。
func foxPixels(h *harness) int {
	card, ok := h.tester.Find("消息")
	if !ok {
		h.t.Fatalf("找不到输入框：%q", h.tester.Texts())
	}
	img := h.tester.Image()
	k := float32(img.Bounds().Dx()) / 1600
	area := image.Rect(int(card.X*k), int((card.Y-60)*k), int((card.X+card.W)*k), int(card.Y*k))
	n := 0
	for y := area.Min.Y; y < area.Max.Y; y++ {
		for x := area.Min.X; x < area.Max.X; x++ {
			if r, g, b, _ := img.At(x, y).RGBA(); r>>8 > 235 && g>>8 > 120 && g>>8 < 150 && b>>8 > 40 && b>>8 < 80 {
				n++
			}
		}
	}
	return n
}

func openReply(t *testing.T, h *harness, title, reply string) {
	t.Helper()
	now := time.Now().UnixMilli()
	s := seedTestSession(t, h, title, []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "问题"}}, Timestamp: now - 2000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: reply}}, StopReason: llm.StopDone, Timestamp: now - 1000},
	})
	h.app.sessions.OpenSession(s.ID)
	waitSessionLoaded(t, h, s.ID)
	for range 4 {
		h.settle()
	}
}

// scrollChat 把对话往上翻 dy。
func scrollChat(h *harness, dy float32) {
	h.tester.Scroll(ui.Point{X: 960, Y: 360}, 0, -dy)
	for range 4 {
		h.settle()
	}
}

func TestFoxLeavesControlsAloneWhileReading(t *testing.T) {
	rows := strings.Repeat("<Text>这一步说明当前总线的状态，控制部件按先后把授权传下去。</Text>\n<Row><Button do=\"i = i - 1\">上一步</Button><Button do=\"i = i + 1\">下一步</Button></Row>\n", 14)
	block := "```ui\n<State i={0}/>\n<Card title=\"总线仲裁\">\n" + rows + "</Card>\n```\n\n" + strings.Repeat("补充说明。\n\n", 4)
	plain := strings.Repeat("这一段只是文字，讲总线仲裁怎样按先后把授权传给每个设备。\n\n", 40)

	h := newSplitE2EHarness(t)
	openReply(t, h, "只有文字", plain)
	if n := foxPixels(h); n < 40 {
		t.Fatalf("停在底部时小狐狸应坐着，橙色像素 %d", n)
	}
	seated := foxPixels(h)
	scrollChat(h, 400)
	if n := foxPixels(h); n < 20 || n >= seated {
		t.Fatalf("身后只是文字时应缩下去、露出耳朵和眼睛：坐着 %d，现在 %d", seated, n)
	}

	openReply(t, h, "能点的内容", block)
	scrollChat(h, 400)
	if !h.tester.HasText("下一步") {
		t.Fatalf("前置：应翻到按钮附近：%q", h.tester.Texts())
	}
	if n := foxPixels(h); n != 0 {
		t.Fatalf("身后是能点的内容时应整只让开，仍有橙色像素 %d", n)
	}
	scrollChat(h, -4000)
	if n := foxPixels(h); n < 40 {
		t.Fatalf("翻回底部应坐回来，橙色像素 %d", n)
	}
}

func TestVisibleHeightTracksWindow(t *testing.T) {
	h := newSplitE2EHarness(t)
	openReply(t, h, "高度", strings.Repeat("一段文字。\n\n", 30))
	vp := &h.app.Views[h.app.CurrentID].TranscriptViewport
	read := func() float32 { return ui.Untrack(vp.WatchVisibleHeight) }
	tall := read()
	card, _ := h.tester.Find("消息")
	if tall < 500 || tall > card.Y+40 {
		t.Fatalf("应是标题栏到输入框之间的高度：%.0f，输入框在 %.0f", tall, card.Y)
	}
	h.tester.Resize(1600, 700)
	h.settle()
	h.settle()
	if short := read(); short < tall-210 || short > tall-190 {
		t.Fatalf("窗口矮 200 时应跟着变矮：%.0f → %.0f", tall, short)
	}
}
