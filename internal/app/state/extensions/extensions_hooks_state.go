// extensions_hooks_state.go 定义输入框上方待审核项目钩子横幅/逐条审查弹窗状态（按工作树独立），
// 以及回复底部「钩子」500 条运行记录查看弹窗的筛选与展开状态。
package extensions

import (
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/agent/runtime/hooks"
)

// PendingHooksState 维护当前工作目录/工作树的待审核项目钩子横幅与逐条审查弹窗状态。
// 按工作树路径独立追踪，切换工作树时自动清空旧勾选与弹窗态，避免跨工作树误批准。
type PendingHooksState struct {
	WorkspaceDir string
	ConfigPath   string
	Pending      []hooks.ResolvedHook
	DialogOpen   bool
	Selected     map[string]bool
	Busy         bool
	Error        string
	Scroll       *ui.ScrollState
}

// EnsureInit 惰性初始化勾选集合。
func (s *PendingHooksState) EnsureInit() {
	if s == nil {
		return
	}
	if s.Selected == nil {
		s.Selected = map[string]bool{}
	}
	ensureScroll(&s.Scroll)
}

// ScrollState 返回待审核钩子弹窗的非空滚动状态（首次访问时惰性创建）。
func (s *PendingHooksState) ScrollState() *ui.ScrollState {
	if s == nil {
		return ui.NewScrollState()
	}
	return ensureScroll(&s.Scroll)
}

// SyncWorkspace 将当前工作树最新的待审核项目钩子同步到状态；若工作树发生变化则重置弹窗与勾选态。
func (s *PendingHooksState) SyncWorkspace(workspaceDir, configPath string, pending []hooks.ResolvedHook) {
	if s == nil {
		return
	}
	s.EnsureInit()
	cleanWS := cleanWorkspaceKey(workspaceDir)
	switched := s.WorkspaceDir != cleanWS
	s.WorkspaceDir = cleanWS
	s.ConfigPath = strings.TrimSpace(configPath)
	s.Pending = append([]hooks.ResolvedHook(nil), pending...)

	if switched {
		s.DialogOpen = false
		s.Selected = map[string]bool{}
		s.Busy = false
		s.Error = ""
		resetScroll(&s.Scroll)
		return
	}
	// 仅保留仍在待审核列表中的指纹勾选态。
	alive := make(map[string]bool, len(s.Pending))
	for _, item := range s.Pending {
		alive[item.Fingerprint] = true
	}
	for fp := range s.Selected {
		if !alive[fp] {
			delete(s.Selected, fp)
		}
	}
	if len(s.Pending) == 0 {
		s.DialogOpen = false
	}
}

// SyncInspection 直接从 hooks.Store.InspectWorkspace 返回值同步待审核列表。
func (s *PendingHooksState) SyncInspection(insp hooks.WorkspaceInspection) {
	s.SyncWorkspace(insp.WorkspaceDir, insp.ConfigPath, insp.Pending)
}

// PendingCount 返回当前工作树尚未审核的项目钩子总数。
func (s *PendingHooksState) PendingCount() int {
	if s == nil {
		return 0
	}
	return len(s.Pending)
}

// OpenDialog 打开逐条审查弹窗，若尚未勾选任何条目则默认全选方便快速核对或取消勾选。
func (s *PendingHooksState) OpenDialog() {
	if s == nil || len(s.Pending) == 0 {
		return
	}
	s.EnsureInit()
	s.DialogOpen = true
	s.Error = ""
	if len(s.Selected) == 0 {
		s.SelectAll()
	}
}

// CloseDialog 关闭待审核钩子审查弹窗并清除错误提示。
func (s *PendingHooksState) CloseDialog() {
	if s == nil {
		return
	}
	s.DialogOpen = false
	s.Error = ""
}

// ToggleSelected 切换单条待审核钩子指纹的勾选状态。
func (s *PendingHooksState) ToggleSelected(fingerprint string) {
	if s == nil || strings.TrimSpace(fingerprint) == "" {
		return
	}
	s.EnsureInit()
	if s.Selected[fingerprint] {
		delete(s.Selected, fingerprint)
		return
	}
	s.Selected[fingerprint] = true
}

// SelectAll 勾选当前工作树全部待审核钩子。
func (s *PendingHooksState) SelectAll() {
	if s == nil {
		return
	}
	s.EnsureInit()
	s.Selected = make(map[string]bool, len(s.Pending))
	for _, item := range s.Pending {
		if item.Fingerprint != "" {
			s.Selected[item.Fingerprint] = true
		}
	}
}

// ClearSelection 清空全部勾选。
func (s *PendingHooksState) ClearSelection() {
	if s == nil {
		return
	}
	s.Selected = map[string]bool{}
}

// SelectedFingerprints 按展示顺序返回已勾选的钩子指纹列表。
func (s *PendingHooksState) SelectedFingerprints() []string {
	if s == nil || len(s.Selected) == 0 {
		return nil
	}
	out := make([]string, 0, len(s.Selected))
	for _, item := range s.Pending {
		if s.Selected[item.Fingerprint] {
			out = append(out, item.Fingerprint)
		}
	}
	return out
}

