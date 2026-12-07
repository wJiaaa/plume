// state.go 定义个性化设置页的独立状态树、宿主回调契约、草稿暂存与脏态/子浮层判定。
package personalization

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/agent/prompt"
)

// PresetDraft 暂存单个预设弹窗中尚未保存的草稿（Esc 或点遮罩关闭时保留，重开同一预设自动恢复）。
type PresetDraft struct {
	Name       string
	Identity   string
	Guidelines string
}

// EditorSession 描述当前打开的预设新建/编辑/复制模态框状态。
type EditorSession struct {
	DraftKey      string // "new" | "copy:<id>" | "<id>"
	EditID        string // 空表示新建或复制，非空表示修改既有预设
	Builtin       bool
	Title         string
	InitName      string
	InitIdentity  string
	InitGuide     string
	Name          string
	Identity      string
	Guidelines    string
	Error         string
	ConfirmCancel bool
	FocusField    bool
}

// IsDirty 报告当前弹窗表单是否相对初始打开内容存在未保存修改。
func (e *EditorSession) IsDirty() bool {
	if e == nil {
		return false
	}
	if !e.Builtin && strings.TrimSpace(e.Name) != strings.TrimSpace(e.InitName) {
		return true
	}
	return strings.TrimSpace(e.Identity) != strings.TrimSpace(e.InitIdentity) ||
		strings.TrimSpace(e.Guidelines) != strings.TrimSpace(e.InitGuide)
}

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
	PresetsError  string

	ToneMenuOpen bool
	ToneAnchor   ui.Element

	Editor       *EditorSession
	Drafts       map[string]PresetDraft
	DeleteTarget *prompt.PresetItem
	ResetTarget  *prompt.PresetItem

	// 内部 MyGo 1.0 细粒度响应式信号（惰性初始化）。
	instDraftSig     *ui.Signal[string]
	instCommittedSig *ui.Signal[string]
	instSavedSig     *ui.Signal[bool]
	instErrSig       *ui.Signal[string]
	cancelSavedTimer func()

	presetsRev      *ui.Signal[uint64]
	toneSig         *ui.Signal[prompt.Tone]
	toneMenuOpenSig *ui.Signal[bool]

	editorOpenSig *ui.Signal[bool]
	editorRev     *ui.Signal[uint64]
	resetOpenSig  *ui.Signal[bool]
	resetRev      *ui.Signal[uint64]
	deleteOpenSig *ui.Signal[bool]
	deleteRev     *ui.Signal[uint64]
}

// Host 由 settings/dialog 注入的宿主数据与持久化回调，彻底解耦 *state.App。
type Host struct {
	GlobalInstructions string
	Tone               prompt.Tone
	Reduced            bool
	LoadPresets        func() prompt.PresetsView
	SaveInstructions   func(text string) error
	SelectTone         func(tone prompt.Tone)
	SelectPreset       func(id string) error
	SavePreset         func(in prompt.SavePresetInput) (prompt.PresetItem, error)
	ResetPreset        func(id string) error
	RemovePreset       func(id string) error
}

func (s *State) ensureSignals(host Host) {
	if s == nil {
		return
	}
	if s.presetsRev != nil {
		return
	}
	curTone := host.Tone
	if curTone == "" {
		curTone = prompt.ToneFriendly
	}
	s.instDraftSig = ui.NewSignal(s.InstructionsDraft)
	s.instCommittedSig = ui.NewSignal(host.GlobalInstructions)
	s.instSavedSig = ui.NewSignal(false)
	s.instErrSig = ui.NewSignal(s.InstructionsError)
	s.presetsRev = ui.NewSignal(uint64(0))
	s.toneSig = ui.NewSignal(curTone)
	s.toneMenuOpenSig = ui.NewSignal(s.ToneMenuOpen)
	s.editorOpenSig = ui.NewSignal(s.Editor != nil)
	s.editorRev = ui.NewSignal(uint64(0))
	s.resetOpenSig = ui.NewSignal(s.ResetTarget != nil)
	s.resetRev = ui.NewSignal(uint64(0))
	s.deleteOpenSig = ui.NewSignal(s.DeleteTarget != nil)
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

// Notify 将导出字段的最新变更同步到内部响应式信号并触发增量刷新。
func (s *State) Notify() {
	if s == nil || s.presetsRev == nil {
		return
	}
	if s.instDraftSig.Peek() != s.InstructionsDraft {
		s.instDraftSig.Set(s.InstructionsDraft)
	}
	if s.instErrSig.Peek() != s.InstructionsError {
		s.instErrSig.Set(s.InstructionsError)
	}
	s.toneMenuOpenSig.Set(s.ToneMenuOpen)
	s.editorOpenSig.Set(s.Editor != nil)
	if s.Editor != nil {
		s.editorRev.Set(s.editorRev.Peek() + 1)
	}
	s.resetOpenSig.Set(s.ResetTarget != nil)
	if s.ResetTarget != nil {
		s.resetRev.Set(s.resetRev.Peek() + 1)
	}
	s.deleteOpenSig.Set(s.DeleteTarget != nil)
	if s.DeleteTarget != nil {
		s.deleteRev.Set(s.deleteRev.Peek() + 1)
	}
	s.presetsRev.Set(s.presetsRev.Peek() + 1)
}

func (s *State) setToneMenuOpen(open bool) {
	if s == nil {
		return
	}
	s.ToneMenuOpen = open
	if s.toneMenuOpenSig != nil {
		s.toneMenuOpenSig.Set(open)
	}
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
		s.resetOpenSig.Set(target != nil)
		if target != nil {
			s.resetRev.Set(s.resetRev.Peek() + 1)
		}
	}
}

