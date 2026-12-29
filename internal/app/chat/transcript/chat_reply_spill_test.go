// chat_reply_spill_test.go 验证回复行高平滑追赶期间，排在正文后面的状态行始终让出位置，不会压在正在出现的字或图形上。
package transcript

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestRunningRowNeverCoversGrowingReply(t *testing.T) {
	lead := strings.Repeat("开场说明：先把背景交代清楚，再进入正题。\n\n", 4)
	figure := "```ui\n<State a={1}/>\n<Figure label=\"抛物线\" x={[-4,4]} y={[-2,8]}>\n<Curve y=\"a*x^2\"/>\n<Slider name=\"a\" min={-2} max={2}/>\n</Figure>\n```\n\n"
	tail := "**第一步**：看开口方向。\n\n**第二步**：看顶点位置，再看它和横轴的交点。\n\n- 要点一\n- 要点二\n- 要点三\n\n" +
		strings.Repeat("补充说明：系数越大开口越窄。\n\n", 8)
	for _, longReply := range []bool{false, true} {
		t.Run(fmt.Sprintf("long=%v", longReply), func(t *testing.T) {
			a, sv, _, _, tt := setupTurnAnchorTranscript(t, fmt.Sprintf("sess-spill-%v", longReply), 12, false, true, 840)
			_, reply := sendAnchoredTurn(a, sv, 951, "画一条抛物线", false)
			for range 30 {
				tt.Advance(16 * time.Millisecond)
			}
			base := ""
			if longReply {
				base = strings.Repeat("先写一段很长的开场白，让回复超过一屏，进入跟底状态。\n\n", 24)
			}
			runes := []rune(lead + figure + tail)
			n, seen := 0, 0
			for f := range 620 {
				// 输出 40 帧、停 160 帧：停顿超过 2 秒后状态行重新出现，恢复出字的那几帧最容易压住正文。
				if f%200 < 40 && f%2 == 0 && n < len(runes) {
					n = min(len(runes), n+10)
					reply.Text = base + string(runes[:n])
					reply.SyncStream(true)
					a.ViewSignal(sv.Id, sv).BumpMessages()
				}
				tt.Advance(16 * time.Millisecond)
				if f < 3 {
					continue // 首字接替状态行的两帧是既有的原位交接
				}
				row, body := runningRowAndBodyBottom(tt)
				if row.H == 0 {
					continue
				}
				seen++
				if body > row.Y+1 {
					t.Fatalf("f=%d n=%d 状态行压住正文：状态行顶边 %.1f，正文底边 %.1f", f, n, row.Y, body)
				}
			}
			if seen < 30 {
				t.Fatalf("状态行只出现了 %d 帧，没有覆盖停顿后恢复输出的场景", seen)
			}
			assertTranscriptCleanReactive(t, tt)
		})
	}
}

// runningRowAndBodyBottom 返回状态行的显示位置，以及正文左缘上、起点高于状态行底边的内容最低到哪里。
func runningRowAndBodyBottom(tt *ui.Tester) (row ui.Rect, bottom float32) {
	all := tt.AccessAll()
	for _, x := range all {
		if x.Name == "Plume" && x.Bounds.H > 0 {
			row = x.Bounds
		}
	}
	for _, x := range all {
		b := x.Bounds
		sameRow := b.Y >= row.Y-4 && b.Y+b.H <= row.Y+row.H+4 && b.H < 24 && b.X > row.X
		if x.Name == "" || x.Name == "Plume" || sameRow || b.H <= 0 || b.H > 500 || b.X > 60 || b.Y >= row.Y+row.H {
			continue
		}
		bottom = max(bottom, b.Y+b.H)
	}
	return row, bottom
}
