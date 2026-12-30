// state.go 定义「设置 › 代码与版本控制 › 项目脚本」页面独占的状态模型、编辑表单与内置 MyGo 1.0 响应式信号（零 sync.Map）。
package scripts

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	corescripts "plume/internal/core/workspace/project/scripts"
)

// ScriptEditorWidth 是新建/编辑项目脚本模态弹窗宽度（px）。
const ScriptEditorWidth float32 = 480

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
	Icon                corescripts.ScriptIcon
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
		Icon:       corescripts.IconPlay,
		FocusField: "name",
	}
}

// OpenEdit 以既有脚本内容填充表单并打开编辑弹窗。
func (f *ScriptEditorForm) OpenEdit(item corescripts.ProjectScript) {
	if f == nil {
		return
	}
	ic := item.Icon
	if !corescripts.IsValidIcon(ic) {
		ic = corescripts.IconPlay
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
func (f *ScriptEditorForm) BuildScript(nameRequiredMsg, cmdRequiredMsg string) (corescripts.ProjectScript, string) {
	if f == nil {
		return corescripts.ProjectScript{}, nameRequiredMsg
	}
	name := strings.TrimSpace(f.Name)
	cmd := strings.TrimSpace(f.Command)
	if name == "" {
		return corescripts.ProjectScript{}, nameRequiredMsg
	}
	if cmd == "" {
		return corescripts.ProjectScript{}, cmdRequiredMsg
	}
	ic := f.Icon
	if !corescripts.IsValidIcon(ic) {
		ic = corescripts.IconPlay
	}
	preview := strings.TrimSpace(f.PreviewURL)
	return corescripts.ProjectScript{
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
	Status            corescripts.RepoScriptsStatus
	Candidates        []corescripts.ProjectScript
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

// ScriptsSettingsState 维护「设置 › 代码与版本控制 › 项目脚本」页面的完整瞬态状态与内置主线程响应式信号。
type ScriptsSettingsState struct {
	Scope             ScriptScopeKind
	SelectedProjectID string
	ScopeMenuOpen     bool

	Editor ScriptEditorForm
	Import RepoImportState

	ConfirmReset bool
	DeleteTarget *corescripts.ProjectScript
	ActionError  string

	Scroll *ui.ScrollState

	pageRev       *ui.Signal[uint64]
	scopeMenuSig  *ui.Signal[bool]
	editorOpenSig *ui.Signal[bool]
	editorRev     *ui.Signal[uint64]
	resetOpenSig  *ui.Signal[bool]
	deleteOpenSig *ui.Signal[bool]
	deleteRev     *ui.Signal[uint64]
	editorGen     uint64
	syncEditor    func()
}

// EnsureInit 保证默认作用域有效（缺省为 ScopeGlobal）并惰性准备滚动状态。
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
	kit.EnsureScroll(&s.Scroll)
}

// ScrollState 惰性返回项目脚本设置页的滚动状态指针。
func (s *ScriptsSettingsState) ScrollState() *ui.ScrollState {
	if s == nil {
		return nil
	}
	return kit.EnsureScroll(&s.Scroll)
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

// HasChildOverlay 非追踪报告脚本设置页当前是否有子浮层或模态确认弹窗打开。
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

func (s *ScriptsSettingsState) ensureSignals() {
	if s == nil {
		return
	}
	if s.pageRev == nil {
		s.pageRev = ui.NewSignal(uint64(0))
	}
	if s.scopeMenuSig == nil {
		s.scopeMenuSig = ui.NewSignal(s.ScopeMenuOpen)
	}
	if s.editorOpenSig == nil {
		s.editorOpenSig = ui.NewSignal(s.Editor.Open)
	}
	if s.editorRev == nil {
		s.editorRev = ui.NewSignal(uint64(0))
	}
	if s.resetOpenSig == nil {
		s.resetOpenSig = ui.NewSignal(s.ConfirmReset)
	}
	if s.deleteOpenSig == nil {
		s.deleteOpenSig = ui.NewSignal(s.DeleteTarget != nil)
	}
	if s.deleteRev == nil {
		s.deleteRev = ui.NewSignal(uint64(0))
	}
}

// WatchHasChildOverlay 响应式订阅并返回项目脚本设置页当前是否打开了作用域下拉、编辑弹窗或二次确认弹窗。
func (s *ScriptsSettingsState) WatchHasChildOverlay() bool {
	if s == nil {
		return false
	}
	s.ensureSignals()
	scopeOpen := s.scopeMenuSig.Get()
	editorOpen := s.editorOpenSig.Get()
	resetOpen := s.resetOpenSig.Get()
	deleteOpen := s.deleteOpenSig.Get()
	return scopeOpen || editorOpen || resetOpen || deleteOpen || s.HasChildOverlay()
}

// Notify 将对 ScriptsSettingsState 字段的变更同步至内置 MyGo 1.0 信号，驱动页面、浮层与编辑弹窗增量刷新。
func (s *ScriptsSettingsState) Notify() {
	if s == nil {
		return
	}
	if s.scopeMenuSig != nil && s.scopeMenuSig.Peek() != s.ScopeMenuOpen {
		s.scopeMenuSig.Set(s.ScopeMenuOpen)
	}
	if s.editorOpenSig != nil {
		wasEditorOpen := s.editorOpenSig.Peek()
		if s.Editor.Open {
			if !wasEditorOpen {
				if s.editorRev != nil {
					s.editorRev.Set(s.editorRev.Peek() + 1)
				}
				s.editorOpenSig.Set(true)
			} else if s.syncEditor != nil {
				s.syncEditor()
			}
		} else if wasEditorOpen {
			s.editorOpenSig.Set(false)
		}
	}
	if s.resetOpenSig != nil && s.resetOpenSig.Peek() != s.ConfirmReset {
		s.resetOpenSig.Set(s.ConfirmReset)
	}
	if s.deleteOpenSig != nil {
		if s.DeleteTarget != nil {
			if s.deleteRev != nil {
				s.deleteRev.Set(s.deleteRev.Peek() + 1)
			}
			s.deleteOpenSig.Set(true)
		} else if s.deleteOpenSig.Peek() {
			s.deleteOpenSig.Set(false)
		}
	}
	if s.pageRev != nil {
		s.pageRev.Set(s.pageRev.Peek() + 1)
	}
}

func (s *ScriptsSettingsState) openEditorCreate() {
	if s == nil {
		return
	}
	s.Editor.OpenCreate()
	if s.editorRev != nil {
		s.editorRev.Set(s.editorRev.Peek() + 1)
	}
	if s.editorOpenSig != nil {
		s.editorOpenSig.Set(true)
	}
}

func (s *ScriptsSettingsState) openEditorEdit() {
	if s == nil {
		return
	}
	if s.editorRev != nil {
		s.editorRev.Set(s.editorRev.Peek() + 1)
	}
	if s.editorOpenSig != nil {
		s.editorOpenSig.Set(true)
	}
}

func (s *ScriptsSettingsState) closeEditor() {
	if s == nil {
		return
	}
	s.Editor.Close()
	if s.editorOpenSig != nil {
		s.editorOpenSig.Set(false)
	}
}

func (s *ScriptsSettingsState) setConfirmReset(open bool) {
	if s == nil {
		return
	}
	s.ConfirmReset = open
	if s.resetOpenSig != nil {
		s.resetOpenSig.Set(open)
	}
}

func (s *ScriptsSettingsState) setDeleteTargetOpen(open bool) {
	if s == nil {
		return
	}
	if s.deleteOpenSig != nil {
		s.deleteOpenSig.Set(open)
	}
	if open && s.deleteRev != nil {
		s.deleteRev.Set(s.deleteRev.Peek() + 1)
	}
}

type editorSignals struct {
	name        *ui.Signal[string]
	cmd         *ui.Signal[string]
	preview     *ui.Signal[string]
	icon        *ui.Signal[corescripts.ScriptIcon]
	autoOpen    *ui.Signal[bool]
	runWT       *ui.Signal[bool]
	waitSetup   *ui.Signal[bool]
	stopArchive *ui.Signal[bool]
	focus       *ui.Signal[string]
	errText     *ui.Signal[string]
	saving      *ui.Signal[bool]
}

func newEditorSignals(ed *ScriptEditorForm) *editorSignals {
	return &editorSignals{
		name:        ui.NewSignal(ed.Name),
		cmd:         ui.NewSignal(ed.Command),
		preview:     ui.NewSignal(ed.PreviewURL),
		icon:        ui.NewSignal(ed.Icon),
		autoOpen:    ui.NewSignal(strings.TrimSpace(ed.PreviewURL) != "" && ed.AutoOpenPreview),
		runWT:       ui.NewSignal(ed.RunOnWorktreeCreate),
		waitSetup:   ui.NewSignal(ed.RunOnWorktreeCreate && ed.WaitForSetup),
		stopArchive: ui.NewSignal(ed.StopOnArchive),
		focus:       ui.NewSignal(ed.FocusField),
		errText:     ui.NewSignal(ed.Error),
		saving:      ui.NewSignal(ed.Saving),
	}
}

func (es *editorSignals) syncFrom(ed *ScriptEditorForm) {
	if es.name.Peek() != ed.Name {
		es.name.Set(ed.Name)
	}
	if es.cmd.Peek() != ed.Command {
		es.cmd.Set(ed.Command)
	}
	if es.preview.Peek() != ed.PreviewURL {
		es.preview.Set(ed.PreviewURL)
	}
	if es.icon.Peek() != ed.Icon {
		es.icon.Set(ed.Icon)
	}
	wantAuto := strings.TrimSpace(ed.PreviewURL) != "" && ed.AutoOpenPreview
	if es.autoOpen.Peek() != wantAuto {
		es.autoOpen.Set(wantAuto)
	}
	if es.runWT.Peek() != ed.RunOnWorktreeCreate {
		es.runWT.Set(ed.RunOnWorktreeCreate)
	}
	wantWait := ed.RunOnWorktreeCreate && ed.WaitForSetup
	if es.waitSetup.Peek() != wantWait {
		es.waitSetup.Set(wantWait)
	}
	if es.stopArchive.Peek() != ed.StopOnArchive {
		es.stopArchive.Set(ed.StopOnArchive)
	}
	if es.focus.Peek() != ed.FocusField {
		es.focus.Set(ed.FocusField)
	}
	if es.errText.Peek() != ed.Error {
		es.errText.Set(ed.Error)
	}
	if es.saving.Peek() != ed.Saving {
		es.saving.Set(ed.Saving)
	}
}
