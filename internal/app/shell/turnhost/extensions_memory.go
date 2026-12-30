// extensions_memory.go 实现空闲 5 分钟自动记忆总结的生产 SessionSource/Summarizer 适配器与记忆文件有界只读预读。
package turnhost

import (
	"cmp"
	"context"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	chatfilelink "plume/internal/app/chat/filelink"
	"plume/internal/app/shell/turnhost/marketops"
	sidebarext "plume/internal/app/sidebar/extensions"
	"plume/internal/app/state"
	stateext "plume/internal/app/state/extensions"
	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent"
	"plume/internal/core/commands"
	coremarket "plume/internal/core/commands/market"
	"plume/internal/core/commands/memory"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/infra/locales"
	pluginruntime "plume/internal/plugin/runtime"
)

// LocalInspectInfo 转发 marketops.LocalInspectInfo，供 shell 装配 InspectLocalDir 而不越界直引 marketops。
type LocalInspectInfo = marketops.LocalInspectInfo

// PluginDetailInfo 转发 sidebarext.PluginDetailInfo，供 shell 装配 PluginDetailMeta 而不越界直引 sidebar/extensions。
type PluginDetailInfo = sidebarext.PluginDetailInfo

// InstalledPluginMeta 转发 stateext.InstalledPluginMeta，供 shell 装配目录快照元数据而不越界直引 state/extensions。
type InstalledPluginMeta = stateext.InstalledPluginMeta

// PluginServiceConflict 转发 stateext.PluginServiceConflict，供 shell 透传跨插件命名服务冲突快照。
type PluginServiceConflict = stateext.PluginServiceConflict

// SessionOps 封装 turnhost 对会话导航、压缩进度与记忆文档预览入口的回调依赖（6 字段）。
type SessionOps struct {
	FileLink                *chatfilelink.Host
	ApplyCompactionProgress func(
		sv *state.SessionView,
		stage string,
		manual bool,
		via, reason string,
		attempt int,
		errText string,
		beforeMsgs, afterMsgs int,
		run *session.CompactionRun,
	)
	InvalidateAutocompleteCaches func()
	OpenMemoryDocumentPreview    func(sessionID, docID, name string, raw []byte) error
	OpenSession                  func(id string)
	ReloadSessions               func()
}

// TurnOps 封装 turnhost 构造模型、一次性文本生成、投递消息与管家控制回调（7 字段）。
type TurnOps struct {
	CreateTurnModel               func(m pane.ComposerModel) agent.Model
	RunOneshotText                func(ctx context.Context, model pane.ComposerModel, sessionID, cwd, systemPrompt, userPrompt string) (string, pluginapi.EngineTurnUsage, error)
	ResolveComposerModelPricing   func(m pane.ComposerModel) *llm.ModelPricing
	SendMessageToViewWithDelivery func(
		v *state.SessionView,
		allowCreate bool,
		raw string,
		atts []pane.PendingAttachment,
		qs []pane.DraftQuote,
		deliver commands.Delivery,
		later bool,
	) bool
	LiveHub                    func() *pluginruntime.SessionLiveHub
	ClaimSteward               func(pluginID string) error
	StopSteward                func()
	CancelApproval             func(id string)
	OnSessionPermissionApplied func(sessionID string)
}

// WorkspaceOps 封装 turnhost 刷新工作区面板、交付审核面板、外链预览与广播文件变更回调（6 字段）。
type WorkspaceOps struct {
	OpenURL                   func(rawURL, sessionID string, forceExternal bool) error
	SyncOpenPanelsWorkspace   func(force bool)
	SyncPopoutPanelsForCWD    func(cleanScope string)
	SetDeliveryReviewUndoing  func(sessionID, turnKey string, undoing bool)
	SyncDeliveryReviewSummary func(sessionID, turnKey string, sum filechanges.Summary, undoing bool)
	OnWorkspaceMutated        func(cwd string, paths ...string)
}

