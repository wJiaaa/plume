// engines.go 实现外部执行引擎中心 EngineHub：将声明 engines 的 v2.1 插件聚合为只读 ProviderConfig、
// 同步接入本体 providers.Registry、提供供应商到 (pluginID, engineID) 解析及回合执行/追加/取消转发。
package extproviders

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/llm"
	"plume/internal/core/providers"
)

const (
	defaultEngineModelsTimeout = 15 * time.Second
	engineSourcePrefix         = "engine:"
	enginePlaceholderBaseURL   = "https://plugin-engine.local"
)

// EngineInvoker 是外部执行引擎 RPC 的解耦后端接口（与 pluginhost.Host 签名精确对齐）。
type EngineInvoker interface {
	ListEngineModels(ctx context.Context, pluginID string, req pluginapi.EngineModelsRequest) (pluginapi.EngineModelsResponse, error)
	StartEngineTurn(ctx context.Context, pluginID string, req pluginapi.EngineTurnRequest, onEvent func(pluginapi.EngineTurnEvent)) (pluginapi.EngineTurnResult, error)
	SteerEngineTurn(ctx context.Context, pluginID string, req pluginapi.EngineTurnSteerRequest) (pluginapi.EngineTurnSteerResponse, error)
	CancelEngineTurn(pluginID string, body pluginapi.EngineTurnCancelBody) error
}

// EngineProviderID 为指定插件及其声明的引擎生成全局唯一且满足 ^[a-z0-9][a-z0-9-]*$ 的托管供应商 ID。
func EngineProviderID(pluginID, engineID string) string {
	return "eng-" + slugifyEnginePart(pluginID, "plugin") + "-" + slugifyEnginePart(engineID, "engine")
}

type engineTarget struct{ pluginID, engineID string }

var _ providers.ProviderSource = (*pluginEngineSource)(nil)

type pluginEngineSource struct {
	pluginID string
	hub      *EngineHub
}

func (s *pluginEngineSource) ID() string { return engineSourcePrefix + s.pluginID }
func (s *pluginEngineSource) List() ([]llm.ProviderConfig, error) {
	return s.hub.listPluginProviders(context.Background(), s.pluginID)
}
func (s *pluginEngineSource) Save(llm.ProviderConfig) error               { return providers.ErrReadOnlyConnection }
func (s *pluginEngineSource) Remove(string) error                         { return providers.ErrReadOnlyConnection }
func (s *pluginEngineSource) OnFailure(string, llm.Failure) (bool, error) { return false, nil }

// EngineHub 统一管理声明 engines 的外部插件：动态同步 providers.Registry、解析路由并转发回合调用。
// 严格锁序：regOpMu → providers.Registry.writeMu → mu，绝不持 mu 回调 Registry 以防死锁。
type EngineHub struct {
	invoker        EngineInvoker
	regOpMu        sync.Mutex
	mu             sync.RWMutex
	registry       *providers.Registry
	decls          map[string][]pluginapi.EngineDecl
	order          []string
	byProvider     map[string]engineTarget
	commandsByProv map[string][]pluginapi.EngineSlashCommand
	cwdCache       *cwdCommandCache
	baseCtx        context.Context
	listTimeout    time.Duration
	changedHub
	cwdChanged changedHub
}

// NewEngineHub 创建外部执行引擎中心；registry 可为 nil（支持后续经 BindRegistry 延迟绑定）。
func NewEngineHub(registry *providers.Registry, invoker EngineInvoker) *EngineHub {
	return &EngineHub{
		invoker: invoker, registry: registry, listTimeout: defaultEngineModelsTimeout,
		decls: make(map[string][]pluginapi.EngineDecl), byProvider: make(map[string]engineTarget),
		commandsByProv: make(map[string][]pluginapi.EngineSlashCommand), cwdCache: newCWDCommandCache(),
	}
}

// SetListTimeout 调整查询单个插件引擎模型列表的超时预算（<= 0 恢复默认 15s）。
func (h *EngineHub) SetListTimeout(d time.Duration) {
	if h != nil {
		h.mu.Lock()
		h.listTimeout = cmp.Or(max(d, 0), defaultEngineModelsTimeout)
		h.mu.Unlock()
	}
}

