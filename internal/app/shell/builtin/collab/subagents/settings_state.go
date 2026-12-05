// settings_state.go 管理子智能体设置页状态、编辑器草稿留存、项目去重、工具目录与模型/思考档位解析。
package subagents

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/collab/subagents"
	"plume/internal/ui/atoms/display"
)

type projectChoice struct {
	Path string
	Name string
}

type stashedAgentDraft struct {
	draft domain.AgentDraft
	scope domain.AgentScope
}

type agentEditorState struct {
	record           *domain.AgentRecord
	copy             bool
	project          string
	projectName      string
	draftKey         string
	initialDraft     domain.AgentDraft
	initialScope     domain.AgentScope
	draft            domain.AgentDraft
	scope            domain.AgentScope
	errText          string
	leaving          bool
	advancedOpen     bool
	avatarPickerOpen bool
	scopeOpen        bool
	focusName        bool
	avatarBtn        ui.Handle
	scopeBtn         ui.Handle
	nameHandle       ui.Handle
	descHandle       ui.Handle
	scroll           ui.ScrollState
	owners           map[string]string
	taken            []display.Avatar
}

type settingsUIState struct {
	projectPath       string
	query             string
	notice            string
	errText           string
	highlightName     string
	scopeMenuOpen     bool
	scopeBtn          ui.Handle
	searchHandle      ui.Handle
	modelMenuAgent    string
	modelPicker       modelpicker.State
	thinkingMenuAgent string
	modelAnchors      map[string]*ui.Handle
	thinkingAnchors   map[string]*ui.Handle
	editor            *agentEditorState
	deleteTarget      *domain.AgentRecord
	deleteFromEditor  bool
	drafts            map[string]stashedAgentDraft
}

func newSettingsUIState() *settingsUIState {
	return &settingsUIState{
		modelAnchors:    map[string]*ui.Handle{},
		thinkingAnchors: map[string]*ui.Handle{},
		drafts:          map[string]stashedAgentDraft{},
	}
}

func (s *settingsUIState) anchorFor(m map[string]*ui.Handle, name string) *ui.Handle {
	h := m[name]
	if h == nil {
		h = &ui.Handle{}
		m[name] = h
	}
	return h
}

func (s *settingsUIState) modelAnchor(name string) *ui.Handle {
	return s.anchorFor(s.modelAnchors, name)
}

func (s *settingsUIState) thinkingAnchor(name string) *ui.Handle {
	return s.anchorFor(s.thinkingAnchors, name)
}

func (s *settingsUIState) stashEditorDraft() {
	ed := s.editor
	if ed == nil {
		return
	}
	if ed.isDirty() {
		s.drafts[ed.draftKey] = stashedAgentDraft{draft: cloneAgentDraft(ed.draft), scope: ed.scope}
	} else {
		delete(s.drafts, ed.draftKey)
	}
}

func (s *settingsUIState) clearEditorDraft(key string) {
	delete(s.drafts, key)
}

func (ed *agentEditorState) isDirty() bool {
	if ed == nil {
		return false
	}
	if ed.scope != ed.initialScope {
		return true
	}
	a, b := ed.draft, ed.initialDraft
	return a.Name != b.Name || a.Description != b.Description || a.Prompt != b.Prompt ||
		a.AllTools != b.AllTools || a.Avatar != b.Avatar || !slices.Equal(a.Tools, b.Tools)
}

func cloneAgentDraft(d domain.AgentDraft) domain.AgentDraft {
	cp := d
	cp.Tools = slices.Clone(d.Tools)
	return cp
}

// HasSettingsOverlay 报告设置页当前是否存在打开中的下拉菜单、编辑模态窗或删除确认框。
func (p *Plugin) HasSettingsOverlay() bool {
	if p == nil || p.settings == nil {
		return false
	}
	st := p.settings
	return st.scopeMenuOpen || st.modelMenuAgent != "" || st.thinkingMenuAgent != "" ||
		st.editor != nil || st.deleteTarget != nil
}

// ResetSettingsOverlays 关闭设置页全部暂态浮层；若编辑器存在未保存改动则暂存至本次应用退出前。
func (p *Plugin) ResetSettingsOverlays() {
	if p == nil || p.settings == nil {
		return
	}
	st := p.settings
	st.stashEditorDraft()
	st.editor = nil
	st.scopeMenuOpen = false
	st.modelMenuAgent = ""
	st.modelPicker.Close()
	st.thinkingMenuAgent = ""
	st.deleteTarget = nil
	st.deleteFromEditor = false
}

