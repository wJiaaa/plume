package chromesync

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeReader struct {
	mu      sync.Mutex
	cookies []SyncCookie
	err     error
}

func (r *fakeReader) CheckAccess(string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.err
}

func (r *fakeReader) ReadCookies(_ context.Context, _ string) ([]SyncCookie, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return nil, r.err
	}
	return append([]SyncCookie(nil), r.cookies...), nil
}

type selectiveSink struct {
	mu    sync.Mutex
	setFn func(SyncCookie) error
	saved map[string]SyncCookie
}

func (s *selectiveSink) SetCookie(c SyncCookie) error {
	if s.setFn != nil {
		if err := s.setFn(c); err != nil {
			return err
		}
	}
	s.mu.Lock()
	if s.saved == nil {
		s.saved = map[string]SyncCookie{}
	}
	s.saved[c.Key()] = c
	s.mu.Unlock()
	return nil
}

func (s *selectiveSink) DeleteCookie(c SyncCookie) error {
	s.mu.Lock()
	delete(s.saved, c.Key())
	s.mu.Unlock()
	return nil
}

func TestChromeSyncPersistenceAndCleanup(t *testing.T) {
	// ChromeSyncer：单向同步含删、跳过分区 Cookie、保留 Plume 自建 Cookie、清理索引落盘、脱敏不泄密。
	sink := &selectiveSink{saved: map[string]SyncCookie{}}
	plumeOnly := SyncCookie{Domain: ".plume.local", Path: "/", Name: "plume_sid", Value: "keep-me"}
	_ = sink.SetCookie(plumeOnly)

	secretVal := "TOP_SECRET_COOKIE_TOKEN_999"
	reader := &fakeReader{
		cookies: []SyncCookie{
			{Domain: ".example.com", Path: "/", Name: "sid", Value: secretVal, Secure: true, HTTPOnly: true},
			{Domain: ".example.com", Path: "/", Name: "part", Value: "skip-part", Partitioned: true},
		},
	}
	if strings.Contains(reader.cookies[0].String(), secretVal) {
		t.Fatalf("SyncCookie.String leaked plaintext secret value")
	}

	syncer := NewChromeSyncer(reader, sink)
	cleanupPath := filepath.Join(t.TempDir(), "chrome-cleanup.json")
	if err := syncer.LoadCleanupIndex(cleanupPath); err != nil {
		t.Fatalf("LoadCleanupIndex failed: %v", err)
	}
	if err := syncer.SyncOnce(context.Background()); err != nil {
		t.Fatalf("SyncOnce 1 failed: %v", err)
	}
	st := syncer.Status()
	if st.SyncedCount != 1 || st.SkippedPart != 1 {
		t.Fatalf("unexpected sync status: %+v", st)
	}
	if raw, err := os.ReadFile(cleanupPath); err != nil || strings.Contains(string(raw), secretVal) {
		t.Fatalf("cleanup index missing or leaked secret: err=%v", err)
	}

	// 关闭同步清除曾同步项，但完整保留 Plume 独有 Cookie。
	if err := syncer.ClearSynced(); err != nil {
		t.Fatalf("ClearSynced failed: %v", err)
	}
	if _, stillHasChrome := sink.saved[reader.cookies[0].Key()]; stillHasChrome {
		t.Fatalf("synced Chrome cookie should be deleted on ClearSynced")
	}
	if _, keptPlume := sink.saved[plumeOnly.Key()]; !keptPlume {
		t.Fatalf("Plume-only cookie must be preserved on ClearSynced")
	}
}

