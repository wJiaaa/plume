// group_rows.go 维护群消息时间线的唯一内存行身份表、段合并与画面串行排队判定模型，
// 将正式消息、进行中回复、进度先到未落定回复与唯一等待行统一为稳定列表供 group_timeline 与 group_page 消费。
package bots

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
)

// turnIdentity 以作者与本轮开始毫秒对齐任务和正式消息（后端写入同一对值，不受重启任务 ID 归零影响）。
type turnIdentity struct {
	author    string
	startedAt int64
}

// jobIdentity 在等待态尚无 startedAt 时标识任务，附带 round 防止重启后小数字 job.ID 撞键。
type jobIdentity struct {
	round int64
	jobID int64
}

// rowEntry 保存单条时间线项从「等着接话 → 回复中 → 进度先到 → 正式消息」不变的身份与状态。
type rowEntry struct {
	id               uint64
	key, author, by  string
	project          string
	startedAt        int64
	lastSid          string
	lastText         string
	job              replyJob
	msg              groupMessage
	hasJob, hasMsg   bool
	waiting, seenRun bool
	liveAtMount      bool
	entered          bool
	nextRoundStarted bool
	displayStarted   bool
	waitedInQueue    bool
	seenStream       bool
	settled          *ui.Signal[bool]
	heightSettled    *ui.Signal[bool]
	primed           *ui.Signal[bool]
}

// timelineSeg 是合并连续同人拍档发言后的一整段（用户消息和系统提示各自独立一段）。
type timelineSeg struct {
	id     uint64
	author string
	items  []uint64
}

// timelineRowTable 维护当前群聊内消息与进行中回复的唯一内存行身份表（不持久化、重启重新分配）。
type timelineRowTable struct {
	nextID      uint64
	msgID       map[int64]uint64
	turnID      map[turnIdentity]uint64
	jobID       map[jobIdentity]uint64
	jobStarted  map[jobIdentity]int64
	usedKeys    map[string]bool
	entries     map[uint64]*rowEntry
	cacheValid  bool
	cacheRev    uint64
	cacheLoaded bool
	cacheMsgs   int
	cacheRounds int
	cachedSegs  []timelineSeg
	segIndex    map[uint64]int
	itemOrder   map[uint64]int
	liveIDs     []uint64
	pileJobs    []replyJob
	pileSegID   uint64
}

func (e *rowEntry) doneInDisplay() bool {
	if !e.liveAtMount {
		return true
	}
	if !e.hasMsg {
		return e.hasJob && (e.job.State == jobStopped || e.job.State == jobFailed)
	}
	if e.msg.Status != "" || strings.TrimSpace(e.msg.Text) == "" {
		return true
	}
	return e.settled != nil && e.settled.Peek() &&
		(e.heightSettled == nil || e.heightSettled.Peek()) &&
		(e.displayStarted || !e.waitedInQueue)
}

func newTimelineRowTable() *timelineRowTable {
	return &timelineRowTable{
		msgID: map[int64]uint64{}, turnID: map[turnIdentity]uint64{},
		jobID: map[jobIdentity]uint64{}, jobStarted: map[jobIdentity]int64{},
		usedKeys: map[string]bool{}, entries: map[uint64]*rowEntry{},
	}
}

func (c *groupConv) ensureRows() *timelineRowTable {
	if c.rows == nil {
		c.rows = newTimelineRowTable()
	}
	return c.rows
}

func (rt *timelineRowTable) allocKey(base string) string {
	if !rt.usedKeys[base] {
		rt.usedKeys[base] = true
		return base
	}
	for i := 1; ; i++ {
		if k := base + "-r" + itoa(int64(i)); !rt.usedKeys[k] {
			rt.usedKeys[k] = true
			return k
		}
	}
}

