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

	// engine.list：已授权且 action 为空或 list 放行，未授权或非法 action 拒绝。
	engCaller := CallerIdentity{
		PluginID:     "com.example.inspector",
		Capabilities: []pluginapi.CapabilityGrant{{Name: pluginapi.CapEngineList}},
	}
	if err := CheckAccess(engCaller, pluginapi.CapEngineList, "list", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("expected engine.list(list) to pass, got %v", err)
	}
	if err := CheckAccess(engCaller, pluginapi.CapEngineList, "", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("expected engine.list('') to pass, got %v", err)
	}
	assertPluginCode(t, CheckAccess(engCaller, pluginapi.CapEngineList, "delete", json.RawMessage(`{}`)), pluginapi.CodeInvalidArgument)
	assertPluginCode(t, CheckAccess(baseCaller, pluginapi.CapEngineList, "list", json.RawMessage(`{}`)), pluginapi.CodePermissionDenied)
}

func TestCheckAccessCapProcessStdio(t *testing.T) {
	caller := CallerIdentity{
		PluginID: "com.example.engine",
		Capabilities: []pluginapi.CapabilityGrant{
			{Name: pluginapi.CapProcessStdio, Binaries: []string{"my-cli", "Helper.exe"}},
		},
	}

	// 1. 白名单命中（精确与大小写不敏感）放行 resolve / spawn。
	for _, action := range []string{"resolve", "spawn"} {
		for _, payload := range []string{`{"binary":"my-cli"}`, `{"binary":"MY-CLI"}`, `{"binary":"helper.exe"}`} {
			if err := CheckAccess(caller, pluginapi.CapProcessStdio, action, json.RawMessage(payload)); err != nil {
				t.Fatalf("expected %s %s to pass, got %v", action, payload, err)
			}
		}
	}

	// 2. 未授权 binary、通用 Shell 解释器、路径穿越与通配符全部拒绝。
	deniedBinaries := []string{
		"other-cli",
		"bash",
		"sh",
		"zsh",
		"cmd.exe",
		"powershell.exe",
		"BASH",
		"../foo",
		"/bin/foo",
		`dir\foo`,
		"foo..bar",
		"*",
		"my-*",
		" my-cli ",
	}
	for _, action := range []string{"resolve", "spawn"} {
		for _, bin := range deniedBinaries {
			raw, err := json.Marshal(map[string]string{"binary": bin})
			if err != nil {
				t.Fatal(err)
			}
			assertPluginCode(t, CheckAccess(caller, pluginapi.CapProcessStdio, action, raw), pluginapi.CodePermissionDenied)
		}
	}

	// 3. 白名单本身混入非法项（如绕过清单校验注入 bash / ../evil / *）亦不得放行。
	tamperedCaller := CallerIdentity{
		PluginID: "com.example.tampered",
		Capabilities: []pluginapi.CapabilityGrant{
			{Name: pluginapi.CapProcessStdio, Binaries: []string{"bash", "../evil", "*"}},
		},
	}
	for _, bin := range []string{"bash", "../evil", "*"} {
		raw, _ := json.Marshal(map[string]string{"binary": bin})
		assertPluginCode(t, CheckAccess(tamperedCaller, pluginapi.CapProcessStdio, "spawn", raw), pluginapi.CodePermissionDenied)
	}

	// 4. resolve / spawn 空载荷、非法 JSON、缺失 binary 返回 CodeInvalidArgument。
	for _, action := range []string{"resolve", "spawn"} {
		for _, bad := range []json.RawMessage{nil, json.RawMessage(``), json.RawMessage(`{invalid`), json.RawMessage(`{}`), json.RawMessage(`{"binary":123}`)} {
			assertPluginCode(t, CheckAccess(caller, pluginapi.CapProcessStdio, action, bad), pluginapi.CodeInvalidArgument)
		}
	}

	// 5. write / close_stdin / kill 有合法 procId 放行，缺省/空白/非法 JSON 拒绝。
	for _, action := range []string{"write", "close_stdin", "kill"} {
		if err := CheckAccess(caller, pluginapi.CapProcessStdio, action, json.RawMessage(`{"procId":"proc-1"}`)); err != nil {
			t.Fatalf("expected %s with valid procId to pass, got %v", action, err)
		}
		for _, bad := range []json.RawMessage{nil, json.RawMessage(``), json.RawMessage(`{invalid`), json.RawMessage(`{}`), json.RawMessage(`{"procId":""}`), json.RawMessage(`{"procId":"   "}`)} {
			assertPluginCode(t, CheckAccess(caller, pluginapi.CapProcessStdio, action, bad), pluginapi.CodeInvalidArgument)
		}
	}

	// 6. 非法 action 拒绝；空白名单或未授权能力返回 CodePermissionDenied。
	for _, badAction := range []string{"", "exec", "read"} {
		assertPluginCode(t, CheckAccess(caller, pluginapi.CapProcessStdio, badAction, json.RawMessage(`{"binary":"my-cli"}`)), pluginapi.CodeInvalidArgument)
	}
	emptyBinCaller := CallerIdentity{
		PluginID:     "com.example.emptybin",
		Capabilities: []pluginapi.CapabilityGrant{{Name: pluginapi.CapProcessStdio}},
	}
	assertPluginCode(t, CheckAccess(emptyBinCaller, pluginapi.CapProcessStdio, "resolve", json.RawMessage(`{"binary":"my-cli"}`)), pluginapi.CodePermissionDenied)
	assertPluginCode(t, CheckAccess(emptyBinCaller, pluginapi.CapProcessStdio, "write", json.RawMessage(`{"procId":"proc-1"}`)), pluginapi.CodePermissionDenied)
	assertPluginCode(t, CheckAccess(CallerIdentity{PluginID: "com.example.nogrant"}, pluginapi.CapProcessStdio, "resolve", json.RawMessage(`{"binary":"my-cli"}`)), pluginapi.CodePermissionDenied)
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

func TestQuotaLimiterProcessStdioWriteStreamBucket(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	gate := NewGate(nil, QuotaConfig{})
	gate.limiter.now = func() time.Time { return now }
	gate.Register(pluginapi.CapProcessStdio, func(_ context.Context, _ Request) (json.RawMessage, error) {
		return json.RawMessage(`{"bytesWritten":4}`), nil
	})
	gate.Register(pluginapi.CapStoreRead, func(_ context.Context, _ Request) (json.RawMessage, error) {
		return json.RawMessage(`{"found":true}`), nil
	})

	caller := CallerIdentity{
		PluginID: "com.example.streamer",
		Capabilities: []pluginapi.CapabilityGrant{
			{Name: pluginapi.CapProcessStdio, Binaries: []string{"demo-cli"}},
			{Name: pluginapi.CapStoreRead},
		},
	}

	// 1. 高频 process.stdio/write 走独立 600 req/s 流式写桶，超过 60 次仍放行，第 601 次触发限流。
	writeLimit := DefaultQuotaMaxRequests * processStdioWriteQuotaMultiplier
	for i := 0; i < writeLimit; i++ {
		if _, err := gate.Invoke(context.Background(), Request{
			Caller:     caller,
			Capability: pluginapi.CapProcessStdio,
			Action:     "write",
			Payload:    json.RawMessage(`{"procId":"proc-1"}`),
		}); err != nil {
			t.Fatalf("process.stdio/write call %d failed unexpectedly: %v", i, err)
		}
	}
	_, writeOverErr := gate.Invoke(context.Background(), Request{
		Caller:     caller,
		Capability: pluginapi.CapProcessStdio,
		Action:     "write",
		Payload:    json.RawMessage(`{"procId":"proc-1"}`),
	})
	assertPluginCode(t, writeOverErr, pluginapi.CodeQuotaExceeded)

	// 2. 普通能力（含 store.read 与 process.stdio/resolve）保持独立 60 req/s 上限，不被 write 桶耗尽也不突破 60。
	for i := 0; i < DefaultQuotaMaxRequests; i++ {
		capName, action, payload := pluginapi.CapStoreRead, "get", json.RawMessage(`{}`)
		if i%2 == 1 {
			capName, action, payload = pluginapi.CapProcessStdio, "resolve", json.RawMessage(`{"binary":"demo-cli"}`)
		}
		if _, err := gate.Invoke(context.Background(), Request{
			Caller:     caller,
			Capability: capName,
			Action:     action,
			Payload:    payload,
		}); err != nil {
			t.Fatalf("ordinary capability call %d failed: %v", i, err)
		}
	}
	_, ordOverErr := gate.Invoke(context.Background(), Request{
		Caller:     caller,
		Capability: pluginapi.CapStoreRead,
		Action:     "get",
		Payload:    json.RawMessage(`{}`),
	})
	assertPluginCode(t, ordOverErr, pluginapi.CodeQuotaExceeded)

	// 3. 显式配置较小 MaxRequests=2 时，process.stdio/write 按比例限制在 20 次，不绕过限流。
	small := NewQuotaLimiter(QuotaConfig{MaxRequests: 2, Window: time.Second})
	small.now = func() time.Time { return now }
	for i := 0; i < 20; i++ {
		if err := small.AllowCapability("p.small", pluginapi.CapProcessStdio, "write"); err != nil {
			t.Fatalf("small write bucket call %d failed: %v", i, err)
		}
	}
	assertPluginCode(t, small.AllowCapability("p.small", pluginapi.CapProcessStdio, "write"), pluginapi.CodeQuotaExceeded)
	small.Reset("p.small")
	if err := small.AllowCapability("p.small", pluginapi.CapProcessStdio, "write"); err != nil {
		t.Fatalf("expected Reset to clear stream write bucket: %v", err)
	}
}

func TestInstanceGenContextAndGatePropagation(t *testing.T) {
	if gen, ok := InstanceGenFromContext(context.Background()); ok || gen != 0 {
		t.Fatalf("empty context should have no instanceGen, got (%d, %v)", gen, ok)
	}
	if gen, ok := InstanceGenFromContext(WithInstanceGen(context.Background(), 0)); ok || gen != 0 {
		t.Fatalf("zero instanceGen should report ok=false, got (%d, %v)", gen, ok)
	}

	var gotCtxGen uint64
	var gotCallerGen uint64
	gate := NewGate(nil, QuotaConfig{})
	gate.Register(pluginapi.CapStoreRead, func(ctx context.Context, req Request) (json.RawMessage, error) {
		gotCtxGen, _ = InstanceGenFromContext(ctx)
		gotCallerGen = req.Caller.InstanceGen
		return json.RawMessage(`{"ok":true}`), nil
	})

	caller := CallerIdentity{
		PluginID:     "demo.gen",
		Generation:   "inst:demo.gen:42",
		InstanceGen:  42,
		Capabilities: []pluginapi.CapabilityGrant{{Name: pluginapi.CapStoreRead}},
	}
	if _, err := gate.Invoke(context.Background(), Request{
		Caller:     caller,
		Capability: pluginapi.CapStoreRead,
		Action:     "get",
		Payload:    json.RawMessage(`{}`),
	}); err != nil {
		t.Fatalf("Gate.Invoke failed: %v", err)
	}
	if gotCtxGen != 42 || gotCallerGen != 42 {
		t.Fatalf("expected InstanceGen=42 in both ctx and caller, got ctx=%d caller=%d", gotCtxGen, gotCallerGen)
	}
}
