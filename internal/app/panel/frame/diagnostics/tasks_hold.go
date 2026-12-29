// tasks_hold.go 让面板开着时看着结束的任务、子智能体在「运行中」多停一会：行首的运行指示收成对勾或叉，停 justFinishedHold
// 再挪去「已结束」，一次状态变化是一个连贯动作，不会刚结束就从眼前消失。面板关了再开、或打开时本来就结束了的，直接在「已结束」。
// 按状态筛（只看运行中或已结束）时不停留，筛的是什么就列什么；宿主给了固定时刻（测试、静态快照）时时间不走，也不停留。
package diagnostics

import (
	"slices"
	"time"

	statediag "plume/internal/app/state/interaction/diagnostics"
	"plume/internal/core/agent/runtime/bgjobs"
)

// observeRunning 记下 key 此刻在不在跑：在跑就记为见过；见过在跑、现在不跑了，记下第一次看到它结束的时刻。
func (b *tasksBridge) observeRunning(key string, running bool, now time.Time) {
	if running {
		b.seenRunning[key] = true
		delete(b.finishSeen, key)
		return
	}
	if !b.seenRunning[key] {
		return
	}
	if _, ok := b.finishSeen[key]; !ok {
		b.finishSeen[key] = now
	}
}

// observeAll 对此刻所有任务和子智能体记一遍在不在跑。
func (b *tasksBridge) observeAll(jobs []bgjobs.JobSnapshot, subs []statediag.SubagentItem, now time.Time) {
	for _, j := range jobs {
		b.observeRunning("job:"+j.ID, j.FinishedAt == nil, now)
	}
	for _, it := range subs {
		b.observeRunning("sub:"+it.ID, it.Active(), now)
	}
}

// holding 报告 key 是不是刚看着结束、还该停在「运行中」。
func (b *tasksBridge) holding(key string, now time.Time) bool {
	at, ok := b.finishSeen[key]
	return ok && now.Sub(at) < justFinishedHold
}

// nextHoldExpiry 返回最近一个停留还剩多久到期（没有在停留的返回 0），顺手清掉已到期的记录。
func (b *tasksBridge) nextHoldExpiry(now time.Time) time.Duration {
	var best time.Duration
	for key, at := range b.finishSeen {
		rem := justFinishedHold - now.Sub(at)
		if rem <= 0 {
			delete(b.finishSeen, key)
			delete(b.seenRunning, key)
			continue
		}
		if best == 0 || rem < best {
			best = rem
		}
	}
	return best
}

// partitionJobs 把任务分成「运行中」「已结束」两组，都按启动时间从新到旧。hold 为真时（不按状态筛、时间在走），
// 刚看着结束的还留在「运行中」。
func (b *tasksBridge) partitionJobs(jobs []bgjobs.JobSnapshot, filter statediag.JobFilter, now time.Time, hold bool) (running, ended []bgjobs.JobSnapshot) {
	for _, j := range jobs {
		b.observeRunning("job:"+j.ID, j.FinishedAt == nil, now)
	}
	if !hold || filter != statediag.JobFilterAll {
		return statediag.PartitionJobsBy(jobs, filter)
	}
	for _, j := range jobs {
		if j.FinishedAt == nil || b.holding("job:"+j.ID, now) {
			running = append(running, j)
		} else {
			ended = append(ended, j)
		}
	}
	newestFirst := func(x, y bgjobs.JobSnapshot) int { return y.StartedAt.Compare(x.StartedAt) }
	slices.SortStableFunc(running, newestFirst)
	slices.SortStableFunc(ended, newestFirst)
	return running, ended
}

// partitionSubs 把子智能体分成两组，规则同 partitionJobs，顺序保持宿主给的。
func (b *tasksBridge) partitionSubs(list []statediag.SubagentItem, filter statediag.JobFilter, now time.Time, hold bool) (running, ended []statediag.SubagentItem) {
	for _, it := range list {
		b.observeRunning("sub:"+it.ID, it.Active(), now)
	}
	if !hold || filter != statediag.JobFilterAll {
		return partitionSubagents(list, filter)
	}
	for _, it := range list {
		if it.Active() || b.holding("sub:"+it.ID, now) {
			running = append(running, it)
		} else {
			ended = append(ended, it)
		}
	}
	return running, ended
}
