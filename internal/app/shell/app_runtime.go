// app_runtime.go 负责插件面渲染桥接、Toast、主题/毛玻璃外观控制、网关与当前模型切换。
package shell

import (
	"context"
	"log"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	chatcomposer "plume/internal/app/chat/composer"
	chatmodelmenu "plume/internal/app/chat/modelmenu"
	deskbridge "plume/internal/app/desktop/bridge"
	deskwin "plume/internal/app/desktop/windows"
	setdialog "plume/internal/app/settings/dialog"
	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/shell/turnhost"
	sidebarproj "plume/internal/app/sidebar/projects"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/core/providers/magpie"
	"plume/internal/core/session"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func (a *app) buildPluginSurfaces(c *ui.Context, p theme.Palette) {
	if a.PluginSurfaces == nil || !a.PluginSurfaces.HasSurfaces() {
		return
	}
	a.PluginSurfaces.BuildDock(c, p)
}

func (a *app) hasAnyOverlayOpen() bool {
	if a.ActivePluginRailPage != "" && a.AgentRuntime.Plugins != nil {
		if rc := a.AgentRuntime.Plugins.RailPageContributorFor(a.ActivePluginRailPage, locales.Messages{}); rc != nil {
			if oc, ok := rc.(stateplugins.RailPageOverlayContributor); ok && oc.HasRailPageOverlay() {
				return true
			}
		}
	}
	return deskbridge.HasModalBackdropOpen(&a.App) || a.HasSessionOverlay() || a.ProjectMenu != nil ||
		a.SessionList.ProjectSortMenuOpen || a.ProjectPickerOpen || a.BranchMenuOpen || a.PermMenuOpen || a.ModelMenuOpen ||
		a.NotifyMenuOpen || a.ContextMenuOpen || a.ThinkingMenuOpen || a.PanelAddMenuOpen ||
		a.QuotePreviewID != "" || a.Ac.Open || a.EnvCard.HasOpenMenu() || a.EnvCard.OverlayOpen || a.AgentRuntime.Workflow.HasOpenPopover() ||
		a.HasOpenPreviewTreePopover() || a.AgentRuntime.EnvRuntime.ScriptsMenuOpen ||
		(a.Bus.HasDiagnosticsPopoverOpen != nil && a.Bus.HasDiagnosticsPopoverOpen()) ||
		(a.Bus.HasDiagnosticsModalOpen != nil && a.Bus.HasDiagnosticsModalOpen())
}

// onMainWindowFocused 在主窗口重获焦点时失效外部命令缓存、刷新当前项目配置，并在命令/常规设置页打开时立即重扫磁盘。
func (a *app) onMainWindowFocused() {
	a.Ac.ExtCacheAt = time.Time{}
	a.Ac.CachedItemsValid = false
	for _, cp := range [2]*state.ChatPane{a.Panes.Primary, a.Panes.Secondary} {
		if cp != nil {
			cp.Composer.Ac.ExtCacheAt = time.Time{}
			cp.Composer.Ac.CachedItemsValid = false
		}
	}
	if cwd := a.CurrentSessionCWD(); cwd != "" {
		sidebarproj.RefreshProjectConfigFor(&a.App, cwd)
	}
	if a.SettingsOpen && a.SettingsSection == state.SecCommands {
		setdialog.RefreshSettingsCommands(&a.App, true)
	}
	if a.SettingsOpen && a.SettingsSection == state.SecGeneral {
		a.ProjectLayers.Loaded = false
	}
	if a.SettingsOpen && a.SettingsSection == state.SecPersonalization {
		setdialog.RefreshSettingsPersonalization(&a.App)
	}
	if a.Bus.RefreshPreviewIfChanged != nil {
		for _, tab := range a.PanelTabs {
			if tab != nil && tab.Kind == state.PanelPreview && tab.Preview != nil {
				a.Bus.RefreshPreviewIfChanged(tab.Preview)
			}
		}
		for _, pw := range a.PanelWindows {
			if pw != nil && pw.Tab != nil && pw.Tab.Kind == state.PanelPreview && pw.Tab.Preview != nil {
				a.Bus.RefreshPreviewIfChanged(pw.Tab.Preview)
			}
		}
	}
}

// effectivePermissionFor 按目标工作目录解析项目分层收紧后的实际权限档位，避免后台/分屏会话串读 CurrentID 权限。
func (a *app) effectivePermissionFor(cwd string) (mode agent.PermissionMode, tightened bool, warnings []string) {
	global := a.Prefs.ResolvedPermissionMode()
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return global, false, nil
	}
	cfg := sidebarproj.EffectiveProjectConfigFor(&a.App, cwd)
	eff, tight := project.EffectivePermission(string(global), cfg.PermissionMode)
	return agent.NormalizePermissionMode(agent.PermissionMode(eff)), tight, cfg.Warnings
}

