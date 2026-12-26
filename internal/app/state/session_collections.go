// session_collections.go 集中管理主线程会话摘要、正式与草稿视图、导航历史的写入。
// 核心入口为 ReplaceSessionList、InsertSessionSummary、PatchSessionSummary、RemoveSessionSummaries、
// SessionListRevision、AttachSessionView、EnsureSessionView、DetachSessionView 与 DiscardNewSessionView。
package state

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/session"
)

// SidebarReactiveSignals 透传 state/workflow 侧栏域细粒度响应式信号类型。
type SidebarReactiveSignals = statewf.SidebarReactiveSignals

// SidebarSignals 惰性创建并返回侧栏域细粒度主线程响应式信号集合。
func (a *App) SidebarSignals() *SidebarReactiveSignals {
	if a == nil {
		return nil
	}
	if a.SessionList.Reactive == nil {
		a.SessionList.Reactive = statewf.NewSidebarReactiveSignals()
	}
	return a.SessionList.Reactive
}

func (a *App) bumpSessionsRev() uint64 {
	return a.SidebarSignals().BumpList()
}

type sessionIndexCache struct {
	rev     uint64
	count   int
	firstID string
	lastID  string
	byID    map[string]int

	hiddenValid  bool
	hiddenRev    uint64
	hiddenLen    int
	hiddenFirst  string
	hiddenLast   string
	hiddenByRoot map[string][]string

	allHiddenValid bool
	allHiddenRev   uint64
	allHiddenLen   int
	allHiddenFirst string
	allHiddenLast  string
	allHiddenByKey map[string][]string
}

func cloneSummary(s session.Summary) session.Summary {
	if s.Stop != nil {
		cp := *s.Stop
		s.Stop = &cp
	}
	if s.SpawnedFromMeta != nil {
		cp := *s.SpawnedFromMeta
		s.SpawnedFromMeta = &cp
	}
	s.TitleRefresh = s.TitleRefresh.Clone()
	s.PeerGrants = slices.Clone(s.PeerGrants)
	return s
}

func (a *App) rebuildSessionIDIndex() {
	n := len(a.Sessions)
	rev := a.SessionListRevision()
	cache := &a.SessionList.sessionIdx
	if n == 0 {
		cache.byID = nil
		cache.rev = rev
		cache.count = 0
		cache.firstID = ""
		cache.lastID = ""
		return
	}
	if cache.byID == nil {
		cache.byID = make(map[string]int, n)
	} else {
		clear(cache.byID)
	}
	for i := range a.Sessions {
		id := a.Sessions[i].ID
		if id == "" {
			continue
		}
		// 同 ID 重复时保留最先出现的下标，与原顺序扫描语义严格一致。
		if _, exists := cache.byID[id]; !exists {
			cache.byID[id] = i
		}
	}
	cache.rev = rev
	cache.count = n
	cache.firstID = a.Sessions[0].ID
	cache.lastID = a.Sessions[n-1].ID
}

// sessionIndexByID 按真实会话 ID 返回主线程摘要列表中的下标；空白 ID 或未命中返回 -1。
func (a *App) sessionIndexByID(id string) int {
	if a == nil || strings.TrimSpace(id) == "" {
		return -1
	}
	n := len(a.Sessions)
	if n == 0 {
		return -1
	}
	rev := a.SessionListRevision()
	cache := &a.SessionList.sessionIdx
	firstID, lastID := a.Sessions[0].ID, a.Sessions[n-1].ID
	if cache.byID != nil && cache.rev == rev && cache.count == n && cache.firstID == firstID && cache.lastID == lastID {
		if idx, ok := cache.byID[id]; ok {
			if idx >= 0 && idx < n && a.Sessions[idx].ID == id {
				return idx
			}
		} else if rev > 0 {
			// 生产路径的 a.Sessions 变更全部经授权方法推进 revision，未命中可直接 O(1) 返回。
			return -1
		}
	}
	a.rebuildSessionIDIndex()
	if idx, ok := cache.byID[id]; ok && idx >= 0 && idx < n && a.Sessions[idx].ID == id {
		return idx
	}
	return -1
}

