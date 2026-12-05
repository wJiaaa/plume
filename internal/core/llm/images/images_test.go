package images

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func tinyPNGBase64(t *testing.T) ([]byte, string) {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	img.SetNRGBA(0, 0, color.NRGBA{R: 120, G: 200, B: 90, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	raw := buf.Bytes()
	return raw, base64.StdEncoding.EncodeToString(raw)
}

func TestOpenRouterPrefersChatAnd404FallbackRemembersRoute(t *testing.T) {
	if !IsOpenRouterBaseURL("https://openrouter.ai/api/v1") {
		t.Fatal("expected openrouter detection")
	}
	c := NewClient(nil)
	if got := c.PreferredProtocol("https://openrouter.ai/api/v1", "google/gemini-2.5-flash-image"); got != ProtocolChat {
		t.Fatalf("expected openrouter to prefer chat protocol, got %s", got)
	}

	_, b64 := tinyPNGBase64(t)
	var imgHits, chatHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/images/generations":
			imgHits.Add(1)
			http.Error(w, "not found", http.StatusNotFound)
		case "/v1/chat/completions":
			chatHits.Add(1)
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mods, _ := body["modalities"].([]any)
			if len(mods) != 2 {
				http.Error(w, "missing modalities", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{
					"message": map[string]any{
						"images": []map[string]any{{
							"image_url": map[string]any{"url": "data:image/png;base64," + b64},
						}},
					},
				}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// 首次请求：先走 /v1/images/generations 收到 404，自动回退 /v1/chat/completions 并记忆
	res1, err := c.Generate(context.Background(), Request{
		BaseURL:     srv.URL,
		ModelID:     "demo-img",
		Prompt:      "a serene lake",
		Count:       1,
		AspectRatio: "16:9",
		Quality:     QualityHigh,
		Background:  BackgroundOpaque,
	})
	if err != nil {
		t.Fatalf("first generate failed: %v", err)
	}
	if res1.Protocol != ProtocolChat || len(res1.Images) != 1 {
		t.Fatalf("unexpected res1: proto=%s count=%d", res1.Protocol, len(res1.Images))
	}
	if imgHits.Load() != 1 || chatHits.Load() != 1 {
		t.Fatalf("expected 1 images + 1 chat hit, got %d / %d", imgHits.Load(), chatHits.Load())
	}

	// 第二次同 baseUrl+modelId 请求：直接走记忆的 chat 路由，不再打 404 的 images 端点
	res2, err := c.Generate(context.Background(), Request{
		BaseURL: srv.URL,
		ModelID: "demo-img",
		Prompt:  "a misty mountain",
	})
	if err != nil || res2.Protocol != ProtocolChat {
		t.Fatalf("second generate failed: err=%v proto=%s", err, res2.Protocol)
	}
	if imgHits.Load() != 1 || chatHits.Load() != 2 {
		t.Fatalf("expected remembered route avoiding images 404, got img=%d chat=%d", imgHits.Load(), chatHits.Load())
	}
}

func TestImagesEditsMultipartAndNoFallbackOnAuthQuotaPolicy(t *testing.T) {
	raw, b64 := tinyPNGBase64(t)
	var editsHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/images/edits":
			editsHits.Add(1)
			if !strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data;") {
				http.Error(w, "expected multipart", http.StatusBadRequest)
				return
			}
			if err := r.ParseMultipartForm(4 << 20); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if r.FormValue("background") != "transparent" || r.FormValue("n") != "2" {
				http.Error(w, "unexpected form fields", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{"b64_json": b64},
					{"b64_json": b64},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := NewClient(nil)
	res, err := c.Generate(context.Background(), Request{
		BaseURL:    srv.URL,
		ModelID:    "gpt-image-1",
		Prompt:     "make background transparent",
		Count:      2,
		Quality:    QualityMax,
		Background: BackgroundTransparent,
		Images:     []InputImage{{Name: "src.png", MediaType: "image/png", Data: raw}},
	})
	if err != nil {
		t.Fatalf("edits failed: %v", err)
	}
	if res.Protocol != ProtocolImages || len(res.Images) != 2 || editsHits.Load() != 1 {
		t.Fatalf("unexpected edits result: proto=%s n=%d hits=%d", res.Protocol, len(res.Images), editsHits.Load())
	}

	// 验证 401/429/400拒审 绝不回退另一协议
	cases := []struct {
		name   string
		status int
		body   string
		kind   ErrorKind
	}{
		{"auth401", 401, `{"error":"invalid_api_key"}`, ErrAuth},
		{"quota429", 429, `{"error":"rate_limit_exceeded"}`, ErrQuota},
		{"policy400", 400, `{"error":"content_policy_violation"}`, ErrPolicy},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var hits atomic.Int32
			errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				http.Error(w, tc.body, tc.status)
			}))
			defer errSrv.Close()

			cli := NewClient(nil)
			_, err := cli.Generate(context.Background(), Request{
				BaseURL: errSrv.URL,
				ModelID: "gpt-image-1",
				Prompt:  "test",
			})
			var apiErr *APIError
			if !errors.As(err, &apiErr) || apiErr.Kind != tc.kind {
				t.Fatalf("want %s error, got %v", tc.kind, err)
			}
			if hits.Load() != 1 {
				t.Fatalf("expected zero fallback/retry for %s, got %d requests", tc.kind, hits.Load())
			}
		})
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDownloadImageURLSSRFAndRedirectProtection(t *testing.T) {
	// L3-18: 默认仅允许 http/https 公网目标，拒绝 file/ftp/回环/私网/链路本地及向内网重定向
	cli := NewClient(nil)
	blocked := []string{
		"file:///etc/passwd",
		"ftp://8.8.8.8/a.png",
		"http://127.0.0.1:8080/secret.png",
		"http://[::1]:8080/secret.png",
		"http://localhost/secret.png",
		"http://169.254.169.254/latest/meta-data/",
		"http://10.0.0.1/internal.png",
		"http://192.168.1.1/internal.png",
		"http://100.64.0.1/cgnat.png",
	}
	for _, u := range blocked {
		if _, _, err := cli.downloadImageURL(context.Background(), u); err == nil {
			t.Fatalf("expected SSRF target %q to be rejected", u)
		}
	}

	// 公网 URL 返回 302 重定向到回环地址时，CheckRedirect 必须实时拦截且不访问内网
	loopbackReached := false
	redirectCli := NewClient(&http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Hostname() == "127.0.0.1" {
				loopbackReached = true
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("leaked"))}, nil
			}
			h := make(http.Header)
			h.Set("Location", "http://127.0.0.1:9999/internal.png")
			return &http.Response{StatusCode: http.StatusFound, Header: h, Body: io.NopCloser(strings.NewReader(""))}, nil
		}),
	})
	if _, _, err := redirectCli.downloadImageURL(context.Background(), "https://8.8.8.8/image.png"); err == nil {
		t.Fatal("expected redirect to loopback to be blocked")
	}
	if loopbackReached {
		t.Fatal("redirect to 127.0.0.1 should never have executed")
	}

	// 显式测试开关允许本地 httptest 服务器图片下载
	pngRaw, _ := tinyPNGBase64(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngRaw)
	}))
	defer srv.Close()

	// 未开开关前拒绝 httptest 回环 URL
	if _, _, err := cli.downloadImageURL(context.Background(), srv.URL+"/ok.png"); err == nil {
		t.Fatal("expected httptest loopback URL to be blocked by default")
	}
	// 开启显式测试开关后正常下载
	cli.SetAllowPrivateDownloadForTest(true)
	got, mt, err := cli.downloadImageURL(context.Background(), srv.URL+"/ok.png")
	if err != nil || mt != "image/png" || !bytes.Equal(got, pngRaw) {
		t.Fatalf("expected allowed test download to succeed: err=%v mt=%q len=%d", err, mt, len(got))
	}
}
