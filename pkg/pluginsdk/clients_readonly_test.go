package pluginsdk_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
	"github.com/wJiaaa/plume/pkg/pluginsdk/plugintest"
)

func TestReadonlyCapabilitiesAndMultimodalCompleteSDK(t *testing.T) {
	srv := pluginsdk.New(pluginapi.Identity{
		ID:      "com.example.readonly",
		Version: "1.0.0",
		API:     pluginapi.V2_15Range,
	})
	schema := json.RawMessage(`{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"]}`)

	if err := srv.Tool("inspect_all", json.RawMessage(`{"type":"object"}`), func(ctx context.Context, run pluginsdk.ToolRun) (pluginapi.ToolResult, error) {
		docRes, err := run.Documents().Extract(ctx, pluginapi.DocumentExtractRequest{
			MediaRef: "media://sess-1/spec.pdf",
			MaxChars: 500,
		})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		sumRes, err := run.Usage().Summary(ctx, pluginapi.UsageSummaryRequest{SessionID: "sess-1"})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		hourRes, err := run.Usage().Hourly(ctx, pluginapi.UsageHourlyRequest{FromMs: 1000, ToMs: 7200000})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		searchRes, err := run.WebSearch().Search(ctx, pluginapi.WebSearchRequest{
			Query:      "plume native go",
			Topic:      "general",
			MaxResults: 3,
		})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		compRes, err := run.Model().Complete(ctx, pluginsdk.ModelCompleteRequest{
			Messages: []pluginsdk.ModelMessage{{
				Role:      "user",
				Content:   "analyze image",
				MediaRefs: []string{"media://sess-1/shot.png"},
			}},
			ResponseFormat: &pluginapi.ModelResponseFormat{
				Type:   pluginapi.ModelResponseFormatJSONSchema,
				Name:   "check",
				Schema: schema,
				Strict: true,
			},
		})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		out, _ := json.Marshal(map[string]any{
			"doc":    docRes.Text,
			"cost":   sumRes.TotalCost,
			"hours":  len(hourRes.Buckets),
			"hits":   searchRes.Count,
			"parsed": compRes.JSON,
		})
		return pluginapi.ToolResult{Content: string(out)}, nil
	}); err != nil {
		t.Fatalf("register tool: %v", err)
	}

	var gotComplete pluginsdk.ModelCompleteRequest
	h := plugintest.New(t, srv,
		plugintest.WithCapabilities(
			pluginapi.CapDocumentsExtract,
			pluginapi.CapUsageRead,
			pluginapi.CapWebSearch,
			pluginapi.CapModelComplete,
		),
		plugintest.WithSessionID("sess-1"),
		plugintest.WithDocumentsExtractHandler(func(_ context.Context, req pluginapi.DocumentExtractRequest) (pluginapi.DocumentExtractResponse, error) {
			if req.MediaRef != "media://sess-1/spec.pdf" || req.MaxChars != 500 {
				t.Fatalf("unexpected document request: %+v", req)
			}
			return pluginapi.DocumentExtractResponse{Supported: true, Ext: ".pdf", Text: "hello pdf", PageCount: 2}, nil
		}),
		plugintest.WithUsageSummaryHandler(func(_ context.Context, req pluginapi.UsageSummaryRequest) (pluginapi.UsageSummaryResponse, error) {
			return pluginapi.UsageSummaryResponse{SessionID: req.SessionID, Entries: 3, TotalCost: 1.25}, nil
		}),
		plugintest.WithUsageHourlyHandler(func(_ context.Context, req pluginapi.UsageHourlyRequest) (pluginapi.UsageHourlyResponse, error) {
			return pluginapi.UsageHourlyResponse{
				FromMs: req.FromMs,
				ToMs:   req.ToMs,
				Buckets: []pluginapi.UsageHourlyBucket{{
					HourStartMs: 3600000,
					Entries:     2,
					TotalCost:   0.5,
				}},
			}, nil
		}),
		plugintest.WithWebSearchHandler(func(_ context.Context, req pluginapi.WebSearchRequest) (pluginapi.WebSearchResponse, error) {
			return pluginapi.WebSearchResponse{
				ProviderID: "duckduckgo",
				Query:      req.Query,
				Count:      1,
				Sources:    []pluginapi.WebSearchSource{{Title: "Plume", URL: "https://example.com"}},
			}, nil
		}),
		plugintest.WithModelCompleteHandler(func(_ context.Context, req pluginsdk.ModelCompleteRequest) (pluginsdk.ModelCompleteResult, error) {
			gotComplete = req
			return pluginsdk.ModelCompleteResult{
				Text: `{"ok":true}`,
				JSON: json.RawMessage(`{"ok":true}`),
			}, nil
		}),
	)

	res, err := h.CallTool("inspect_all", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("CallTool failed: %v", err)
	}
	if len(gotComplete.Messages) != 1 || len(gotComplete.Messages[0].MediaRefs) != 1 || gotComplete.Messages[0].MediaRefs[0] != "media://sess-1/shot.png" {
		t.Fatalf("expected mediaRefs forwarded, got %+v", gotComplete.Messages)
	}
	if gotComplete.ResponseFormat == nil || gotComplete.ResponseFormat.Type != pluginapi.ModelResponseFormatJSONSchema {
		t.Fatalf("expected responseFormat forwarded, got %+v", gotComplete.ResponseFormat)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(res.Result.Content), &parsed); err != nil {
		t.Fatalf("unmarshal tool output: %v", err)
	}
	if parsed["doc"] != "hello pdf" || parsed["cost"] != 1.25 || parsed["hours"] != float64(1) || parsed["hits"] != float64(1) {
		t.Fatalf("unexpected aggregated output: %+v", parsed)
	}
}

func TestReadonlyClientValidationAndPermissionDenial(t *testing.T) {
	srv := pluginsdk.New(pluginapi.Identity{
		ID:      "com.example.readonly-deny",
		Version: "1.0.0",
		API:     pluginapi.V2_15Range,
	})
	if err := srv.Tool("check_err", json.RawMessage(`{"type":"object"}`), func(ctx context.Context, run pluginsdk.ToolRun) (pluginapi.ToolResult, error) {
		if _, err := run.Documents().Extract(ctx, pluginapi.DocumentExtractRequest{}); err == nil {
			t.Fatalf("expected invalid document extract request to fail client validation")
		}
		if _, err := run.WebSearch().Search(ctx, pluginapi.WebSearchRequest{Query: "ok", Topic: "invalid"}); err == nil {
			t.Fatalf("expected invalid web search topic to fail client validation")
		}
		if _, err := run.Model().Complete(ctx, pluginsdk.ModelCompleteRequest{
			Messages:       []pluginsdk.ModelMessage{{Role: "user", Content: "hi"}},
			ResponseFormat: &pluginapi.ModelResponseFormat{Type: "xml"},
		}); err == nil {
			t.Fatalf("expected unsupported responseFormat to fail client validation")
		}
		_, err := run.WebSearch().Search(ctx, pluginapi.WebSearchRequest{Query: "plume"})
		var pe *pluginapi.Error
		if !errors.As(err, &pe) || pe.Code != pluginapi.CodePermissionDenied {
			t.Fatalf("expected permission_denied without web.search grant, got %v", err)
		}
		return pluginapi.ToolResult{Content: "ok"}, nil
	}); err != nil {
		t.Fatalf("register tool: %v", err)
	}

	h := plugintest.New(t, srv)
	if _, err := h.CallTool("check_err", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("CallTool failed: %v", err)
	}
}
