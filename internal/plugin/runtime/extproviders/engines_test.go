// engines_test.go 验证外部执行引擎中心 EngineHub 的供应商 ID 归一化、模型转换、Registry 双向同步、
// 单插件错误/超时隔离以及 RunTurn/SteerTurn/CancelTurn 转发。
package extproviders

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/llm"
	"plume/internal/core/providers"
)

type fakeEngineInvoker struct {
	mu           sync.Mutex
	models       map[string][]pluginapi.EngineModel
	commands     map[string][]pluginapi.EngineSlashCommand
	listErr      map[string]error
	listFn       func(ctx context.Context, pluginID string, req pluginapi.EngineModelsRequest) (pluginapi.EngineModelsResponse, error)
	listCalls    map[string]int
	turnFn       func(ctx context.Context, pluginID string, req pluginapi.EngineTurnRequest, onEvent func(pluginapi.EngineTurnEvent)) (pluginapi.EngineTurnResult, error)
	steerFn      func(ctx context.Context, pluginID string, req pluginapi.EngineTurnSteerRequest) (pluginapi.EngineTurnSteerResponse, error)
	cancelFn     func(pluginID string, body pluginapi.EngineTurnCancelBody) error
	lastTurnReq  pluginapi.EngineTurnRequest
	lastSteerReq pluginapi.EngineTurnSteerRequest
	lastCancel   pluginapi.EngineTurnCancelBody
}

func newFakeEngineInvoker() *fakeEngineInvoker {
	return &fakeEngineInvoker{
		models:    make(map[string][]pluginapi.EngineModel),
		commands:  make(map[string][]pluginapi.EngineSlashCommand),
		listErr:   make(map[string]error),
		listCalls: make(map[string]int),
	}
}

func (f *fakeEngineInvoker) ListEngineModels(ctx context.Context, pluginID string, req pluginapi.EngineModelsRequest) (pluginapi.EngineModelsResponse, error) {
	f.mu.Lock()
	f.listCalls[pluginID]++
	fn := f.listFn
	err := f.listErr[pluginID]
	models := slices.Clone(f.models[pluginID])
	cmds := slices.Clone(f.commands[pluginID])
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, pluginID, req)
	}
	if err != nil {
		return pluginapi.EngineModelsResponse{}, err
	}
	return pluginapi.EngineModelsResponse{Models: models, Commands: cmds}, nil
}

func (f *fakeEngineInvoker) StartEngineTurn(
	ctx context.Context,
	pluginID string,
	req pluginapi.EngineTurnRequest,
	onEvent func(pluginapi.EngineTurnEvent),
) (pluginapi.EngineTurnResult, error) {
	f.mu.Lock()
	f.lastTurnReq = req
	fn := f.turnFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, pluginID, req, onEvent)
	}
	return pluginapi.EngineTurnResult{StopReason: "done"}, nil
}

func (f *fakeEngineInvoker) SteerEngineTurn(ctx context.Context, pluginID string, req pluginapi.EngineTurnSteerRequest) (pluginapi.EngineTurnSteerResponse, error) {
	f.mu.Lock()
	f.lastSteerReq = req
	fn := f.steerFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, pluginID, req)
	}
	return pluginapi.EngineTurnSteerResponse{Accepted: true}, nil
}

func (f *fakeEngineInvoker) CancelEngineTurn(pluginID string, body pluginapi.EngineTurnCancelBody) error {
	f.mu.Lock()
	f.lastCancel = body
	fn := f.cancelFn
	f.mu.Unlock()
	if fn != nil {
		return fn(pluginID, body)
	}
	return nil
}

func (f *fakeEngineInvoker) callCount(pluginID string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.listCalls[pluginID]
}

