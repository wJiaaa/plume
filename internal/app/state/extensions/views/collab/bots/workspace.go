// workspace.go 维护同一窗口内 Bots 页面与左栏共享的列表、选中项、标签页、草稿与查看记录。
// 只在 MyGo UI 主线程访问；引用计数归零时把轻量快照写回宿主视图缓存，切走再回来时恢复。
package bots

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/engines/pluginsurface"
)

const (
	draftID   = "__draft__"
	cacheKey  = "bots-ws"
	tabChat   = 0
	tabConfig = 1
)

// botsWorkspaces 按窗口键关联同一窗口的 BuildPage 与 BuildSidebar。
var botsWorkspaces = map[string]*botsWorkspace{}

// botDraft 是唯一一份未创建的智能体草稿；应用退出即丢弃。
type botDraft struct {
	Avatar       string
	Name         string
	Description  string
	Instructions string
	Permission   string
	Model        string
}

type workspaceSnapshot struct {
	Selected string
	Tab      int
	Draft    *botDraft
	Seen     map[string]int64
	FlowShut bool
	Drafts   map[string]string
}

type mountedView struct {
	token uint64
	view  pluginsurface.View
	unsub func()
}

type botsWorkspace struct {
	key       string
	refs      int
	nextToken uint64
	views     []mountedView
	deps      Deps
	cache     *pluginsurface.ViewCache

	loaded        bool
	loading       bool
	reloadPending bool
	loadGen       uint64
	bots          []botRecord
	draft         *botDraft
	seen          map[string]int64
	renameTarget  string

	listRev      *ui.Signal[uint64]
	loadErr      *ui.Signal[string]
	selected     *ui.Signal[string]
	tab          *ui.Signal[int]
	query        *ui.Signal[string]
	draftRev     *ui.Signal[uint64]
	seenRev      *ui.Signal[uint64]
	renameReq    *ui.Signal[uint64]
	deleteTarget *ui.Signal[string]

	groups       []groupRecord
	groupsLoaded bool
	gLoading     bool
	gPending     bool
	convs        map[string]*groupConv
	drafts       map[string]string
	groupsRev    *ui.Signal[uint64]
	flowOpen     *ui.Signal[bool]
	newGroup     *ui.Signal[bool]
	groupDelete  *ui.Signal[string]
	mentionReq   *ui.Signal[mentionRequest]
}

// mentionRequest 让群 GID 的输入框在光标处插入「@名字 」；Seq 递增保证同一名字也能重复触发。
type mentionRequest struct {
	Seq  uint64
	GID  string
	Name string
}

// newWorkspace 用视图缓存里的快照作为初值新建工作区，信号建好后不再整体替换。
func newWorkspace(key string, cache *pluginsurface.ViewCache) *botsWorkspace {
	snap := loadSnapshot(cache)
	ws := &botsWorkspace{
		key:          key,
		cache:        cache,
		seen:         map[string]int64{},
		listRev:      ui.NewSignal(uint64(0)),
		loadErr:      ui.NewSignal(""),
		selected:     ui.NewSignal(snap.Selected),
		tab:          ui.NewSignal(snap.Tab),
		query:        ui.NewSignal(""),
		draftRev:     ui.NewSignal(uint64(0)),
		seenRev:      ui.NewSignal(uint64(0)),
		renameReq:    ui.NewSignal(uint64(0)),
		deleteTarget: ui.NewSignal(""),
		convs:        map[string]*groupConv{},
		drafts:       map[string]string{},
		groupsRev:    ui.NewSignal(uint64(0)),
		flowOpen:     ui.NewSignal(!snap.FlowShut),
		newGroup:     ui.NewSignal(false),
		groupDelete:  ui.NewSignal(""),
		mentionReq:   ui.NewSignal(mentionRequest{}),
	}
	for id, text := range snap.Drafts {
		ws.drafts[id] = text
	}
	if snap.Draft != nil {
		d := *snap.Draft
		ws.draft = &d
	}
	for id, at := range snap.Seen {
		ws.seen[id] = at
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
func acquireWorkspace(v pluginsurface.View, deps Deps) (*botsWorkspace, func()) {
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
	mv := mountedView{token: ws.nextToken, view: v}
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
		FlowShut: !ws.flowOpen.Peek(), Drafts: map[string]string{},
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
	if ws.draft != nil {
		d := *ws.draft
		snap.Draft = &d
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

// requestLoad 拉取智能体列表；拉取中再次请求时合并为结束后补拉一次。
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
		}
		if ws.reloadPending {
			ws.reloadPending = false
			ws.requestLoad()
		}
	})
}

