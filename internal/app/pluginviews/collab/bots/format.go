// format.go 提供「拍档」视图的纯函数：左栏排序与过滤、状态档位、头像轮换、权限档位换算、
// 群主接任与项目显示名，以及群消息时间线分段聚合、整段复制正文与间距判断。
package bots

import (
	"cmp"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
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

// timelineSingleItem 是单元素 ui.List 的稳定切片，避免每次读取新建切片触发虚拟列表重置。
var timelineSingleItem = []string{"all"}

// groupTurnAnchor 管理群聊发送与编辑重发后的整列最小高锚定、220ms 滑到位、中断冻结及并发插话从零长出。
type groupTurnAnchor struct {
	minHeight        *ui.Signal[float32]
	seq              int64
	lastTriggeredSeq int64
	arrivedSeq       int64
	bubbleTopY       float32
	gliding          bool
	pending          bool
	frozen           bool
	fromEdit         bool
	skipDelay        bool
	glideEndAt       time.Time
	glideGoal        float32
	liveInserts      map[int64]bool
	editRowSeq       int64
	editRowEl        ui.Element

	listEl    *ui.ListElement[string, string]
	contentEl ui.Element
	scroll    *ui.ScrollState
	follow    *ui.Signal[bool]
	ctx       *ui.Context
}

func (c *groupConv) ensureAnchor() *groupTurnAnchor {
	if c.anchor == nil {
		c.anchor = &groupTurnAnchor{minHeight: ui.NewSignal(float32(0)), glideGoal: -1}
	}
	return c.anchor
}

func (a *groupTurnAnchor) bind(ctx *ui.Context, listEl *ui.ListElement[string, string], scroll *ui.ScrollState, follow *ui.Signal[bool]) {
	a.ctx, a.listEl, a.scroll, a.follow = ctx, listEl, scroll, follow
}

func (a *groupTurnAnchor) bindContent(el ui.Element) { a.contentEl = el }

func (a *groupTurnAnchor) unbind(listEl *ui.ListElement[string, string]) {
	if a.listEl != listEl {
		return
	}
	a.ctx = nil
	a.listEl = nil
	a.contentEl = ui.Element{}
	a.scroll = nil
	a.follow = nil
	a.editRowEl = ui.Element{}
	a.pending, a.gliding = false, false
	a.frozen, a.glideGoal = false, -1
}

func (a *groupTurnAnchor) bindEditRow(seq int64, el ui.Element) {
	a.editRowSeq, a.editRowEl = seq, el
}

func (a *groupTurnAnchor) editRowTopInContent(seq int64) (float32, bool) {
	if !a.contentEl.Valid() || !a.editRowEl.Valid() || a.editRowSeq != seq {
		return 0, false
	}
	return max(0, a.editRowEl.Bounds().Y-a.contentEl.Bounds().Y), true
}

func (a *groupTurnAnchor) realContentH() float32 {
	if !a.contentEl.Valid() {
		return 0
	}
	return a.contentEl.Bounds().H
}

func (a *groupTurnAnchor) viewH() float32 {
	if a.listEl == nil || !a.listEl.Valid() {
		return 0
	}
	return a.listEl.Bounds().H
}

func (a *groupTurnAnchor) isGlidingOrPending() bool { return a.gliding || a.pending }

func (a *groupTurnAnchor) markLiveInsert(seq int64) {
	if seq <= 0 || seq == a.lastTriggeredSeq {
		return
	}
	a.lastTriggeredSeq = seq
	if a.liveInserts == nil {
		a.liveInserts = map[int64]bool{}
	}
	a.liveInserts[seq] = true
}

func (a *groupTurnAnchor) isLiveInsert(seq int64) bool {
	return a.liveInserts != nil && a.liveInserts[seq]
}

func (a *groupTurnAnchor) clear() {
	a.seq, a.bubbleTopY = 0, 0
	a.pending, a.gliding = false, false
	a.frozen, a.fromEdit = false, false
	a.skipDelay, a.glideGoal = false, -1
	if a.minHeight.Peek() != 0 {
		a.minHeight.Set(0)
	}
}

func (a *groupTurnAnchor) freezeByUser() {
	if a.listEl != nil && a.listEl.Valid() {
		a.listEl.HoldPlace()
	}
	if a.follow != nil && a.follow.Peek() {
		a.follow.Set(false)
	}
	if a.pending || a.gliding || (a.seq > 0 && !a.frozen) {
		a.pending, a.gliding, a.frozen = false, false, true
	}
}

func (a *groupTurnAnchor) onUserScroll(dy float32) {
	if a.gliding || a.pending || dy < 0 {
		a.freezeByUser()
	}
}

// startForMessage 在发新消息或编辑重发时计算最小高并启动 220ms EasePlumeOut 滑行；
// 上方无历史时不撑出假滚动条，离底超 1.5 屏或减少动效时直达终点。
func (a *groupTurnAnchor) startForMessage(seq int64, bubbleTopY float32, hasPrevVisible, fromEdit, reduced bool) {
	if seq <= 0 || seq == a.lastTriggeredSeq {
		return
	}
	a.lastTriggeredSeq = seq
	if !hasPrevVisible || a.listEl == nil || !a.listEl.Valid() || a.scroll == nil {
		a.clear()
		if a.follow != nil {
			a.follow.Set(true)
		}
		return
	}
	viewH := a.viewH()
	targetSpace := layout.ComputeTurnAnchorTargetSpace(viewH, composerGap)
	if targetSpace <= 0.5 {
		a.clear()
		if a.follow != nil {
			a.follow.Set(true)
		}
		return
	}
	oldMaxY := ui.Untrack(a.scroll.MaxY)
	oldY := ui.Untrack(a.scroll.Y)
	oldDist := max(0, oldMaxY-oldY)
	farAway := viewH > 0 && oldDist > viewH*layout.TurnAnchorFarAwayMultiplier
	instant := reduced || farAway

	a.seq = seq
	a.bubbleTopY = bubbleTopY
	a.fromEdit = fromEdit
	a.frozen = false
	a.arrivedSeq = 0
	a.skipDelay = fromEdit || instant || oldMaxY <= 0.5
	a.glideGoal = -1
	newMinH := bubbleTopY + targetSpace
	a.minHeight.Set(newMinH)
	if a.follow != nil {
		a.follow.Set(true)
	}
	a.listEl.HoldPlace()
	if instant {
		a.pending, a.gliding = false, false
		a.listEl.ScrollToEnd()
		return
	}
	a.pending = false
	a.gliding = true
	now := time.Now()
	if a.ctx != nil {
		now = a.ctx.Now()
	}
	a.glideEndAt = now.Add(layout.TurnAnchorGlideDuration)
	a.scroll.ScrollTo(0, math.MaxFloat32, ui.Animation{
		Duration: layout.TurnAnchorGlideDuration,
		Ease:     theme.EasePlumeOut,
	})
}

// syncGlide 跟随视口高度/maxY 变化重设终点，滑行结束后恢复 FollowEnd，并在冻结上滚与内容填满时回收最小高。
func (a *groupTurnAnchor) syncGlide(now time.Time) {
	if a.seq <= 0 || a.listEl == nil || !a.listEl.Valid() || a.scroll == nil {
		return
	}
	curY, curMax := a.scroll.Y(), a.scroll.MaxY()
	scrolling := a.scroll.Scrolling()
	realH := a.realContentH()
	curMin := a.minHeight.Peek()

	if a.gliding {
		if viewH := a.viewH(); viewH > 0.5 {
			if targetSpace := layout.ComputeTurnAnchorTargetSpace(viewH, composerGap); targetSpace > 0.5 {
				wantMin := a.bubbleTopY + targetSpace
				if math.Abs(float64(wantMin-curMin)) > 0.5 {
					a.minHeight.Set(wantMin)
					curMin = wantMin
				}
			}
		}
		if !scrolling {
			dist := curMax - curY
			if !now.Before(a.glideEndAt) || ui.Untrack(a.listEl.AtEnd) || dist <= 1 {
				a.gliding = false
				if !a.frozen && dist > 1 {
					a.listEl.ScrollToEnd()
				}
			}
			return
		}
		if a.glideGoal < 0 {
			a.glideGoal = curMax
			return
		}
		if math.Abs(float64(curMax-a.glideGoal)) > float64(layout.TurnAnchorRetargetDelta) {
			if rem := a.glideEndAt.Sub(now); rem > 16*time.Millisecond {
				a.glideGoal = curMax
				a.scroll.ScrollTo(0, math.MaxFloat32, ui.Animation{Duration: rem, Ease: theme.EasePlumeOut})
			}
		}
		return
	}

	if a.frozen {
		if curMax > 0.5 && curMin > 0.5 {
			visibleH := max(0, curMin-max(0, curMax-curY))
			nextMin := min(curMin, visibleH)
			if nextMin <= 0.5 || (realH > 0.5 && nextMin <= realH+0.5) {
				a.clear()
			} else if math.Abs(float64(nextMin-curMin)) > 0.5 {
				a.minHeight.Set(nextMin)
			}
		}
		return
	}

	if curMin > 0.5 && realH >= curMin-0.5 {
		a.minHeight.Set(0)
		if a.follow != nil && !a.follow.Peek() {
			a.follow.Set(true)
		}
	}
}