func TestEngineProviderIDNormalizationAndUniqueness(t *testing.T) {
	validPattern := regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	cases := []struct {
		pluginID string
		engineID string
		want     string
	}{
		{"com.vendor.alpha", "coder", "eng-com-vendor-alpha-coder"},
		{"com.vendor.beta", "coder", "eng-com-vendor-beta-coder"},
		{"Com_Vendor..Foo", "My_Engine--V2", "eng-com-vendor-foo-my-engine-v2"},
		{"   ", "___", "eng-plugin-engine"},
	}
	for _, tc := range cases {
		got := EngineProviderID(tc.pluginID, tc.engineID)
		if got != tc.want {
			t.Fatalf("EngineProviderID(%q, %q) = %q, want %q", tc.pluginID, tc.engineID, got, tc.want)
		}
		if !validPattern.MatchString(got) {
			t.Fatalf("EngineProviderID(%q, %q) = %q violates provider ID pattern", tc.pluginID, tc.engineID, got)
		}
	}
	if EngineProviderID("com.vendor.alpha", "coder") == EngineProviderID("com.vendor.beta", "coder") {
		t.Fatal("different plugins with same engineId must generate distinct provider IDs")
	}
}

func TestEngineHubLifecycleModelConversionAndRegistrySync(t *testing.T) {
	engInv := newFakeEngineInvoker()
	provInv := newFakeProviderInvoker()

	const dualPluginID = "com.vendor.dual"
	const singlePluginID = "com.vendor.single"

	// 同插件既声明 providers:true 又声明 engines，验证 engine: source ID 前缀不与 ProviderHub 冲突。
	provInv.providers[dualPluginID] = []pluginapi.ProviderInfo{{
		ID:      "dual-std-gateway",
		Name:    "Dual Standard Gateway",
		Kind:    string(llm.APIOpenAIChat),
		BaseURL: "https://gateway.example/v1",
		Models:  []string{"std-model"},
	}}
	engInv.models[dualPluginID] = []pluginapi.EngineModel{
		{
			EngineID:         "coder",
			ModelID:          "coder-pro",
			Name:             "Coder Pro",
			ContextWindow:    200000,
			MaxOutputTokens:  16384,
			SupportsThinking: true,
			SupportsImages:   true,
			SupportsTools:    true,
			ThinkingOptions: []pluginapi.EngineThinkingOption{
				{ID: "low", Label: "Low"},
				{ID: "high", Label: "High", IsDefault: true},
			},
		},
		{
			// 重复 modelId 必须去重；缺省窗口与输出上限应回填默认值。
			EngineID: "coder",
			ModelID:  "coder-pro",
			Name:     "Duplicate Ignored",
		},
		{
			EngineID: "coder",
			ModelID:  "coder-lite",
			Name:     "",
		},
		{
			EngineID:        "reviewer",
			ModelID:         "rev-1",
			Name:            "Reviewer 1",
			ContextWindow:   4096,
			MaxOutputTokens: 99999, // 超过 ContextWindow 时须收敛至 ContextWindow
		},
		{
			// 未在清单声明的 engineId 必须被严格丢弃。
			EngineID: "undeclared",
			ModelID:  "evil-1",
			Name:     "Evil",
		},
	}
	engInv.models[singlePluginID] = []pluginapi.EngineModel{{
		EngineID:      "solo",
		ModelID:       "solo-1",
		Name:          "Solo Model",
		SupportsTools: true,
	}}

	reg := providers.NewRegistry(nil)
	provHub := NewProviderHub(reg, provInv)
	if _, err := provHub.RegisterPlugin(dualPluginID); err != nil {
		t.Fatalf("RegisterPlugin on ProviderHub failed: %v", err)
	}

	// 先在未绑定 Registry 状态注册引擎，再通过 BindRegistry 延迟同步。
	engHub := NewEngineHub(nil, engInv)
	dualDecls := []pluginapi.EngineDecl{
		{ID: "coder", DisplayName: "Coder Engine"},
		{ID: "reviewer", DisplayName: "Review Engine"},
	}
	changed, err := engHub.SyncPluginEngines(dualPluginID, dualDecls)
	if err != nil || !changed {
		t.Fatalf("initial SyncPluginEngines(dual) = (%v, %v), want (true, nil)", changed, err)
	}
	changed, err = engHub.SyncPluginEngines(singlePluginID, []pluginapi.EngineDecl{{ID: "solo", DisplayName: "Solo Engine"}})
	if err != nil || !changed {
		t.Fatalf("initial SyncPluginEngines(single) = (%v, %v), want (true, nil)", changed, err)
	}

	engHub.BindRegistry(reg)
	callsAfterBind := engInv.callCount(dualPluginID)
	if callsAfterBind == 0 {
		t.Fatalf("expected ListEngineModels called after BindRegistry, got 0")
	}

	// 重复同步相同声明应返回 changed=false，不触发冗余 RPC。
	changed, err = engHub.SyncPluginEngines(dualPluginID, dualDecls)
	if err != nil || changed {
		t.Fatalf("idempotent SyncPluginEngines = (%v, %v), want (false, nil)", changed, err)
	}
	if engInv.callCount(dualPluginID) != callsAfterBind {
		t.Fatalf("idempotent sync must not re-query ListEngineModels: calls=%d", engInv.callCount(dualPluginID))
	}

	// 验证 Registry 合并视图同时包含标准插件供应商 + 3 个外部引擎供应商。
	all := reg.Providers()
	byID := make(map[string]llm.ProviderConfig, len(all))
	for _, p := range all {
		byID[p.ID] = p
	}
	coderProvID := EngineProviderID(dualPluginID, "coder")
	reviewerProvID := EngineProviderID(dualPluginID, "reviewer")
	soloProvID := EngineProviderID(singlePluginID, "solo")

	if _, ok := byID["dual-std-gateway"]; !ok {
		t.Fatalf("standard plugin provider missing alongside engine source: %+v", all)
	}
	coderCfg, ok := byID[coderProvID]
	if !ok {
		t.Fatalf("missing coder engine provider %q in %+v", coderProvID, all)
	}
	if coderCfg.Name != "Coder Engine" ||
		coderCfg.API != llm.APIOpenAIResponses ||
		coderCfg.BaseURL != enginePlaceholderBaseURL ||
		coderCfg.Route != llm.ProviderRoutePluginEngine ||
		!coderCfg.ReadOnlyConnection ||
		!coderCfg.Enabled {
		t.Fatalf("unexpected coder ProviderConfig fields: %+v", coderCfg)
	}
	if len(coderCfg.Models) != 2 {
		t.Fatalf("expected 2 deduplicated coder models, got %+v", coderCfg.Models)
	}
	pro := coderCfg.Models[0]
	if pro.ModelID != "coder-pro" || pro.ContextWindow != 200000 || pro.MaxOutputTokens != 16384 ||
		!pro.SupportsThinking || !pro.SupportsImages || !pro.SupportsTools ||
		pro.Pricing == nil || pro.Pricing.Input != 0 || pro.Pricing.Output != 0 {
		t.Fatalf("unexpected coder-pro model conversion: %+v", pro)
	}
	opts := llm.ModelThinkingOptions(pro.SupportsThinking, pro.ThinkingOptions)
	if len(opts) != 2 || opts[0].ID != llm.ThinkingLow || opts[0].Label != "Low" ||
		opts[1].ID != llm.ThinkingHigh || opts[1].Label != "High" || !opts[1].IsDefault {
		t.Fatalf("unexpected decoded thinkingOptions: %+v (raw=%s)", opts, string(pro.ThinkingOptions))
	}
	lite := coderCfg.Models[1]
	if lite.ModelID != "coder-lite" || lite.Name != "coder-lite" ||
		lite.ContextWindow != 0 || lite.MaxOutputTokens != llm.DefaultMaxOutputTokens {
		t.Fatalf("unexpected default fallback for coder-lite (want ContextWindow=0 without fake 128K): %+v", lite)
	}

	revCfg, ok := byID[reviewerProvID]
	if !ok || len(revCfg.Models) != 1 || revCfg.Models[0].MaxOutputTokens != 4096 {
		t.Fatalf("expected reviewer maxOutputTokens clamped to contextWindow 4096, got %+v", revCfg)
	}
	if _, ok := byID[EngineProviderID(dualPluginID, "undeclared")]; ok {
		t.Fatal("undeclared engine must never appear in providers")
	}

	// ResolveProvider：精确映射 + 单引擎 ManagedBy（含带 engine: 前缀）兜底 + 多引擎不误兜底。
	if pid, eid, ok := engHub.ResolveProvider(coderProvID, ""); !ok || pid != dualPluginID || eid != "coder" {
		t.Fatalf("ResolveProvider(coderProvID) = (%q, %q, %v)", pid, eid, ok)
	}
	if pid, eid, ok := engHub.ResolveProvider("unknown-id", singlePluginID); !ok || pid != singlePluginID || eid != "solo" {
		t.Fatalf("ResolveProvider(managedBy=single) = (%q, %q, %v)", pid, eid, ok)
	}
	if pid, eid, ok := engHub.ResolveProvider("unknown-id", byID[soloProvID].ManagedBy); !ok || pid != singlePluginID || eid != "solo" {
		t.Fatalf("ResolveProvider(managedBy=engine:single) = (%q, %q, %v)", pid, eid, ok)
	}
	if _, _, ok := engHub.ResolveProvider("unknown-id", dualPluginID); ok {
		t.Fatal("multi-engine plugin must not ambiguously resolve by managedBy alone")
	}

	// 只读托管源不可经 Registry 保存或删除。
	if err := reg.SaveProvider(coderCfg); !errors.Is(err, providers.ErrReadOnlyConnection) {
		t.Fatalf("expected ErrReadOnlyConnection on SaveProvider, got %v", err)
	}
	if err := reg.RemoveProvider(coderProvID); !errors.Is(err, providers.ErrReadOnlyConnection) {
		t.Fatalf("expected ErrReadOnlyConnection on RemoveProvider, got %v", err)
	}

	// OnProviderChanged 刷新 Registry 并派发 OnChanged 回调。
	var changedEvents []string
	engHub.OnChanged(func(id string) { changedEvents = append(changedEvents, id) })
	engInv.mu.Lock()
	engInv.models[singlePluginID] = append(engInv.models[singlePluginID], pluginapi.EngineModel{
		EngineID: "solo", ModelID: "solo-2", Name: "Solo 2",
	})
	engInv.mu.Unlock()

	engHub.OnProviderChanged(singlePluginID)
	if !slices.Equal(changedEvents, []string{singlePluginID}) {
		t.Fatalf("expected OnChanged event for %q, got %v", singlePluginID, changedEvents)
	}
	foundSolo2 := false
	for _, p := range reg.Providers() {
		if p.ID == soloProvID {
			for _, m := range p.Models {
				if m.ModelID == "solo-2" {
					foundSolo2 = true
				}
			}
		}
	}
	if !foundSolo2 {
		t.Fatalf("expected solo-2 visible after OnProviderChanged reload")
	}

	// RemovePlugin 立即从 Registry 与解析表中移除，晚到通知必须被忽略。
	removed, err := engHub.RemovePlugin(singlePluginID)
	if err != nil || !removed {
		t.Fatalf("RemovePlugin(single) = (%v, %v), want (true, nil)", removed, err)
	}
	if _, _, ok := engHub.ResolveProvider(soloProvID, singlePluginID); ok {
		t.Fatal("removed plugin provider must no longer resolve")
	}
	for _, p := range reg.Providers() {
		if p.ID == soloProvID {
			t.Fatalf("removed engine provider %q still present in Registry", soloProvID)
		}
	}
	engHub.OnProviderChanged(singlePluginID)
	if len(changedEvents) != 1 {
		t.Fatalf("late OnProviderChanged for removed plugin must be ignored, got %v", changedEvents)
	}
}