// ExtensionOps 封装 turnhost 对外部插件目录扫描、启停、工具常驻直曝、元数据、卸载与槽位查询的回调（14 字段）。
type ExtensionOps struct {
	RefreshPlugins        func(ctx context.Context) error
	InspectLocalDir       func(dir string) (marketops.LocalInspectInfo, error)
	PluginDetailMeta      func(pluginID string) (sidebarext.PluginDetailInfo, bool)
	InstalledPluginMeta   func() map[string]stateext.InstalledPluginMeta
	SetPluginEnabled      func(pluginID string, enabled bool) error
	SetPluginToolsPinned  func(pluginID string, pinned bool) error
	SetExternalMCPGranted func(pluginID string, granted bool) error
	OnPluginUninstalled   func(pluginID string)
	OpenPluginSettings    func(pluginID string)
	HasPluginSettings     func(pluginID string) bool
	BuildPluginSettings   func(pluginID string)
	CanOpenPluginEntry    func(pluginID string) bool
	OpenPluginEntry       func(pluginID string) bool
	CleanupRequestCard    func(requestID string)
}

// Host 组合 turnhost 包所需的四个正交跨业务域子契约、扩展中心交互状态及主线程快照缓存，取代隐式 state.Bus 与 any 缓存访问。
type Host struct {
	SessionOps
	TurnOps
	WorkspaceOps
	ExtensionOps

	// extensionsHub 由 UI 主线程独占访问，承载扩展中心（技能/连接器/插件市场）的页签、搜索、弹窗与 OAuth 在途状态。
	extensionsHub stateext.HubState
	// extHubCache 归属 UI 主线程独占的扩展中心 2s TTL 快照缓存，通过包级 extHubCacheGen 原子世代号响应失效。
	extHubCache *extensionsHubSnapshot
	// extHubIconGen 记录最近一次同步清理图标负缓存与本地 file: 图标缓存时对应的 extHubCacheGen。
	extHubIconGen uint64
}

// ExtensionsHub 返回由 Host 独占的扩展中心交互状态；nil 接收者返回 nil。
func (h *Host) ExtensionsHub() *stateext.HubState {
	if h == nil {
		return nil
	}
	return &h.extensionsHub
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

type storeSessionSource struct{ rt *state.Runtime }

func newStoreSessionSource(rt *state.Runtime) memory.SessionSource {
	if rt == nil {
		return nil
	}
	return &storeSessionSource{rt: rt}
}

func (src *storeSessionSource) ListEndedSessions(ctx context.Context) ([]memory.EndedSession, error) {
	if src == nil || src.rt == nil || src.rt.Data.Store == nil {
		return nil, nil
	}
	summaries, err := src.rt.Data.Store.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]memory.EndedSession, 0, len(summaries))
	for _, sum := range summaries {
		if sum.ID == "" || sum.Archived {
			continue
		}
		running := src.rt.Agent != nil && string(src.rt.Agent.DeliveryBus().State(sum.ID)) == "running"
		cwd := strings.TrimSpace(sum.CWD)
		if cwd == "" && src.rt.Ext.ExtBundle != nil {
			cwd = src.rt.Ext.ExtBundle.SessionCWD(sum.ID)
		}
		entry := memory.EndedSession{
			ID: sum.ID, CWD: cwd, SkipAutoSummary: sum.IsChild() || sum.SessionKind() == session.SessionKindStandalone || sum.IsolatedContext,
			IsRunning: running, EndedAt: time.UnixMilli(sum.UpdatedAt),
		}
		if !running {
			if msgs, mErr := src.rt.Data.Store.Messages(ctx, sum.ID); mErr == nil && len(msgs) > 0 {
				entry.Messages = convertToTranscriptMessages(msgs)
			}
		}
		out = append(out, entry)
	}
	return out, nil
}