// BindRegistry 绑定或切换本体 providers.Registry，并将已注册的全部引擎插件源同步注册进去。
func (h *EngineHub) BindRegistry(reg *providers.Registry) {
	if h == nil {
		return
	}
	h.regOpMu.Lock()
	defer h.regOpMu.Unlock()
	h.mu.Lock()
	oldReg := h.registry
	if oldReg == reg {
		h.mu.Unlock()
		return
	}
	h.registry = reg
	pids := slices.Clone(h.order)
	h.mu.Unlock()
	for _, pid := range pids {
		if oldReg != nil {
			_, _ = oldReg.UnregisterSource(engineSourcePrefix + pid) // 切换绑定时从旧表摘除
		}
		if reg != nil {
			_ = reg.RegisterSource(&pluginEngineSource{pluginID: pid, hub: h}) // 单源异常已记录于 Registry.Warnings
		}
	}
}

// SyncPluginEngines 同步单个已启用插件声明的引擎列表；声明未变化时返回 changed=false 且不触发冗余 RPC。
func (h *EngineHub) SyncPluginEngines(pluginID string, decls []pluginapi.EngineDecl) (bool, error) {
	if h == nil {
		return false, pluginapi.NewError(pluginapi.CodeProcessExited, "engine hub unavailable")
	}
	if pid := strings.TrimSpace(pluginID); pid != "" {
		return h.setPluginDecls(pid, normalizeEngineDecls(decls))
	}
	return false, pluginapi.NewError(pluginapi.CodeInvalidArgument, "plugin id is required")
}

// RemovePlugin 停用或注销指定插件名下全部引擎，并立即从已绑定的 providers.Registry 中移除。
func (h *EngineHub) RemovePlugin(pluginID string) (bool, error) {
	if pid := strings.TrimSpace(pluginID); h != nil && pid != "" {
		return h.setPluginDecls(pid, nil)
	}
	return false, nil
}

func (h *EngineHub) setPluginDecls(pid string, clean []pluginapi.EngineDecl) (bool, error) {
	h.regOpMu.Lock()
	defer h.regOpMu.Unlock()
	h.mu.Lock()
	prev, existed := h.decls[pid]
	if (len(clean) == 0 && !existed) || (len(clean) > 0 && existed && slices.EqualFunc(prev, clean, pluginapi.EngineDecl.Equal)) {
		h.mu.Unlock()
		return false, nil
	}
	if len(clean) == 0 {
		delete(h.decls, pid)
		h.order = slices.DeleteFunc(h.order, func(id string) bool { return id == pid })
	} else {
		if !existed {
			h.order = append(h.order, pid)
		}
		h.decls[pid] = clean
	}
	idx := make(map[string]engineTarget)
	for _, id := range h.order {
		for _, d := range h.decls[id] {
			if provID := EngineProviderID(id, d.ID); idx[provID] == (engineTarget{}) {
				idx[provID] = engineTarget{pluginID: id, engineID: d.ID}
			}
		}
	}
	h.byProvider = idx
	maps.DeleteFunc(h.commandsByProv, func(k string, _ []pluginapi.EngineSlashCommand) bool { _, ok := idx[k]; return !ok })
	prefixes := providerPrefixesFromDecls(pid, prev, clean)
	reg, cache := h.registry, h.cwdCache
	h.mu.Unlock()
	cache.invalidatePrefixes(prefixes)
	if reg == nil {
		return true, nil
	}
	if len(clean) == 0 {
		_, err := reg.UnregisterSource(engineSourcePrefix + pid)
		return true, err
	}
	return true, reg.RegisterSource(&pluginEngineSource{pluginID: pid, hub: h})
}

