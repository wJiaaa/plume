package capgate

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func TestCheckAccessReadonlyCapabilitiesAndUsageScope(t *testing.T) {
	caller := CallerIdentity{
		PluginID: "com.example.reader",
		Capabilities: []pluginapi.CapabilityGrant{
			{Name: pluginapi.CapDocumentsExtract},
			{Name: pluginapi.CapUsageRead, Scope: "owned"},
			{Name: pluginapi.CapWebSearch},
		},
	}

	if err := CheckAccess(caller, pluginapi.CapDocumentsExtract, "", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("documents.extract default action failed: %v", err)
	}
	if err := CheckAccess(caller, pluginapi.CapDocumentsExtract, "extract", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("documents.extract extract action failed: %v", err)
	}
	assertPluginCode(t, CheckAccess(caller, pluginapi.CapDocumentsExtract, "write", json.RawMessage(`{}`)), pluginapi.CodeInvalidArgument)

	if err := CheckAccess(caller, pluginapi.CapUsageRead, "summary", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("usage.read summary under owned scope failed: %v", err)
	}
	assertPluginCode(t, CheckAccess(caller, pluginapi.CapUsageRead, "hourly", json.RawMessage(`{}`)), pluginapi.CodePermissionDenied)
	assertPluginCode(t, CheckAccess(caller, pluginapi.CapUsageRead, "delete", json.RawMessage(`{}`)), pluginapi.CodeInvalidArgument)

	globalUsageCaller := CallerIdentity{
		PluginID:     "com.example.global-usage",
		Capabilities: []pluginapi.CapabilityGrant{{Name: pluginapi.CapUsageRead}},
	}
	if err := CheckAccess(globalUsageCaller, pluginapi.CapUsageRead, "hourly", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("usage.read hourly without scope failed: %v", err)
	}

	if err := CheckAccess(caller, pluginapi.CapWebSearch, "search", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("web.search failed: %v", err)
	}
	assertPluginCode(t, CheckAccess(caller, pluginapi.CapWebSearch, "crawl", json.RawMessage(`{}`)), pluginapi.CodeInvalidArgument)
}

func TestWebSearchAndDocumentsQuotaAndConcurrencyLimits(t *testing.T) {
	now := time.Unix(1700000000, 0)
	limiter := NewQuotaLimiter(QuotaConfig{MaxRequests: 60, Window: time.Second})
	limiter.now = func() time.Time { return now }

	// web.search 每窗口限制 2 次，第 3 次触发可重试限流。
	for i := 0; i < 2; i++ {
		if err := limiter.AllowCapability("com.example.search", pluginapi.CapWebSearch, "search"); err != nil {
			t.Fatalf("search allow #%d failed: %v", i+1, err)
		}
	}
	perr := assertPluginCode(t, limiter.AllowCapability("com.example.search", pluginapi.CapWebSearch, "search"), pluginapi.CodeQuotaExceeded)
	if !perr.Retryable || perr.RetryAfterMs <= 0 {
		t.Fatalf("expected retryable quota_exceeded, got %+v", perr)
	}

	// 全宿主 web.search 同时在途硬顶为 2，跨插件共享防抢占浏览器标签页。
	rel1, err := limiter.acquireWebSearch("com.example.a")
	if err != nil {
		t.Fatalf("acquire #1 failed: %v", err)
	}
	rel2, err := limiter.acquireWebSearch("com.example.b")
	if err != nil {
		t.Fatalf("acquire #2 failed: %v", err)
	}
	assertPluginCode(t, func() error {
		_, e := limiter.acquireWebSearch("com.example.c")
		return e
	}(), pluginapi.CodeQuotaExceeded)
	rel1()
	rel2()
	rel3, err := limiter.acquireWebSearch("com.example.c")
	if err != nil {
		t.Fatalf("acquire after release failed: %v", err)
	}
	rel3()

	// documents.extract 单插件并发硬顶为 2，验证经 Gate.Invoke 释放后可继续受理。
	gate := NewGate(nil, QuotaConfig{MaxRequests: 60, Window: time.Second})
	started := make(chan struct{}, 2)
	releaseCh := make(chan struct{})
	gate.Register(pluginapi.CapDocumentsExtract, func(_ context.Context, _ Request) (json.RawMessage, error) {
		started <- struct{}{}
		<-releaseCh
		return json.RawMessage(`{"supported":true}`), nil
	})
	docReq := Request{
		Caller: CallerIdentity{
			PluginID:     "com.example.doc",
			Capabilities: []pluginapi.CapabilityGrant{{Name: pluginapi.CapDocumentsExtract}},
		},
		Capability: pluginapi.CapDocumentsExtract,
		Action:     "extract",
		Payload:    json.RawMessage(`{}`),
	}
	done := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() {
			_, err := gate.Invoke(context.Background(), docReq)
			done <- err
		}()
	}
	<-started
	<-started
	_, thirdErr := gate.Invoke(context.Background(), docReq)
	assertPluginCode(t, thirdErr, pluginapi.CodeQuotaExceeded)
	close(releaseCh)
	for i := 0; i < 2; i++ {
		if err := <-done; err != nil {
			t.Fatalf("in-flight documents.extract failed: %v", err)
		}
	}

	// audio.io/play_write 属于高频音频流式写入，应与 process.stdio/write 共享独立流式写桶，不挤占普通业务能力配额。
	streamLimiter := NewQuotaLimiter(QuotaConfig{MaxRequests: 10, Window: time.Second})
	streamLimiter.now = func() time.Time { return now }
	for i := 0; i < 40; i++ {
		if err := streamLimiter.AllowCapability("com.example.voice", pluginapi.CapAudioIO, "play_write"); err != nil {
			t.Fatalf("audio.io play_write #%d should use high-throughput stream bucket: %v", i+1, err)
		}
	}
	if err := streamLimiter.AllowCapability("com.example.voice", pluginapi.CapSessionsRead, "messages"); err != nil {
		t.Fatalf("normal capability bucket must remain unaffected by audio.io play_write: %v", err)
	}
}
