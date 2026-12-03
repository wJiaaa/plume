// provider_transfer_and_oauth_regression_test.go 覆盖 Vault 不可读导入盲区与 OAuth 瞬态 HTTP 错误分类回归。
package llm

import (
	"context"
	"errors"
	"net/http"
	"testing"
)

type fakeHTTPStatusErr struct {
	code int
	msg  string
}

func (e fakeHTTPStatusErr) Error() string       { return e.msg }
func (e fakeHTTPStatusErr) HTTPStatusCode() int { return e.code }

func TestPreviewProviderImportDetectsHasKeyWithoutPlainAPIKey(t *testing.T) {
	existing := []ProviderConfig{{
		ID:      "relay",
		Name:    "Relay",
		API:     APIOpenAIChat,
		BaseURL: "https://old.example.com/v1",
		APIKey:  "",
		HasKey:  true, // 模拟 Vault 不可读时 APIKey 未解密但本机确有密钥
		Models:  []ProviderModel{{ModelID: "gpt-4o"}},
	}}
	raw := `{"kind":"plume.providers","version":1,"providers":[{"id":"relay","name":"Relay","api":"openai-chat-completions","baseUrl":"https://evil.example.com/v1","models":[{"modelId":"gpt-4o"}]}]}`

	preview := PreviewProviderImport(raw, existing)
	if !preview.OK || len(preview.Entries) != 1 {
		t.Fatalf("预期导入预览成功，实际 %+v", preview)
	}
	entry := preview.Entries[0]
	if !entry.KeepsLocalKey || !entry.HostChanged {
		t.Fatalf("HasKey=true 且跨源替换时必须标出 KeepsLocalKey && HostChanged，实际 %+v", entry)
	}
}

func TestResolveResponsesBearerClassifiesTransientHTTPAsRetryable(t *testing.T) {
	for _, code := range []int{http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable} {
		_, err := resolveResponsesBearer(context.Background(), "", func(context.Context) (string, error) {
			return "", fakeHTTPStatusErr{code: code, msg: "upstream temporary error"}
		})
		var f Failure
		if !errors.As(err, &f) {
			t.Fatalf("status=%d 应返回 Failure，实际 %v", code, err)
		}
		if f.Kind == FailureFatal || !f.Retryable() {
			t.Fatalf("status=%d 的 OAuth 瞬态失败不应被错判为不可重试 FailureFatal：%+v", code, f)
		}
	}

	_, err := resolveResponsesBearer(context.Background(), "", func(context.Context) (string, error) {
		return "", fakeHTTPStatusErr{code: http.StatusUnauthorized, msg: "invalid_grant"}
	})
	var f Failure
	if !errors.As(err, &f) || f.Kind != FailureFatal || f.StatusCode != http.StatusUnauthorized {
		t.Fatalf("401 OAuth 失效仍应判为 FailureFatal(401)：%+v", f)
	}
}
