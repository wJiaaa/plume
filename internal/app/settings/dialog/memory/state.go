// state.go 定义「设置 › 个性化 › 记忆」的独立状态树、MyGo 1.0 信号同步与子浮层生命周期方法。
package memory

import (
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"

	corememory "plume/internal/core/commands/memory"
)

// State 维护记忆设置页的开关快照、用户与项目记忆文件快照、输入框 FocusBind 焦点、查看与删除确认弹窗状态。
// 外部直接修改导出字段后应调用 Notify()，以同步内部 MyGo 1.0 信号。
type State struct {
	SelectedWorkspace string
	ProjectMenuOpen   bool
	ProjectAnchor     ui.Element

	LoadedKey   string
	Settings    corememory.Settings
	UserEntries []corememory.UserEntry
	Project     corememory.ProjectMemory
	HasProject  bool
	IsWorktree  bool
	RawCWD      string
	LoadError   string
	ActionError string

	FocusField    string
	NewUserDraft  string
	NewUserHandle ui.Element

	Preview     *PreviewFile
	ClearTarget *ClearTarget

	// 内部 MyGo 1.0 细粒度响应式信号（随视图挂载惰性初始化，全部卸载后回收）。
	activeViews       int
	pageRev           *ui.Signal[uint64]
	userEnabledSig    *ui.Signal[bool]
	projectEnabledSig *ui.Signal[bool]
	autoSumEnabledSig *ui.Signal[bool]
	newUserDraftSig   *ui.Signal[string]
	focusSig          *ui.Signal[string]
	projectMenuSig    *ui.Signal[bool]
	previewOpenSig    *ui.Signal[bool]
	previewRev        *ui.Signal[uint64]
	clearOpenSig      *ui.Signal[bool]
	clearRev          *ui.Signal[uint64]
}

// StateFor 惰性初始化并从 *any 槽位取回强类型 *State。
func StateFor(slot *any) *State {
	if slot == nil {
		return &State{Settings: corememory.DefaultSettings()}
	}
	if existing, ok := (*slot).(*State); ok && existing != nil {
		return existing
	}
	st := &State{Settings: corememory.DefaultSettings()}
	*slot = st
	return st
}

func (s *State) mount(host Host) {
	if s == nil {
		return
	}
	loadInitial(s, host)
	s.ensureSignals()
	s.activeViews++
	ui.OnCleanup(func() {
		if s.activeViews > 0 {
			s.activeViews--
		}
		if s.activeViews == 0 {
			s.pageRev = nil
			s.userEnabledSig = nil
			s.projectEnabledSig = nil
			s.autoSumEnabledSig = nil
			s.newUserDraftSig = nil
			s.focusSig = nil
			s.projectMenuSig = nil
			s.previewOpenSig = nil
			s.previewRev = nil
			s.clearOpenSig = nil
			s.clearRev = nil
		}
	})
}

func (s *State) ensureSignals() {
	if s == nil || s.pageRev != nil {
		return
	}
	s.pageRev = ui.NewSignal(uint64(0))
	s.userEnabledSig = ui.NewSignal(s.Settings.UserEnabled)
	s.projectEnabledSig = ui.NewSignal(s.Settings.ProjectEnabled)
	s.autoSumEnabledSig = ui.NewSignal(s.Settings.AutoSummarizeEnabled)
	s.newUserDraftSig = ui.NewSignal(s.NewUserDraft)
	s.focusSig = ui.NewSignal(s.FocusField)
	s.projectMenuSig = ui.NewSignal(s.ProjectMenuOpen)
	s.previewOpenSig = ui.NewSignal(s.Preview != nil)
	s.previewRev = ui.NewSignal(uint64(0))
	s.clearOpenSig = ui.NewSignal(s.ClearTarget != nil)
	s.clearRev = ui.NewSignal(uint64(0))
}

func (s *State) syncSettingsSignals() {
	if s == nil || s.pageRev == nil {
		return
	}
	s.userEnabledSig.Set(s.Settings.UserEnabled)
	s.projectEnabledSig.Set(s.Settings.ProjectEnabled)
	s.autoSumEnabledSig.Set(s.Settings.AutoSummarizeEnabled)
}