func TestEngineHubMultiPluginErrorAndTimeoutIsolation(t *testing.T) {
	slowCancelled := make(chan struct{}, 1)
	slowRelease := make(chan struct{})
	t.Cleanup(func() { close(slowRelease) })

	inv := newFakeEngineInvoker()
	inv.listFn = func(ctx context.Context, pluginID string, _ pluginapi.EngineModelsRequest) (pluginapi.EngineModelsResponse, error) {
		switch pluginID {
		case "com.vendor.ok":
			return pluginapi.EngineModelsResponse{
				Models: []pluginapi.EngineModel{{EngineID: "fast", ModelID: "m1", Name: "M1"}},
			}, nil
		case "com.vendor.err":
			return pluginapi.EngineModelsResponse{}, errors.New("engine rpc crashed")
		case "com.vendor.slow":
			select {
			case <-ctx.Done():
				select {
				case slowCancelled <- struct{}{}:
				default:
				}
				return pluginapi.EngineModelsResponse{}, ctx.Err()
			case <-slowRelease:
				return pluginapi.EngineModelsResponse{}, nil
			}
		default:
			return pluginapi.EngineModelsResponse{}, nil
		}
	}

	hub := NewEngineHub(nil, inv)
	hub.SetListTimeout(60 * time.Millisecond)
	for _, item := range []struct {
		pid string
		eid string
	}{
		{"com.vendor.err", "bad"},
		{"com.vendor.slow", "hang"},
		{"com.vendor.ok", "fast"},
	} {
		if _, err := hub.SyncPluginEngines(item.pid, []pluginapi.EngineDecl{{ID: item.eid, DisplayName: item.eid}}); err != nil {
			t.Fatalf("SyncPluginEngines(%s) failed: %v", item.pid, err)
		}
	}

	start := time.Now()
	list := hub.ListEngineProviders(context.Background())
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("ListEngineProviders blocked too long on slow plugin: %v", elapsed)
	}
	select {
	case <-slowCancelled:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("expected slow plugin ListEngineModels context cancelled on timeout")
	}
	if len(list) != 1 || list[0].ID != EngineProviderID("com.vendor.ok", "fast") || list[0].ManagedBy != "com.vendor.ok" {
		t.Fatalf("expected only healthy plugin returned, got %+v", list)
	}
}