func (rt *timelineRowTable) bindMsg(gid string, m groupMessage) *rowEntry {
	var id uint64
	if isReplyAuthor(m.Author) && m.StartedAt > 0 {
		id = rt.turnID[turnIdentity{m.Author, m.StartedAt}]
	}
	if id == 0 {
		id = rt.msgID[m.Seq]
	}
	if id == 0 {
		rt.nextID++
		id = rt.nextID
		rt.entries[id] = &rowEntry{id: id, key: rt.allocKey("bots-msg-" + gid + "-" + itoa(m.Seq)), author: m.Author}
	}
	rt.msgID[m.Seq] = id
	if isReplyAuthor(m.Author) && m.StartedAt > 0 {
		rt.turnID[turnIdentity{m.Author, m.StartedAt}] = id
	}
	e := rt.entries[id]
	e.msg, e.hasMsg, e.author, e.waiting = m, true, m.Author, false
	if m.StartedAt > 0 {
		e.startedAt = m.StartedAt
	}
	if e.by == "" {
		e.by = m.By
	}
	if e.project == "" {
		e.project = m.Project
	}
	return e
}

func (rt *timelineRowTable) lookupJob(j replyJob) *rowEntry {
	if j.StartedAt > 0 {
		if id := rt.turnID[turnIdentity{j.BotID, j.StartedAt}]; id != 0 {
			return rt.entries[id]
		}
	}
	jk := jobIdentity{j.Round, j.ID}
	if id := rt.jobID[jk]; id != 0 {
		if old := rt.jobStarted[jk]; old > 0 && j.StartedAt > 0 && old != j.StartedAt {
			return nil
		}
		return rt.entries[id]
	}
	return nil
}

func (rt *timelineRowTable) bindJob(gid string, j replyJob) *rowEntry {
	jk := jobIdentity{j.Round, j.ID}
	e := rt.lookupJob(j)
	if e == nil {
		rt.nextID++
		id := rt.nextID
		e = &rowEntry{
			id: id, key: rt.allocKey("bots-live-" + gid + "-" + itoa(j.ID)),
			author: j.BotID, by: j.By, project: j.Project, liveAtMount: true,
			// 默认 true 保证不回写 Settled 的轻量测试替身不卡死；真实宿主在流式与积压未完期间写入 false。
			settled:       ui.NewSignal(true),
			heightSettled: ui.NewSignal(true),
			primed:        ui.NewSignal(false),
		}
		rt.entries[id] = e
	}
	rt.jobID[jk] = e.id
	if j.StartedAt > 0 {
		rt.jobStarted[jk] = j.StartedAt
		rt.turnID[turnIdentity{j.BotID, j.StartedAt}] = e.id
		e.startedAt = j.StartedAt
	}
	e.job, e.hasJob, e.author = j, true, j.BotID
	if j.By != "" {
		e.by = j.By
	}
	if j.Project != "" {
		e.project = j.Project
	}
	if j.SessionID != "" {
		e.lastSid = j.SessionID
	}
	return e
}

func (rt *timelineRowTable) dropPendingJob(existing *rowEntry, j replyJob) {
	existing.waiting = false
	delete(rt.entries, existing.id)
	delete(rt.usedKeys, existing.key)
	delete(rt.jobID, jobIdentity{j.Round, j.ID})
	delete(rt.jobStarted, jobIdentity{j.Round, j.ID})
	if existing.startedAt > 0 {
		delete(rt.turnID, turnIdentity{existing.author, existing.startedAt})
	}
}

