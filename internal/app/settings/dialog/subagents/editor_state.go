// editor_state.go 管理子智能体角色模态表单的信号状态、未保存草稿暂存及新建/编辑/删除异步提交。
package subagents

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/agent/delivery/subagent"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/mascot"
)

type stashedDraft struct {
	draft subagent.RoleDraft
	scope subagent.RoleSource
}

type editorState struct {
	role         *subagent.RoleSpec
	copy         bool
	focusName    bool
	project      string
	projectName  string
	draftKey     string
	initialDraft subagent.RoleDraft
	draft        subagent.RoleDraft
	initialScope subagent.RoleSource
	scope        subagent.RoleSource
	avatarBtn    ui.Element
	nameHandle   ui.Element
	descHandle   ui.Element
	scroll       *ui.ScrollState
	owners       map[string]string
	taken        []display.Avatar

	rev                 *ui.Signal[uint64]
	nameSig             *ui.Signal[string]
	descSig             *ui.Signal[string]
	promptSig           *ui.Signal[string]
	avatarSig           *ui.Signal[string]
	errSig              *ui.Signal[string]
	scopeSig            *ui.Signal[subagent.RoleSource]
	toolsSegSig         *ui.Signal[int]
	leavingSig          *ui.Signal[bool]
	advancedOpenSig     *ui.Signal[bool]
	avatarPickerOpenSig *ui.Signal[bool]
	scopeOpenSig        *ui.Signal[bool]
	savingSig           *ui.Signal[bool]
	previewStateSig     *ui.Signal[mascot.State]
}

func (ed *editorState) ensureScroll() *ui.ScrollState {
	if ed.scroll == nil {
		ed.scroll = ui.NewScrollState()
	}
	return ed.scroll
}

func (ed *editorState) bump() {
	if ed != nil && ed.rev != nil {
		ed.rev.Update(func(v uint64) uint64 { return v + 1 })
	}
}

func (ed *editorState) clearErrAndLeaving() {
	ed.errSig.Set("")
	ed.leavingSig.Set(false)
}

func (ed *editorState) setAvatar(av string) {
	ed.draft.Avatar = av
	ed.avatarSig.Set(av)
}

func (ed *editorState) setScope(sc subagent.RoleSource) {
	ed.scope = sc
	ed.scopeSig.Set(sc)
}

func (ed *editorState) isDirty() bool {
	if ed == nil {
		return false
	}
	a, b := ed.draft, ed.initialDraft
	return ed.scope != ed.initialScope ||
		a.Name != b.Name ||
		a.Description != b.Description ||
		a.Prompt != b.Prompt ||
		a.AllTools != b.AllTools ||
		a.ReadOnly != b.ReadOnly ||
		a.Avatar != b.Avatar ||
		!slices.Equal(a.Tools, b.Tools)
}

func (st *settingsViewState) saveRole(ed *editorState) {
	if ed == nil || ed.savingSig.Peek() || st.host.SaveRole == nil {
		return
	}
	name := strings.TrimSpace(ed.draft.Name)
	if name == "" {
		ed.errSig.Set(locales.SubagentsSettingsErrNameReq())
		return
	}
	if !subagent.IsValidRoleName(name) {
		ed.errSig.Set(locales.SubagentsSettingsErrBadName())
		return
	}
	prompt := strings.TrimSpace(ed.draft.Prompt)
	if prompt == "" {
		ed.errSig.Set(locales.SubagentsSettingsErrPromptReq())
		return
	}
	normName := subagent.NormalizeRoleName(name)
	draft := ed.draft.Clone()
	draft.Name, draft.Prompt = normName, prompt
	if subagent.IsBuiltinReadOnlyRole(normName) || draft.ReadOnly {
		draft.ReadOnly, draft.AllTools = true, false
		draft.Tools = subagent.SanitizeReadOnlyTools(normName, draft.Tools)
	}
	if ed.role != nil && !ed.copy {
		draft.Model = cmp.Or(draft.Model, ed.role.Model)
		draft.Thinking = cmp.Or(draft.Thinking, ed.role.Thinking)
		draft.OutputSchema = slices.Clone(ed.role.OutputSchema)
		draft.YieldMode = ed.role.YieldMode
		draft.DisallowedTools = slices.Clone(ed.role.DisallowedTools)
	}
	cwd := ""
	if ed.scope == subagent.RoleWorkspace {
		cwd = cmp.Or(ed.project, st.effectiveWorkspaceCWD())
	}
	ed.savingSig.Set(true)
	ed.errSig.Set("")
	var next RolesSnapshot
	st.runAsync(func() error {
		var err error
		next, err = st.host.SaveRole(st.baseCtx(), SaveRoleRequest{Draft: draft, Scope: ed.scope, CWD: cwd})
		return err
	}, func(err error) {
		ed.savingSig.Set(false)
		if err != nil {
			ed.errSig.Set(cmp.Or(strings.TrimSpace(err.Error()), locales.SubagentsSettingsErrSaveFailed()))
			return
		}
		delete(st.drafts, ed.draftKey)
		st.editor = nil
		st.errText = ""
		st.notice = locales.SubagentsSettingsSavedNext()
		st.highlightName = normName
		st.applySnapshot(next)
		st.bumpOverlay()
		st.bumpData()
		if st.host.OnMutated != nil {
			st.host.OnMutated()
		}
	})
}

