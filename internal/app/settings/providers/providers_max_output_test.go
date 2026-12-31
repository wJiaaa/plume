// providers_max_output_test.go 验证旧配置经 CreateTurnModel/ResolveTurnModel 发请求时的输出上限收敛与原值保留。
package providers_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state"
	"plume/internal/core/llm"
)

func TestCreateTurnModelCapsFullContextMaxOutputTokensAcrossProtocols(t *testing.T) {
	protocols := []struct {
		id    string
		api   llm.APIFormat
		field string
		sse   string
	}{
		{
			id:    "relay-chat",
			api:   llm.APIOpenAIChat,
			field: "max_tokens",
			sse:   "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n",
		},
		{
			id:    "relay-resp",
			api:   llm.APIOpenAIResponses,
			field: "max_output_tokens",
			sse:   "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"status\":\"completed\",\"output\":[]}}\n\n",
		},
		{
			id:    "relay-ant",
			api:   llm.APIAnthropicMessages,
			field: "max_tokens",
			sse: "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":1}}}\n\n" +
				"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":1}}\n\n" +
				"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n",
		},
	}

	type modelSpec struct {
		modelID       string
		contextWindow int
		maxOutput     int
		wantSent      int
	}
	specs := []modelSpec{
		{modelID: "grok-4.7", contextWindow: 500000, maxOutput: 500000, wantSent: 128000},
		{modelID: "custom-200k", contextWindow: 500000, maxOutput: 200000, wantSent: 200000},
		{modelID: "small-8k", contextWindow: 8192, maxOutput: 8192, wantSent: 8192},
	}

	for _, proto := range protocols {
		t.Run(string(proto.api), func(t *testing.T) {
			var gotBody map[string]any
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer r.Body.Close()
				gotBody = nil
				if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
					t.Errorf("decode request body: %v", err)
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, proto.sse)
			}))
			defer srv.Close()

			// 模拟用户磁盘上已保存的旧 providers.json，不修改配置直接加载。
			dataDir := t.TempDir()
			models := make([]llm.ProviderModel, 0, len(specs))
			for _, sp := range specs {
				models = append(models, llm.ProviderModel{
					ModelID:         sp.modelID,
					Name:            sp.modelID,
					ContextWindow:   sp.contextWindow,
					MaxOutputTokens: sp.maxOutput,
				})
			}
			if err := llm.SaveProvidersStrippingSecrets(dataDir, []llm.ProviderConfig{{
				ID:      proto.id,
				Name:    proto.id,
				API:     proto.api,
				BaseURL: srv.URL,
				APIKey:  "sk-test",
				Enabled: true,
				Models:  models,
			}}); err != nil {
				t.Fatalf("SaveProvidersStrippingSecrets: %v", err)
			}

			loaded, _, err := llm.LoadProvidersStrippingSecrets(dataDir)
			if err != nil {
				t.Fatalf("LoadProvidersStrippingSecrets: %v", err)
			}
			loaded[0].APIKey = "sk-test"
			// 验证加载与保存值不被改写。
			if loaded[0].Models[0].MaxOutputTokens != 500000 {
				t.Fatalf("loaded MaxOutputTokens = %d, want 500000 unchanged", loaded[0].Models[0].MaxOutputTokens)
			}

			app := &state.App{
				DataDir:            dataDir,
				Providers:          loaded,
				ProviderHTTPClient: srv.Client(),
			}
			setproviders.RebuildModels(app, &setproviders.Host{})

			for _, sp := range specs {
				fullID := proto.id + "/" + sp.modelID
				idx := app.ModelIndexByID(fullID)
				if idx < 0 {
					t.Fatalf("model %q missing after RebuildModels", fullID)
				}
				cm := app.Models()[idx]
				if cm.MaxOutputTokens != sp.maxOutput {
					t.Fatalf("ComposerModel(%s).MaxOutputTokens = %d, want %d unchanged", sp.modelID, cm.MaxOutputTokens, sp.maxOutput)
				}

				// 经 CreateTurnModel 发送真实请求。
				turnModel := setproviders.CreateTurnModel(app, cm)
				if turnModel == nil {
					t.Fatalf("CreateTurnModel(%s) returned nil", fullID)
				}
				if _, err := turnModel.Stream(context.Background(), []llm.Message{{
					Role:    llm.RoleUser,
					Content: []llm.Content{{Type: "text", Text: "hello"}},
				}}, func(string) {}); err != nil {
					t.Fatalf("CreateTurnModel(%s).Stream: %v", fullID, err)
				}
				gotVal, ok := gotBody[proto.field].(float64)
				if !ok || int(gotVal) != sp.wantSent {
					t.Fatalf("CreateTurnModel(%s) %s = %v, want %d", fullID, proto.field, gotBody[proto.field], sp.wantSent)
				}

				// 经 ResolveTurnModel 入口同样走统一收敛逻辑。
				resolved, _ := setproviders.ResolveTurnModel(app, fullID)
				if resolved == nil {
					t.Fatalf("ResolveTurnModel(%s) returned nil", fullID)
				}
				if _, err := resolved.Stream(context.Background(), []llm.Message{{
					Role:    llm.RoleUser,
					Content: []llm.Content{{Type: "text", Text: "hello"}},
				}}, func(string) {}); err != nil {
					t.Fatalf("ResolveTurnModel(%s).Stream: %v", fullID, err)
				}
				gotVal, ok = gotBody[proto.field].(float64)
				if !ok || int(gotVal) != sp.wantSent {
					t.Fatalf("ResolveTurnModel(%s) %s = %v, want %d", fullID, proto.field, gotBody[proto.field], sp.wantSent)
				}
			}
		})
	}
}