// resolveTurnProjectConfigWithTightened 检测目标目录的项目配置是否收紧了权限（含全局 ask 下项目显式锁定 ask，阻止计划批准提权至 auto）。
func (a *app) resolveTurnProjectConfigWithTightened(
	sessionID, parentID, cwd, modelName string,
	globalSnap project.GlobalSnapshot,
	basePerm agent.PermissionMode,
) (agent.PermissionMode, bool, agent.PromptConfig, func() llm.RetryPolicy) {
	effPerm := basePerm
	tightened := false
	inst := globalSnap.CustomInstructions
	tone := prompt.NormalizeTone(globalSnap.Tone)
	var retryOverride *project.RetryPolicyConfig

	if cwd = strings.TrimSpace(cwd); cwd != "" {
		cfg := project.LoadProjectConfigWithGlobal(cwd, globalSnap)
		eff, tight := project.EffectivePermission(string(basePerm), cfg.PermissionMode)
		effPerm = agent.NormalizePermissionMode(agent.PermissionMode(eff))
		tightened = tight
		if !tightened && basePerm == agent.PermissionAsk {
			probeSnap := globalSnap
			probeSnap.PermissionMode = project.PermAuto
			if _, autoTight := project.EffectivePermission(project.PermAuto, project.LoadProjectConfigWithGlobal(cwd, probeSnap).PermissionMode); autoTight {
				tightened = true
			}
		}
		if p := cfg.Effective.Personalization; p != nil {
			if p.CustomInstructions != nil {
				inst = *p.CustomInstructions
			}
			if p.Tone != nil {
				tone = prompt.NormalizeTone(*p.Tone)
			}
		}
		retryOverride = cfg.Effective.RetryPolicy
	}

	scratchDir := ""
	if a.AgentRuntime.ScratchMgr != nil && sessionID != "" {
		if dir, err := a.AgentRuntime.ScratchMgr.SessionDir(sessionID); err == nil {
			scratchDir = dir
		}
	}
	promptCfg := agent.PromptConfig{
		Tone:               tone,
		CustomInstructions: inst,
		ScratchDir:         scratchDir,
		ModelName:          modelName,
		ParentID:           parentID,
	}
	retrySource := a.CurrentRetryPolicy
	if retryOverride != nil {
		baseFn := a.CurrentRetryPolicy
		ov := retryOverride
		retrySource = func() llm.RetryPolicy {
			return state.ApplyProjectRetryPolicy(baseFn(), ov)
		}
	}
	return effPerm, tightened, promptCfg, retrySource
}

// resolveTurnProjectConfig 根据会话工作区加载完整项目级覆写，返回收紧后的权限模式、Prompt 个性化配置与动态重试策略源。
func (a *app) resolveTurnProjectConfig(
	sessionID, parentID, cwd, modelName string,
	globalSnap project.GlobalSnapshot,
	globalPerm agent.PermissionMode,
) (agent.PermissionMode, agent.PromptConfig, func() llm.RetryPolicy) {
	effPerm, _, promptCfg, retrySrc := a.resolveTurnProjectConfigWithTightened(sessionID, parentID, cwd, modelName, globalSnap, globalPerm)
	return effPerm, promptCfg, retrySrc
}

