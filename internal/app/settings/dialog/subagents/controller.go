// controller.go 管理子智能体原生设置页的运行态视图控制器、宿主目录同步、作用域过滤与搜索、
// 复用 kit/modelpicker 的模型与思考深度解析、菜单互斥及异步列表/启停/模型覆写调度。
package subagents

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/core/agent/delivery/subagent"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
)

type listSnap struct {
	roles       []subagent.RoleSpec
	installed   []subagent.RoleSpec
	builtins    []subagent.RoleSpec
	byName      map[string]subagent.RoleSpec
	avatars     map[string]display.Avatar
	scopeMode   subagent.RoleSource
	activeProj  *ProjectOption
	errText     string
	notice      string
	highlight   string
	loading     bool
	emptySearch bool
	showInst    bool
	showBts     bool
}

type rowCtrlSnap struct {
	selectedModel  string
	followDefLabel string
	followDefHint  string
	thinkID        string
	thinkOpts      []modelpicker.ThinkingOption
	invalid        bool
	disabled       bool
	customized     bool
	source         subagent.RoleSource
}

type settingsViewState struct {
	owner *State
	host  Host
	ctx   *ui.Context

	alive   bool
	listGen uint64
	loading bool

	roles           []subagent.RoleSpec
	disabled        map[string]bool
	choices         map[string]subagent.RoleChoice
	projects        []ProjectOption
	models          []kit.ModelPickerOption
	defaultModel    string
	defaultThinking string
	tools           []ToolOption

	scopeMode        subagent.RoleSource
	projectPath      string
	activeCWD        string
	query            string
	notice           string
	errText          string
	highlightName    string
	modelPickerOpen  bool
	lastChildOverlay bool
	deleteFromEditor bool

	revSig       *ui.Signal[uint64]
	overlaySig   *ui.Signal[uint64]
	querySig     *ui.Signal[string]
	openMenuSig  *ui.Signal[bool]
	pickerScope  *modelpicker.Scope
	searchHandle ui.Element
	editor       *editorState
	deleteTarget *subagent.RoleSpec
	drafts       map[string]stashedDraft
}

func newSettingsViewState(owner *State, host Host, c *ui.Context) *settingsViewState {
	st := &settingsViewState{
		owner:       owner,
		host:        host,
		ctx:         c,
		alive:       true,
		disabled:    map[string]bool{},
		choices:     map[string]subagent.RoleChoice{},
		tools:       slices.Clone(defaultTools),
		scopeMode:   subagent.RoleUser,
		revSig:      ui.NewSignal[uint64](0),
		overlaySig:  ui.NewSignal[uint64](0),
		querySig:    ui.NewSignal(""),
		pickerScope: modelpicker.MountScope(),
		drafts:      map[string]stashedDraft{},
	}
	st.syncCatalog()
	return st
}

func (st *settingsViewState) cleanup() {
	st.alive = false
	st.openMenuSig = nil
	st.modelPickerOpen = false
	if st.pickerScope != nil {
		st.pickerScope.CloseAll()
	}
	if st.owner != nil && st.owner.active == st {
		st.owner.active = nil
	}
	st.syncChildOverlay()
}

func (st *settingsViewState) hasChildOverlay() bool {
	return st.editor != nil ||
		st.deleteTarget != nil ||
		(st.openMenuSig != nil && st.openMenuSig.Peek()) ||
		st.modelPickerOpen
}

func (st *settingsViewState) syncChildOverlay() {
	open := st.alive && st.hasChildOverlay()
	if open == st.lastChildOverlay {
		return
	}
	st.lastChildOverlay = open
	if st.owner != nil {
		st.owner.bumpOverlay()
	}
	if st.host.OnChildOverlayChange != nil {
		st.host.OnChildOverlayChange(open)
	}
}

func (st *settingsViewState) bumpData() {
	if st.alive && st.revSig != nil {
		st.revSig.Update(func(v uint64) uint64 { return v + 1 })
	}
}

func (st *settingsViewState) bumpOverlay() {
	st.syncChildOverlay()
	if st.alive && st.overlaySig != nil {
		st.overlaySig.Update(func(v uint64) uint64 { return v + 1 })
	}
}

