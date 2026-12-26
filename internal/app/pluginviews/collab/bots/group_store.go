// group_store.go 在共享工作区里维护群组列表与每个群的消息、回复调度和输入草稿，并封装群组相关的插件 RPC。
// 只在 MyGo UI 主线程访问；同一请求在途时再次请求会合并为结束后补拉一次。
package bots

import (
	"encoding/json"
	"slices"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// groupConv 是一个群在本窗口里的会话状态。
type groupConv struct {
	gid    string
	msgs   []groupMessage
	rounds []replyRound
	active bool
	loaded bool
	rev    *ui.Signal[uint64]

	mLoading, mPending bool
	sLoading, sPending bool

	draft *ui.Signal[string]
	// atts 是输入框里待发送的附件（本机绝对路径），发送成功后清空。
	atts    *ui.Signal[[]string]
	sending *ui.Signal[bool]
	sendErr *ui.Signal[string]
	// pending 是等用户回答的项目询问，随群状态一起刷新；Seq 为 0 表示没有。
	pending pendingProject
	// want 是用户最近一次点「等你确认」：输入框上方的请求卡先显示这位拍档的，并把焦点移到卡上。
	want *ui.Signal[requestFocus]

	// 原地编辑状态与防迟到回包世代号，均仅在 UI 主线程访问。
	editSeq     *ui.Signal[int64]
	editDraft   *ui.Signal[string]
	editAtts    []string
	editReqID   string
	editReqText string
	editReqSeq  uint64
	editBusy    *ui.Signal[bool]
	editErr     *ui.Signal[string]
	msgEpoch    int64
	mGen, sGen  uint64
	// rows 统一维护消息与进行中回复的稳定行身份及进度先到时的流式正文缓存。
	rows *timelineRowTable
	// anchor 维护发送与编辑重发后的活跃回合最小高锚定与 220ms 滑行状态。
	anchor *groupTurnAnchor
}

// requestFocus 记下要先处理哪个会话的请求；Seq 每点一次加一，同一位拍档再点也会重新聚焦。
type requestFocus struct {
	SessionID string
	Seq       int
}

func (c *groupConv) bump() { c.rev.Set(c.rev.Peek() + 1) }

// asking 报告序号为 seq 的项目询问是否还在等用户回答。
func (c *groupConv) asking(seq int64) bool {
	_ = c.rev.Get()
	return c.pending.Seq == seq
}

// judging 返回正在判断最新一条消息该谁回复的群主；没在判断时返回 false。
func (c *groupConv) judging() (string, bool) {
	_ = c.rev.Get()
	if n := len(c.rounds); n > 0 {
		if rt := c.rounds[n-1].Route; rt != nil && rt.State == routeJudging {
			return rt.Owner, true
		}
	}
	return "", false
}

func isGroupID(id string) bool { return len(id) == 13 && id[0] == 'g' }

// requestGroups 拉取群组列表。
func (ws *botsWorkspace) requestGroups() {
	if ws.gLoading {
		ws.gPending = true
		return
	}
	ws.gLoading = true
	gen := ws.loadGen
	callRPC(ws.rpcView(), rpcGroupList, struct{}{}, func(raw json.RawMessage, err error) {
		if gen != ws.loadGen {
			return
		}
		ws.gLoading = false
		var res groupListResult
		if err == nil {
			err = decodeResult(raw, &res)
		}
		if err == nil {
			ws.groups = res.Groups
			ws.groupsLoaded = true
			ws.initGroupSeen()
			ws.groupsRev.Set(ws.groupsRev.Peek() + 1)
			ws.ensureSelection()
		}
		if ws.gPending {
			ws.gPending = false
			ws.requestGroups()
		}
	})
}

// initGroupSeen 把首次见到的群记为已读到最新一条，避免启动时整列加粗。
func (ws *botsWorkspace) initGroupSeen() {
	changed := false
	for _, g := range ws.groups {
		if _, ok := ws.seen[g.ID]; !ok {
			ws.seen[g.ID] = max(g.LastAt, g.CreatedAt)
			changed = true
		}
	}
	if changed {
		ws.seenRev.Set(ws.seenRev.Peek() + 1)
	}
}

func (ws *botsWorkspace) groupByID(id string) (groupRecord, bool) {
	if !isGroupID(id) {
		return groupRecord{}, false
	}
	i := slices.IndexFunc(ws.groups, func(g groupRecord) bool { return g.ID == id })
	if i < 0 {
		return groupRecord{}, false
	}
	return ws.groups[i], true
}

// readGroup 在响应式上下文里按 ID 读取群组记录，列表变化时重算。
func (ws *botsWorkspace) readGroup(id string) groupRecord {
	_ = ws.groupsRev.Get()
	g, _ := ws.groupByID(id)
	return g
}

// groupBots 返回群成员对应的拍档记录，按成员顺序；已被删除的拍档跳过。
func (ws *botsWorkspace) groupBots(g groupRecord) []botRecord {
	_ = ws.listRev.Get()
	out := make([]botRecord, 0, len(g.Members))
	for _, m := range g.Members {
		if b, ok := ws.botByID(m.BotID); ok {
			out = append(out, b)
		}
	}
	return out
}

// botName 返回作者显示名；作者已被删除时返回空串。
func (ws *botsWorkspace) botName(id string) string {
	b, _ := ws.readBot(id)
	return b.Name
}

func (ws *botsWorkspace) applyGroup(g groupRecord) {
	i := slices.IndexFunc(ws.groups, func(x groupRecord) bool { return x.ID == g.ID })
	if i >= 0 {
		ws.groups[i] = g
	} else {
		ws.groups = append(ws.groups, g)
	}
	ws.groupsRev.Set(ws.groupsRev.Peek() + 1)
}

func (ws *botsWorkspace) removeGroup(id string) {
	ws.groups = slices.DeleteFunc(ws.groups, func(g groupRecord) bool { return g.ID == id })
	delete(ws.convs, id)
	delete(ws.drafts, id)
	delete(ws.seen, id)
	if ws.selected.Peek() == id {
		ws.setSelected(ws.fallbackSelection(), tabChat)
	}
	ws.groupsRev.Set(ws.groupsRev.Peek() + 1)
}

// selectGroup 选中群组并切到对话。
func (ws *botsWorkspace) selectGroup(id string) {
	if _, ok := ws.groupByID(id); !ok {
		return
	}
	ws.setSelected(id, tabChat)
}

// openConfig 选中拍档或群组并打开它的配置弹窗。
func (ws *botsWorkspace) openConfig(id string) {
	ws.setSelected(id, tabConfig)
}

// conv 返回（必要时新建）群的会话状态；草稿从快照里恢复。
func (ws *botsWorkspace) conv(gid string) *groupConv {
	c := ws.convs[gid]
	if c == nil {
		c = &groupConv{
			gid: gid, rev: ui.NewSignal(uint64(0)), draft: ui.NewSignal(ws.drafts[gid]),
			atts:    ui.NewSignalFunc[[]string](nil, slices.Equal),
			sending: ui.NewSignal(false), sendErr: ui.NewSignal(""), want: ui.NewSignal(requestFocus{}),
			editSeq: ui.NewSignal(int64(0)), editDraft: ui.NewSignal(""),
			editBusy: ui.NewSignal(false), editErr: ui.NewSignal(""),
		}
		ws.convs[gid] = c
	}
	return c
}

// onGroupActivity 响应插件推送：刷新群列表，已打开过的群再补拉消息与调度。
func (ws *botsWorkspace) onGroupActivity(payload json.RawMessage) {
	ws.requestGroups()
	var body struct {
		GroupID string `json:"groupId"`
	}
	if json.Unmarshal(payload, &body) != nil {
		return
	}
	if c := ws.convs[strings.TrimSpace(body.GroupID)]; c != nil {
		ws.refreshConv(c)
	}
}

func (ws *botsWorkspace) refreshConv(c *groupConv) {
	ws.loadMessages(c)
	ws.loadState(c)
}

// loadMessages 补拉序号大于已有最后一条的消息；服务端判定游标或 epoch 失效时返回 replace 整体替换。
func (ws *botsWorkspace) loadMessages(c *groupConv) {
	if c.mLoading {
		c.mPending = true
		return
	}
	c.mLoading = true
	gen := ws.loadGen
	reqGen := c.mGen
	after := int64(0)
	if n := len(c.msgs); n > 0 {
		after = c.msgs[n-1].Seq
	}
	args := map[string]any{"id": c.gid, "after": after}
	if c.msgEpoch > 0 {
		args["epoch"] = c.msgEpoch
	}
	callRPC(ws.rpcView(), rpcGroupMessages, args, func(raw json.RawMessage, err error) {
		if gen != ws.loadGen || ws.convs[c.gid] != c {
			return
		}
		// 世代号已前进说明提交编辑等操作已废弃本次在途拉取；新请求在途时不得动它的 mLoading/mPending。
		if reqGen != c.mGen {
			if !c.mLoading && c.mPending {
				c.mPending = false
				ws.loadMessages(c)
			}
			return
		}
		c.mLoading = false
		var res messagesResult
		if err == nil {
			err = decodeResult(raw, &res)
		}
		if err == nil && res.Epoch >= c.msgEpoch {
			if res.Replace {
				c.msgs = slices.Clone(res.Messages)
				c.reconcileEditAfterReplace()
				c.ensureRows().resetAfterReplace(c.msgs, c.rounds)
			} else {
				prevLen := len(c.msgs)
				hadLoaded := c.loaded
				c.msgs = mergeMessages(c.msgs, res.Messages)
				if hadLoaded && len(c.msgs) > prevLen {
					ws.notifyNewUserMsgs(c, c.msgs[prevLen:])
				}
			}
			c.msgEpoch = max(c.msgEpoch, res.Epoch)
			c.loaded = true
			c.bump()
		}
		if c.mPending {
			c.mPending = false
			ws.loadMessages(c)
		}
	})
}

// mergeMessages 按序号把新消息接到末尾，跳过已有的。
func mergeMessages(have, fresh []groupMessage) []groupMessage {
	for _, m := range fresh {
		if n := len(have); n == 0 || m.Seq > have[n-1].Seq {
			have = append(have, m)
		}
	}
	return have
}

func (ws *botsWorkspace) loadState(c *groupConv) {
	if c.sLoading {
		c.sPending = true
		return
	}
	c.sLoading = true
	gen := ws.loadGen
	reqGen := c.sGen
	callRPC(ws.rpcView(), rpcGroupState, idArgs{ID: c.gid}, func(raw json.RawMessage, err error) {
		if gen != ws.loadGen || ws.convs[c.gid] != c {
			return
		}
		if reqGen != c.sGen {
			if !c.sLoading && c.sPending {
				c.sPending = false
				ws.loadState(c)
			}
			return
		}
		c.sLoading = false
		var res stateResult
		if err == nil {
			err = decodeResult(raw, &res)
		}
		needMsgs := false
		if err == nil && res.Epoch >= c.msgEpoch {
			if res.Epoch > c.msgEpoch {
				// 不提前抬高 c.msgEpoch，确保随后的 loadMessages 带着旧版本去触发服务端 replace 权威窗口。
				c.mGen++
				c.mLoading, c.mPending = false, false
				needMsgs = true
			}
			c.rounds, c.active = res.Rounds, res.Active
			c.pending = pendingProject{}
			if res.PendingProject != nil {
				c.pending = *res.PendingProject
			}
			c.bump()
		}
		if needMsgs {
			ws.loadMessages(c)
		}
		if c.sPending {
			c.sPending = false
			ws.loadState(c)
		}
	})
}

// knownProject 是随消息带给插件的一个 Plume 项目，插件据此认出用户在消息里提到的项目。
type knownProject struct {
	ID   string `json:"id,omitempty"`
	Name string `json:"name"`
	Path string `json:"path"`
}

// knownProjects 列出 Plume 里的项目；宿主不提供时为空列表。
func (ws *botsWorkspace) knownProjects() []knownProject {
	infos := ui.Untrack(ws.deps.projects)
	out := make([]knownProject, 0, len(infos))
	for _, pj := range infos {
		out = append(out, knownProject{ID: pj.ID, Name: pj.Name, Path: pj.Path})
	}
	return out
}

// confirmProject 回答「要把 X 加进工作项目吗」：accept 时插件把它加进列表，再把挂起的那条消息派过去；否则照常派活。
// 先收起按钮防止连点，失败时重读群状态把按钮放回来。
func (ws *botsWorkspace) confirmProject(c *groupConv, seq int64, accept bool) {
	if c.pending.Seq != seq {
		return
	}
	c.pending = pendingProject{}
	c.bump()
	args := map[string]any{"id": c.gid, "seq": seq, "accept": accept}
	callRPC(ws.rpcView(), rpcGroupProjectConfirm, args, func(_ json.RawMessage, err error) {
		if ws.convs[c.gid] != c {
			return
		}
		if err != nil {
			c.sendErr.Set(err.Error())
		}
		ws.refreshConv(c)
	})
}

// projectName 是项目在群里显示的名字：群项目、Plume 里的项目、目录名依次退。
func (ws *botsWorkspace) projectName(gid, dir string) string {
	g, _ := ws.groupByID(gid)
	known := ws.deps.projects()
	for _, pj := range g.Projects {
		if pj.Dir == dir {
			return projectTitle(pj, known)
		}
	}
	return projectTitle(groupProject{Dir: dir}, known)
}

func (a *groupTurnAnchor) isLiveInsert(seq int64) bool {
	return a.liveInserts != nil && a.liveInserts[seq] != 0
}

// consumeLiveInsertReveal 仅在并发插话首次挂载时返回 true，防止虚拟列表滚出视口再滚回时重播入场展开动画。
func (a *groupTurnAnchor) consumeLiveInsertReveal(seq int64) bool {
	if a.liveInserts == nil || a.liveInserts[seq] != liveInsertPending {
		return false
	}
	a.liveInserts[seq] = liveInsertShown
	return true
}

// notifyNewUserMsgs 对新到达的用户消息触发锚定滑行（空闲）或从零高度平滑长出（有人正在回复）。
func (ws *botsWorkspace) notifyNewUserMsgs(c *groupConv, added []groupMessage) {
	anc := c.ensureAnchor()
	reduced := theme.Peek().Reduced
	for _, m := range added {
		if m.Author != authorUser || m.Seq <= 0 || m.Seq == anc.lastTriggeredSeq {
			continue
		}
		// 异步 refreshConv 尚未拉回 rounds 时，滑行中的前一条同样视作忙态，避免连发第 2 条换锚重滑。
		if c.isBusyBefore(m.Seq, ws.deps) || (anc.isGlidingOrPending() && anc.seq > 0 && anc.seq < m.Seq) {
			anc.markLiveInsert(m.Seq)
			continue
		}
		_, hasPrev := c.prevVisibleMsg(m.Seq)
		anc.startForMessage(m.Seq, hasPrev, false, reduced)
	}
}

// send 发出草稿；成功后清空草稿，失败时保留草稿并给出原因。
func (ws *botsWorkspace) send(c *groupConv) {
	text, atts := strings.TrimSpace(c.draft.Peek()), c.atts.Peek()
	if _, ok := ws.groupByID(c.gid); (text == "" && len(atts) == 0) || !ok || c.sending.Peek() {
		return
	}
	c.sending.Set(true)
	c.sendErr.Set("")
	args := map[string]any{"id": c.gid, "text": text, "attachments": atts, "knownProjects": ws.knownProjects()}
	callRPC(ws.rpcView(), rpcGroupSend, args, func(raw json.RawMessage, err error) {
		if ws.convs[c.gid] != c {
			return
		}
		c.sending.Set(false)
		if err != nil {
			c.sendErr.Set(err.Error())
			return
		}
		var res sendResult
		if decodeResult(raw, &res) == nil && res.Message.Seq > 0 && res.Epoch >= c.msgEpoch {
			c.msgs = mergeMessages(c.msgs, []groupMessage{res.Message})
			c.msgEpoch = max(c.msgEpoch, res.Epoch)
			ws.notifyNewUserMsgs(c, []groupMessage{res.Message})
			c.bump()
		}
		c.draft.Set("")
		c.atts.Set(nil)
		delete(ws.drafts, c.gid)
		ws.refreshConv(c)
	})
}

// stop 停止整个群（botID 为空）或某个成员的回复。
func (ws *botsWorkspace) stop(gid, botID string) {
	callRPC(ws.rpcView(), rpcGroupStop, map[string]string{"id": gid, "botId": botID}, func(json.RawMessage, error) {
		if c := ws.convs[gid]; c != nil {
			ws.loadState(c)
		}
	})
}

// retry 叫没回复成功的成员针对同一条消息再回复一次，随后刷新调度状态。
func (ws *botsWorkspace) retry(gid string, seq int64, done func(error)) {
	callRPC(ws.rpcView(), rpcGroupRetry, map[string]any{"id": gid, "seq": seq}, func(_ json.RawMessage, err error) {
		if c := ws.convs[gid]; c != nil {
			ws.loadState(c)
		}
		if done != nil {
			done(err)
		}
	})
}

// canRetry 报告没回复成功的 m 还能不能重试：作者还在群里，后来没再回过同一条消息，也没在排队或回复。
func (ws *botsWorkspace) canRetry(c *groupConv, m groupMessage) bool {
	_ = c.rev.Get()
	if !slices.ContainsFunc(ws.readGroup(c.gid).Members, func(x groupMember) bool { return x.BotID == m.Author }) {
		return false
	}
	if superseded(c, m) {
		return false
	}
	for _, r := range c.rounds {
		for _, j := range r.Jobs {
			if j.BotID == m.Author && j.Trigger == m.ReplyTo && (j.State == jobQueued || j.State == jobRunning) {
				return false
			}
		}
	}
	return true
}

// message 按序号取一条消息；消息写入后不再变化，取到的快照可以直接用于构建。
func (c *groupConv) message(seq int64) (groupMessage, bool) {
	i := sort.Search(len(c.msgs), func(i int) bool { return c.msgs[i].Seq >= seq })
	if i < len(c.msgs) && c.msgs[i].Seq == seq {
		return c.msgs[i], true
	}
	return groupMessage{}, false
}

// visibleMsg 报告消息是否会在群时间线中真正渲染（不可见的系统消息不打断相邻拍档的合并）。
func visibleMsg(m groupMessage) bool {
	return m.Author != authorSystem || m.Notice == noticeProjectAdded || m.Notice == noticeProjectSuggest
}

func (c *groupConv) prevVisibleMsg(seq int64) (groupMessage, bool) {
	i := sort.Search(len(c.msgs), func(i int) bool { return c.msgs[i].Seq >= seq })
	for j := i - 1; j >= 0; j-- {
		if visibleMsg(c.msgs[j]) {
			return c.msgs[j], true
		}
	}
	return groupMessage{}, false
}

func (c *groupConv) lastVisibleMsg() (groupMessage, bool) {
	for j := len(c.msgs) - 1; j >= 0; j-- {
		if visibleMsg(c.msgs[j]) {
			return c.msgs[j], true
		}
	}
	return groupMessage{}, false
}

// superseded 报告这条失败的回复后来又回过一次（重试过）：之后有同一成员对同一条消息的回复。
func superseded(c *groupConv, m groupMessage) bool {
	_ = c.rev.Get()
	return slices.ContainsFunc(c.msgs, func(x groupMessage) bool {
		return x.Seq > m.Seq && x.Author == m.Author && x.ReplyTo == m.ReplyTo
	})
}

// patchGroup 修改群组；done 在主线程收到结果后回调。
func (ws *botsWorkspace) patchGroup(patch groupPatch, done func(error)) {
	callRPC(ws.rpcView(), rpcGroupUpdate, patch, func(raw json.RawMessage, err error) {
		var res groupResult
		if err == nil {
			err = decodeResult(raw, &res)
		}
		if err == nil {
			ws.applyGroup(res.Group)
		}
		if done != nil {
			done(err)
		}
	})
}

// createGroup 新建群组并选中它。
func (ws *botsWorkspace) createGroup(name string, members []string, owner string, done func(error)) {
	args := map[string]any{"name": name, "members": members, "owner": owner}
	callRPC(ws.rpcView(), rpcGroupCreate, args, func(raw json.RawMessage, err error) {
		var res groupResult
		if err == nil {
			err = decodeResult(raw, &res)
		}
		if err == nil {
			ws.applyGroup(res.Group)
			ws.markSeen(res.Group.ID, res.Group.CreatedAt)
			ws.selectGroup(res.Group.ID)
		}
		if done != nil {
			done(err)
		}
	})
}

// groupDraft 是新建群时临时去新建拍档而收起的群表单。
type groupDraft struct {
	name, owner string
	picked      []string
}

// takeGroupDraft 取出并清掉收起的群表单；没有时返回空表单。
func (ws *botsWorkspace) takeGroupDraft() groupDraft {
	if ws.groupDraft == nil {
		return groupDraft{}
	}
	d := *ws.groupDraft
	ws.groupDraft = nil
	return d
}

// resumeGroupDraft 在新建拍档弹窗关掉后回到收起的建群表单；id 非空时把这个新拍档勾上。
func (ws *botsWorkspace) resumeGroupDraft(id string) {
	if ws.groupDraft == nil {
		return
	}
	if id != "" {
		ws.groupDraft.picked = append(ws.groupDraft.picked, id)
	}
	ws.newGroup.Set(true)
}

// groupUnread 报告群在用户上次查看之后是否有了新消息；静音的群不加粗。
func (ws *botsWorkspace) groupUnread(g groupRecord) bool {
	_ = ws.seenRev.Get()
	at, ok := ws.seen[g.ID]
	return ok && !g.Muted && g.LastAt > at
}

// sortedGroupIDs 按左栏排序（见 compareSidebar）返回没归档的群组 ID；query 非空时只保留名称包含它的项（不区分大小写）。
func sortedGroupIDs(groups []groupRecord, query string) []string {
	return groupIDs(groups, query, false)
}

// archivedGroupIDs 返回已归档的群组 ID，按最近消息倒序。
func archivedGroupIDs(groups []groupRecord, query string) []string {
	return groupIDs(groups, query, true)
}

func groupIDs(groups []groupRecord, query string, archived bool) []string {
	q := strings.ToLower(strings.TrimSpace(query))
	list := make([]sidebarKey, 0, len(groups))
	for _, g := range groups {
		if g.Archived != archived || (q != "" && !strings.Contains(strings.ToLower(g.Name), q)) {
			continue
		}
		k := sidebarKey{id: g.ID, at: max(g.LastAt, g.CreatedAt)}
		if !archived {
			k.pinned, k.order = g.Pinned, g.Order
		}
		list = append(list, k)
	}
	slices.SortStableFunc(list, compareSidebar)
	ids := make([]string, len(list))
	for i, k := range list {
		ids[i] = k.id
	}
	return ids
}
