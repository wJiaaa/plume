// providers_managed_test.go 验证外部插件托管供应商在设置层的读写、模型编辑、动态令牌测速、终局暂停与移除闭环。
package providers_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/prefs"
	"plume/internal/core/llm"
	"plume/internal/core/llm/catalog"
	coreproviders "plume/internal/core/providers"
)

type fakeManagedPlanSource struct {
	mu          sync.Mutex
	id          string
	items       []llm.ProviderConfig
	token       string
	tokenCalls  int
	pausedCalls int
	removedIDs  []string
}

func (s *fakeManagedPlanSource) ID() string                    { return s.id }
func (s *fakeManagedPlanSource) SupportsFailureCallback() bool { return true }

func (s *fakeManagedPlanSource) List() ([]llm.ProviderConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]llm.ProviderConfig, len(s.items))
	for i, item := range s.items {
		pid := item.ID
		item.TokenSource = func(context.Context) (string, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.tokenCalls++
			if pid != item.ID {
				return "", coreproviders.ErrSourceNotFound
			}
			return s.token, nil
		}
		out[i] = item
	}
	return out, nil
}

func (s *fakeManagedPlanSource) Save(p llm.ProviderConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.items {
		if s.items[i].ID == p.ID {
			s.items[i] = p
			return nil
		}
	}
	s.items = append(s.items, p)
	return nil
}

func (s *fakeManagedPlanSource) Remove(providerID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.removedIDs = append(s.removedIDs, providerID)
	kept := s.items[:0]
	for _, it := range s.items {
		if it.ID != providerID {
			kept = append(kept, it)
		}
	}
	s.items = kept
	return nil
}

