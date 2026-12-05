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
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/agent/runtime/wakeups"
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
	if sv := a.CurrentView(); sv != nil {
		compCount = len(sv.CompactionRuns)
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
				a.PushToast(ui.Toast{Title: "取消定时唤醒失败：任务不存在或已结束", Type: "error"})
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

func (a *view) buildEnvironmentToggle(c *ui.Context, p theme.Palette) {
	if a.CurrentID == "" {
		return
	}
	m := locales.In(c.Locale())
	host := a.environmentHost(c, m, false)
	ctx := a.environmentProviderCtx(c, m, host, false)
	a.ensureEnvRegistry().BuildToggle(c, p, ctx)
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
	prefs := a.Prefs.EnvironmentCardPrefs()
	if !prefs.Open {
		progress, moving, _ := a.EnvCard.Motion.Sample(c.Now())
		if !moving && progress <= 0.001 {
			a.EnvCard.ResetForSession(sid, a.SessionCWD(sid))
			a.AgentRuntime.EnvRuntime.CloseMenus()
			return
		}
	}
	m := locales.In(c.Locale())
	host := a.environmentHostFor(c, m, sid, sv, true)
	ctx := a.environmentProviderCtx(c, m, host, true)
	a.ensureEnvRegistry().BuildCard(c, p, ctx, width)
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
	a.ensureEnvRegistry().BuildOverlays(c, p, ctx, nil)
}
