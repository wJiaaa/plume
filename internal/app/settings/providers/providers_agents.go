// providers_agents.go 实现外部智能体引擎模型到 ComposerModel 的单向合成、内置 host_models 能力矩阵以及纯直连 API 模型解析。
package providers

import (
	"context"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

// ExternalEngineModel 描述来自 AgentRegistry 的单条外部智能体引擎模型只读快照（零 extproviders 反向依赖）。
type ExternalEngineModel struct {
	AgentID      string
	PluginID     string
	EngineID     string
	AgentName    string
	Icon         string
	ModelMode    pluginapi.EngineModelMode
	Capabilities pluginapi.EngineCapabilities
	NativeTools  []string
	Model        llm.ProviderModel
}

// ExternalEngineSource 由壳层注入，解耦 AgentRegistry，提供非阻塞缓存快照与后台单飞预热。
type ExternalEngineSource struct {
	CatalogVersion func() uint64
	RegistryGen    func() uint64
	Snapshot       func() (models []ExternalEngineModel, hasUnloaded bool)
	WarmupAll      func()

	warmupInFlight atomic.Bool
	lastWarmedVer  atomic.Uint64
}

func (s *ExternalEngineSource) warmupKey() uint64 {
	// 注入 RegistryGen 时仅跟踪外部引擎注册表的代际变化，避免无关插件的 CatalogVersion 波动反复触发全量预热。
	if s.RegistryGen != nil {
		return s.RegistryGen() + 1
	}
	if s.CatalogVersion != nil {
		return s.CatalogVersion() + 1
	}
	return 1
}

func buildDirectProviderComposerModels(list []llm.ProviderConfig, hostCaps pluginapi.EngineCapabilities, hostTools []string) []pane.ComposerModel {
	var out []pane.ComposerModel
	for _, p := range list {
		if !p.Enabled {
			continue
		}
		for _, m := range p.Models {
			if llm.IsImageModel(m) {
				continue
			}
			display := m.Name
			if display == "" {
				display = m.ModelID
			}
			out = append(out, pane.ComposerModel{
				Id:               p.ID + "/" + m.ModelID,
				ProviderID:       p.ID,
				ModelID:          m.ModelID,
				Name:             display,
				Provider:         p.Name,
				Window:           kit.FormatWindow(m.ContextWindow),
				ContextTokens:    m.ContextWindow,
				Api:              p.API,
				BaseURL:          p.BaseURL,
				ApiKey:           p.APIKey,
				MaxOutputTokens:  m.MaxOutputTokens,
				SupportsThinking: m.SupportsThinking,
				ThinkingOptions:  llm.ModelThinkingOptions(p.BaseURL, m.ModelID, m.SupportsThinking, m.ThinkingOptions),
				SupportsFastMode: llm.SupportsFastMode(p, m),
				SupportsImages:   m.SupportsImages,
				SupportsTools:    m.SupportsTools,
				Route:            p.Route,
				ManagedBy:        p.ManagedBy,
				EngineModelMode:  pluginapi.EngineModelModeHostModels,
				EngineCaps:       hostCaps,
				NativeTools:      slices.Clone(hostTools),
			})
		}
	}
	return out
}

func (a *view) collectExternalEngineModels() (models []pane.ComposerModel, pending bool) {
	if a.host == nil || a.host.ExternalEngines == nil || a.host.ExternalEngines.Snapshot == nil {
		return nil, true
	}
	src := a.host.ExternalEngines
	raw, hasUnloaded := src.Snapshot()
	pending = hasUnloaded || src.warmupInFlight.Load()
	if hasUnloaded && src.WarmupAll != nil {
		ver := src.warmupKey()
		rt := a.app.RT
		if rt != nil && rt.HasDispatch() {
			if src.lastWarmedVer.Load() != ver && src.warmupInFlight.CompareAndSwap(false, true) {
				src.lastWarmedVer.Store(ver)
				pending = true
				warmupFn := src.WarmupAll
				inFlight := &src.warmupInFlight
				rt.Spawn(func() {
					func() {
						defer inFlight.Store(false)
						warmupFn()
					}()
					rt.Dispatch(func() {
						a.rebuildModels()
						a.app.PluginsSignals().BumpEngineModels()
					})
				})
			}
		} else if src.lastWarmedVer.Load() != ver {
			src.lastWarmedVer.Store(ver)
			src.WarmupAll()
			raw, hasUnloaded = src.Snapshot()
			pending = hasUnloaded
		}
	}
	if len(raw) == 0 {
		return nil, pending
	}
	out := make([]pane.ComposerModel, 0, len(raw))
	for _, em := range raw {
		if cm, ok := composerModelFromExternalEngine(em); ok {
			out = append(out, cm)
		}
	}
	return out, pending
}

func composerModelFromExternalEngine(em ExternalEngineModel) (pane.ComposerModel, bool) {
	agentID := strings.TrimSpace(em.AgentID)
	modelID := strings.TrimSpace(em.Model.ModelID)
	if agentID == "" || modelID == "" || llm.IsImageModel(em.Model) {
		return pane.ComposerModel{}, false
	}
	mode := em.ModelMode
	if mode == "" {
		mode = pluginapi.EngineModelModeOwnModels
	}
	if mode == pluginapi.EngineModelModeHostModels {
		return pane.ComposerModel{}, false
	}
	display := strings.TrimSpace(em.Model.Name)
	if display == "" {
		display = modelID
	}
	providerName := strings.TrimSpace(em.AgentName)
	if providerName == "" {
		providerName = agentID
	}
	pluginID := strings.TrimSpace(em.PluginID)
	return pane.ComposerModel{
		Id:               agentID + "/" + modelID,
		ProviderID:       agentID,
		ModelID:          modelID,
		Name:             display,
		Provider:         providerName,
		Window:           kit.FormatWindow(em.Model.ContextWindow),
		ContextTokens:    em.Model.ContextWindow,
		MaxOutputTokens:  em.Model.MaxOutputTokens,
		SupportsThinking: em.Model.SupportsThinking,
		ThinkingOptions:  llm.ModelThinkingOptions("", modelID, em.Model.SupportsThinking, em.Model.ThinkingOptions),
		SupportsImages:   em.Model.SupportsImages,
		SupportsTools:    em.Model.SupportsTools,
		ManagedBy:        pluginID,
		AgentID:          agentID,
		PluginID:         pluginID,
		EngineModelMode:  mode,
		EngineCaps:       em.Capabilities,
		EngineIcon:       strings.TrimSpace(em.Icon),
		NativeTools:      slices.Clone(em.NativeTools),
	}, true
}

func pickDirectAPITurnModel(a *state.App, want string) (pane.ComposerModel, bool) {
	models := a.Models()
	w := strings.TrimSpace(want)
	if w != "" {
		for _, c := range models {
			if c.Id == w && c.EngineMeta().CanDirectAPI() {
				return c, true
			}
		}
		for _, c := range models {
			if c.ModelID == w && c.EngineMeta().CanDirectAPI() {
				return c, true
			}
		}
		return pane.ComposerModel{}, false
	}
	if active, ok := a.ActiveModel(); ok && active.Id != "" && active.EngineMeta().CanDirectAPI() {
		return active, true
	}
	for _, c := range models {
		if c.Id != "" && c.EngineMeta().CanDirectAPI() {
			return c, true
		}
	}
	return pane.ComposerModel{}, false
}

// OnExternalEnginesChanged 在外部 AgentRegistry 目录变更后于主线程重建模型列表并通知插件界面刷新。
func OnExternalEnginesChanged(a *state.App, h *Host) {
	if a == nil {
		return
	}
	RebuildModels(a, h)
	a.PluginsSignals().BumpEngineModels()
}

// FinishExternalEngineProbe 在主线程收尾单次外部引擎 Force:true 探测，成功时重建模型目录并提示，失败时绝不吞错直接弹错误 Toast。
func FinishExternalEngineProbe(a *state.App, h *Host, name string, count int, err error) {
	if a == nil {
		return
	}
	if err != nil {
		a.PushToast(ui.Toast{Title: locales.SettingsPluginsEngineProbeFailed(name, err.Error()), Type: "error"})
	} else {
		RebuildModels(a, h)
		a.PushToast(ui.Toast{Title: locales.SettingsPluginsEngineProbeSuccess(name, count), Type: "success"})
	}
	a.PluginsSignals().BumpEngineModels()
}

// NewExternalEngineProbeAction 构造主线程安全的外部引擎强刷探测（Force:true）回调：
// 主线程采样会话 CWD -> 后台协程调用 probe -> Dispatch 回主线程重建模型并反馈 Toast -> 回调 onDone。
func NewExternalEngineProbeAction(
	a *state.App, h *Host, name string,
	probe func(ctx context.Context, cwd string) (int, error),
) func(onDone func(error)) {
	return func(onDone func(error)) {
		if a == nil || probe == nil {
			if onDone != nil {
				onDone(nil)
			}
			return
		}
		cwd := a.CurrentSessionCWD()
		finish := func(count int, err error) {
			FinishExternalEngineProbe(a, h, name, count, err)
			if onDone != nil {
				onDone(err)
			}
		}
		rt := a.RT
		lifeCtx := context.Background()
		if rt != nil && rt.LifeCtx != nil {
			lifeCtx = rt.LifeCtx
		}
		if rt != nil && rt.HasDispatch() {
			rt.Spawn(func() {
				count, err := probe(lifeCtx, cwd)
				rt.Dispatch(func() { finish(count, err) })
			})
			return
		}
		count, err := probe(lifeCtx, cwd)
		finish(count, err)
	}
}

// FormatCapextModels 将当前模型菜单目录格式化为 capext model.list 所需的只读 JSON 映射列表。
func FormatCapextModels(models []pane.ComposerModel) []map[string]any {
	out := make([]map[string]any, 0, len(models))
	for _, m := range models {
		item := map[string]any{
			"id": m.Id, "providerId": m.ProviderID, "modelId": m.ModelID,
			"name": m.Name, "provider": m.Provider, "window": m.Window,
			"contextTokens": m.ContextTokens, "supportsThinking": m.SupportsThinking,
			"supportsImages": m.SupportsImages, "supportsTools": m.SupportsTools,
			"imageOutput":      m.ImageOutput,
			"isExternalEngine": m.EngineMeta().IsExternalEngine(),
		}
		if aid := strings.TrimSpace(m.AgentID); aid != "" {
			item["agentId"] = aid
		}
		out = append(out, item)
	}
	return out
}
