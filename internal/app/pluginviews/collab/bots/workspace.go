// workspace.go 维护同一窗口内拍档页面与左栏共享的列表、选中项、标签页、新建弹窗与查看记录。
// 只在 MyGo UI 主线程访问；引用计数归零时把轻量快照写回宿主视图缓存，切走再回来时恢复。
package bots

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

const (
	cacheKey = "bots-ws"
	// tabChat 与 tabConfig 是 ws.tab 的两个取值：tabConfig 表示选中拍档或群组的配置弹窗开着。
	tabChat   = 0
	tabConfig = 1
)

// botsWorkspaces 按窗口键关联同一窗口的 BuildPage 与 BuildSidebar；
// pendingFocusSessions 记录通过跨会话来信跳回请求但尚未加载完成的拍档会话 ID（均仅在 UI 主线程访问）。
var (
	botsWorkspaces       = map[string]*botsWorkspace{}
	pendingFocusSessions = map[string]string{}
)

// FocusSession 须在 MyGo UI 主线程调用：聚焦指定窗口内与 sessionID 对应的拍档或群组会话；
// 若工作区尚未加载完成，则暂存待聚焦目标并在列表加载后自动切至该会话。
func FocusSession(windowID, sessionID string) bool {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return false
	}
	key := "default"
	if wid := strings.TrimSpace(windowID); wid != "" {
		key = "win:" + wid
	}
	if ws := botsWorkspaces[key]; ws != nil {
		if ws.focusSessionIfLoaded(sid) {
			delete(pendingFocusSessions, key)
			return true
		}
	}
	pendingFocusSessions[key] = sid
	return true
}

func (ws *botsWorkspace) focusSessionIfLoaded(sessionID string) bool {
	for _, b := range ws.bots {
		if strings.TrimSpace(b.SessionID) == sessionID {
			ws.selectBot(b.ID)
			return true
		}
	}
	for _, g := range ws.groups {
		for _, m := range g.Members {
			if strings.TrimSpace(m.SessionID) == sessionID {
				ws.selected.Set(g.ID)
				ws.tab.Set(tabChat)
				return true
			}
			for _, ms := range m.Sessions {
				if strings.TrimSpace(ms.SessionID) == sessionID {
					ws.selected.Set(g.ID)
					ws.tab.Set(tabChat)
					return true
				}
			}
		}
	}
	return false
}

type workspaceSnapshot struct {
	Selected              string
	Tab                   int
	Seen                  map[string]int64
	Drafts                map[string]string
	Bots                  []botRecord
	Groups                []groupRecord
	Loaded                bool
	GroupsLoaded          bool
	SelectedGroupMsgs     []groupMessage
	SelectedGroupMsgEpoch int64
	SelectedLoaded        bool
}

type mountedView struct {
	token uint64
	view  pluginsurface.View
	pal   ui.Reader[theme.Palette]
	unsub func()
}

type botsWorkspace struct {
	key       string
	refs      int
	nextToken uint64
	views     []mountedView
	deps      hostKit
	cache     *pluginsurface.ViewCache

	loaded        bool
	loading       bool
	reloadPending bool
	loadGen       uint64
	bots          []botRecord
	seen          map[string]int64
	backfilling   map[string]bool

	listRev      *ui.Signal[uint64]
	loadErr      *ui.Signal[string]
	selected     *ui.Signal[string]
	tab          *ui.Signal[int]
	query        *ui.Signal[string]
	newBot       *ui.Signal[bool]
	seenRev      *ui.Signal[uint64]
	deleteTarget *ui.Signal[string]

	groups         []groupRecord
	groupsLoaded   bool
	gLoading       bool
	gPending       bool
	convs          map[string]*groupConv
	drafts         map[string]string
	groupsRev      *ui.Signal[uint64]
	newGroup       *ui.Signal[bool]
	groupDraft     *groupDraft
	groupDelete    *ui.Signal[string]
	panelScopeSync func()
}

