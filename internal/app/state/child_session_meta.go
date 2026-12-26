// child_session_meta.go 提供子智能体会话实时投影、全局模型目录修订信号与窗格模型菜单单源状态方法（主线程独占）。
package state

import (
	"cmp"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
)

// ChildSessionLiveMeta 描述单个子智能体本地子会话的审批、重连、活跃工具与写入状态投影。
type ChildSessionLiveMeta struct {
	WaitingApproval bool
	Reconnecting    bool
	CurrentActivity string
	Writing         bool
}

// DeriveChildSessionLiveMeta 从审批列表与会话消息切片纯函数推导子智能体会话实时状态（零窗口、零 *App 依赖）。
func DeriveChildSessionLiveMeta(sessionID string, approvals []*PendingApproval, messages []*ChatMessage) ChildSessionLiveMeta {
	var meta ChildSessionLiveMeta
	cid := strings.TrimSpace(sessionID)
	if cid == "" {
		return meta
	}
	meta.WaitingApproval = HasPendingApproval(approvals, cid)
	if len(messages) == 0 {
		return meta
	}
	for i := len(messages) - 1; i >= 0; i-- {
		m := messages[i]
		if m == nil {
			continue
		}
		meta.Reconnecting = meta.Reconnecting || m.Retry != nil
		for j := len(m.ToolCalls) - 1; meta.CurrentActivity == "" && j >= 0; j-- {
			tc := m.ToolCalls[j]
			if tc != nil && !tc.Done {
				// 值拷贝后再解析参数，避免纯函数投影改写调用方持有的 ToolCallEntry.ParsedArgs 缓存。
				tcCopy := *tc
				meta.CurrentActivity = cmp.Or(strings.TrimSpace(tcCopy.EnsureParsedArgs().Description), strings.TrimSpace(tc.Summary), tc.Name)
			}
		}
	}
	last := messages[len(messages)-1]
	meta.Writing = meta.CurrentActivity != "" || (last != nil && !last.Mine && (strings.TrimSpace(last.Text) != "" || len(last.ToolCalls) > 0))
	return meta
}

// HasPendingApproval 报告审批队列中是否存在目标会话的工具审批或人工问答请求。
func HasPendingApproval(approvals []*PendingApproval, sid string) bool {
	if sid == "" {
		return false
	}
	return slices.ContainsFunc(approvals, func(pa *PendingApproval) bool {
		return pa != nil && (pa.Req.SessionID == sid || (pa.HumanReq != nil && pa.HumanReq.SessionID == sid))
	})
}

// ModelCatalogRev 返回全局模型目录与收藏集合的单调修订号并建立响应式订阅（合一原 ModelCatalogGen）。
func (a *App) ModelCatalogRev() uint64 {
	if a == nil {
		return 0
	}
	return ensureRevSignal(&a.modelCatalogRev).Get()
}

// ModelCatalogRevPeek 非追踪读取当前模型目录修订号（供非响应式缓存校验使用，避免触发未追踪告警）。
func (a *App) ModelCatalogRevPeek() uint64 {
	if a == nil || a.modelCatalogRev == nil {
		return 0
	}
	return a.modelCatalogRev.Peek()
}

// BumpModelCatalogRev 在主线程递增模型目录修订号，统一唤醒主窗、分屏与全部副窗的模型菜单刷新。
func (a *App) BumpModelCatalogRev() {
	if a == nil {
		return
	}
	bumpRevSignal(&a.modelCatalogRev)
}

func (m *ModelMenuUIState) ensureSignals() {
	if m == nil {
		return
	}
	if m.openSig == nil {
		m.openSig = ui.NewSignal(false)
	}
	if m.querySig == nil {
		m.querySig = ui.NewSignal("")
	}
	if m.pickSig == nil {
		m.pickSig = ui.NewSignal(RailPickAll)
	}
	if m.activeSig == nil {
		m.activeSig = ui.NewSignal(0)
	}
	if m.keyedSig == nil {
		m.keyedSig = ui.NewSignal(false)
	}
	if m.collapseRev == nil {
		m.collapseRev = ui.NewSignal(uint64(0))
	}
}