func (a *App) topLevelAncestorID(s session.Summary) string {
	ancestor, _ := s.TopLevelAncestor(func(id string) (session.Summary, bool) {
		parent, found := a.FindSession(id)
		if !found {
			return session.Summary{ID: id}, true
		}
		return parent, true
	})
	return ancestor.ID
}

// ActiveHiddenSubsessionIDs 返回归属指定顶层根会话的全部未归档隐藏子会话 ID 列表。
// 内部按 SessionListRevision 懒构建倒排索引，消除侧栏逐行全表扫描的 O(R×S) 开销。
func (a *App) ActiveHiddenSubsessionIDs(rootID string) []string {
	if a == nil || rootID == "" || len(a.Sessions) == 0 {
		return nil
	}
	n := len(a.Sessions)
	rev := a.SessionListRevision()
	firstID, lastID := a.Sessions[0].ID, a.Sessions[n-1].ID
	cache := &a.SessionList.sessionIdx
	if rev > 0 && cache.hiddenValid && cache.hiddenRev == rev && cache.hiddenLen == n && cache.hiddenFirst == firstID && cache.hiddenLast == lastID {
		return cache.hiddenByRoot[rootID]
	}
	if cache.byID == nil || cache.rev != rev || cache.count != n || cache.firstID != firstID || cache.lastID != lastID {
		a.rebuildSessionIDIndex()
	}
	var byRoot map[string][]string
	for i := range a.Sessions {
		s := a.Sessions[i]
		if s.Archived || s.ID == "" || s.SessionKind() == session.SessionKindTop {
			continue
		}
		root := a.topLevelAncestorID(s)
		if root == "" || root == s.ID {
			continue
		}
		if byRoot == nil {
			byRoot = make(map[string][]string)
		}
		byRoot[root] = append(byRoot[root], s.ID)
	}
	cache.hiddenValid = rev > 0
	cache.hiddenRev = rev
	cache.hiddenLen = n
	cache.hiddenFirst = firstID
	cache.hiddenLast = lastID
	cache.hiddenByRoot = byRoot
	return byRoot[rootID]
}

// AllHiddenSubsessionIDs 返回归属指定父会话或顶层根会话的全部隐藏子会话 ID（含已归档），供运行态检测复用。
func (a *App) AllHiddenSubsessionIDs(parentOrRootID string) []string {
	if a == nil || parentOrRootID == "" || len(a.Sessions) == 0 {
		return nil
	}
	n := len(a.Sessions)
	rev := a.SessionListRevision()
	firstID, lastID := a.Sessions[0].ID, a.Sessions[n-1].ID
	cache := &a.SessionList.sessionIdx
	if rev > 0 && cache.allHiddenValid && cache.allHiddenRev == rev && cache.allHiddenLen == n && cache.allHiddenFirst == firstID && cache.allHiddenLast == lastID {
		return cache.allHiddenByKey[parentOrRootID]
	}
	if cache.byID == nil || cache.rev != rev || cache.count != n || cache.firstID != firstID || cache.lastID != lastID {
		a.rebuildSessionIDIndex()
	}
	var byKey map[string][]string
	for i := range a.Sessions {
		s := a.Sessions[i]
		if s.ID == "" || s.SessionKind() == session.SessionKindTop {
			continue
		}
		root := a.topLevelAncestorID(s)
		if root != "" && root != s.ID {
			if byKey == nil {
				byKey = make(map[string][]string)
			}
			byKey[root] = append(byKey[root], s.ID)
		}
		if s.ParentSessionID != "" && s.ParentSessionID != s.ID && s.ParentSessionID != root {
			if byKey == nil {
				byKey = make(map[string][]string)
			}
			byKey[s.ParentSessionID] = append(byKey[s.ParentSessionID], s.ID)
		}
	}
	cache.allHiddenValid = rev > 0
	cache.allHiddenRev = rev
	cache.allHiddenLen = n
	cache.allHiddenFirst = firstID
	cache.allHiddenLast = lastID
	cache.allHiddenByKey = byKey
	return byKey[parentOrRootID]
}

