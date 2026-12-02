package main

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"plume/internal/llm"
)

// streamFollowJitter 在真实应用里每 every 灌一段 chunk(i)，共 total 段，逐帧量屏幕上同一段字往上走了多少，
// 返回开始滚动以后、还在输出时相邻两帧速度差的平均值（像素/帧），和速度变向（这一帧加速、下一帧减速或反过来）的帧占比。
func streamFollowJitter(t *testing.T, h *harness, chunk func(i int) string, every time.Duration, total int, atEnd func()) (meanJump, reversals float64) {
	t.Helper()
	h.app.setGateway(testGateway)
	h.tester.Frame()
	h.sendByEnter("写长一点")
	h.applyUntil("会话建好", func() bool { return h.app.currentID != "" })
	// 17ms 一步：每一步正好跑一帧（按 1/60s 推进时浮点误差会让一步一帧都不跑）。
	tick := 17 * time.Millisecond
	var speeds []float64
	elapsed, next := time.Duration(0), time.Duration(0)
	last, lastRef := 0.0, ""
	for sent := 0; sent < total; {
		if elapsed >= next {
			part := chunk(sent)
			want := h.app.currentView().messages[1].text + part
			h.model.next <- part
			h.applyUntil("收到正文增量", func() bool { return h.app.currentView().messages[1].text == want })
			sent++
			next += every
		}
		h.tester.Advance(tick)
		elapsed += tick
		if h.app.currentView().scrollState.MaxY < 1 {
			continue
		}
		// 跟住同一段字直到它滚出视口，再换最靠下的一段：参照一直在换的话，能比较的相邻帧太少。
		ref, refY := "", math.Inf(-1)
		for _, acc := range h.tester.AccessAll() {
			if lastRef != "" && strings.HasPrefix(acc.Name, lastRef+"段") && acc.Bounds.Y > 40 {
				ref, refY = lastRef, float64(acc.Bounds.Y)
				break
			}
		}
		if ref == "" {
			for _, acc := range h.tester.AccessAll() {
				if at := strings.Index(acc.Name, "段"); strings.HasPrefix(acc.Name, "第") && at > 0 && acc.Bounds.Y < 520 && float64(acc.Bounds.Y) > refY {
					ref, refY = acc.Name[:at], float64(acc.Bounds.Y)
				}
			}
		}
		if ref != "" && ref == lastRef {
			speeds = append(speeds, last-refY)
		} else {
			speeds = append(speeds, math.NaN())
		}
		last, lastRef = refY, ref
	}
	if atEnd != nil {
		atEnd()
	}
	close(h.model.next)
	var jumps, accels []float64
	for i := 1; i < len(speeds); i++ {
		if !math.IsNaN(speeds[i]) && !math.IsNaN(speeds[i-1]) {
			jumps = append(jumps, math.Abs(speeds[i]-speeds[i-1]))
			accels = append(accels, speeds[i]-speeds[i-1])
		} else {
			accels = append(accels, math.NaN())
		}
	}
	if len(jumps) < 150 {
		t.Fatalf("可比较的帧太少（%d），测量无效", len(jumps))
	}
	sum := 0.0
	for _, j := range jumps {
		sum += j
	}
	flips, pairs := 0, 0
	for i := 1; i < len(accels); i++ {
		a, b := accels[i-1], accels[i]
		if math.IsNaN(a) || math.IsNaN(b) {
			continue
		}
		pairs++
		if a*b < 0 && math.Abs(a) > 0.3 && math.Abs(b) > 0.3 {
			flips++
		}
	}
	return sum / float64(len(jumps)), float64(flips) / float64(pairs)
}

