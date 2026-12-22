// format.go 提供「拍档」视图的纯函数：左栏排序与过滤、状态档位、头像轮换、权限档位换算、
// 群主接任与项目显示名，以及群消息时间线分段聚合、整段复制正文与间距判断。
package bots

import (
	"cmp"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"plume/internal/infra/locales"
	"plume/internal/ui/engines/pluginsurface"
)

// nowFunc 供测试固定当前时间。
var nowFunc = time.Now

// rowStatus 是左栏第二行显示的状态档位。
type rowStatus int

const (
	statusIdle rowStatus = iota
	statusReplying
	statusAwaiting
	statusFailed
)

// statusOf 按「等你确认 > 回复中 > 出错了」的优先级换算状态。等审批时会话也在运行，所以先判审批。
func statusOf(m sessionMeta) rowStatus {
	switch {
	case m.AwaitingApproval:
		return statusAwaiting
	case m.Running:
		return statusReplying
	case m.Failed:
		return statusFailed
	default:
		return statusIdle
	}
}

// mdInline 是摘要里要去掉的行内 Markdown 标记；单个 * 和 _ 保留，免得误伤乘号和 snake_case。
var mdInline = strings.NewReplacer("**", "", "__", "", "~~", "", "`", "")

// plainLine 把一段回复摘成纯文本：去掉行首的标题、引用和列表标记，以及粗体、删除线和行内代码标记。
// 左栏第二行和回复进度卡片只显示文字，不显示 Markdown 符号。
func plainLine(text string) string {
	t := strings.TrimSpace(text)
	if h := strings.TrimLeft(t, "#"); len(h) < len(t) && strings.HasPrefix(h, " ") {
		t = h
	} else if strings.HasPrefix(t, ">") {
		t = t[1:]
	} else if len(t) > 2 && strings.ContainsRune("-*+", rune(t[0])) && t[1] == ' ' {
		t = t[2:]
	} else if n := len(t) - len(strings.TrimLeft(t, "0123456789")); n > 0 && len(t) > n+1 && (t[n] == '.' || t[n] == ')') && t[n+1] == ' ' {
		t = t[n+2:]
	}
	return strings.TrimSpace(mdInline.Replace(t))
}

// botStatus 在会话状态之外再看技能草稿：有草稿待确认时，空闲或出错的拍档也显示「等你确认」。
// 回复中仍显示回复中，回复完再提醒确认。
func botStatus(b botRecord, m sessionMeta) rowStatus {
	st := statusOf(m)
	if b.PendingSkills > 0 && (st == statusIdle || st == statusFailed) {
		return statusAwaiting
	}
	return st
}

// lastActivity 返回排序用的最近活动时间：会话更新时间，缺失时退回创建时间。
func lastActivity(b botRecord, m sessionMeta) int64 {
	return max(m.UpdatedAt, b.CreatedAt)
}

// sidebarKey 是左栏一行的排序依据。
type sidebarKey struct {
	id     string
	pinned bool
	order  int
	at     int64
}

// compareSidebar 是左栏的排序：置顶的在前；同一段里没拖过的（order 为 0）在前、按最近活动倒序，拖过的按拖出来的位置排。
func compareSidebar(a, b sidebarKey) int {
	if a.pinned != b.pinned {
		if a.pinned {
			return -1
		}
		return 1
	}
	if (a.order == 0) != (b.order == 0) {
		if a.order == 0 {
			return -1
		}
		return 1
	}
	if c := cmp.Compare(a.order, b.order); c != 0 {
		return c
	}
	if c := cmp.Compare(b.at, a.at); c != 0 {
		return c
	}
	return cmp.Compare(a.id, b.id)
}

// sortedBotIDs 按左栏排序（见 compareSidebar）返回拍档 ID；query 非空时只保留名称包含它的项（不区分大小写）。
func sortedBotIDs(bots []botRecord, meta func(string) sessionMeta, query string) []string {
	q := strings.ToLower(strings.TrimSpace(query))
	items := make([]sidebarKey, 0, len(bots))
	for _, b := range bots {
		if q != "" && !strings.Contains(strings.ToLower(b.Name), q) {
			continue
		}
		items = append(items, sidebarKey{id: b.ID, pinned: b.Pinned, order: b.Order, at: lastActivity(b, meta(b.SessionID))})
	}
	slices.SortStableFunc(items, compareSidebar)
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.id
	}
	return out
}