func TestChromeSyncSkipsIncompatibleCookieWithoutPausing(t *testing.T) {
	for _, raw := range []error{
		errors.New("mygo: cookies: invalid value"),
		errors.New("mygo: cookies: invalid SameSite=None without Secure"),
		errors.New("mygo: cookies: Set could not construct NSHTTPCookie"),
		errors.New("mygo: cookies: Set made NSHTTPCookie {} of {}"),
	} {
		if !errors.Is(NormalizeSetCookieErr(raw), ErrSkipInvalidCookie) {
			t.Fatalf("expected %q normalized to ErrSkipInvalidCookie", raw)
		}
	}
	driverUnavailable := errors.New("browser: native WebView driver unavailable")
	for _, fatal := range []error{
		driverUnavailable,
		errors.New("mygo: cookies: requires macOS 10.15 or newer"),
		errors.New("unexpected sink failure"),
	} {
		if errors.Is(NormalizeSetCookieErr(fatal), ErrSkipInvalidCookie) {
			t.Fatalf("fatal error %q must not be normalized to ErrSkipInvalidCookie", fatal)
		}
	}

	reader := &fakeReader{
		cookies: []SyncCookie{
			{Domain: ".good.example.com", Path: "/", Name: "sid", Value: "ok-token", Secure: true},
			{Domain: ".bad.example.com", Path: "/", Name: "quirky", Value: "bad;val"},
		},
	}
	sink := &selectiveSink{
		setFn: func(c SyncCookie) error {
			if c.Name == "quirky" {
				return NormalizeSetCookieErr(errors.New("mygo: cookies: invalid value"))
			}
			return nil
		},
	}
	syncer := NewChromeSyncer(reader, sink)
	if err := syncer.SyncOnce(context.Background()); err != nil {
		t.Fatalf("SyncOnce should skip single incompatible cookie without error, got %v", err)
	}
	st := syncer.Status()
	if st.Paused || st.SyncedCount != 1 {
		t.Fatalf("expected Paused=false and SyncedCount=1, got %+v", st)
	}

	// 致命驱动错误仍必须触发暂停并暴露错误，绝不静默吞错。
	fatalSink := &selectiveSink{
		setFn: func(SyncCookie) error { return driverUnavailable },
	}
	fatalSyncer := NewChromeSyncer(reader, fatalSink)
	if err := fatalSyncer.SyncOnce(context.Background()); !errors.Is(err, driverUnavailable) {
		t.Fatalf("expected driverUnavailable on fatal sink failure, got %v", err)
	}
	if !fatalSyncer.Status().Paused {
		t.Fatalf("expected Paused=true on fatal sink failure, got %+v", fatalSyncer.Status())
	}
}

type blockingReader struct {
	blockCh chan struct{}
}

func (r *blockingReader) CheckAccess(string) error { return nil }