// TestFollowReleaseSmoothsFastOutput 对齐旧 Plume useFollowBottom 的释放层 + 两级弹簧：快速输出时正文一段一段台阶式长高，
// 上移的速度不该每帧忽快忽慢。旧实现只有列表的单级弹簧，相邻帧速度差平均 3.1px、七成多的帧在变向；
// 两级串起来以后每长一段只减速一次、之后平稳加速（约 2.3px、三成）。
// 顺带验证追赶途中超出布局高度的最新一行照样画出来（不被行裁掉），从视口底边升上来。
func TestFollowReleaseSmoothsFastOutput(t *testing.T) {
	h := newHarness(t)
	fast := func(i int) string {
		return fmt.Sprintf("第%03d段这是一段较快输出的正文内容用来填满整行的文字测试滚动跟随的平滑程度。\n\n", i)
	}
	inked := false
	meanJump, reversals := streamFollowJitter(t, h, fast, 40*time.Millisecond, 120, func() {
		// 输出中最靠下的那段字：它正落在追赶的那一截里，区域里应有字的墨迹。
		bottom := ""
		bottomY := float32(-1)
		for _, acc := range h.tester.AccessAll() {
			if strings.HasPrefix(acc.Name, "第") && acc.Bounds.Y > bottomY && acc.Bounds.Y < 600 {
				bottom, bottomY = acc.Name, acc.Bounds.Y
			}
		}
		r, ok := h.tester.Find(bottom)
		if !ok {
			return
		}
		img := h.tester.Image()
		ref := img.At(int(r.X)+2, int(r.Y)-6)
		for y := int(r.Y); y < int(r.Y+r.H) && y < img.Bounds().Dy(); y++ {
			for x := int(r.X); x < int(r.X+r.W) && x < img.Bounds().Dx(); x++ {
				if img.At(x, y) != ref {
					inked = true
					return
				}
			}
		}
	})
	if meanJump > 2.7 || reversals > 0.45 {
		t.Errorf("快速输出时正文上移不够平稳：相邻帧速度差平均 %.2fpx（应 ≤ 2.7），速度变向的帧占 %.0f%%（应 ≤ 45%%）", meanJump, reversals*100)
	}
	if !inked {
		t.Error("追赶途中最靠下的那段字应照样画出来，不该被布局高度裁掉")
	}
}

// TestFollowReleaseOpensFinishedReplyAtFullHeight 打开一个已经写完的会话：回复直接按全高排，不从短处长起来，
// 操作栏当帧就在。
func TestFollowReleaseOpensFinishedReplyAtFullHeight(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	h.tester.Frame()
	h.sendByEnter("写长一点")
	h.applyUntil("会话建好", func() bool { return h.app.currentID != "" })
	var text strings.Builder
	for i := range 12 {
		fmt.Fprintf(&text, "第%03d段已经写完的回复内容。\n\n", i)
	}
	h.model.next <- text.String()
	h.applyUntil("收到正文", func() bool { return h.app.currentView().messages[1].text == text.String() })
	close(h.model.next)
	h.applyUntil("回复答完", func() bool { return h.app.currentView().cancel == nil })
	h.settle()
	id := h.app.currentID
	settledEnd, _ := h.tester.Find("第011段已经写完的回复内容。")

	// 切走再切回来：重新挂上的回复当帧就是全高，最后一段在原处。
	now := time.Now().UnixMilli()
	other := seedTestSession(t, h, "另一个会话", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "别的问题"}}, Timestamp: now - 2000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "别的回答"}}, StopReason: llm.StopDone, Timestamp: now - 1000},
	})
	h.app.openSession(other.ID)
	h.applyUntil("切到别的会话", func() bool { return h.app.currentID == other.ID })
	h.settle()
	h.app.openSession(id)
	h.applyUntil("切回会话", func() bool {
		v := h.app.currentView()
		return v != nil && !v.loading && len(v.messages) == 2
	})
	h.tester.Frame()
	h.tester.Frame()
	reopened, ok := h.tester.Find("第011段已经写完的回复内容。")
	if !ok {
		t.Fatalf("切回后应看到最后一段，画面上是 %q", h.tester.Texts())
	}
	h.tester.Advance(500 * time.Millisecond)
	later, _ := h.tester.Find("第011段已经写完的回复内容。")
	if math.Abs(float64(later.Y-reopened.Y)) > 0.5 {
		t.Errorf("打开写完的回复不应再追赶长高：挂上时 y=%.1f，500ms 后 y=%.1f（原先 %.1f）", reopened.Y, later.Y, settledEnd.Y)
	}
}