// IsOpen 返回本窗格模型菜单当前是否处于展开态（非追踪读取）。
func (m *ModelMenuUIState) IsOpen() bool {
	if m == nil || m.openSig == nil {
		return false
	}
	return m.openSig.Peek()
}

// WatchOpen 响应式订阅并返回本窗格模型菜单当前是否处于展开态。
func (m *ModelMenuUIState) WatchOpen() bool {
	if m == nil {
		return false
	}
	m.ensureSignals()
	return m.openSig.Get()
}

// SetOpen 切换本窗格模型菜单展开态，并在变更时联动所属窗口的聚合遮挡信号。
func (m *ModelMenuUIState) SetOpen(open bool) {
	if m == nil {
		return
	}
	m.ensureSignals()
	if m.openSig.Peek() == open {
		return
	}
	m.openSig.Set(open)
	if m.win != nil {
		m.win.SyncAnyPanePopoverSignal()
	}
}

// Query 返回当前模型菜单检索词（非追踪读取）。
func (m *ModelMenuUIState) Query() string {
	if m == nil || m.querySig == nil {
		return ""
	}
	return m.querySig.Peek()
}

// WatchQuery 响应式订阅并返回当前模型菜单检索词。
func (m *ModelMenuUIState) WatchQuery() string {
	if m == nil {
		return ""
	}
	m.ensureSignals()
	return m.querySig.Get()
}

// QuerySignal 惰性初始化并返回检索词信号，供搜索输入框双向绑定。
func (m *ModelMenuUIState) QuerySignal() *ui.Signal[string] {
	if m == nil {
		return nil
	}
	m.ensureSignals()
	return m.querySig
}

// SetQuery 更新模型菜单检索词。
func (m *ModelMenuUIState) SetQuery(query string) {
	if m == nil {
		return
	}
	m.ensureSignals()
	if m.querySig.Peek() != query {
		m.querySig.Set(query)
	}
}

// Pick 返回当前厂商筛选轨选中项（非追踪读取，零值默认返回 RailPickAll）。
func (m *ModelMenuUIState) Pick() ModelRailPick {
	if m == nil || m.pickSig == nil {
		return RailPickAll
	}
	return m.pickSig.Peek()
}

// WatchPick 响应式订阅并返回当前厂商筛选轨选中项。
func (m *ModelMenuUIState) WatchPick() ModelRailPick {
	if m == nil {
		return RailPickAll
	}
	m.ensureSignals()
	return m.pickSig.Get()
}

// SetPick 更新厂商筛选轨选中项（空串归一为 RailPickAll）。
func (m *ModelMenuUIState) SetPick(pick ModelRailPick) {
	if m == nil {
		return
	}
	if pick == "" {
		pick = RailPickAll
	}
	m.ensureSignals()
	if m.pickSig.Peek() != pick {
		m.pickSig.Set(pick)
	}
}

// Active 返回当前高亮模型行下标（非追踪读取）。
func (m *ModelMenuUIState) Active() int {
	if m == nil || m.activeSig == nil {
		return 0
	}
	return m.activeSig.Peek()
}

// WatchActive 响应式订阅并返回当前高亮模型行下标。
func (m *ModelMenuUIState) WatchActive() int {
	if m == nil {
		return 0
	}
	m.ensureSignals()
	return m.activeSig.Get()
}

// Keyed 报告当前高亮是否由键盘导航驱动（非追踪读取）。
func (m *ModelMenuUIState) Keyed() bool {
	if m == nil || m.keyedSig == nil {
		return false
	}
	return m.keyedSig.Peek()
}

// WatchKeyed 响应式订阅并报告当前高亮是否由键盘导航驱动。
func (m *ModelMenuUIState) WatchKeyed() bool {
	if m == nil {
		return false
	}
	m.ensureSignals()
	return m.keyedSig.Get()
}

// SetActive 更新当前高亮项下标与键盘驱动标记。
func (m *ModelMenuUIState) SetActive(active int, keyed bool) {
	if m == nil {
		return
	}
	m.ensureSignals()
	if m.activeSig.Peek() != active {
		m.activeSig.Set(active)
	}
	if m.keyedSig.Peek() != keyed {
		m.keyedSig.Set(keyed)
	}
}

