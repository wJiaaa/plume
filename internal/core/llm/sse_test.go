package llm

import (
	"net/http"
	"net/url"
	"testing"
)

func TestDefaultStreamHTTPClientProxyPolicy(t *testing.T) {
	tr, ok := DefaultStreamHTTPClient.Transport.(*http.Transport)
	if !ok || tr == nil || tr.Proxy == nil {
		t.Fatalf("DefaultStreamHTTPClient 应配置带 Proxy 回调的 *http.Transport")
	}

	// 验证回环地址在存在环境变量代理时仍强制直连，确保本地推理服务与 httptest.Server 不受代理干扰。
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:7890")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:7890")
	t.Setenv("NO_PROXY", "")

	for _, raw := range []string{
		"http://127.0.0.1:11434/v1/chat/completions",
		"http://localhost:11434/v1/chat/completions",
		"http://[::1]:11434/v1/chat/completions",
	} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		got, err := tr.Proxy(&http.Request{URL: u})
		if err != nil {
			t.Fatalf("回环地址 %s 代理查询不应报错: %v", raw, err)
		}
		if got != nil {
			t.Fatalf("回环地址 %s 应直连，got proxy=%s", raw, got)
		}
	}

	// 验证存在显式环境变量代理时，公网 LLM 请求优先命中环境代理配置。
	pubURL, err := url.Parse("https://api.example.com/v1/messages")
	if err != nil {
		t.Fatal(err)
	}
	got, err := tr.Proxy(&http.Request{URL: pubURL})
	if err != nil {
		t.Fatalf("公网地址代理查询失败: %v", err)
	}
	if got == nil || got.String() != "http://127.0.0.1:7890" {
		t.Fatalf("期望命中 HTTPS_PROXY=http://127.0.0.1:7890，got=%v", got)
	}
}
