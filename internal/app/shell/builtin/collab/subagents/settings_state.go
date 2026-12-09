// settings_state.go 管理子智能体设置页状态、编辑器草稿留存、项目去重、工具目录与模型/思考档位解析。
package subagents

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/collab/subagents"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/mascot"
)

type projectChoice struct{ Path, Name string }

type stashedAgentDraft struct {
	draft domain.AgentDraft
	scope domain.AgentScope
}

type agentEditorState struct {
	record                                                         *domain.AgentRecord
	copy, leaving, advancedOpen                                    bool
	avatarPickerOpen, scopeOpen, focusName                         bool
	project, projectName, draftKey, errText                        string
	initialDraft, draft                                            domain.AgentDraft
	initialScope, scope                                            domain.AgentScope
	avatarBtn, scopeBtn                                            ui.Element
	nameHandle, descHandle                                         ui.Element
	scroll                                                         *ui.ScrollState
	owners                                                         map[string]string
	taken                                                          []display.Avatar
	rev                                                            *ui.Signal[uint64]
	nameSig, descSig, promptSig                                    *ui.Signal[string]
	avatarSig, errSig                                              *ui.Signal[string]
	scopeSig                                                       *ui.Signal[domain.AgentScope]
	toolsSegSig                                                    *ui.Signal[int]
	leavingSig, advancedOpenSig, avatarPickerOpenSig, scopeOpenSig *ui.Signal[bool]
	previewStateSig                                                *ui.Signal[mascot.State]
}

func (ed *agentEditorState) ensureScroll() *ui.ScrollState {
	if ed.scroll == nil {
		ed.scroll = ui.NewScrollState()
	}
	return ed.scroll
}
func (ed *agentEditorState) bump() {
	if ed != nil && ed.rev != nil {
		ed.rev.Update(func(v uint64) uint64 { return v + 1 })
	}
}
func (ed *agentEditorState) setErr(text string) {
	ed.errText = text
	ed.errSig.Set(text)
}

func (ed *agentEditorState) setLeaving(on bool) {
	ed.leaving = on
	ed.leavingSig.Set(on)
}

func (ed *agentEditorState) clearErrAndLeaving() {
	ed.setErr("")
	ed.setLeaving(false)
}

func (ed *agentEditorState) setAvatar(av string) {
	ed.draft.Avatar = av
	ed.avatarSig.Set(av)
}

func (ed *agentEditorState) setScope(sc domain.AgentScope) {
	ed.scope = sc
	ed.scopeSig.Set(sc)
}

func (ed *agentEditorState) setAvatarPickerOpen(on bool) {
	ed.avatarPickerOpen = on
	ed.avatarPickerOpenSig.Set(on)
}

func (ed *agentEditorState) setScopeOpen(on bool) {
	ed.scopeOpen = on
	ed.scopeOpenSig.Set(on)
}

func (ed *agentEditorState) setAdvancedOpen(on bool) {
	ed.advancedOpen = on
	ed.advancedOpenSig.Set(on)
}

type settingsUIState struct {
	projectPath, query, notice, errText, highlightName string
	modelMenuAgent, thinkingMenuAgent                  string
	scopeMenuOpen, deleteFromEditor                    bool
	querySig, activeMenuSig                            *ui.Signal[string]
	scopeBtn, searchHandle                             ui.Element
	modelPicker                                        modelpicker.State
	modelAnchors, thinkingAnchors                      map[string]*ui.Element
	editor                                             *agentEditorState
	deleteTarget                                       *domain.AgentRecord
	drafts                                             map[string]stashedAgentDraft
}

func newSettingsUIState() *settingsUIState {
	return &settingsUIState{
		querySig: ui.NewSignal(""), activeMenuSig: ui.NewSignal(""),
		modelAnchors: map[string]*ui.Element{}, thinkingAnchors: map[string]*ui.Element{},
		drafts: map[string]stashedAgentDraft{},
	}
}

func (st *settingsUIState) ensureQuerySig() *ui.Signal[string] {
	if st.querySig == nil {
		st.querySig = ui.NewSignal(st.query)
	}
	return st.querySig
}