// nextAvatar 给新拍档分一只还没被用过的小动物；全部用过后按数量轮换。
func nextAvatar(keys []string, bots []botRecord) string {
	if len(keys) == 0 {
		return ""
	}
	used := make(map[string]bool, len(bots))
	for _, b := range bots {
		used[b.Avatar] = true
	}
	for _, k := range keys {
		if !used[k] {
			return k
		}
	}
	return keys[len(bots)%len(keys)]
}

// permValues 与配置页三档分段一一对应：跟随全局、帮我批准、请求批准。
var permValues = [...]string{permFollow, permAuto, permAsk}

func permIndex(p string) int {
	if i := slices.Index(permValues[:], p); i >= 0 {
		return i
	}
	return 0
}

func permValue(i int) string {
	if i < 0 || i >= len(permValues) {
		return permFollow
	}
	return permValues[i]
}

// permAllowed 报告档位在全局设置下是否允许。只能收紧：全局是「请求批准」时，「帮我批准」更宽松，不允许。
func permAllowed(p, global string) bool {
	return !(global == permAsk && p == permAuto)
}

// effectivePerm 是拍档实际生效的档位：跟随全局就是全局档位，否则取拍档自己和全局里更严的，和宿主开轮时的算法一致。
// 项目设置还能按项目再收紧，那要看在哪个项目里干活，这里不算。
func effectivePerm(own, global string) string {
	if global != permAsk && global != permAuto && global != permFull {
		global = permAuto // 和核心一样，没设过就是「帮我批准」
	}
	if own == permFollow || permRank(own) >= permRank(global) {
		return global
	}
	return own
}

// permRank 是档位的宽松程度：请求批准最严，完全访问最宽。
func permRank(p string) int {
	switch p {
	case permAsk:
		return 0
	case permAuto:
		return 1
	default:
		return 2
	}
}

// permLabel 是档位在界面上的叫法，和设置页、输入框的权限菜单一致。
func permLabel(p string) string {
	switch p {
	case permAsk:
		return locales.SettingsPermissionAsk()
	case permAuto:
		return locales.SettingsPermissionAuto()
	default:
		return locales.SettingsPermissionFull()
	}
}

// charCount 按字符（而非字节）统计指令长度。
func charCount(text string) int {
	return len([]rune(text))
}

// heir 返回移出 botID 后接任的群主；botID 不是群主时返回空串。和插件同一条规则：排在最前（最早入群）的成员接任。
func heir(g groupRecord, botID string) string {
	if g.Owner != botID {
		return ""
	}
	for _, m := range g.Members {
		if m.BotID != botID {
			return m.BotID
		}
	}
	return ""
}

// projectTitle 是项目的显示名：先用 Plume 里的项目名（改名后跟着变），再用加入时记下的名字，最后用目录名。
func projectTitle(pj groupProject, known []pluginsurface.ProjectInfo) string {
	for _, k := range known {
		if (pj.ID != "" && k.ID == pj.ID) || k.Path == pj.Dir {
			return k.Name
		}
	}
	if pj.Name != "" {
		return pj.Name
	}
	return filepath.Base(pj.Dir)
}

// failText 用一句话说明成员为什么没回复成功。
func failText(m groupMessage) string {
	switch m.Reason {
	case failError:
		if m.Error != "" {
			return locales.BotsFailError(m.Error)
		}
		return locales.BotsJobFailed()
	case failMaxTurns:
		return locales.BotsFailMaxTurns()
	case failStalled:
		return locales.BotsFailStalled()
	case failInterrupted:
		return locales.BotsFailInterrupted()
	case failNoReply:
		return locales.BotsFailNoReply()
	case failNotStarted:
		return locales.BotsFailNotStarted()
	case failUnavailable:
		return locales.BotsFailUnavailable()
	}
	return locales.BotsReplyFailed()
}

