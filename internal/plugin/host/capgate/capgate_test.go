package capgate

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

type routerFunc func(ctx context.Context, req Request) (json.RawMessage, error)

func (f routerFunc) Invoke(ctx context.Context, req Request) (json.RawMessage, error) {
	return f(ctx, req)
}

func assertPluginCode(t *testing.T, err error, want pluginapi.Code) *pluginapi.Error {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error code %q, got nil", want)
	}
	var perr *pluginapi.Error
	if !errors.As(err, &perr) {
		t.Fatalf("expected *pluginapi.Error(%q), got %T: %v", want, err, err)
	}
	if perr.Code != want {
		t.Fatalf("error code = %q, want %q (msg=%q)", perr.Code, want, perr.Message)
	}
	return perr
}

func TestMatchDomain(t *testing.T) {
	cases := []struct {
		name     string
		host     string
		patterns []string
		want     bool
	}{
		{"exact match", "api.example.com", []string{"api.example.com"}, true},
		{"exact case insensitive", "API.Example.COM", []string{"api.example.com"}, true},
		{"exact trailing dot fqdn", "api.example.com.", []string{"api.example.com"}, true},
		{"wildcard direct subdomain", "v1.example.com", []string{"*.example.com"}, true},
		{"wildcard deep subdomain", "a.b.example.com", []string{"*.example.com"}, true},
		{"wildcard case insensitive", "Sub.API.Example.COM", []string{"*.Example.com"}, true},
		{"wildcard rejects apex", "example.com", []string{"*.example.com"}, false},
		{"wildcard rejects suffix spoof", "evilexample.com", []string{"*.example.com"}, false},
		{"wildcard rejects hyphen spoof", "evil-example.com", []string{"*.example.com"}, false},
		{"wildcard rejects invalid tld wildcard", "example.com", []string{"*.com"}, false},
		{"rejects bare star", "example.com", []string{"*"}, false},
		{"rejects middle star", "a.b.com", []string{"a.*.com"}, false},
		{"rejects empty patterns", "api.example.com", nil, false},
		{"rejects empty host", "", []string{"api.example.com"}, false},
		{"rejects host with port", "api.example.com:443", []string{"api.example.com"}, false},
		{"rejects ipv6 literal", "::1", []string{"*.example.com"}, false},
		{"matches second pattern", "cdn.example.org", []string{"api.example.com", "*.example.org"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := MatchDomain(tc.host, tc.patterns); got != tc.want {
				t.Fatalf("MatchDomain(%q, %v) = %v, want %v", tc.host, tc.patterns, got, tc.want)
			}
		})
	}
}

