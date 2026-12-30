// workspace.go 定义项目与路径解析、WorkspaceCacheEntry/WorkspaceUIState 单一工作区事实源及会话环境投影连接入口。
package state

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	envview "plume/internal/app/state/environment"
	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit"
	corewf "plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/core/workspace/project"
)

// WorkspaceCacheEntry 缓存单个工作目录的 Git 状态、分支列表与项目级安全配置快照，作为全仓唯一工作区事实源。
type WorkspaceCacheEntry struct {
	GitStatus       gitutil.Status
	HasGit          bool
	GitStatusGen    int
	GitStatusBusy   bool
	ProjectCfg      project.ProjectConfig
	HasCfg          bool
	CfgLoading      bool
	CfgSnapSig      uint64
	ProjectCfgGen   int
	Branches        gitutil.BranchList
	HasBranch       bool
	BranchLoadGen   int
	BranchLoading   bool
	GitFiles        []string
	GitFilesLoaded  bool
	GitFilesLoading bool
	gitRev          *ui.Signal[uint64]
}

// WorkspaceUIState 封装项目菜单、多源目录、分支菜单与按目录索引的唯一缓存 WorkspaceCache。
type WorkspaceUIState struct {
	ProjectMenu                               *statenav.ProjectMenuState
	ProjectPickerHandle                       ui.Element
	ProjectPickerOpen                         bool
	ProjectPickerWindowID, BranchMenuWindowID string
	ProjectFoldersModal                       string
	ProjectRemoveConfirm                      *statenav.ProjectRemoveState
	ProjectCreate                             *statenav.ProjectCreateState
	BranchMenuOpen, BranchSwitching           bool
	branchSwitchingSig                        *ui.Signal[bool]
	WorkspaceCache                            map[string]*WorkspaceCacheEntry
	projectPickerRev                          *ui.Signal[uint64]
	branchMenuRev                             *ui.Signal[uint64]
	workspaceRev                              *ui.Signal[uint64]
}

// WatchProjectPickerRev 响应式订阅项目选择器弹层的开关与过滤修订号。
func (w *WorkspaceUIState) WatchProjectPickerRev() uint64 {
	if w == nil {
		return 0
	}
	return kit.EnsureRevSignal(&w.projectPickerRev).Get()
}

// BumpProjectPicker 递增项目选择器弹层修订号。
func (w *WorkspaceUIState) BumpProjectPicker() {
	if w != nil {
		kit.BumpRevSignal(&w.projectPickerRev)
	}
}

// WatchBranchMenuRev 响应式订阅分支切换菜单弹层的开关、搜索与列表修订号。
func (w *WorkspaceUIState) WatchBranchMenuRev() uint64 {
	if w == nil {
		return 0
	}
	return kit.EnsureRevSignal(&w.branchMenuRev).Get()
}

// BumpBranchMenu 递增分支切换菜单弹层修订号。
func (w *WorkspaceUIState) BumpBranchMenu() {
	if w != nil {
		kit.BumpRevSignal(&w.branchMenuRev)
	}
}

// WatchWorkspaceRev 响应式订阅工作区栏、Git 忙碌态、工作树勾选与默认模型相关修订号。
func (w *WorkspaceUIState) WatchWorkspaceRev() uint64 {
	if w == nil {
		return 0
	}
	return kit.EnsureRevSignal(&w.workspaceRev).Get()
}

// BumpWorkspace 递增工作区栏与工作树状态修订号。
func (w *WorkspaceUIState) BumpWorkspace() {
	if w != nil {
		kit.BumpRevSignal(&w.workspaceRev)
	}
}

// Projects 返回当前注册项目列表切片（主线程只读，禁止调用方原地修改）。
func (a *App) Projects() []project.Project {
	if a == nil {
		return nil
	}
	return a.projects
}

// ReplaceProjects 在主线程整体替换项目列表并递增侧栏项目修订号。
func (a *App) ReplaceProjects(projects []project.Project) {
	if a == nil {
		return
	}
	a.projects = projects
	a.SidebarSignals().BumpProjects()
}

// AppendProject 在主线程追加单个项目并递增侧栏项目修订号。
func (a *App) AppendProject(p project.Project) {
	if a == nil {
		return
	}
	a.projects = append(a.projects, p)
	a.SidebarSignals().BumpProjects()
}

