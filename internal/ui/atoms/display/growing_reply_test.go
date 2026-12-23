// growing_reply_test.go 验证 GrowingReply 平滑追高、裁切不盖住下方兄弟行、离底立刻放开停钟与减弱动效直跳。
package display

import (
	"fmt"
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

func TestGrowingReplyEdgeFadeAnd500Lines(t *testing.T) {
	// 1. 短内容验证展开途中底边存在渐隐过渡，追平后完全恢复实心。
	live := ui.NewSignal(true)
	bodyH := ui.NewSignal(float32(60))
	var settled ui.Reader[bool]
	tt := ui.NewTester(func() {
		theme.Bind(theme.NewResolver(func() theme.Target { return theme.Target{} }))
		ui.Column().Style(s.Width(320), s.Height(320), s.Background(s.Hex("#ffffff"))).Children(func() {
			settled = GrowingReply(GrowingReplySpec{
				Key:          "fade-short",
				Live:         live.Get,
				ClipOverflow: true,
				FadeBg:       func(theme.Palette) s.Color { return s.Hex("#ffffff") },
				Body: func() ui.Element {
					return ui.Box().Key("fade-body").Style(s.Width(s.Fill), s.Background(s.Hex("#111111")), s.Dynamic(func() s.Attr {
						return s.Height(s.Px(bodyH.Get()))
					}))
				},
			})
		})
	}, 320, 320)
	defer tt.Close()

	tt.Frame()
	bodyH.Set(220)
	tt.Frame()
	tt.Advance(32 * time.Millisecond)
	tt.Frame()
	if settled.Peek() {
		t.Fatal("展开途中应处于未追平状态")
	}
	img := tt.Image()
	// 找到黑色内容最底行（裁切边），核验底缘渐变方向正确：最底行接近背景白，向上 40px 处为纯黑，追平后底边恢复纯黑。
	bottomY := -1
	for y := img.Bounds().Max.Y - 1; y >= 2; y-- {
		r, _, _, _ := img.At(160, y).RGBA()
		if r>>8 < 252 {
			bottomY = y
			break
		}
	}
	if bottomY < 50 {
		t.Fatalf("未找到裁剪底边：bottomY=%d", bottomY)
	}
	getR := func(y int) uint32 {
		r, _, _, _ := img.At(160, y).RGBA()
		return r >> 8
	}
	edgeR, midR, topR := getR(bottomY), getR(bottomY-10), getR(bottomY-40)
	t.Logf("底边渐隐采样(bottomY=%d): topR=%d midR=%d edgeR=%d", bottomY, topR, midR, edgeR)
	if edgeR <= topR+100 || edgeR < midR {
		t.Fatalf("展开途中底边渐隐方向或强度异常：topR=%d midR=%d edgeR=%d", topR, midR, edgeR)
	}
	live.Set(false)
	for range 60 {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
		if settled.Peek() {
			break
		}
	}
	if !settled.Peek() {
		t.Fatal("结束输出后应顺利追平并收起底边渐隐")
	}
	finalImg := tt.Image()
	var finalEdgeR uint32
	for y := finalImg.Bounds().Max.Y - 1; y >= 2; y-- {
		r, _, _, _ := finalImg.At(160, y).RGBA()
		if r>>8 < 252 {
			finalEdgeR = r >> 8
			break
		}
	}
	t.Logf("追平后底边采样: finalEdgeR=%d", finalEdgeR)
	if finalEdgeR > 30 {
		t.Fatalf("追平后底边渐隐未归零：finalEdgeR=%d", finalEdgeR)
	}

	// 2. 测量 500 行长回复（约 12000px 高）在 pending <= followJumpMax(600) 真正激活渐隐时的单帧耗时。
	liveLong := ui.NewSignal(true)
	rows := ui.NewSignal(480)
	var longPin float32 = -1
	tl := ui.NewTester(func() {
		theme.Bind(theme.NewResolver(func() theme.Target { return theme.Target{} }))
		ui.Column().Style(s.Width(420), s.Height(720), s.Background(s.Hex("#ffffff"))).Children(func() {
			GrowingReply(GrowingReplySpec{
				Key:          "fade-500",
				Live:         liveLong.Get,
				ClipOverflow: true,
				OnPinWrite:   func(_ string, h float32) { longPin = h },
				Body: func() ui.Element {
					return ui.Column().Style(s.Width(s.Fill)).Children(func() {
						ui.DynamicOn(rows.Get, func(n int) {
							for i := range n {
								ui.Text(fmt.Sprintf("第 %03d 行长回复内容用于测量底边渐隐离屏层耗时", i+1)).Style(s.Height(s.Px(24)))
							}
						})
					})
				},
			})
		})
	}, 420, 720)
	defer tl.Close()
	tl.Frame()
	tl.Advance(16 * time.Millisecond)
	tl.Frame()
	rows.Set(500) // 新增 20 行 = +480px <= 600px，真实激活 pinnedH 与底边渐隐。
	tl.Frame()
	var total time.Duration
	const frames = 20
	for range frames {
		tl.Advance(16 * time.Millisecond)
		t0 := time.Now()
		tl.Frame()
		total += time.Since(t0)
	}
	t.Logf("500行长回复(渐隐激活 longPin=%.0f)单帧平均耗时=%.3fms (共 %d 帧)", longPin, float64(total.Microseconds())/1000.0/frames, frames)
	if longPin < 11000 {
		t.Fatalf("500行测试未真实激活长高度渐隐：longPin=%.0f", longPin)
	}
}

func TestGrowingReplyMaxReleaseSpeedBoundsBurstStep(t *testing.T) {
	live := ui.NewSignal(true)
	bodyH := ui.NewSignal(float32(60))
	var pins []float32
	var settled ui.Reader[bool]

	tt := ui.NewTester(func() {
		theme.Bind(theme.NewResolver(func() theme.Target { return theme.Target{} }))
		ui.Column().Style(s.Width(400), s.Height(600)).Children(func() {
			settled = GrowingReply(GrowingReplySpec{
				Key:               "grow-capped",
				Live:              live.Get,
				ClipOverflow:      true,
				MaxReleasePxPerMs: 1.85,
				OnPinWrite: func(_ string, h float32) {
					if h >= 0 {
						pins = append(pins, h)
					}
				},
				Body: func() ui.Element {
					return ui.Box().Key("grow-capped-body").Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
						return s.Height(s.Px(bodyH.Get()))
					}))
				},
			})
		})
	}, 400, 600)
	defer tt.Close()

	tt.Frame()
	// 模拟流尾短时间集中增长 240px 后停笔：每帧增量应被平抑在 34px 以内并最终顺利追平。
	bodyH.Set(300)
	live.Set(false)
	for range 45 {
		tt.Frame()
		if settled.Peek() {
			break
		}
	}
	if !settled.Peek() {
		t.Fatalf("限速释放容器未在合理帧数内追平：pins=%v", pins)
	}
	var maxStep float32
	prevH := float32(60)
	for _, h := range pins {
		if step := h - prevH; step > maxStep {
			maxStep = step
		}
		prevH = h
	}
	if maxStep > 34 {
		t.Fatalf("单帧最大增高 %.1fpx 超过限速预期上限 34px (pins=%v)", maxStep, pins)
	}
}
