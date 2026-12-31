package images

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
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

type stubTokenHTTPError struct {
	code int
	msg  string
}

func (e stubTokenHTTPError) Error() string       { return e.msg }
func (e stubTokenHTTPError) HTTPStatusCode() int { return e.code }

func TestGenerateRetriesTransientTokenSourceAndNilOnRetry(t *testing.T) {
	_, b64 := tinyPNGBase64(t)

	// 1. 瞬态 TokenSource 错误（*url.Error / DeadlineExceeded / 429 / 503）在 OnRetry==nil 时也应重试并成功。
	transientErrs := []struct {
		name string
		err  error
	}{
		{"url_error", &url.Error{Op: "Post", URL: "https://auth.example.com/token", Err: errors.New("connection reset")}},
		{"deadline", context.DeadlineExceeded},
		{"http_429", stubTokenHTTPError{code: http.StatusTooManyRequests, msg: "token rate limited"}},
		{"http_503", stubTokenHTTPError{code: http.StatusServiceUnavailable, msg: "token service unavailable"}},
	}
	t.Run("transient_token_source", func(t *testing.T) {
		for _, tc := range transientErrs {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				var tokCalls atomic.Int32
				var gotAuth string
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					gotAuth = r.Header.Get("Authorization")
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{"b64_json": b64}}})
				}))
				defer srv.Close()

				cli := NewClient(nil)
				res, err := cli.Generate(context.Background(), Request{
					BaseURL: srv.URL,
					ModelID: "gpt-image-1",
					Prompt:  "lighthouse",
					TokenSource: func(context.Context) (string, error) {
						if tokCalls.Add(1) == 1 {
							return "", tc.err
						}
						return "fresh-tok", nil
					},
				})
				if err != nil || len(res.Images) != 1 || tokCalls.Load() != 2 || gotAuth != "Bearer fresh-tok" {
					t.Fatalf("transient token error %s retry failed: err=%v imgs=%d calls=%d auth=%q", tc.name, err, len(res.Images), tokCalls.Load(), gotAuth)
				}
			})
		}
	})

	// 2. 永久 TokenSource 认证错误立返 ErrAuth，绝不重试。
	var permCalls atomic.Int32
	cli := NewClient(nil)
	_, err := cli.Generate(context.Background(), Request{
		BaseURL: "https://api.example.com",
		ModelID: "gpt-image-1",
		Prompt:  "lighthouse",
		TokenSource: func(context.Context) (string, error) {
			permCalls.Add(1)
			return "", errors.New("refresh token revoked")
		},
	})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Kind != ErrAuth || permCalls.Load() != 1 {
		t.Fatalf("permanent token error must fail fast with ErrAuth: err=%v calls=%d", err, permCalls.Load())
	}

	// 3. OnRetry == nil 时瞬态 502 仍自动重试并在每次重试重新调用 TokenSource 刷新令牌。
	var srvHits, refreshCalls atomic.Int32
	var seenAuth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth = append(seenAuth, r.Header.Get("Authorization"))
		if srvHits.Add(1) == 1 {
			w.Header().Set("Retry-After", "0.01")
			http.Error(w, "temporary bad gateway", http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{"b64_json": b64}}})
	}))
	defer srv.Close()

	res, err := cli.Generate(context.Background(), Request{
		BaseURL: srv.URL,
		ModelID: "gpt-image-1",
		Prompt:  "lighthouse",
		TokenSource: func(context.Context) (string, error) {
			if refreshCalls.Add(1) == 1 {
				return "tok-v1", nil
			}
			return "tok-v2", nil
		},
	})
	if err != nil || len(res.Images) != 1 || srvHits.Load() != 2 || refreshCalls.Load() != 2 {
		t.Fatalf("nil OnRetry 502 retry failed: err=%v imgs=%d srvHits=%d refreshCalls=%d", err, len(res.Images), srvHits.Load(), refreshCalls.Load())
	}
	if len(seenAuth) != 2 || seenAuth[0] != "Bearer tok-v1" || seenAuth[1] != "Bearer tok-v2" {
		t.Fatalf("retry must refresh TokenSource per attempt, got headers=%v", seenAuth)
	}
}