func (st *settingsViewState) closeAllMenus() {
	if st.pickerScope != nil {
		st.pickerScope.CloseAll()
	}
	st.modelPickerOpen = false
	if st.openMenuSig != nil {
		sig := st.openMenuSig
		st.openMenuSig = nil
		if sig.Peek() {
			sig.Set(false)
		}
	}
	st.syncChildOverlay()
}

func (st *settingsViewState) closeTransientOverlays() {
	st.stashEditorDraft()
	st.editor = nil
	st.deleteTarget = nil
	st.deleteFromEditor = false
	st.closeAllMenus()
	st.bumpOverlay()
}

func (st *settingsViewState) trackMenuOpen(openSig *ui.Signal[bool]) {
	first := true
	ui.Watch(openSig.Get, func(open, _ bool) {
		if first {
			first = false
			return
		}
		if open {
			if st.pickerScope != nil {
				st.pickerScope.CloseAll()
			}
			prev := st.openMenuSig
			st.openMenuSig = openSig
			if prev != nil && prev != openSig && prev.Peek() {
				prev.Set(false)
			}
			st.syncChildOverlay()
			return
		}
		if st.openMenuSig == openSig {
			st.openMenuSig = nil
			st.syncChildOverlay()
		}
	})
	ui.OnCleanup(func() {
		if st.openMenuSig == openSig {
			st.openMenuSig = nil
			st.syncChildOverlay()
		}
	})
}

func (st *settingsViewState) baseCtx() context.Context {
	if st.host.BaseCtx != nil {
		if ctx := st.host.BaseCtx(); ctx != nil {
			return ctx
		}
	}
	return context.Background()
}

func (st *settingsViewState) runAsync(work func() error, onDone func(error)) {
	if st.host.RunAsync != nil {
		st.host.RunAsync(work, func(err error) {
			if st.alive && onDone != nil {
				onDone(err)
			}
		})
		return
	}
	err := work()
	if st.alive && onDone != nil {
		onDone(err)
	}
}

func (st *settingsViewState) syncCatalog() {
	if st.host.ReadCatalog == nil {
		return
	}
	cat := st.host.ReadCatalog()
	if cwd := strings.TrimSpace(cat.ActiveCWD); cwd != "" {
		st.activeCWD = cwd
	}
	rawProjects := make([]ProjectOption, 0, len(cat.Projects)+1)
	seenActive := false
	for _, pr := range cat.Projects {
		p := strings.TrimSpace(pr.Path)
		if p == "" {
			continue
		}
		if st.activeCWD != "" && p == st.activeCWD {
			seenActive = true
		}
		rawProjects = append(rawProjects, ProjectOption{ID: strings.TrimSpace(pr.ID), Name: strings.TrimSpace(pr.Name), Path: p})
	}
	if st.activeCWD != "" && !seenActive {
		rawProjects = append(rawProjects, ProjectOption{Name: pathBaseName(st.activeCWD), Path: st.activeCWD})
	}
	if len(rawProjects) > 0 {
		st.projects = dedupeProjects(rawProjects)
	}
	if len(cat.Models) > 0 {
		st.models = slices.Clone(cat.Models)
	}
	if dm := strings.TrimSpace(cat.DefaultModel); dm != "" {
		st.defaultModel = dm
	}
	if dt := strings.TrimSpace(cat.DefaultThinking); dt != "" {
		st.defaultThinking = dt
	}
	if len(cat.Tools) > 0 {
		st.tools = slices.Clone(cat.Tools)
	}
}

func (st *settingsViewState) effectiveWorkspaceCWD() string {
	if p := strings.TrimSpace(st.projectPath); p != "" {
		return p
	}
	if cwd := strings.TrimSpace(st.activeCWD); cwd != "" {
		return cwd
	}
	if len(st.projects) > 0 {
		return strings.TrimSpace(st.projects[0].Path)
	}
	return ""
}

