// panel.go 定义右侧面板类型常量、纯字段确认弹窗状态、换肤工坊宿主状态、交付审核恢复纯函数，以及插件独立页借用面板的作用域。
package state

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit/pane"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/appearance"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/core/workspace/project"
	"plume/internal/ui/tokens/theme"
)

// 透明转导出 state/workflow 开始页状态与跨插件纯数据摘要类型，保持单包 ≤ 20 生产文件红线。
type (
	StartPaneState          = statewf.StartPaneState
	StartPaneSubagentItem   = statewf.StartPaneSubagentItem
	StartPanePreviewItem    = statewf.StartPanePreviewItem
	StartPaneImageItem      = statewf.StartPaneImageItem
	StartPaneLinkItem       = statewf.StartPaneLinkItem
	StartPaneRailPageItem   = statewf.StartPaneRailPageItem
	StartPanePluginSnapshot = statewf.StartPanePluginSnapshot
)

// PanelTabKind 标识右侧多标签面板的类型（含内建类型与外部插件 ext:<plugin>:<slot> 类型）。
type PanelTabKind string

const (
	PanelStart    PanelTabKind = "start"
	PanelTerminal PanelTabKind = "terminal"
	PanelFiles    PanelTabKind = "files"
	PanelPreview  PanelTabKind = "preview"
	PanelGit      PanelTabKind = "git"
	PanelReview   PanelTabKind = "review"
	PanelPlan     PanelTabKind = "plan"
	PanelTasks    PanelTabKind = "tasks"
)

// DeliveryTurnPrefix 提取交付轮次键中跨重启稳定的「delivery-t<N>-」前缀，规避内存消息自增 ID 重启后漂移。
func DeliveryTurnPrefix(turnKey string) string {
	idx := strings.Index(turnKey, "delivery-t")
	if idx < 0 {
		return ""
	}
	rest := turnKey[idx+len("delivery-t"):]
	dash := strings.IndexByte(rest, '-')
	if dash <= 0 {
		return ""
	}
	return "delivery-t" + rest[:dash+1]
}

// RestoredReviewInputs 封装在 UI 主线程采集好的审核面板补算输入，供后台协程安全执行而不触碰 App 主线程字段。
type RestoredReviewInputs struct {
	SessionID string
	CWD       string
	TurnKey   string
	mgr       *filechanges.Manager
	store     *session.Store
	uiRefs    []*llm.FileChangeRef
}

// CaptureRestoredReviewInputs 在 UI 主线程捕获离线审核面板补算所需的不可变句柄与当前视图变更引用。
func (a *App) CaptureRestoredReviewInputs(sessionID, cwd, turnKey string) RestoredReviewInputs {
	if a == nil || sessionID == "" {
		return RestoredReviewInputs{}
	}
	in := RestoredReviewInputs{
		SessionID: sessionID,
		CWD:       cwd,
		TurnKey:   turnKey,
		mgr:       a.AgentRuntime.Workflow.FileChanges,
	}
	if a.RT != nil && a.RT.Data != nil {
		in.store = a.RT.Data.Store
	}
	if v := a.Views[sessionID]; v != nil && len(v.Messages) > 0 {
		in.uiRefs = collectRefsFromChatMessages(v.Messages, parseDeliveryTurnNum(turnKey))
	}
	return in
}

// BuildRestoredReviewSummary 在重启恢复审核变更面板且视口交付卡未水合时，利用已捕获引用或持久化消息库补算目标轮次文件摘要。
func BuildRestoredReviewSummary(in RestoredReviewInputs) filechanges.Summary {
	if in.SessionID == "" || in.mgr == nil {
		return filechanges.Summary{}
	}
	if len(in.uiRefs) > 0 {
		return in.mgr.CollectTurnSummary(in.SessionID, in.CWD, in.uiRefs)
	}
	if in.store != nil {
		if stored, err := in.store.Messages(context.Background(), in.SessionID); err == nil && len(stored) > 0 {
			if refs := collectRefsFromLLMMessages(stored, parseDeliveryTurnNum(in.TurnKey)); len(refs) > 0 {
				return in.mgr.CollectTurnSummary(in.SessionID, in.CWD, refs)
			}
		}
	}
	return filechanges.Summary{}
}

