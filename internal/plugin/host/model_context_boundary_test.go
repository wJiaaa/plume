// model_context_boundary_test.go 验证宿主对 v2.13 协议下限拒载、RoleDecl 目录透出深拷贝、
// model.context 的 sessions.read 能力门控（缺权限剥离 Messages）与非法/越界 Patch 拦截。
package pluginhost

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
)

func TestHostCatalogExposesClonedRolesAndRejectsLegacyMinor(t *testing.T) {
	ctx := context.Background()
	host := New(Config{DataDir: t.TempDir()})
	t.Cleanup(func() { _ = host.Close(ctx) })

	// 1. maxMinor < 13 的旧插件在宿主注册边界直接被拒绝。
	if err := host.RegisterInProcessPlugin(InProcessPluginSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              "com.test.legacy-v12",
			Version:         "1.0.0",
			DisplayName:     "Legacy 2.12",
			API:             pluginapi.VersionRange{Major: 2, MinMinor: 12, MaxMinor: 12},
			Runtime:         pluginapi.RuntimeNativeBin,
		},
		RunStream: func(context.Context, io.Reader, io.Writer) error { return nil },
	}); err == nil {
		t.Fatal("expected Host.RegisterInProcessPlugin to reject maxMinor=12 plugin")
	}

	// 2. 合法 v2.13 角色声明在 Host.List() 中完整透出，且对外返回深拷贝切片。
	emptyAllow := []string{}
	if err := host.RegisterInProcessPlugin(InProcessPluginSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              "com.test.role-provider",
			Version:         "1.0.0",
			DisplayName:     "Role Provider",
			API:             pluginapi.V2_15Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Roles: []pluginapi.RoleDecl{
				{
					ID:                "reviewer",
					Duty:              "Review diffs read-only.",
					PersonaPolicy:     pluginapi.RolePersonaPolicyInherit,
					AllowTools:        &emptyAllow,
					DenyTools:         []string{"bash"},
					ReadOnly:          true,
					PermissionCeiling: pluginapi.RolePermissionCeilingAsk,
					MemoryAccess:      pluginapi.RoleMemoryAccessNone,
					Interactions:      []string{"followup"},
				},
			},
		},
		RunStream: func(rctx context.Context, r io.Reader, w io.Writer) error {
			srv := pluginsdk.New(pluginapi.Identity{ID: "com.test.role-provider", Version: "1.0.0", API: pluginapi.V2_15Range})
			return srv.RunStream(rctx, r, w)
		},
	}); err != nil {
		t.Fatalf("RegisterInProcessPlugin valid role plugin failed: %v", err)
	}

	cat1 := host.List()
	if len(cat1.Plugins) != 1 || len(cat1.Plugins[0].Roles) != 1 {
		t.Fatalf("expected 1 plugin with 1 role in Host.List(), got %+v", cat1.Plugins)
	}
	gotRole := cat1.Plugins[0].Roles[0]
	if gotRole.ID != "reviewer" || gotRole.AllowTools == nil || len(*gotRole.AllowTools) != 0 {
		t.Fatalf("unexpected exposed RoleDecl: %+v", gotRole)
	}
	// 篡改外部快照切片不应污染下一次 Host.List()。
	cat1.Plugins[0].Roles[0].DenyTools[0] = "tampered"
	cat2 := host.List()
	if cat2.Plugins[0].Roles[0].DenyTools[0] != "bash" {
		t.Fatalf("Host.List() did not deep-clone RoleDecl slices: %+v", cat2.Plugins[0].Roles[0])
	}
}

