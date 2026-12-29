package capabilities

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/state"
	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/websearch"
	exttools "plume/internal/core/agent/tools/ext"
	"plume/internal/core/llm"
	"plume/internal/plugin/runtime/capext"
)

type stubSearchProvider struct {
	id   string
	last websearch.SearchRequest
	res  websearch.SearchResult
}

func (p *stubSearchProvider) ID() string                     { return p.id }
func (p *stubSearchProvider) Name() string                   { return "Stub" }
func (p *stubSearchProvider) Available() bool                { return true }
func (p *stubSearchProvider) Keyless() websearch.KeylessMode { return websearch.KeylessNone }
func (p *stubSearchProvider) Search(_ context.Context, req websearch.SearchRequest) (websearch.SearchResult, error) {
	p.last = req
	return p.res, nil
}

type stubAgentModel struct{}

func (stubAgentModel) Stream(context.Context, []llm.Message, func(string)) (llm.Message, error) {
	return llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: `{"ok":true}`}}}, nil
}

func TestBackendSearchDelegatesToExtBundleSearchEngine(t *testing.T) {
	prov := &stubSearchProvider{
		id: "stub",
		res: websearch.SearchResult{
			Content: "summary",
			Sources: []websearch.SearchSource{{
				Title:       "Plume",
				URL:         "https://example.com/plume",
				Snippet:     "Native desktop workbench",
				PublishedAt: "2026-12-29",
			}},
		},
	}
	engine := websearch.NewSearchEngine(websearch.SearchEngineConfig{
		ReadSettings: func() (websearch.SearchSettings, error) {
			return websearch.SearchSettings{Provider: "stub"}, nil
		},
		CustomProviders: []websearch.SearchProvider{prov},
	})
	dataDir := t.TempDir()
	store := openTestSessionStore(t, dataDir)
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: dataDir, Store: store})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	rt.Ext = &state.ExtensionHub{
		ExtBundle: &exttools.Bundle{SearchEngine: engine},
	}

	b := NewBackend(BackendDeps{RT: rt, Store: store, DataDir: dataDir})
	deps := b.BuildCapextDeps()
	if deps.WebSearchOps == nil {
		t.Fatalf("expected WebSearchOps wired on BuildCapextDeps")
	}

	res, err := b.Search(context.Background(), pluginapi.WebSearchRequest{
		Query:      "plume plugins",
		Topic:      "news",
		MaxResults: 4,
	})
	if err != nil {
		t.Fatalf("Backend.Search failed: %v", err)
	}
	if prov.last.Query != "plume plugins" || prov.last.Topic != "news" || prov.last.MaxResults != 4 {
		t.Fatalf("unexpected search request forwarded: %+v", prov.last)
	}
	if res.ProviderID != "stub" || res.Count != 1 || len(res.Sources) != 1 || res.Sources[0].URL != "https://example.com/plume" {
		t.Fatalf("unexpected search response: %+v", res)
	}
}

func TestDesktopCompleteForwardsResponseFormat(t *testing.T) {
	dataDir := t.TempDir()
	store := openTestSessionStore(t, dataDir)
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: dataDir, Store: store})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	rt.BindDispatch(func(fn func()) { fn() })
	app := &state.App{RT: rt, DataDir: dataDir}

	var gotFormat *llm.ResponseFormat
	backend := NewBackend(BackendDeps{RT: rt, Store: store, DataDir: dataDir})
	desk := NewDesktop(backend, DesktopDeps{
		App: app,
		ResolveTurnModel: func(string) (agent.Model, string) {
			return stubAgentModel{}, "openai/gpt-4o"
		},
		RunTextCompletion: func(_ context.Context, _ agent.Model, _ string, _ []llm.Message, _ int, rf *llm.ResponseFormat) (string, int, int, error) {
			gotFormat = rf
			return `{"ok":true}`, 10, 5, nil
		},
	})

	schema := json.RawMessage(`{"type":"object","properties":{"ok":{"type":"boolean"}}}`)
	resp, err := desk.Complete(context.Background(), capext.ModelCompleteRequest{
		Messages: []llm.Message{{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "check"}}}},
		ResponseFormat: &pluginapi.ModelResponseFormat{
			Type:   pluginapi.ModelResponseFormatJSONSchema,
			Name:   "check",
			Schema: schema,
			Strict: true,
		},
	})
	if err != nil {
		t.Fatalf("Desktop.Complete failed: %v", err)
	}
	if gotFormat == nil || gotFormat.Type != "json_schema" || gotFormat.Name != "check" || !gotFormat.Strict {
		t.Fatalf("expected ResponseFormat forwarded to RunTextCompletion, got %+v", gotFormat)
	}
	if resp.Text != `{"ok":true}` || resp.InputTokens != 10 || resp.OutputTokens != 5 {
		t.Fatalf("unexpected complete response: %+v", resp)
	}
}