func (rt *timelineRowTable) resetAfterReplace(msgs []groupMessage, rounds []replyRound) {
	validMsg := make(map[int64]bool, len(msgs))
	validTurn := make(map[turnIdentity]bool, len(msgs))
	for _, m := range msgs {
		validMsg[m.Seq] = true
		if isReplyAuthor(m.Author) && m.StartedAt > 0 {
			validTurn[turnIdentity{m.Author, m.StartedAt}] = true
		}
	}
	validJob := make(map[jobIdentity]bool)
	for _, r := range rounds {
		for _, j := range r.Jobs {
			validJob[jobIdentity{j.Round, j.ID}] = true
			if j.StartedAt > 0 {
				validTurn[turnIdentity{j.BotID, j.StartedAt}] = true
			}
		}
	}
	keepID := map[uint64]bool{}
	for seq, id := range rt.msgID {
		if validMsg[seq] {
			keepID[id] = true
		} else {
			delete(rt.msgID, seq)
		}
	}
	for jk, id := range rt.jobID {
		if validJob[jk] {
			keepID[id] = true
		} else {
			delete(rt.jobID, jk)
			delete(rt.jobStarted, jk)
		}
	}
	for tk, id := range rt.turnID {
		if validTurn[tk] {
			keepID[id] = true
		} else {
			delete(rt.turnID, tk)
		}
	}
	for id, e := range rt.entries {
		if !keepID[id] {
			delete(rt.entries, id)
			delete(rt.usedKeys, e.key)
		} else if e.hasMsg && !validMsg[e.msg.Seq] {
			e.hasMsg, e.msg = false, groupMessage{}
		}
	}
	rt.cacheValid = false
}

// replySession 返回写出这条回复的成员会话，宿主按它的工作区解析正文里的文件链接；找不到时为空。
func (c *groupConv) replySession(seq int64) string {
	for _, r := range c.rounds {
		for _, j := range r.Jobs {
			if j.ReplySeq == seq {
				return j.SessionID
			}
		}
	}
	return ""
}

// jobSession 返回回复 id 此刻所在的成员会话；开工后才开的会话要等群状态刷新才认得出，找不到时为空。
func (c *groupConv) jobSession(id int64) string {
	for _, r := range c.rounds {
		for _, j := range r.Jobs {
			if j.ID == id {
				return j.SessionID
			}
		}
	}
	return ""
}

// latestJobs 返回所有轮次里处于 state 的回复，按排队先后。
func (c *groupConv) latestJobs(state string) []replyJob {
	var out []replyJob
	for _, r := range c.rounds {
		for _, j := range r.Jobs {
			if j.State == state {
				out = append(out, j)
			}
		}
	}
	slices.SortStableFunc(out, func(a, b replyJob) int { return int(a.ID - b.ID) })
	return out
}

// rowEntryByID 返回行身份对应的当前条目。
func (c *groupConv) rowEntryByID(id uint64) (*rowEntry, bool) {
	e, ok := c.ensureRows().entries[id]
	return e, ok
}

// rowSessionID 返回某一行当前对应的成员会话 ID。
func (c *groupConv) rowSessionID(id uint64) string {
	e, ok := c.rowEntryByID(id)
	if !ok {
		return ""
	}
	if e.hasMsg {
		if sid := c.replySession(e.msg.Seq); sid != "" {
			return sid
		}
	}
	if e.hasJob && e.job.SessionID != "" {
		return e.job.SessionID
	}
	return e.lastSid
}