func TestEngineHubRunSteerAndCancelTurn(t *testing.T) {
	inv := newFakeEngineInvoker()
	inv.turnFn = func(_ context.Context, pluginID string, req pluginapi.EngineTurnRequest, onEvent func(pluginapi.EngineTurnEvent)) (pluginapi.EngineTurnResult, error) {
		if pluginID != "com.vendor.exec" {
			t.Fatalf("unexpected pluginID %q", pluginID)
		}
		if onEvent != nil {
			onEvent(pluginapi.EngineTurnEvent{
				TurnID: req.TurnID, SessionID: req.SessionID, Kind: "text", Text: "hello ",
				ToolInput: json.RawMessage(`{"k":"v"}`),
			})
		}
		return pluginapi.EngineTurnResult{
			StopReason: "done", Text: "hello world", InputTokens: 12, OutputTokens: 34,
		}, nil
	}
	inv.steerFn = func(_ context.Context, _ string, req pluginapi.EngineTurnSteerRequest) (pluginapi.EngineTurnSteerResponse, error) {
		return pluginapi.EngineTurnSteerResponse{Accepted: true, Message: "queued:" + req.Text}, nil
	}

	hub := NewEngineHub(nil, inv)
	var events []pluginapi.EngineTurnEvent
	res, err := hub.RunTurn(context.Background(), "com.vendor.exec", pluginapi.EngineTurnRequest{
		TurnID: "turn-1", SessionID: "sess-1", EngineID: "coder", Text: "build",
	}, func(ev pluginapi.EngineTurnEvent) {
		events = append(events, ev)
	})
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if res.StopReason != "done" || res.Text != "hello world" || res.InputTokens != 12 || res.OutputTokens != 34 {
		t.Fatalf("unexpected RunTurn result: %+v", res)
	}
	if len(events) != 1 || events[0].Kind != "text" || events[0].Text != "hello " {
		t.Fatalf("unexpected streamed events: %+v", events)
	}

	steerResp, err := hub.SteerTurn(context.Background(), "com.vendor.exec", pluginapi.EngineTurnSteerRequest{
		TurnID: "turn-1", SessionID: "sess-1", EngineID: "coder", Text: "focus tests",
	})
	if err != nil || !steerResp.Accepted || steerResp.Message != "queued:focus tests" {
		t.Fatalf("unexpected SteerTurn response: resp=%+v err=%v", steerResp, err)
	}

	if err := hub.CancelTurn("com.vendor.exec", pluginapi.EngineTurnCancelBody{
		TurnID: "turn-1", SessionID: "sess-1", Reason: "user_stop",
	}); err != nil {
		t.Fatalf("CancelTurn failed: %v", err)
	}
	if inv.lastCancel.TurnID != "turn-1" || inv.lastCancel.Reason != "user_stop" {
		t.Fatalf("unexpected CancelTurn body: %+v", inv.lastCancel)
	}

	// nil invoker 与空 pluginID 校验。
	nilHub := NewEngineHub(nil, nil)
	if _, err := nilHub.RunTurn(context.Background(), "com.vendor.exec", pluginapi.EngineTurnRequest{}, nil); err == nil {
		t.Fatal("expected error for nil invoker")
	}
	if err := hub.CancelTurn("", pluginapi.EngineTurnCancelBody{}); err == nil {
		t.Fatal("expected error for empty pluginID")
	}
}