func parseDeliveryTurnNum(turnKey string) int {
	if pref := DeliveryTurnPrefix(turnKey); pref != "" {
		numStr := strings.TrimSuffix(strings.TrimPrefix(pref, "delivery-t"), "-")
		if n, err := strconv.Atoi(numStr); err == nil && n > 0 {
			return n
		}
	}
	return 0
}

func collectRefsFromChatMessages(msgs []*ChatMessage, wantTurn int) []*llm.FileChangeRef {
	turn := 0
	var matched, latest []*llm.FileChangeRef
	var cur []*llm.FileChangeRef
	flush := func() {
		if len(cur) == 0 {
			return
		}
		if wantTurn > 0 && turn == wantTurn {
			matched = append([]*llm.FileChangeRef(nil), cur...)
		}
		latest = append([]*llm.FileChangeRef(nil), cur...)
		cur = nil
	}
	for _, m := range msgs {
		if m == nil {
			continue
		}
		if m.Mine && m.Delivery == nil && m.Peer == nil {
			flush()
			turn++
			continue
		}
		if m.FileChanges != nil && (len(m.FileChanges.IDs) > 0 || m.FileChanges.Warning != "") {
			cur = append(cur, m.FileChanges)
		}
		for _, tc := range m.ToolCalls {
			if tc != nil && tc.Changes != nil && (len(tc.Changes.IDs) > 0 || tc.Changes.Warning != "") {
				cur = append(cur, tc.Changes)
			}
		}
	}
	flush()
	if len(matched) > 0 {
		return matched
	}
	return latest
}

func collectRefsFromLLMMessages(msgs []llm.Message, wantTurn int) []*llm.FileChangeRef {
	turn := 0
	var matched, latest []*llm.FileChangeRef
	var cur []*llm.FileChangeRef
	flush := func() {
		if len(cur) == 0 {
			return
		}
		if wantTurn > 0 && turn == wantTurn {
			matched = append([]*llm.FileChangeRef(nil), cur...)
		}
		latest = append([]*llm.FileChangeRef(nil), cur...)
		cur = nil
	}
	for i := range msgs {
		m := &msgs[i]
		if m.Role == llm.RoleUser && !m.IsToolResultOnly() && !m.Synthetic && !m.MidTurn && !m.Steered {
			flush()
			turn++
			continue
		}
		if m.FileChanges != nil && (len(m.FileChanges.IDs) > 0 || m.FileChanges.Warning != "") {
			cur = append(cur, m.FileChanges)
		}
		for j := range m.Content {
			if c := m.Content[j].Changes; c != nil && (len(c.IDs) > 0 || c.Warning != "") {
				cur = append(cur, c)
			}
		}
	}
	flush()
	if len(matched) > 0 {
		return matched
	}
	return latest
}

// FileDeleteConfirmState 保存文件永久删除二次确认弹窗的纯值路径集合。
type FileDeleteConfirmState struct {
	Paths []string
}

// FileConflictConfirmState 保存文件移动/复制同名冲突替换确认弹窗的纯值目标信息。
type FileConflictConfirmState struct {
	Srcs   []string
	DstDir string
	Cut    bool
	Name   string
}

// TerminalCloseConfirmState 保存运行中终端关闭二次确认弹窗的纯身份目标。
type TerminalCloseConfirmState struct {
	TabID int
	Title string
}

// TerminalRenameState 保存终端标签重命名弹窗的草稿与焦点状态。
type TerminalRenameState struct {
	TabID        int
	Draft        string
	InputHandle  ui.Element
	FocusPending bool
}

// AppearanceState 保存宿主本体的薄外观服务句柄、不可变视图快照、主线程色板覆写缓存与细粒度外观修订信号（主线程独占，零互斥锁）。
type AppearanceState struct {
	Service            *appearance.Service
	View               appearance.View
	LastRevision       uint64
	OverrideSource     appearance.OverrideSourceKind
	OverrideOwner      string
	OverrideSkinID     string
	OverrideRev        uint64
	OverrideKey        string
	OverrideVal        *theme.SkinOverride
	skinRev            *ui.Signal[uint64]
	backdropRev        *ui.Signal[uint64]
	contrastPreviewRev *ui.Signal[uint64]
}

