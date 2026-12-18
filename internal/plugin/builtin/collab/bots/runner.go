// runner.go 调度群里的回复：每条用户消息开一轮，按并发上限排队唤起成员会话，
// 等成员回完把回复写回群里，再按回复里的 @ 接力。调度状态只在内存里，持锁期间绝不调用 host。
package bots

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
)

// 回复的调度状态。
const (
	JobQueued  = "queued"
	JobRunning = "running"
	JobDone    = "done"
	JobStopped = "stopped"
	JobFailed  = "failed"
)

const (
	maxRelaysPerRound = 3
	maxWakesPerMember = 2
	maxKeptRounds     = 20
	waitSlice         = 30 * time.Second
	startGrace        = 20 * time.Second
	pollInterval      = 300 * time.Millisecond
)

// ReplyJob 是一次成员回复的调度记录。
type ReplyJob struct {
	ID        int64  `json:"id"`
	Round     int64  `json:"round"`
	BotID     string `json:"botId"`
	SessionID string `json:"sessionId"`
	Trigger   int64  `json:"trigger"`
	By        string `json:"by"`
	State     string `json:"state"`
	QueuedAt  int64  `json:"queuedAt"`
	StartedAt int64  `json:"startedAt,omitempty"`
	EndedAt   int64  `json:"endedAt,omitempty"`
	ReplySeq  int64  `json:"replySeq,omitempty"`

	stopReq bool
	model   string
}

func (j *ReplyJob) active() bool { return j.State == JobQueued || j.State == JobRunning }

// Round 是一条用户消息引出的全部回复，供执行流程面板展示。
type Round struct {
	Seq  int64      `json:"seq"`
	Goal string     `json:"goal"`
	At   int64      `json:"at"`
	Jobs []ReplyJob `json:"jobs"`
	// Route 是没人被 @ 时群主的判断；只在这一轮还留在内存里时有，重启后从消息文件还原的轮次没有。
	Route *RouteInfo `json:"route,omitempty"`
}

type roundState struct {
	seq     int64
	goal    string
	at      int64
	relays  int
	stopped bool
	wakes   map[string]int
	jobs    []*ReplyJob
	// route 与 cancelRoute 只在没人被 @ 的轮次里有：群主判断的进度，以及停止时用来撤掉判断。
	route       *RouteInfo
	cancelRoute context.CancelFunc
}

func (r *roundState) active() bool {
	if r.route != nil && r.route.State == RouteJudging {
		return true
	}
	return slices.ContainsFunc(r.jobs, (*ReplyJob).active)
}

type groupRuntime struct {
	concurrency int
	nextJob     int64
	rounds      []*roundState
	queue       []*ReplyJob
	running     map[string]*ReplyJob
	models      map[string]string
}

// runtimeLocked 返回（必要时新建）群的调度状态；调用方须持有 p.mu。
func (p *botsPlugin) runtimeLocked(groupID string) *groupRuntime {
	rt := p.runtimes[groupID]
	if rt == nil {
		rt = &groupRuntime{concurrency: defaultConcurrency, running: map[string]*ReplyJob{}, models: map[string]string{}}
		p.runtimes[groupID] = rt
	}
	return rt
}

func (p *botsPlugin) dropRuntime(groupID string) {
	p.mu.Lock()
	delete(p.runtimes, groupID)
	p.mu.Unlock()
}

// enqueueLocked 为 botID 排一次回复；调用方须持有 p.mu。
func (rt *groupRuntime) enqueueLocked(round *roundState, g Group, botID string, trigger int64, by string) {
	m, ok := g.member(botID)
	if !ok {
		return
	}
	rt.nextJob++
	job := &ReplyJob{
		ID: rt.nextJob, Round: round.seq, BotID: botID, SessionID: m.SessionID, Trigger: trigger, By: by,
		State: JobQueued, QueuedAt: time.Now().UnixMilli(), model: rt.models[botID],
	}
	round.jobs = append(round.jobs, job)
	round.wakes[botID]++
	rt.queue = append(rt.queue, job)
}

// SendResult 是 bots.group.send 的返回值。
type SendResult struct {
	Message    GroupMessage `json:"message"`
	Recipients []string     `json:"recipients"`
}