// IsCollapsed 报告指定供应商分组当前是否处于折叠态（非追踪读取）。
func (m *ModelMenuUIState) IsCollapsed(key string) bool {
	return m != nil && m.collapsed != nil && m.collapsed[key]
}

// WatchCollapsed 响应式订阅并报告指定供应商分组当前是否处于折叠态。
func (m *ModelMenuUIState) WatchCollapsed(key string) bool {
	if m == nil {
		return false
	}
	m.ensureSignals()
	_ = m.collapseRev.Get()
	return m.IsCollapsed(key)
}

// WatchCollapseRev 响应式订阅供应商分组折叠修订号。
func (m *ModelMenuUIState) WatchCollapseRev() uint64 {
	if m == nil {
		return 0
	}
	m.ensureSignals()
	return m.collapseRev.Get()
}

// SetCollapsed 更新指定供应商分组的折叠状态并递增折叠修订号。
func (m *ModelMenuUIState) SetCollapsed(key string, collapsed bool) {
	if m == nil {
		return
	}
	m.ensureSignals()
	if m.collapsed == nil {
		m.collapsed = map[string]bool{}
	}
	if m.collapsed[key] == collapsed {
		return
	}
	m.collapsed[key] = collapsed
	m.collapseRev.Set(m.collapseRev.Peek() + 1)
}

// Reset 原地重置模型菜单全部瞬态交互字段，保持底层信号指针稳定，严防结构体值覆写切断订阅。
func (m *ModelMenuUIState) Reset() {
	if m == nil {
		return
	}
	wasOpen := m.IsOpen()
	if m.openSig != nil && wasOpen {
		m.openSig.Set(false)
	}
	if m.querySig != nil && m.querySig.Peek() != "" {
		m.querySig.Set("")
	}
	if m.pickSig != nil && m.pickSig.Peek() != RailPickAll {
		m.pickSig.Set(RailPickAll)
	}
	if m.activeSig != nil && m.activeSig.Peek() != 0 {
		m.activeSig.Set(0)
	}
	if m.keyedSig != nil && m.keyedSig.Peek() {
		m.keyedSig.Set(false)
	}
	if m.Scroll != nil {
		m.Scroll.ScrollTo(0, 0)
	}
	if wasOpen && m.win != nil {
		m.win.SyncAnyPanePopoverSignal()
	}
}

func (l *LightboxUIState) ensureActiveSignal() *ui.Signal[*ImageLightboxState] {
	if l.activeSig == nil {
		l.activeSig = ui.NewSignal(l.Active)
	}
	return l.activeSig
}

// IsOpen 非追踪报告本窗口全屏图片灯箱是否处于打开态（零信号订阅）。
func (l *LightboxUIState) IsOpen() bool {
	return l != nil && l.Active != nil
}

// WatchActive 响应式订阅并返回本窗口当前图片灯箱状态（未打开时返回 nil）。
func (l *LightboxUIState) WatchActive() *ImageLightboxState {
	if l == nil {
		return nil
	}
	return l.ensureActiveSignal().Get()
}

// WatchOpen 响应式订阅并报告本窗口图片灯箱是否处于打开态。
func (l *LightboxUIState) WatchOpen() bool {
	return l.WatchActive() != nil
}

// SetActive 在主线程更新本窗口图片灯箱状态并同步原生信号。
func (l *LightboxUIState) SetActive(lb *ImageLightboxState) {
	if l == nil {
		return
	}
	l.Active = lb
	if l.activeSig != nil && l.activeSig.Peek() != lb {
		l.activeSig.Set(lb)
	}
}

// Reset 原地清空本窗口图片灯箱状态，保持底层信号指针稳定，严防结构体值覆写切断订阅。
func (l *LightboxUIState) Reset() {
	l.SetActive(nil)
}

func (w *WindowScope) ensureOnboardingSignal() *ui.Signal[bool] {
	if w.onboardingOpenSig == nil {
		w.onboardingOpenSig = ui.NewSignal(w.OnboardingOpen)
	}
	return w.onboardingOpenSig
}