// resolveAutoTitleTarget 按独立 TitleModel 偏好解析标题生成目标模型；
// 若用户显式配置了独立标题模型但该模型当前不可用，记录警告日志并跳过生成，绝不静默回退到昂贵主模型。
func (a *app) resolveAutoTitleTarget(sessionID, text string, mainModel state.ComposerModel) (agent.Model, string, string, *llm.ModelPricing, bool) {
	trimmed := strings.TrimSpace(text)
	if !a.Prefs.AutoTitleEnabled() || !agent.ShouldGenerateTitle(trimmed) {
		return nil, "", "", nil, false
	}
	// 跳过系统注入或后台任务聚合通知，避免拿系统头自动起标题。
	if strings.HasPrefix(trimmed, delivery.DeliveredHeader) || strings.HasPrefix(trimmed, "<env>") || strings.HasPrefix(trimmed, "<system-update>") {
		return nil, "", "", nil, false
	}
	if sessionID != "" {
		if s, ok := a.FindSession(sessionID); ok && (s.Kind == "subagent" || s.Kind == "sidechat") {
			return nil, "", "", nil, false
		}
	}
	target := mainModel
	if prefID := strings.TrimSpace(a.Prefs.TitleModel); prefID != "" {
		idx := a.ModelIndexByID(prefID)
		if idx < 0 {
			log.Printf("plume: configured titleModel %q is unavailable; skipping auto-title without fallback", prefID)
			return nil, "", "", nil, false
		}
		target = a.Models[idx]
	}
	return setproviders.CreateTurnModel(&a.App, target), target.ProviderID, target.ModelID, sidebarsess.ResolveComposerModelPricing(&a.App, target), true
}

func (a *app) executeBuiltinCompact(note string, setText func(string)) {
	a.executeCompactForSession(a.CurrentID, note, func() { chatcomposer.ClearComposerDraft(&a.App, setText) }, nil)
}

func (a *app) executeCompactForSession(sessionID, note string, clearDraft func(), pushToast func(ui.Toast)) {
	turnhost.ExecuteCompactForSession(&a.App, sessionID, note, func(mdl state.ComposerModel) agent.Model {
		return setproviders.CreateTurnModel(&a.App, mdl)
	}, clearDraft, pushToast)
}

// setGateway 换上 Magpie 写进来的网关，挑出输入框用的模型：
// Magpie 接入切换模型前先记住并持久化原非 Magpie 默认模型；断开时保留上次 MagpieDefault 记忆并优先恢复 PreMagpieModel。
func (a *app) setGateway(gateway magpie.Gateway) {
	wasMagpieModel := strings.HasPrefix(a.Prefs.Model, "magpie/")
	a.Gateway = gateway
	if gateway.Connected && gateway.IsEnabled() && gateway.DefaultModel != "" && gateway.DefaultModel != a.Prefs.MagpieDefault {
		if prev := setproviders.ParseModelRefString(a.Prefs.Model); prev.ProviderID != "" && prev.ProviderID != state.MagpieVirtualProviderID {
			a.MagpieFallback.RememberBeforeMagpie(prev)
			a.Prefs.PreMagpieModel = prev.ProviderID + "/" + prev.ModelID
		}
		a.Prefs.MagpieDefault = gateway.DefaultModel
		a.Prefs.Model = "magpie/" + gateway.DefaultModel
		a.SavePreferences()
	}
	if !gateway.Connected {
		setproviders.RebuildModels(&a.App)
		if wasMagpieModel {
			setproviders.RestorePreMagpieModel(&a.App)
		}
		chatmodelmenu.SyncSessionModelAndEffortOnSwitch(&a.App)
		return
	}
	setproviders.RebuildModels(&a.App)
	chatmodelmenu.SyncSessionModelAndEffortOnSwitch(&a.App)
}

// resolvedDarkTarget 返回本帧目标明暗：显式固定为浅色/深色时当帧零等待生效（不等 macOS AppKit 异步 KVO 回调），
// 跟随系统时读取原生窗口主题 c.Theme().Dark。
func (a *app) resolvedDarkTarget(c *ui.Context) bool {
	switch mygo.ThemeSource(a.Prefs.Theme) {
	case mygo.ThemeDark:
		return true
	case mygo.ThemeLight:
		return false
	default:
		return c.Theme().Dark
	}
}

// setThemeSource 统一所有明暗主题切换入口：写入偏好、通知原生外观并同步刷新所有独立弹出窗口。
func (a *app) setThemeSource(source mygo.ThemeSource) {
	a.Prefs.Theme = string(source)
	if a.ApplyThemeSource != nil {
		a.ApplyThemeSource(source)
	}
	a.SavePreferences()
	deskwin.NotifyPopoutWindows(&a.App)
}

