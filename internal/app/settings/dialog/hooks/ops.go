// ops.go 实现钩子设置页的磁盘加载、9 事件分组投影、参数解析与保存（项目作用域自动信任）、信任审核与删除。
package hooks

import (
	"errors"
	"plume/internal/infra/locales"
	"strconv"
	"strings"

	corehooks "plume/internal/core/agent/runtime/hooks"
)

func selectedProject(st *State, projects []ProjectChoice) *ProjectChoice {
	if st == nil || len(projects) == 0 {
		return nil
	}
	if st.SelectedProjectID != "" {
		for i := range projects {
			if projects[i].ID == st.SelectedProjectID {
				return &projects[i]
			}
		}
	}
	return &projects[0]
}

func scopeCacheKey(scope Scope, proj *ProjectChoice, store *corehooks.Store) string {
	var storePath string
	if store != nil {
		storePath = store.UserHooksPath()
	}
	if scope == ScopeProject && proj != nil {
		return "proj|" + storePath + "|" + proj.ID + "|" + proj.RootPath
	}
	return "global|" + storePath
}

func reloadFields(st *State, host Host) {
	if st == nil {
		return
	}
	proj := selectedProject(st, host.Projects)
	if st.Scope == ScopeProject && proj == nil {
		st.Scope = ScopeGlobal
	}
	st.LoadError = ""
	st.LoadedKey = scopeCacheKey(st.Scope, proj, host.Store)

	if st.Scope == ScopeGlobal {
		st.ProjectSet = corehooks.HookSet{Events: map[corehooks.Event][]corehooks.MatcherGroup{}}
		st.Inspection = corehooks.WorkspaceInspection{}
		if host.Store == nil {
			st.UserSet = corehooks.HookSet{Events: map[corehooks.Event][]corehooks.MatcherGroup{}}
			return
		}
		set, err := host.Store.LoadUserHooks()
		if err != nil {
			st.LoadError = err.Error()
			st.UserSet = corehooks.HookSet{Events: map[corehooks.Event][]corehooks.MatcherGroup{}}
			return
		}
		st.UserSet = set
		return
	}

	ws := proj.RootPath
	set, _, err := corehooks.LoadProjectHooks(ws)
	if err != nil {
		st.LoadError = err.Error()
		st.ProjectSet = corehooks.HookSet{Events: map[corehooks.Event][]corehooks.MatcherGroup{}}
		st.Inspection = corehooks.WorkspaceInspection{WorkspaceDir: ws, LoadError: err.Error()}
		return
	}
	st.ProjectSet = set
	if host.Store != nil {
		st.Inspection = host.Store.InspectWorkspace(ws)
		if st.Inspection.LoadError != "" {
			st.LoadError = st.Inspection.LoadError
		}
	} else {
		st.Inspection = corehooks.WorkspaceInspection{WorkspaceDir: ws}
	}
}

// Reload 从磁盘刷新当前作用域的钩子配置与项目信任审核快照，并通知界面刷新。
func Reload(st *State, host Host) {
	if st == nil {
		return
	}
	reloadFields(st, host)
	st.notifyPage()
}

func loadInitial(st *State, host Host) {
	proj := selectedProject(st, host.Projects)
	if st.Scope == ScopeProject && proj == nil {
		st.Scope = ScopeGlobal
	}
	key := scopeCacheKey(st.Scope, proj, host.Store)
	if st.LoadedKey != key {
		reloadFields(st, host)
	}
}

// entriesByEvent 将当前作用域的 HookSet 投影为按 9 大事件分组的定位条目，并附着项目信任状态。
func entriesByEvent(st *State) map[corehooks.Event][]HookEntry {
	out := make(map[corehooks.Event][]HookEntry, len(corehooks.AllEvents))
	set := st.UserSet
	scope := corehooks.ScopeUser
	var trustByFP map[string]corehooks.TrustStatus

	if st.Scope == ScopeProject {
		set = st.ProjectSet
		scope = corehooks.ScopeProject
		trustByFP = make(map[string]corehooks.TrustStatus)
		for _, item := range st.Inspection.Trusted {
			trustByFP[item.Fingerprint] = corehooks.TrustApproved
		}
		for _, item := range st.Inspection.Rejected {
			trustByFP[item.Fingerprint] = corehooks.TrustRejected
		}
		for _, item := range st.Inspection.Pending {
			trustByFP[item.Fingerprint] = corehooks.TrustPending
		}
	}

	for _, ev := range corehooks.AllEvents {
		groups := set.Events[ev]
		for gIdx, grp := range groups {
			for hIdx, def := range grp.Hooks {
				fp := corehooks.Fingerprint(ev, grp.Matcher, def)
				trust := corehooks.TrustApproved
				if scope == corehooks.ScopeProject {
					trust = corehooks.TrustPending
					if saved, ok := trustByFP[fp]; ok {
						trust = saved
					}
				}
				out[ev] = append(out[ev], HookEntry{
					Scope:       scope,
					Event:       ev,
					GroupIndex:  gIdx,
					HookIndex:   hIdx,
					Matcher:     grp.Matcher,
					Fingerprint: fp,
					Trust:       trust,
					Definition:  def,
				})
			}
		}
	}
	return out
}

