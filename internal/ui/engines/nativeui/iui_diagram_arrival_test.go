// iui_diagram_arrival_test.go 验证流程图生成中不摆临时位置，写完后每一笔都直接画在最终位置上。
package nativeui

import (
	"image"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

const loginDiagram = `<Diagram label="登录流程" steps={true}>
<Node id="start" label="打开登录页" note="进入登录页面"/><Node id="input" label="输入账号密码"/><Node id="check" label="格式正确？" kind="choice"/>
<Node id="verify" label="服务器校验"/><Node id="ok" label="密码正确？" kind="choice"/><Node id="home" label="进入首页"/><Node id="err" label="提示错误"/>
<Edge from="start" to="input"/><Edge from="input" to="check"/><Edge from="check" to="verify" label="是"/><Edge from="check" to="err" label="否"/>
<Edge from="verify" to="ok"/><Edge from="ok" to="home" label="是"/><Edge from="ok" to="err" label="否"/><Edge from="err" to="input" label="重新输入"/>
</Diagram>`

func hints(tt *ui.Tester) int {
	n := 0
	for _, text := range tt.Texts() {
		if text == (Labels{}).withDefaults().Streaming {
			n++
		}
	}
	return n
}

// strayInk 数出 now 里有笔画、而成品同一处及紧邻都是空白的像素。
func strayInk(now, done *image.RGBA) int {
	paper := done.RGBAAt(done.Rect.Max.X-2, done.Rect.Max.Y-2)
	ink := func(img *image.RGBA, x, y int) int {
		if !(image.Point{X: x, Y: y}).In(img.Rect) {
			return 0
		}
		c := img.RGBAAt(x, y)
		return max(int(paper.R)-int(c.R), int(paper.G)-int(c.G), int(paper.B)-int(c.B))
	}
	stray := 0
	for y := now.Rect.Min.Y; y < now.Rect.Max.Y; y++ {
		for x := now.Rect.Min.X; x < now.Rect.Max.X; x++ {
			if ink(now, x, y) < 60 {
				continue
			}
			near := 0
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					near = max(near, ink(done, x+dx, y+dy))
				}
			}
			if near < 20 {
				stray++
			}
		}
	}
	return stray
}

func TestDiagramIsDrawnInPlaceOnceWritten(t *testing.T) {
	done := mountArrival(t, loginDiagram, false).Image()
	live, runes := mountArrival(t, "", true), []rune(loginDiagram)
	for n := 0; n < len(runes)-1; n += 9 {
		live.src.Set(string(runes[:n]))
		live.Advance(16 * time.Millisecond)
		if got := hints(live.Tester); got != 1 {
			t.Fatalf("写到第 %d 个字时应只有一行提示，实际 %d 行", n, got)
		}
		if live.HasText("打开登录页") {
			t.Fatalf("写到第 %d 个字时连线还没写完，不应先把模块摆出来", n)
		}
	}
	const lineTip = 12 // 曲线画到一半时，线头的抗锯齿会多出几个像素；模块挪动则有上百个
	live.src.Set(loginDiagram)
	live.open.Set(false)
	for frame := range 150 {
		live.Advance(16 * time.Millisecond)
		if n := strayInk(live.Image(), done); n > lineTip {
			t.Fatalf("第 %d 帧有 %d 个像素画在了成品没有内容的地方，模块或连线挪动过", frame, n)
		}
	}
	if live.FrameRequested() || chartImagesDiffer(live.Image(), done) {
		t.Fatal("画完后应停止出帧，并与成品一致")
	}
}

func TestDiagramInsideCardShowsOneHint(t *testing.T) {
	half := `<Card title="登录">` + loginDiagram[:strings.Index(loginDiagram, "<Edge")]
	live := mountArrival(t, half, true)
	live.Advance(16 * time.Millisecond)
	if got := hints(live.Tester); got != 1 || !live.HasText("登录") {
		t.Fatalf("卡片标题已显示时，图的位置应有且只有一行提示，实际 %d 行", got)
	}
	live.open.Set(false) // 内容中途断掉，已写出的模块仍要画出来
	live.Advance(2 * time.Second)
	if hints(live.Tester) != 0 || !live.HasText("打开登录页") {
		t.Fatalf("内容断掉后应画出已有的模块：%q", live.Texts())
	}
}
