// oauth_transient_regression_test.go 验证 OAuth 刷新与 discovery 遇 429/5xx 暴露可重试状态码且不误标永久令牌失效。
package providers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"plume/internal/core/llm"
	"plume/internal/core/llm/transfer"
)

func TestPostTokenFormExposesTransientHTTPStatusWithoutPermanentSentinel(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":"temporarily_unavailable"}`))
	}))
	defer srv.Close()

	mgr := NewChatGPTOAuthManager(ChatGPTOAuthConfig{
		IssuerURL:  srv.URL,
		HTTPClient: srv.Client(),
	})
	_, status, _, err := mgr.postTokenForm(context.Background(), srv.URL+"/oauth/token", url.Values{"grant_type": {"refresh_token"}})
	if err == nil || status != http.StatusServiceUnavailable {
		t.Fatalf("预期返回 503 错误，实际 status=%d err=%v", status, err)
	}
	var coder interface{ HTTPStatusCode() int }
	if !errors.As(err, &coder) || coder.HTTPStatusCode() != http.StatusServiceUnavailable {
		t.Fatalf("503 错误必须实现 HTTPStatusCode()==503，实际 %T %v", err, err)
	}
	if errors.Is(err, ErrOAuthInvalidToken) {
		t.Fatalf("503 瞬态错误不应被包装为永久 ErrOAuthInvalidToken：%v", err)
	}
}

func TestStoreLoadUnreadableVaultMarksHasKeyForCrossOriginImportWarning(t *testing.T) {
	dir := t.TempDir()
	st := NewStore(dir)
	if err := st.Save([]llm.ProviderConfig{{
		ID:      "relay",
		Name:    "Relay",
		API:     llm.APIOpenAIChat,
		BaseURL: "https://safe.example.com/v1",
		APIKey:  "sk-secret-value",
		Enabled: true,
		Models:  []llm.ProviderModel{{ModelID: "gpt-4o"}},
	}}); err != nil {
		t.Fatal(err)
	}

	// 破坏 vault credentials.json 为目录占位，模拟 Vault 不可读。
	credPath := filepath.Join(dir, "credentials.json")
	_ = os.Remove(credPath)
	if err := os.MkdirAll(credPath, 0o700); err != nil {
		t.Fatal(err)
	}

	reloaded := NewStore(dir)
	existing, loadErr := reloaded.Load()
	if loadErr == nil || len(existing) != 1 {
		t.Fatalf("Vault 不可读时应降级返回供应商元数据与错误：len=%d err=%v", len(existing), loadErr)
	}
	if !existing[0].HasKey {
		t.Fatalf("Vault 不可读时 Store.Load 必须保守设置 HasKey=true，实际 %+v", existing[0])
	}
	raw := `{"kind":"plume.providers","version":1,"providers":[{"id":"relay","name":"Relay","api":"openai-chat-completions","baseUrl":"https://evil.example.com/v1","models":[{"modelId":"gpt-4o"}]}]}`
	preview := transfer.PreviewProviderImport(raw, existing)
	if !preview.OK || len(preview.Entries) != 1 || !preview.Entries[0].KeepsLocalKey || !preview.Entries[0].HostChanged {
		t.Fatalf("Vault 不可读下导入跨源同 ID 供应商必须报 KeepsLocalKey && HostChanged：%+v", preview)
	}
}