func ensureRevSignal(slot **ui.Signal[uint64]) *ui.Signal[uint64] {
	if *slot == nil {
		*slot = ui.NewSignal(uint64(0))
	}
	return *slot
}

func bumpRevSignal(slot **ui.Signal[uint64]) {
	sig := ensureRevSignal(slot)
	sig.Set(sig.Peek() + 1)
}

// SkinRev 返回当前激活皮肤与静态皮肤注册表的单调修订号并建立响应式订阅。
func (s *AppearanceState) SkinRev() uint64 {
	if s == nil {
		return 0
	}
	return ensureRevSignal(&s.skinRev).Get()
}

// BumpSkin 在主线程递增皮肤修订号，唤醒订阅皮肤状态的主题解析器与设置页控件。
func (s *AppearanceState) BumpSkin() {
	if s == nil {
		return
	}
	bumpRevSignal(&s.skinRev)
}

// BackdropRev 返回全局/皮肤背景图与磨砂层状态的单调修订号并建立响应式订阅。
func (s *AppearanceState) BackdropRev() uint64 {
	if s == nil {
		return 0
	}
	return ensureRevSignal(&s.backdropRev).Get()
}

// BumpBackdrop 在主线程递增背景图/磨砂修订号，唤醒背景渲染层刷新。
func (s *AppearanceState) BumpBackdrop() {
	if s == nil {
		return
	}
	bumpRevSignal(&s.backdropRev)
}

// ContrastPreviewRev 返回对比度滑块实时预览的轻量修订号并建立响应式订阅。
func (s *AppearanceState) ContrastPreviewRev() uint64 {
	if s == nil {
		return 0
	}
	return ensureRevSignal(&s.contrastPreviewRev).Get()
}

// BumpContrastPreview 仅在对比度拖动预览帧递增轻量修订号，避免拖动期间触发整页外观重建。
func (s *AppearanceState) BumpContrastPreview() {
	if s == nil {
		return
	}
	bumpRevSignal(&s.contrastPreviewRev)
}

// EditorsRev 返回本机已安装外部编辑器探测修订号并建立响应式订阅。
func (a *App) EditorsRev() uint64 {
	if a == nil {
		return 0
	}
	return ensureRevSignal(&a.HostRuntime.editorsRev).Get()
}

// NotifyEditorsProbed 在主线程递增外部编辑器探测修订号，唤醒设置页、环境卡与面板菜单同步新结果。
func (a *App) NotifyEditorsProbed() {
	if a == nil {
		return
	}
	bumpRevSignal(&a.HostRuntime.editorsRev)
}

// UpdRev 返回应用内更新状态修订号并建立响应式订阅，零侵入 UpdateState 字段与值拷贝路径。
func (a *App) UpdRev() uint64 {
	if a == nil {
		return 0
	}
	return ensureRevSignal(&a.HostRuntime.updRev).Get()
}

// BumpUpd 在主线程递增应用内更新状态修订号，唤醒顶栏更新胶囊、更新弹窗与关于页局部刷新。
func (a *App) BumpUpd() {
	if a == nil {
		return
	}
	bumpRevSignal(&a.HostRuntime.updRev)
}

// OpenImageLightboxFor 在指定窗格所属窗口的 WindowScope 中打开全屏图片灯箱并关闭该窗口内的临时弹层。
func (a *App) OpenImageLightboxFor(paneID string, images []LightboxImage, index int) {
	if a == nil {
		return
	}
	a.WindowForPaneID(paneID).OpenImageLightbox(paneID, images, index)
}