// RemoveProjectAt 在主线程按合法下标移除项目并递增侧栏项目修订号。
func (a *App) RemoveProjectAt(idx int) (project.Project, bool) {
	if a == nil || idx < 0 || idx >= len(a.projects) {
		return project.Project{}, false
	}
	removed := a.projects[idx]
	a.projects = append(a.projects[:idx], a.projects[idx+1:]...)
	a.SidebarSignals().BumpProjects()
	return removed, true
}

// UpdateProject 在主线程按项目 ID 原地更新单条项目配置并递增侧栏项目修订号。
func (a *App) UpdateProject(id string, fn func(*project.Project)) bool {
	if a == nil || id == "" || fn == nil {
		return false
	}
	for i := range a.projects {
		if a.projects[i].ID == id {
			fn(&a.projects[i])
			a.SidebarSignals().BumpProjects()
			return true
		}
	}
	return false
}

// UpdateProjects 在主线程批量更新项目列表；仅当 fn 返回 true 时递增侧栏项目修订号。
func (a *App) UpdateProjects(fn func([]project.Project) bool) bool {
	if a == nil || fn == nil || len(a.projects) == 0 {
		return false
	}
	if !fn(a.projects) {
		return false
	}
	a.SidebarSignals().BumpProjects()
	return true
}

// FindProject 按 ID 查找项目配置及下标。
func (a *App) FindProject(id string) (*project.Project, int) {
	if id == "" {
		return nil, -1
	}
	for i := range a.projects {
		if a.projects[i].ID == id {
			return &a.projects[i], i
		}
	}
	return nil, -1
}

// FindProjectByPath 按归一化主目录路径查找项目配置及下标。
func (a *App) FindProjectByPath(dir string) (*project.Project, int) {
	clean := filepath.Clean(dir)
	for i := range a.projects {
		if filepath.Clean(a.projects[i].Path) == clean {
			return &a.projects[i], i
		}
	}
	return nil, -1
}

// ProjectForSession 返回指定会话（空 ID 表示欢迎页草稿）关联的项目；面板作用域键返回作用域选中的项目。
func (a *App) ProjectForSession(sessionID string) *project.Project {
	if IsPanelScopeKey(sessionID) {
		if sc := a.scopeFor(sessionID); sc != nil {
			return a.scopeProject(sc)
		}
		return nil
	}
	if sessionID != "" {
		if s, ok := a.FindSession(sessionID); ok {
			if p, _ := a.FindProject(s.ProjectID); p != nil {
				return p
			}
			if s.CWD != "" {
				if p, _ := a.FindProjectByPath(s.CWD); p != nil {
					return p
				}
			}
			return nil
		}
	}
	if pid := a.Prefs.SelectedProjectID(); pid != "" {
		if p, _ := a.FindProject(pid); p != nil {
			return p
		}
	}
	return nil
}

// CurrentProject 返回当前会话或新对话关联的项目。
func (a *App) CurrentProject() *project.Project {
	return a.ProjectForSession(a.CurrentID)
}

// SessionCWD 返回指定会话所属的工作目录；面板作用域键返回作用域选中的项目目录（没有项目时为空）。
// 面板各标签按归属键解析目录都经过这里，所以插件页借用面板时文件、git、预览与终端自然落在选中的项目里。
func (a *App) SessionCWD(sessionID string) string {
	if IsPanelScopeKey(sessionID) {
		if sc := a.scopeFor(sessionID); sc != nil {
			return sc.Dir
		}
		return ""
	}
	if sessionID != "" {
		if s, ok := a.FindSession(sessionID); ok {
			if s.CWD != "" {
				return s.CWD
			}
			if p, _ := a.FindProject(s.ProjectID); p != nil {
				return p.Path
			}
			return ""
		}
	}
	if p := a.ProjectForSession(sessionID); p != nil {
		return p.Path
	}
	return ""
}

// CurrentSessionCWD 返回当前激活会话或新对话所属的工作目录。
func (a *App) CurrentSessionCWD() string {
	return a.SessionCWD(a.CurrentID)
}

// ValidateChatWorkspaceRoot 校验用户选定的自定义聊天工作区根目录是否安全合法。
func (a *App) ValidateChatWorkspaceRoot(raw string) (string, error) {
	return workspace.ValidateChatWorkspaceRoot(raw, a.DataDir)
}

// InspectChatWorkspace 检查指定聊天临时工作区的存在状态与用户文件计数。
func (a *App) InspectChatWorkspace(dir string) workspace.ChatWorkspaceInfo {
	return workspace.InspectChatWorkspace(dir)
}

