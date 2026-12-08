// engine_proc_ext_test.go 验证 pluginsdk 单一请求式 EngineHandler.ListModels 对 CWD、Force 透传与响应校验。
package pluginsdk

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func TestEngineHandlerListModelsRequestCWDAndSessionStoreFor(t *testing.T) {
	srv := New(pluginapi.Identity{
		ID:      "demo.cwd",
		Version: "0.1.0",
		API:     pluginapi.VersionRange{Major: 2, MinMinor: 1, MaxMinor: 2},
	})
	var gotReq pluginapi.EngineModelsRequest
	if err := srv.Engine("codex", EngineHandler{
		ListModels: func(_ context.Context, req pluginapi.EngineModelsRequest, _ *Host) (pluginapi.EngineModelsResponse, error) {
			gotReq = req
			return pluginapi.EngineModelsResponse{
				Models:   []pluginapi.EngineModel{{EngineID: "codex", ModelID: "m1", Name: "M1"}},
				Commands: []pluginapi.EngineSlashCommand{{Name: "proj-skill", Description: "local"}},
			}, nil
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
	if gotReq.CWD != "/ws/proj-a" || gotReq.EngineID != "codex" || gotReq.Force {
		t.Fatalf("unexpected ListModels request: %+v", gotReq)
	}
	resp, err := pluginapi.DecodeEngineModelsResponse(raw)
	if err != nil || len(resp.Commands) != 1 || resp.Commands[0].Name != "proj-skill" || resp.Commands[0].EngineID != "codex" {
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
}

func TestEngineModelsForcePropagation(t *testing.T) {
	t.Run("ForceAndCWD", func(t *testing.T) {
		srv := New(pluginapi.Identity{
			ID:      "demo.force.req",
			Version: "0.1.0",
			API:     pluginapi.VersionRange{Major: 2, MinMinor: 1, MaxMinor: 2},
		})
		var gotReq pluginapi.EngineModelsRequest
		if err := srv.Engine("codex", EngineHandler{
			ListModels: func(_ context.Context, req pluginapi.EngineModelsRequest, _ *Host) (pluginapi.EngineModelsResponse, error) {
				gotReq = req
				return pluginapi.EngineModelsResponse{
					Models:   []pluginapi.EngineModel{{ModelID: "m-fresh", Name: "Fresh"}},
					Commands: []pluginapi.EngineSlashCommand{{Name: "reload", Description: "refresh"}},
				}, nil
			},
			RunTurn: func(context.Context, EngineTurnRun) (pluginapi.EngineTurnResult, error) {
				return pluginapi.EngineTurnResult{StopReason: "done"}, nil
			},
		}); err != nil {
			t.Fatalf("register engine: %v", err)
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
		if !gotReq.Force || gotReq.CWD != "/repo" || gotReq.EngineID != "codex" {
			t.Fatalf("unexpected ListModels input: req=%+v", gotReq)
		}
		resp, err := pluginapi.DecodeEngineModelsResponse(raw)
		if err != nil || len(resp.Models) != 1 || resp.Models[0].EngineID != "codex" || resp.Models[0].ModelID != "m-fresh" || len(resp.Commands) != 1 || resp.Commands[0].EngineID != "codex" {
			t.Fatalf("unexpected decoded response: %+v err=%v", resp, err)
		}

		if _, perr := p.execEngineModels(context.Background(), pluginapi.Envelope{
			ID:   "r-force-default",
			Op:   pluginapi.OpEngineModels,
			Body: json.RawMessage(`{"cwd":"/repo"}`),
		}); perr != nil {
			t.Fatalf("execEngineModels default force failed: %v", perr)
		}
		if gotReq.Force {
			t.Fatalf("expected default force=false, got req=%+v", gotReq)
		}
	})

	t.Run("InvalidResponse", func(t *testing.T) {
		srv := New(pluginapi.Identity{
			ID:      "demo.force.bad",
			Version: "0.1.0",
			API:     pluginapi.VersionRange{Major: 2, MinMinor: 1, MaxMinor: 2},
		})
		if err := srv.Engine("codex", EngineHandler{
			ListModels: func(context.Context, pluginapi.EngineModelsRequest, *Host) (pluginapi.EngineModelsResponse, error) {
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
}