func (p *Plugin) trashPath(path string) error {
	if p != nil && p.app != nil && p.app.Host.TrashPathFn != nil {
		return p.app.Host.TrashPathFn(path)
	}
	return mygo.Shell.TrashItem(path)
}

// deduplicateProjects 合并指向同一磁盘目录的多个项目名称，以 " / " 串联并保留出现顺序。
func (p *Plugin) deduplicateProjects() []projectChoice {
	if p == nil || p.app == nil || len(p.app.Projects) == 0 {
		return nil
	}
	var order []string
	namesByPath := map[string][]string{}
	for _, pr := range p.app.Projects {
		path := strings.TrimSpace(pr.Path)
		if path == "" {
			continue
		}
		if _, exists := namesByPath[path]; !exists {
			order = append(order, path)
		}
		name := strings.TrimSpace(pr.Name)
		if name == "" {
			name = path
		}
		namesByPath[path] = append(namesByPath[path], name)
	}
	out := make([]projectChoice, 0, len(order))
	for _, path := range order {
		out = append(out, projectChoice{Path: path, Name: strings.Join(namesByPath[path], " / ")})
	}
	return out
}

func (p *Plugin) activeProject(choices []projectChoice) *projectChoice {
	if p == nil || p.settings == nil || p.settings.projectPath == "" {
		return nil
	}
	for i := range choices {
		if choices[i].Path == p.settings.projectPath {
			return &choices[i]
		}
	}
	return nil
}

var defaultFallbackTools = []domain.ToolOption{
	{Name: "read", Kind: prompt.ToolKindView},
	{Name: "ls", Kind: prompt.ToolKindList},
	{Name: "glob", Kind: prompt.ToolKindFind},
	{Name: "grep", Kind: prompt.ToolKindSearch},
	{Name: "write", Kind: prompt.ToolKindCreate},
	{Name: "edit", Kind: prompt.ToolKindModify},
	{Name: "bash", Kind: prompt.ToolKindCommand},
	{Name: "bash_output", Kind: prompt.ToolKindJob},
}

func (p *Plugin) availableToolOptions() []domain.ToolOption {
	if p == nil || p.app == nil || p.app.RT.Agent == nil || p.app.RT.Agent.Registry() == nil {
		return slices.Clone(defaultFallbackTools)
	}
	metas := p.app.RT.Agent.Registry().ToolMetas()
	out := make([]domain.ToolOption, 0, len(metas))
	seen := map[string]bool{}
	for _, tm := range metas {
		name := strings.TrimSpace(tm.Name)
		if name == "" || seen[name] || name == "task" || name == "stop_subagent" ||
			name == "yield" || name == "todo_write" || tm.Category == "checklist" {
			continue
		}
		seen[name] = true
		out = append(out, domain.ToolOption{Name: name, Kind: tm.Kind})
	}
	if len(out) == 0 {
		return slices.Clone(defaultFallbackTools)
	}
	return out
}

