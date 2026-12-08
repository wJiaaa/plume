// engine_proc_ext_test.go 验证 pluginsdk ListCommandsForCWD 优先透传 cwd 并兼容旧版 ListCommands。
package pluginsdk

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func TestEngineHandlerListCommandsForCWD(t *testing.T) {
	srv := New(pluginapi.Identity{
		ID:      "demo.cwd",
		Version: "0.1.0",
		API:     pluginapi.VersionRange{Major: 2, MinMinor: 1, MaxMinor: 1},
	})
	var gotCWD string
	if err := srv.Engine("codex", EngineHandler{
		ListModels: func(context.Context, *Host) ([]pluginapi.EngineModel, error) {
			return []pluginapi.EngineModel{{EngineID: "codex", ModelID: "m1", Name: "M1"}}, nil
		},
		ListCommandsForCWD: func(_ context.Context, cwd string, _ *Host) ([]pluginapi.EngineSlashCommand, error) {
			gotCWD = cwd
			return []pluginapi.EngineSlashCommand{{Name: "proj-skill", Description: "local"}}, nil
		},
		RunTurn: func(context.Context, EngineTurnRun) (pluginapi.EngineTurnResult, error) {
			return pluginapi.EngineTurnResult{StopReason: "done"}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}

	p := &peer{server: srv, host: &Host{}}
	body, _ := json.Marshal(pluginapi.EngineModelsRequest{EngineID: "codex", CWD: "/ws/proj-a"})
	raw, perr := p.execEngineModels(context.Background(), pluginapi.Envelope{ID: "r1", Op: pluginapi.OpEngineModels, Body: body})
	if perr != nil {
		t.Fatalf("execEngineModels failed: %v", perr)
	}
	if gotCWD != "/ws/proj-a" {
		t.Fatalf("expected ListCommandsForCWD cwd=/ws/proj-a, got %q", gotCWD)
	}
	resp, err := pluginapi.DecodeEngineModelsResponse(raw)
	if err != nil || len(resp.Commands) != 1 || resp.Commands[0].Name != "proj-skill" {
		t.Fatalf("unexpected models response: %+v err=%v", resp, err)
	}

	// 验证自动宣告 engine.ext.v1 握手特性与 SessionStoreFor 路由。
	feats := srv.copyFeatures()
	foundExt := false
	for _, f := range feats {
		if f == pluginapi.FeatureEngineExtV1 {
			foundExt = true
		}
	}
	if !foundExt {
		t.Fatalf("expected FeatureEngineExtV1 auto-advertised, got %v", feats)
	}
	run := EngineTurnRun{Request: pluginapi.EngineTurnRequest{TurnID: "t-1", SessionID: "s-dst", SourceSessionID: "s-src"}, Host: &Host{}}
	if got := run.SessionStoreFor("s-src"); got.sessionID != "s-src" || got.callID != "t-1" {
		t.Fatalf("unexpected SessionStoreFor client: %+v", got)
	}
	if got := run.SessionStoreFor(""); got.sessionID != "s-dst" {
		t.Fatalf("empty SessionStoreFor should fall back to Request.SessionID, got %+v", got)
	}

	// 验证仅配置旧版 ListCommands 时向后兼容回落。
	legacy := New(pluginapi.Identity{ID: "demo.legacy", Version: "0.1.0", API: pluginapi.VersionRange{Major: 2, MinMinor: 1, MaxMinor: 1}})
	if err := legacy.Engine("codex", EngineHandler{
		ListModels: func(context.Context, *Host) ([]pluginapi.EngineModel, error) {
			return []pluginapi.EngineModel{{EngineID: "codex", ModelID: "m1", Name: "M1"}}, nil
		},
		ListCommands: func(context.Context, *Host) ([]pluginapi.EngineSlashCommand, error) {
			return []pluginapi.EngineSlashCommand{{Name: "legacy-cmd"}}, nil
		},
		RunTurn: func(context.Context, EngineTurnRun) (pluginapi.EngineTurnResult, error) {
			return pluginapi.EngineTurnResult{StopReason: "done"}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	lp := &peer{server: legacy, host: &Host{}}
	lraw, lperr := lp.execEngineModels(context.Background(), pluginapi.Envelope{ID: "r2", Op: pluginapi.OpEngineModels, Body: body})
	if lperr != nil {
		t.Fatalf("legacy execEngineModels failed: %v", lperr)
	}
	lresp, err := pluginapi.DecodeEngineModelsResponse(lraw)
	if err != nil || len(lresp.Commands) != 1 || lresp.Commands[0].Name != "legacy-cmd" {
		t.Fatalf("expected fallback to ListCommands, got %+v err=%v", lresp, err)
	}
}