func TestCheckAccessCapabilitiesAndScopes(t *testing.T) {
	baseCaller := CallerIdentity{
		PluginID: "com.example.demo",
		Capabilities: []pluginapi.CapabilityGrant{
			{Name: pluginapi.CapStoreRead},
			{Name: pluginapi.CapNetFetch, Domains: []string{"api.example.com", "*.trusted.io"}},
		},
	}

	if err := CheckAccess(baseCaller, pluginapi.CapStoreRead, "get", json.RawMessage(`{"key":"k"}`)); err != nil {
		t.Fatalf("expected granted store.read to pass, got %v", err)
	}
	assertPluginCode(t, CheckAccess(baseCaller, pluginapi.CapStoreWrite, "set", json.RawMessage(`{}`)), pluginapi.CodePermissionDenied)
	assertPluginCode(t, CheckAccess(baseCaller, pluginapi.Capability("nonexistent.cap"), "", json.RawMessage(`{}`)), pluginapi.CodePermissionDenied)

	// net.fetch 放行与拒绝路径
	if err := CheckAccess(baseCaller, pluginapi.CapNetFetch, "fetch", json.RawMessage(`{"url":"https://API.EXAMPLE.COM:8443/v1"}`)); err != nil {
		t.Fatalf("expected exact domain with port to pass, got %v", err)
	}
	if err := CheckAccess(baseCaller, pluginapi.CapNetFetch, "fetch", json.RawMessage(`{"url":"http://sub.trusted.io/ping"}`)); err != nil {
		t.Fatalf("expected wildcard domain to pass, got %v", err)
	}
	assertPluginCode(t, CheckAccess(baseCaller, pluginapi.CapNetFetch, "fetch", json.RawMessage(`{"url":"https://trusted.io/apex"}`)), pluginapi.CodePermissionDenied)
	assertPluginCode(t, CheckAccess(baseCaller, pluginapi.CapNetFetch, "fetch", json.RawMessage(`{"url":"https://evil.com/steal"}`)), pluginapi.CodePermissionDenied)
	assertPluginCode(t, CheckAccess(baseCaller, pluginapi.CapNetFetch, "fetch", json.RawMessage(`{"url":"file:///etc/passwd"}`)), pluginapi.CodePermissionDenied)
	assertPluginCode(t, CheckAccess(baseCaller, pluginapi.CapNetFetch, "fetch", json.RawMessage(`{"url":"://bad-url"}`)), pluginapi.CodeInvalidArgument)
	assertPluginCode(t, CheckAccess(baseCaller, pluginapi.CapNetFetch, "fetch", json.RawMessage(`{}`)), pluginapi.CodeInvalidArgument)

	emptyDomainsCaller := CallerIdentity{
		PluginID:     "com.example.empty",
		Capabilities: []pluginapi.CapabilityGrant{{Name: pluginapi.CapNetFetch}},
	}
	assertPluginCode(t, CheckAccess(emptyDomainsCaller, pluginapi.CapNetFetch, "fetch", json.RawMessage(`{"url":"https://api.example.com"}`)), pluginapi.CodePermissionDenied)

	// session.manage 需要能力声明 + manage=sessions + StewardActive
	manageGrant := []pluginapi.CapabilityGrant{{Name: pluginapi.CapSessionManage}}
	assertPluginCode(t, CheckAccess(CallerIdentity{
		PluginID:      "com.example.steward",
		Capabilities:  manageGrant,
		Manage:        pluginapi.StewardManageNone,
		StewardActive: true,
	}, pluginapi.CapSessionManage, "send", json.RawMessage(`{}`)), pluginapi.CodePermissionDenied)
	assertPluginCode(t, CheckAccess(CallerIdentity{
		PluginID:      "com.example.steward",
		Capabilities:  manageGrant,
		Manage:        pluginapi.StewardManageSessions,
		StewardActive: false,
	}, pluginapi.CapSessionManage, "send", json.RawMessage(`{}`)), pluginapi.CodePermissionDenied)
	if err := CheckAccess(CallerIdentity{
		PluginID:      "com.example.steward",
		Capabilities:  manageGrant,
		Manage:        pluginapi.StewardManageSessions,
		StewardActive: true,
	}, pluginapi.CapSessionManage, "send", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("expected active steward session.manage to pass, got %v", err)
	}

	// session.observe.all 需要能力声明 + observe=all
	observeGrant := []pluginapi.CapabilityGrant{{Name: pluginapi.CapSessionObserveAll}}
	assertPluginCode(t, CheckAccess(CallerIdentity{
		PluginID:     "com.example.obs",
		Capabilities: observeGrant,
		Observe:      pluginapi.StewardObserveNone,
	}, pluginapi.CapSessionObserveAll, "subscribe", json.RawMessage(`{}`)), pluginapi.CodePermissionDenied)
	if err := CheckAccess(CallerIdentity{
		PluginID:     "com.example.obs",
		Capabilities: observeGrant,
		Observe:      pluginapi.StewardObserveAll,
	}, pluginapi.CapSessionObserveAll, "subscribe", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("expected observe=all to pass, got %v", err)
	}
}

func TestQuotaLimiterSlidingWindowAndIsolation(t *testing.T) {
	now := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	lim := NewQuotaLimiter(QuotaConfig{MaxRequests: 3, Window: time.Second})
	lim.now = func() time.Time { return now }

	for i := 0; i < 3; i++ {
		if err := lim.Allow("p.alpha"); err != nil {
			t.Fatalf("call %d should pass: %v", i, err)
		}
		now = now.Add(200 * time.Millisecond)
	}
	// 当前位于 t=600ms，最早记录在 t=0，剩余 400ms
	perr := assertPluginCode(t, lim.Allow("p.alpha"), pluginapi.CodeQuotaExceeded)
	if !perr.Retryable || perr.RetryAfterMs != 400 {
		t.Fatalf("unexpected quota error: retryable=%v retryAfterMs=%d", perr.Retryable, perr.RetryAfterMs)
	}

	// 其他插件拥有独立配额桶
	if err := lim.Allow("p.beta"); err != nil {
		t.Fatalf("independent plugin should not be blocked: %v", err)
	}

	// 推进到 t=1000ms，最早 t=0 的记录滑出窗口，恢复 1 个名额
	now = now.Add(400 * time.Millisecond)
	if err := lim.Allow("p.alpha"); err != nil {
		t.Fatalf("expected request after sliding window expiry to pass: %v", err)
	}
	assertPluginCode(t, lim.Allow("p.alpha"), pluginapi.CodeQuotaExceeded)

	// 默认限流配置为 60 req / 1s
	def := NewQuotaLimiter(QuotaConfig{})
	def.now = func() time.Time { return now }
	for i := 0; i < DefaultQuotaMaxRequests; i++ {
		if err := def.Allow("p.default"); err != nil {
			t.Fatalf("default quota call %d failed: %v", i, err)
		}
	}
	assertPluginCode(t, def.Allow("p.default"), pluginapi.CodeQuotaExceeded)
}