func (p *Plugin) openAgentEditor(
	projectPath, projectName string,
	rec *domain.AgentRecord,
	copyMode bool,
	records []domain.AgentRecord,
	avatars map[string]display.Avatar,
	tools []domain.ToolOption,
) {
	st := p.settings
	st.scopeMenuOpen, st.modelMenuAgent, st.thinkingMenuAgent = false, "", ""
	st.modelPicker.Close()

	editing := rec != nil && !copyMode
	taken := make([]display.Avatar, 0, len(records))
	owners := make(map[string]string, len(records))
	for _, r := range records {
		if editing && r.Definition.Name == rec.Definition.Name {
			continue
		}
		av := avatarFor(avatars, r.Definition.Name)
		taken = append(taken, av)
		owners[display.FormatAvatar(av)] = r.Definition.Name
	}

	initFace := display.FreshAvatar(taken)
	if editing {
		initFace = avatarFor(avatars, rec.Definition.Name)
	}
	initScope := domain.AgentScopeUser
	if rec != nil {
		if rec.Scope == domain.AgentScopeProject && !copyMode {
			initScope = domain.AgentScopeProject
		}
	} else if projectPath != "" {
		initScope = domain.AgentScopeProject
	}

	initDraft := domain.AgentDraft{Tools: starterToolNames(tools), Avatar: display.FormatAvatar(initFace)}
	if rec != nil {
		def := rec.Definition
		name := def.Name
		if copyMode {
			name = def.Name + "-copy"
		}
		initDraft = domain.AgentDraft{
			Name: name, Description: def.Description, Prompt: def.Prompt,
			AllTools: def.AllTools, Tools: slices.Clone(def.Tools), Avatar: display.FormatAvatar(initFace),
		}
	}

	recID := "new"
	var recCopy *domain.AgentRecord
	if rec != nil {
		recID = rec.ID
		cp := *rec
		recCopy = &cp
	}
	draftKey := fmt.Sprintf("%s|%s|%v", projectPath, recID, copyMode)
	curDraft, curScope := cloneAgentDraft(initDraft), initScope
	if stashed, ok := st.drafts[draftKey]; ok {
		curDraft, curScope = cloneAgentDraft(stashed.draft), stashed.scope
	}

	st.editor = &agentEditorState{
		record: recCopy, copy: copyMode, project: projectPath, projectName: projectName,
		draftKey: draftKey, initialDraft: initDraft, initialScope: initScope,
		draft: curDraft, scope: curScope, focusName: !editing, owners: owners, taken: taken,
	}
}

type modelThinkingState struct {
	definedModel          *state.ComposerModel
	inheritedModel        *state.ComposerModel
	selectedModel         *state.ComposerModel
	effectiveModel        *state.ComposerModel
	invalidModel          bool
	thinkingLevels        []llm.ThinkingOption
	invalidThinking       bool
	fallbackThinkingLabel string
}

func resolveModelAndThinking(app *state.App, def domain.RoleSpec, ch domain.AgentChoice, m locales.Messages, sm settingsMsg) modelThinkingState {
	findModel := func(id string) *state.ComposerModel {
		if app == nil || strings.TrimSpace(id) == "" {
			return nil
		}
		if idx := app.ModelIndexByID(id); idx >= 0 {
			cp := app.Models[idx]
			return &cp
		}
		return nil
	}
	res := modelThinkingState{definedModel: findModel(def.Model), selectedModel: findModel(ch.Model)}
	res.inheritedModel = res.definedModel
	if res.inheritedModel == nil && app != nil {
		res.inheritedModel = findModel(app.Prefs.Model)
		if res.inheritedModel == nil {
			if active, ok := app.ActiveModel(); ok {
				cp := active
				res.inheritedModel = &cp
			}
		}
	}
	if ch.Model != "" {
		res.effectiveModel = res.selectedModel
		res.invalidModel = res.selectedModel == nil
	} else {
		res.effectiveModel = res.inheritedModel
	}
	if res.effectiveModel != nil && res.effectiveModel.SupportsThinking {
		if len(res.effectiveModel.ThinkingOptions) > 0 {
			res.thinkingLevels = res.effectiveModel.ThinkingOptions
		} else {
			res.thinkingLevels = synthesizeDefaultThinkingOptions()
		}
	}
	if ch.Thinking != "" && len(res.thinkingLevels) > 0 {
		res.invalidThinking = !slices.ContainsFunc(res.thinkingLevels, func(lv llm.ThinkingOption) bool {
			return string(lv.ID) == ch.Thinking
		})
	}
	res.fallbackThinkingLabel = sm.thinkingOff
	if len(res.thinkingLevels) > 0 {
		var pref llm.ThinkingEffort
		if app != nil {
			pref = app.Prefs.ResolvedThinkingEffort()
		}
		matched := res.thinkingLevels[0]
		if idx := slices.IndexFunc(res.thinkingLevels, func(lv llm.ThinkingOption) bool { return pref != "" && lv.ID == pref }); idx >= 0 {
			matched = res.thinkingLevels[idx]
		} else if idx := slices.IndexFunc(res.thinkingLevels, func(lv llm.ThinkingOption) bool { return lv.IsDefault }); idx >= 0 {
			matched = res.thinkingLevels[idx]
		}
		res.fallbackThinkingLabel = thinkingOptionLabel(matched, m, sm)
	}
	return res
}
