// growing_reply_test.go 验证 GrowingReply 平滑追高、裁切不盖住下方兄弟行、离底立刻放开停钟与减弱动效直跳。
package display

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestGrowingReplySmoothClipUnfollowAndReduced(t *testing.T) {
	live := ui.NewSignal(false)
	follow := ui.NewSignal(true)
	reduced := ui.NewSignal(false)
	bodyH := ui.NewSignal(float32(40))
	pinWrites := 0
	var lastPin float32 = -1
	var settled ui.Reader[bool]

	tt := ui.NewTester(func() {
		theme.Bind(theme.NewResolver(func() theme.Target {
			return theme.Target{Reduced: reduced.Get()}
		}))
		ui.Column().Style(s.Width(400), s.Height(500)).Children(func() {
			settled = GrowingReply(GrowingReplySpec{
				Key:           "grow-test",
				Live:          live.Get,
				Follow:        follow.Get,
				Reduced:       reduced.Get,
				ClipOverflow:  true,
				WatchWhenIdle: true,
				OnPinWrite: func(_ string, h float32) {
					pinWrites++
					lastPin = h
				},
				Body: func() ui.Element {
					return ui.Box().Key("grow-inner").Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
						return s.Height(s.Px(bodyH.Get()))
					}))
				},
			})
			ui.Text("waiting-below").Key("below")
		})
	}, 400, 500)
	defer tt.Close()

	// 空闲等待态不启动逐帧循环、不写 pinnedH。
	tt.Frame()
	if pinWrites != 0 || !settled.Peek() {
		t.Fatalf("空闲等待态不应写入高度或处于未就绪态：writes=%d settled=%v", pinWrites, settled.Peek())
	}

	// 启动输出并突然增高 160px：平滑追高、中间帧小于目标高度，且下方兄弟行不被盖住（紧贴当前平滑高度）。
	live.Set(true)
	tt.Frame()
	tt.Frame()
	bodyH.Set(200)
	tt.Frame()
	tt.Advance(32 * time.Millisecond)
	tt.Frame()
	below, ok := tt.Find("waiting-below")
	if !ok {
		t.Fatal("找不到下方兄弟行 waiting-below")
	}
	if lastPin <= 40 || lastPin >= 200 {
		t.Fatalf("追高中段应介于 40..200 之间：lastPin=%.1f writes=%d", lastPin, pinWrites)
	}
	if below.Y < lastPin-1 {
		t.Fatalf("裁切后下方兄弟行不应被内部高度盖住：below.Y=%.1f lastPin=%.1f", below.Y, lastPin)
	}

	// 用户离底：立即放开自然高度 (-1) 且停掉逐帧写入。
	follow.Set(false)
	tt.Frame()
	writesAtUnfollow := pinWrites
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if lastPin != -1 || pinWrites != writesAtUnfollow {
		t.Fatalf("离底后应立即释放自然高度并停钟：lastPin=%.1f before=%d after=%d", lastPin, writesAtUnfollow, pinWrites)
	}

	// 回底后开启减弱动效：直接到位，无逐帧写入。
	reduced.Set(true)
	follow.Set(true)
	bodyH.Set(280)
	tt.Frame()
	writesAtReduced := pinWrites
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if lastPin != -1 || pinWrites != writesAtReduced {
		t.Fatalf("减弱动效时不应逐帧钳制高度：lastPin=%.1f before=%d after=%d", lastPin, writesAtReduced, pinWrites)
	}
	if len(tt.Untracked()) != 0 || len(tt.StaticEffects()) != 0 {
		t.Fatalf("存在响应式诊断异常：untracked=%v staticEffects=%v", tt.Untracked(), tt.StaticEffects())
	}
}