type sendArgs struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// rpcGroupSend 记下用户消息，按 @ 排好这一轮的回复并开始调度；没人被 @ 时先请群主判断，再排它选中的成员。
func (p *botsPlugin) rpcGroupSend(ctx context.Context, host *pluginsdk.Host, raw json.RawMessage) (SendResult, error) {
	var in sendArgs
	if err := decodeArgs(raw, &in); err != nil {
		return SendResult{}, err
	}
	text := strings.TrimSpace(in.Text)
	if text == "" {
		return SendResult{}, invalid("message is empty")
	}
	g, bots, err := p.readGroup(ctx, host, strings.TrimSpace(in.ID))
	if err != nil {
		return SendResult{}, err
	}
	msg, err := p.postMessage(ctx, host, g.ID, GroupMessage{Author: AuthorUser, Text: text, At: time.Now().UnixMilli()})
	if err != nil {
		return SendResult{}, err
	}
	recipients := userRecipients(g, bots, text)
	p.mu.Lock()
	rt := p.runtimeLocked(g.ID)
	rt.concurrency = g.concurrency()
	// 每轮都按记录取成员的模型，配置里改了模型，下一轮就用新的。
	for _, b := range bots {
		rt.models[b.ID] = b.Model
	}
	round := &roundState{seq: msg.Seq, goal: previewOf(text), at: msg.At, wakes: map[string]int{}}
	rt.rounds = append(rt.rounds, round)
	for _, id := range recipients {
		rt.enqueueLocked(round, g, id, msg.Seq, AuthorUser)
	}
	var judging context.Context
	if len(recipients) == 0 {
		judging = p.startRouteLocked(round, g.owner())
	}
	rt.trimRoundsLocked()
	routeHost := p.host
	p.mu.Unlock()
	if judging != nil {
		if routeHost == nil {
			routeHost = host
		}
		go p.judge(judging, routeHost, rt, round, g, bots, msg)
		p.notify(ctx, host, "", EventGroupActivity, g.ID)
	} else {
		p.pump(g.ID)
	}
	if len(recipients) == 0 {
		recipients = []string{}
	}
	return SendResult{Message: msg, Recipients: recipients}, nil
}

// trimRoundsLocked 只保留最近的若干轮，进行中的轮次不丢。
func (rt *groupRuntime) trimRoundsLocked() {
	for len(rt.rounds) > maxKeptRounds && !rt.rounds[0].active() {
		rt.rounds = rt.rounds[1:]
	}
}

// postMessage 追加群消息，并把最新一条的摘要记到群记录上供左栏显示。
func (p *botsPlugin) postMessage(ctx context.Context, host *pluginsdk.Host, groupID string, msg GroupMessage) (GroupMessage, error) {
	msg, err := p.appendLog(groupID, msg)
	if err != nil {
		return GroupMessage{}, err
	}
	_, _ = p.mutateGroup(ctx, host, groupID, func(g *Group) error {
		if msg.Seq <= g.LastSeq {
			return errors.New("stale")
		}
		g.LastSeq, g.LastAt = msg.Seq, msg.At
		if msg.Text != "" {
			g.LastAuthor, g.LastPreview = msg.Author, previewOf(msg.Text)
		}
		return nil
	})
	return msg, nil
}

// pump 在并发上限内启动排在最前、且该成员没在回复的任务。
func (p *botsPlugin) pump(groupID string) {
	p.mu.Lock()
	rt := p.runtimes[groupID]
	host, life := p.host, p.life
	var start []*ReplyJob
	for rt != nil && host != nil && len(rt.running) < rt.concurrency {
		i := slices.IndexFunc(rt.queue, func(j *ReplyJob) bool { return rt.running[j.BotID] == nil })
		if i < 0 {
			break
		}
		job := rt.queue[i]
		rt.queue = slices.Delete(rt.queue, i, i+1)
		job.State, job.StartedAt = JobRunning, time.Now().UnixMilli()
		rt.running[job.BotID] = job
		start = append(start, job)
	}
	p.mu.Unlock()
	if life == nil {
		life = context.Background()
	}
	for _, job := range start {
		go p.runJob(life, host, groupID, job)
	}
	if len(start) > 0 {
		p.notify(life, host, "", EventGroupActivity, groupID)
	}
}

// runJob 跑完一次成员回复并收尾；进程退出（life 取消）时不再写回。
func (p *botsPlugin) runJob(life context.Context, host *pluginsdk.Host, groupID string, job *ReplyJob) {
	out := p.executeJob(life, host, groupID, job)
	if life.Err() != nil {
		return
	}
	p.finishJob(life, host, groupID, job, out)
}