// IsOnboardingOpen 非追踪报告本窗口是否正在展示首次欢迎引导页（零信号订阅）。
func (w *WindowScope) IsOnboardingOpen() bool {
	return w != nil && w.OnboardingOpen
}

// WatchOnboardingOpen 响应式订阅并报告本窗口是否正在展示首次欢迎引导页。
func (w *WindowScope) WatchOnboardingOpen() bool {
	if w == nil {
		return false
	}
	return w.ensureOnboardingSignal().Get()
}

// SetOnboardingOpen 在主线程更新引导页打开态并同步原生信号。
func (w *WindowScope) SetOnboardingOpen(open bool) {
	if w == nil {
		return
	}
	w.OnboardingOpen = open
	if w.onboardingOpenSig != nil && w.onboardingOpenSig.Peek() != open {
		w.onboardingOpenSig.Set(open)
	}
}

func (c *ConfirmDialogsUIState) ensureStoragePurgeSignal() *ui.Signal[*StoragePurgeConfirmState] {
	if c.storagePurgeSig == nil {
		c.storagePurgeSig = ui.NewSignal(c.StoragePurge)
	}
	return c.storagePurgeSig
}

func (c *ConfirmDialogsUIState) ensureStoragePurgeRev() *ui.Signal[uint64] {
	if c.storagePurgeRev == nil {
		c.storagePurgeRev = ui.NewSignal(uint64(0))
	}
	return c.storagePurgeRev
}

func (c *ConfirmDialogsUIState) ensureArchivedBatchDeleteRev() *ui.Signal[uint64] {
	if c.archivedBatchDeleteRev == nil {
		c.archivedBatchDeleteRev = ui.NewSignal(uint64(0))
	}
	return c.archivedBatchDeleteRev
}

// HasStorageConfirmOpen 非追踪报告本窗口是否存在存储清理或已归档批量删除确认弹窗（零信号订阅）。
func (c *ConfirmDialogsUIState) HasStorageConfirmOpen() bool {
	return c != nil && (c.StoragePurge != nil || len(c.ArchivedBatchDeleteIDs) > 0)
}

// WatchStorageConfirmOpen 无短路订阅存储清理与已归档批量删除确认弹窗的原生信号并报告是否打开。
func (c *ConfirmDialogsUIState) WatchStorageConfirmOpen() bool {
	if c == nil {
		return false
	}
	_ = c.ensureStoragePurgeSignal().Get()
	_ = c.ensureArchivedBatchDeleteRev().Get()
	return c.HasStorageConfirmOpen()
}

// WatchStoragePurge 响应式订阅并返回当前存储清理确认状态（含异步预览进度/计数更新）。
func (c *ConfirmDialogsUIState) WatchStoragePurge() *StoragePurgeConfirmState {
	if c == nil {
		return nil
	}
	_ = c.ensureStoragePurgeSignal().Get()
	_ = c.ensureStoragePurgeRev().Get()
	return c.StoragePurge
}

// SetStoragePurge 在主线程打开、替换或关闭存储清理确认弹窗，并同步原生信号。
func (c *ConfirmDialogsUIState) SetStoragePurge(req *StoragePurgeConfirmState) {
	if c == nil {
		return
	}
	prev := c.StoragePurge
	c.StoragePurge = req
	if c.storagePurgeSig != nil && c.storagePurgeSig.Peek() != req {
		c.storagePurgeSig.Set(req)
	}
	if prev != req {
		bumpOverlayRev(c.storagePurgeRev)
	}
}

// NotifyStoragePurgeUpdated 在异步预览结果回写至当前 StoragePurge 后递增修订号唤醒弹窗内容刷新。
func (c *ConfirmDialogsUIState) NotifyStoragePurgeUpdated() {
	if c == nil {
		return
	}
	bumpOverlayRev(c.storagePurgeRev)
}

// WatchArchivedBatchDeleteCount 响应式订阅并返回当前待确认批量删除的已归档会话数量。
func (c *ConfirmDialogsUIState) WatchArchivedBatchDeleteCount() int {
	if c == nil {
		return 0
	}
	_ = c.ensureArchivedBatchDeleteRev().Get()
	return len(c.ArchivedBatchDeleteIDs)
}

