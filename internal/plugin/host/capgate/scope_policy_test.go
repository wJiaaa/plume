// 验证会话能力的作用域、管家绑定与按插件隔离的资源配额。
package capgate

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func TestSessionOwnedScopeAccessControl(t *testing.T) {
	caller := CallerIdentity{
		PluginID: "dev.example.bots",
		Capabilities: []pluginapi.CapabilityGrant{
			{Name: pluginapi.CapSessionsRead, Scope: "owned"},
			{Name: pluginapi.CapSessionsWrite, Scope: "owned-lifecycle"},
			{Name: pluginapi.CapSessionsSubsession, Scope: "owned-readonly"},
		},
	}
	allowed := [][2]string{
		{string(pluginapi.CapSessionsRead), "get"},
		{string(pluginapi.CapSessionsRead), "messages"},
		{string(pluginapi.CapSessionsRead), "approval"},
		{string(pluginapi.CapSessionsWrite), "stop"},
		{string(pluginapi.CapSessionsWrite), "archive"},
		{string(pluginapi.CapSessionsWrite), "set_peer_inbound"},
		{string(pluginapi.CapSessionsSubsession), "launch"},
		{string(pluginapi.CapSessionsSubsession), "start"},
		{string(pluginapi.CapSessionsSubsession), "wait"},
		{string(pluginapi.CapSessionsSubsession), "report"},
		{string(pluginapi.CapSessionsSubsession), "list_tools"},
	}
	for _, tc := range allowed {
		if err := CheckAccess(caller, pluginapi.Capability(tc[0]), tc[1], json.RawMessage(`{}`)); err != nil {
			t.Fatalf("expected %s/%s allowed, got %v", tc[0], tc[1], err)
		}
	}
	denied := [][2]string{
		{string(pluginapi.CapSessionsRead), "models"},
		{string(pluginapi.CapSessionsRead), "projects"},
		{string(pluginapi.CapSessionsRead), "list"},
		{string(pluginapi.CapSessionsRead), "set_peer_inbound"},
		{string(pluginapi.CapSessionsWrite), "setpeerinbound"},
		{string(pluginapi.CapSessionsRead), "jobs"},
		{string(pluginapi.CapSessionsWrite), "delete"},
		{string(pluginapi.CapSessionsWrite), "send"},
		{string(pluginapi.CapSessionsWrite), "create"},
		{string(pluginapi.CapSessionsSubsession), "spawn"},
		{string(pluginapi.CapSessionsSubsession), "register_task"},
		{string(pluginapi.CapSessionsSubsession), "report_back"},
	}
	for _, tc := range denied {
		if err := CheckAccess(caller, pluginapi.Capability(tc[0]), tc[1], json.RawMessage(`{}`)); err == nil {
			t.Fatalf("expected %s/%s denied under owned scope", tc[0], tc[1])
		}
	}
	badScope := CallerIdentity{
		PluginID:     "dev.example.bots",
		Capabilities: []pluginapi.CapabilityGrant{{Name: pluginapi.CapSessionsRead, Scope: "wild"}},
	}
	badScope.Capabilities = append(badScope.Capabilities, pluginapi.CapabilityGrant{Name: pluginapi.CapSessionsWrite, Scope: "owned"})
	assertPluginCode(t, CheckAccess(badScope, pluginapi.CapSessionsWrite, "set_peer_inbound", nil), pluginapi.CodePermissionDenied)
	if err := CheckAccess(badScope, pluginapi.CapSessionsRead, "get", nil); err == nil {
		t.Fatal("expected unknown scope denied fail-closed")
	}
}

func TestStewardLookupCanonicalSession(t *testing.T) {
	g := NewGate(nil, QuotaConfig{})
	g.SetSessionSteward(func(_ context.Context, _, sid string) bool { return sid == "s1" })
	g.Register(pluginapi.CapSessionManage, func(context.Context, Request) (json.RawMessage, error) { return nil, nil })
	req := Request{
		Caller: CallerIdentity{
			PluginID: "com.example.st", Manage: pluginapi.StewardManageSessions,
			Capabilities: []pluginapi.CapabilityGrant{{Name: pluginapi.CapSessionManage}},
		},
		Capability: pluginapi.CapSessionManage, SessionID: "s1", Payload: json.RawMessage(`{"sessionId":" s1 "}`),
	}
	if _, err := g.Invoke(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{`{"sessionId":"  "}`, `{"sessionId":" s2 "}`} {
		req.Payload = json.RawMessage(body)
		_, err := g.Invoke(context.Background(), req)
		assertPluginCode(t, err, pluginapi.CodePermissionDenied)
	}
}

func TestModelCompleteQuotaIsolation(t *testing.T) {
	g := NewGate(nil, QuotaConfig{MaxRequests: 4, Window: time.Minute})
	req := Request{
		Caller:     CallerIdentity{PluginID: "com.example.model", Capabilities: []pluginapi.CapabilityGrant{{Name: pluginapi.CapModelComplete}}},
		Capability: pluginapi.CapModelComplete,
	}
	ctx := context.Background()
	g.Register(req.Capability, func(ctx context.Context, r Request) (json.RawMessage, error) {
		if r.Action == "outer" {
			r.Action = "inner"
			return g.Invoke(ctx, r)
		}
		if r.Action == "inner" {
			r.Action = "overflow"
			_, err := g.Invoke(ctx, r)
			assertPluginCode(t, err, pluginapi.CodeQuotaExceeded)
		}
		return nil, nil
	})
	req.Action = "outer"
	if _, err := g.Invoke(ctx, req); err != nil {
		t.Fatal(err)
	}
	req.Action = "complete"
	for i := 0; i < 2; i++ {
		if _, err := g.Invoke(ctx, req); err != nil {
			t.Fatal(err)
		}
	}
	_, err := g.Invoke(ctx, req)
	assertPluginCode(t, err, pluginapi.CodeQuotaExceeded)
	if err := g.limiter.Allow(req.Caller.PluginID); err != nil {
		t.Fatal(err)
	}
	req.Caller.PluginID = "com.example.other"
	if _, err := g.Invoke(ctx, req); err != nil {
		t.Fatal(err)
	}
}