// ReplaceSessionList 在主线程接管权威查询返回的完整会话摘要列表并递增列表修订号。
// 仅允许启动首次加载与 ReloadSessions 成功回包调用；空结果清空列表，调用方交接后不得再修改原切片。
func (a *App) ReplaceSessionList(list []session.Summary) {
	if a == nil {
		return
	}
	if len(list) == 0 {
		a.Sessions = nil
	} else {
		a.Sessions = list
	}
	a.bumpSessionsRev()
}

// InsertSessionSummary 在主线程按指定下标插入带非空真实 ID 的新会话摘要并递增列表修订号。
// 空白 ID、越界下标 [0, len(Sessions)] 外或同 ID 已存在时拒绝修改并返回 false，不推进修订号。
func (a *App) InsertSessionSummary(sum session.Summary, index int) bool {
	if a == nil || strings.TrimSpace(sum.ID) == "" {
		return false
	}
	if index < 0 || index > len(a.Sessions) {
		return false
	}
	if a.sessionIndexByID(sum.ID) >= 0 {
		return false
	}
	cloned := cloneSummary(sum)
	a.Sessions = append(a.Sessions, session.Summary{})
	copy(a.Sessions[index+1:], a.Sessions[index:])
	a.Sessions[index] = cloned
	a.bumpSessionsRev()
	return true
}

// PatchSessionSummary 在主线程按 ID 对命中会话摘要的独立副本同步执行局部补丁并提交，成功时递增列表修订号。
// 空白 ID、目标缺失、回调为空或回调篡改 ID 均拒绝提交并返回 false；前后均深拷贝嵌套指针与切片字段以隔绝别名泄漏。
func (a *App) PatchSessionSummary(id string, change func(*session.Summary)) bool {
	if a == nil || strings.TrimSpace(id) == "" || change == nil {
		return false
	}
	idx := a.sessionIndexByID(id)
	if idx < 0 {
		return false
	}
	draft := cloneSummary(a.Sessions[idx])
	change(&draft)
	if draft.ID != id {
		return false
	}
	// 因为回调可能保留副本内的嵌套指针/切片引用或写入外部引用，所以提交时再次深拷贝以彻底隔离内部状态。
	a.Sessions[idx] = cloneSummary(draft)
	prevRev := a.SessionListRevision()
	nextRev := a.bumpSessionsRev()
	// PatchSessionSummary 不改变会话 ID 与下标，原位续期 byID 索引避免重建；隐藏子会话索引随 revision 自然失效。
	cache := &a.SessionList.sessionIdx
	if cache.byID != nil && cache.rev == prevRev && cache.count == len(a.Sessions) {
		cache.rev = nextRev
	}
	return true
}

// RemoveSessionSummaries 在主线程按 removed 中值为 true 的会话 ID 稳定过滤摘要列表。
// 保留剩余行顺序并清零尾部槽位避免引用泄漏；仅当实际移除了至少一行时递增列表修订号。
func (a *App) RemoveSessionSummaries(removed map[string]bool) {
	if a == nil || len(removed) == 0 || len(a.Sessions) == 0 {
		return
	}
	kept := 0
	for _, item := range a.Sessions {
		if removed[item.ID] {
			continue
		}
		a.Sessions[kept] = item
		kept++
	}
	if kept == len(a.Sessions) {
		return
	}
	// 清零缩容后的尾部元素，避免底层数组残留已删摘要的字符串与嵌套指针引用。
	clear(a.Sessions[kept:])
	a.Sessions = a.Sessions[:kept]
	a.bumpSessionsRev()
}