func convertToTranscriptMessages(msgs []llm.Message) []memory.TranscriptMessage {
	out := make([]memory.TranscriptMessage, 0, len(msgs))
	for _, m := range msgs {
		if m.Role != llm.RoleUser && m.Role != llm.RoleAssistant {
			continue
		}
		blocks := make([]memory.TranscriptBlock, 0, len(m.Content))
		for _, blk := range m.Content {
			blocks = append(blocks, memory.TranscriptBlock{Type: blk.Type, Text: blk.Text})
		}
		out = append(out, memory.TranscriptMessage{Role: string(m.Role), Synthetic: m.Synthetic, Blocks: blocks})
	}
	return out
}

type appMemorySummarizer struct {
	s *state.App
	h *Host
}

func newAppMemorySummarizer(s *state.App, h *Host) memory.Summarizer {
	if s == nil {
		return nil
	}
	return &appMemorySummarizer{s: s, h: h}
}

type memorySummarizeTarget struct {
	cap         stateext.MemorySummarizeCapability
	cfg         pane.ComposerModel
	directModel agent.Model
	pricing     *llm.ModelPricing
	sessionID   string
}

// ResolveMemorySummarizeCapability 在主线程按三级能力链路计算当前 MEMORY.md 整理的可用性并同步到 MemoryPreview 状态。
func ResolveMemorySummarizeCapability(s *state.App, h *Host, preferredID string) stateext.MemorySummarizeCapability {
	target := resolveMemorySummarizeTargetOnUI(s, h, preferredID)
	if s != nil {
		s.AgentRuntime.MemoryPreview.SyncSummarizeCapability(target.cap)
	}
	return target.cap
}

func (sum *appMemorySummarizer) Summarize(ctx context.Context, req memory.SummarizeRequest) (memory.SummarizeResult, error) {
	if sum == nil || sum.s == nil {
		return memory.SummarizeResult{Incomplete: true}, nil
	}
	target := resolveMemorySummarizeTarget(sum.s, sum.h, ctx, req.Model)
	if !target.cap.CanSummarize() {
		// 第三级（无直连模型且当前外部引擎不支持 oneshot）安全返回 Incomplete，绝不误调外部引擎或冲毁 MEMORY.md。
		return memory.SummarizeResult{Incomplete: true}, nil
	}
	reqCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	sysPrompt, userPrompt := marketops.BuildMemorySummarizePrompts(req.ExistingMemory, req.LearnedMemory, req.Transcripts)
	spendSID := resolveMemorySpendSessionID(req.SessionIDs, target.sessionID)
	var ag *agent.Kernel
	if sum.s.RT != nil {
		ag = sum.s.RT.Agent
	}
	if target.cap.Tier == stateext.MemorySummarizeTierOneshot {
		return sum.summarizeViaOneshot(reqCtx, ag, target, spendSID, req.CanonicalProject, sysPrompt, userPrompt)
	}
	history := []llm.Message{{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: userPrompt}}, Timestamp: time.Now().UnixMilli()}}
	var (
		reply llm.Message
		err   error
	)
	if rich, ok := target.directModel.(agent.RichModel); ok {
		noRetry := llm.NoRetryPolicy()
		opts := llm.StreamOptions{
			System:    llm.SingleSystemSegment("memory_summarize", sysPrompt),
			Thinking:  llm.ThinkingOff,
			MaxTokens: 2048,
			Retry:     &noRetry,
			SessionID: spendSID,
		}
		reply, err = rich.StreamWithOptions(reqCtx, history, opts, llm.StreamCallbacks{})
	} else {
		history[0].Content[0].Text = sysPrompt + "\n\n" + userPrompt
		reply, err = target.directModel.Stream(reqCtx, history, func(string) {})
	}
	if ag != nil && reply.Usage != nil && spendSID != "" {
		if spendErr := ag.RecordSpend(reqCtx, agent.SpendRecordFromReply(spendSID, target.cfg.ProviderID, target.cfg.ModelID, target.pricing, reply)); spendErr != nil {
			log.Printf("plume: memory summarize record spend (session=%q) failed: %v", spendSID, spendErr)
		}
	}
	if err != nil {
		return memory.SummarizeResult{Incomplete: true}, err
	}
	truncated := reply.StopReason == llm.StopLength
	return memory.SummarizeResult{
		Content:    strings.TrimSpace(reply.Text()),
		Truncated:  truncated,
		Incomplete: reply.StopReason != "" && reply.StopReason != llm.StopDone && !truncated,
	}, nil
}

