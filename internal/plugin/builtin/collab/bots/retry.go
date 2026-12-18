// retry.go 说明成员为什么没回复成功，并让用户针对同一条消息叫它再回复一次。
package bots

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/wJiaaa/plume/pkg/pluginsdk"
)

// 没回复成功的原因，写在群消息的 reason 上，界面按它给出说明。
const (
	// FailError 表示模型或执行出错，消息的 error 里是原文。
	FailError = "error"
	// FailMaxTurns 表示步数用完，没做完就停了。
	FailMaxTurns = "max_turns"
	// FailStalled 表示一直在重复同样的操作，被自动停下。
	FailStalled = "stalled"
	// FailInterrupted 表示 Plume 中途退出，回复被打断。
	FailInterrupted = "interrupted"
	// FailNoReply 表示这一轮结束了，但没写出回复。
	FailNoReply = "no_reply"
	// FailNotStarted 表示会话一直没开始回复。
	FailNotStarted = "not_started"
	// FailUnavailable 表示成员已不在群里，或要回复的消息找不到了。
	FailUnavailable = "unavailable"

	maxFailDetailBytes = 600
)

// 宿主汇报里最近一轮的结束原因。
const (
	stopError       = "error"
	stopAborted     = "aborted"
	stopMaxTurns    = "max_turns"
	stopStalled     = "stalled"
	stopInterrupted = "interrupted"
)

// jobOutcome 是一次成员回复的结果；没回复成功时 reason 说明原因，detail 是出错原文。
type jobOutcome struct {
	state, text, reason, detail string
}

func failed(reason, detail string) jobOutcome {
	return jobOutcome{state: JobFailed, reason: reason, detail: clipDetail(detail)}
}

// finalOutcome 按这一轮怎么结束的给出结果：写出了新回复、而且正常结束才算成功；
// 出错或被叫停前写出的部分照样留下，方便用户看到它做到了哪里。
func finalOutcome(stopped bool, base, final sessionReport) jobOutcome {
	text := ""
	if final.MessageCount > base.MessageCount+1 && final.Text != "" && final.Text != base.Text {
		text = final.Text
	}
	if stopped || final.StopReason == stopAborted {
		return jobOutcome{state: JobStopped, text: text}
	}
	out := jobOutcome{state: JobFailed, text: text}
	switch final.StopReason {
	case stopError:
		out.reason, out.detail = FailError, clipDetail(final.StopError)
	case stopMaxTurns:
		out.reason = FailMaxTurns
	case stopStalled:
		out.reason = FailStalled
	case stopInterrupted:
		out.reason = FailInterrupted
	default:
		if text != "" {
			return jobOutcome{state: JobDone, text: text}
		}
		out.reason = FailNoReply
	}
	return out
}

// clipDetail 去掉首尾空白，过长时按字符边界截断。
func clipDetail(s string) string {
	s = strings.TrimSpace(s)
	if len(s) <= maxFailDetailBytes {
		return s
	}
	cut := maxFailDetailBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

type retryArgs struct {
	ID  string `json:"id"`
	Seq int64  `json:"seq"`
}

// rpcGroupRetry 让没回复成功的成员针对同一条消息再回复一次；它后来已经回过、或者正在回复时不再重复安排。
func (p *botsPlugin) rpcGroupRetry(ctx context.Context, host *pluginsdk.Host, raw json.RawMessage) (map[string]bool, error) {
	var in retryArgs
	if err := decodeArgs(raw, &in); err != nil {
		return nil, err
	}
	g, bots, err := p.readGroup(ctx, host, strings.TrimSpace(in.ID))
	if err != nil {
		return nil, err
	}
	msgs, err := p.readLog(g.ID, 0, 0)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(msgs, func(m GroupMessage) bool { return m.Seq == in.Seq })
	if i < 0 || msgs[i].Status != StatusFailed || msgs[i].Author == AuthorUser {
		return nil, invalid("nothing to retry")
	}
	miss := msgs[i]
	if _, ok := g.member(miss.Author); !ok {
		return nil, invalid("partner is no longer in this group")
	}
	ok := map[string]bool{"ok": true}
	if slices.ContainsFunc(msgs[i+1:], func(m GroupMessage) bool { return m.Author == miss.Author && m.ReplyTo == miss.ReplyTo }) {
		return ok, nil
	}
	u := slices.IndexFunc(msgs, func(m GroupMessage) bool { return m.Seq == miss.Round && m.Author == AuthorUser })
	p.mu.Lock()
	rt := p.runtimeLocked(g.ID)
	rt.concurrency = g.concurrency()
	for _, b := range bots {
		rt.models[b.ID] = b.Model
	}
	same := func(j *ReplyJob) bool { return j != nil && j.BotID == miss.Author && j.Trigger == miss.ReplyTo }
	if same(rt.running[miss.Author]) || slices.ContainsFunc(rt.queue, same) {
		p.mu.Unlock()
		return ok, nil
	}
	round := rt.roundLocked(miss.Round)
	if round == nil {
		// 这一轮已经不在内存里（比如重启过）：按日志把它还原回来，执行流程面板里前面的回复不丢。
		round = &roundState{seq: miss.Round, wakes: map[string]int{}}
		if u >= 0 {
			r := roundFromLog(g, msgs, msgs[u])
			round.goal, round.at = r.Goal, r.At
			for _, j := range r.Jobs {
				round.jobs = append(round.jobs, &j)
				round.wakes[j.BotID]++
			}
		}
		at := slices.IndexFunc(rt.rounds, func(r *roundState) bool { return r.seq > round.seq })
		if at < 0 {
			at = len(rt.rounds)
		}
		rt.rounds = slices.Insert(rt.rounds, at, round)
	}
	// 用户亲手点的重试：这一轮之前被停过也重新放行接力。
	round.stopped = false
	rt.enqueueLocked(round, g, miss.Author, miss.ReplyTo, miss.By)
	rt.trimRoundsLocked()
	p.mu.Unlock()
	p.pump(g.ID)
	return ok, nil
}