func (st *settingsUIState) ensureMenuSig() *ui.Signal[string] {
	if st.activeMenuSig == nil {
		st.activeMenuSig = ui.NewSignal("")
	}
	return st.activeMenuSig
}

func (st *settingsUIState) syncMenus() {
	val := ""
	switch {
	case st.scopeMenuOpen:
		val = "scope"
	case st.modelMenuAgent != "":
		val = "model:" + st.modelMenuAgent
	case st.thinkingMenuAgent != "":
		val = "think:" + st.thinkingMenuAgent
	}
	st.ensureMenuSig().Set(val)
}

func (st *settingsUIState) setQuery(q string) {
	st.query = q
	st.ensureQuerySig().Set(q)
}

// closeAllMenus 统一关闭作用域、模型与思考档位下拉菜单并同步菜单信号。
func (st *settingsUIState) closeAllMenus() {
	st.scopeMenuOpen = false
	st.modelMenuAgent = ""
	st.thinkingMenuAgent = ""
	st.modelPicker.Close()
	st.syncMenus()
}

func (st *settingsUIState) clearDeleteTarget() {
	st.deleteTarget = nil
	st.deleteFromEditor = false
}

func (st *settingsUIState) anchorFor(m map[string]*ui.Element, name string) *ui.Element {
	el := m[name]
	if el == nil {
		el = &ui.Element{}
		m[name] = el
	}
	return el
}

func (st *settingsUIState) modelAnchor(name string) *ui.Element {
	return st.anchorFor(st.modelAnchors, name)
}
func (st *settingsUIState) thinkingAnchor(name string) *ui.Element {
	return st.anchorFor(st.thinkingAnchors, name)
}

func (st *settingsUIState) stashEditorDraft() {
	if ed := st.editor; ed != nil {
		if ed.isDirty() {
			st.drafts[ed.draftKey] = stashedAgentDraft{draft: cloneAgentDraft(ed.draft), scope: ed.scope}
		} else {
			delete(st.drafts, ed.draftKey)
		}
	}
}

func (st *settingsUIState) clearEditorDraft(key string) { delete(st.drafts, key) }

func (ed *agentEditorState) isDirty() bool {
	if ed == nil {
		return false
	}
	a, b := ed.draft, ed.initialDraft
	return ed.scope != ed.initialScope || a.Name != b.Name || a.Description != b.Description ||
		a.Prompt != b.Prompt || a.AllTools != b.AllTools || a.Avatar != b.Avatar || !slices.Equal(a.Tools, b.Tools)
}

func cloneAgentDraft(d domain.AgentDraft) domain.AgentDraft {
	d.Tools = slices.Clone(d.Tools)
	return d
}

// HasSettingsOverlay 报告设置页当前是否存在打开中的下拉菜单、编辑模态窗或删除确认框。
func (p *Plugin) HasSettingsOverlay() bool {
	if p == nil || p.settings == nil {
		return false
	}
	st := p.settings
	return st.scopeMenuOpen || st.modelMenuAgent != "" || st.thinkingMenuAgent != "" || st.editor != nil || st.deleteTarget != nil
}

func (p *Plugin) resetSettingsOverlaysQuiet() {
	if p == nil || p.settings == nil {
		return
	}
	st := p.settings
	st.stashEditorDraft()
	st.editor = nil
	st.closeAllMenus()
	st.clearDeleteTarget()
}

// ResetSettingsOverlays 关闭设置页全部暂态浮层；若编辑器存在未保存改动则暂存至本次应用退出前。
func (p *Plugin) ResetSettingsOverlays() {
	p.resetSettingsOverlaysQuiet()
	p.bumpUI(kit.DomainSettings, kit.DomainOverlays)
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
	{Name: "read", Kind: prompt.ToolKindView}, {Name: "ls", Kind: prompt.ToolKindList},
	{Name: "glob", Kind: prompt.ToolKindFind}, {Name: "grep", Kind: prompt.ToolKindSearch},
	{Name: "write", Kind: prompt.ToolKindCreate}, {Name: "edit", Kind: prompt.ToolKindModify},
	{Name: "bash", Kind: prompt.ToolKindCommand}, {Name: "bash_output", Kind: prompt.ToolKindJob},
}