// SetArchivedBatchDeleteIDs 在主线程更新待批量删除的已归档会话 ID 列表并递增原生修订信号。
func (c *ConfirmDialogsUIState) SetArchivedBatchDeleteIDs(ids []string) {
	if c == nil {
		return
	}
	wasEmpty := len(c.ArchivedBatchDeleteIDs) == 0
	c.ArchivedBatchDeleteIDs = ids
	if !wasEmpty || len(ids) > 0 {
		bumpOverlayRev(c.archivedBatchDeleteRev)
	}
}

// Reset 原地清空本窗口全部确认弹窗状态，保持底层信号指针稳定，严防结构体值覆写切断订阅。
func (c *ConfirmDialogsUIState) Reset() {
	if c == nil {
		return
	}
	c.SetRevert(nil)
	c.SetRetry(nil)
	c.SetBypass(nil)
	c.bypassConfirmGen = 0
	c.SetTerminalClose(nil)
	c.SetTerminalRename(nil)
	c.SetStoragePurge(nil)
	c.SetArchivedBatchDeleteIDs(nil)
	c.SetFileDelete(nil)
	c.SetFileConflict(nil)
	c.SetModelSwitch(nil)
	c.TargetPaneID = ""
	c.TargetSessionID = ""
	c.ForkingSession = false
}

// WatchModalOverlayVersion 无短路订阅主窗口全部模态遮罩源并返回合成版本号，
// 专供自绘标题按钮、快捷键门控等追踪闭包使用，严禁在非追踪回调内调用。
func (a *App) WatchModalOverlayVersion() uint64 {
	if a == nil {
		return 0
	}
	mainWin := a.MainWindow()
	if mainWin == nil {
		return 0
	}
	// 因为 Go 逻辑运算符会短路跳过后续信号订阅，所以先全量读取所有模态信号再合成版本号。
	h := uint64(14695981039346656037)
	h = kit.FnvMixBool(h, mainWin.WatchOnboardingOpen())
	h = kit.FnvMixBool(h, mainWin.Lightbox.WatchOpen())
	h = kit.FnvMixBool(h, mainWin.Confirms.WatchStorageConfirmOpen())
	h = kit.FnvMixBool(h, mainWin.Confirms.WatchTerminalClose() != nil)
	h = kit.FnvMixBool(h, mainWin.Confirms.WatchTerminalRename() != nil)
	h = kit.FnvMixBool(h, mainWin.Confirms.WatchFilesConfirmOpen())
	h = kit.FnvMixBool(h, mainWin.Confirms.WatchModelSwitch() != nil)
	h = kit.FnvMixBool(h, mainWin.Confirms.WatchBypass() != nil)
	h = kit.FnvMixBool(h, mainWin.Confirms.WatchRevert() != nil)
	h = kit.FnvMixBool(h, mainWin.Confirms.WatchRetry() != nil)
	h = kit.FnvMixUint64(h, a.AgentRuntime.Workflow.WatchRevertModalRev())
	h = kit.FnvMixUint64(h, a.AgentRuntime.Workflow.WatchUndoConfirmRev())
	h = kit.FnvMixUint64(h, a.PanelSignals().WatchPanelModal())
	h = kit.FnvMixUint64(h, a.AgentRuntime.JobsPanel.WatchModalRev())
	h = kit.FnvMixBool(h, a.Settings.WatchArchivedClearConfirm())
	h = kit.FnvMixBool(h, a.Settings.WatchStorageDatePickerOpen())
	h = kit.FnvMixUint64(h, a.Settings.SettingsModels.WatchOverlayRev())
	h = kit.FnvMixBool(h, mainWin.WatchFileCandidates() != nil)
	h = kit.FnvMixUint64(h, a.UpdRev())
	if s := mainWin.OverlaySignals(); s != nil {
		h = kit.FnvMixBool(h, s.CmdKOpen.Get())
	}
	h = kit.FnvMixUint64(h, mainWin.EnvCard.Version())
	h = kit.FnvMixUint64(h, a.Signals.Watch(kit.DomainOverlays))
	h = kit.FnvMixBool(h, a.Settings.WatchOpen())
	h = kit.FnvMixBool(h, a.Settings.WatchColorPickerKey() != "")
	sb := a.SidebarSignals()
	h = kit.FnvMixUint64(h, sb.WatchMenus())
	h = kit.FnvMixUint64(h, sb.WatchProjects())
	h = kit.FnvMixUint64(h, sb.WatchGroups())
	ps := a.PluginsSignals()
	h = kit.FnvMixUint64(h, ps.WatchUIMount())
	h = kit.FnvMixUint64(h, ps.WatchExtHub())
	h = kit.FnvMixUint64(h, ps.WatchMemoryHint())
	return h
}

