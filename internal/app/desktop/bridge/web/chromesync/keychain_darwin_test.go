//go:build darwin

package chromesync

import (
	"context"
	"errors"
	"testing"
	"time"
)

// 只用假命令验证退出码与超时，不碰系统钥匙串。
func TestKeychainSecretTellsRefusalFromTemporaryFailure(t *testing.T) {
	run := func(script string) error {
		_, err := keychainSecret(context.Background(), time.Minute, "/bin/sh", "-c", script)
		return err
	}
	for _, script := range []string{"exit 128", "exit 51"} {
		if err := run(script); !errors.Is(err, ErrKeychainDenied) || !needsUserAction(err) {
			t.Errorf("%q 是用户拒绝，应暂停，got %v", script, err)
		}
	}
	// 44 找不到条目，36 钥匙串锁着没法弹框：都会自己好，不该停。
	for _, script := range []string{"exit 44", "exit 36", "kill -9 $$"} {
		if err := run(script); !errors.Is(err, ErrKeychainUnavailable) || needsUserAction(err) {
			t.Errorf("%q 应算暂时读不到，got %v", script, err)
		}
	}
	if out, err := keychainSecret(context.Background(), time.Minute, "/bin/sh", "-c", "echo ok"); err != nil || string(out) != "ok\n" {
		t.Errorf("正常输出应原样返回，got %q %v", out, err)
	}
}

func TestKeychainSecretGivesUpWhenNobodyAnswers(t *testing.T) {
	started := time.Now()
	_, err := keychainSecret(context.Background(), 50*time.Millisecond, "/bin/sh", "-c", "exec sleep 30")
	if !errors.Is(err, ErrKeychainUnavailable) || !needsUserAction(err) {
		t.Fatalf("到点没人理应停下来等用户，不再反复弹框，got %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := keychainSecret(ctx, time.Minute, "/bin/sh", "-c", "exec sleep 30"); err == nil || needsUserAction(err) {
		t.Fatalf("关掉同步时收回命令不算用户没理，got %v", err)
	}
	if spent := time.Since(started); spent > 20*time.Second {
		t.Fatalf("到点应收回命令，实际等了 %s", spent)
	}
	if chromeKeychainTimeout != time.Minute {
		t.Fatalf("钥匙串弹框最多等 60 秒，got %s", chromeKeychainTimeout)
	}
}

func TestReadCookiesReportsKeychainRefusal(t *testing.T) {
	root, dbPath := newTestChromeRoot(t)
	enc := encryptTestChromeCookie(t, []byte("0123456789abcdef"), ".example.com", "secret", true)
	writeTestCookieDB(t, dbPath, enc, "sid")
	for _, cause := range []error{ErrKeychainDenied, ErrKeychainUnanswered} {
		reader := &darwinChromeReader{dataDir: root, keyLoader: func(context.Context) ([]byte, error) { return nil, cause }}
		if _, err := reader.ReadCookies(context.Background(), "Default"); !errors.Is(err, cause) {
			t.Fatalf("用户拒绝或没理会都要如实传给同步引擎，want %v got %v", cause, err)
		}
	}
}