// userCopyPayload 返回用户消息的复制内容：有正文时复制正文，纯附件时按界面显示的附件文件名换行拼接。
func userCopyPayload(m groupMessage) string {
	if strings.TrimSpace(m.Text) != "" {
		return m.Text
	}
	names := make([]string, 0, len(m.Attachments))
	for _, p := range m.Attachments {
		names = append(names, filepath.Base(p))
	}
	return strings.Join(names, "\n")
}

// formatClock 把毫秒时间格式化为「15:04」，跨天时带上日期。
func formatClock(ms int64) string {
	if ms <= 0 {
		return ""
	}
	at, now := time.UnixMilli(ms), nowFunc()
	if at.Year() == now.Year() && at.YearDay() == now.YearDay() {
		return at.Format("15:04")
	}
	return at.Format("1/2 15:04")
}

func isReplyAuthor(author string) bool {
	return author != authorUser && author != authorSystem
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
	for _, m := range c.msgs {
		if !visibleMsg(m) {
			continue
		}
		e := rt.bindMsg(c.gid, m)
		e.waiting = false
		appendSeg(e, true)
	}
	// 第二步：按排队先后处理所有轮次任务。进度先到但消息未到时留住行；停止/失败且确实无消息时收掉。
	var jobs []replyJob
	for _, r := range c.rounds {
		jobs = append(jobs, r.Jobs...)
	}
	slices.SortStableFunc(jobs, func(a, b replyJob) int { return int(a.ID - b.ID) })
	var liveTail []*rowEntry
	seenJob := map[uint64]bool{}
	for _, j := range jobs {
		existing := rt.lookupJob(j)
		if existing != nil && existing.hasMsg {
			e := rt.bindJob(c.gid, j)
			e.waiting = false
			seenJob[e.id] = true
			continue
		}
		switch j.State {
		case jobRunning:
			e := rt.bindJob(c.gid, j)
			e.seenRun, e.waiting = true, false
			liveTail = append(liveTail, e)
			seenJob[e.id] = true
		case jobDone:
			if existing != nil && existing.seenRun && !existing.hasMsg {
				gone := j.ReplySeq > 0 && c.loaded && lastMsgSeq >= j.ReplySeq
				if !gone {
					e := rt.bindJob(c.gid, j)
					e.waiting = false
					liveTail = append(liveTail, e)
					seenJob[e.id] = true
				}
			}
		case jobStopped, jobFailed:
			if existing != nil && existing.seenRun && !existing.hasMsg && j.ReplySeq > 0 && !(c.loaded && lastMsgSeq >= j.ReplySeq) {
				e := rt.bindJob(c.gid, j)
				e.waiting = false
				liveTail = append(liveTail, e)
				seenJob[e.id] = true
			} else if existing != nil && !existing.hasMsg {
				existing.waiting = false
				delete(rt.entries, existing.id)
				delete(rt.usedKeys, existing.key)
				delete(rt.jobID, jobIdentity{j.Round, j.ID})
				delete(rt.jobStarted, jobIdentity{j.Round, j.ID})
			}
		}
	}
	// 兜底保留先前见过 running、既未被消息接管也不在当前轮次列表中的过渡行。
	var orphanTail []*rowEntry
	for _, e := range rt.entries {
		if e.seenRun && !e.hasMsg && !seenInSeg[e.id] && !seenJob[e.id] {
			orphanTail = append(orphanTail, e)
		}
	}
	slices.SortStableFunc(orphanTail, func(a, b *rowEntry) int { return int(a.job.ID - b.job.ID) })
	liveTail = append(liveTail, orphanTail...)
	for _, e := range liveTail {
		if !seenInSeg[e.id] {
			appendSeg(e, true)
		}
	}
	// 仅剩 1 位非合回等待成员时挂进同一条时间线，轮到发言时原地复用同一段节点。
	if w := c.waitingJobs(); len(w) == 1 {
		e := rt.bindJob(c.gid, w[0])
		if !e.hasMsg && !seenInSeg[e.id] {
			e.waiting = true
			appendSeg(e, false)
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

// segCopyText 拼接这一段内所有正式消息的非空正文（以空行分隔）。
func (c *groupConv) segCopyText(segID uint64) string {
	_ = c.rev.Get()
	sg, _, ok := c.segByID(segID)
	if !ok {
		return ""
	}
	var parts []string
	for _, id := range sg.items {
		if e, exists := c.rowEntryByID(id); exists && e.hasMsg && strings.TrimSpace(e.msg.Text) != "" {
			parts = append(parts, e.msg.Text)
		}
	}
	return strings.Join(parts, "\n\n")
}

// segHasPendingItem 报告该段末尾是否还有未落定或仍在放字中的回复。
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
	return !e.hasMsg || c.activeSpeakerID(deps) == lastID
}

// segGrowingLive 报告该段当前是否仍在实时输出或放字收尾（等待行返回 false，确保稳态零空转）。
func (c *groupConv) segGrowingLive(segID uint64, deps hostKit) bool {
	_ = c.rev.Get()
	sg, _, ok := c.segByID(segID)
	if !ok || len(sg.items) == 0 {
		return false
	}
	lastID := sg.items[len(sg.items)-1]
	e, exists := c.rowEntryByID(lastID)
	if !exists || e.doneInDisplay() || c.isDisplayWaiting(lastID, deps) {
		return false
	}
	if e.settled != nil && !e.settled.Get() {
		return true
	}
	if e.hasMsg || (e.hasJob && e.job.State != jobRunning) {
		return false
	}
	return deps.live(c.rowSessionID(lastID)).Running
}

// segTopGap 返回第 segIdx 段的上间距：首段为 0，其余段之间为 groupGap。
func (c *groupConv) segTopGap(segID uint64) float32 {
	_ = c.rev.Get()
	if _, idx, ok := c.segByID(segID); ok && idx == 0 {
		return 0
	}
	return groupGap
}

// msgTopGap 返回段首消息的上间距：首条可见消息为 0，其余段之间为 groupGap。
func (c *groupConv) msgTopGap(seq int64) float32 {
	_ = c.rev.Get()
	if _, hasPrev := c.prevVisibleMsg(seq); !hasPrev {
		return 0
	}
	return groupGap
}

// jobByID 返回最新调度状态里的回复记录。
func (c *groupConv) jobByID(id int64) (replyJob, bool) {
	for _, r := range c.rounds {
		for _, j := range r.Jobs {
			if j.ID == id {
				return j, true
			}
		}
	}
	return replyJob{}, false
}

// isJobWaiting 报告任务 id 当前是否处于非合回的「等着接话」排队态。
func (c *groupConv) isJobWaiting(id int64) bool {
	j, ok := c.jobByID(id)
	return ok && j.State == jobQueued && !j.Merge
}

// waitingJobs 返回不占合回队列、按排队先后且按成员去重的「等着接话」任务。
func (c *groupConv) waitingJobs() []replyJob {
	seen := map[string]bool{}
	var out []replyJob
	for _, j := range c.latestJobs(jobQueued) {
		if j.Merge || seen[j.BotID] {
			continue
		}
		seen[j.BotID] = true
		out = append(out, j)
	}
	return out
}

// waitingNames 返回等待接话成员的显示名拼接（保持排队顺序）。
func waitingNames(ws *botsWorkspace, jobs []replyJob) string {
	names := make([]string, 0, len(jobs))
	for _, j := range jobs {
		if n := ws.botName(j.BotID); n != "" {
			names = append(names, n)
		}
	}
	return strings.Join(names, locales.BotsNameSeparator())
}

// mergeQueuedNames 返回正在等项目目录空出来的合回任务成员名（去重拼接）。
func (c *groupConv) mergeQueuedNames(ws *botsWorkspace) string {
	var names []string
	for _, j := range c.latestJobs(jobQueued) {
		if !j.Merge {
			continue
		}
		if n := ws.botName(j.BotID); n != "" && !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	return strings.Join(names, locales.BotsNameSeparator())
}