// WatchOverlayVersion 无短路订阅主窗口全部模态与非模态浮层源并返回合成版本号，
// 专供插件底栏浮层、顶栏配额浮层、划词浮条与手势/悬停守卫等追踪读者使用。
func (a *App) WatchOverlayVersion() uint64 {
	if a == nil {
		return 0
	}
	mainWin := a.MainWindow()
	if mainWin == nil {
		return 0
	}
	h := a.WatchModalOverlayVersion()
	if s := mainWin.OverlaySignals(); s != nil {
		h = kit.FnvMixBool(h, s.AnyPanePopoverOpen.Get())
	}
	h = kit.FnvMixUint64(h, mainWin.EnvRuntime.Version())
	sb := a.SidebarSignals()
	h = kit.FnvMixUint64(h, sb.WatchShortcuts())
	h = kit.FnvMixUint64(h, sb.WatchRailMeter())
	h = kit.FnvMixUint64(h, sb.WatchDrag())
	h = kit.FnvMixUint64(h, a.Workspace.WatchProjectPickerRev())
	h = kit.FnvMixUint64(h, a.Workspace.WatchBranchMenuRev())
	h = kit.FnvMixUint64(h, a.AgentRuntime.Workflow.WatchPlanModeRev())
	h = kit.FnvMixUint64(h, a.WatchApprovalsRev())
	return h
}

// WatchPopoutModalOpen 无短路订阅指定独立副窗的全部模态信号并报告是否存在模态遮罩，专供响应式追踪闭包使用。
func (a *App) WatchPopoutModalOpen(paneID string) bool {
	if a == nil || paneID == "" {
		return false
	}
	win := a.Window(paneID)
	if win == nil {
		return false
	}
	_ = win.Lightbox.WatchOpen()
	_ = win.WatchFileCandidates()
	_ = win.Confirms.WatchTerminalClose()
	_ = win.Confirms.WatchTerminalRename()
	_ = win.Confirms.WatchFilesConfirmOpen()
	_ = win.Confirms.WatchModelSwitch()
	_ = win.Confirms.WatchBypass()
	_ = win.Confirms.WatchRevert()
	_ = win.Confirms.WatchRetry()
	_ = a.AgentRuntime.Workflow.WatchRevertModalRev()
	_ = a.AgentRuntime.Workflow.WatchUndoConfirmRev()
	_ = a.PanelSignals().WatchPanelModal()
	win.OverlaySignals().WatchModalSignals()
	_ = a.Signals.Watch(kit.DomainOverlays)
	_ = a.SidebarSignals().WatchMenus()
	return a.HasPopoutModalOpen(paneID)
}

// PluginsReactiveSignals 透传 state/workflow 插件域细粒度响应式信号类型。
type PluginsReactiveSignals = statewf.PluginsReactiveSignals

// PluginsSignals 惰性创建并返回插件域 8+3 细粒度主线程响应式信号集合。
func (a *App) PluginsSignals() *PluginsReactiveSignals {
	if a == nil {
		return nil
	}
	if a.AgentRuntime.PluginsReactive == nil {
		a.AgentRuntime.PluginsReactive = statewf.NewPluginsReactiveSignals()
	}
	return a.AgentRuntime.PluginsReactive
}

// SetStewardBanner 在主线程差量更新插件代管横幅快照，并精准推进 StewardRev 信号。
func (a *App) SetStewardBanner(next StewardBannerState) {
	if a == nil || a.AgentRuntime.Steward == next {
		return
	}
	a.AgentRuntime.Steward = next
	if ps := a.AgentRuntime.PluginsReactive; ps != nil {
		ps.BumpSteward()
	}
}