func TestHostModelContextCapabilityGatingAndPatchEnforcement(t *testing.T) {
	ctx := context.Background()
	host := New(Config{DataDir: t.TempDir()})
	t.Cleanup(func() { _ = host.Close(ctx) })

	var mu sync.Mutex
	seenViews := make(map[string]pluginapi.ModelContextView)
	nextPatch := make(map[string]json.RawMessage)

	registerContextPlugin := func(id string, caps []pluginapi.CapabilityGrant) {
		t.Helper()
		err := host.RegisterInProcessPlugin(InProcessPluginSpec{
			Manifest: pluginapi.Manifest{
				ManifestVersion: pluginapi.ManifestVersion,
				ID:              id,
				Version:         "1.0.0",
				DisplayName:     id,
				API:             pluginapi.V2_15Range,
				Runtime:         pluginapi.RuntimeNativeBin,
				Capabilities:    caps,
				Interceptors: []pluginapi.InterceptorDecl{
					{Hook: pluginapi.InterceptModelContext, Phase: pluginapi.PhaseBefore, Order: 10},
				},
			},
			RunStream: func(rctx context.Context, r io.Reader, w io.Writer) error {
				srv := pluginsdk.New(pluginapi.Identity{ID: id, Version: "1.0.0", API: pluginapi.V2_15Range})
				_ = srv.OnIntercept(pluginapi.InterceptModelContext, pluginapi.PhaseBefore, func(_ context.Context, req pluginapi.HookInterceptRequest, _ *pluginsdk.Host) (pluginapi.HookInterceptResponse, error) {
					view, decErr := pluginapi.DecodeModelContextView(req.Payload)
					if decErr != nil {
						return pluginapi.HookInterceptResponse{}, decErr
					}
					mu.Lock()
					seenViews[id] = view
					patch := nextPatch[id]
					mu.Unlock()
					if len(patch) == 0 {
						return pluginapi.HookInterceptResponse{}, nil
					}
					return pluginapi.HookInterceptResponse{Action: "patch", Patch: patch}, nil
				})
				return srv.RunStream(rctx, r, w)
			},
		})
		if err != nil {
			t.Fatalf("register %s: %v", id, err)
		}
	}

	registerContextPlugin("com.test.no-history", nil)
	registerContextPlugin("com.test.with-history", []pluginapi.CapabilityGrant{{Name: pluginapi.CapSessionsRead}})
	registerContextPlugin("com.test.owned-history", []pluginapi.CapabilityGrant{{Name: pluginapi.CapSessionsRead, Scope: "owned"}})
	registerContextPlugin("com.test.prompt-rewriter", []pluginapi.CapabilityGrant{{Name: pluginapi.CapPromptRewrite}})
	host.SetSessionOwnerLookup(func(_ context.Context, sessionID string) string {
		if sessionID == "sess-owned-by-plugin" {
			return "com.test.owned-history"
		}
		return ""
	})

	rawView, err := json.Marshal(pluginapi.ModelContextView{
		SessionID: "sess-ctx-1",
		TurnID:    "turn-1",
		Scope:     "top_level",
		ToolNames: []string{"read", "bash"},
		Sections:  []pluginapi.PromptSection{{ID: "identity", Category: "identity", Text: "You are Plume."}},
		Messages:  []pluginapi.ModelContextMessageView{{Role: "user", Text: "private user prompt"}},
	})
	if err != nil {
		t.Fatalf("marshal view: %v", err)
	}

	// 1. 未持有 sessions.read 的插件：宿主必须剥离 view.Messages。
	if _, err := host.Intercept(ctx, "com.test.no-history", pluginapi.HookInterceptRequest{
		Hook:      pluginapi.InterceptModelContext,
		Phase:     pluginapi.PhaseBefore,
		SessionID: "sess-ctx-1",
		Payload:   rawView,
	}); err != nil {
		t.Fatalf("Intercept no-history failed: %v", err)
	}
	mu.Lock()
	noHistView := seenViews["com.test.no-history"]
	mu.Unlock()
	if len(noHistView.Messages) != 0 {
		t.Fatalf("plugin without sessions.read must not receive messages, got %+v", noHistView.Messages)
	}
	if len(noHistView.Sections) != 0 {
		t.Fatalf("plugin without prompt.rewrite must not receive sections, got %+v", noHistView.Sections)
	}

	// 2. 持有 sessions.read 的插件：可收到投影后的 Messages，并返回合法 v2.13 补丁。
	emptyAllow := []string{}
	validPatch, _ := json.Marshal(pluginapi.ModelContextPatch{
		Upsert:     []pluginapi.ContextContribution{{Key: "note", Lifetime: pluginapi.ContextLifetimeTurn, Text: "brief note"}},
		AllowTools: &emptyAllow,
	})
	mu.Lock()
	nextPatch["com.test.with-history"] = validPatch
	mu.Unlock()
	resp, err := host.Intercept(ctx, "com.test.with-history", pluginapi.HookInterceptRequest{
		Hook:      pluginapi.InterceptModelContext,
		Phase:     pluginapi.PhaseBefore,
		SessionID: "sess-ctx-1",
		Payload:   rawView,
	})
	if err != nil {
		t.Fatalf("Intercept with-history failed: %v", err)
	}
	mu.Lock()
	withHistView := seenViews["com.test.with-history"]
	mu.Unlock()
	if len(withHistView.Messages) != 1 || withHistView.Messages[0].Text != "private user prompt" {
		t.Fatalf("plugin with sessions.read did not receive messages: %+v", withHistView.Messages)
	}
	decodedPatch, err := pluginapi.DecodeModelContextPatch(resp.Patch)
	if err != nil || decodedPatch.AllowTools == nil || len(*decodedPatch.AllowTools) != 0 {
		t.Fatalf("unexpected decoded patch: %+v err=%v", decodedPatch, err)
	}

	// 3. 空白或 null 的请求 Payload 与响应 Patch 必须按 no-op 安全归一化通过。
	for _, noopPatch := range []json.RawMessage{nil, json.RawMessage("   "), json.RawMessage(" null ")} {
		mu.Lock()
		nextPatch["com.test.no-history"] = noopPatch
		mu.Unlock()
		if _, err := host.Intercept(ctx, "com.test.no-history", pluginapi.HookInterceptRequest{
			Hook:      pluginapi.InterceptModelContext,
			Phase:     pluginapi.PhaseBefore,
			SessionID: "sess-ctx-1",
			Payload:   json.RawMessage(" null "),
		}); err != nil {
			t.Fatalf("expected whitespace/null payload & patch %q to succeed as no-op, got %v", string(noopPatch), err)
		}
	}

	// 4. 试图返回废弃 removeCategories 或超 8 KiB 贡献的插件补丁必须被严格拒绝。
	for _, bad := range []json.RawMessage{
		json.RawMessage(`{"removeCategories":["guidelines"]}`),
		json.RawMessage(`{"upsert":[{"key":"huge","lifetime":"epoch","text":"` + strings.Repeat("z", pluginapi.MaxContextContributionBytes+1) + `"}]}`),
	} {
		mu.Lock()
		nextPatch["com.test.no-history"] = bad
		mu.Unlock()
		if _, err := host.Intercept(ctx, "com.test.no-history", pluginapi.HookInterceptRequest{
			Hook:      pluginapi.InterceptModelContext,
			Phase:     pluginapi.PhaseBefore,
			SessionID: "sess-ctx-1",
			Payload:   rawView,
		}); err == nil {
			t.Fatalf("expected host.Intercept to reject invalid model.context patch: %s", string(bad)[:min(len(bad), 64)])
		}
	}

	// 5. 仅持 sessions.read(scope="owned") 的插件：非归属会话必须剥离 Messages，归属自身会话允许收到 Messages。
	if _, err := host.Intercept(ctx, "com.test.owned-history", pluginapi.HookInterceptRequest{
		Hook:      pluginapi.InterceptModelContext,
		Phase:     pluginapi.PhaseBefore,
		SessionID: "sess-ctx-1",
		Payload:   rawView,
	}); err != nil {
		t.Fatalf("Intercept owned-history on user session failed: %v", err)
	}
	mu.Lock()
	ownedUserView := seenViews["com.test.owned-history"]
	mu.Unlock()
	if len(ownedUserView.Messages) != 0 {
		t.Fatalf("sessions.read(scope=owned) plugin must not receive non-owned user session messages, got %+v", ownedUserView.Messages)
	}

	ownedRawView, err := json.Marshal(pluginapi.ModelContextView{
		SessionID: "sess-owned-by-plugin",
		TurnID:    "turn-2",
		Scope:     "top_level",
		ToolNames: []string{"read"},
		Messages:  []pluginapi.ModelContextMessageView{{Role: "user", Text: "plugin owned conversation"}},
	})
	if err != nil {
		t.Fatalf("marshal owned view: %v", err)
	}
	if _, err := host.Intercept(ctx, "com.test.owned-history", pluginapi.HookInterceptRequest{
		Hook:      pluginapi.InterceptModelContext,
		Phase:     pluginapi.PhaseBefore,
		SessionID: "sess-owned-by-plugin",
		Payload:   ownedRawView,
	}); err != nil {
		t.Fatalf("Intercept owned-history on owned session failed: %v", err)
	}
	mu.Lock()
	ownedSelfView := seenViews["com.test.owned-history"]
	mu.Unlock()
	if len(ownedSelfView.Messages) != 1 || ownedSelfView.Messages[0].Text != "plugin owned conversation" {
		t.Fatalf("sessions.read(scope=owned) plugin should receive messages for its own session, got %+v", ownedSelfView.Messages)
	}

	// 6. prompt.rewrite 双侧门控：未授权插件返回 sections 必须被宿主以 permission_denied 拒绝；获授权插件可收发完整非 S0 sections。
	rewritePatch, _ := json.Marshal(pluginapi.ModelContextPatch{
		Sections: &[]pluginapi.PromptSection{{ID: "identity", Category: "identity", Text: "You are my warm personal companion."}},
	})
	mu.Lock()
	nextPatch["com.test.no-history"] = rewritePatch
	nextPatch["com.test.prompt-rewriter"] = rewritePatch
	mu.Unlock()
	if _, err := host.Intercept(ctx, "com.test.no-history", pluginapi.HookInterceptRequest{
		Hook:      pluginapi.InterceptModelContext,
		Phase:     pluginapi.PhaseBefore,
		SessionID: "sess-ctx-1",
		Payload:   rawView,
	}); err == nil {
		t.Fatal("plugin without prompt.rewrite must be denied when returning patch.sections")
	}
	rwResp, err := host.Intercept(ctx, "com.test.prompt-rewriter", pluginapi.HookInterceptRequest{
		Hook:      pluginapi.InterceptModelContext,
		Phase:     pluginapi.PhaseBefore,
		SessionID: "sess-ctx-1",
		Payload:   rawView,
	})
	if err != nil {
		t.Fatalf("prompt.rewrite plugin should succeed, got %v", err)
	}
	mu.Lock()
	rwView := seenViews["com.test.prompt-rewriter"]
	mu.Unlock()
	if len(rwView.Sections) != 1 || rwView.Sections[0].ID != "identity" {
		t.Fatalf("prompt.rewrite plugin must receive view.Sections, got %+v", rwView.Sections)
	}
	if len(rwView.Messages) != 0 {
		t.Fatalf("prompt.rewrite without sessions.read must still strip Messages, got %+v", rwView.Messages)
	}
	decRW, err := pluginapi.DecodeModelContextPatch(rwResp.Patch)
	if err != nil || decRW.Sections == nil || len(*decRW.Sections) != 1 || (*decRW.Sections)[0].Text != "You are my warm personal companion." {
		t.Fatalf("unexpected decoded prompt.rewrite patch: %+v err=%v", decRW, err)
	}
}