// timelineSegs 将正式消息、进行中回复、进度先到未落定回复与唯一等待行合成为同一条稳定列表，
// 同一 rev 内复用缓存与段下标映射，保证 200 条历史消息下各子项查询保持 O(1)。
func (c *groupConv) timelineSegs() []timelineSeg {
	rt := c.ensureRows()
	rev := c.rev.Peek()
	if rt.cacheValid && rt.cacheRev == rev && rt.cacheLoaded == c.loaded && rt.cacheMsgs == len(c.msgs) && rt.cacheRounds == len(c.rounds) {
		return rt.cachedSegs
	}
	var lastMsgSeq int64
	if n := len(c.msgs); n > 0 {
		lastMsgSeq = c.msgs[n-1].Seq
	}
	// 先收集每个成员会话出现过的最大 startedAt，仅当同一会话已开启下一轮时才切换工具卡闭区间防串轮。
	maxStarted := map[string]int64{}
	for _, r := range c.rounds {
		for _, j := range r.Jobs {
			if j.SessionID != "" && j.StartedAt > maxStarted[j.SessionID] {
				maxStarted[j.SessionID] = j.StartedAt
			}
		}
	}
	// 刷新缓存前先清空上一次折叠等待行记录。
	rt.pileJobs, rt.pileSegID = nil, 0
	// 第一步：按消息序号绑定全部可见消息，保证消息先到时立刻占住 turnIdentity。
	var segs []timelineSeg
	seenInSeg := map[uint64]bool{}
	appendSeg := func(e *rowEntry, allowMerge bool) {
		if allowMerge && isReplyAuthor(e.author) && len(segs) > 0 && isReplyAuthor(segs[len(segs)-1].author) && segs[len(segs)-1].author == e.author {
			segs[len(segs)-1].items = append(segs[len(segs)-1].items, e.id)
		} else {
			segs = append(segs, timelineSeg{id: e.id, author: e.author, items: []uint64{e.id}})
		}
		seenInSeg[e.id] = true
	}
	var deferredMsgs []*rowEntry
	firstActiveSeen := false
	lastActiveAuthor := ""
	for _, m := range c.msgs {
		if !visibleMsg(m) {
			continue
		}
		e := rt.bindMsg(c.gid, m)
		e.waiting = false
		if e.liveAtMount && !e.doneInDisplay() {
			if firstActiveSeen && !e.displayStarted && (len(deferredMsgs) > 0 || e.author != lastActiveAuthor) {
				e.waitedInQueue = true
				deferredMsgs = append(deferredMsgs, e)
				continue
			}
			firstActiveSeen = true
			lastActiveAuthor = e.author
		}
		appendSeg(e, true)
	}
	// 第二步：按排队先后处理所有轮次任务。进度先到但消息未到时留住行；停止/失败且确实无消息时收掉。
	var jobs []replyJob
	for _, r := range c.rounds {
		jobs = append(jobs, r.Jobs...)
	}
	slices.SortStableFunc(jobs, func(a, b replyJob) int { return int(a.ID - b.ID) })
	var liveTail []*rowEntry
	for _, j := range jobs {
		existing := rt.lookupJob(j)
		if existing != nil && existing.hasMsg {
			e := rt.bindJob(c.gid, j)
			e.waiting = false
			continue
		}
		switch j.State {
		case jobRunning:
			e := rt.bindJob(c.gid, j)
			e.seenRun, e.waiting = true, false
			liveTail = append(liveTail, e)
		case jobDone:
			if existing != nil && existing.seenRun && !existing.hasMsg {
				// 后端写消息失败时同锁置 done 且 ReplySeq=0，不会再有消息到达，直接收掉防挡住后续排队。
				gone := j.ReplySeq == 0 || (c.loaded && lastMsgSeq >= j.ReplySeq)
				if !gone {
					e := rt.bindJob(c.gid, j)
					e.waiting = false
					liveTail = append(liveTail, e)
				} else {
					rt.dropPendingJob(existing, j)
				}
			}
		case jobStopped, jobFailed:
			if existing != nil && existing.seenRun && !existing.hasMsg && j.ReplySeq > 0 && !(c.loaded && lastMsgSeq >= j.ReplySeq) {
				e := rt.bindJob(c.gid, j)
				e.waiting = false
				liveTail = append(liveTail, e)
			} else if existing != nil && !existing.hasMsg {
				rt.dropPendingJob(existing, j)
			}
		}
	}
	var deferredJobs []replyJob
	for _, e := range liveTail {
		if seenInSeg[e.id] {
			continue
		}
		if firstActiveSeen && !e.displayStarted && (len(deferredMsgs) > 0 || len(deferredJobs) > 0 || e.author != lastActiveAuthor) {
			e.waitedInQueue = true
			deferredJobs = append(deferredJobs, e.job)
			continue
		}
		firstActiveSeen = true
		lastActiveAuthor = e.author
		appendSeg(e, true)
	}
	// 第三步：按画面视角汇总所有尚未上屏的等待成员（含后台已抢跑但前一位尚未放完者），
	// 排除同最后一段作者相同的续条，不另起「等着接话」行；>=2 位时复用最后一位的行身份折叠显示，避免消失掉高。
	tailAuthor := lastActiveAuthor
	if tailAuthor == "" && len(segs) > 0 && isReplyAuthor(segs[len(segs)-1].author) {
		tailAuthor = segs[len(segs)-1].author
	}
	var waitCandidates []replyJob
	for _, e := range deferredMsgs {
		j := e.job
		if !e.hasJob {
			j = replyJob{BotID: e.author, StartedAt: e.startedAt}
		}
		waitCandidates = append(waitCandidates, j)
	}
	waitCandidates = append(waitCandidates, deferredJobs...)
	waitCandidates = append(waitCandidates, c.waitingJobs()...)
	seenWaitBot := map[string]bool{}
	var pileList []replyJob
	for _, j := range waitCandidates {
		if j.BotID == "" || j.BotID == tailAuthor || seenWaitBot[j.BotID] {
			continue
		}
		seenWaitBot[j.BotID] = true
		pileList = append(pileList, j)
	}
	if len(pileList) >= 1 {
		lastW := pileList[len(pileList)-1]
		e := rt.bindJob(c.gid, lastW)
		if !seenInSeg[e.id] {
			e.waiting = true
			appendSeg(e, false)
			if len(pileList) >= 2 {
				rt.pileJobs = pileList
				rt.pileSegID = e.id
			}
		}
	}
	// 刷新每条已完成消息的 nextRoundStarted 标记，并建立 O(1) 项顺序表与活跃候选列表供画面串行排队判定。
	itemOrder := map[uint64]int{}
	var liveIDs []uint64
	order := 0
	for _, sg := range segs {
		for _, id := range sg.items {
			itemOrder[id] = order
			order++
			if e, ok := rt.entries[id]; ok && e.liveAtMount && !e.doneInDisplay() {
				liveIDs = append(liveIDs, id)
			}
		}
	}
	for _, e := range rt.entries {
		if e.hasMsg && e.startedAt > 0 {
			sid := c.rowSessionID(e.id)
			e.nextRoundStarted = sid != "" && maxStarted[sid] > e.startedAt
		} else {
			e.nextRoundStarted = false
		}
	}
	segIdx := make(map[uint64]int, len(segs))
	for i, sg := range segs {
		segIdx[sg.id] = i
	}
	rt.cachedSegs, rt.segIndex, rt.itemOrder, rt.liveIDs = segs, segIdx, itemOrder, liveIDs
	rt.cacheRev = rev
	rt.cacheLoaded = c.loaded
	rt.cacheMsgs = len(c.msgs)
	rt.cacheRounds = len(c.rounds)
	rt.cacheValid = true
	return segs
}

