package llm

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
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

type countingReadCloser struct {
	r    io.Reader
	read int
}

func (c *countingReadCloser) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.read += n
	return n, err
}

func (c *countingReadCloser) Close() error { return nil }

func TestValidateSSEHTTPResponse(t *testing.T) {
	t.Run("accepts_event_stream_with_charset", func(t *testing.T) {
		body := &countingReadCloser{r: strings.NewReader("data: ok\n\n")}
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Header:     http.Header{"Content-Type": []string{"text/event-stream; charset=utf-8"}},
			Body:       body,
		}
		if err := ValidateSSEHTTPResponse(resp); err != nil {
			t.Fatalf("合法 text/event-stream; charset=utf-8 应放行，got=%v", err)
		}
		if body.read != 0 {
			t.Fatalf("放行时不应提前消费响应体，实际读取 %d 字节", body.read)
		}
	})

	t.Run("classifies_non_200_with_limited_body", func(t *testing.T) {
		oversized := `{"error":{"message":"rate limit hit"}}` + strings.Repeat(" ", 16384)
		body := &countingReadCloser{r: strings.NewReader(oversized)}
		resp := &http.Response{
			StatusCode: http.StatusTooManyRequests,
			Status:     "429 Too Many Requests",
			Header:     http.Header{"Retry-After": []string{"5"}},
			Body:       body,
		}
		err := ValidateSSEHTTPResponse(resp)
		var fail Failure
		if !errors.As(err, &fail) || fail.Kind != FailureUpstream || fail.StatusCode != http.StatusTooManyRequests || fail.RetryAfter != 5*time.Second {
			t.Fatalf("非 200 响应分类异常：err=%v", err)
		}
		if body.read > maxSSEErrorBodyBytes {
			t.Fatalf("非 200 响应体读取超过 8192 字节上限：read=%d", body.read)
		}
	})

	for _, tc := range []struct {
		name        string
		contentType string
		body        string
		wantContain string
	}{
		{
			name:        "rejects_200_text_html",
			contentType: "text/html; charset=utf-8",
			body:        "<html><body>nginx 502 error</body></html>",
			wantContain: "nginx 502 error",
		},
		{
			name:        "rejects_200_application_json",
			contentType: "application/json",
			body:        `{"error":{"message":"backend offline"}}`,
			wantContain: "backend offline",
		},
		{
			name:        "rejects_200_missing_content_type",
			contentType: "",
			body:        "plain fallback page",
			wantContain: "plain fallback page",
		},
		{
			name:        "rejects_200_oversized_html_with_bounded_snippet",
			contentType: "text/html",
			body:        "<html>" + strings.Repeat("A", 20000) + "</html>",
			wantContain: "<html>AAA",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hdr := make(http.Header)
			if tc.contentType != "" {
				hdr.Set("Content-Type", tc.contentType)
			}
			body := &countingReadCloser{r: strings.NewReader(tc.body)}
			resp := &http.Response{
				StatusCode: http.StatusOK,
				Status:     "200 OK",
				Header:     hdr,
				Body:       body,
			}
			err := ValidateSSEHTTPResponse(resp)
			var fail Failure
			if !errors.As(err, &fail) || fail.Kind != FailureUpstream || fail.StatusCode != http.StatusOK {
				t.Fatalf("200 异常 Content-Type(%q) 应返回 FailureUpstream(200)，got=%v", tc.contentType, err)
			}
			if !strings.Contains(fail.Detail, tc.wantContain) {
				t.Fatalf("Detail 应包含摘要 %q，got=%q", tc.wantContain, fail.Detail)
			}
			if body.read > maxSSEErrorBodyBytes {
				t.Fatalf("异常 200 响应体读取超过 8192 字节上限：read=%d", body.read)
			}
			if len([]rune(fail.Detail)) > maxSSEBodySnippet+128 {
				t.Fatalf("Detail 长度未按限长摘要截断：runes=%d", len([]rune(fail.Detail)))
			}
		})
	}
}