// executeJob 把这一轮输入发给成员会话，等它回到空闲，再按这一轮怎么结束的判断回复是否成功。
func (p *botsPlugin) executeJob(ctx context.Context, host *pluginsdk.Host, groupID string, job *ReplyJob) jobOutcome {
	g, bots, err := p.readGroup(ctx, host, groupID)
	if err != nil {
		return failed(FailError, err.Error())
	}
	member, ok := g.member(job.BotID)
	self := indexOfBot(bots, job.BotID)
	if !ok || self < 0 {
		return failed(FailUnavailable, "")
	}
	// 重试时成员已经看过触发消息，从触发消息前一条读起，保证它还在。
	msgs, err := p.readLog(groupID, min(member.Seen, job.Trigger-1), 0)
	if err != nil {
		return failed(FailError, err.Error())
	}
	in := turnInput{locale: host.Locale(), group: g, self: bots[self], bots: bots}
	found := false
	for _, m := range msgs {
		switch {
		case m.Seq == job.Trigger:
			in.trigger, found = m, true
		case m.Seq < job.Trigger && m.Author != job.BotID && m.Status != StatusFailed:
			in.history = append(in.history, m)
		}
	}
	if !found {
		return failed(FailUnavailable, "")
	}
	base, err := p.report(ctx, host, member.SessionID)
	if err != nil {
		return failed(FailError, err.Error())
	}
	// 超限时宿主在执行前就拒绝了，重发不会让成员收到两次。
	start := pluginapi.SubsessionStartRequest{SessionID: member.SessionID, Prompt: in.render(), Model: job.model}
	if err := retryQuota(ctx, func() error {
		_, err := host.Subsessions().Start(ctx, start)
		return err
	}); err != nil {
		return failed(FailError, err.Error())
	}
	// 输入送到了才记成看过；没送到时重试还能带上这段聊天。
	_, _ = p.mutateGroup(ctx, host, groupID, func(g *Group) error {
		for i := range g.Members {
			if g.Members[i].BotID == job.BotID && g.Members[i].Seen < job.Trigger {
				g.Members[i].Seen = job.Trigger
			}
		}
		return nil
	})
	final, err := p.awaitIdle(ctx, host, member.SessionID, base.MessageCount)
	p.mu.Lock()
	stopped := job.stopReq
	p.mu.Unlock()
	switch {
	case err != nil && stopped:
		return jobOutcome{state: JobStopped}
	case errors.Is(err, errNeverStarted):
		return failed(FailNotStarted, "")
	case err != nil:
		return failed(FailError, err.Error())
	}
	return finalOutcome(stopped, base, final)
}

// sessionReport 是从成员会话汇报里取出的几项；StopReason、StopError 说明最近一轮怎么结束的。
type sessionReport struct {
	Status       string
	MessageCount int
	Text         string
	StopReason   string
	StopError    string
}

func (r sessionReport) running() bool { return r.Status == "running" }

func (p *botsPlugin) report(ctx context.Context, host *pluginsdk.Host, sessionID string) (sessionReport, error) {
	var res pluginapi.SubsessionReportResponse
	err := retryQuota(ctx, func() (err error) {
		res, err = host.Subsessions().Report(ctx, pluginapi.SubsessionReportRequest{SessionID: sessionID})
		return err
	})
	if err != nil {
		return sessionReport{}, err
	}
	var raw struct {
		Status       string `json:"status"`
		MessageCount int    `json:"messageCount"`
		StopReason   string `json:"stopReason"`
		StopError    string `json:"stopError"`
	}
	if len(res.Report) > 0 {
		_ = json.Unmarshal(res.Report, &raw)
	}
	return sessionReport{
		Status: raw.Status, MessageCount: raw.MessageCount, Text: strings.TrimSpace(res.ResultText),
		StopReason: raw.StopReason, StopError: raw.StopError,
	}, nil
}

var errNeverStarted = errors.New("bots: member turn never started")

