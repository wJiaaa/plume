// round_grouping.go 实现子智能体任务按对话回合精确归属与子集过滤，
// 优先按 ToolCallID 匹配所属回合，其次按 CreatedAt/StartedAt 时间窗归属，避免历史回合胶囊跨轮漂移与跨轮混算耗时。
package nativeview

import (
	"fmt"
	"slices"
	"strings"
	"time"

	domain "plume/internal/plugin/builtin/collab/subagents"
)

// RoundWindow 描述对话流中单个回合的索引、工具调用集合与毫秒时间起止窗口。
type RoundWindow struct {
	RoundIdx    int
	ToolCallIDs []string
	StartMs     int64
	EndMs       int64
}

// RoundTaskGroup 表示归属于某个对话回合的一组子智能体任务（RoundIdx < 0 表示未分组尾区）。
type RoundTaskGroup struct {
	RoundIdx int
	GroupKey string
	TaskIDs  []string
}

// GroupTasksByRound 按确定性三层规则把会话子智能体任务精确归属到各对话回合：
// 1. 优先通过 ToolCallID 精准命中对应回合；
// 2. 缺失或未命中 ToolCallID 时，按 CreatedAt（回退 StartedAt）落入的回合时间窗归属；
// 3. 仍无法匹配的孤立记录：仅活跃任务落入最新回合，已终结历史任务落入首回合（绝不漂移到后续新回合下方）。
func GroupTasksByRound(tasks []domain.TaskRecord, rounds []RoundWindow) []RoundTaskGroup {
	if len(tasks) == 0 {
		return nil
	}
	if len(rounds) == 0 {
		ids := make([]string, 0, len(tasks))
		for _, t := range tasks {
			ids = append(ids, t.ID)
		}
		return []RoundTaskGroup{{RoundIdx: -1, TaskIDs: ids}}
	}

	callToRound := make(map[string]int, len(rounds)*2)
	hasTiming := false
	for _, r := range rounds {
		if r.StartMs > 0 {
			hasTiming = true
		}
		for _, cid := range r.ToolCallIDs {
			if id := strings.TrimSpace(cid); id != "" {
				callToRound[id] = r.RoundIdx
			}
		}
	}

	lastRoundIdx := rounds[len(rounds)-1].RoundIdx
	firstRoundIdx := rounds[0].RoundIdx
	byRound := make(map[int][]string, len(rounds))

	for _, t := range tasks {
		roundIdx, matched := matchTaskRound(t, rounds, callToRound, hasTiming)
		if !matched {
			if t.State.IsActive() {
				roundIdx = lastRoundIdx
			} else {
				roundIdx = firstRoundIdx
			}
		}
		byRound[roundIdx] = append(byRound[roundIdx], t.ID)
	}

	roundOrder := make([]int, 0, len(byRound))
	for rIdx := range byRound {
		roundOrder = append(roundOrder, rIdx)
	}
	slices.Sort(roundOrder)

	out := make([]RoundTaskGroup, 0, len(roundOrder))
	for _, rIdx := range roundOrder {
		ids := byRound[rIdx]
		if len(ids) == 0 {
			continue
		}
		out = append(out, RoundTaskGroup{
			RoundIdx: rIdx,
			GroupKey: fmt.Sprintf("r%d", rIdx),
			TaskIDs:  ids,
		})
	}
	return out
}

func matchTaskRound(t domain.TaskRecord, rounds []RoundWindow, callToRound map[string]int, hasTiming bool) (int, bool) {
	if cid := strings.TrimSpace(t.ToolCallID); cid != "" {
		if rIdx, ok := callToRound[cid]; ok {
			return rIdx, true
		}
	}
	if !hasTiming {
		return -1, false
	}
	ts := t.CreatedAt
	if ts <= 0 {
		ts = t.StartedAt
	}
	if ts <= 0 {
		return -1, false
	}
	matchedIdx := -1
	for _, r := range rounds {
		if r.StartMs <= 0 {
			continue
		}
		if ts >= r.StartMs && (r.EndMs <= 0 || ts < r.EndMs) {
			matchedIdx = r.RoundIdx
		}
	}
	if matchedIdx >= 0 {
		return matchedIdx, true
	}
	// 早于首轮带时间戳的消息时，按时间先后归入首轮而不漂移到末尾。
	if rounds[0].StartMs > 0 && ts < rounds[0].StartMs {
		return rounds[0].RoundIdx, true
	}
	return -1, false
}

// FilterTasksByIDs 按非空 allowed 集合保序过滤子智能体任务；allowed 为空时原样返回。
func FilterTasksByIDs(tasks []domain.TaskRecord, allowed []string) []domain.TaskRecord {
	if len(allowed) == 0 || len(tasks) == 0 {
		return tasks
	}
	set := make(map[string]struct{}, len(allowed))
	for _, id := range allowed {
		set[id] = struct{}{}
	}
	out := make([]domain.TaskRecord, 0, len(allowed))
	for _, t := range tasks {
		if _, ok := set[t.ID]; ok {
			out = append(out, t)
		}
	}
	return out
}

// ComputeGroupStats 计算单个回合任务子集的独立汇总耗时文本与进度条比例，绝不跨回合混算耗时。
func ComputeGroupStats(tasks []domain.TaskRecord, running, queued, done, failed, stopped int, now time.Time) (elapsed string, prog float32) {
	if len(tasks) == 0 {
		return "", 0
	}
	var minStartMs, maxEndMs int64
	for _, t := range tasks {
		startMs := t.StartedAt
		if startMs <= 0 {
			startMs = t.CreatedAt
		}
		if startMs > 0 && (minStartMs == 0 || startMs < minStartMs) {
			minStartMs = startMs
		}
		if t.FinishedAt > maxEndMs {
			maxEndMs = t.FinishedAt
		}
	}
	if minStartMs > 0 {
		end := now
		if running == 0 && maxEndMs >= minStartMs {
			end = time.UnixMilli(maxEndMs)
		}
		if running > 0 || maxEndMs >= minStartMs {
			elapsed = domain.FormatElapsed(end.Sub(time.UnixMilli(minStartMs)))
		}
	}
	total := len(tasks)
	prog = float32(done+stopped) / float32(total)
	if running > 0 && prog < 0.94 {
		prog = min(float32(0.94), prog+0.35*float32(running)/float32(total))
	} else if running == 0 && queued == 0 && failed == 0 && done > 0 {
		prog = 1
	}
	return elapsed, prog
}
