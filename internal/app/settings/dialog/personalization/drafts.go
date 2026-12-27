// drafts.go 定义预设编辑会话与草稿暂存/恢复辅助方法。
package personalization

import (
	"strings"

	"plume/internal/core/agent/prompt"
	"plume/internal/infra/locales"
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

func (e *EditorSession) title() string {
	if e != nil && e.EditID != "" {
		return locales.PromptPresetEditTitle(presetDisplayName(prompt.PresetItem{
			ID:      e.EditID,
			Name:    e.InitName,
			Builtin: e.Builtin,
		}))
	}
	return locales.PromptPresetNewTitle()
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
	if s.editorRev != nil {
		s.editorRev.Set(s.editorRev.Peek() + 1)
	}
	if s.editorOpenSig != nil {
		s.editorOpenSig.Set(true)
	}
}

// OpenNewEditor 打开新建预设弹窗，若有对应未保存草稿自动恢复。
func (s *State) OpenNewEditor() {
	s.openEditor(&EditorSession{
		DraftKey:   "new",
		FocusField: true,
	})
}

// OpenEditEditor 打开编辑既有预设弹窗，若有对应未保存草稿自动恢复。
func (s *State) OpenEditEditor(item prompt.PresetItem) {
	s.openEditor(&EditorSession{
		DraftKey:     item.ID,
		EditID:       item.ID,
		Builtin:      item.Builtin,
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
func (s *State) OpenCopyEditor(item prompt.PresetItem) {
	copyName := locales.PromptPresetCopyName(presetDisplayName(item))
	s.openEditor(&EditorSession{
		DraftKey:     "copy:" + item.ID,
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