// SessionListRevision 返回主线程会话摘要列表的纯结构单调修订号（未初始化时零分配返回 0），供异步重读快照复核。
func (a *App) SessionListRevision() uint64 {
	if a == nil || a.SessionList.Reactive == nil {
		return 0
	}
	return a.SessionList.Reactive.PeekList()
}

// CanAttachSessionView 在草稿提交待发队列前检查归属，防止写入已被其他视图接管的会话。
func (a *App) CanAttachSessionView(id string, view *SessionView) bool {
	if a == nil || strings.TrimSpace(id) == "" || view == nil || view.Disposed || a.SessionList.PendingDeletes[id] {
		return false
	}
	if view.Id != "" && view.Id != id {
		return false
	}
	existing := a.Views[id]
	return existing == nil || existing == view
}

// AttachSessionView 在主线程登记唯一存活视图，同一实例重复登记保持幂等，并合流 SessionSignal 槽位指针。
func (a *App) AttachSessionView(id string, view *SessionView) bool {
	if !a.CanAttachSessionView(id, view) {
		return false
	}
	if a.Views == nil {
		a.Views = make(map[string]*SessionView)
	}
	already := a.Views[id] == view
	view.Id = id
	a.Views[id] = view
	// 因为订阅者可能在视图创建前已调用 SessionSignal(id)，或草稿视图已持有独立 signals，
	// 所以登记时合流共享同一槽位指针并唤醒双方已有订阅者。
	if slot := a.AgentRuntime.sessionSignals[id]; slot != nil {
		if view.signals != nil && view.signals != slot {
			prev := view.signals
			view.signals = slot
			prev.BumpLifecycle()
		} else {
			view.signals = slot
		}
		slot.BumpLifecycle()
	} else if view.signals != nil {
		if a.AgentRuntime.sessionSignals == nil {
			a.AgentRuntime.sessionSignals = map[string]*statewf.SessionReactiveSignals{}
		}
		a.AgentRuntime.sessionSignals[id] = view.signals
		if !already {
			view.signals.BumpLifecycle()
		}
	}
	if !already {
		a.BumpViewsRev()
	}
	return true
}

// EnsureSessionView 在主线程按真实会话 ID 获取或按需创建并登记唯一存活的 SessionView。
// 空白 ID 或命中已释放实例时拒绝复用并返回 (nil, false)；命中活实例返回 (view, false)；新建登记成功返回 (view, true)。
func (a *App) EnsureSessionView(id string) (view *SessionView, created bool) {
	if a == nil || strings.TrimSpace(id) == "" || a.SessionList.PendingDeletes[id] {
		return nil, false
	}
	if existing := a.Views[id]; existing != nil {
		if existing.Disposed {
			return nil, false
		}
		return existing, false
	}
	fresh := newSessionView()
	if !a.AttachSessionView(id, fresh) {
		return nil, false
	}
	return fresh, true
}

// DetachSessionView 仅在主线程 Views[id] 仍严格等于 expected 时摘除该登记项，防止过期回调误删新实例。
func (a *App) DetachSessionView(id string, expected *SessionView) bool {
	if a == nil || strings.TrimSpace(id) == "" || expected == nil || a.Views == nil {
		return false
	}
	if a.Views[id] != expected {
		return false
	}
	delete(a.Views, id)
	if expected.signals != nil {
		expected.signals.BumpLifecycle()
	}
	a.BumpViewsRev()
	return true
}

// DiscardNewSessionView 在主线程处置本次新建但未被业务受理的会话视图，并按实例摘除登记项。
// view 为 nil 时直接返回；a 为 nil 时仍先置位 Disposed 再由 DetachSessionView 安全短路，不删库也不发布关闭事件。
func (a *App) DiscardNewSessionView(id string, view *SessionView) {
	if view == nil {
		return
	}
	view.Disposed = true
	a.DetachSessionView(id, view)
}

func newSessionView() *SessionView {
	return &SessionView{
		GroupExpanded:      map[string]bool{},
		TranscriptViewport: TranscriptViewport{QnavHovered: -1},
	}
}