// PanelScope 是插件独立页借给右侧面板的作用域：面板按 Key 分开记住标签布局，文件、git 与预览以选中项目的目录为根。
type PanelScope struct {
	// Key 是 PanelScopeKey 合成的作用域键，在面板里代替会话 ID。
	Key string
	// Owner 是声明作用域的插件 ID：Sessions 里只有此刻属于它的会话算数，见 PanelScopeSessions。
	Owner string
	// Projects 是面板顶部能切换的项目，按显示顺序；Dir 是选中项目的目录，没有项目或用户选了「全部项目」时为空。
	Projects []PanelScopeProject
	Dir      string
	// Default 是页面给的默认项目目录。Manual 为真表示用户手动切过项目，之后面板不再跟着 Default 走。
	Default string
	Manual  bool
	// Sessions 是页面声明的会话，可能含还没进会话列表或不属于 Owner 的；读取走 PanelScopeSessions。
	Sessions []PanelScopeSession
	// AddProject 非 nil 时，面板顶部的项目菜单末尾给一项「添加工作项目」，点了调它（由页面自己选目录、加进去）。
	AddProject func()
}

// PanelScopeProject 是作用域里一个可切换的项目：ID 是对应的 Plume 项目（可为空），Dir 是绝对路径。
type PanelScopeProject struct {
	ID, Name, Dir string
}

// PanelScopeSession 是作用域里的一个会话：Label 给用户看（例如「拍档 · 项目」），Member 是它所属的成员，
// Dir 是它所在项目的目录（空表示不属于任何项目）；后台任务面板按成员或项目筛选时用后两者。
type PanelScopeSession struct {
	ID, Label, Member, Dir string
}

const panelScopeKeyPrefix = "scope:"

// PanelScopeKey 合成插件独立页 pageID 里 key 那个对象的面板作用域键；带固定前缀，不会与会话 ID 冲突。
func PanelScopeKey(pageID, key string) string { return panelScopeKeyPrefix + pageID + "#" + key }

// IsPanelScopeKey 报告 id 是 PanelScopeKey 合成的作用域键，而不是会话 ID。
func IsPanelScopeKey(id string) bool { return strings.HasPrefix(id, panelScopeKeyPrefix) }

// SetPanelScope 让右侧面板改为跟随插件独立页的作用域（组合根设置），从页面给的默认项目开始；传 nil 恢复跟随当前对话。
func (a *App) SetPanelScope(scope *PanelScope) {
	if a == nil {
		return
	}
	if scope == nil {
		a.panelScope = nil
		return
	}
	cp := *scope
	cp.Manual = false
	cp.Dir = cp.defaultDir()
	a.panelScope = &cp
}

// PanelScope 返回插件独立页此刻借用面板的作用域；没借用时为 nil。调用方只读，改动走 RefreshPanelScope 与 SelectPanelScopeProject。
func (a *App) PanelScope() *PanelScope {
	if a == nil {
		return nil
	}
	return a.panelScope
}

// PanelScopeAllProjects 报告面板此刻是否借给 key 这个作用域、且选的是「全部项目」（有项目可选但没选中哪一个）：
// 这时文件和 Git 页没有目录可看，页面上提示去顶部选一个项目。
func (a *App) PanelScopeAllProjects(key string) bool {
	sc := a.PanelScope()
	return sc != nil && key != "" && sc.Key == key && sc.Dir == "" && len(sc.Projects) > 0
}

// RefreshPanelScope 用页面新声明的项目、默认项目与会话更新同一个作用域：没手动切过项目时跟着新的默认项目走，
// 手动选的项目被移出列表时退回默认。返回选中的目录是否变了；作用域不是 next.Key 时不动。
func (a *App) RefreshPanelScope(next PanelScope) bool {
	sc := a.PanelScope()
	if sc == nil || sc.Key != next.Key {
		return false
	}
	prev := sc.Dir
	sc.Owner, sc.AddProject = next.Owner, next.AddProject
	sc.Projects, sc.Default, sc.Sessions = next.Projects, next.Default, next.Sessions
	// 手动选了「全部项目」（Dir 为空）时保留；手动选的项目被移出列表时退回默认。
	if !sc.Manual || sc.Dir != "" && !sc.hasProject(sc.Dir) || len(sc.Projects) == 0 {
		sc.Manual = false
		sc.Dir = sc.defaultDir()
	}
	return sc.Dir != prev
}