func TestEngineHubRefreshAllRecoversAfterInitialFailure(t *testing.T) {
	const pid = "com.plumeai.codex"
	inv := newFakeEngineInvoker()
	inv.listErr[pid] = pluginapi.NewError(pluginapi.CodeIsolationUnavailable, "node runtime downloading")

	reg := providers.NewRegistry(nil)
	hub := NewEngineHub(reg, inv)
	var events []string
	hub.OnChanged(func(id string) { events = append(events, id) })

	if changed, err := hub.SyncPluginEngines(pid, []pluginapi.EngineDecl{{ID: "codex", DisplayName: "Codex CLI"}}); err != nil || !changed {
		t.Fatalf("SyncPluginEngines = (%v, %v), want (true, nil)", changed, err)
	}
	if len(reg.Providers()) != 0 {
		t.Fatalf("expected 0 providers while initial ListEngineModels failed, got %+v", reg.Providers())
	}

	// 托管 Node 运行时就绪后清除错误并调用 RefreshAll，Registry 应自动恢复 Codex CLI 模型目录并派发变更。
	inv.mu.Lock()
	delete(inv.listErr, pid)
	inv.models[pid] = []pluginapi.EngineModel{{EngineID: "codex", ModelID: "gpt-5.3-codex", Name: "GPT-5.3 Codex", SupportsTools: true}}
	inv.mu.Unlock()

	refreshed := hub.RefreshAll()
	if !slices.Equal(refreshed, []string{pid}) || !slices.Equal(events, []string{pid}) {
		t.Fatalf("unexpected RefreshAll result: refreshed=%v events=%v", refreshed, events)
	}
	all := reg.Providers()
	if len(all) != 1 || all[0].Name != "Codex CLI" || len(all[0].Models) != 1 || all[0].Models[0].ModelID != "gpt-5.3-codex" {
		t.Fatalf("expected recovered Codex CLI provider in Registry, got %+v", all)
	}
}