// ChatWorkspaceRoot 解析当前生效的聊天默认临时工作区根目录。
func (a *App) ChatWorkspaceRoot() string {
	return workspace.ResolveChatWorkspaceRoot(a.Prefs.ChatWorkspaceRoot(), a.DataDir)
}

// IsChatWorkspacePath 快速判断目标路径是否位于当前聊天默认临时工作区目录内。
func (a *App) IsChatWorkspacePath(path string) bool {
	return workspace.IsChatWorkspacePathFast(a.Prefs.ChatWorkspaceRoot(), a.DataDir, path)
}

func toProjectionMessage(m *transcript.ChatMessage) envview.ProjectionMessage {
	if m == nil {
		return envview.ProjectionMessage{}
	}
	var calls []envview.ProjectionToolCall
	if !m.Mine && len(m.ToolCalls) > 0 {
		for _, tc := range m.ToolCalls {
			if tc == nil || tc.Name != "submit_plan" || tc.IsError || len(tc.Details) == 0 {
				continue
			}
			calls = append(calls, envview.ProjectionToolCall{
				ID:      tc.Id,
				Name:    tc.Name,
				IsError: tc.IsError,
				Details: tc.Details,
			})
		}
	}
	return envview.ProjectionMessage{
		Mine:       m.Mine,
		FileRefs:   m.FileRefs,
		Images:     m.Images,
		ToolImages: m.ToolImages,
		ToolCalls:  calls,
	}
}

func toProjectionMessages(msgs []*transcript.ChatMessage) []envview.ProjectionMessage {
	if len(msgs) == 0 {
		return nil
	}
	out := make([]envview.ProjectionMessage, 0, len(msgs))
	for _, m := range msgs {
		if m != nil {
			out = append(out, toProjectionMessage(m))
		}
	}
	return out
}

// EnsureEnvProjection 返回会话的环境投影句柄；首次读取未初始化夹具时静默水合，零构建期信号写入。
func (v *SessionView) EnsureEnvProjection() *envview.SessionEnvProjection {
	if v == nil {
		return nil
	}
	if !v.EnvProj.Initialized() {
		v.EnvProj.HydrateQuiet(toProjectionMessages(v.Messages), len(v.CompactionRuns))
	}
	return &v.EnvProj
}

// RebuildEnvProjection 按当前消息与压缩记录全量重建会话环境投影，仅推进实际发生变化的细粒度修订号。
func (v *SessionView) RebuildEnvProjection() {
	if v == nil {
		return
	}
	v.EnvProj.Rebuild(toProjectionMessages(v.Messages), len(v.CompactionRuns))
}

// RecordEnvProjectionMessage 增量合入新增消息至会话环境投影；未初始化时先执行全量重建确保历史不遗漏。
func (v *SessionView) RecordEnvProjectionMessage(m *transcript.ChatMessage) {
	if v == nil || m == nil {
		return
	}
	if !v.EnvProj.Initialized() {
		v.RebuildEnvProjection()
		return
	}
	v.EnvProj.RecordMessage(toProjectionMessage(m))
}

// RecordEnvProjectionToolImages 增量合入工具返回图片至会话环境投影。
func (v *SessionView) RecordEnvProjectionToolImages(images []llm.Content) {
	if v == nil || len(images) == 0 {
		return
	}
	if !v.EnvProj.Initialized() {
		v.RebuildEnvProjection()
		return
	}
	v.EnvProj.RecordToolImages(images)
}

// RecordEnvProjectionApprovedPlan 增量合入已完成的 submit_plan 工具结果至会话环境投影。
func (v *SessionView) RecordEnvProjectionApprovedPlan(tc *transcript.ToolCallEntry) {
	if v == nil || tc == nil || tc.Name != "submit_plan" || tc.IsError || len(tc.Details) == 0 {
		return
	}
	if !v.EnvProj.Initialized() {
		v.RebuildEnvProjection()
		return
	}
	v.EnvProj.RecordApprovedPlanTool(tc.Id, tc.Name, tc.IsError, tc.Details)
}

// SyncEnvCompactionCount 将当前会话 CompactionRuns 数量同步至环境投影并按需推进 CompactionRev。
func (v *SessionView) SyncEnvCompactionCount() {
	if v == nil {
		return
	}
	if !v.EnvProj.Initialized() {
		v.RebuildEnvProjection()
		return
	}
	v.EnvProj.SyncCompactionCount(len(v.CompactionRuns))
}

