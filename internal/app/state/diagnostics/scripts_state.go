// scripts_state.go 定义项目脚本设置页状态（global/project 作用域、编辑弹窗表单、.plume/scripts.json 导入错误）与工作树初始化等待条状态。
package diagnostics

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/workspace/project/scripts"
)

// ScriptScopeKind 标识项目脚本设置页当前编辑的作用域。
type ScriptScopeKind string

const (
	// ScopeGlobal 表示全局默认脚本配置。
	ScopeGlobal ScriptScopeKind = "global"
	// ScopeProject 表示单个项目的独立覆写配置。
	ScopeProject ScriptScopeKind = "project"
)

// ProjectChoice 描述可供项目脚本设置页选择的一个已登记项目。
type ProjectChoice struct {
	ID       string
	Name     string
	RootPath string
}

// ScriptEditorForm 保存 480px 新建/编辑项目脚本弹窗的实时表单字段与 FocusBind 焦点状态。
type ScriptEditorForm struct {
	Open      bool
	EditingID string // 空表示新建脚本，非空表示修改既有脚本

	Name                string
	Command             string
	Icon                scripts.ScriptIcon
	PreviewURL          string
	AutoOpenPreview     bool
	RunOnWorktreeCreate bool
	WaitForSetup        bool
	StopOnArchive       bool

	IconMenuOpen bool
	IconAnchor   ui.Element

	// FocusField 绑定到全部文本输入框的 FocusBind（"name" | "command" | "preview" | ""），支持按 Esc 真正失焦。
	FocusField    string
	NameHandle    ui.Element
	CommandHandle ui.Element
	PreviewHandle ui.Element

	Error  string
	Saving bool
}

// OpenCreate 重置表单并打开新建脚本弹窗。
func (f *ScriptEditorForm) OpenCreate() {
	if f == nil {
		return
	}
	*f = ScriptEditorForm{
		Open:       true,
		Icon:       scripts.IconPlay,
		FocusField: "name",
	}
}

// OpenEdit 以既有脚本内容填充表单并打开编辑弹窗。
func (f *ScriptEditorForm) OpenEdit(item scripts.ProjectScript) {
	if f == nil {
		return
	}
	ic := item.Icon
	if !scripts.IsValidIcon(ic) {
		ic = scripts.IconPlay
	}
	*f = ScriptEditorForm{
		Open:                true,
		EditingID:           item.ID,
		Name:                item.Name,
		Command:             item.Command,
		Icon:                ic,
		PreviewURL:          item.PreviewURL,
		AutoOpenPreview:     item.PreviewURL != "" && item.AutoOpenPreview,
		RunOnWorktreeCreate: item.RunOnWorktreeCreate,
		WaitForSetup:        item.RunOnWorktreeCreate && item.WaitForSetup,
		StopOnArchive:       item.StopOnArchive,
		FocusField:          "name",
	}
}

// Close 关闭脚本编辑弹窗并清空子浮层与焦点目标。
func (f *ScriptEditorForm) Close() {
	if f == nil {
		return
	}
	f.Open = false
	f.IconMenuOpen = false
	f.FocusField = ""
	f.Error = ""
	f.Saving = false
}

// BuildScript 校验并构造归一化的 ProjectScript（维护 WaitForSetup/AutoOpenPreview 依赖不变量）。
func (f *ScriptEditorForm) BuildScript(nameRequiredMsg, cmdRequiredMsg string) (scripts.ProjectScript, string) {
	if f == nil {
		return scripts.ProjectScript{}, nameRequiredMsg
	}
	name := strings.TrimSpace(f.Name)
	cmd := strings.TrimSpace(f.Command)
	if name == "" {
		return scripts.ProjectScript{}, nameRequiredMsg
	}
	if cmd == "" {
		return scripts.ProjectScript{}, cmdRequiredMsg
	}
	ic := f.Icon
	if !scripts.IsValidIcon(ic) {
		ic = scripts.IconPlay
	}
	preview := strings.TrimSpace(f.PreviewURL)
	return scripts.ProjectScript{
		ID:                  f.EditingID,
		Name:                name,
		Command:             cmd,
		Icon:                ic,
		RunOnWorktreeCreate: f.RunOnWorktreeCreate,
		WaitForSetup:        f.RunOnWorktreeCreate && f.WaitForSetup,
		StopOnArchive:       f.StopOnArchive,
		PreviewURL:          preview,
		AutoOpenPreview:     preview != "" && f.AutoOpenPreview,
	}, ""
}

// RepoImportState 记录最近一次读取或导入 <projectRoot>/.plume/scripts.json 的状态与红框错误信息。
type RepoImportState struct {
	ScannedProjectID  string
	Path              string
	Status            scripts.RepoScriptsStatus
	Candidates        []scripts.ProjectScript
	Error             string // 非空时在设置页顶部红框展示解析错误
	LastImportedCount int
	LastSkippedCount  int
	LastNotice        string
	LastNoticeAt      time.Time
}

// Reset 清空仓库导入结果与错误态（切换作用域时调用）。
func (r *RepoImportState) Reset() {
	if r == nil {
		return
	}
	*r = RepoImportState{}
}