func (sum *appMemorySummarizer) summarizeViaOneshot(
	ctx context.Context,
	ag *agent.Kernel,
	target memorySummarizeTarget,
	spendSID, cwd, sysPrompt, userPrompt string,
) (memory.SummarizeResult, error) {
	runOneshot := sum.h.orEmpty().RunOneshotText
	if runOneshot == nil || !target.cfg.EngineMeta().SupportsOneshotText() {
		return memory.SummarizeResult{Incomplete: true}, nil
	}
	startedAt := time.Now().UnixMilli()
	text, usage, err := runOneshot(ctx, target.cfg, spendSID, cwd, sysPrompt, userPrompt)
	recordOneshotSpend(ctx, ag, spendSID, target.cfg, target.pricing, usage, startedAt)
	if sum.s.RT != nil {
		var errText string
		if err != nil {
			errText = err.Error()
		}
		sum.s.RT.PostUI(func() { sum.s.AgentRuntime.MemoryPreview.FinishSummarize(usage, errText) })
	}
	if err != nil {
		return memory.SummarizeResult{Incomplete: true}, err
	}
	if trimmed := strings.TrimSpace(text); trimmed != "" {
		return memory.SummarizeResult{Content: trimmed}, nil
	}
	return memory.SummarizeResult{Incomplete: true}, nil
}

func recordOneshotSpend(
	ctx context.Context,
	ag *agent.Kernel,
	sessionID string,
	cfg pane.ComposerModel,
	pricing *llm.ModelPricing,
	usage pluginapi.EngineTurnUsage,
	startedAt int64,
) {
	if ag == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	if usage.InputTokens+usage.OutputTokens+usage.CacheReadTokens+usage.CacheWriteTokens <= 0 {
		return
	}
	nowMs, turns := time.Now().UnixMilli(), 1
	if err := ag.RecordSpend(ctx, agent.TurnSpendInput{
		Record: session.SpendRecord{
			SessionID:  sessionID,
			Timestamp:  nowMs,
			Provider:   cmp.Or(strings.TrimSpace(cfg.AgentID), strings.TrimSpace(cfg.ProviderID)),
			Model:      cfg.ModelID,
			Input:      max(0, usage.InputTokens),
			Output:     max(0, usage.OutputTokens),
			CacheRead:  max(0, usage.CacheReadTokens),
			CacheWrite: max(0, usage.CacheWriteTokens),
			Turns:      &turns,
		},
		StartedAt:  startedAt,
		FinishedAt: nowMs,
		Pricing:    pricing,
	}); err != nil {
		log.Printf("plume: memory oneshot record spend (session=%q) failed: %v", sessionID, err)
	}
}

func resolveMemorySpendSessionID(sessionIDs []string, fallback string) string {
	for i := len(sessionIDs) - 1; i >= 0; i-- {
		if sid := strings.TrimSpace(sessionIDs[i]); sid != "" {
			return sid
		}
	}
	return strings.TrimSpace(fallback)
}