// SelectPanelScopeProject 把借用面板的作用域切到项目 dir（须是作用域里的项目），并记为用户手动选择；切换了返回真。
// dir 为空表示「全部项目」：后台任务与终端汇总所有项目，文件与 git 没有单个项目可看。
func (a *App) SelectPanelScopeProject(dir string) bool {
	sc := a.PanelScope()
	if sc == nil || sc.Dir == dir || dir != "" && !sc.hasProject(dir) || dir == "" && len(sc.Projects) == 0 {
		return false
	}
	sc.Dir, sc.Manual = dir, true
	return true
}

// PanelScopeProjectOf 返回借用面板的作用域里包含 path 的项目目录：先按项目目录找最深的那个，
// 再按作用域会话实际所在的目录（例如会话自己的工作树）找；都不包含时返回空串。
func (a *App) PanelScopeProjectOf(path string) string {
	sc := a.PanelScope()
	if sc == nil || !filepath.IsAbs(path) {
		return ""
	}
	best, bestLen := "", -1
	consider := func(root, dir string) {
		if root != "" && len(root) > bestLen && workspace.WithinOrIs(root, path) {
			best, bestLen = dir, len(root)
		}
	}
	for _, p := range sc.Projects {
		consider(p.Dir, p.Dir)
	}
	if best == "" {
		for _, s := range a.PanelScopeSessions() {
			if s.Dir != "" {
				consider(a.SessionCWD(s.ID), s.Dir)
			}
		}
	}
	return best
}

// PanelScopeSessions 返回借用面板的作用域里此刻属于声明插件的会话，按声明顺序。每次现查会话列表：
// 会话刚开、还没进列表时先不算，进了列表就算，不用等页面重新声明；归档的、子会话和别人的会话不算。
func (a *App) PanelScopeSessions() []PanelScopeSession {
	sc := a.PanelScope()
	if sc == nil {
		return nil
	}
	var out []PanelScopeSession
	for _, s := range sc.Sessions {
		if _, ok := a.OwnedSession(sc.Owner, s.ID); ok {
			out = append(out, s)
		}
	}
	return out
}

// PanelScopeShownSessions 是面板此刻按顶部项目选择要汇总的会话：选了某个项目时只算在那个项目里的会话，
// 选「全部项目」（或作用域没有项目）时与 PanelScopeSessions 相同。
func (a *App) PanelScopeShownSessions() []PanelScopeSession {
	all := a.PanelScopeSessions()
	sc := a.PanelScope()
	if sc == nil || sc.Dir == "" {
		return all
	}
	var out []PanelScopeSession
	for _, s := range all {
		if s.Dir == sc.Dir {
			out = append(out, s)
		}
	}
	return out
}

// OwnedSession 返回插件 owner 自己的顶层会话摘要：会话已在列表里、没归档、不是子会话且归属 owner 时才为真。
// 只读校验，不补载任何状态；owner 为空时一律为假。
func (a *App) OwnedSession(owner, sessionID string) (session.Summary, bool) {
	owner, sessionID = strings.TrimSpace(owner), strings.TrimSpace(sessionID)
	if a == nil || owner == "" || sessionID == "" {
		return session.Summary{}, false
	}
	sum, ok := a.FindSession(sessionID)
	if !ok || sum.Archived || strings.TrimSpace(sum.ParentSessionID) != "" || !strings.EqualFold(strings.TrimSpace(sum.Owner), owner) {
		return session.Summary{}, false
	}
	return sum, true
}

func (sc *PanelScope) hasProject(dir string) bool {
	if dir == "" {
		return false
	}
	for _, p := range sc.Projects {
		if p.Dir == dir {
			return true
		}
	}
	return false
}

// defaultDir 返回作用域该选中的目录：默认项目在列表里就用它，否则用第一个项目；没有项目时为空。
func (sc *PanelScope) defaultDir() string {
	if sc.hasProject(sc.Default) {
		return sc.Default
	}
	if len(sc.Projects) > 0 {
		return sc.Projects[0].Dir
	}
	return ""
}

// scopeFor 返回 id 对应的借用作用域；id 不是此刻生效的作用域键时为 nil。
func (a *App) scopeFor(id string) *PanelScope {
	if sc := a.PanelScope(); sc != nil && id != "" && id == sc.Key {
		return sc
	}
	return nil
}