// invalidateSegs 使当前群时间线分段缓存失效并触发刷新（如前一位高度追平放行下一位时）。
func (c *groupConv) invalidateSegs() {
	c.ensureRows().cacheValid = false
	c.bump()
}

// pileJobsForSeg 在该段承载 2 位及以上折叠等待成员时返回排队列表，否则返回 nil。
func (c *groupConv) pileJobsForSeg(segID uint64) []replyJob {
	_ = c.rev.Get()
	_ = c.timelineSegs()
	rt := c.ensureRows()
	if segID == 0 || rt.pileSegID != segID || len(rt.pileJobs) < 2 {
		return nil
	}
	return rt.pileJobs
}

// segByID 按 rev 缓存的 O(1) 索引返回段及其在时间线中的位置。
func (c *groupConv) segByID(segID uint64) (timelineSeg, int, bool) {
	segs := c.timelineSegs()
	idx, ok := c.ensureRows().segIndex[segID]
	if !ok || idx < 0 || idx >= len(segs) {
		return timelineSeg{}, -1, false
	}
	return segs[idx], idx, true
}

// activeSpeakerID 仅扫描活跃候选列表 liveIDs（通常 0–2 项），返回当前台上唯一正在发言/放字的项 ID；
// 无未放完项时返回 0。历史消息、失败、停止、无正文与减少动效下均立刻放行，绝不卡住后续排队。
func (c *groupConv) activeSpeakerID(deps hostKit) uint64 {
	_ = c.rev.Get()
	_ = c.timelineSegs()
	rt := c.ensureRows()
	for _, id := range rt.liveIDs {
		e, ok := rt.entries[id]
		if !ok || !e.liveAtMount {
			continue
		}
		if e.hasMsg && (e.msg.Status != "" || strings.TrimSpace(e.msg.Text) == "") {
			continue
		}
		if !e.hasMsg && e.hasJob && (e.job.State == jobStopped || e.job.State == jobFailed) {
			continue
		}
		if !e.hasMsg && e.waiting {
			continue
		}
		if !e.hasMsg && e.hasJob && e.job.State == jobRunning {
			return id
		}
		if e.settled != nil && !e.settled.Get() {
			return id
		}
		if e.heightSettled != nil && !e.heightSettled.Get() {
			return id
		}
		if !e.hasMsg && e.seenRun {
			return id
		}
		if e.hasMsg && !e.displayStarted && e.waitedInQueue {
			return id
		}
	}
	return 0
}

