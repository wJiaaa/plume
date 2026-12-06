package image

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"plume/internal/core/agent"
	imgclient "plume/internal/core/llm/images"
	"plume/internal/core/workspace"
)

func TestToolProgressPayloadRetryAndClassifiedErrors(t *testing.T) {
	dir := t.TempDir()
	wsDir := t.TempDir()
	imgB64 := base64.StdEncoding.EncodeToString(makeTestPNGBytes(t, 90, 140, 210))

	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if attempts.Add(1) == 1 {
			w.Header().Set("Retry-After", "0.01")
			http.Error(w, "temporary gateway timeout", http.StatusGatewayTimeout)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{{"b64_json": imgB64, "revised_prompt": "detailed misty harbor"}},
		})
	}))
	defer srv.Close()

	st, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	tool := NewTool(ToolHost{
		DataDir: dir,
		Store:   st,
		Client:  imgclient.NewClient(nil),
		ResolveModel: func(context.Context, string) (ModelEndpoint, error) {
			return ModelEndpoint{BaseURL: srv.URL, ModelID: "gpt-image-1", Name: "GPT Image 1"}, nil
		},
		SessionMetaFor: func(string) SessionMeta {
			return SessionMeta{Title: "海报设计"}
		},
	})

	var mu sync.Mutex
	var liveLog strings.Builder
	tc := &agent.ToolContext{
		SessionID: "s-progress",
		CallID:    "call-progress",
		Scope:     workspace.Scope{CWD: wsDir},
		OnOutput: func(chunk string) {
			mu.Lock()
			liveLog.WriteString(chunk)
			mu.Unlock()
		},
	}

	out := tool.Execute(context.Background(), tc, json.RawMessage(`{"prompt":"harbor at dawn","aspect_ratio":"16:9","count":2,"quality":"high"}`))
	if out.IsError {
		t.Fatalf("expected retry to recover and succeed: %s", out.Content)
	}
	mu.Lock()
	rawLog := liveLog.String()
	mu.Unlock()
	if !strings.Contains(rawLog, `"retry"`) {
		t.Fatalf("expected retry progress chunk in live log, got %q", rawLog)
	}
	last, ok := LastProgressPayload(rawLog)
	if !ok || last.Model != "gpt-image-1" || last.ModelName != "GPT Image 1" || last.Count != 2 || last.StartedAt <= 0 {
		t.Fatalf("unexpected LastProgressPayload: ok=%v payload=%+v", ok, last)
	}

	var det ToolOutputDetails
	if err := json.Unmarshal(out.Details, &det); err != nil {
		t.Fatal(err)
	}
	if det.ModelName != "GPT Image 1" || det.RequestedCount != 2 || len(det.Records) != 1 || det.DurationMs <= 0 {
		t.Fatalf("unexpected details metadata: %+v", det)
	}
	if det.RevisedPrompt != "detailed misty harbor" {
		t.Fatalf("expected revisedPrompt propagated, got %q", det.RevisedPrompt)
	}

	// 验证三类结构化错误分类
	errCases := []struct {
		name         string
		status       int
		retryAfter   string
		body         string
		wantHint     string
		wantRetryMin int64
	}{
		{"billing", 429, "90", `{"error":"insufficient_quota"}`, ErrorHintBilling, 90_000},
		{"auth", 403, "", `{"error":"invalid_api_key"}`, ErrorHintKey, 0},
		{"blocked", 400, "", `{"error":"content_policy rejected"}`, ErrorHintBlocked, 0},
	}
	for _, ec := range errCases {
		t.Run(ec.name, func(t *testing.T) {
			es := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if ec.retryAfter != "" {
					w.Header().Set("Retry-After", ec.retryAfter)
				}
				http.Error(w, ec.body, ec.status)
			}))
			defer es.Close()

			et := NewTool(ToolHost{
				DataDir: dir,
				Store:   st,
				Client:  imgclient.NewClient(nil),
				ResolveModel: func(context.Context, string) (ModelEndpoint, error) {
					return ModelEndpoint{BaseURL: es.URL, ModelID: "gpt-image-1", Name: "GPT Image 1"}, nil
				},
			})
			eOut := et.Execute(context.Background(), &agent.ToolContext{SessionID: "s-err", CallID: "c-" + ec.name}, json.RawMessage(`{"prompt":"test"}`))
			if !eOut.IsError {
				t.Fatalf("expected error output for %s", ec.name)
			}
			var eDet ToolOutputDetails
			if err := json.Unmarshal(eOut.Details, &eDet); err != nil {
				t.Fatal(err)
			}
			if eDet.ErrorInfo == nil || eDet.ErrorInfo.Hint != ec.wantHint {
				t.Fatalf("want hint %q, got %+v", ec.wantHint, eDet.ErrorInfo)
			}
			if ec.wantRetryMin > 0 && eDet.ErrorInfo.RetryAfterMs < ec.wantRetryMin {
				t.Fatalf("want retryAfterMs >= %d, got %d", ec.wantRetryMin, eDet.ErrorInfo.RetryAfterMs)
			}
		})
	}
}

func TestStripAttachmentMarkersKeepsOrdinaryBrackets(t *testing.T) {
	got := StripAttachmentMarkers("把【图片 1】的背景改成【暮色蓝】，去掉路人", []string{"图片 1"})
	want := "把的背景改成【暮色蓝】，去掉路人"
	if got != want {
		t.Fatalf("StripAttachmentMarkers got %q, want %q", got, want)
	}
}