func TestEngineHubSlashCommandsCacheDedupCapAndCleanup(t *testing.T) {
	const singlePID = "com.vendor.solo"
	const multiPID = "com.vendor.multi"

	inv := newFakeEngineInvoker()
	inv.models[singlePID] = []pluginapi.EngineModel{{ModelID: "solo-1", Name: "Solo 1"}}

	// 构造含空名、前导斜杠、大小写重名与超 128 条上限的命令集，验证规范化与截断。
	soloCmds := []pluginapi.EngineSlashCommand{
		{Name: "   ", Description: "blank"},
		{Name: "/review", Description: "  Review changes  ", ArgumentHint: " [path] "},
		{Name: "REVIEW", Description: "duplicate upper"},
		{EngineID: "solo", Name: "deploy", Description: "Deploy target"},
	}
	for i := 0; i < pluginapi.MaxEngineSlashCommands+20; i++ {
		soloCmds = append(soloCmds, pluginapi.EngineSlashCommand{Name: fmt.Sprintf("cmd-%03d", i)})
	}
	inv.commands[singlePID] = soloCmds

	inv.models[multiPID] = []pluginapi.EngineModel{
		{EngineID: "alpha", ModelID: "a-1", Name: "Alpha 1"},
		{EngineID: "beta", ModelID: "b-1", Name: "Beta 1"},
		{EngineID: "gamma", ModelID: "g-1", Name: "Gamma 1"},
	}
	inv.commands[multiPID] = []pluginapi.EngineSlashCommand{
		{EngineID: "alpha", Name: "lint", Description: "Lint alpha"},
		{EngineID: "beta", Name: "test", Description: "Run beta tests"},
		{EngineID: "gamma", Name: "bench", Description: "Run gamma bench"},
		{EngineID: "", Name: "orphan", Description: "Multi-engine missing engineId must be dropped"},
		{EngineID: "undeclared", Name: "evil", Description: "Undeclared engine must be dropped"},
	}

	reg := providers.NewRegistry(nil)
	hub := NewEngineHub(reg, inv)
	if _, err := hub.SyncPluginEngines(singlePID, []pluginapi.EngineDecl{{ID: "solo", DisplayName: "Solo"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := hub.SyncPluginEngines(multiPID, []pluginapi.EngineDecl{
		{ID: "alpha", DisplayName: "Alpha"},
		{ID: "beta", DisplayName: "Beta"},
		{ID: "gamma", DisplayName: "Gamma"},
	}); err != nil {
		t.Fatal(err)
	}

	soloProvID := EngineProviderID(singlePID, "solo")
	alphaProvID := EngineProviderID(multiPID, "alpha")
	betaProvID := EngineProviderID(multiPID, "beta")

	gotSolo := hub.Commands(soloProvID, "")
	if len(gotSolo) != pluginapi.MaxEngineSlashCommands {
		t.Fatalf("单引擎命令上限应截断为 %d，got=%d", pluginapi.MaxEngineSlashCommands, len(gotSolo))
	}
	if gotSolo[0].EngineID != "solo" || gotSolo[0].Name != "review" || gotSolo[0].Description != "Review changes" || gotSolo[0].ArgumentHint != "[path]" {
		t.Fatalf("首条命令规范化不符预期：%+v", gotSolo[0])
	}
	if gotSolo[1].Name != "deploy" {
		t.Fatalf("大小写重复项应被去重跳过，第二条应为 deploy，got=%+v", gotSolo[1])
	}

	// 返回值应为防御性拷贝，外部篡改不污染缓存。
	gotSolo[0].Name = "mutated"
	if check := hub.Commands("unknown-prov", engineSourcePrefix+singlePID); len(check) == 0 || check[0].Name != "review" {
		t.Fatalf("单引擎 managedBy 兜底与防御拷贝失败：%+v", check)
	}

	// 多引擎按 providerID 精确隔离，不按 managedBy 模糊解析。
	gotAlpha := hub.Commands(alphaProvID, "")
	if len(gotAlpha) != 1 || gotAlpha[0].Name != "lint" {
		t.Fatalf("alpha 引擎命令异常：%+v", gotAlpha)
	}
	gotBeta := hub.Commands(betaProvID, "")
	if len(gotBeta) != 1 || gotBeta[0].Name != "test" {
		t.Fatalf("beta 引擎命令异常：%+v", gotBeta)
	}
	if ambiguous := hub.Commands("unknown-prov", multiPID); len(ambiguous) != 0 {
		t.Fatalf("多引擎插件不应通过 managedBy 模糊命中命令：%+v", ambiguous)
	}

	// 收缩声明移除 beta 后仅清理 beta 缓存，保留 alpha 与 gamma（仍为多引擎故 orphan 继续被忽略）。
	if _, err := hub.SyncPluginEngines(multiPID, []pluginapi.EngineDecl{
		{ID: "alpha", DisplayName: "Alpha"},
		{ID: "gamma", DisplayName: "Gamma"},
	}); err != nil {
		t.Fatal(err)
	}
	if got := hub.Commands(betaProvID, ""); len(got) != 0 {
		t.Fatalf("被移除引擎 beta 的命令缓存应立即清空，got=%+v", got)
	}
	if got := hub.Commands(alphaProvID, ""); len(got) != 1 || got[0].Name != "lint" {
		t.Fatalf("保留引擎 alpha 的命令应继续可用，got=%+v", got)
	}

	// RemovePlugin 立即清空单引擎插件命令缓存。
	if _, err := hub.RemovePlugin(singlePID); err != nil {
		t.Fatal(err)
	}
	if got := hub.Commands(soloProvID, singlePID); len(got) != 0 {
		t.Fatalf("RemovePlugin 后命令缓存应彻底清理，got=%+v", got)
	}
}