func resolveMemorySummarizeTarget(s *state.App, h *Host, ctx context.Context, preferredID string) memorySummarizeTarget {
	if s == nil {
		return memorySummarizeTarget{cap: stateext.ResolveMemorySummarizeCapability(false, "", false, "", "", pluginapi.EngineCapabilities{}, false)}
	}
	var target memorySummarizeTarget
	pick := func() {
		target = resolveMemorySummarizeTargetOnUI(s, h, preferredID)
		s.AgentRuntime.MemoryPreview.SyncSummarizeCapability(target.cap)
	}
	if s.RT == nil {
		pick()
		return target
	}
	if !s.RT.CallUI(ctx, pick) {
		return memorySummarizeTarget{cap: stateext.ResolveMemorySummarizeCapability(false, "", false, "", "", pluginapi.EngineCapabilities{}, false)}
	}
	return target
}

func resolveMemorySummarizeTargetOnUI(s *state.App, h *Host, preferredID string) memorySummarizeTarget {
	host := h.orEmpty()
	hasOneshot := host.RunOneshotText != nil
	if s == nil {
		return memorySummarizeTarget{cap: stateext.ResolveMemorySummarizeCapability(false, "", false, "", "", pluginapi.EngineCapabilities{}, hasOneshot)}
	}
	models := s.Models()
	findModel := func(want string) (pane.ComposerModel, bool) {
		if w := strings.TrimSpace(want); w != "" {
			for _, m := range models {
				if m.Id == w || m.ModelID == w {
					return m, true
				}
			}
		}
		return pane.ComposerModel{}, false
	}
	pricingOf := func(m pane.ComposerModel) *llm.ModelPricing {
		if host.ResolveComposerModelPricing == nil {
			return nil
		}
		return host.ResolveComposerModelPricing(m)
	}
	// 第一级：按 preferred -> TitleModel -> Active -> Prefs.Model -> 其余候选 查找可用直连 host_models 模型。
	candidates := make([]pane.ComposerModel, 0, len(models)+4)
	for _, id := range []string{preferredID, s.Prefs.TitleModel()} {
		if m, ok := findModel(id); ok {
			candidates = append(candidates, m)
		}
	}
	if active, ok := s.ActiveModel(); ok {
		candidates = append(candidates, active)
	}
	if m, ok := findModel(s.Prefs.Model()); ok {
		candidates = append(candidates, m)
	}
	candidates = append(candidates, models...)
	for _, m := range candidates {
		if host.CreateTurnModel == nil || !m.EngineMeta().CanDirectAPI() {
			continue
		}
		if tm := host.CreateTurnModel(m); tm != nil {
			capInfo := stateext.ResolveMemorySummarizeCapability(true, cmp.Or(m.Id, m.ModelID), false, "", "", pluginapi.EngineCapabilities{}, hasOneshot)
			return memorySummarizeTarget{cap: capInfo, cfg: m, directModel: tm, pricing: pricingOf(m), sessionID: s.CurrentID}
		}
	}
	// 第二级 / 第三级：无可用直连模型时，仅考察显式指定或当前选中的外部引擎是否声明 OneshotText。
	extCfg, hasExt := pane.ComposerModel{}, false
	if m, ok := findModel(preferredID); ok && m.EngineMeta().IsExternalEngine() {
		extCfg, hasExt = m, true
	} else if active, ok := s.ActiveModel(); ok && active.EngineMeta().IsExternalEngine() {
		extCfg, hasExt = active, true
	}
	agentID := cmp.Or(strings.TrimSpace(extCfg.AgentID), strings.TrimSpace(extCfg.PluginID), strings.TrimSpace(extCfg.ProviderID))
	capInfo := stateext.ResolveMemorySummarizeCapability(false, "", hasExt, cmp.Or(extCfg.Id, extCfg.ModelID), agentID, extCfg.EngineCaps, hasOneshot)
	return memorySummarizeTarget{cap: capInfo, cfg: extCfg, pricing: pricingOf(extCfg), sessionID: s.CurrentID}
}