// isDisplayWaiting 报告该项在画面上是否应显示「等着接话」且隐藏正文（含后台已抢跑但前一位尚未放完的情况）。
func (c *groupConv) isDisplayWaiting(id uint64, deps hostKit) bool {
	if e, ok := c.rowEntryByID(id); ok && e.hasMsg && e.doneInDisplay() {
		return false
	}
	_ = c.rev.Get()
	e, ok := c.rowEntryByID(id)
	if !ok || (e.hasMsg && !e.liveAtMount) {
		return false
	}
	if e.hasMsg && (e.msg.Status != "" || strings.TrimSpace(e.msg.Text) == "") {
		return false
	}
	if e.waiting {
		return true
	}
	active := c.activeSpeakerID(deps)
	if active == 0 || active == id {
		return false
	}
	order := c.ensureRows().itemOrder
	if curOrd, ok1 := order[id]; ok1 {
		if actOrd, ok2 := order[active]; ok2 && curOrd > actOrd {
			return true
		}
	}
	return false
}

// segCopyText 拼接这一段内已允许上屏（非「等着接话」）的正式消息正文（以空行分隔）。
func (c *groupConv) segCopyText(segID uint64, deps hostKit) string {
	_ = c.rev.Get()
	sg, _, ok := c.segByID(segID)
	if !ok {
		return ""
	}
	var parts []string
	for _, id := range sg.items {
		if e, exists := c.rowEntryByID(id); exists && e.hasMsg && !c.isDisplayWaiting(id, deps) && strings.TrimSpace(e.msg.Text) != "" {
			parts = append(parts, e.msg.Text)
		}
	}
	return strings.Join(parts, "\n\n")
}

// segHasPendingItem 报告该段末尾是否还有未落定、仍在放字/追高或画面上仍在「等着接话」的回复。
func (c *groupConv) segHasPendingItem(segID uint64, deps hostKit) bool {
	_ = c.rev.Get()
	sg, _, ok := c.segByID(segID)
	if !ok || len(sg.items) == 0 {
		return false
	}
	lastID := sg.items[len(sg.items)-1]
	e, exists := c.rowEntryByID(lastID)
	if !exists {
		return false
	}
	return !e.hasMsg || c.activeSpeakerID(deps) == lastID || c.isDisplayWaiting(lastID, deps)
}

// segGrowingLive 报告该段内任意非等待项是否仍在实时输出或放字收尾（合回续条等待时不提前熄灭前一条平滑追高）。
func (c *groupConv) segGrowingLive(segID uint64, deps hostKit) bool {
	_ = c.rev.Get()
	sg, _, ok := c.segByID(segID)
	if !ok {
		return false
	}
	for _, id := range sg.items {
		e, exists := c.rowEntryByID(id)
		if !exists || e.doneInDisplay() || c.isDisplayWaiting(id, deps) {
			continue
		}
		if (e.settled != nil && !e.settled.Get()) || (!e.hasMsg && (!e.hasJob || e.job.State == jobRunning) && deps.live(c.rowSessionID(id)).Running) {
			return true
		}
	}
	return false
}