// ApprovedPlans 从会话环境投影读取已批准计划快照列表（首次读取自动静默水合）。
func (v *SessionView) ApprovedPlans() []corewf.ApprovedPlanEntry {
	if v == nil {
		return nil
	}
	return v.EnsureEnvProjection().ApprovedPlans()
}

// EnvRefs 从会话环境投影读取去重后的文件与图片引用快照（首次读取自动静默水合）。
func (v *SessionView) EnvRefs() ([]envview.ReferenceFile, []llm.Content) {
	if v == nil {
		return nil, nil
	}
	proj := v.EnsureEnvProjection()
	return proj.FileRefs(), proj.ImageRefs()
}

// EnvCompactionCount 从会话环境投影读取压缩记录计数（首次读取自动静默水合）。
func (v *SessionView) EnvCompactionCount() int {
	if v == nil {
		return 0
	}
	return v.EnsureEnvProjection().CompactionCount()
}

// GitRev 响应式读取并订阅当前工作目录 Git 状态缓存的修订号。
func (e *WorkspaceCacheEntry) GitRev() uint64 {
	if e == nil {
		return 0
	}
	return kit.EnsureRevSignal(&e.gitRev).Get()
}

func (e *WorkspaceCacheEntry) bumpGitRev() {
	if e != nil {
		kit.BumpRevSignal(&e.gitRev)
	}
}

func gitStatusEqual(a, b gitutil.Status) bool {
	if a.IsRepo != b.IsRepo || a.Root != b.Root || a.Branch != b.Branch ||
		a.Added != b.Added || a.Removed != b.Removed ||
		a.Upstream != b.Upstream || a.Ahead != b.Ahead || a.Behind != b.Behind ||
		a.RemoteState != b.RemoteState || a.Remote != b.Remote ||
		a.Operation != b.Operation || a.Head != b.Head ||
		a.HasHead != b.HasHead || a.IsDefaultBranch != b.IsDefaultBranch ||
		a.ErrReason != b.ErrReason {
		return false
	}
	if (a.Unpushed == nil) != (b.Unpushed == nil) {
		return false
	}
	if a.Unpushed != nil && *a.Unpushed != *b.Unpushed {
		return false
	}
	return slices.Equal(a.Changes, b.Changes)
}

// GitStatusRevFor 响应式读取并订阅指定工作目录 Git 状态缓存的修订号；空目录返回 0。
func (a *App) GitStatusRevFor(cwd string) uint64 {
	e := a.WorkspaceCacheEntryFor(cwd)
	if e == nil {
		return 0
	}
	return e.GitRev()
}

// WatchBranchSwitching 响应式读取并订阅全局 Git 分支切换忙碌态。
func (a *App) WatchBranchSwitching() bool {
	if a == nil {
		return false
	}
	return kit.WatchLazySignal(&a.Workspace.branchSwitchingSig, a.Workspace.BranchSwitching)
}

// SetBranchSwitching 在主线程更新 Git 分支切换忙碌态并同步细粒度信号。
func (a *App) SetBranchSwitching(switching bool) {
	if a != nil {
		kit.SetLazySignal(&a.Workspace.BranchSwitching, &a.Workspace.branchSwitchingSig, switching)
	}
}

// SetEnvironmentCardPrefs 归一化并写入 Prefs.EnvironmentCard 细粒度信号（唯一事实源）。
func (a *App) SetEnvironmentCardPrefs(next envview.Prefs) {
	if a == nil {
		return
	}
	norm := envview.ClonePrefs(next)
	a.Prefs.SetEnvironmentCard(&norm)
}

// WorkspaceCacheEntryFor 返回指定工作目录在 WorkspaceCache 中的唯一条目，不存在时按需初始化。
func (a *App) WorkspaceCacheEntryFor(cwd string) *WorkspaceCacheEntry {
	cwd = strings.TrimSpace(cwd)
	if a == nil || cwd == "" {
		return nil
	}
	if a.Workspace.WorkspaceCache == nil {
		a.Workspace.WorkspaceCache = map[string]*WorkspaceCacheEntry{}
	}
	e, ok := a.Workspace.WorkspaceCache[cwd]
	if !ok || e == nil {
		e = &WorkspaceCacheEntry{}
		a.Workspace.WorkspaceCache[cwd] = e
	}
	return e
}

func (a *App) workspaceCacheEntryIfPresent(cwd string) *WorkspaceCacheEntry {
	cwd = strings.TrimSpace(cwd)
	if a == nil || cwd == "" || a.Workspace.WorkspaceCache == nil {
		return nil
	}
	return a.Workspace.WorkspaceCache[cwd]
}