// CreateDraftView 仅在空槽创建首轮草稿，拒绝覆盖尚未转正的视图。
func (a *App) CreateDraftView() *SessionView {
	if a.draft != nil {
		return nil
	}
	a.draft = newSessionView()
	a.BumpViewsRev()
	return a.draft
}

// DetachDraftView 按实例摘除，转正和拒启回滚均不得清掉后来创建的草稿。
func (a *App) DetachDraftView(expected *SessionView) bool {
	if expected == nil || a.draft != expected {
		return false
	}
	a.draft = nil
	if expected.signals != nil {
		expected.signals.BumpLifecycle()
	}
	a.BumpViewsRev()
	return true
}

// DiscardDraftView 先摘除再释放，释放回调中新建的草稿仍归新会话所有。
func (a *App) DiscardDraftView(dispose func(*SessionView)) bool {
	view := a.draft
	if !a.DetachDraftView(view) {
		return false
	}
	if dispose != nil {
		dispose(view)
	} else {
		view.Disposed = true
	}
	return true
}

// PushHistory 从当前游标另开分支时丢弃前进记录。空 ID 对应新对话。
func (a *App) PushHistory(id string) {
	end := min(max(a.historyIdx+1, 0), len(a.history))
	if end > 0 && a.history[end-1] == id {
		return
	}
	a.history = append(a.history[:end], id)
	a.historyIdx = end
}

// ReplaceCurrentHistory 仅在当前槽仍属于预期会话时替换，供草稿转正和归档使用。
func (a *App) ReplaceCurrentHistory(expected, id string) {
	if a.historyIdx >= 0 && a.historyIdx < len(a.history) && a.history[a.historyIdx] == expected {
		a.history[a.historyIdx] = id
	}
}

func (a *App) historyStepTarget(delta int) (int, bool) {
	if delta == 0 {
		return 0, false
	}
	step := 1
	if delta < 0 {
		step = -1
	}
	for i := a.historyIdx + step; i >= 0 && i < len(a.history); i += step {
		id := a.history[i]
		if id == "" {
			return i, true
		}
		if _, exists := a.FindSession(id); exists && !a.SessionList.PendingDeletes[id] {
			return i, true
		}
	}
	return 0, false
}

// CanStepHistory 让导航按钮与实际跳转遵守同一条可达规则。
func (a *App) CanStepHistory(delta int) bool {
	_, ok := a.historyStepTarget(delta)
	return ok
}

// StepHistory 沿指定方向前进一个有效位置，找不到目标时保持原游标。
func (a *App) StepHistory(delta int) (string, bool) {
	next, ok := a.historyStepTarget(delta)
	if !ok {
		return "", false
	}
	a.historyIdx = next
	return a.history[next], true
}

// RemoveHistorySessions 删除失效记录、合并相邻重复项，并将游标映射到仍存活的最近位置。
func (a *App) RemoveHistorySessions(removed map[string]bool) {
	cleaned := make([]string, 0, len(a.history))
	index := 0
	for i, id := range a.history {
		if removed[id] {
			continue
		}
		if len(cleaned) == 0 || cleaned[len(cleaned)-1] != id {
			cleaned = append(cleaned, id)
		}
		if i <= a.historyIdx {
			index = len(cleaned) - 1
		}
	}
	if len(cleaned) == 0 {
		cleaned = []string{""}
	}
	a.history = cleaned
	a.historyIdx = index
}

// SessionTreeNode 描述侧栏分组内一个顶层会话及其同组分叉/派生子会话列表。
type SessionTreeNode struct {
	Summary  session.Summary
	Children []session.Summary
}

