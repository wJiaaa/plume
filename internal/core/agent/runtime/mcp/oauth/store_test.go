package oauth_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"plume/internal/core/agent/runtime/mcp/oauth"
	"plume/internal/infra/storage/vault"
)

func TestStoreUpdateEncryptedRoundTripReopenAndMode(t *testing.T) {
	dataDir := t.TempDir()
	target := oauth.ServerTarget{
		ID:        "srv-roundtrip",
		Name:      "RoundTripOAuth",
		URL:       "https://mcp.example.com/rpc",
		Transport: "http",
	}

	writer := oauth.NewStore(dataDir, vault.New(dataDir))
	err := writer.Update(target, func(rec oauth.Record) *oauth.Record {
		rec.Client = &oauth.ClientInfo{
			ClientID:     "client-1",
			ClientSecret: "secret-client-plain-111",
		}
		rec.Tokens = &oauth.Tokens{
			AccessToken:  "access-plain-111",
			RefreshToken: "refresh-plain-111",
			TokenType:    "Bearer",
		}
		return &rec
	})
	if err != nil {
		t.Fatalf("initial Store.Update failed: %v", err)
	}

	oauthDir := filepath.Join(dataDir, "oauth")
	entries, err := os.ReadDir(oauthDir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected 1 oauth file with no temp leftovers, got %v (err=%v)", entries, err)
	}
	credFile := filepath.Join(oauthDir, entries[0].Name())
	assertOAuthFileSealedAndPrivate(t, credFile, []string{
		"secret-client-plain-111",
		"access-plain-111",
		"refresh-plain-111",
	})

	// 重建全新的 Vault 与 Store 实例，验证密文可完整解密读回。
	reopened := oauth.NewStore(dataDir, vault.New(dataDir))
	rec, err := reopened.Read(target)
	if err != nil {
		t.Fatalf("reopened Read failed: %v", err)
	}
	if rec.Client == nil || rec.Client.ClientSecret != "secret-client-plain-111" {
		t.Fatalf("unexpected reopened client: %+v", rec.Client)
	}
	if rec.Tokens == nil || rec.Tokens.AccessToken != "access-plain-111" || rec.Tokens.RefreshToken != "refresh-plain-111" {
		t.Fatalf("unexpected reopened tokens: %+v", rec.Tokens)
	}

	// 覆盖写入新令牌后，重建对象应读回最新状态且磁盘无明文与临时文件残留。
	err = reopened.Update(target, func(cur oauth.Record) *oauth.Record {
		cur.Tokens = &oauth.Tokens{
			AccessToken:  "access-plain-222",
			RefreshToken: "refresh-plain-222",
			TokenType:    "Bearer",
		}
		return &cur
	})
	if err != nil {
		t.Fatalf("overwrite Store.Update failed: %v", err)
	}
	entries, err = os.ReadDir(oauthDir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected 1 oauth file after overwrite, got %v (err=%v)", entries, err)
	}
	assertOAuthFileSealedAndPrivate(t, credFile, []string{
		"access-plain-111",
		"access-plain-222",
		"refresh-plain-222",
	})

	reopenedAfterUpdate := oauth.NewStore(dataDir, vault.New(dataDir))
	rec2, err := reopenedAfterUpdate.Read(target)
	if err != nil {
		t.Fatalf("reopenedAfterUpdate Read failed: %v", err)
	}
	if rec2.Tokens == nil || rec2.Tokens.AccessToken != "access-plain-222" || rec2.Tokens.RefreshToken != "refresh-plain-222" {
		t.Fatalf("unexpected updated tokens: %+v", rec2.Tokens)
	}
}

func assertOAuthFileSealedAndPrivate(t *testing.T, path string, forbiddenPlaintexts []string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	text := strings.TrimSpace(string(raw))
	if !strings.HasPrefix(text, "plume-sealed:v1:") {
		t.Fatalf("expected plume-sealed:v1: ciphertext, got %q", text)
	}
	for _, secret := range forbiddenPlaintexts {
		if strings.Contains(text, secret) {
			t.Fatalf("plaintext secret %q leaked to disk file %s", secret, path)
		}
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat %s: %v", path, err)
		}
		if got := info.Mode().Perm(); got != 0o600 {
			t.Fatalf("expected oauth store mode 0600, got %04o", got)
		}
	}
}