// GitStatusFor 从唯一缓存读取指定目录当前有效的 Git 状态快照。
func (a *App) GitStatusFor(cwd string) (gitutil.Status, bool) {
	if e := a.workspaceCacheEntryIfPresent(cwd); e != nil && e.HasGit {
		return e.GitStatus, true
	}
	return gitutil.Status{}, false
}

// GitStatusBusyFor 报告指定工作目录当前是否有在途的 Git 状态刷新。
func (a *App) GitStatusBusyFor(cwd string) bool {
	e := a.workspaceCacheEntryIfPresent(cwd)
	return e != nil && e.GitStatusBusy
}

// BranchLoadingFor 报告指定工作目录当前是否有在途的 Git 分支列表加载。
func (a *App) BranchLoadingFor(cwd string) bool {
	e := a.workspaceCacheEntryIfPresent(cwd)
	return e != nil && e.BranchLoading
}

// BeginGitStatusProbe 为指定工作目录递增 Git 状态探测代际号，并按需置位在途忙碌标记。
func (a *App) BeginGitStatusProbe(cwd string, markBusy bool) int {
	e := a.WorkspaceCacheEntryFor(cwd)
	if e == nil {
		return 0
	}
	if markBusy {
		e.GitStatusBusy = true
	}
	e.GitStatusGen++
	return e.GitStatusGen
}

// AbandonGitStatusProbe 在异步 Git 探测提前中止或失败时按代际清除在途忙碌标记，返回是否实际清除了忙碌态。
func (a *App) AbandonGitStatusProbe(cwd string, gen int) bool {
	if gen <= 0 {
		return false
	}
	e := a.workspaceCacheEntryIfPresent(cwd)
	if e == nil || e.GitStatusGen != gen {
		return false
	}
	wasBusy := e.GitStatusBusy
	e.GitStatusBusy = false
	return wasBusy
}

// CommitGitStatus 按目录代际校验并提交最新 Git 状态；若 gen 已过期则拒绝覆盖缓存。
func (a *App) CommitGitStatus(cwd string, gen int, st gitutil.Status) bool {
	e := a.WorkspaceCacheEntryFor(cwd)
	if e == nil {
		return false
	}
	// 先校验代际再写入，防止同目录重叠并发刷新中较早返回的旧快照倒灌覆盖较新结果。
	if e.GitStatusGen != gen {
		return false
	}
	changed := !e.HasGit || !gitStatusEqual(e.GitStatus, st)
	e.GitStatusBusy = false
	e.GitStatus = st
	e.HasGit = true
	if changed {
		e.bumpGitRev()
	}
	return true
}

// SetGitStatusSnapshot 写入来自 Git 面板等新鲜探测的快照，并递增代际号使更早的异步刷新自动失效。
func (a *App) SetGitStatusSnapshot(cwd string, st gitutil.Status) {
	e := a.WorkspaceCacheEntryFor(cwd)
	if e == nil {
		return
	}
	changed := !e.HasGit || !gitStatusEqual(e.GitStatus, st)
	e.GitStatusGen++
	e.GitStatusBusy = false
	e.GitStatus = st
	e.HasGit = true
	if changed {
		e.bumpGitRev()
	}
}

// InvalidateGitStatus 在刷新报错且无错误原因时清空有效标记并归零 GitStatus，杜绝下游误读过期 IsRepo。
func (a *App) InvalidateGitStatus(cwd string, gen int) bool {
	e := a.WorkspaceCacheEntryFor(cwd)
	if e == nil {
		return false
	}
	if e.GitStatusGen != gen {
		return false
	}
	changed := e.HasGit
	e.GitStatusBusy = false
	e.HasGit = false
	e.GitStatus = gitutil.Status{}
	if changed {
		e.bumpGitRev()
	}
	return true
}

// BranchesFor 从唯一缓存读取指定目录最近加载的 Git 分支列表。
func (a *App) BranchesFor(cwd string) (gitutil.BranchList, bool) {
	if e := a.workspaceCacheEntryIfPresent(cwd); e != nil && e.HasBranch {
		return e.Branches, true
	}
	return gitutil.BranchList{}, false
}

// ProjectCfgFor 从唯一缓存读取指定目录已加载的项目级安全配置。
func (a *App) ProjectCfgFor(cwd string) (project.ProjectConfig, bool) {
	if e := a.workspaceCacheEntryIfPresent(cwd); e != nil && e.HasCfg {
		return e.ProjectCfg, true
	}
	return project.ProjectConfig{}, false
}