func (s *fakeManagedPlanSource) OnFailure(providerID string, failure llm.Failure) (bool, error) {
	if failure.Code != llm.FailureCodeProviderUsageLimit && failure.Code != llm.FailureCodeProviderNotEligible {
		return false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.items {
		if s.items[i].ID == providerID {
			s.items[i].Enabled = false
			s.pausedCalls++
			return true, nil
		}
	}
	return false, nil
}

func TestManagedPluginProviderLifecycleAndTokenSource(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("content-type", "text/event-stream")
		_, _ = w.Write([]byte("event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"ok\"}\n\nevent: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n"))
	}))
	defer srv.Close()

	src := &fakeManagedPlanSource{
		id:    "com.example.managed-oauth",
		token: "dyn-oauth-token-42",
		items: []llm.ProviderConfig{{
			ID:                 "ext-sub",
			Name:               "External Sub",
			API:                llm.APIOpenAIResponses,
			BaseURL:            srv.URL,
			Enabled:            true,
			ReadOnlyConnection: true,
			HasKey:             true,
			Models: []llm.ProviderModel{{
				ModelID: "gpt-5.4",
				Name:    "GPT-5.4",
				Pricing: llm.ZeroPricing(),
			}},
		}},
	}

	reg := coreproviders.NewRegistry(nil)
	if err := reg.RegisterSource(src); err != nil {
		t.Fatalf("RegisterSource failed: %v", err)
	}

	a := &state.App{
		RT:                 &state.Runtime{},
		Prefs:              prefs.NewStore(prefs.DefaultPreferences()),
		ProviderRegistry:   reg,
		ProviderHTTPClient: srv.Client(),
	}
	host := &setproviders.Host{Deps: setproviders.Deps{
		ExternalEngines: &setproviders.ExternalEngineSource{
			Snapshot: func() ([]stateplugins.ExternalEngineModel, bool) {
				return []stateplugins.ExternalEngineModel{{
					AgentID:   "ext-cli",
					PluginID:  "com.example.cli",
					AgentName: "Ext CLI",
					ModelMode: pluginapi.EngineModelModeOwnModels,
					Model:     llm.ProviderModel{ModelID: "agent-1", Name: "Agent 1"},
				}}, false
			},
		},
	}}
	setproviders.SyncPluginProviders(a, host)

	if len(a.PluginProviders) != 1 || a.ModelIndexByID("ext-sub/gpt-5.4") < 0 || a.ModelIndexByID("ext-cli/agent-1") < 0 {
		t.Fatalf("expected plugin provider and external engine models in catalog: providers=%+v models=%+v", a.PluginProviders, a.Models())
	}

	// 1. 测速应经 Registry 的 TokenSource 注入动态 Bearer 令牌。
	setproviders.RunProviderTest(a, host, "ext-sub", "gpt-5.4")
	res := host.ModelsState().ModelTestResults["ext-sub/gpt-5.4"]
	if !res.OK || gotAuth != "Bearer dyn-oauth-token-42" {
		t.Fatalf("expected dynamic token probe success, got res=%+v auth=%q", res, gotAuth)
	}

	// 2. 改名与增删模型应写回托管源并同步刷新目录。
	setproviders.UpdateProvider(a, host, "ext-sub", func(cfg *llm.ProviderConfig) {
		cfg.Name = "External Sub Renamed"
	})
	if a.PluginProviders[0].Name != "External Sub Renamed" {
		t.Fatalf("expected renamed managed provider, got %+v", a.PluginProviders[0])
	}
	added := catalog.DefaultProviderModel(srv.URL, "gpt-5.4-mini")
	if errMsg := setproviders.SaveProviderModel(a, host, "ext-sub", added, ""); errMsg != "" {
		t.Fatalf("SaveProviderModel failed: %s", errMsg)
	}
	if a.ModelIndexByID("ext-sub/gpt-5.4-mini") < 0 {
		t.Fatal("added managed model should appear in catalog")
	}
	setproviders.DeleteProviderModels(a, host, "ext-sub", []string{"gpt-5.4-mini"})
	if a.ModelIndexByID("ext-sub/gpt-5.4-mini") >= 0 {
		t.Fatal("deleted managed model should be removed from catalog")
	}

	// 3. 终局错误传入真实 Host 应暂停供应商、保留外部引擎模型并刷新真实 SettingsModelsState；nil Host 不得擦除模型目录。
	beforePageRev := ui.Untrack(host.ModelsState().WatchPageRev)
	setproviders.HandleTurnProviderFailure(a, nil, "ext-sub", llm.Failure{
		Kind: llm.FailureFatal,
		Code: llm.FailureCodeProviderUsageLimit,
	})
	if a.ModelIndexByID("ext-cli/agent-1") < 0 || a.ModelIndexByID("ext-sub/gpt-5.4") < 0 {
		t.Fatalf("nil Host 不应触发目录重建擦除外部引擎模型或误改状态：models=%+v", a.Models())
	}
	setproviders.HandleTurnProviderFailure(a, host, "ext-sub", llm.Failure{
		Kind: llm.FailureFatal,
		Code: llm.FailureCodeProviderUsageLimit,
	})
	if a.ModelIndexByID("ext-sub/gpt-5.4") >= 0 || a.PluginProviders[0].Enabled {
		t.Fatalf("expected fatal usage-limit to pause managed provider: providers=%+v models=%+v", a.PluginProviders, a.Models())
	}
	if a.ModelIndexByID("ext-cli/agent-1") < 0 {
		t.Fatalf("故障处理后必须保留外部引擎模型 ext-cli/agent-1，models=%+v", a.Models())
	}
	if afterPageRev := ui.Untrack(host.ModelsState().WatchPageRev); afterPageRev <= beforePageRev {
		t.Fatalf("故障处理后必须刷新真实 SettingsModelsState.PageRev：before=%d after=%d", beforePageRev, afterPageRev)
	}

	// 4. 删除托管供应商应转发到 RemoveProvider。
	setproviders.DeleteProvider(a, host, "ext-sub")
	if len(a.PluginProviders) != 0 {
		t.Fatalf("expected managed provider removed, got %+v", a.PluginProviders)
	}
}