// ScriptsSettingsState 维护「设置 › 代码与版本控制 › 项目脚本」页面的完整瞬态状态。
type ScriptsSettingsState struct {
	Scope             ScriptScopeKind
	SelectedProjectID string
	ScopeMenuOpen     bool

	Editor ScriptEditorForm
	Import RepoImportState

	ConfirmReset bool
	DeleteTarget *scripts.ProjectScript
	ActionError  string

	Scroll *ui.ScrollState
}

// EnsureInit 保证默认作用域有效（缺省为 ScopeGlobal）。
func (s *ScriptsSettingsState) EnsureInit() {
	if s == nil {
		return
	}
	if s.Scope != ScopeGlobal && s.Scope != ScopeProject {
		s.Scope = ScopeGlobal
	}
	if s.Scope == ScopeGlobal {
		s.SelectedProjectID = ""
	}
	ensureScroll(&s.Scroll)
}

// SelectGlobal 切换到全局默认作用域并重置项目专属导入状态与浮层。
func (s *ScriptsSettingsState) SelectGlobal() {
	if s == nil {
		return
	}
	s.Scope = ScopeGlobal
	s.SelectedProjectID = ""
	s.ScopeMenuOpen = false
	s.ConfirmReset = false
	s.DeleteTarget = nil
	s.ActionError = ""
	s.Import.Reset()
}

// SelectProject 切换到指定项目作用域；项目变化时清理旧的导入错误与待确认状态。
func (s *ScriptsSettingsState) SelectProject(projectID string) {
	if s == nil {
		return
	}
	id := strings.TrimSpace(projectID)
	if id == "" {
		s.SelectGlobal()
		return
	}
	changed := s.Scope != ScopeProject || s.SelectedProjectID != id
	s.Scope = ScopeProject
	s.SelectedProjectID = id
	s.ScopeMenuOpen = false
	if changed {
		s.ConfirmReset = false
		s.DeleteTarget = nil
		s.ActionError = ""
		s.Import.Reset()
	}
}

// HasChildOverlay 报告脚本设置页当前是否有子浮层或模态确认弹窗打开。
func (s *ScriptsSettingsState) HasChildOverlay() bool {
	if s == nil {
		return false
	}
	return s.ScopeMenuOpen || s.Editor.Open || s.ConfirmReset || s.DeleteTarget != nil
}

// ResetOverlays 关闭脚本设置页的全部子浮层与弹窗。
func (s *ScriptsSettingsState) ResetOverlays() {
	if s == nil {
		return
	}
	s.ScopeMenuOpen = false
	s.Editor.Close()
	s.ConfirmReset = false
	s.DeleteTarget = nil
}

// SetupStatusBar 描述工作树初始化同步屏障期间输入框上方的等待条状态。
type SetupStatusBar struct {
	Active         bool
	SessionID      string
	ScriptName     string
	TabID          string
	StartedAt      time.Time
	OnOpenTerminal func(sessionID, tabID string)
	rev            *ui.Signal[uint64]
}

// WatchRev 响应式订阅工作树初始化等待条状态变更修订号。
func (b *SetupStatusBar) WatchRev() uint64 {
	if b == nil {
		return 0
	}
	if b.rev == nil {
		b.rev = ui.NewSignal(uint64(0))
	}
	return b.rev.Get()
}

func (b *SetupStatusBar) bumpRev() {
	if b == nil {
		return
	}
	if b.rev == nil {
		b.rev = ui.NewSignal(uint64(0))
	}
	b.rev.Set(b.rev.Peek() + 1)
}

// ApplyFromCore 根据 core/scripts.SetupBarState 同步等待条显示状态与开始时间戳。
func (b *SetupStatusBar) ApplyFromCore(bar scripts.SetupBarState, now time.Time) {
	if b == nil {
		return
	}
	if !bar.Active {
		b.Active = false
		b.SessionID = bar.SessionID
		b.ScriptName = ""
		b.TabID = ""
		b.StartedAt = time.Time{}
		b.bumpRev()
		return
	}
	if !b.Active || b.SessionID != bar.SessionID || b.TabID != bar.TabID || b.ScriptName != bar.ScriptName {
		if now.IsZero() {
			now = time.Now()
		}
		b.StartedAt = now
	}
	b.Active = true
	b.SessionID = bar.SessionID
	b.ScriptName = bar.ScriptName
	b.TabID = bar.TabID
	b.bumpRev()
}

// ElapsedSeconds 返回等待条已运行的整秒数（下限为 0）。
func (b *SetupStatusBar) ElapsedSeconds(now time.Time) int {
	if b == nil || !b.Active || b.StartedAt.IsZero() {
		return 0
	}
	sec := int(now.Sub(b.StartedAt) / time.Second)
	if sec < 0 {
		return 0
	}
	return sec
}

// TriggerOpenTerminal 调用打开对应终端标签的回调（若已配置且有 TabID）。
func (b *SetupStatusBar) TriggerOpenTerminal() bool {
	if b == nil || !b.Active || b.OnOpenTerminal == nil {
		return false
	}
	b.OnOpenTerminal(b.SessionID, b.TabID)
	return true
}