// newWorkspace 用视图缓存里的快照作为初值新建工作区，信号建好后不再整体替换。
func newWorkspace(key string, cache *pluginsurface.ViewCache) *botsWorkspace {
	snap := loadSnapshot(cache)
	ws := &botsWorkspace{
		key:          key,
		cache:        cache,
		seen:         map[string]int64{},
		backfilling:  map[string]bool{},
		loaded:       snap.Loaded,
		groupsLoaded: snap.GroupsLoaded,
		bots:         slices.Clone(snap.Bots),
		groups:       slices.Clone(snap.Groups),
		listRev:      ui.NewSignal(uint64(0)),
		loadErr:      ui.NewSignal(""),
		selected:     ui.NewSignal(snap.Selected),
		tab:          ui.NewSignal(tabChat),
		query:        ui.NewSignal(""),
		newBot:       ui.NewSignal(false),
		seenRev:      ui.NewSignal(uint64(0)),
		deleteTarget: ui.NewSignal(""),
		convs:        map[string]*groupConv{},
		drafts:       map[string]string{},
		groupsRev:    ui.NewSignal(uint64(0)),
		newGroup:     ui.NewSignal(false),
		groupDelete:  ui.NewSignal(""),
	}
	for id, text := range snap.Drafts {
		ws.drafts[id] = text
	}
	for id, at := range snap.Seen {
		ws.seen[id] = at
	}
	if snap.Selected != "" && snap.SelectedLoaded {
		c := ws.conv(snap.Selected)
		c.msgs = slices.Clone(snap.SelectedGroupMsgs)
		c.msgEpoch = snap.SelectedGroupMsgEpoch
		c.loaded = true
	}
	return ws
}

func loadSnapshot(cache *pluginsurface.ViewCache) workspaceSnapshot {
	if cache == nil || cache.Load == nil {
		return workspaceSnapshot{}
	}
	raw, ok := cache.Load(cacheKey)
	if !ok {
		return workspaceSnapshot{}
	}
	snap, _ := raw.(workspaceSnapshot)
	return snap
}

func workspaceKey(v pluginsurface.View) string {
	if wid := strings.TrimSpace(v.WindowID); wid != "" {
		return "win:" + wid
	}
	if pid := strings.TrimSpace(v.PaneID); pid != "" {
		return "pane:" + pid
	}
	return "default"
}

// acquireWorkspace 取得（必要时新建）当前窗口的共享工作区，并订阅插件的 bots.changed 事件。
// 返回的释放函数幂等；最后一个视图卸载时写回快照并摘除工作区。
func acquireWorkspace(v pluginsurface.View, deps hostKit) (*botsWorkspace, func()) {
	key := workspaceKey(v)
	ws := botsWorkspaces[key]
	if ws == nil {
		ws = newWorkspace(key, v.Cache)
		botsWorkspaces[key] = ws
	}
	if ws.cache == nil {
		ws.cache = v.Cache
	}
	ws.deps = deps
	ws.refs++
	ws.nextToken++
	mv := mountedView{token: ws.nextToken, view: v, pal: theme.Reader()}
	if v.Subscribe != nil {
		mv.unsub = v.Subscribe(func(topic string, payload json.RawMessage) {
			if botsWorkspaces[key] != ws {
				return
			}
			switch topic {
			case topicChanged:
				ws.requestLoad()
				ws.requestGroups()
			case topicGroupActivity:
				ws.onGroupActivity(payload)
			}
		})
	}
	ws.views = append(ws.views, mv)
	released := false
	return ws, func() {
		if released {
			return
		}
		released = true
		for i, m := range ws.views {
			if m.token == mv.token {
				if m.unsub != nil {
					m.unsub()
				}
				ws.views = append(ws.views[:i:i], ws.views[i+1:]...)
				break
			}
		}
		ws.refs--
		if ws.refs <= 0 {
			ws.saveSnapshot()
			ws.loadGen++
			if botsWorkspaces[key] == ws {
				delete(botsWorkspaces, key)
			}
		}
	}
}

func (ws *botsWorkspace) saveSnapshot() {
	if ws.cache == nil || ws.cache.Save == nil {
		return
	}
	snap := workspaceSnapshot{
		Selected: ws.selected.Peek(), Tab: ws.tab.Peek(), Seen: make(map[string]int64, len(ws.seen)),
		Drafts:       map[string]string{},
		Bots:         slices.Clone(ws.bots),
		Groups:       slices.Clone(ws.groups),
		Loaded:       ws.loaded,
		GroupsLoaded: ws.groupsLoaded,
	}
	if c := ws.convs[snap.Selected]; c != nil && c.loaded {
		snap.SelectedGroupMsgs = slices.Clone(c.msgs)
		snap.SelectedGroupMsgEpoch = c.msgEpoch
		snap.SelectedLoaded = true
	}
	for id, text := range ws.drafts {
		if _, open := ws.convs[id]; !open {
			snap.Drafts[id] = text
		}
	}
	for id, c := range ws.convs {
		if text := c.draft.Peek(); strings.TrimSpace(text) != "" {
			snap.Drafts[id] = text
		}
	}
	for id, at := range ws.seen {
		snap.Seen[id] = at
	}
	ws.cache.Save(cacheKey, snap)
}