func (s *State) setDeleteTarget(target *prompt.PresetItem) {
	if s == nil {
		return
	}
	s.DeleteTarget = target
	if s.deleteOpenSig != nil {
		s.deleteOpenSig.Set(target != nil)
		if target != nil {
			s.deleteRev.Set(s.deleteRev.Peek() + 1)
		}
	}
}

func (s *State) notifyPresets() {
	if s != nil && s.presetsRev != nil {
		s.presetsRev.Set(s.presetsRev.Peek() + 1)
	}
}

// StateFor 惰性初始化并从 *any 槽位取回强类型 *State，避免 state 包反向依赖本包。
func StateFor(slot *any) *State {
	if slot == nil {
		return &State{}
	}
	if existing, ok := (*slot).(*State); ok && existing != nil {
		return existing
	}
	st := &State{Drafts: map[string]PresetDraft{}}
	*slot = st
	return st
}

// HasChildOverlay 报告当前是否打开了语气菜单、预设编辑弹窗或删除/恢复默认确认框。
func (s *State) HasChildOverlay() bool {
	if s == nil {
		return false
	}
	return s.ToneMenuOpen || s.Editor != nil || s.DeleteTarget != nil || s.ResetTarget != nil
}

// ResetOverlays 在关闭设置弹窗或切换至其他设置章节时清理全部子浮层（保留未提交的预设草稿字典）。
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
	s.cancelSavedFeedback()
	if s.presetsRev != nil {
		s.toneMenuOpenSig.Set(false)
		s.editorOpenSig.Set(false)
		s.deleteOpenSig.Set(false)
		s.resetOpenSig.Set(false)
	}
}

// StashEditorDraft 将当前编辑器未保存修改按 DraftKey 暂存；若已与初值一致则移除草稿。
func (s *State) StashEditorDraft() {
	if s == nil || s.Editor == nil {
		return
	}
	if s.Drafts == nil {
		s.Drafts = map[string]PresetDraft{}
	}
	if s.Editor.IsDirty() {
		s.Drafts[s.Editor.DraftKey] = PresetDraft{
			Name:       s.Editor.Name,
			Identity:   s.Editor.Identity,
			Guidelines: s.Editor.Guidelines,
		}
	} else {
		delete(s.Drafts, s.Editor.DraftKey)
	}
}

func (s *State) openEditor(ed *EditorSession) {
	s.restoreDraftInto(ed)
	s.Editor = ed
	if s.editorOpenSig != nil {
		s.editorRev.Set(s.editorRev.Peek() + 1)
		s.editorOpenSig.Set(true)
	}
}

// OpenNewEditor 打开新建预设弹窗，若有对应未保存草稿自动恢复。
func (s *State) OpenNewEditor(title string) {
	s.openEditor(&EditorSession{
		DraftKey:   "new",
		Title:      title,
		FocusField: true,
	})
}

// OpenEditEditor 打开编辑既有预设弹窗，若有对应未保存草稿自动恢复。
func (s *State) OpenEditEditor(item prompt.PresetItem, title string) {
	s.openEditor(&EditorSession{
		DraftKey:     item.ID,
		EditID:       item.ID,
		Builtin:      item.Builtin,
		Title:        title,
		InitName:     item.Name,
		InitIdentity: item.Identity,
		InitGuide:    item.Guidelines,
		Name:         item.Name,
		Identity:     item.Identity,
		Guidelines:   item.Guidelines,
		FocusField:   true,
	})
}

// OpenCopyEditor 基于既有预设打开复制新建弹窗，若有对应未保存草稿自动恢复。
func (s *State) OpenCopyEditor(item prompt.PresetItem, copyName, title string) {
	s.openEditor(&EditorSession{
		DraftKey:     "copy:" + item.ID,
		Title:        title,
		InitName:     copyName,
		InitIdentity: item.Identity,
		InitGuide:    item.Guidelines,
		Name:         copyName,
		Identity:     item.Identity,
		Guidelines:   item.Guidelines,
		FocusField:   true,
	})
}

func (s *State) restoreDraftInto(ed *EditorSession) {
	if s == nil || ed == nil || s.Drafts == nil {
		return
	}
	if d, ok := s.Drafts[ed.DraftKey]; ok {
		if !ed.Builtin {
			ed.Name = d.Name
		}
		ed.Identity = d.Identity
		ed.Guidelines = d.Guidelines
	}
}

// ClearDraft 清除指定键的暂存草稿（用于保存成功或用户明确确认放弃改动）。
func (s *State) ClearDraft(key string) {
	if s != nil && s.Drafts != nil {
		delete(s.Drafts, key)
	}
}