func TestGateInvokeOrderHandlersAndDownstream(t *testing.T) {
	caller := CallerIdentity{
		PluginID: "com.example.gate",
		Capabilities: []pluginapi.CapabilityGrant{
			{Name: pluginapi.CapStoreRead},
			{Name: pluginapi.CapStoreWrite},
			{Name: pluginapi.CapSettingsRead},
		},
	}

	downstreamCalls := 0
	downstream := routerFunc(func(_ context.Context, req Request) (json.RawMessage, error) {
		downstreamCalls++
		return json.RawMessage(`{"source":"downstream","cap":"` + string(req.Capability) + `"}`), nil
	})

	gate := NewGate(nil, QuotaConfig{MaxRequests: 2, Window: time.Minute})

	// 1. 鉴权拒绝不消耗限流配额
	assertPluginCode(t, func() error {
		_, err := gate.Invoke(context.Background(), Request{
			Caller:     caller,
			Capability: pluginapi.CapSecretsUnseal,
			Payload:    json.RawMessage(`{}`),
		})
		return err
	}(), pluginapi.CodePermissionDenied)

	// 2. 已授权但既无局部 Handler 也无 downstream 时返回 CodeUnsupported（绝非 permission_denied）
	_, err := gate.Invoke(context.Background(), Request{
		Caller:     caller,
		Capability: pluginapi.CapStoreRead,
		Payload:    json.RawMessage(`{}`),
	})
	assertPluginCode(t, err, pluginapi.CodeUnsupported)

	// 3. 注册局部 Handler 并设置 downstream：局部 Handler 优先于 downstream
	gate.SetDownstream(downstream)
	gate.Register(pluginapi.CapStoreRead, func(_ context.Context, _ Request) (json.RawMessage, error) {
		return json.RawMessage(`{"source":"local"}`), nil
	})

	res, err := gate.Invoke(context.Background(), Request{
		Caller:     caller,
		Capability: pluginapi.CapStoreRead,
		Payload:    json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatalf("local handler failed: %v", err)
	}
	if string(res) != `{"source":"local"}` || downstreamCalls != 0 {
		t.Fatalf("expected local handler result without downstream call, got res=%s downstreamCalls=%d", res, downstreamCalls)
	}

	// 4. 超过 2 req 配额后返回 CodeQuotaExceeded
	_, err = gate.Invoke(context.Background(), Request{
		Caller:     caller,
		Capability: pluginapi.CapStoreWrite,
		Payload:    json.RawMessage(`{}`),
	})
	assertPluginCode(t, err, pluginapi.CodeQuotaExceeded)

	// 5. 未注册局部 Handler 的能力转发至 downstream
	gate.limiter.Reset(caller.PluginID)
	res, err = gate.Invoke(context.Background(), Request{
		Caller:     caller,
		Capability: pluginapi.CapSettingsRead,
		Payload:    json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatalf("downstream dispatch failed: %v", err)
	}
	if downstreamCalls != 1 || string(res) != `{"source":"downstream","cap":"settings.read"}` {
		t.Fatalf("unexpected downstream result: %s (calls=%d)", res, downstreamCalls)
	}
}

func TestGateConcurrentSafety(t *testing.T) {
	gate := NewGate(routerFunc(func(_ context.Context, _ Request) (json.RawMessage, error) {
		return json.RawMessage(`{"ok":true}`), nil
	}), QuotaConfig{MaxRequests: 1000, Window: time.Second})

	caller := CallerIdentity{
		PluginID: "com.example.concurrent",
		Capabilities: []pluginapi.CapabilityGrant{
			{Name: pluginapi.CapStoreRead},
		},
	}

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			if idx%4 == 0 {
				gate.Register(pluginapi.CapStoreRead, func(_ context.Context, _ Request) (json.RawMessage, error) {
					return json.RawMessage(`{"local":true}`), nil
				})
			}
			_, err := gate.Invoke(context.Background(), Request{
				Caller:     caller,
				Capability: pluginapi.CapStoreRead,
				Payload:    json.RawMessage(`{}`),
			})
			if err != nil {
				t.Errorf("concurrent invoke failed: %v", err)
			}
		}(i)
	}
	wg.Wait()
}