func (st *settingsViewState) activeProject() *ProjectOption {
	if st.scopeMode != subagent.RoleWorkspace {
		return nil
	}
	target := cmp.Or(strings.TrimSpace(st.projectPath), strings.TrimSpace(st.activeCWD))
	if target == "" {
		return nil
	}
	for i := range st.projects {
		if st.projects[i].Path == target {
			return &st.projects[i]
		}
	}
	return &ProjectOption{Name: pathBaseName(target), Path: target}
}

func (st *settingsViewState) availableTools() []ToolOption {
	if len(st.tools) > 0 {
		return st.tools
	}
	return defaultTools
}

func (st *settingsViewState) applySnapshot(snap RolesSnapshot) {
	st.roles = make([]subagent.RoleSpec, len(snap.Roles))
	for i, r := range snap.Roles {
		st.roles[i] = r.Clone()
	}
	st.choices = make(map[string]subagent.RoleChoice, len(snap.Choices))
	for k, v := range snap.Choices {
		st.choices[k] = v
	}
	st.disabled = make(map[string]bool, len(snap.Disabled))
	for k, v := range snap.Disabled {
		if v {
			st.disabled[k] = true
		}
	}
}

func (st *settingsViewState) fetchRoles(showLoading bool) {
	if st.host.LoadRoles == nil {
		return
	}
	st.syncCatalog()
	st.listGen++
	gen := st.listGen
	if showLoading && len(st.roles) == 0 {
		st.loading = true
		st.bumpData()
	}
	cwd := ""
	if st.scopeMode == subagent.RoleWorkspace {
		cwd = st.effectiveWorkspaceCWD()
	}
	var loaded RolesSnapshot
	st.runAsync(func() error {
		var err error
		loaded, err = st.host.LoadRoles(st.baseCtx(), cwd)
		return err
	}, func(err error) {
		if gen != st.listGen {
			return
		}
		st.loading = false
		if err != nil {
			st.errText = cmp.Or(strings.TrimSpace(err.Error()), locales.SubagentsSettingsErrLoadFailed())
		} else {
			st.errText = ""
			st.applySnapshot(loaded)
		}
		st.bumpData()
	})
}

func (st *settingsViewState) setChoice(agent, model, thinking string) {
	if st.host.SetChoice == nil {
		return
	}
	var next RolesSnapshot
	st.runAsync(func() error {
		var err error
		next, err = st.host.SetChoice(st.baseCtx(), agent, model, thinking)
		return err
	}, func(err error) {
		if err != nil {
			st.errText = cmp.Or(strings.TrimSpace(err.Error()), locales.SubagentsSettingsErrSaveFailed())
			st.bumpData()
			return
		}
		st.errText = ""
		st.notice = locales.SubagentsSettingsSavedNext()
		st.applySnapshot(next)
		st.bumpData()
		if st.host.OnMutated != nil {
			st.host.OnMutated()
		}
	})
}

func (st *settingsViewState) setDisabled(agent string, disabled bool) {
	if st.host.SetDisabled == nil {
		return
	}
	var next RolesSnapshot
	st.runAsync(func() error {
		var err error
		next, err = st.host.SetDisabled(st.baseCtx(), agent, disabled)
		return err
	}, func(err error) {
		if err != nil {
			st.errText = cmp.Or(strings.TrimSpace(err.Error()), locales.SubagentsSettingsErrSaveFailed())
			st.bumpData()
			return
		}
		st.errText = ""
		st.applySnapshot(next)
		st.bumpData()
		if st.host.OnMutated != nil {
			st.host.OnMutated()
		}
	})
}