// initSeen 把首次见到的智能体记为已读到当前进度，避免启动时整列加粗。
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

// ensureSelection 在选中项失效时改选最近活跃的智能体；草稿仍在、或群组列表还没载入时保留原选中。
func (ws *botsWorkspace) ensureSelection() {
	sel := ws.selected.Peek()
	if sel == draftID && ws.draft != nil {
		return
	}
	if _, ok := ws.botByID(sel); ok {
		return
	}
	if isGroupID(sel) && !ws.groupsLoaded {
		return
	}
	if _, ok := ws.groupByID(sel); ok {
		return
	}
	next := ""
	if ids := ui.Untrack(func() []string { return sortedBotIDs(ws.bots, ws.deps.meta, "") }); len(ids) > 0 {
		next = ids[0]
	} else if gids := sortedGroupIDs(ws.groups, ""); len(gids) > 0 {
		next = gids[0]
	}
	ws.selected.Set(next)
	ws.tab.Set(tabChat)
}

func (ws *botsWorkspace) botByID(id string) (botRecord, bool) {
	if id == "" || id == draftID {
		return botRecord{}, false
	}
	for _, b := range ws.bots {
		if b.ID == id {
			return b, true
		}
	}
	return botRecord{}, false
}

// readBot 在响应式上下文里按 ID 读取智能体记录，列表变化时重算。
func (ws *botsWorkspace) readBot(id string) (botRecord, bool) {
	_ = ws.listRev.Get()
	return ws.botByID(id)
}

// readRecord 同 readBot，记录不存在时返回零值。
func (ws *botsWorkspace) readRecord(id string) botRecord {
	b, _ := ws.readBot(id)
	return b
}

// readBots 在响应式上下文里读取智能体列表，列表变化时重算。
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
		ws.selected.Set("")
		ws.ensureSelection()
	}
	ws.listRev.Set(ws.listRev.Peek() + 1)
}

// selectBot 选中智能体并切到对话。
func (ws *botsWorkspace) selectBot(id string) {
	if _, ok := ws.botByID(id); !ok {
		return
	}
	ws.selected.Set(id)
	ws.tab.Set(tabChat)
}

// startDraft 打开唯一的新建草稿：没有就新建一份，自动分到一只还没被用过的小动物。
func (ws *botsWorkspace) startDraft() {
	if ws.draft == nil {
		ws.draft = &botDraft{Avatar: nextAvatar(ws.deps.AvatarKeys, ws.bots), Name: locales.BotsDefaultName()}
		ws.draftRev.Set(ws.draftRev.Peek() + 1)
	}
	ws.selected.Set(draftID)
	ws.tab.Set(tabConfig)
	ws.renameTarget = draftID
	ws.renameReq.Set(ws.renameReq.Peek() + 1)
}

// completeCreate 用新建成功的记录替换草稿；focus 为真时切到它的对话。
func (ws *botsWorkspace) completeCreate(b botRecord, focus bool) {
	ws.draft = nil
	ws.draftRev.Set(ws.draftRev.Peek() + 1)
	ws.applyRecord(b)
	ws.markSeen(b.ID, b.CreatedAt)
	if focus || ws.selected.Peek() == draftID {
		ws.selected.Set(b.ID)
		ws.tab.Set(tabChat)
	}
}

// requestRename 选中智能体、切到配置并把焦点放到名称上。
func (ws *botsWorkspace) requestRename(id string) {
	if _, ok := ws.botByID(id); !ok {
		return
	}
	ws.selected.Set(id)
	ws.tab.Set(tabConfig)
	ws.renameTarget = id
	ws.renameReq.Set(ws.renameReq.Peek() + 1)
}

// markSeen 记录用户看过该智能体的进度，时间只前进不后退。
func (ws *botsWorkspace) markSeen(id string, at int64) {
	if id == "" || id == draftID {
		return
	}
	if prev, ok := ws.seen[id]; ok && prev >= at {
		return
	}
	ws.seen[id] = at
	ws.seenRev.Set(ws.seenRev.Peek() + 1)
}

// unread 报告智能体在用户上次查看之后是否有了新进展。
func (ws *botsWorkspace) unread(id string, m SessionMeta) bool {
	_ = ws.seenRev.Get()
	at, ok := ws.seen[id]
	return ok && !m.Running && m.UpdatedAt > at
}