// ResolveProvider 将外部引擎供应商 ID（及可选 ManagedBy 提示）解析为精确的 (pluginID, engineID)。
func (h *EngineHub) ResolveProvider(providerID, managedBy string) (pluginID, engineID string, ok bool) {
	if h == nil {
		return "", "", false
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	if tgt, exists := h.byProvider[strings.TrimSpace(providerID)]; exists {
		return tgt.pluginID, tgt.engineID, true
	}
	if mb := strings.TrimPrefix(strings.TrimSpace(managedBy), engineSourcePrefix); mb != "" && len(h.decls[mb]) == 1 {
		return mb, h.decls[mb][0].ID, true
	}
	return "", "", false
}

// Commands 返回指定外部引擎供应商最近一次同步缓存的斜杠命令快照。
func (h *EngineHub) Commands(providerID, managedBy string) []pluginapi.EngineSlashCommand {
	if pid, eid, ok := h.ResolveProvider(providerID, managedBy); ok {
		h.mu.RLock()
		defer h.mu.RUnlock()
		return slices.Clone(h.commandsByProv[EngineProviderID(pid, eid)])
	}
	return nil
}

// ListEngineProviders 并发查询全部已注册引擎插件的模型列表并聚合为只读 ProviderConfig，单插件失败自动隔离降级。
func (h *EngineHub) ListEngineProviders(ctx context.Context) []llm.ProviderConfig {
	if h == nil {
		return nil
	}
	h.mu.RLock()
	pids := slices.Clone(h.order)
	h.mu.RUnlock()
	buckets := make([][]llm.ProviderConfig, len(pids))
	var wg sync.WaitGroup
	for i, pid := range pids {
		wg.Go(func() { buckets[i], _ = h.listPluginProviders(ctx, pid) })
	}
	wg.Wait()
	out, seen := []llm.ProviderConfig(nil), make(map[string]bool)
	for _, items := range buckets {
		for _, item := range items {
			if !seen[item.ID] {
				seen[item.ID], out = true, append(out, item)
			}
		}
	}
	return out
}

// OnProviderChanged 响应插件推送的 provider.changed 通知，刷新已绑定 Registry 并派发宿主变更回调。
func (h *EngineHub) OnProviderChanged(pluginID string) {
	if pid := strings.TrimSpace(pluginID); h != nil && pid != "" {
		h.mu.RLock()
		decls, ok := h.decls[pid]
		reg, cache := h.registry, h.cwdCache
		h.mu.RUnlock()
		if ok {
			cache.invalidatePrefixes(providerPrefixesFromDecls(pid, decls))
			if reg != nil {
				_, _ = reg.Reload() // 尽力刷新合并视图，单源加载异常由 Registry.Warnings 留痕
			}
			h.emit(pid)
		}
	}
}

// RefreshAll 统一刷新已绑定的 providers.Registry 并向所有已注册引擎插件派发变更通知，返回本次刷新的插件 ID 列表。
func (h *EngineHub) RefreshAll() []string {
	if h == nil {
		return nil
	}
	h.mu.RLock()
	pids, reg, cache := slices.Clone(h.order), h.registry, h.cwdCache
	h.mu.RUnlock()
	if len(pids) == 0 {
		return nil
	}
	cache.invalidateAll()
	if reg != nil {
		_, _ = reg.Reload() // 尽力刷新合并视图，单源加载异常由 Registry.Warnings 留痕
	}
	for _, pid := range pids {
		h.emit(pid)
	}
	return pids
}

// RunTurn 将外部引擎流式回合请求转发至执行后端。
func (h *EngineHub) RunTurn(ctx context.Context, pluginID string, req pluginapi.EngineTurnRequest, onEvent func(pluginapi.EngineTurnEvent)) (pluginapi.EngineTurnResult, error) {
	callCtx, pid, err := h.prepareCall(ctx, pluginID)
	if err != nil {
		return pluginapi.EngineTurnResult{}, err
	}
	return h.invoker.StartEngineTurn(callCtx, pid, req, onEvent)
}

// SteerTurn 向运行中的外部引擎回合追加指令。
func (h *EngineHub) SteerTurn(ctx context.Context, pluginID string, req pluginapi.EngineTurnSteerRequest) (pluginapi.EngineTurnSteerResponse, error) {
	callCtx, pid, err := h.prepareCall(ctx, pluginID)
	if err != nil {
		return pluginapi.EngineTurnSteerResponse{}, err
	}
	return h.invoker.SteerEngineTurn(callCtx, pid, req)
}

// CancelTurn 请求中止指定插件的活跃引擎回合。
func (h *EngineHub) CancelTurn(pluginID string, body pluginapi.EngineTurnCancelBody) error {
	_, pid, err := h.prepareCall(nil, pluginID)
	if err != nil {
		return err
	}
	return h.invoker.CancelEngineTurn(pid, body)
}

func (h *EngineHub) prepareCall(ctx context.Context, pluginID string) (context.Context, string, error) {
	if h == nil || h.invoker == nil {
		return nil, "", pluginapi.NewError(pluginapi.CodeProcessExited, "engine invoker unavailable")
	}
	if pid := strings.TrimSpace(pluginID); pid != "" {
		return cmp.Or(ctx, context.Background()), pid, nil
	}
	return nil, "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "plugin id is required")
}

func (h *EngineHub) listPluginProviders(ctx context.Context, pluginID string) ([]llm.ProviderConfig, error) {
	callBase, pid, err := h.prepareCall(ctx, pluginID)
	if err != nil {
		return nil, err
	}
	h.mu.RLock()
	decls, timeout := slices.Clone(h.decls[pid]), h.listTimeout
	h.mu.RUnlock()
	if len(decls) == 0 {
		return nil, nil
	}
	callCtx, cancel := context.WithTimeout(callBase, timeout)
	defer cancel()
	resp, err := h.invoker.ListEngineModels(callCtx, pid, pluginapi.EngineModelsRequest{})
	if err != nil {
		return nil, err
	}
	singleID := ""
	if len(decls) == 1 {
		singleID = decls[0].ID
	}
	byEngine, seen := make(map[string][]llm.ProviderModel, len(decls)), make(map[string]bool, len(resp.Models))
	for _, m := range resp.Models {
		eid := cmp.Or(strings.TrimSpace(m.EngineID), singleID)
		if pm, ok := engineModelToProviderModel(m); ok && eid != "" && !seen[eid+"\x00"+pm.ModelID] {
			seen[eid+"\x00"+pm.ModelID], byEngine[eid] = true, append(byEngine[eid], pm)
		}
	}
	byCmds, seenCmd := make(map[string][]pluginapi.EngineSlashCommand, len(decls)), make(map[string]bool, len(resp.Commands))
	for _, c := range resp.Commands {
		eid, name := cmp.Or(strings.TrimSpace(c.EngineID), singleID), strings.TrimPrefix(strings.TrimSpace(c.Name), "/")
		if key := eid + "\x00" + strings.ToLower(name); eid != "" && name != "" && !seenCmd[key] && len(byCmds[eid]) < pluginapi.MaxEngineSlashCommands {
			seenCmd[key], byCmds[eid] = true, append(byCmds[eid], pluginapi.EngineSlashCommand{EngineID: eid, Name: name, Description: strings.TrimSpace(c.Description), ArgumentHint: strings.TrimSpace(c.ArgumentHint)})
		}
	}
	out := make([]llm.ProviderConfig, 0, len(decls))
	h.mu.Lock()
	for _, decl := range decls {
		provID := EngineProviderID(pid, decl.ID)
		if h.byProvider[provID].pluginID == pid {
			delete(h.commandsByProv, provID)
			if cmds := byCmds[decl.ID]; len(cmds) > 0 {
				h.commandsByProv[provID] = cmds
			}
		}
		if models := byEngine[decl.ID]; len(models) > 0 {
			out = append(out, llm.ProviderConfig{
				ID: provID, Name: cmp.Or(strings.TrimSpace(decl.DisplayName), decl.ID),
				API: llm.APIOpenAIResponses, BaseURL: enginePlaceholderBaseURL, Enabled: true,
				Models: models, Route: llm.ProviderRoutePluginEngine, ManagedBy: pid, ReadOnlyConnection: true,
			})
		}
	}
	h.mu.Unlock()
	return out, nil
}

func normalizeEngineDecls(raw []pluginapi.EngineDecl) []pluginapi.EngineDecl {
	out, seen := make([]pluginapi.EngineDecl, 0, len(raw)), make(map[string]bool, len(raw))
	for _, d := range raw {
		if id := strings.TrimSpace(d.ID); id != "" && !seen[id] {
			seen[id] = true
			out = append(out, pluginapi.EngineDecl{ID: id, DisplayName: strings.TrimSpace(d.DisplayName), Description: strings.TrimSpace(d.Description)})
		}
	}
	return out
}

func engineModelToProviderModel(m pluginapi.EngineModel) (llm.ProviderModel, bool) {
	mid := strings.TrimSpace(m.ModelID)
	if mid == "" {
		return llm.ProviderModel{}, false
	}
	ctxWin, rawOut := max(m.ContextWindow, 0), cmp.Or(max(m.MaxOutputTokens, 0), llm.DefaultMaxOutputTokens)
	maxOut := min(rawOut, cmp.Or(ctxWin, rawOut))
	pm := llm.ProviderModel{
		ModelID: mid, Name: cmp.Or(strings.TrimSpace(m.Name), mid), ContextWindow: ctxWin, MaxOutputTokens: maxOut,
		SupportsThinking: m.SupportsThinking, SupportsImages: m.SupportsImages, SupportsTools: m.SupportsTools, Pricing: llm.ZeroPricing(),
	}
	if len(m.ThinkingOptions) > 0 {
		opts := make([]llm.ThinkingOption, 0, len(m.ThinkingOptions))
		for _, o := range m.ThinkingOptions {
			if id := strings.TrimSpace(o.ID); id != "" {
				opts = append(opts, llm.ThinkingOption{ID: llm.ThinkingEffort(id), Label: strings.TrimSpace(o.Label), IsDefault: o.IsDefault})
			}
		}
		pm.ThinkingOptions = llm.EncodeThinkingOptions(opts)
	}
	return pm, true
}