// rpcView 返回最近挂载且可调用插件的视图。
func (ws *botsWorkspace) rpcView() pluginsurface.View {
	for i := len(ws.views) - 1; i >= 0; i-- {
		if ws.views[i].view.Call != nil {
			return ws.views[i].view
		}
	}
	return pluginsurface.View{}
}

// isReduced 读取最近挂载视图捕获的主题读取器中的减弱动效状态，供异步 RPC 回调安全访问，避免在窗外调用 theme.Peek()。
func (ws *botsWorkspace) isReduced() bool {
	for i := len(ws.views) - 1; i >= 0; i-- {
		if ws.views[i].pal != nil {
			return ws.views[i].pal.Peek().Reduced
		}
	}
	return false
}

// requestLoad 拉取拍档列表；拉取中再次请求时合并为结束后补拉一次。
func (ws *botsWorkspace) requestLoad() {
	if ws.loading {
		ws.reloadPending = true
		return
	}
	ws.loading = true
	gen := ws.loadGen
	callRPC(ws.rpcView(), rpcList, struct{}{}, func(raw json.RawMessage, err error) {
		if gen != ws.loadGen {
			return
		}
		ws.loading = false
		var res listResult
		if err == nil {
			err = decodeResult(raw, &res)
		}
		if err != nil {
			ws.loadErr.Set(err.Error())
		} else {
			ws.loadErr.Set("")
			ws.bots = res.Bots
			ws.loaded = true
			ws.initSeen()
			ws.ensureSelection()
			ws.listRev.Set(ws.listRev.Peek() + 1)
			ws.backfillModels()
		}
		if ws.reloadPending {
			ws.reloadPending = false
			ws.requestLoad()
		}
	})
}

// backfillModels 给更新前建的、还没有模型的拍档补上一个：优先它私聊正在用的文本模型，否则用默认模型。
// 一个文本模型都没有时先不补，配置页会提示去选；同一个拍档同时只补一次，失败了下次载入再补。
func (ws *botsWorkspace) backfillModels() {
	for _, b := range ws.bots {
		if b.Model != "" || ws.backfilling[b.ID] {
			continue
		}
		model := ui.Untrack(func() string {
			return cmp.Or(ws.deps.textModel(ws.deps.meta(b.SessionID).ModelID), ws.deps.defaultModel())
		})
		if model == "" {
			continue
		}
		ws.backfilling[b.ID] = true
		ws.patchBot(botPatch{ID: b.ID, Model: &model}, func(error) { delete(ws.backfilling, b.ID) })
	}
}

// patchBot 只改传入的字段，成功后直接用返回的记录更新列表，不等插件事件回推。
func (ws *botsWorkspace) patchBot(patch botPatch, done func(error)) {
	callRPC(ws.rpcView(), rpcUpdate, patch, func(raw json.RawMessage, err error) {
		var res botResult
		if err == nil {
			err = decodeResult(raw, &res)
		}
		if err == nil {
			ws.applyRecord(res.Bot)
		}
		if done != nil {
			done(err)
		}
	})
}

// initSeen 把首次见到的拍档记为已读到当前进度，避免启动时整列加粗。
func (ws *botsWorkspace) initSeen() {
	changed := false
	for _, b := range ws.bots {
		if _, ok := ws.seen[b.ID]; !ok {
			ws.seen[b.ID] = ui.Untrack(func() int64 { return ws.deps.meta(b.SessionID).UpdatedAt })
			changed = true
		}
	}
	if changed {
		ws.seenRev.Set(ws.seenRev.Peek() + 1)
	}
}

// ensureSelection 在选中项失效时改选最近活跃的拍档；群组列表还没载入时保留原选中。
func (ws *botsWorkspace) ensureSelection() {
	if pending := pendingFocusSessions[ws.key]; pending != "" {
		if ws.focusSessionIfLoaded(pending) {
			delete(pendingFocusSessions, ws.key)
			return
		}
		if ws.loaded && ws.groupsLoaded {
			delete(pendingFocusSessions, ws.key)
		}
	}
	sel := ws.selected.Peek()
	if _, ok := ws.botByID(sel); ok {
		return
	}
	if isGroupID(sel) && !ws.groupsLoaded {
		return
	}
	if _, ok := ws.groupByID(sel); ok {
		return
	}
	ws.setSelected(ws.fallbackSelection(), tabChat)
}

// setSelected 统一更新选中项与页签；仅在值真正变化时向宿主同步右侧面板作用域。
// 因为空列表异步载入结束时会再次调用 ensureSelection() -> setSelected("", tabChat)，
// 若无条件调用 panelScopeSync 会绕过 WatchFunc 的 samePanelScope 去重、覆盖宿主已登记的作用域。
func (ws *botsWorkspace) setSelected(id string, tab int) {
	if ws.selected.Peek() == id && ws.tab.Peek() == tab {
		return
	}
	ws.selected.Set(id)
	ws.tab.Set(tab)
	if ws.panelScopeSync != nil {
		ws.panelScopeSync()
	}
}