// scopeProject 返回作用域选中项目对应的 Plume 项目；选中的目录不是 Plume 项目时为 nil。
func (a *App) scopeProject(sc *PanelScope) *project.Project {
	for _, p := range sc.Projects {
		if p.Dir != sc.Dir {
			continue
		}
		if found, _ := a.FindProject(p.ID); p.ID != "" && found != nil {
			return found
		}
		break
	}
	if sc.Dir == "" {
		return nil
	}
	found, _ := a.FindProjectByPath(sc.Dir)
	return found
}

// PanelSessionID 返回右侧面板此刻跟随的会话：插件页借用面板时是作用域键，否则就是当前对话 CurrentID。
func (a *App) PanelSessionID() string {
	if a == nil {
		return ""
	}
	if a.panelScope != nil {
		return a.panelScope.Key
	}
	return a.CurrentID
}

// PanelActiveSessionID 与 PanelSessionID 相同，但未被插件页接管时按活动窗格取会话（分屏时即聚焦的那一侧）。
func (a *App) PanelActiveSessionID() string {
	if a != nil && a.panelScope != nil {
		return a.panelScope.Key
	}
	return a.ActiveSessionID()
}

// PanelSessionCWD 返回右侧面板跟随的会话（或借用作用域选中的项目）的目录，文件、git 与终端都以它为根。
func (a *App) PanelSessionCWD() string { return a.SessionCWD(a.PanelSessionID()) }

// PanelProject 返回右侧面板跟随的会话所属的项目；借用作用域时是选中项目对应的 Plume 项目。
func (a *App) PanelProject() *project.Project { return a.ProjectForSession(a.PanelSessionID()) }

// PanelReactiveSignals 透传 state/workflow 面板域 8 信号细粒度响应式信号类型。
type PanelReactiveSignals = statewf.PanelReactiveSignals

// DraftSyncCommand 与 PaneComposerSignals 透传 state/kit/pane 窗格输入框细粒度响应式信号类型。
type (
	DraftSyncCommand    = pane.DraftSyncCommand
	PaneComposerSignals = pane.PaneComposerSignals
)

// WatchProjectPickerRev 响应式订阅项目选择器弹层的开关与过滤修订号。
func (w *WorkspaceUIState) WatchProjectPickerRev() uint64 {
	if w == nil {
		return 0
	}
	return ensureRevSignal(&w.projectPickerRev).Get()
}

// BumpProjectPicker 递增项目选择器弹层修订号。
func (w *WorkspaceUIState) BumpProjectPicker() {
	if w == nil {
		return
	}
	bumpRevSignal(&w.projectPickerRev)
}

// WatchBranchMenuRev 响应式订阅分支切换菜单弹层的开关、搜索与列表修订号。
func (w *WorkspaceUIState) WatchBranchMenuRev() uint64 {
	if w == nil {
		return 0
	}
	return ensureRevSignal(&w.branchMenuRev).Get()
}

// BumpBranchMenu 递增分支切换菜单弹层修订号。
func (w *WorkspaceUIState) BumpBranchMenu() {
	if w == nil {
		return
	}
	bumpRevSignal(&w.branchMenuRev)
}

// WatchWorkspaceRev 响应式订阅工作区栏、Git 忙碌态、工作树勾选与默认模型相关修订号。
func (w *WorkspaceUIState) WatchWorkspaceRev() uint64 {
	if w == nil {
		return 0
	}
	return ensureRevSignal(&w.workspaceRev).Get()
}

// BumpWorkspace 递增工作区栏与工作树状态修订号。
func (w *WorkspaceUIState) BumpWorkspace() {
	if w == nil {
		return
	}
	bumpRevSignal(&w.workspaceRev)
}

// PanelSignals 惰性创建并返回右侧面板域 8 个细粒度主线程响应式信号集合。
func (a *App) PanelSignals() *PanelReactiveSignals {
	if a == nil {
		return nil
	}
	if a.AgentRuntime.PanelReactive == nil {
		a.AgentRuntime.PanelReactive = statewf.NewPanelReactiveSignals()
	}
	return a.AgentRuntime.PanelReactive
}