func (r *blockingReader) ReadCookies(ctx context.Context, _ string) ([]SyncCookie, error) {
	if r.blockCh != nil {
		select {
		case <-r.blockCh:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return nil, nil
}

type noopSink struct{}

func (noopSink) SetCookie(SyncCookie) error    { return nil }
func (noopSink) DeleteCookie(SyncCookie) error { return nil }

func TestChromeSyncRequestStopInterleaving(t *testing.T) {
	reader := &blockingReader{}
	syncer := NewChromeSyncer(reader, noopSink{})
	syncer.mutate(func(next *chromeSyncState) { next.status.Supported = true })
	t.Cleanup(syncer.Stop)

	// 1. 待执行的 RequestConfiguration(true) 被紧随其后的 RequestStop() 抢占，绝不得在停用后反向启动轮询。
	pendingStart := syncer.RequestConfiguration(true, "Default")
	stopFn := syncer.RequestStop()
	if stopFn == nil {
		t.Fatal("RequestStop after RequestConfiguration(true) must return a stop closure")
	}
	if err := pendingStart(context.Background()); !errors.Is(err, context.Canceled) {
		t.Fatalf("superseded RequestConfiguration(true) must abort with context.Canceled, got %v", err)
	}
	stopFn()
	if syncer.IsPolling() || syncer.DesiredRunning() {
		t.Fatalf("superseded start must not leave syncer polling: polling=%v desired=%v", syncer.IsPolling(), syncer.DesiredRunning())
	}

	// 2. 待执行的 RequestStop() 被紧随其后的新 RequestConfiguration(true) 抢占，旧 stopFn 不得误停新启用的轮询。
	if err := syncer.RequestConfiguration(true, "Default")(context.Background()); err != nil {
		t.Fatalf("initial start failed: %v", err)
	}
	staleStop := syncer.RequestStop()
	if staleStop == nil {
		t.Fatal("expected stop closure while polling")
	}
	reEnable := syncer.RequestConfiguration(true, "Default")
	// 先跑旧 stopFn（应因序号落后自动放弃），再跑新 reEnable。
	staleStop()
	if err := reEnable(context.Background()); err != nil {
		t.Fatalf("re-enable start failed: %v", err)
	}
	if !syncer.IsPolling() || !syncer.DesiredRunning() {
		t.Fatalf("stale RequestStop must not stop newer re-enabled syncer: polling=%v desired=%v", syncer.IsPolling(), syncer.DesiredRunning())
	}
	// 即使旧 stopFn 在新 reEnable 完成后才迟到执行，也必须因序号过期放弃而不停掉新轮询。
	staleStop()
	if !syncer.IsPolling() || !syncer.DesiredRunning() {
		t.Fatalf("late stale RequestStop must not kill active re-enabled syncer: polling=%v desired=%v", syncer.IsPolling(), syncer.DesiredRunning())
	}
	// 验证正常 RequestStop 仍能干净停止并清理状态。
	finalStop := syncer.RequestStop()
	if finalStop == nil {
		t.Fatal("final RequestStop expected closure")
	}
	finalStop()
	if syncer.IsPolling() || syncer.DesiredRunning() {
		t.Fatalf("final RequestStop must stop polling: polling=%v desired=%v", syncer.IsPolling(), syncer.DesiredRunning())
	}
}

// waitSyncStatus 等到状态满足条件；轮询有上限，不靠固定时长猜完成时间。
func waitSyncStatus(t *testing.T, syncer *ChromeSyncer, what string, ok func(ChromeSyncStatus) bool) {
	t.Helper()
	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(2 * time.Millisecond)
	defer tick.Stop()
	for !ok(syncer.Status()) {
		select {
		case <-tick.C:
		case <-deadline.C:
			t.Fatalf("等不到%s：%+v", what, syncer.Status())
		}
	}
}

func startTestSync(t *testing.T, reader ChromeCookieReader, sink SessionCookieSink) (*ChromeSyncer, error) {
	t.Helper()
	syncer := NewChromeSyncer(reader, sink)
	syncer.mutate(func(next *chromeSyncState) { next.status.Supported = true })
	syncer.SetInterval(5 * time.Millisecond)
	t.Cleanup(syncer.Stop)
	return syncer, syncer.RequestConfiguration(true, "Default")(context.Background())
}

func TestChromeSyncKeepsPollingAfterTransientFailure(t *testing.T) {
	reader := &fakeReader{
		cookies: []SyncCookie{{Domain: ".example.com", Path: "/", Name: "sid", Value: "v"}},
		err:     errors.New("copy interrupted"),
	}
	syncer, err := startTestSync(t, reader, &selectiveSink{})
	if err == nil {
		t.Fatal("第一次读取失败应如实返回")
	}
	if st := syncer.Status(); st.Paused || !syncer.IsPolling() || st.LastErrMessage == "" {
		t.Fatalf("偶发失败应留下原因并继续轮询，got status=%+v polling=%v", st, syncer.IsPolling())
	}
	reader.mu.Lock()
	reader.err = nil
	reader.mu.Unlock()
	waitSyncStatus(t, syncer, "自动重试成功", func(st ChromeSyncStatus) bool {
		return st.SyncedCount == 1 && st.LastErrMessage == ""
	})
	if !syncer.IsPolling() {
		t.Fatal("重试成功后轮询应仍在运行")
	}
}

func TestChromeSyncPausesWhenAccessIsMissing(t *testing.T) {
	for _, cause := range []error{ErrFDARequired, ErrKeychainDenied, ErrKeychainUnanswered} {
		syncer, err := startTestSync(t, &fakeReader{err: cause}, &selectiveSink{})
		if !errors.Is(err, cause) {
			t.Fatalf("缺授权应如实返回，got %v", err)
		}
		waitSyncStatus(t, syncer, "轮询停下", func(ChromeSyncStatus) bool { return !syncer.IsPolling() })
		if st := syncer.Status(); !st.Paused || st.NeedsFDA != errors.Is(cause, ErrFDARequired) {
			t.Fatalf("%v 应暂停等用户处理，got %+v", cause, st)
		}
	}
}

func TestSyncRetryDelayBacksOffToFiveMinutes(t *testing.T) {
	want := []time.Duration{15 * time.Second, 15 * time.Second, 30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 5 * time.Minute, 5 * time.Minute}
	for failures, delay := range want {
		if got := syncRetryDelay(ChromeSyncInterval, failures); got != delay {
			t.Errorf("连续失败 %d 次应等 %s，got %s", failures, delay, got)
		}
	}
	if got := syncRetryDelay(ChromeSyncInterval, 1000); got != 5*time.Minute {
		t.Errorf("再多也封顶 5 分钟，got %s", got)
	}
}

// vanishingSource 是带源指纹的假读取器：指纹为空表示 Chrome 的 Cookie 库不见了。
type vanishingSource struct {
	fakeReader
	fingerprint string
}

func (r *vanishingSource) SourceFingerprint(string) string { return r.fingerprint }
func (r *vanishingSource) ResolvedProfile(p string) string { return p }

func TestChromeSyncKeepsLoginsWhenSourceDisappears(t *testing.T) {
	cookie := SyncCookie{Domain: ".example.com", Path: "/", Name: "sid", Value: "v"}
	reader := &vanishingSource{fakeReader: fakeReader{cookies: []SyncCookie{cookie}}, fingerprint: "a"}
	sink := &selectiveSink{}
	syncer := NewChromeSyncer(reader, sink)
	syncer.mutate(func(next *chromeSyncState) { next.profile = "Default" })
	if err := syncer.SyncOnce(context.Background()); err != nil {
		t.Fatal(err)
	}

	reader.cookies, reader.fingerprint = nil, ""
	if err := syncer.SyncOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := sink.saved[cookie.Key()]; !ok {
		t.Fatal("源文件不见时不得删掉已同步的登录")
	}

	// 源还在、只是这条没了，说明是在 Chrome 里退出的，照旧跟着删。
	reader.fingerprint = "b"
	if err := syncer.SyncOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := sink.saved[cookie.Key()]; ok {
		t.Fatal("在 Chrome 里退出后应同步删除")
	}
}

func TestChromeSyncDropsOldProfileLoginsAfterSwitching(t *testing.T) {
	cookie := SyncCookie{Domain: ".example.com", Path: "/", Name: "sid", Value: "v"}
	reader := &vanishingSource{fakeReader: fakeReader{cookies: []SyncCookie{cookie}}, fingerprint: "a"}
	sink := &selectiveSink{}
	syncer := NewChromeSyncer(reader, sink)
	syncer.mutate(func(next *chromeSyncState) { next.profile = "Default" })
	if err := syncer.SyncOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	reader.cookies, reader.fingerprint = nil, ""
	syncer.mutate(func(next *chromeSyncState) { next.profile = "Profile 9" })
	if err := syncer.SyncOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := sink.saved[cookie.Key()]; ok {
		t.Fatal("换到没有登录的配置后，上一个配置的登录不应留下")
	}
}

func TestDiscoverChromeProfilesTrimsWhitespaceNamesAndPicksActive(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{"Default", "Profile 1", "Profile 2"} {
		netDir := filepath.Join(root, dir, "Network")
		if err := os.MkdirAll(netDir, 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", netDir, err)
		}
		if err := os.WriteFile(filepath.Join(netDir, "Cookies"), []byte("db"), 0o600); err != nil {
			t.Fatalf("write Cookies for %s: %v", dir, err)
		}
	}
	localState := `{
		"profile": {
			"last_used": "Profile 1",
			"last_active_profiles": ["Profile 1", "Default"],
			"info_cache": {
				"Default": {"name": "   ", "shortcut_name": "\t  ", "gaia_name": "  Alice  "},
				"Profile 1": {"name": "   ", "shortcut_name": " Work ", "gaia_name": "Ignored"},
				"Profile 2": {"name": "   ", "shortcut_name": "   ", "gaia_name": "   "},
				"Profile 3": {"name": "GuestTemp", "is_ephemeral": true}
			}
		}
	}`
	if err := os.WriteFile(filepath.Join(root, "Local State"), []byte(localState), 0o600); err != nil {
		t.Fatalf("write Local State: %v", err)
	}

	profiles, active, err := discoverChromeProfilesInDir(root)
	if err != nil {
		t.Fatalf("discoverChromeProfilesInDir failed: %v", err)
	}
	if active != "Profile 1" {
		t.Fatalf("got active=%q, want Profile 1", active)
	}
	if len(profiles) != 3 {
		t.Fatalf("got %d profiles (ephemeral Profile 3 must be filtered), want 3: %+v", len(profiles), profiles)
	}
	// Active Profile 1 排首位，随后 Default，随后 Profile 2；全空白字段必须回退到下级非空白项或 dir。
	if profiles[0].Dir != "Profile 1" || profiles[0].DisplayName != "Work" || !profiles[0].Active {
		t.Fatalf("unexpected profiles[0]: %+v", profiles[0])
	}
	if profiles[1].Dir != "Default" || profiles[1].DisplayName != "Alice" || profiles[1].Active {
		t.Fatalf("unexpected profiles[1]: %+v", profiles[1])
	}
	if profiles[2].Dir != "Profile 2" || profiles[2].DisplayName != "Profile 2" || profiles[2].Active {
		t.Fatalf("unexpected profiles[2]: %+v", profiles[2])
	}
	if got := redactSyncError(errors.New("sensitive cookie=abc")); got != "Chrome cookie sync failed" {
		t.Fatalf("redactSyncError leaked raw message: %q", got)
	}
	if got := redactSyncError(ErrFDARequired); got != ErrFDARequired.Error() {
		t.Fatalf("redactSyncError must preserve ErrFDARequired, got %q", got)
	}
}

func TestSameCookiePayloadChecksDomainPathPartitionedAndExpiresZero(t *testing.T) {
	exp := time.Unix(1_760_000_000, 0).UTC()
	base := SyncCookie{
		Name:        "sid",
		Value:       "tok",
		Domain:      ".example.com",
		Path:        "/",
		Expires:     exp,
		Secure:      true,
		HTTPOnly:    true,
		SameSite:    "lax",
		Partitioned: false,
	}
	if !sameCookiePayload(base, base) {
		t.Fatal("完全相同的 Cookie 应判为等价")
	}

	cases := []struct {
		name   string
		mutate func(*SyncCookie)
	}{
		{name: "Domain", mutate: func(c *SyncCookie) { c.Domain = "example.com" }},
		{name: "Path", mutate: func(c *SyncCookie) { c.Path = "/app" }},
		{name: "Partitioned", mutate: func(c *SyncCookie) { c.Partitioned = true }},
		{name: "ExpiresZero", mutate: func(c *SyncCookie) { c.Expires = time.Time{} }},
	}
	for _, tc := range cases {
		mod := base
		tc.mutate(&mod)
		if sameCookiePayload(base, mod) {
			t.Fatalf("变更字段 %s 后 sameCookiePayload 不得误判为相等", tc.name)
		}
	}

	// 两个均为零值 Expires 的会话 Cookie 应判为等价。
	sessA := base
	sessA.Expires = time.Time{}
	sessB := sessA
	if !sameCookiePayload(sessA, sessB) {
		t.Fatal("两个零值 Expires 会话 Cookie 应判为等价")
	}
}