func (st *settingsViewState) deleteRole(name string, scope subagent.RoleSource, cwd string, fromEditor bool) {
	if st.host.DeleteRole == nil {
		return
	}
	var next RolesSnapshot
	st.runAsync(func() error {
		var err error
		next, err = st.host.DeleteRole(st.baseCtx(), DeleteRoleRequest{Name: name, Scope: scope, CWD: cwd})
		return err
	}, func(err error) {
		if err != nil {
			st.errText = cmp.Or(strings.TrimSpace(err.Error()), locales.SubagentsSettingsErrDeleteFailed())
			st.bumpData()
			return
		}
		if fromEditor && st.editor != nil {
			delete(st.drafts, st.editor.draftKey)
			st.editor = nil
			st.bumpOverlay()
		}
		st.errText = ""
		st.applySnapshot(next)
		st.bumpData()
		if st.host.OnMutated != nil {
			st.host.OnMutated()
		}
	})
}

func (st *settingsViewState) stashEditorDraft() {
	if ed := st.editor; ed != nil {
		if ed.isDirty() {
			st.drafts[ed.draftKey] = stashedDraft{draft: ed.draft.Clone(), scope: ed.scope}
		} else {
			delete(st.drafts, ed.draftKey)
		}
	}
}

func (st *settingsViewState) openEditor(role *subagent.RoleSpec, copyMode bool, avatars map[string]display.Avatar) {
	st.closeAllMenus()
	editing := role != nil && !copyMode
	taken := make([]display.Avatar, 0, len(st.roles))
	owners := make(map[string]string, len(st.roles))
	for _, r := range st.roles {
		if editing && r.Name == role.Name {
			continue
		}
		av := avatarFor(avatars, r.Name)
		taken = append(taken, av)
		owners[display.FormatAvatar(av)] = r.Name
	}
	initFace := display.FreshMascotAvatar(taken)
	if editing {
		initFace = avatarFor(avatars, role.Name)
	}
	projPath, projName := st.resolveEditorProject()
	initScope := subagent.RoleUser
	if role != nil && role.Source == subagent.RoleWorkspace && !copyMode {
		initScope = subagent.RoleWorkspace
	} else if role == nil && st.scopeMode == subagent.RoleWorkspace && projPath != "" {
		initScope = subagent.RoleWorkspace
	}

	initDraft := subagent.RoleDraft{
		Tools:  starterTools(st.availableTools()),
		Avatar: display.FormatAvatar(initFace),
	}
	if role != nil {
		name := role.Name
		if copyMode {
			name += "-copy"
		}
		ro := role.ReadOnly || subagent.IsBuiltinReadOnlyRole(role.Name)
		initDraft = role.RoleDraft.Clone()
		initDraft.Name = name
		initDraft.AllTools = role.AllTools && !ro
		initDraft.ReadOnly = ro
		initDraft.Avatar = display.FormatAvatar(initFace)
	}
	recID := "new"
	var roleCopy *subagent.RoleSpec
	if role != nil {
		recID = string(role.Source) + ":" + role.Name
		cp := role.Clone()
		roleCopy = &cp
	}
	draftKey := fmt.Sprintf("%s|%s|%v", projPath, recID, copyMode)
	curDraft, curScope := initDraft.Clone(), initScope
	if stashed, ok := st.drafts[draftKey]; ok {
		curDraft, curScope = stashed.draft.Clone(), stashed.scope
	}
	segIdx := 1
	if curDraft.AllTools && !curDraft.ReadOnly {
		segIdx = 0
	}
	st.editor = &editorState{
		role: roleCopy, copy: copyMode, focusName: !editing, project: projPath, projectName: projName,
		draftKey: draftKey, initialDraft: initDraft, initialScope: initScope,
		draft: curDraft, scope: curScope, owners: owners, taken: taken,
		scroll: ui.NewScrollState(), rev: ui.NewSignal[uint64](0),
		nameSig: ui.NewSignal(curDraft.Name), descSig: ui.NewSignal(curDraft.Description),
		promptSig: ui.NewSignal(curDraft.Prompt), avatarSig: ui.NewSignal(curDraft.Avatar),
		scopeSig: ui.NewSignal(curScope), toolsSegSig: ui.NewSignal(segIdx),
		errSig: ui.NewSignal(""), leavingSig: ui.NewSignal(false), savingSig: ui.NewSignal(false),
		previewStateSig: ui.NewSignal(mascot.StateIdle),
		advancedOpenSig: ui.NewSignal(false), avatarPickerOpenSig: ui.NewSignal(false),
		scopeOpenSig: ui.NewSignal(false),
	}
	st.bumpOverlay()
}

func (st *settingsViewState) resolveEditorProject() (path, name string) {
	if ap := st.activeProject(); ap != nil {
		return ap.Path, ap.Name
	}
	if st.activeCWD == "" {
		return "", ""
	}
	for i := range st.projects {
		if st.projects[i].Path == st.activeCWD {
			return st.activeCWD, st.projects[i].Name
		}
	}
	return st.activeCWD, pathBaseName(st.activeCWD)
}
