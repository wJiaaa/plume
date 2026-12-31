// state.go 定义个性化设置页的独立状态树、宿主回调契约、草稿暂存与脏态/子浮层判定。
package personalization

import (
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/agent/prompt"
)

// State 维护个性化设置页的指令编辑草稿、2 秒保存反馈态、预设列表快照及各子弹窗状态。
// 外部直接修改导出字段后应调用 Notify()，以同步内部 MyGo 1.0 信号。
type State struct {
	InstructionsDraft   string
	InstructionsLoaded  bool
	InstructionsSavedAt time.Time
	InstructionsError   string
	InstructionsHandle  ui.Element

	PresetsLoaded bool
	PresetsView   prompt.PresetsView
	PresetsError  string // 仅存原始错误原因（err.Error()），渲染期惰性格式化以支持切语言原位刷新

	ToneMenuOpen bool

	Editor       *EditorSession
	Drafts       map[string]PresetDraft
	DeleteTarget *prompt.PresetItem
	ResetTarget  *prompt.PresetItem

	// 内部 MyGo 1.0 细粒度响应式信号（随视图挂载惰性初始化，全部卸载后回收）。
	activeViews      int
	instDraftSig     *ui.Signal[string]
	instSavedSig     *ui.Signal[bool]
	instErrSig       *ui.Signal[string]
	cancelSavedTimer func()

	presetsRev      *ui.Signal[uint64]
	toneMenuOpenSig *ui.Signal[bool]

	editorOpenSig *ui.Signal[bool]
	editorRev     *ui.Signal[uint64]
	resetOpenSig  *ui.Signal[bool]
	resetRev      *ui.Signal[uint64]
	deleteOpenSig *ui.Signal[bool]
	deleteRev     *ui.Signal[uint64]
}

// Host 由 settings/dialog 注入的宿主响应式读取与持久化回调，彻底解耦 *state.App。
type Host struct {
	ReadGlobalInstructions func() string
	ReadTone               func() prompt.Tone
	Reduced                bool
	LoadPresets            func() prompt.PresetsView
	SaveInstructions       func(text string) error
	SelectTone             func(tone prompt.Tone)
	SelectPreset           func(id string) error
	SavePreset             func(in prompt.SavePresetInput) (prompt.PresetItem, error)
	ResetPreset            func(id string) error
	RemovePreset           func(id string) error
}

func (h Host) readGlobalInstructions() string {
	if h.ReadGlobalInstructions != nil {
		return h.ReadGlobalInstructions()
	}
	return ""
}

func (h Host) readTone() prompt.Tone {
	if h.ReadTone != nil {
		if t := h.ReadTone(); t != "" {
			return t
		}
	}
	return prompt.ToneFriendly
}

func (s *State) ensureLoaded(host Host) {
	if s == nil {
		return
	}
	if !s.InstructionsLoaded {
		s.InstructionsDraft = ui.Untrack(host.readGlobalInstructions)
		s.InstructionsLoaded = true
	}
	if !s.PresetsLoaded && host.LoadPresets != nil {
		s.PresetsView = ui.Untrack(host.LoadPresets)
		s.PresetsLoaded = true
	}
}

func (s *State) mount(host Host) {
	if s == nil {
		return
	}
	s.ensureLoaded(host)
	s.ensureSignals()
	s.activeViews++
	ui.OnCleanup(func() {
		if s.activeViews > 0 {
			s.activeViews--
		}
		if s.activeViews == 0 {
			s.instDraftSig = nil
			s.instSavedSig = nil
			s.instErrSig = nil
			s.presetsRev = nil
			// 因为外层模态聚合会在页面卸载重挂间持续订阅四枚子浮层开关信号，这里保留实例防订阅脱钩。
			s.editorRev = nil
			s.resetRev = nil
			s.deleteRev = nil
		}
	})
}

func (s *State) ensureOverlaySignals() {
	if s == nil {
		return
	}
	if s.toneMenuOpenSig == nil {
		s.toneMenuOpenSig = ui.NewSignal(s.ToneMenuOpen)
	}
	if s.editorOpenSig == nil {
		s.editorOpenSig = ui.NewSignal(s.Editor != nil)
	}
	if s.resetOpenSig == nil {
		s.resetOpenSig = ui.NewSignal(s.ResetTarget != nil)
	}
	if s.deleteOpenSig == nil {
		s.deleteOpenSig = ui.NewSignal(s.DeleteTarget != nil)
	}
}

// ReloadPresets 失效预设缓存；若页面已挂载则立即重读磁盘并刷新列表。
func (s *State) ReloadPresets(load func() prompt.PresetsView) {
	if s == nil {
		return
	}
	s.PresetsLoaded = false
	if s.presetsRev == nil {
		return
	}
	if load != nil {
		s.PresetsView = load()
		s.PresetsLoaded = true
	}
	s.presetsRev.Set(s.presetsRev.Peek() + 1)
}

func (s *State) ensureSignals() {
	if s == nil {
		return
	}
	s.ensureOverlaySignals()
	if s.presetsRev != nil {
		return
	}
	s.instDraftSig = ui.NewSignal(s.InstructionsDraft)
	s.instSavedSig = ui.NewSignal(false)
	s.instErrSig = ui.NewSignal(s.InstructionsError)
	s.presetsRev = ui.NewSignal(uint64(0))
	s.editorRev = ui.NewSignal(uint64(0))
	s.resetRev = ui.NewSignal(uint64(0))
	s.deleteRev = ui.NewSignal(uint64(0))
}