func (p *Plugin) availableToolOptions() []domain.ToolOption {
	if p == nil || p.app == nil || p.app.RT.Agent == nil || p.app.RT.Agent.Registry() == nil {
		return slices.Clone(defaultFallbackTools)
	}
	metas := p.app.RT.Agent.Registry().ToolMetas()
	out, seen := make([]domain.ToolOption, 0, len(metas)), map[string]bool{}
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
	projectPath, projectName string, rec *domain.AgentRecord, copyMode bool,
	records []domain.AgentRecord, avatars map[string]display.Avatar, tools []domain.ToolOption,
) {
	st := p.settings
	st.closeAllMenus()

	editing := rec != nil && !copyMode
	taken, owners := make([]display.Avatar, 0, len(records)), make(map[string]string, len(records))
	for _, r := range records {
		if editing && r.Definition.Name == rec.Definition.Name {
			continue
		}
		av := avatarFor(avatars, r.Definition.Name)
		taken, owners[display.FormatAvatar(av)] = append(taken, av), r.Definition.Name
	}
	initFace := display.FreshMascotAvatar(taken)
	if editing {
		initFace = avatarFor(avatars, rec.Definition.Name)
	}
	initScope := domain.AgentScopeUser
	if rec != nil && rec.Scope == domain.AgentScopeProject && !copyMode {
		initScope = domain.AgentScopeProject
	} else if rec == nil && projectPath != "" {
		initScope = domain.AgentScopeProject
	}

	initDraft := domain.AgentDraft{Tools: starterToolNames(tools), Avatar: display.FormatAvatar(initFace)}
	if rec != nil {
		def, name := rec.Definition, rec.Definition.Name
		if copyMode {
			name += "-copy"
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
	segIdx := 1
	if curDraft.AllTools {
		segIdx = 0
	}
	st.editor = &agentEditorState{
		record: recCopy, copy: copyMode, project: projectPath, projectName: projectName,
		draftKey: draftKey, initialDraft: initDraft, initialScope: initScope,
		draft: curDraft, scope: curScope, focusName: !editing, owners: owners, taken: taken,
		scroll: ui.NewScrollState(), rev: ui.NewSignal[uint64](0),
		nameSig: ui.NewSignal(curDraft.Name), descSig: ui.NewSignal(curDraft.Description),
		promptSig: ui.NewSignal(curDraft.Prompt), avatarSig: ui.NewSignal(curDraft.Avatar),
		scopeSig: ui.NewSignal(curScope), toolsSegSig: ui.NewSignal(segIdx),
		errSig: ui.NewSignal(""), leavingSig: ui.NewSignal(false), previewStateSig: ui.NewSignal(mascot.StateIdle),
		advancedOpenSig: ui.NewSignal(false), avatarPickerOpenSig: ui.NewSignal(false), scopeOpenSig: ui.NewSignal(false),
	}
}

type modelThinkingState struct {
	definedModel, inheritedModel, selectedModel, effectiveModel *state.ComposerModel
	invalidModel, invalidThinking                               bool
	thinkingLevels                                              []llm.ThinkingOption
	fallbackThinkingLabel                                       string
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
	res := modelThinkingState{definedModel: findModel(def.Model), selectedModel: findModel(ch.Model), inheritedModel: findModel(def.Model)}
	if res.inheritedModel == nil && strings.TrimSpace(def.Model) == "" && app != nil {
		if res.inheritedModel = findModel(app.Prefs.Model); res.inheritedModel == nil {
			if active, ok := app.ActiveModel(); ok {
				res.inheritedModel = &active
			}
		}
	}
	if ch.Model != "" {
		res.effectiveModel, res.invalidModel = res.selectedModel, res.selectedModel == nil
	} else if strings.TrimSpace(def.Model) != "" {
		res.effectiveModel, res.invalidModel = res.definedModel, res.definedModel == nil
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
		res.invalidThinking = !slices.ContainsFunc(res.thinkingLevels, func(lv llm.ThinkingOption) bool { return string(lv.ID) == ch.Thinking })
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
