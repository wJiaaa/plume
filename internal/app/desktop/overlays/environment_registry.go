// environment_registry.go 承载注册制「环境卡片」引擎的 ProviderContext 装配与开关/卡片/浮层委托渲染。
package overlays

import (
	"strings"
	"time"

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
	if a.AgentRuntime.EnvRegistry == nil {
		a.AgentRuntime.EnvRegistry = envreg.NewDefaultRegistry()
	}
	return a.AgentRuntime.EnvRegistry
}

func (a *view) environmentProviderCtx(c *ui.Context, m locales.Messages, host envview.Host, includeDetails bool) envreg.ProviderContext {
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
	if a.AgentRuntime.BgJobs != nil && sid != "" {
		jobs = a.AgentRuntime.BgJobs.List(sid)
	}
	if a.AgentRuntime.Wakeups != nil && sid != "" {
		wakes = a.AgentRuntime.Wakeups.List(sid)
	}
	if a.AgentRuntime.Scripts != nil {
		scList, _ = a.AgentRuntime.Scripts.EffectiveForProject(projectID)
		if p, ok := a.AgentRuntime.Scripts.PrimaryForProject(projectID); ok {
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
	if a.Views != nil {
		if sv := a.Views[sid]; sv != nil {
			compCount = len(sv.CompactionRuns)
		}
	}
	openExt := func(rawURL string) error {
		err := mygo.Shell.OpenExternal(rawURL)
		if err != nil {
			a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
		}
		return err
	}
	ctx := envreg.ProviderContext{
		Messages:          m,
		EnvState:          &a.EnvCard,
		Runtime:           &a.AgentRuntime.EnvRuntime,
		Host:              host,
		ProjectID:         projectID,
		Scripts:           scList,
		PrimaryScript:     primary,
		ImportableScripts: importable,
		RunningScript:     runInfo,
		Jobs:              jobs,
		Endpoints:         a.AgentRuntime.JobsPanel.Endpoints,
		Wakeups:           wakes,
		CompactionCount:   compCount,
		Opener: envreg.URLOpenerFunc{
			Open:           func(rawURL, _ string) error { return openExt(rawURL) },
			OpenExternalFn: openExt,
		},
	}
	if !includeDetails {
		return ctx
	}
	ctx.OnRunScript = func(sc corescripts.ProjectScript) {
		if a.Bus.RunProjectScript != nil {
			a.Bus.RunProjectScript(c, sid, projectID, host.CWD, sc.ID)
		}
	}
	ctx.OnStopScript = func(info envreg.RunningScriptInfo) {
		if a.Bus.StopProjectScript != nil {
			a.Bus.StopProjectScript(sid, info.JobID)
		}
	}
	ctx.OnEditScript = func(_ corescripts.ProjectScript) {
		if a.Bus.OpenScriptsSettings != nil {
			a.Bus.OpenScriptsSettings(projectID)
		}
	}
	ctx.OnAddScript = func() {
		if a.Bus.OpenScriptsSettings != nil {
			a.Bus.OpenScriptsSettings(projectID)
		}
	}
	ctx.OnImportScript = func(cand corescripts.ProjectScript) {
		if a.AgentRuntime.Scripts == nil || strings.TrimSpace(projectID) == "" {
			return
		}
		cur, _ := a.AgentRuntime.Scripts.EffectiveForProject(projectID)
		filtered := corescripts.FilterImportableScripts(cur, []corescripts.ProjectScript{cand})
		if len(filtered) > 0 {
			if err := a.AgentRuntime.Scripts.SetForProject(projectID, append(cur, filtered...), ""); err != nil {
				a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
			}
		}
	}
	ctx.OnOpenJob = func(targetSID, jobID string) {
		if runInfo != nil && runInfo.JobID != "" && runInfo.JobID == jobID {
			if a.Bus.RevealProjectScript != nil {
				a.Bus.RevealProjectScript(targetSID, jobID)
				return
			}
		}
		if a.Bus.OpenTasksPanel != nil {
			a.Bus.OpenTasksPanel(c, jobID)
		}
	}
	ctx.OnStopJob = func(_, jobID string) {
		if a.AgentRuntime.BgJobs != nil {
			if err := a.AgentRuntime.BgJobs.Kill(jobID, false); err != nil {
				a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
			}
		}
	}
	ctx.OnCancelWakeup = func(targetSID, wakeID string) {
		if a.AgentRuntime.Wakeups != nil {
			if _, ok := a.AgentRuntime.Wakeups.Delete(targetSID, wakeID); !ok {
				msg := "Failed to cancel scheduled wakeup: task not found or already finished"
				if strings.HasPrefix(strings.ToLower(c.Locale()), "zh") {
					msg = "取消定时唤醒失败：任务不存在或已结束"
				}
				a.PushToast(ui.Toast{Title: msg, Type: "error"})
			}
		}
	}
	ctx.OnOpenTrace = func(targetSID string) {
		if a.Bus.OpenTracePanel != nil {
			a.Bus.OpenTracePanel(c, targetSID)
		}
	}
	return ctx
}

const repoScriptsCacheTTL = 10 * time.Second

// loadCachedImportableScripts 异步只读缓存仓库根目录 .plume/scripts.json 中的可导入脚本，
// 绝不每帧扫盘且绝不自动执行；已配置的脚本按名称去重过滤。
func (a *view) loadCachedImportableScripts(projectRoot string, configured []corescripts.ProjectScript) []corescripts.ProjectScript {
	root := strings.TrimSpace(projectRoot)
	if root == "" {
		return nil
	}
	cache := &a.AgentRuntime.RepoScriptsCache
	fresh := cache.Root == root && !cache.At.IsZero() && time.Since(cache.At) < repoScriptsCacheTTL
	if !fresh && (!cache.Loading || cache.Root != root) {
		if cache.Root != root {
			cache.Root = root
			cache.Scripts = nil
			cache.At = time.Time{}
		}
		cache.Gen++
		gen := cache.Gen
		if a.Update == nil {
			res := corescripts.LoadRepoScripts(root)
			cache.Scripts = res.Scripts
			cache.At = time.Now()
			cache.Loading = false
		} else {
			cache.Loading = true
			update := a.Update
			go func() {
				res := corescripts.LoadRepoScripts(root)
				update(func() {
					if a.AgentRuntime.RepoScriptsCache.Gen != gen {
						return
					}
					a.AgentRuntime.RepoScriptsCache.Scripts = res.Scripts
					a.AgentRuntime.RepoScriptsCache.At = time.Now()
					a.AgentRuntime.RepoScriptsCache.Loading = false
				})
			}()
		}
	}
	if cache.Root != root || len(cache.Scripts) == 0 {
		return nil
	}
	return corescripts.FilterImportableScripts(configured, cache.Scripts)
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
	if a == nil || a.App == nil || a.AgentRuntime.Plugins == nil {
		return nil
	}
	isChild := false
	if s, ok := a.FindSession(host.SessionID); ok {
		isChild = isHiddenSubsessionSummary(s)
	}
	raw := a.AgentRuntime.Plugins.EnvironmentSections(stateplugins.EnvironmentSectionReq{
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

func (a *view) buildEnvironmentToggle(c *ui.Context, p theme.Palette) {
	a.buildEnvironmentToggleFor(c, p, a.CurrentID, "", true)
}

func (a *view) buildEnvironmentToggleFor(c *ui.Context, p theme.Palette, sessionID, keyPrefix string, focused bool) {
	if sessionID == "" {
		return
	}
	m := locales.In(c.Locale())
	var sv *state.SessionView
	if a.Views != nil {
		sv = a.Views[sessionID]
	}
	host := a.environmentHostFor(c, m, sessionID, sv, false)
	ctx := a.environmentProviderCtx(c, m, host, false)
	reg := a.ensureEnvRegistry()
	extra := a.pluginEnvironmentSections(m, host, ctx.ProjectID)
	if len(extra) == 0 && keyPrefix == "" && focused {
		reg.BuildToggle(c, p, ctx)
		return
	}
	ordered := reg.Providers()
	snaps := make([]envview.SectionSnapshot, 0, len(ordered)+len(extra))
	for _, prov := range ordered {
		snaps = append(snaps, envview.SectionSnapshot{
			ID:        prov.ID(),
			Place:     prov.Place(),
			Order:     prov.Order(),
			Label:     prov.Title(ctx),
			Attention: strings.TrimSpace(prov.Attention(ctx)),
		})
	}
	snaps = mergeEnvironmentSections(snaps, extra)
	envview.BuildToggleScoped(c, p, m, &a.EnvCard, host, snaps, keyPrefix, focused)
}

func (a *view) buildEnvironmentCard(c *ui.Context, sv *state.SessionView, width float32, p theme.Palette) {
	sid := a.CurrentID
	if a.RenderPane != nil && a.RenderPane.SessionID != "" {
		sid = a.RenderPane.SessionID
	} else if sv != nil && sv.Id != "" {
		sid = sv.Id
	}
	if sid == "" || sv == nil {
		return
	}
	a.EnvCard.SyncStageWidth(width)
	prefs := a.Prefs.EnvironmentCardPrefs()
	mode := envview.ResolveCardMode(a.EnvCard.LastStageWidth)
	if !a.EnvCard.DockedActive && !a.EnvCard.IsEffectiveOpen(mode, prefs) {
		progress, moving, _ := a.EnvCard.Motion.Sample(c.Now())
		if !moving && progress <= 0.001 {
			a.EnvCard.ResetForSession(sid, a.SessionCWD(sid))
			a.EnvCard.LastCardHeight = 0
			a.EnvCard.OverlayVisible = false
			a.AgentRuntime.EnvRuntime.CloseMenus()
			return
		}
	}
	m := locales.In(c.Locale())
	host := a.environmentHostFor(c, m, sid, sv, true)
	host.Mode = mode
	ctx := a.environmentProviderCtx(c, m, host, true)
	reg := a.ensureEnvRegistry()
	sections := mergeEnvironmentSections(reg.BuildSections(c, p, ctx), a.pluginEnvironmentSections(m, host, ctx.ProjectID))
	envview.BuildCard(c, p, m, &a.EnvCard, host, width, sections)
}

func (a *view) buildEnvironmentOverlays(c *ui.Context, p theme.Palette) {
	if a.CurrentID == "" {
		a.EnvCard.CloseMenus()
		a.AgentRuntime.EnvRuntime.CloseMenus()
		return
	}
	m := locales.In(c.Locale())
	host := a.environmentHost(c, m, true)
	ctx := a.environmentProviderCtx(c, m, host, true)
	reg := a.ensureEnvRegistry()
	sections := mergeEnvironmentSections(reg.BuildSections(c, p, ctx), a.pluginEnvironmentSections(m, host, ctx.ProjectID))
	reg.BuildOverlays(c, p, ctx, sections)
}
