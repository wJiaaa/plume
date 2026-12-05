// chrome_sync_test.go 验证 Chrome Cookie 单向含删同步、保留仅 Plume 站点登录 Cookie、
// 跳过分区 Cookie、FDA 权限错误上报、关闭开关清除以及 Cookie 明文严禁泄漏到日志/错误文本。
package browser

import (
	"context"
	"strings"
	"sync"
	"testing"
)

type fakeCookieReader struct {
	mu      sync.Mutex
	err     error
	cookies []SyncCookie
}

func (r *fakeCookieReader) CheckAccess(string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.err
}

func (r *fakeCookieReader) ReadCookies(_ context.Context, _ string) ([]SyncCookie, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return nil, r.err
	}
	return append([]SyncCookie(nil), r.cookies...), nil
}

type fakeCookieSink struct {
	mu      sync.Mutex
	cookies map[string]SyncCookie
}

func newFakeCookieSink() *fakeCookieSink {
	return &fakeCookieSink{cookies: map[string]SyncCookie{}}
}

func (s *fakeCookieSink) SetCookie(c SyncCookie) error {
	s.mu.Lock()
	s.cookies[c.Key()] = c
	s.mu.Unlock()
	return nil
}

func (s *fakeCookieSink) DeleteCookie(c SyncCookie) error {
	s.mu.Lock()
	delete(s.cookies, c.Key())
	s.mu.Unlock()
	return nil
}

func (s *fakeCookieSink) Has(c SyncCookie) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.cookies[c.Key()]
	return ok
}

func TestChromeSyncOneWayDeletePreservePlumeSkipPartitionedAndClearOnDisable(t *testing.T) {
	secretValue := "super-secret-session-token-999"
	plumeOnly := SyncCookie{Domain: "plume-only.example.com", Path: "/", Name: "sid", Value: "plume-local-login"}
	chromeNormal := SyncCookie{Domain: "github.com", Path: "/", Name: "user_session", Value: secretValue, Secure: true, HTTPOnly: true}
	chromeRemoved := SyncCookie{Domain: "docs.example.com", Path: "/", Name: "auth", Value: "old-val"}
	chromePartitioned := SyncCookie{Domain: "embed.example.com", Path: "/", Name: "part", Value: "p-val", Partitioned: true}

	// 1. Cookie.String() 绝不暴露明文 Value。
	if strings.Contains(chromeNormal.String(), secretValue) {
		t.Fatalf("SyncCookie.String must redact value, got %q", chromeNormal.String())
	}

	sink := newFakeCookieSink()
	_ = sink.SetCookie(plumeOnly)

	reader := &fakeCookieReader{cookies: []SyncCookie{chromeNormal, chromeRemoved, chromePartitioned}}
	syncer := NewChromeSyncer(reader, sink)
	syncer.status.Supported = true // 全平台无头测试同步核心逻辑

	// 2. 首次同步：写入未分区 Chrome Cookie，跳过分区 Cookie，保留 Plume 独有 Cookie。
	if err := syncer.SyncOnce(context.Background()); err != nil {
		t.Fatalf("first SyncOnce failed: %v", err)
	}
	if !sink.Has(chromeNormal) || !sink.Has(chromeRemoved) {
		t.Fatal("expected non-partitioned Chrome cookies synced")
	}
	if sink.Has(chromePartitioned) {
		t.Fatal("partitioned cookie must be skipped")
	}
	if !sink.Has(plumeOnly) {
		t.Fatal("Plume-only cookie must be preserved")
	}
	st := syncer.Status()
	if st.SyncedCount != 2 || st.SkippedPart != 1 {
		t.Fatalf("unexpected sync status: %+v", st)
	}

	// 3. 单向含删：Chrome 侧删掉 chromeRemoved 后，同步从 Plume 移除它，但保留 plumeOnly。
	reader.mu.Lock()
	reader.cookies = []SyncCookie{chromeNormal}
	reader.mu.Unlock()
	if err := syncer.SyncOnce(context.Background()); err != nil {
		t.Fatalf("second SyncOnce failed: %v", err)
	}
	if sink.Has(chromeRemoved) {
		t.Fatal("deleted Chrome cookie should be deleted from Plume")
	}
	if !sink.Has(chromeNormal) || !sink.Has(plumeOnly) {
		t.Fatal("active Chrome cookie and Plume-only cookie must remain")
	}

	// 4. 关闭同步开关时清除全部 Chrome 同步项，同时保留仅 Plume 站点登录 Cookie。
	if err := syncer.Configure(context.Background(), false, "Default"); err != nil {
		t.Fatalf("disable sync failed: %v", err)
	}
	if sink.Has(chromeNormal) {
		t.Fatal("disabling sync must clear synced Chrome cookies")
	}
	if !sink.Has(plumeOnly) {
		t.Fatal("disabling sync must NOT delete Plume-only cookies")
	}

	// 5. FDA 权限不足时标记 NeedsFDA 且错误文案不含任何 Cookie 明文。
	reader.mu.Lock()
	reader.err = ErrFDARequired
	reader.mu.Unlock()
	err := syncer.SyncOnce(context.Background())
	if err == nil || !syncer.Status().NeedsFDA {
		t.Fatalf("expected NeedsFDA=true on ErrFDARequired, err=%v st=%+v", err, syncer.Status())
	}
	if strings.Contains(syncer.Status().LastErrMessage, secretValue) {
		t.Fatal("status error must never leak cookie value")
	}
}