// awaitIdle 等成员这一轮结束：先确认它真的开始了（会话转入运行或消息变多），再阻塞等它回到空闲。
func (p *botsPlugin) awaitIdle(ctx context.Context, host *pluginsdk.Host, sessionID string, base int) (sessionReport, error) {
	started := false
	deadline := time.Now().Add(startGrace)
	for {
		rep, err := p.report(ctx, host, sessionID)
		if err != nil {
			return rep, err
		}
		started = started || rep.running() || rep.MessageCount > base
		switch {
		case started && !rep.running():
			return rep, nil
		case !started && time.Now().After(deadline):
			return rep, errNeverStarted
		case !started:
			if !sleepCtx(ctx, pollInterval) {
				return rep, ctx.Err()
			}
			continue
		}
		if _, err := host.Subsessions().Wait(ctx, pluginapi.SubsessionWaitRequest{
			SessionID: sessionID, TimeoutMs: waitSlice.Milliseconds(),
		}); err != nil && !sleepCtx(ctx, time.Second) {
			return rep, ctx.Err()
		}
	}
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// finishJob 把回复写回群里，按回复里的 @ 安排接力，再继续调度。
func (p *botsPlugin) finishJob(ctx context.Context, host *pluginsdk.Host, groupID string, job *ReplyJob, out jobOutcome) {
	status := ""
	if out.state != JobDone {
		status = out.state
	}
	msg, err := p.postMessage(ctx, host, groupID, GroupMessage{
		Author: job.BotID, Text: out.text, At: time.Now().UnixMilli(), Round: job.Round,
		ReplyTo: job.Trigger, By: job.By, StartedAt: job.StartedAt, Status: status,
		Reason: out.reason, Error: out.detail,
	})
	var relays []string
	g, bots, gerr := p.readGroup(ctx, host, groupID)
	if err == nil && gerr == nil && out.state == JobDone {
		relays = relayTargets(g, bots, job.BotID, out.text)
	}
	p.mu.Lock()
	job.State, job.EndedAt = out.state, time.Now().UnixMilli()
	if err == nil {
		job.ReplySeq = msg.Seq
	}
	if rt := p.runtimes[groupID]; rt != nil {
		if rt.running[job.BotID] == job {
			delete(rt.running, job.BotID)
		}
		if round := rt.roundLocked(job.Round); round != nil && !round.stopped {
			for _, id := range relays {
				if round.relays >= maxRelaysPerRound {
					break
				}
				if round.wakes[id] >= maxWakesPerMember {
					continue
				}
				round.relays++
				rt.enqueueLocked(round, g, id, msg.Seq, job.BotID)
			}
		}
	}
	p.mu.Unlock()
	p.notify(ctx, host, "", EventGroupActivity, groupID)
	p.pump(groupID)
}

func (rt *groupRuntime) roundLocked(seq int64) *roundState {
	for _, r := range rt.rounds {
		if r.seq == seq {
			return r
		}
	}
	return nil
}

type stopArgs struct {
	ID    string `json:"id"`
	BotID string `json:"botId,omitempty"`
}

func (p *botsPlugin) rpcGroupStop(ctx context.Context, host *pluginsdk.Host, raw json.RawMessage) (map[string]bool, error) {
	var in stopArgs
	if err := decodeArgs(raw, &in); err != nil {
		return nil, err
	}
	p.stopReplies(ctx, host, strings.TrimSpace(in.ID), strings.TrimSpace(in.BotID))
	return map[string]bool{"ok": true}, nil
}

// stopReplies 撤掉排队中的回复并停止正在回复的成员；botID 为空表示整个群，同时不再接力。
func (p *botsPlugin) stopReplies(ctx context.Context, host *pluginsdk.Host, groupID, botID string) {
	now := time.Now().UnixMilli()
	var sessions []string
	p.mu.Lock()
	rt := p.runtimes[groupID]
	if rt != nil {
		rt.queue = slices.DeleteFunc(rt.queue, func(j *ReplyJob) bool {
			if botID != "" && j.BotID != botID {
				return false
			}
			j.State, j.EndedAt = JobStopped, now
			return true
		})
		for id, j := range rt.running {
			if botID == "" || id == botID {
				j.stopReq = true
				sessions = append(sessions, j.SessionID)
			}
		}
		if botID == "" {
			for _, r := range rt.rounds {
				r.stopped = true
				// 群主还在判断的轮次直接撤掉判断，谁也不再派。
				if r.route != nil && r.route.State == RouteJudging {
					r.route.State = RouteStopped
					r.cancelRoute()
				}
			}
		}
	}
	p.mu.Unlock()
	for _, sid := range sessions {
		payload, _ := json.Marshal(map[string]string{"sessionId": sid})
		_, _ = host.Capability(ctx, pluginapi.CapSessionsWrite, "stop", "", sid, payload)
	}
	if rt != nil {
		p.notify(ctx, host, "", EventGroupActivity, groupID)
	}
}

// StateResult 是 bots.group.state 的返回值：最近若干轮的回复调度，旧到新。
type StateResult struct {
	Rounds []Round `json:"rounds"`
	Active bool    `json:"active"`
}

// rpcGroupState 合并内存里的调度记录与消息文件：重启前的轮次按消息里的回复还原。
func (p *botsPlugin) rpcGroupState(ctx context.Context, host *pluginsdk.Host, raw json.RawMessage) (StateResult, error) {
	var in idArgs
	if err := decodeArgs(raw, &in); err != nil {
		return StateResult{}, err
	}
	g, _, err := p.readGroup(ctx, host, strings.TrimSpace(in.ID))
	if err != nil {
		return StateResult{}, err
	}
	msgs, err := p.readLog(g.ID, 0, maxListedMessage)
	if err != nil {
		return StateResult{}, err
	}
	live := map[int64]Round{}
	res := StateResult{Rounds: []Round{}}
	p.mu.Lock()
	if rt := p.runtimes[g.ID]; rt != nil {
		for _, r := range rt.rounds {
			out := Round{Seq: r.seq, Goal: r.goal, At: r.at, Jobs: make([]ReplyJob, 0, len(r.jobs))}
			if r.route != nil {
				route := *r.route
				route.Picked = slices.Clone(route.Picked)
				out.Route = &route
			}
			for _, j := range r.jobs {
				out.Jobs = append(out.Jobs, *j)
			}
			live[r.seq] = out
			res.Active = res.Active || r.active()
		}
	}
	p.mu.Unlock()
	res.Rounds = roundsFromLog(g, msgs, live)
	return res, nil
}

// roundsFromLog 以消息文件里的用户消息为轴排出轮次；内存里有的用内存记录，没有的用回复消息还原。
func roundsFromLog(g Group, msgs []GroupMessage, live map[int64]Round) []Round {
	var out []Round
	for _, m := range msgs {
		if m.Author != AuthorUser {
			continue
		}
		if r, ok := live[m.Seq]; ok {
			out = append(out, r)
			continue
		}
		if r := roundFromLog(g, msgs, m); len(r.Jobs) > 0 {
			out = append(out, r)
		}
	}
	if len(out) > maxKeptRounds {
		out = out[len(out)-maxKeptRounds:]
	}
	if out == nil {
		out = []Round{}
	}
	return out
}

// roundFromLog 用日志还原用户消息 user 引出的那一轮回复。
func roundFromLog(g Group, msgs []GroupMessage, user GroupMessage) Round {
	r := Round{Seq: user.Seq, Goal: previewOf(user.Text), At: user.At, Jobs: []ReplyJob{}}
	for _, x := range msgs {
		if x.Round != user.Seq || x.Author == AuthorUser {
			continue
		}
		state := JobDone
		if x.Status != "" {
			state = x.Status
		}
		sid := ""
		if mem, ok := g.member(x.Author); ok {
			sid = mem.SessionID
		}
		// 从日志还原的回复用负的消息序号当 ID：稳定、唯一，也不会和运行时递增的正 ID 撞上。
		r.Jobs = append(r.Jobs, ReplyJob{
			ID: -x.Seq, Round: user.Seq, BotID: x.Author, SessionID: sid, Trigger: x.ReplyTo, By: x.By, State: state,
			StartedAt: x.StartedAt, EndedAt: x.At, ReplySeq: x.Seq,
		})
	}
	return r
}

type routeArgs struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// rpcGroupRoute 预览一条草稿发出去后谁会回复，供输入框上方的提示行使用；谁都没 @ 时为空，发出后由群主判断。
func (p *botsPlugin) rpcGroupRoute(ctx context.Context, host *pluginsdk.Host, raw json.RawMessage) (map[string][]string, error) {
	var in routeArgs
	if err := decodeArgs(raw, &in); err != nil {
		return nil, err
	}
	g, bots, err := p.readGroup(ctx, host, strings.TrimSpace(in.ID))
	if err != nil {
		return nil, err
	}
	ids := userRecipients(g, bots, in.Text)
	if len(ids) == 0 {
		ids = []string{}
	}
	return map[string][]string{"recipients": ids}, nil
}

type messagesArgs struct {
	ID    string `json:"id"`
	After int64  `json:"after,omitempty"`
}

// rpcGroupMessages 返回序号大于 after 的群消息，最多最近 400 条。
func (p *botsPlugin) rpcGroupMessages(ctx context.Context, host *pluginsdk.Host, raw json.RawMessage) (map[string][]GroupMessage, error) {
	var in messagesArgs
	if err := decodeArgs(raw, &in); err != nil {
		return nil, err
	}
	g, _, err := p.readGroup(ctx, host, strings.TrimSpace(in.ID))
	if err != nil {
		return nil, err
	}
	msgs, err := p.readLog(g.ID, in.After, maxListedMessage)
	if err != nil {
		return nil, err
	}
	if msgs == nil {
		msgs = []GroupMessage{}
	}
	return map[string][]GroupMessage{"messages": msgs}, nil
}