// setWindowVibrancy 切换窗口毛玻璃并落盘偏好；底层窗口经 setVibrancy 钩子同步系统材质。
func (a *app) setWindowVibrancy(on bool) {
	if a.Prefs.Vibrancy != nil && *a.Prefs.Vibrancy == on {
		return
	}
	v := on
	a.Prefs.Vibrancy = &v
	a.SavePreferences()
	if a.SetVibrancy != nil {
		a.SetVibrancy(on)
	}
}

// setFontSmoothingPreference 切换 macOS 字体平滑偏好、同步应用域 NSUserDefaults 并提示重启生效。
func (a *app) setFontSmoothingPreference(on bool, restartToast string) {
	if a.Prefs.FontSmoothingEnabled() == on {
		return
	}
	v := on
	a.Prefs.FontSmoothing = &v
	a.SavePreferences()
	if a.SetFontSmoothing != nil {
		a.SetFontSmoothing(on)
	}
	if restartToast != "" {
		a.PushToast(ui.Toast{Title: restartToast})
	}
}

// submitQueueDB 按 FIFO 顺序串行执行队列写库任务，杜绝并发 Enqueue/Remove/Move 乱序导致已发消息复活。
func (a *app) submitQueueDB(fn func()) {
	if fn == nil {
		return
	}
	if a.QueueDBCond == nil {
		go fn()
		return
	}
	a.QueueDBMu.Lock()
	if a.QueueDBClosed {
		a.QueueDBMu.Unlock()
		return
	}
	a.QueueDBTasks = append(a.QueueDBTasks, fn)
	a.QueueDBCond.Signal()
	a.QueueDBMu.Unlock()
}

func (a *app) runQueueDBLoop() {
	defer close(a.QueueDBDone)
	for {
		a.QueueDBMu.Lock()
		for len(a.QueueDBTasks) == 0 && !a.QueueDBClosed {
			a.QueueDBCond.Wait()
		}
		if len(a.QueueDBTasks) == 0 && a.QueueDBClosed {
			a.QueueDBMu.Unlock()
			return
		}
		fn := a.QueueDBTasks[0]
		a.QueueDBTasks[0] = nil
		a.QueueDBTasks = a.QueueDBTasks[1:]
		a.QueueDBMu.Unlock()
		fn()
	}
}

func (a *app) closeQueueDBWriter() {
	if a.QueueDBCond == nil {
		return
	}
	a.QueueDBMu.Lock()
	if !a.QueueDBClosed {
		a.QueueDBClosed = true
		a.QueueDBCond.Signal()
	}
	a.QueueDBMu.Unlock()
	<-a.QueueDBDone
}

func (a *app) removeQueueItemDB(sid, itemID string) {
	if sid == "" || a.Store == nil {
		return
	}
	store, update := a.Store, a.Update
	a.submitQueueDB(func() {
		if err := store.RemoveQueueItem(context.Background(), sid, itemID); err != nil && update != nil {
			update(func() { a.PushToast(ui.Toast{Title: locales.AppQueueWriteFailedToast(err.Error()), Type: "error"}) })
		}
	})
}

func (a *app) persistQueueItem(view *state.SessionView, item session.QueueItem, prependSteps int) {
	if view.Id == "" || a.Store == nil {
		return
	}
	store, update, sid := a.Store, a.Update, view.Id
	a.submitQueueDB(func() {
		var (
			saved session.QueueItem
			err   error
		)
		if item.Steered {
			saved, err = store.PushSteered(context.Background(), sid, item)
		} else {
			saved, err = store.Enqueue(context.Background(), sid, item)
			if err == nil && prependSteps > 0 {
				err = store.MoveQueueItem(context.Background(), sid, saved.ID, -prependSteps)
			}
		}
		if update == nil {
			return
		}
		update(func() {
			if err != nil {
				a.PushToast(ui.Toast{Title: locales.AppQueueWriteFailedToast(err.Error()), Type: "error"})
				return
			}
			for i := range view.Queue {
				if view.Queue[i].ID == item.ID {
					// 仅回填元数据，不整结构体覆盖，避免覆盖期间用户提升的 Steered 标记。
					if saved.ID != "" {
						view.Queue[i].ID = saved.ID
					}
					if saved.CreatedAt != 0 {
						view.Queue[i].CreatedAt = saved.CreatedAt
					}
					break
				}
			}
		})
	})
}