func (st *settingsViewState) computeListSnap(query string) listSnap {
	needle := strings.ToLower(strings.TrimSpace(query))
	m := locales.In(i18n.Locale())
	byName := make(map[string]subagent.RoleSpec, len(st.roles))
	var installed, builtins []subagent.RoleSpec
	for _, r := range st.roles {
		byName[r.Name] = r
		if !matchesQuery(r, needle, m) {
			continue
		}
		if r.Source == subagent.RoleBuiltin {
			builtins = append(builtins, r)
		} else if st.scopeMode == subagent.RoleWorkspace {
			if r.Source == subagent.RoleWorkspace {
				installed = append(installed, r)
			}
		} else if st.scopeMode == subagent.RoleUser {
			if r.Source == subagent.RoleUser {
				installed = append(installed, r)
			}
		}
	}
	showInst := st.scopeMode != subagent.RoleBuiltin && (needle == "" || len(installed) > 0)
	showBts := st.scopeMode == subagent.RoleBuiltin && (needle == "" || len(builtins) > 0)
	if st.scopeMode == subagent.RoleUser && len(builtins) > 0 {
		showBts = true
	}
	return listSnap{
		roles: st.roles, installed: installed, builtins: builtins, byName: byName,
		avatars: avatarMapFromRoles(st.roles), scopeMode: st.scopeMode, activeProj: st.activeProject(),
		errText: st.errText, notice: st.notice, highlight: st.highlightName, loading: st.loading,
		emptySearch: needle != "" && len(installed) == 0 && len(builtins) == 0,
		showInst:    showInst, showBts: showBts,
	}
}

func (st *settingsViewState) computeRowCtrlSnap(rec subagent.RoleSpec) rowCtrlSnap {
	ch := st.choices[rec.Name]
	loc := i18n.Locale()
	defID := strings.TrimSpace(rec.Model)
	explicitID := strings.TrimSpace(ch.Model)
	targetID := cmp.Or(explicitID, defID)

	fallbacks := []string{}
	if defID != "" {
		fallbacks = append(fallbacks, defID)
	}
	if st.defaultModel != "" {
		fallbacks = append(fallbacks, st.defaultModel)
	}
	if len(st.models) > 0 {
		fallbacks = append(fallbacks, st.models[0].ID)
	}

	info := modelpicker.ResolveModelThinking(modelpicker.ThinkingResolveRequest{
		Models:           st.models,
		ModelID:          targetID,
		FallbackModelIDs: fallbacks,
		FallbackEfforts:  []string{rec.Thinking, st.defaultThinking},
		Locale:           loc,
	})
	invalidModel := targetID != "" && len(st.models) > 0 && !info.ModelFound
	if !invalidModel && targetID != "" && len(st.models) == 0 && strings.Contains(targetID, "/") && st.host.EngineMeta != nil {
		if prov, _, ok := strings.Cut(targetID, "/"); ok {
			if _, _, registered := st.host.EngineMeta(strings.TrimSpace(prov)); !registered {
				invalidModel = true
			}
		}
	}
	_, invalidThink := modelpicker.ClampThinkingEffort(ch.Thinking, info)

	followLabel := locales.SettingsSideChatModelFollow()
	if defID != "" {
		followLabel = locales.SubagentsSettingsFollowDef()
	}
	followHint := cmp.Or(info.DefaultModelName, defID)
	var thinkOpts []modelpicker.ThinkingOption
	if !invalidModel && info.SupportsThinking && len(info.Options) > 1 {
		thinkOpts = info.Options
	}
	effID := ""
	if len(thinkOpts) > 0 {
		effID = modelpicker.EffectiveThinkingSelection(ch.Thinking, info)
	}
	return rowCtrlSnap{
		selectedModel:  explicitID,
		followDefLabel: followLabel,
		followDefHint:  followHint,
		thinkID:        effID,
		thinkOpts:      thinkOpts,
		invalid:        invalidModel || invalidThink,
		disabled:       st.disabled[rec.Name],
		customized:     rec.Customized || (rec.Source != subagent.RoleBuiltin && subagent.IsBuiltinRole(rec.Name)),
		source:         rec.Source,
	}
}

func matchesQuery(def subagent.RoleSpec, needle string, m locales.Messages) bool {
	if needle == "" {
		return true
	}
	if strings.Contains(strings.ToLower(def.Name), needle) ||
		strings.Contains(strings.ToLower(def.LocalizedLabelIn(m)), needle) ||
		strings.Contains(strings.ToLower(def.LocalizedDescriptionIn(m)), needle) ||
		strings.Contains(strings.ToLower(string(def.Source)), needle) {
		return true
	}
	if !def.AllTools {
		return slices.ContainsFunc(def.Tools, func(t string) bool {
			return strings.Contains(strings.ToLower(t), needle)
		})
	}
	return false
}
