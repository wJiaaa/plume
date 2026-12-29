// turn_row_test.go 校验整行显示的回合：结束和发出下一条时不重建内容，卸下后拆回逐条的行，行号与条目下标互相对应。
package transcript

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/ui/engines/nativeui"
)

const turnRowReply = "拖动滑块看看：\n\n```ui\n<Card>\n  <State name=\"a\" value={30}/>\n" +
	"  <Slider state=\"a\" min={0} max={90} label=\"角度\"/>\n  <Text>此刻的角度是 {a}</Text>\n</Card>\n```\n\n试试别的角度。"

func TestFinishedTurnKeepsItsContentUntilUnmounted(t *testing.T) {
	a, sv, _, _, tt := setupTurnAnchorTranscript(t, "sess-turn-row", 10, false, true, 380)
	builds := map[string]int{}
	defer nativeui.SetNodeBuildObserverForTest(func(kind, path string) { builds[kind+":"+path]++ })()
	run := func(frames int) {
		for range frames {
			tt.Advance(16 * time.Millisecond)
		}
	}
	_, reply := sendAnchoredTurn(a, sv, 951, "画一个可以拖动的角度", false)
	run(20)
	reply.Text = turnRowReply
	reply.SyncStream(true)
	a.ViewSignal(sv.Id, sv).BumpMessages()
	run(180)
	if len(builds) == 0 {
		t.Fatalf("输出期间图应已画出，texts=%q", tt.Texts())
	}
	check := func(step string) {
		t.Helper()
		for node, n := range builds {
			if n != 1 {
				t.Fatalf("%s后 %s 重建了 %d 次", step, node, n-1)
			}
		}
		if !tt.HasText("此刻的角度是") {
			t.Fatalf("%s后图消失了，texts=%q", step, tt.Texts())
		}
	}

	reply.Done, sv.Cancel = true, nil
	reply.SyncStream(false)
	a.ViewSignal(sv.Id, sv).BumpRunning()
	a.ViewSignal(sv.Id, sv).BumpMessages()
	for range 60 {
		run(1)
		check("输出结束")
	}
	sendAnchoredTurn(a, sv, 953, "换一个", false)
	run(90)
	check("发出下一条")
	assertTranscriptCleanReactive(t, tt)
}

func TestTurnRowsSplitBackOnceUnmounted(t *testing.T) {
	user := func(id, round int) state.TranscriptItem {
		return state.TranscriptItem{Kind: state.ItemUser, Key: "user", RoundIdx: round, Msg: &state.ChatMessage{Id: id, Mine: true}}
	}
	reply := func(round int) state.TranscriptItem {
		return state.TranscriptItem{Kind: state.ItemReply, Key: "reply", RoundIdx: round}
	}
	items := []state.TranscriptItem{user(1, 0), reply(0), user(3, 1), reply(1), reply(1), user(5, 2), reply(2)}
	rows, unmounted := turnRows{}, 0
	shown := ui.NewSignal(true)
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill)).Children(func() {
			ui.Show(shown.Get, func() { rows.mount(3, 1, func() { unmounted++ }) })
		})
	}, 200, 100)
	t.Cleanup(tt.Close)
	tt.Frame()

	// 第 2 轮已结束但还挂着，第 3 轮正在输出：各占一行。
	sn := transcriptSnap{items: items, turns: rows.spans(items, 5)}
	list := groupTurnRows(items, sn.turns)
	if len(list) != 4 || list[2].Turn != 3 || list[3].Turn != 5 {
		t.Fatalf("应为两条普通行加两个整行回合，实际 %+v", list)
	}
	for item, row := range []int{0, 1, 2, 2, 2, 3, 3} {
		if got := sn.rowOf(item); got != row {
			t.Errorf("第 %d 个条目应在第 %d 行，实际 %d", item, row, got)
		}
	}
	for row, item := range []int{0, 1, 2, 5} {
		if got := sn.itemOf(row); got != item {
			t.Errorf("第 %d 行应从第 %d 个条目开始，实际 %d", row, item, got)
		}
	}

	shown.Set(false)
	tt.Frame()
	if unmounted != 1 || len(rows) != 0 {
		t.Fatalf("整行卸下后应注销并通知一次：通知 %d 次，登记 %d 个", unmounted, len(rows))
	}
	if list = groupTurnRows(items, rows.spans(items, -1)); len(list) != len(items) {
		t.Fatalf("卸下后应拆回逐条的行，实际 %d 行", len(list))
	}
}