// RemoveFingerprint 在单条钩子被批准或拒绝后立即从待审核列表和勾选集合中移除。
func (s *PendingHooksState) RemoveFingerprint(fingerprint string) {
	if s == nil || fingerprint == "" {
		return
	}
	delete(s.Selected, fingerprint)
	filtered := s.Pending[:0]
	for _, item := range s.Pending {
		if item.Fingerprint != fingerprint {
			filtered = append(filtered, item)
		}
	}
	s.Pending = filtered
	if len(s.Pending) == 0 {
		s.DialogOpen = false
	}
}

// HookRunsModalState 维护回复底部点击「钩子」打开的 500 条运行记录查看弹窗状态。
type HookRunsModalState struct {
	Open         bool
	SessionID    string
	FilterEvent  hooks.Event
	FilterStatus hooks.RunStatus
	Query        string
	SearchHandle ui.Element
	FocusField   string
	ExpandedIDs  map[string]bool
	Scroll       *ui.ScrollState
}

// EnsureInit 惰性初始化展开记录集合。
func (s *HookRunsModalState) EnsureInit() {
	if s == nil {
		return
	}
	if s.ExpandedIDs == nil {
		s.ExpandedIDs = map[string]bool{}
	}
	ensureScroll(&s.Scroll)
}

// ScrollState 返回钩子运行记录弹窗的非空滚动状态（首次访问时惰性创建）。
func (s *HookRunsModalState) ScrollState() *ui.ScrollState {
	if s == nil {
		return ui.NewScrollState()
	}
	return ensureScroll(&s.Scroll)
}

// Show 打开指定会话的钩子运行记录查看弹窗。
func (s *HookRunsModalState) Show(sessionID string) {
	if s == nil {
		return
	}
	s.EnsureInit()
	if s.SessionID != sessionID {
		s.SessionID = sessionID
		s.ExpandedIDs = map[string]bool{}
		resetScroll(&s.Scroll)
	}
	s.Open = true
	s.FocusField = "dialog"
}

// Close 关闭钩子运行记录查看弹窗并清理焦点。
func (s *HookRunsModalState) Close() {
	if s == nil {
		return
	}
	s.Open = false
	s.FocusField = ""
}

// ToggleExpanded 切换单条运行记录详情的展开/收起状态。
func (s *HookRunsModalState) ToggleExpanded(recordID string) {
	if s == nil || strings.TrimSpace(recordID) == "" {
		return
	}
	s.EnsureInit()
	if s.ExpandedIDs[recordID] {
		delete(s.ExpandedIDs, recordID)
		return
	}
	s.ExpandedIDs[recordID] = true
}

// ScopedCount 返回按当前弹窗 SessionID 精确过滤并裁剪至最多 500 条后的运行记录总数。
func (s *HookRunsModalState) ScopedCount(records []hooks.RunRecord) int {
	return len(s.scopedRecords(records))
}

func (s *HookRunsModalState) scopedRecords(records []hooks.RunRecord) []hooks.RunRecord {
	if len(records) == 0 {
		return nil
	}
	sid := ""
	if s != nil {
		sid = strings.TrimSpace(s.SessionID)
	}
	scoped := records
	if sid != "" {
		scoped = make([]hooks.RunRecord, 0, min(len(records), MaxHookRunRecords))
		for _, rec := range records {
			if rec.SessionID == sid {
				scoped = append(scoped, rec)
			}
		}
	}
	if len(scoped) > MaxHookRunRecords {
		scoped = scoped[len(scoped)-MaxHookRunRecords:]
	}
	return scoped
}

// FilteredRecords 对传入运行记录先按 SessionID 精确隔离、再执行最多 500 条裁剪、时间倒序排列以及事件/状态/关键词筛选。
func (s *HookRunsModalState) FilteredRecords(records []hooks.RunRecord) []hooks.RunRecord {
	window := s.scopedRecords(records)
	if len(window) == 0 {
		return nil
	}

	var eventFilter hooks.Event
	var statusFilter hooks.RunStatus
	needle := ""
	if s != nil {
		eventFilter = s.FilterEvent
		statusFilter = s.FilterStatus
		needle = strings.ToLower(strings.TrimSpace(s.Query))
	}

	out := make([]hooks.RunRecord, 0, len(window))
	// 倒序输出，让最新触发的钩子记录排在列表最上方。
	for i := len(window) - 1; i >= 0; i-- {
		rec := window[i]
		if eventFilter != "" && rec.Event != eventFilter {
			continue
		}
		if statusFilter != "" && rec.Status != statusFilter {
			continue
		}
		if needle != "" && !hookRecordMatches(rec, needle) {
			continue
		}
		out = append(out, rec)
	}
	return out
}

func hookRecordMatches(rec hooks.RunRecord, needle string) bool {
	return strings.Contains(strings.ToLower(rec.HookName), needle) ||
		strings.Contains(strings.ToLower(string(rec.Event)), needle) ||
		strings.Contains(strings.ToLower(rec.Command), needle) ||
		strings.Contains(strings.ToLower(rec.Matcher), needle) ||
		strings.Contains(strings.ToLower(rec.Summary), needle) ||
		strings.Contains(strings.ToLower(rec.Error), needle)
}

func cleanWorkspaceKey(workspaceDir string) string {
	trimmed := strings.TrimSpace(workspaceDir)
	if trimmed == "" {
		return ""
	}
	return filepath.Clean(trimmed)
}