// Notify 将导出字段的最新变更同步到内部响应式信号并触发增量刷新。
func (s *State) Notify() {
	if s == nil || s.pageRev == nil {
		return
	}
	s.syncSettingsSignals()
	if s.newUserDraftSig.Peek() != s.NewUserDraft {
		s.newUserDraftSig.Set(s.NewUserDraft)
	}
	if s.focusSig.Peek() != s.FocusField {
		s.focusSig.Set(s.FocusField)
	}
	s.projectMenuSig.Set(s.ProjectMenuOpen)
	if s.Preview != nil {
		s.previewRev.Set(s.previewRev.Peek() + 1)
		s.previewOpenSig.Set(true)
	} else {
		s.previewOpenSig.Set(false)
	}
	if s.ClearTarget != nil {
		s.clearRev.Set(s.clearRev.Peek() + 1)
		s.clearOpenSig.Set(true)
	} else {
		s.clearOpenSig.Set(false)
	}
	s.pageRev.Set(s.pageRev.Peek() + 1)
}

func (s *State) notifyPage() {
	if s != nil && s.pageRev != nil {
		s.syncSettingsSignals()
		s.pageRev.Set(s.pageRev.Peek() + 1)
	}
}

func (s *State) setProjectMenuOpen(open bool) {
	if s == nil {
		return
	}
	s.ProjectMenuOpen = open
	if s.projectMenuSig != nil {
		s.projectMenuSig.Set(open)
	}
}

func (s *State) setPreview(pv *PreviewFile) {
	if s == nil {
		return
	}
	s.Preview = pv
	if s.previewOpenSig != nil {
		if pv != nil {
			s.previewRev.Set(s.previewRev.Peek() + 1)
			s.previewOpenSig.Set(true)
		} else {
			s.previewOpenSig.Set(false)
		}
	}
}

func (s *State) setClearTarget(target *ClearTarget) {
	if s == nil {
		return
	}
	s.ClearTarget = target
	if s.clearOpenSig != nil {
		if target != nil {
			s.clearRev.Set(s.clearRev.Peek() + 1)
			s.clearOpenSig.Set(true)
		} else {
			s.clearOpenSig.Set(false)
		}
	}
}

// SelectWorkspace 切换当前展示的项目工作区并失效缓存。
func (s *State) SelectWorkspace(rootPath string) {
	if s == nil {
		return
	}
	s.ProjectMenuOpen = false
	s.SelectedWorkspace = strings.TrimSpace(rootPath)
	s.LoadedKey = ""
	s.ActionError = ""
	if s.projectMenuSig != nil {
		s.projectMenuSig.Set(false)
	}
}

// Invalidate 失效磁盘快照缓存，使下次刷新重新加载设置与记忆文件。
func (s *State) Invalidate() {
	if s != nil {
		s.LoadedKey = ""
	}
}

// HasChildOverlay 报告当前是否打开了项目下拉、只读查看弹窗或删除二次确认弹窗。
func (s *State) HasChildOverlay() bool {
	if s == nil {
		return false
	}
	return s.ProjectMenuOpen || s.Preview != nil || s.ClearTarget != nil
}

// ResetOverlays 清理全部子浮层、输入框焦点、未提交草稿与缓存键，确保二次打开重新加载持久化数据。
func (s *State) ResetOverlays() {
	if s == nil {
		return
	}
	s.ProjectMenuOpen = false
	s.Preview = nil
	s.ClearTarget = nil
	s.FocusField = ""
	s.NewUserDraft = ""
	s.ActionError = ""
	s.LoadedKey = ""
	if s.pageRev != nil {
		s.projectMenuSig.Set(false)
		s.previewOpenSig.Set(false)
		s.clearOpenSig.Set(false)
		s.focusSig.Set("")
		if s.newUserDraftSig.Peek() != "" {
			s.newUserDraftSig.Set("")
		}
	}
}

func activeWorkspace(st *State, host Host) (root, name string) {
	if st != nil && strings.TrimSpace(st.SelectedWorkspace) != "" {
		ws := strings.TrimSpace(st.SelectedWorkspace)
		for _, pr := range host.Projects {
			if pr.RootPath == ws {
				return ws, pr.Name
			}
		}
		return ws, filepath.Base(ws)
	}
	if ws := strings.TrimSpace(host.WorkspaceDir); ws != "" {
		for _, pr := range host.Projects {
			if pr.RootPath == ws {
				return ws, pr.Name
			}
		}
		return ws, filepath.Base(ws)
	}
	if len(host.Projects) > 0 {
		return strings.TrimSpace(host.Projects[0].RootPath), host.Projects[0].Name
	}
	return "", ""
}