// collectInstalledPluginMeta 直接从宿主插件目录快照与设置槽位查询汇总元数据。
func collectInstalledPluginMeta(s *state.App, th *Host, sources []coremarket.ResolvedPluginSource) map[string]stateext.InstalledPluginMeta {
	var base map[string]stateext.InstalledPluginMeta
	var hasSettings func(string) bool
	if th != nil {
		if th.InstalledPluginMeta != nil {
			base = th.InstalledPluginMeta()
		}
		hasSettings = th.HasPluginSettings
	}
	return marketops.CollectInstalledPluginMeta(base, sources, hasSettings)
}

func buildPluginHubOps(s *state.App, th *Host, mktDeps marketops.Deps, notify func()) sidebarext.PluginsOpsHost {
	ops := sidebarext.PluginsOpsHost{
		OnInspectLocalDir:      func(dir string) { marketops.InspectLocalDirAsync(s, mktDeps, dir) },
		OnUninstallLocalPlugin: func(id string) error { return marketops.UninstallLocalPluginAsync(s, mktDeps, id) },
		OnClaimSteward: func(pluginID string) error {
			if th == nil || th.ClaimSteward == nil {
				return errors.New(locales.ExtStewardErrHostUnavailable())
			}
			if err := th.ClaimSteward(pluginID); err != nil {
				return err
			}
			notify()
			return nil
		},
		OnStopSteward: func() {
			if th != nil && th.StopSteward != nil {
				th.StopSteward()
			}
			s.SetStewardBanner(state.StewardBannerState{})
			notify()
		},
		OnOpenPluginSettings: func(pluginID string) {
			if th != nil && th.OpenPluginSettings != nil {
				th.OpenPluginSettings(pluginID)
				return
			}
			s.OpenSettings(statenav.SecPlugins)
			notify()
		},
		CanOpenPlugin: func(pluginID string) bool {
			return th != nil && th.CanOpenPluginEntry != nil && th.CanOpenPluginEntry(pluginID)
		},
		OnOpenPlugin: func(pluginID string) bool {
			if th == nil || th.OpenPluginEntry == nil {
				return false
			}
			return th.OpenPluginEntry(pluginID)
		},
		BuildPluginInlineSettings: func(pluginID string) bool {
			if th == nil || th.HasPluginSettings == nil || th.BuildPluginSettings == nil || !th.HasPluginSettings(pluginID) {
				return false
			}
			th.BuildPluginSettings(pluginID)
			return true
		},
		StewardActivePluginID: func() string {
			if s.AgentRuntime.Steward.Active {
				return s.AgentRuntime.Steward.PluginID
			}
			return ""
		},
		StewardDisplayName: func() string { return s.AgentRuntime.Steward.DisplayName },
	}
	attachPluginHubMutations(s, th, notify, &ops)
	return ops
}

func attachPluginHubMutations(s *state.App, th *Host, notify func(), ops *sidebarext.PluginsOpsHost) {
	if th == nil {
		return
	}
	// 仅在宿主显式提供 SetPluginEnabled 契约时挂载启停开关，避免未接入时渲染必报错的假开关。
	if th.SetPluginEnabled != nil {
		ops.OnTogglePlugin = func(pluginID string, enabled bool) error {
			if err := th.SetPluginEnabled(pluginID, enabled); err != nil {
				return err
			}
			InvalidateExtensionsHubCache(s)
			notify()
			return nil
		}
	}
	if th.SetPluginToolsPinned != nil {
		ops.OnSetPluginToolsPinned = func(pluginID string, pinned bool) error {
			if err := th.SetPluginToolsPinned(pluginID, pinned); err != nil {
				return err
			}
			InvalidateExtensionsHubCache(s)
			notify()
			return nil
		}
	}
	if th.SetExternalMCPGranted != nil {
		ops.OnSetExternalMCPGranted = func(pluginID string, granted bool) error {
			if err := th.SetExternalMCPGranted(pluginID, granted); err != nil {
				return err
			}
			s.Prefs.SetPluginExternalMCPGranted(pluginID, granted)
			s.SavePreferences()
			InvalidateExtensionsHubCache(s)
			notify()
			return nil
		}
	}
}
