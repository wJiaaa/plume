package images

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestClassifyHTTPResponseParsesRetryAfterHeader(t *testing.T) {
	hdr := http.Header{}
	hdr.Set("Retry-After", "75")
	err := ClassifyHTTPResponse(429, hdr, `{"error":"rate_limit_exceeded"}`)
	if err.Kind != ErrQuota || err.RetryAfterMs != 75_000 {
		t.Fatalf("expected ErrQuota with 75000ms retry-after, got kind=%s retryAfterMs=%d", err.Kind, err.RetryAfterMs)
	}

	future := time.Now().Add(90 * time.Second).UTC().Format(http.TimeFormat)
	hdrDate := http.Header{}
	hdrDate.Set("Retry-After", future)
	errDate := ClassifyHTTPResponse(429, hdrDate, `{"error":"quota exceeded"}`)
	if errDate.Kind != ErrQuota || errDate.RetryAfterMs < 60_000 || errDate.RetryAfterMs > 100_000 {
		t.Fatalf("expected HTTP-date Retry-After ~90s, got %dms", errDate.RetryAfterMs)
	}
}

func TestGenerateRetriesTransient5xxWithOnRetryAndNeverRetriesQuotaOrAuth(t *testing.T) {
	_, b64 := tinyPNGBase64(t)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		if n == 1 {
			w.Header().Set("Retry-After", "0.01")
			http.Error(w, "bad gateway", http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{{"b64_json": b64}},
		})
	}))
	defer srv.Close()

	cli := NewClient(nil)
	var retries int
	res, err := cli.Generate(context.Background(), Request{
		BaseURL: srv.URL,
		ModelID: "gpt-image-1",
		Prompt:  "a misty harbor",
		OnRetry: func(attempt int, delayMs int64, reason string) {
			retries++
		},
	})
	if err != nil {
		t.Fatalf("expected transient 502 retry to succeed, got err=%v", err)
	}
	if len(res.Images) != 1 || hits.Load() != 2 || retries != 1 {
		t.Fatalf("unexpected retry metrics: imgs=%d hits=%d retries=%d", len(res.Images), hits.Load(), retries)
	}

	// 429 配额错误即使配置 OnRetry 也绝不重试
	var quotaHits atomic.Int32
	quotaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		quotaHits.Add(1)
		w.Header().Set("Retry-After", "120")
		http.Error(w, `{"error":"insufficient_quota"}`, http.StatusTooManyRequests)
	}))
	defer quotaSrv.Close()

	quotaRetries := 0
	_, qErr := cli.Generate(context.Background(), Request{
		BaseURL: quotaSrv.URL,
		ModelID: "gpt-image-1",
		Prompt:  "test",
		OnRetry: func(int, int64, string) { quotaRetries++ },
	})
	var apiErr *APIError
	if !errors.As(qErr, &apiErr) || apiErr.Kind != ErrQuota || apiErr.RetryAfterMs != 120_000 {
		t.Fatalf("expected ErrQuota with 120s retry-after, got %v", qErr)
	}
	if quotaHits.Load() != 1 || quotaRetries != 0 {
		t.Fatalf("quota error must not retry: hits=%d retries=%d", quotaHits.Load(), quotaRetries)
	}
}
