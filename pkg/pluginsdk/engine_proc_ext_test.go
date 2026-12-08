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

func TestEngineModelsForcePropagation(t *testing.T) {
	if EngineModelsForceFromContext(nil) {
		t.Fatal("nil context should default force to false")
	}
	if EngineModelsForceFromContext(context.Background()) {
		t.Fatal("background context should default force to false")
	}

	t.Run("ListModelsForRequest", func(t *testing.T) {
		srv := New(pluginapi.Identity{
			ID:      "demo.force.req",
			Version: "0.1.0",
			API:     pluginapi.VersionRange{Major: 2, MinMinor: 1, MaxMinor: 2},
		})
		var gotReq pluginapi.EngineModelsRequest
		var gotCtxForce bool
		legacyCalled := false
		if err := srv.Engine("codex", EngineHandler{
			ListModelsForRequest: func(ctx context.Context, req pluginapi.EngineModelsRequest, _ *Host) (pluginapi.EngineModelsResponse, error) {
				gotReq = req
				gotCtxForce = EngineModelsForceFromContext(ctx)
				return pluginapi.EngineModelsResponse{
					Models:   []pluginapi.EngineModel{{ModelID: "m-fresh", Name: "Fresh"}},
					Commands: []pluginapi.EngineSlashCommand{{Name: "reload", Description: "refresh"}},
				}, nil
			},
			ListCommandsForCWD: func(context.Context, string, *Host) ([]pluginapi.EngineSlashCommand, error) {
				legacyCalled = true
				return nil, nil
			},
			RunTurn: func(context.Context, EngineTurnRun) (pluginapi.EngineTurnResult, error) {
				return pluginapi.EngineTurnResult{StopReason: "done"}, nil
			},
		}); err != nil {
			t.Fatalf("register engine with ListModelsForRequest only: %v", err)
		}

		p := &peer{server: srv, host: &Host{}}
		raw, perr := p.execEngineModels(context.Background(), pluginapi.Envelope{
			ID:   "r-force-true",
			Op:   pluginapi.OpEngineModels,
			Body: json.RawMessage(`{"force":true,"cwd":"/repo"}`),
		})
		if perr != nil {
			t.Fatalf("execEngineModels force=true failed: %v", perr)
		}
		if legacyCalled {
			t.Fatal("ListCommandsForCWD must not be called when ListModelsForRequest is set")
		}
		if !gotReq.Force || gotReq.CWD != "/repo" || gotReq.EngineID != "codex" || !gotCtxForce {
			t.Fatalf("unexpected ListModelsForRequest input: req=%+v ctxForce=%v", gotReq, gotCtxForce)
		}
		resp, err := pluginapi.DecodeEngineModelsResponse(raw)
		if err != nil || len(resp.Models) != 1 || resp.Models[0].EngineID != "codex" || resp.Models[0].ModelID != "m-fresh" || len(resp.Commands) != 1 || resp.Commands[0].EngineID != "codex" {
			t.Fatalf("unexpected decoded response: %+v err=%v", resp, err)
		}

		// 默认不传 force 时为 false。
		if _, perr := p.execEngineModels(context.Background(), pluginapi.Envelope{
			ID:   "r-force-default",
			Op:   pluginapi.OpEngineModels,
			Body: json.RawMessage(`{"cwd":"/repo"}`),
		}); perr != nil {
			t.Fatalf("execEngineModels default force failed: %v", perr)
		}
		if gotReq.Force || gotCtxForce {
			t.Fatalf("expected default force=false, got req=%+v ctxForce=%v", gotReq, gotCtxForce)
		}
	})

	t.Run("ListModelsForRequestInvalidResponse", func(t *testing.T) {
		srv := New(pluginapi.Identity{
			ID:      "demo.force.bad",
			Version: "0.1.0",
			API:     pluginapi.VersionRange{Major: 2, MinMinor: 1, MaxMinor: 2},
		})
		if err := srv.Engine("codex", EngineHandler{
			ListModelsForRequest: func(context.Context, pluginapi.EngineModelsRequest, *Host) (pluginapi.EngineModelsResponse, error) {
				return pluginapi.EngineModelsResponse{
					Models: []pluginapi.EngineModel{{ModelID: "", Name: "Invalid"}},
				}, nil
			},
			RunTurn: func(context.Context, EngineTurnRun) (pluginapi.EngineTurnResult, error) {
				return pluginapi.EngineTurnResult{StopReason: "done"}, nil
			},
		}); err != nil {
			t.Fatal(err)
		}
		p := &peer{server: srv, host: &Host{}}
		_, perr := p.execEngineModels(context.Background(), pluginapi.Envelope{
			ID:   "r-bad",
			Op:   pluginapi.OpEngineModels,
			Body: json.RawMessage(`{"force":true,"cwd":"/repo"}`),
		})
		if perr == nil || perr.Code != pluginapi.CodeInvalidResult {
			t.Fatalf("expected CodeInvalidResult, got %v", perr)
		}
	})

	t.Run("LegacyCallbacksContextForce", func(t *testing.T) {
		srv := New(pluginapi.Identity{
			ID:      "demo.force.legacy",
			Version: "0.1.0",
			API:     pluginapi.VersionRange{Major: 2, MinMinor: 1, MaxMinor: 2},
		})
		var modelsForce, cmdsCWDForce, cmdsLegacyForce bool
		var gotCWD string
		if err := srv.Engine("codex", EngineHandler{
			ListModels: func(ctx context.Context, _ *Host) ([]pluginapi.EngineModel, error) {
				modelsForce = EngineModelsForceFromContext(ctx)
				return []pluginapi.EngineModel{{ModelID: "m1", Name: "M1"}}, nil
			},
			ListCommandsForCWD: func(ctx context.Context, cwd string, _ *Host) ([]pluginapi.EngineSlashCommand, error) {
				cmdsCWDForce = EngineModelsForceFromContext(ctx)
				gotCWD = cwd
				return []pluginapi.EngineSlashCommand{{Name: "cmd-cwd"}}, nil
			},
			RunTurn: func(context.Context, EngineTurnRun) (pluginapi.EngineTurnResult, error) {
				return pluginapi.EngineTurnResult{StopReason: "done"}, nil
			},
		}); err != nil {
			t.Fatal(err)
		}
		if err := srv.Engine("plain", EngineHandler{
			ListModels: func(context.Context, *Host) ([]pluginapi.EngineModel, error) {
				return []pluginapi.EngineModel{{ModelID: "m2", Name: "M2"}}, nil
			},
			ListCommands: func(ctx context.Context, _ *Host) ([]pluginapi.EngineSlashCommand, error) {
				cmdsLegacyForce = EngineModelsForceFromContext(ctx)
				return []pluginapi.EngineSlashCommand{{Name: "cmd-plain"}}, nil
			},
			RunTurn: func(context.Context, EngineTurnRun) (pluginapi.EngineTurnResult, error) {
				return pluginapi.EngineTurnResult{StopReason: "done"}, nil
			},
		}); err != nil {
			t.Fatal(err)
		}

		p := &peer{server: srv, host: &Host{}}
		if _, perr := p.execEngineModels(context.Background(), pluginapi.Envelope{
			ID:   "r-legacy-true",
			Op:   pluginapi.OpEngineModels,
			Body: json.RawMessage(`{"force":true,"cwd":"/repo"}`),
		}); perr != nil {
			t.Fatalf("legacy force=true failed: %v", perr)
		}
		if !modelsForce || !cmdsCWDForce || !cmdsLegacyForce || gotCWD != "/repo" {
			t.Fatalf("expected force=true & cwd=/repo in legacy callbacks, got models=%v cmdsCWD=%v cmdsLegacy=%v cwd=%q",
				modelsForce, cmdsCWDForce, cmdsLegacyForce, gotCWD)
		}

		if _, perr := p.execEngineModels(context.Background(), pluginapi.Envelope{
			ID:   "r-legacy-default",
			Op:   pluginapi.OpEngineModels,
			Body: json.RawMessage(`{"cwd":"/repo"}`),
		}); perr != nil {
			t.Fatalf("legacy default force failed: %v", perr)
		}
		if modelsForce || cmdsCWDForce || cmdsLegacyForce {
			t.Fatalf("expected default force=false in legacy callbacks, got models=%v cmdsCWD=%v cmdsLegacy=%v",
				modelsForce, cmdsCWDForce, cmdsLegacyForce)
		}
	})
}
