// environment_registry.go 承载注册制「环境卡片」引擎的 ProviderContext 装配与开关/卡片/浮层委托渲染。
package overlays

import (
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	envview "plume/internal/app/state/environment"
	envreg "plume/internal/app/state/environment/registry"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/agent/runtime/wakeups"
	"plume/internal/core/session"
	corescripts "plume/internal/core/workspace/project/scripts"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func (a *view) ensureEnvRegistry() *envreg.Registry {
	if a.RT == nil {
		return envreg.NewDefaultRegistry()
	}
	if a.RT.EnvRegistry == nil {
		a.RT.EnvRegistry = envreg.NewDefaultRegistry()
	}
	return a.RT.EnvRegistry
}

func (a *view) environmentProviderCtx(m locales.Messages, host envview.Host, envState *envview.State, envRt *envreg.RuntimeState, includeDetails bool) envreg.ProviderContext {
	if envState == nil {
		envState = &a.Overlays.EnvCard
	}
	if envRt == nil {
		envRt = &a.AgentRuntime.EnvRuntime
	}
	sid := host.SessionID
	proj := a.ProjectForSession(sid)
	projectID := ""
	if proj != nil {
		projectID = proj.ID
	}
	var (
		jobs    []bgjobs.JobSnapshot
		wakes   []wakeups.Entry
		scList  []corescripts.ProjectScript
		primary *corescripts.ProjectScript
		runInfo *envreg.RunningScriptInfo
	)
	if a.RT != nil && a.RT.BgJobs != nil && sid != "" {
		jobs = a.RT.BgJobs.List(sid)
	}
	if a.RT != nil && a.RT.Wakeups != nil && sid != "" {
		wakes = a.RT.Wakeups.List(sid)
	}
	if a.RT != nil && a.RT.Scripts != nil {
		scList, _ = a.RT.Scripts.EffectiveForProject(projectID)
		if p, ok := a.RT.Scripts.PrimaryForProject(projectID); ok {
			cp := p
			primary = &cp
		}
	}
	var importable []corescripts.ProjectScript
	if includeDetails {
		projectRoot := host.CWD
		if proj != nil && strings.TrimSpace(proj.Path) != "" {
			projectRoot = proj.Path
		}
		importable = a.loadCachedImportableScripts(projectRoot, scList)
	}
	if a.AgentRuntime.RunningScripts != nil && sid != "" {
		runInfo = a.AgentRuntime.RunningScripts[sid]
	}
	compCount := 0
	if sid != "" {
		if sv := a.Views[sid]; sv != nil {
			compCount = len(sv.CompactionRuns)
		}
	} else if sv := a.CurrentView(); sv != nil {
		compCount = len(sv.CompactionRuns)
	}
	openExt := func(rawURL string) error {
		err := mygo.Shell.OpenExternal(rawURL)
		if err != nil {
			a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
		}
		return err
	}
	openRouted := func(rawURL, targetSession string) error {
		openURL := a.host.orEmpty().OpenURL
		if openURL == nil {
			return openExt(rawURL)
		}
		if err := openURL(rawURL, targetSession, a.Overlays.ShiftHeld); err != nil {
			a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
			return err
		}
		return nil
	}
	ctx := envreg.ProviderContext{
		Messages: m, EnvState: envState, Runtime: envRt, Host: host, ProjectID: projectID,
		Scripts: scList, PrimaryScript: primary, ImportableScripts: importable, RunningScript: runInfo,
		Jobs: jobs, Endpoints: a.AgentRuntime.JobsPanel.Endpoints, Wakeups: wakes, CompactionCount: compCount,
		Opener: envreg.URLOpenerFunc{Open: openRouted, OpenExternalFn: openExt},
	}
	if !includeDetails {
		return ctx
	}
	if len(jobs) > 0 && a.host.TriggerEndpointDiscovery != nil {
		a.host.TriggerEndpointDiscovery(sid)
	}
	fromPopout := a.WindowPopout() != nil
	ctx.OnRunScript = func(sc corescripts.ProjectScript) {
		if a.host.RunProjectScript != nil {
			a.host.RunProjectScript(sid, projectID, host.CWD, sc.ID)
		}
	}
	ctx.OnStopScript = func(info envreg.RunningScriptInfo) {
		if a.host.StopProjectScript != nil {
			a.host.StopProjectScript(sid, info.JobID)
		}
	}
	ctx.OnEditScript = func(sc corescripts.ProjectScript) {
		if a.host.OpenScriptEditor != nil {
			a.host.OpenScriptEditor(projectID, sc.ID)
			a.focusMainWindowIf(fromPopout)
			return
		}
		if a.host.OpenScriptsSettings != nil {
			a.host.OpenScriptsSettings(projectID)
			a.focusMainWindowIf(fromPopout)
		}
	}
	ctx.OnAddScript = func() {
		if a.host.OpenScriptsSettings != nil {
			a.host.OpenScriptsSettings(projectID)
			a.focusMainWindowIf(fromPopout)
		}
	}
	ctx.OnImportScript = func(cand corescripts.ProjectScript) {
		if (a.RT == nil || a.RT.Scripts == nil) || strings.TrimSpace(projectID) == "" {
			return
		}
		cur, _ := a.RT.Scripts.EffectiveForProject(projectID)
		filtered := corescripts.FilterImportableScripts(cur, []corescripts.ProjectScript{cand})
		if len(filtered) > 0 {
			if err := a.RT.Scripts.SetForProject(projectID, append(cur, filtered...), ""); err != nil {
				a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
			}
		}
	}
	ctx.OnOpenJob = func(targetSID, jobID string) {
		if runInfo != nil && runInfo.JobID != "" && runInfo.JobID == jobID {
			if a.host.RevealProjectScript != nil {
				a.host.RevealProjectScript(targetSID, jobID)
				return
			}
		}
		if a.host.OpenTasksPanel != nil {
			a.host.OpenTasksPanel(jobID)
			a.focusMainWindowIf(fromPopout)
		}
	}
	ctx.OnStopJob = func(_, jobID string) {
		if a.RT != nil && a.RT.BgJobs != nil {
			if err := a.RT.BgJobs.Kill(jobID, false); err != nil {
				a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
			}
		}
	}
	ctx.OnCancelWakeup = func(targetSID, wakeID string) {
		if a.RT != nil && a.RT.Wakeups != nil {
			if _, ok := a.RT.Wakeups.Delete(targetSID, wakeID); !ok {
				msg := "Failed to cancel scheduled wakeup: task not found or already finished"
				if strings.HasPrefix(strings.ToLower(currentLocaleSafe()), "zh") {
					msg = "取消定时唤醒失败：任务不存在或已结束"
				}
				a.PushToast(ui.Toast{Title: msg, Type: "error"})
			}
		}
	}
	ctx.OnOpenTrace = func(targetSID string) {
		if a.host.OpenTracePanel != nil {
			a.host.OpenTracePanel(targetSID)
			a.focusMainWindowIf(fromPopout)
		}
	}
	return ctx
}

// isHiddenSubsessionSummary 判断会话是否为隐藏真子会话（兼容 M2 会话模型收敛前后），供环境卡与通知归并共用。
func isHiddenSubsessionSummary(s session.Summary) bool {
	kind := strings.ToLower(strings.TrimSpace(s.Kind))
	if kind == "subagent" || kind == "sidechat" {
		return true
	}
	if !s.IsSubsession() {
		return false
	}
	return strings.TrimSpace(s.SpawnedFrom) == ""
}

// resolveNotificationTarget 将隐藏子会话通知自动归并至其未归档的父顶层会话，绝不把隐藏子会话打开到主聊天舞台。
func (a *view) resolveNotificationTarget(s session.Summary) (session.Summary, bool) {
	if s.Archived {
		return session.Summary{}, false
	}
	if !isHiddenSubsessionSummary(s) {
		return s, true
	}
	cur := s
	visited := map[string]bool{s.ID: true}
	for {
		pid := strings.TrimSpace(cur.ParentID())
		if pid == "" || visited[pid] {
			return session.Summary{}, false
		}
		visited[pid] = true
		parent, ok := a.FindSession(pid)
		if !ok || parent.Archived {
			return session.Summary{}, false
		}
		if !isHiddenSubsessionSummary(parent) {
			return parent, true
		}
		cur = parent
	}
}

func (a *view) pluginEnvironmentSections(m locales.Messages, host envview.Host, projectID string) []envview.SectionSnapshot {
	if a == nil || a.App == nil || (a.RT == nil || a.RT.Plugins == nil) {
		return nil
	}
	isChild := false
	if s, ok := a.FindSession(host.SessionID); ok {
		isChild = isHiddenSubsessionSummary(s)
	}
	raw := a.RT.Plugins.EnvironmentSections(stateplugins.EnvironmentSectionReq{
		SessionID: host.SessionID,
		CWD:       host.CWD,
		ProjectID: projectID,
		IsChild:   isChild,
	}, m)
	if len(raw) == 0 {
		return nil
	}
	out := make([]envview.SectionSnapshot, 0, len(raw))
	for _, sec := range raw {
		if sec.ID == "" {
			continue
		}
		if sec.Place == "" {
			sec.Place = envview.PlaceBackground
		}
		out = append(out, sec)
	}
	return out
}

func mergeEnvironmentSections(base, extra []envview.SectionSnapshot) []envview.SectionSnapshot {
	if len(extra) == 0 {
		return base
	}
	merged := make([]envview.SectionSnapshot, len(base), len(base)+len(extra))
	copy(merged, base)
	for _, sec := range extra {
		replaced := false
		for i := range merged {
			if merged[i].ID == sec.ID {
				merged[i] = sec
				replaced = true
				break
			}
		}
		if !replaced {
			merged = append(merged, sec)
		}
	}
	return envview.SortSections(merged)
}

func (a *view) buildEnvironmentToggle(p theme.Palette) {
	a.buildEnvironmentToggleWithState(p, a.CurrentID, "", true, &a.Overlays.EnvCard, &a.AgentRuntime.EnvRuntime)
}

func (a *view) buildEnvironmentToggleFor(p theme.Palette, sessionID, keyPrefix string, focused bool) {
	a.buildEnvironmentToggleWithState(p, sessionID, keyPrefix, focused, &a.Overlays.EnvCard, &a.AgentRuntime.EnvRuntime)
}

func (a *view) buildEnvironmentToggleForPane(p theme.Palette, cp *state.ChatPane) {
	if cp != nil && cp.SessionID != "" {
		a.buildEnvironmentToggleWithState(p, cp.SessionID, cp.ID+"-", true, a.EnvCardStateFor(cp), a.EnvRuntimeStateFor(cp))
	}
}

func (a *view) buildEnvironmentToggleWithState(p theme.Palette, sessionID, keyPrefix string, focused bool, envState *envview.State, envRt *envreg.RuntimeState) {
	if sessionID == "" {
		return
	}
	if envState == nil {
		envState = &a.Overlays.EnvCard
	}
	if envRt == nil {
		envRt = &a.AgentRuntime.EnvRuntime
	}
	m := locales.In(ui.Current().Locale())
	var sv *state.SessionView
	if a.Views != nil {
		sv = a.Views[sessionID]
	}
	host := a.environmentHostFor(m, sessionID, sv, envState, envRt, false)
	ctx := a.environmentProviderCtx(m, host, envState, envRt, false)
	reg := a.ensureEnvRegistry()
	extra := a.pluginEnvironmentSections(m, host, ctx.ProjectID)
	if len(extra) == 0 && keyPrefix == "" && focused && envState == &a.Overlays.EnvCard {
		reg.BuildToggle(p, ctx)
		return
	}
	ordered := reg.Providers()
	snaps := make([]envview.SectionSnapshot, 0, len(ordered)+len(extra))
	for _, prov := range ordered {
		snaps = append(snaps, envview.SectionSnapshot{ID: prov.ID(), Place: prov.Place(), Order: prov.Order(), Label: prov.Title(ctx), Attention: strings.TrimSpace(prov.Attention(ctx))})
	}
	envview.BuildToggleScoped(p, m, envState, host, mergeEnvironmentSections(snaps, extra), keyPrefix, focused)
}

func (a *view) buildEnvironmentCard(sv *state.SessionView, width float32, p theme.Palette) {
	renderPane := a.Overlays.RenderPane
	sid := a.CurrentID
	if renderPane != nil && renderPane.SessionID != "" {
		sid = renderPane.SessionID
	} else if sv != nil && sv.Id != "" {
		sid = sv.Id
	}
	if sid == "" || sv == nil {
		return
	}
	c := ui.Current()
	envState := a.EnvCardStateFor(renderPane)
	envRt := a.EnvRuntimeStateFor(renderPane)
	dockSlot, hasPaneHost := envState.DockedActive, renderPane != nil
	envState.SyncStageWidth(width)

	ui.DynamicOn(func() uint64 {
		return a.watchEnvCardSig(c, sid, sv, envState, envRt, dockSlot, hasPaneHost)
	}, func(sig uint64) {
		if sig == 0 {
			if !dockSlot && !envState.DockedActive {
				envState.ResetForSession(sid, a.SessionCWD(sid))
				envState.LastCardHeight = 0
				envState.OverlayVisible = false
				envRt.CloseMenus()
			}
			return
		}
		m := locales.In(ui.Current().Locale())
		host := a.environmentHostFor(m, sid, sv, envState, envRt, true)
		host.Mode = envview.ResolveCardMode(envState.LastStageWidth)
		ctx := a.environmentProviderCtx(m, host, envState, envRt, true)
		reg := a.ensureEnvRegistry()
		sections := mergeEnvironmentSections(reg.BuildSections(p, ctx), a.pluginEnvironmentSections(m, host, ctx.ProjectID))
		envview.BuildCard(p, m, envState, host, width, sections)
	})
}

func (a *view) buildEnvironmentOverlays(p theme.Palette) {
	if a.CurrentID == "" {
		a.Overlays.EnvCard.CloseMenus()
		a.AgentRuntime.EnvRuntime.CloseMenus()
		return
	}
	a.buildEnvironmentOverlaysFor(p, a.ActivePane())
}

func (a *view) buildEnvironmentOverlaysFor(p theme.Palette, cp *state.ChatPane) {
	sid := a.CurrentID
	if cp != nil && cp.SessionID != "" {
		sid = cp.SessionID
	}
	envState := a.EnvCardStateFor(cp)
	envRt := a.EnvRuntimeStateFor(cp)
	if sid == "" || envState == nil {
		return
	}
	sv := a.Views[sid]
	m := locales.In(ui.Current().Locale())
	host := a.environmentHostFor(m, sid, sv, envState, envRt, true)
	ctx := a.environmentProviderCtx(m, host, envState, envRt, true)
	reg := a.ensureEnvRegistry()
	sections := mergeEnvironmentSections(reg.BuildSections(p, ctx), a.pluginEnvironmentSections(m, host, ctx.ProjectID))
	reg.BuildOverlays(p, ctx, sections)
}
