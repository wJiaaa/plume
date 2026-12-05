//go:build darwin

// chrome_sync_darwin_test.go 验证 macOS Keychain 不可用或报错时遇加密 Cookie 立即返回脱敏错误，绝不写入空值 Cookie。
package browser

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestChromeSyncDarwinKeychainErrorNeverWritesEmptyCookie(t *testing.T) {
	futureChromeMicros := (time.Now().Add(time.Hour).Unix() + chromeEpochOffsetSeconds) * 1_000_000
	rows := [][]any{
		{
			"github.com",
			"user_session",
			"/",
			"",                        // plain value 为空
			[]byte("v10encryptedbuf"), // 存在加密 Cookie
			futureChromeMicros,
			int64(1),
			int64(1),
			int64(1),
			"",
			int64(0),
		},
	}

	cookies, err := parseChromeCookieRows(rows, true, nil, errors.New("keychain denied: raw-secret-xyz"), time.Now())
	if !errors.Is(err, ErrKeychainUnavailable) {
		t.Fatalf("expected ErrKeychainUnavailable when keyErr != nil on encrypted cookie, got cookies=%+v err=%v", cookies, err)
	}
	if len(cookies) != 0 {
		t.Fatalf("must NOT emit empty-value cookies on keychain error, got %+v", cookies)
	}
	if msg := redactSyncError(err); strings.Contains(msg, "raw-secret-xyz") {
		t.Fatalf("redacted error must never expose raw keychain details, got %q", msg)
	}
}
