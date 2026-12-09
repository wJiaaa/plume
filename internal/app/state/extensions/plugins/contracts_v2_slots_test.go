// contracts_v2_slots_test.go 验证 Plugin v2 状态胶囊插槽（SpliceTranscriptStatusRows）
// 在存在运行状态行 ItemTail、页脚 ItemFooter、交付卡等尾项时的精确回合锚定与排序不变量。
package plugins

import "testing"

type stubRow struct {
	kind     string
	key      string
	roundIdx int
}

func TestSpliceTranscriptStatusRowsKeepsTailAndFooterAfterAgentStatus(t *testing.T) {
	roundOf := func(r stubRow) int { return r.roundIdx }
	isAfter := func(r stubRow) bool {
		return r.kind == "tail" || r.kind == "footer" || r.kind == "delivery" || r.kind == "todo" || r.kind == "conv" || r.kind == "slack"
	}
	makeRow := func(rowKey, _ string, roundIdx int) stubRow {
		return stubRow{kind: "agent_status", key: rowKey, roundIdx: roundIdx}
	}

	t.Run("running_round_with_tail_places_status_above_tail", func(t *testing.T) {
		items := []stubRow{
			{kind: "user", key: "u0", roundIdx: 0},
			{kind: "tool", key: "t0", roundIdx: 0},
			{kind: "tail", key: "transcript-tail", roundIdx: -1},
		}
		groups := []TranscriptStatusGroup{
			{RoundIdx: 0, GroupKey: "r0", TaskIDs: []string{"sa-1"}},
		}
		got, taskMap := SpliceTranscriptStatusRows(items, "s1", 0, 1, false, groups, roundOf, isAfter, makeRow)
		if len(got) != 4 {
			t.Fatalf("期望 4 行，实际=%+v", got)
		}
		if got[2].kind != "agent_status" || got[3].kind != "tail" {
			t.Fatalf("运行态状态胶囊必须位于 ItemTail 正上方，实际序列=%+v", got)
		}
		if len(taskMap[got[2].key]) != 1 || taskMap[got[2].key][0] != "sa-1" {
			t.Fatalf("taskMap 映射异常：%v", taskMap)
		}
	})

	t.Run("ungrouped_status_with_tail_places_status_above_tail", func(t *testing.T) {
		items := []stubRow{
			{kind: "user", key: "u0", roundIdx: 0},
			{kind: "reply", key: "r0", roundIdx: 0},
			{kind: "tail", key: "transcript-tail", roundIdx: -1},
		}
		groups := []TranscriptStatusGroup{
			{RoundIdx: -1, GroupKey: "", TaskIDs: []string{"sa-x"}},
		}
		got, _ := SpliceTranscriptStatusRows(items, "s1", 0, 1, false, groups, roundOf, isAfter, makeRow)
		if len(got) != 4 || got[2].kind != "agent_status" || got[3].kind != "tail" {
			t.Fatalf("未分组状态胶囊必须位于 ItemTail 正上方，实际序列=%+v", got)
		}
	})

	t.Run("settled_round_places_status_above_footer_and_delivery", func(t *testing.T) {
		items := []stubRow{
			{kind: "user", key: "u0", roundIdx: 0},
			{kind: "reply", key: "r0", roundIdx: 0},
			{kind: "footer", key: "footer-1", roundIdx: 0},
			{kind: "delivery", key: "deliv-1", roundIdx: 0},
		}
		groups := []TranscriptStatusGroup{
			{RoundIdx: 0, GroupKey: "r0", TaskIDs: []string{"sa-1"}},
		}
		got, _ := SpliceTranscriptStatusRows(items, "s1", 0, 1, false, groups, roundOf, isAfter, makeRow)
		if len(got) != 5 || got[2].kind != "agent_status" || got[3].kind != "footer" || got[4].kind != "delivery" {
			t.Fatalf("回合结束后状态胶囊应位于操作栏与交付卡上方，实际序列=%+v", got)
		}
	})

	t.Run("trailing_compaction_stays_above_status_while_tail_stays_below", func(t *testing.T) {
		items := []stubRow{
			{kind: "user", key: "u0", roundIdx: 0},
			{kind: "reply", key: "r0", roundIdx: 0},
			{kind: "compaction", key: "cmp-1", roundIdx: -1},
			{kind: "tail", key: "transcript-tail", roundIdx: -1},
		}
		groups := []TranscriptStatusGroup{
			{RoundIdx: 0, GroupKey: "r0", TaskIDs: []string{"sa-1"}},
		}
		got, _ := SpliceTranscriptStatusRows(items, "s1", 0, 1, false, groups, roundOf, isAfter, makeRow)
		if len(got) != 5 || got[2].kind != "compaction" || got[3].kind != "agent_status" || got[4].kind != "tail" {
			t.Fatalf("尾部压缩行之后应先挂状态胶囊再挂 ItemTail，实际序列=%+v", got)
		}
	})
}