// SaveEditorHook 校验编辑弹窗表单并持久化；项目作用域固定调用 SaveProjectHooks(..., true) 自动信任。
func SaveEditorHook(st *State, host Host) error {
	if st == nil {
		return nil
	}
	ed := &st.Editor
	ed.Error = ""

	syncErr := func(msg string) {
		ed.Error = msg
		if st.syncEditor != nil {
			st.syncEditor()
		}
	}

	if host.Store == nil {
		syncErr(locales.HooksStoreUnavailable())
		return errors.New(locales.HooksStoreUnavailable())
	}
	cmd := strings.TrimSpace(ed.Command)
	if cmd == "" {
		syncErr(locales.HooksCommandRequired())
		return errors.New(locales.HooksCommandRequired())
	}
	timeoutSec := 60
	if raw := strings.TrimSpace(ed.TimeoutText); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			syncErr(locales.HooksTimeoutInvalid())
			return errors.New(locales.HooksTimeoutInvalid())
		}
		timeoutSec = n
	}

	mode := ed.Mode
	if mode != corehooks.ModeProcess {
		mode = corehooks.ModeShell
	}
	var args []string
	if mode == corehooks.ModeProcess {
		parsed, err := parseArgs(ed.ArgsText)
		if err != nil {
			syncErr(locales.HooksArgsInvalid())
			return err
		}
		args = parsed
	}

	enabled := ed.Enabled
	def := corehooks.HookDefinition{
		ID:             ed.OrigID,
		Name:           strings.TrimSpace(ed.Name),
		Description:    strings.TrimSpace(ed.Description),
		Type:           "command",
		Mode:           mode,
		Command:        cmd,
		Args:           args,
		Env:            ed.OrigEnv,
		TimeoutSeconds: timeoutSec,
		Async:          ed.Async,
		StatusMessage:  ed.OrigStatusMsg,
		Enabled:        &enabled,
	}
	matcher := strings.TrimSpace(ed.Matcher)
	ev := ed.Event
	if !corehooks.IsValidEvent(ev) {
		ev = corehooks.EventPreToolUse
	}

	var cur corehooks.HookSet
	if st.Scope == ScopeProject {
		cur = cloneHookSet(st.ProjectSet)
	} else {
		cur = cloneHookSet(st.UserSet)
	}
	if ed.Editing {
		removeHookAt(&cur, ed.OrigEvent, ed.OrigGroupIndex, ed.OrigHookIndex)
	}
	appendHook(&cur, ev, matcher, def)

	ed.Saving = true
	var saveErr error
	if st.Scope == ScopeProject {
		proj := selectedProject(st, host.Projects)
		if proj == nil || strings.TrimSpace(proj.RootPath) == "" {
			saveErr = errors.New(locales.HooksNoProjectsHint())
		} else {
			saveErr = host.Store.SaveProjectHooks(proj.RootPath, cur, true)
		}
	} else {
		saveErr = host.Store.SaveUserHooks(cur)
	}
	ed.Saving = false
	if saveErr != nil {
		syncErr(saveErr.Error())
		return saveErr
	}

	st.closeEditor()
	st.ActionError = ""
	Reload(st, host)
	if host.OnChanged != nil {
		host.OnChanged()
	}
	return nil
}

// DeleteConfirmedHook 删除当前确认目标钩子并刷新配置快照。
func DeleteConfirmedHook(st *State, host Host) error {
	if st == nil || st.DeleteTarget == nil {
		return nil
	}
	target := *st.DeleteTarget
	st.setDeleteTarget(nil)
	st.ActionError = ""

	if host.Store == nil {
		st.ActionError = locales.HooksStoreUnavailable()
		st.notifyPage()
		return errors.New(st.ActionError)
	}

	var next corehooks.HookSet
	if st.Scope == ScopeProject {
		next = cloneHookSet(st.ProjectSet)
	} else {
		next = cloneHookSet(st.UserSet)
	}
	removeHookAt(&next, target.Event, target.GroupIndex, target.HookIndex)

	var err error
	if st.Scope == ScopeProject {
		proj := selectedProject(st, host.Projects)
		if proj == nil {
			err = errors.New(locales.HooksNoProjectsHint())
		} else {
			// 删除条目时不强制批量重信任其他既有待审核条目，保持既有信任边界安全。
			err = host.Store.SaveProjectHooks(proj.RootPath, next, false)
		}
	} else {
		err = host.Store.SaveUserHooks(next)
	}
	if err != nil {
		st.ActionError = err.Error()
		st.notifyPage()
		return err
	}
	Reload(st, host)
	if host.OnChanged != nil {
		host.OnChanged()
	}
	return nil
}

// SetProjectHookTrust 将指定项目钩子指纹标记为已信任或已拒绝并刷新列表。
func SetProjectHookTrust(st *State, host Host, fingerprint string, approve bool) error {
	if st == nil || st.Scope != ScopeProject {
		return nil
	}
	st.ActionError = ""
	if host.Store == nil {
		st.ActionError = locales.HooksStoreUnavailable()
		st.notifyPage()
		return errors.New(st.ActionError)
	}
	proj := selectedProject(st, host.Projects)
	if proj == nil {
		st.ActionError = locales.HooksNoProjectsHint()
		st.notifyPage()
		return errors.New(st.ActionError)
	}
	var err error
	if approve {
		err = host.Store.Approve(proj.RootPath, fingerprint)
	} else {
		err = host.Store.Reject(proj.RootPath, fingerprint)
	}
	if err != nil {
		st.ActionError = err.Error()
		st.notifyPage()
		return err
	}
	Reload(st, host)
	if host.OnChanged != nil {
		host.OnChanged()
	}
	return nil
}