// SidebarGroupsCache 缓存侧栏分组、排序与父子会话树，签名未变时每帧零排序零重分配。
type SidebarGroupsCache struct {
	Valid              bool
	Sig                uint64
	SessionCount       int
	GroupCount         int
	ProjectCount       int
	Pinned             []session.Summary
	PinnedTree         []SessionTreeNode
	PinnedRootIDs      []string
	ByGroup            map[string][]session.Summary
	GroupTrees         map[string][]SessionTreeNode
	GroupRootIDs       map[string][]string
	AllGroupSessions   []session.Summary
	ByProject          map[string][]session.Summary
	ProjectTrees       map[string][]SessionTreeNode
	ProjectRootIDs     map[string][]string
	AllProjectSessions []session.Summary
	Loose              []session.Summary
	LooseTree          []SessionTreeNode
	LooseRootIDs       []string
}

// SessionGroupMenuState 描述侧栏逻辑分组的右键或更多操作菜单状态。
type SessionGroupMenuState struct {
	GroupID   string
	FromPoint bool
	Point     ui.Point
}

// SessionGroupDialogState 描述逻辑分组的新建/重命名共用模态弹窗状态。
type SessionGroupDialogState struct {
	GroupID         string
	Draft           string
	AttachSessionID string
	Input           ui.Element
}

// SessionGroupDeleteState 描述删除逻辑分组二次确认弹窗状态（仅解散归类，不删不归档会话）。
type SessionGroupDeleteState struct {
	GroupID      string
	Name         string
	SessionCount int
}

// SidebarGroupDragState 追踪逻辑分组头在侧栏内的拖拽排序态。
type SidebarGroupDragState struct {
	Active, Started                bool
	GroupID, Title                 string
	From, To                       int
	StartX, StartY, DeltaX, DeltaY float32
	PointerX, PointerY             float32
	DragY                          *ui.Signal[float32]
}

// SessionGroupsState 汇聚主线程侧栏纯逻辑分组列表、菜单、弹窗与拖拽命中活体元素。
type SessionGroupsState struct {
	Items          []session.Group
	Menu           *SessionGroupMenuState
	MenuAnchor     ui.Element
	Dialog         *SessionGroupDialogState
	DeleteConfirm  *SessionGroupDeleteState
	Drag           SidebarGroupDragState
	Els            map[string]ui.Element
	ProjectsDropEl ui.Element
	LooseDropEl    ui.Element
}

// FindGroup 按逻辑分组 ID 查找配置指针与下标。
func (a *App) FindGroup(id string) (*session.Group, int) {
	if a == nil || id == "" {
		return nil, -1
	}
	for i := range a.SessionList.Groups.Items {
		if a.SessionList.Groups.Items[i].ID == id {
			return &a.SessionList.Groups.Items[i], i
		}
	}
	return nil, -1
}

// IsSessionGroupsEnabled 报告用户当前是否在常规设置中启用了侧栏逻辑会话分组。
func (a *App) IsSessionGroupsEnabled() bool {
	return a != nil && a.Prefs.IsSessionGroupsEnabled()
}

// DismissSessionGroupUI 关闭并复位侧栏逻辑分组相关的瞬态菜单、弹窗与拖拽命中态，不改动持久化分组数据。
func (a *App) DismissSessionGroupUI() {
	if a == nil {
		return
	}
	g := &a.SessionList.Groups
	g.Menu = nil
	g.Dialog = nil
	g.DeleteConfirm = nil
	g.Drag = SidebarGroupDragState{DragY: g.Drag.DragY}
	a.SessionList.SessDrag.HoverGroupID = ""
	a.SessionList.SessDrag.HoverUngroup = ""
	if a.SessionList.Menu != nil && a.SessionList.Menu.Mode == "groups" {
		a.SessionList.Menu.Mode = ""
	}
}

// HasGroupDialog 判断是否存在打开中的逻辑分组新建/重命名或删除确认框（非追踪读，遵循红线 8）。
func (a *App) HasGroupDialog() bool {
	if a == nil || (a.SessionList.Groups.Dialog == nil && a.SessionList.Groups.DeleteConfirm == nil) {
		return false
	}
	return ui.Untrack(a.IsSessionGroupsEnabled)
}
