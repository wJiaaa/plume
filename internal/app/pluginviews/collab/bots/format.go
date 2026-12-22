// format.go 提供「拍档」视图的纯函数：左栏排序与过滤、状态档位、头像轮换、权限档位换算、
// 群主接任与项目显示名，以及群消息时间线分段聚合、整段复制正文与间距判断。
package bots

import (
	"cmp"
	"path/filepath"
	"slices"
	"sort"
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

// segmentHeadSeqs 按时间线顺序返回每段的首条消息序号：用户消息与可见系统提示各自独立一段，
// 同一位拍档连续发出的可见回复（含失败后收成淡色说明的条目，忽略不可见系统消息）合并为一段。
func (c *groupConv) segmentHeadSeqs() []int64 {
	var out []int64
	lastAuthor := ""
	for _, m := range c.msgs {
		if !visibleMsg(m) {
			continue
		}
		if isReplyAuthor(m.Author) && isReplyAuthor(lastAuthor) && m.Author == lastAuthor {
			continue
		}
		out = append(out, m.Seq)
		lastAuthor = m.Author
	}
	return out
}

// segmentSeqs 返回以 headSeq 开头的这一段里的全部可见消息序号（保持时间顺序）。
func (c *groupConv) segmentSeqs(headSeq int64) []int64 {
	i := sort.Search(len(c.msgs), func(i int) bool { return c.msgs[i].Seq >= headSeq })
	if i >= len(c.msgs) || c.msgs[i].Seq != headSeq || !visibleMsg(c.msgs[i]) {
		return nil
	}
	head := c.msgs[i]
	if !isReplyAuthor(head.Author) {
		return []int64{head.Seq}
	}
	out := []int64{head.Seq}
	for j := i + 1; j < len(c.msgs); j++ {
		m := c.msgs[j]
		if !visibleMsg(m) {
			continue
		}
		if m.Author != head.Author {
			break
		}
		out = append(out, m.Seq)
	}
	return out
}

// segmentCopyText 拼接整段内的非空正文（以空行分隔），跳过淡色失败说明与状态说明。
func (c *groupConv) segmentCopyText(headSeq int64) string {
	_ = c.rev.Get()
	var parts []string
	for _, seq := range c.segmentSeqs(headSeq) {
		if m, ok := c.message(seq); ok && strings.TrimSpace(m.Text) != "" {
			parts = append(parts, m.Text)
		}
	}
	return strings.Join(parts, "\n\n")
}

// msgTopGap 返回段首消息的上间距：首条可见消息为 0，其余段之间为 groupGap。
func (c *groupConv) msgTopGap(seq int64) float32 {
	_ = c.rev.Get()
	if _, hasPrev := c.prevVisibleMsg(seq); !hasPrev {
		return 0
	}
	return groupGap
}

// hasLiveContinuation 报告 headSeq 这段末尾是否紧跟着同一位拍档正在生成的回复。
func (c *groupConv) hasLiveContinuation(headSeq int64) bool {
	_ = c.rev.Get()
	running := c.latestJobs(jobRunning)
	if len(running) == 0 {
		return false
	}
	last, ok := c.lastVisibleMsg()
	return ok && isReplyAuthor(last.Author) && running[0].BotID == last.Author && slices.Contains(c.segmentSeqs(headSeq), last.Seq)
}

// jobContinuation 计算运行中回复是否为续条及对应的上间距。
func (c *groupConv) jobContinuation(jobID int64, botID string, paraGap float32) (continued bool, topGap float32) {
	_ = c.rev.Get()
	running := c.latestJobs(jobRunning)
	idx := slices.IndexFunc(running, func(j replyJob) bool { return j.ID == jobID })
	if idx < 0 {
		return false, groupGap
	}
	if idx == 0 {
		last, hasPrev := c.lastVisibleMsg()
		if !hasPrev {
			return false, 0
		}
		if last.Author == botID {
			return true, paraGap
		}
		return false, groupGap
	}
	if running[idx-1].BotID == botID {
		return true, paraGap
	}
	return false, groupGap
}

// turnItem 描述时间线底部的一条发言或唯一等待行；waiting 为 true 时显示「等着接话」。
type turnItem struct {
	job     replyJob
	waiting bool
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

// turnItems 返回底部按 ID 渲染的气泡行：全部进行中任务，加上仅剩 1 位等待接话的任务（轮到时复用同一行节点）。
func (c *groupConv) turnItems() []turnItem {
	running := c.latestJobs(jobRunning)
	out := make([]turnItem, 0, len(running)+1)
	for _, j := range running {
		out = append(out, turnItem{job: j})
	}
	if w := c.waitingJobs(); len(w) == 1 {
		out = append(out, turnItem{job: w[0], waiting: true})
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