func (s *State) cancelSavedFeedback() {
	if s == nil {
		return
	}
	if s.cancelSavedTimer != nil {
		s.cancelSavedTimer()
		s.cancelSavedTimer = nil
	}
	if s.instSavedSig != nil {
		s.instSavedSig.Set(false)
	}
}

// SyncExternalInstructions 在设置页以外的入口保存全局规范后同步草稿态；
// 草稿已与新值一致时保持原样，避免冲掉设置页自身刚触发的 2s「已保存」提示。
func (s *State) SyncExternalInstructions(text string) {
	if s == nil || s.InstructionsDraft == text {
		return
	}
	s.InstructionsDraft = text
	s.InstructionsError = ""
	s.InstructionsSavedAt = time.Time{}
	s.cancelSavedFeedback()
	s.Notify()
}

// Notify 将导出字段的最新变更同步到内部响应式信号并触发增量刷新。
func (s *State) Notify() {
	if s == nil {
		return
	}
	if s.toneMenuOpenSig != nil {
		s.toneMenuOpenSig.Set(s.ToneMenuOpen)
	}
	if s.editorOpenSig != nil {
		if s.Editor != nil && s.editorRev != nil {
			s.editorRev.Set(s.editorRev.Peek() + 1)
		}
		s.editorOpenSig.Set(s.Editor != nil)
	}
	if s.resetOpenSig != nil {
		if s.ResetTarget != nil && s.resetRev != nil {
			s.resetRev.Set(s.resetRev.Peek() + 1)
		}
		s.resetOpenSig.Set(s.ResetTarget != nil)
	}
	if s.deleteOpenSig != nil {
		if s.DeleteTarget != nil && s.deleteRev != nil {
			s.deleteRev.Set(s.deleteRev.Peek() + 1)
		}
		s.deleteOpenSig.Set(s.DeleteTarget != nil)
	}
	if s.presetsRev == nil {
		return
	}
	if s.instDraftSig.Peek() != s.InstructionsDraft {
		s.instDraftSig.Set(s.InstructionsDraft)
	}
	if s.instErrSig.Peek() != s.InstructionsError {
		s.instErrSig.Set(s.InstructionsError)
	}
	s.presetsRev.Set(s.presetsRev.Peek() + 1)
}

func (s *State) closeEditor() {
	if s == nil {
		return
	}
	s.Editor = nil
	if s.editorOpenSig != nil {
		s.editorOpenSig.Set(false)
	}
}

func (s *State) setResetTarget(target *prompt.PresetItem) {
	if s == nil {
		return
	}
	s.ResetTarget = target
	if s.resetOpenSig != nil {
		if target != nil && s.resetRev != nil {
			s.resetRev.Set(s.resetRev.Peek() + 1)
		}
		s.resetOpenSig.Set(target != nil)
	}
}

func (s *State) setDeleteTarget(target *prompt.PresetItem) {
	if s == nil {
		return
	}
	s.DeleteTarget = target
	if s.deleteOpenSig != nil {
		if target != nil && s.deleteRev != nil {
			s.deleteRev.Set(s.deleteRev.Peek() + 1)
		}
		s.deleteOpenSig.Set(target != nil)
	}
}

func (s *State) notifyPresets() {
	if s != nil && s.presetsRev != nil {
		s.presetsRev.Set(s.presetsRev.Peek() + 1)
	}
}

// NewState 创建个性化设置页的强类型状态实例并初始化草稿字典。
func NewState() *State {
	return &State{Drafts: map[string]PresetDraft{}}
}

// HasChildOverlay 响应式报告当前是否打开了语气菜单、预设编辑弹窗或删除/恢复默认确认框。
func (s *State) HasChildOverlay() bool {
	if s == nil {
		return false
	}
	s.ensureOverlaySignals()
	toneOpen := s.toneMenuOpenSig.Get()
	editorOpen := s.editorOpenSig.Get()
	resetOpen := s.resetOpenSig.Get()
	deleteOpen := s.deleteOpenSig.Get()
	return toneOpen || editorOpen || resetOpen || deleteOpen ||
		s.ToneMenuOpen || s.Editor != nil || s.DeleteTarget != nil || s.ResetTarget != nil
}

// ResetOverlays 在关闭设置弹窗或切换至其他设置章节时清理全部子浮层与未保存指令草稿（保留预设编辑弹窗草稿字典）。
func (s *State) ResetOverlays() {
	if s == nil {
		return
	}
	if s.Editor != nil {
		s.StashEditorDraft()
		s.Editor = nil
	}
	s.ToneMenuOpen = false
	s.DeleteTarget = nil
	s.ResetTarget = nil
	s.InstructionsLoaded = false
	s.InstructionsDraft = ""
	s.InstructionsError = ""
	s.PresetsLoaded = false
	s.cancelSavedFeedback()
	if s.toneMenuOpenSig != nil {
		s.toneMenuOpenSig.Set(false)
	}
	if s.editorOpenSig != nil {
		s.editorOpenSig.Set(false)
	}
	if s.deleteOpenSig != nil {
		s.deleteOpenSig.Set(false)
	}
	if s.resetOpenSig != nil {
		s.resetOpenSig.Set(false)
	}
	if s.presetsRev != nil {
		if s.instDraftSig != nil && s.instDraftSig.Peek() != "" {
			s.instDraftSig.Set("")
		}
		if s.instErrSig != nil && s.instErrSig.Peek() != "" {
			s.instErrSig.Set("")
		}
	}
}