func (ws *botsWorkspace) fallbackSelection() string {
	if ids := ui.Untrack(func() []string { return sortedBotIDs(ws.bots, ws.deps.meta, "") }); len(ids) > 0 {
		return ids[0]
	}
	if gids := sortedGroupIDs(ws.groups, ""); len(gids) > 0 {
		return gids[0]
	}
	return ""
}

func (ws *botsWorkspace) botByID(id string) (botRecord, bool) {
	if id == "" {
		return botRecord{}, false
	}
	for _, b := range ws.bots {
		if b.ID == id {
			return b, true
		}
	}
	return botRecord{}, false
}

// readBot 在响应式上下文里按 ID 读取拍档记录，列表变化时重算。
func (ws *botsWorkspace) readBot(id string) (botRecord, bool) {
	_ = ws.listRev.Get()
	return ws.botByID(id)
}

// readRecord 同 readBot，记录不存在时返回零值。
func (ws *botsWorkspace) readRecord(id string) botRecord {
	b, _ := ws.readBot(id)
	return b
}

// readBots 在响应式上下文里读取拍档列表，列表变化时重算。
func (ws *botsWorkspace) readBots() []botRecord {
	_ = ws.listRev.Get()
	return ws.bots
}

// readLoaded 报告首次载入是否完成，并订阅列表变化。
func (ws *botsWorkspace) readLoaded() bool {
	_ = ws.listRev.Get()
	return ws.loaded
}

// applyRecord 用 RPC 返回的最新记录替换或追加列表项，不等插件事件回推；待确认技能数只有列表接口带，沿用旧值。
func (ws *botsWorkspace) applyRecord(b botRecord) {
	b.Instructions = ""
	idx := slices.IndexFunc(ws.bots, func(x botRecord) bool { return x.ID == b.ID })
	if idx >= 0 {
		b.PendingSkills = ws.bots[idx].PendingSkills
		ws.bots[idx] = b
	} else {
		ws.bots = append(ws.bots, b)
	}
	ws.listRev.Set(ws.listRev.Peek() + 1)
}

// setPendingSkills 在本窗口确认或丢弃草稿后更新列表里的待确认数；插件只通知其他窗口，这里不等回推。
func (ws *botsWorkspace) setPendingSkills(id string, n int) {
	idx := slices.IndexFunc(ws.bots, func(x botRecord) bool { return x.ID == id })
	if idx < 0 || ws.bots[idx].PendingSkills == n {
		return
	}
	ws.bots[idx].PendingSkills = n
	ws.listRev.Set(ws.listRev.Peek() + 1)
}

func (ws *botsWorkspace) removeRecord(id string) {
	ws.bots = slices.DeleteFunc(ws.bots, func(x botRecord) bool { return x.ID == id })
	delete(ws.seen, id)
	if ws.selected.Peek() == id {
		ws.setSelected(ws.fallbackSelection(), tabChat)
	}
	ws.listRev.Set(ws.listRev.Peek() + 1)
}

// selectBot 选中拍档并切到对话。
func (ws *botsWorkspace) selectBot(id string) {
	if _, ok := ws.botByID(id); !ok {
		return
	}
	ws.setSelected(id, tabChat)
}

// openNewBot 打开「新建拍档」弹窗。
func (ws *botsWorkspace) openNewBot() { ws.newBot.Set(true) }

// completeCreate 把新建成功的记录放进列表；focus 为真时选中它并切到对话。
func (ws *botsWorkspace) completeCreate(b botRecord, focus bool) {
	ws.applyRecord(b)
	ws.markSeen(b.ID, b.CreatedAt)
	if focus {
		ws.setSelected(b.ID, tabChat)
	}
}

// markSeen 记录用户看过该拍档的进度，时间只前进不后退。
func (ws *botsWorkspace) markSeen(id string, at int64) {
	if id == "" {
		return
	}
	if prev, ok := ws.seen[id]; ok && prev >= at {
		return
	}
	ws.seen[id] = at
	ws.seenRev.Set(ws.seenRev.Peek() + 1)
}

// unread 报告拍档在用户上次查看之后是否有了新进展。
func (ws *botsWorkspace) unread(id string, m sessionMeta) bool {
	_ = ws.seenRev.Get()
	if b, ok := ws.botByID(id); ok && b.Muted {
		return false
	}
	at, ok := ws.seen[id]
	return ok && !m.Running && m.UpdatedAt > at
}
