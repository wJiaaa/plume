// clients_ext_caps_test.go 验证 system.trash、changes.{include,manage}、tools.list、engine.list 与 resources.register 类型化 SDK 客户端。
package pluginsdk_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
	"github.com/wJiaaa/plume/pkg/pluginsdk/plugintest"
)

func TestWorkspaceTrashAndChangesSDK(t *testing.T) {
	type capRecord struct {
		cap       pluginapi.Capability
		action    string
		callID    string
		sessionID string
		payload   map[string]string
	}
	var records []capRecord

	srv := pluginsdk.New(pluginapi.Identity{
		ID:      "com.example.ws-ext",
		Version: "1.0.0",
		API:     pluginapi.V2_15Range,
	})

	if err := srv.Tool("ws_ops", json.RawMessage(`{"type":"object"}`), func(ctx context.Context, run pluginsdk.ToolRun) (pluginapi.ToolResult, error) {
		// 1. 客户端参数校验与 nil 防御（不得触达宿主）。
		var nilWS *pluginsdk.WorkspaceClient
		assertSDKCode(t, func() error { _, err := nilWS.Trash(ctx, "a.txt"); return err }, pluginapi.CodeProcessExited, "nil Trash")
		assertSDKCode(t, func() error { _, err := nilWS.IncludeChange(ctx, "a.txt"); return err }, pluginapi.CodeProcessExited, "nil IncludeChange")
		assertSDKCode(t, func() error { _, err := nilWS.ListChanges(ctx, ""); return err }, pluginapi.CodeProcessExited, "nil ListChanges")
		assertSDKCode(t, func() error { _, err := nilWS.RevertChange(ctx, "", "a.txt"); return err }, pluginapi.CodeProcessExited, "nil RevertChange")

		assertSDKCode(t, func() error { _, err := run.Workspace().Trash(ctx, "   "); return err }, pluginapi.CodeInvalidArgument, "empty Trash path")
		assertSDKCode(t, func() error { _, err := run.Workspace().IncludeChange(ctx, ""); return err }, pluginapi.CodeInvalidArgument, "empty IncludeChange path")
		assertSDKCode(t, func() error { _, err := run.Workspace().RevertChange(ctx, "", " \t "); return err }, pluginapi.CodeInvalidArgument, "empty RevertChange path")

		// 2. 正常路径：废纸篓、纳入变更、列举变更（绑定会话 & 显式会话空数组归一化）、回滚变更。
		trashRes, err := run.Workspace().Trash(ctx, "  tmp/obsolete.log  ")
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		if !trashRes.Trashed || trashRes.Path != "/repo/tmp/obsolete.log" {
			t.Fatalf("unexpected trash result: %+v", trashRes)
		}

		incRes, err := run.Workspace().IncludeChange(ctx, " src/gen.go ")
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		if !incRes.Included || incRes.SessionID != "sess-chg" || incRes.Path != "/repo/src/gen.go" {
			t.Fatalf("unexpected include result: %+v", incRes)
		}

		entries, err := run.Workspace().ListChanges(ctx, "")
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		if len(entries) != 1 || entries[0].Path != "/repo/src/gen.go" || entries[0].DisplayPath != "src/gen.go" ||
			entries[0].Added != 12 || entries[0].Removed != 3 || !entries[0].CanUndo || !entries[0].IsNew ||
			len(entries[0].ChangeIDs) != 2 || entries[0].ChangeIDs[0] != "chg-1" {
			t.Fatalf("unexpected changes list: %+v", entries)
		}

		emptyEntries, err := run.Workspace().ListChanges(ctx, "sess-empty")
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		if emptyEntries == nil || len(emptyEntries) != 0 {
			t.Fatalf("expected non-nil empty changes slice, got %#v", emptyEntries)
		}

		revDefault, err := run.Workspace().RevertChange(ctx, "", "src/gen.go")
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		if !revDefault.Reverted || revDefault.SessionID != "sess-chg" || revDefault.Path != "/repo/src/gen.go" {
			t.Fatalf("unexpected default revert result: %+v", revDefault)
		}

		revExplicit, err := run.Workspace().RevertChange(ctx, "sess-other", " README.md ")
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		if !revExplicit.Reverted || revExplicit.SessionID != "sess-other" || revExplicit.Path != "/repo/README.md" {
			t.Fatalf("unexpected explicit revert result: %+v", revExplicit)
		}

		return pluginapi.ToolResult{Content: "ok"}, nil
	}); err != nil {
		t.Fatalf("register tool: %v", err)
	}

	record := func(req pluginapi.CapabilityRequest) map[string]string {
		var m map[string]string
		_ = json.Unmarshal(req.Payload, &m)
		records = append(records, capRecord{
			cap:       req.Capability,
			action:    req.Action,
			callID:    req.CallID,
			sessionID: req.SessionID,
			payload:   m,
		})
		return m
	}

	h := plugintest.New(t, srv,
		plugintest.WithSessionID("sess-chg"),
		plugintest.WithCapabilities(
			pluginapi.CapSystemTrash,
			pluginapi.CapChangesInclude,
			pluginapi.CapChangesManage,
		),
		plugintest.WithCapabilityHandler(pluginapi.CapSystemTrash, func(_ context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			m := record(req)
			raw, _ := json.Marshal(map[string]any{"trashed": true, "path": "/repo/" + m["path"]})
			return pluginapi.CapabilityResult{Data: raw}, nil
		}),
		plugintest.WithCapabilityHandler(pluginapi.CapChangesInclude, func(_ context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			m := record(req)
			raw, _ := json.Marshal(map[string]any{
				"included":  true,
				"sessionId": m["sessionId"],
				"path":      "/repo/" + m["path"],
			})
			return pluginapi.CapabilityResult{Data: raw}, nil
		}),
		plugintest.WithCapabilityHandler(pluginapi.CapChangesManage, func(_ context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			m := record(req)
			switch req.Action {
			case "list":
				if m["sessionId"] == "sess-empty" {
					return pluginapi.CapabilityResult{Data: json.RawMessage(`[]`)}, nil
				}
				// 还原宿主 filechanges.ChangedFile 真实 PascalCase JSON 字段。
				raw := json.RawMessage(`[{"Path":"/repo/src/gen.go","DisplayPath":"src/gen.go","Added":12,"Removed":3,"CanUndo":true,"ChangeIDs":["chg-1","chg-2"],"IsNew":true}]`)
				return pluginapi.CapabilityResult{Data: raw}, nil
			case "revert":
				raw, _ := json.Marshal(map[string]any{
					"reverted":  true,
					"sessionId": m["sessionId"],
					"path":      "/repo/" + m["path"],
				})
				return pluginapi.CapabilityResult{Data: raw}, nil
			default:
				return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "unexpected action")
			}
		}),
	)

	if _, err := h.CallTool("ws_ops", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("CallTool failed: %v", err)
	}
	if len(records) != 6 {
		t.Fatalf("expected 6 host capability calls, got %d: %+v", len(records), records)
	}
	if records[0].cap != pluginapi.CapSystemTrash || records[0].action != "trash" || records[0].payload["path"] != "tmp/obsolete.log" {
		t.Fatalf("unexpected trash call: %+v", records[0])
	}
	if records[1].cap != pluginapi.CapChangesInclude || records[1].action != "include" || records[1].payload["sessionId"] != "sess-chg" || records[1].payload["path"] != "src/gen.go" {
		t.Fatalf("unexpected include call: %+v", records[1])
	}
	if records[2].cap != pluginapi.CapChangesManage || records[2].action != "list" || records[2].sessionID != "sess-chg" || records[2].payload["sessionId"] != "sess-chg" {
		t.Fatalf("unexpected bound list call: %+v", records[2])
	}
	if records[3].action != "list" || records[3].sessionID != "sess-empty" || records[3].payload["sessionId"] != "sess-empty" {
		t.Fatalf("unexpected explicit list call: %+v", records[3])
	}
	if records[4].action != "revert" || records[4].sessionID != "sess-chg" || records[4].payload["path"] != "src/gen.go" {
		t.Fatalf("unexpected default revert call: %+v", records[4])
	}
	if records[5].action != "revert" || records[5].sessionID != "sess-other" || records[5].payload["path"] != "README.md" {
		t.Fatalf("unexpected explicit revert call: %+v", records[5])
	}
}

func TestToolsEnginesAndResourceSchemeSDK(t *testing.T) {
	var seenToolReqs []pluginapi.CapabilityRequest
	var seenEngineReqs []pluginapi.CapabilityRequest
	var seenSchemeReqs []pluginapi.CapabilityRequest

	srv := pluginsdk.New(pluginapi.Identity{
		ID:      "com.example.meta-ext",
		Version: "1.0.0",
		API:     pluginapi.V2_15Range,
	})

	if err := srv.Tool("meta_ops", json.RawMessage(`{"type":"object"}`), func(ctx context.Context, run pluginsdk.ToolRun) (pluginapi.ToolResult, error) {
		// 1. nil 防御与参数校验。
		var nilHost *pluginsdk.Host
		var zeroRun pluginsdk.ToolRun
		assertSDKCode(t, func() error { _, err := nilHost.ListTools(ctx, ""); return err }, pluginapi.CodeProcessExited, "nil Host.ListTools")
		assertSDKCode(t, func() error { _, err := zeroRun.ListTools(ctx); return err }, pluginapi.CodeProcessExited, "nil ToolRun.ListTools")
		assertSDKCode(t, func() error { _, err := nilHost.ListEngines(ctx, pluginsdk.EngineListRequest{}); return err }, pluginapi.CodeProcessExited, "nil Host.ListEngines")
		assertSDKCode(t, func() error { _, err := zeroRun.ListEngines(ctx, pluginsdk.EngineListRequest{}); return err }, pluginapi.CodeProcessExited, "nil ToolRun.ListEngines")
		assertSDKCode(t, func() error { _, err := nilHost.RegisterResourceScheme(ctx, "jira", ""); return err }, pluginapi.CodeProcessExited, "nil RegisterResourceScheme")
		assertSDKCode(t, func() error { _, err := nilHost.UnregisterResourceScheme(ctx, "jira"); return err }, pluginapi.CodeProcessExited, "nil UnregisterResourceScheme")
		assertSDKCode(t, func() error { _, err := run.Host.RegisterResourceScheme(ctx, "  ", "desc"); return err }, pluginapi.CodeInvalidArgument, "empty RegisterResourceScheme")
		assertSDKCode(t, func() error { _, err := run.Host.UnregisterResourceScheme(ctx, ""); return err }, pluginapi.CodeInvalidArgument, "empty UnregisterResourceScheme")

		// 2. tools.list：ToolRun 绑定会话 & Host 显式空数组归一化。
		toolsRes, err := run.ListTools(ctx)
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		if len(toolsRes.Tools) != 2 || toolsRes.Tools[0].Name != "read_file" || !toolsRes.Tools[0].Builtin ||
			toolsRes.Tools[1].Plugin != "com.example.jira" || toolsRes.Tools[1].Kind != "plugin" {
			t.Fatalf("unexpected tools list: %+v", toolsRes)
		}

		emptyTools, err := run.Host.ListTools(ctx, "sess-empty")
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		if emptyTools.Tools == nil || len(emptyTools.Tools) != 0 {
			t.Fatalf("expected non-nil empty tools slice, got %#v", emptyTools.Tools)
		}

		// 3. engine.list：ToolRun 带筛选参数 & Host 空数组归一化。
		includeModels := true
		engRes, err := run.ListEngines(ctx, pluginsdk.EngineListRequest{
			IncludeModels: &includeModels,
			AgentID:       "ext:codex",
		})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		if engRes.Total != 1 || len(engRes.Agents) != 1 || engRes.Agents[0].ID != "ext:codex" ||
			engRes.Agents[0].ModelMode != pluginapi.EngineModelModeOwnModels ||
			!engRes.Agents[0].Capabilities.Steer || !engRes.Agents[0].Capabilities.Fork ||
			len(engRes.Agents[0].Models) != 1 || engRes.Agents[0].Models[0].ModelID != "o3" ||
			!engRes.Agents[0].Models[0].SupportsThinking {
			t.Fatalf("unexpected engines result: %+v", engRes)
		}

		emptyEng, err := run.Host.ListEngines(ctx, pluginsdk.EngineListRequest{})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		if emptyEng.Agents == nil || len(emptyEng.Agents) != 0 {
			t.Fatalf("expected non-nil empty agents slice, got %#v", emptyEng.Agents)
		}

		// 4. resources.register：动态注册与注销只读协议。
		regRes, err := run.Host.RegisterResourceScheme(ctx, " jira ", "  Jira issues  ")
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		if !regRes.Registered || regRes.Scheme != "jira" || !regRes.ReadOnly {
			t.Fatalf("unexpected register resource scheme result: %+v", regRes)
		}

		unregRes, err := run.Host.UnregisterResourceScheme(ctx, " jira ")
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		if !unregRes.Unregistered || unregRes.Scheme != "jira" {
			t.Fatalf("unexpected unregister resource scheme result: %+v", unregRes)
		}

		return pluginapi.ToolResult{Content: "ok"}, nil
	}); err != nil {
		t.Fatalf("register tool: %v", err)
	}

	h := plugintest.New(t, srv,
		plugintest.WithSessionID("sess-meta"),
		plugintest.WithCapabilities(
			pluginapi.CapToolsList,
			pluginapi.CapEngineList,
			pluginapi.CapResourcesRegister,
		),
		plugintest.WithCapabilityHandler(pluginapi.CapToolsList, func(_ context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			seenToolReqs = append(seenToolReqs, req)
			var in struct {
				SessionID string `json:"sessionId"`
			}
			_ = json.Unmarshal(req.Payload, &in)
			if in.SessionID == "sess-empty" {
				return pluginapi.CapabilityResult{Data: json.RawMessage(`{}`)}, nil
			}
			raw, _ := json.Marshal(map[string]any{
				"tools": []map[string]any{
					{"name": "read_file", "kind": "builtin", "category": "workspace", "builtin": true},
					{"name": "jira_search", "kind": "plugin", "plugin": "com.example.jira", "category": "external"},
				},
			})
			return pluginapi.CapabilityResult{Data: raw}, nil
		}),
		plugintest.WithCapabilityHandler(pluginapi.CapEngineList, func(_ context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			seenEngineReqs = append(seenEngineReqs, req)
			var in pluginsdk.EngineListRequest
			_ = json.Unmarshal(req.Payload, &in)
			if in.AgentID == "" {
				return pluginapi.CapabilityResult{Data: json.RawMessage(`{}`)}, nil
			}
			raw, _ := json.Marshal(map[string]any{
				"total": 1,
				"agents": []map[string]any{{
					"id":          "ext:codex",
					"pluginId":    "com.example.codex",
					"engineId":    "codex",
					"displayName": "Codex",
					"modelMode":   pluginapi.EngineModelModeOwnModels,
					"capabilities": map[string]any{
						"steer": true,
						"fork":  true,
					},
					"nativeTools": []string{"shell"},
					"status":      "ready",
					"modelCount":  1,
					"models": []map[string]any{{
						"modelId":          "o3",
						"name":             "o3",
						"contextWindow":    200000,
						"supportsThinking": true,
					}},
				}},
			})
			return pluginapi.CapabilityResult{Data: raw}, nil
		}),
		plugintest.WithCapabilityHandler(pluginapi.CapResourcesRegister, func(_ context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			seenSchemeReqs = append(seenSchemeReqs, req)
			var in map[string]string
			_ = json.Unmarshal(req.Payload, &in)
			switch req.Action {
			case "register":
				raw, _ := json.Marshal(map[string]any{"registered": true, "scheme": in["scheme"], "readOnly": true})
				return pluginapi.CapabilityResult{Data: raw}, nil
			case "unregister":
				raw, _ := json.Marshal(map[string]any{"unregistered": true, "scheme": in["scheme"]})
				return pluginapi.CapabilityResult{Data: raw}, nil
			default:
				return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "unexpected action")
			}
		}),
	)

	if _, err := h.CallTool("meta_ops", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("CallTool failed: %v", err)
	}
	if len(seenToolReqs) != 2 || seenToolReqs[0].Action != "list" || seenToolReqs[0].CallID == "" || seenToolReqs[0].SessionID != "sess-meta" {
		t.Fatalf("unexpected tools.list requests: %+v", seenToolReqs)
	}
	if len(seenEngineReqs) != 2 || seenEngineReqs[0].Action != "list" || seenEngineReqs[0].CallID == "" {
		t.Fatalf("unexpected engine.list requests: %+v", seenEngineReqs)
	}
	var engFilter pluginsdk.EngineListRequest
	if err := json.Unmarshal(seenEngineReqs[0].Payload, &engFilter); err != nil || engFilter.IncludeModels == nil || !*engFilter.IncludeModels || engFilter.AgentID != "ext:codex" {
		t.Fatalf("unexpected engine.list filter payload: %s", string(seenEngineReqs[0].Payload))
	}
	if len(seenSchemeReqs) != 2 || seenSchemeReqs[0].Action != "register" || seenSchemeReqs[1].Action != "unregister" {
		t.Fatalf("unexpected resources.register requests: %+v", seenSchemeReqs)
	}
	var regPayload map[string]string
	_ = json.Unmarshal(seenSchemeReqs[0].Payload, &regPayload)
	if regPayload["scheme"] != "jira" || regPayload["description"] != "Jira issues" {
		t.Fatalf("expected trimmed register payload, got %+v", regPayload)
	}
}

func TestExtCapPermissionDenial(t *testing.T) {
	srv := pluginsdk.New(pluginapi.Identity{
		ID:      "com.example.ext-deny",
		Version: "1.0.0",
		API:     pluginapi.V2_15Range,
	})
	if err := srv.Tool("check_denied", json.RawMessage(`{"type":"object"}`), func(ctx context.Context, run pluginsdk.ToolRun) (pluginapi.ToolResult, error) {
		assertSDKCode(t, func() error { _, err := run.Workspace().Trash(ctx, "a.txt"); return err }, pluginapi.CodePermissionDenied, "Trash denied")
		assertSDKCode(t, func() error { _, err := run.Workspace().IncludeChange(ctx, "a.txt"); return err }, pluginapi.CodePermissionDenied, "IncludeChange denied")
		assertSDKCode(t, func() error { _, err := run.Workspace().ListChanges(ctx, ""); return err }, pluginapi.CodePermissionDenied, "ListChanges denied")
		assertSDKCode(t, func() error { _, err := run.Workspace().RevertChange(ctx, "", "a.txt"); return err }, pluginapi.CodePermissionDenied, "RevertChange denied")
		assertSDKCode(t, func() error { _, err := run.ListTools(ctx); return err }, pluginapi.CodePermissionDenied, "ListTools denied")
		assertSDKCode(t, func() error { _, err := run.ListEngines(ctx, pluginsdk.EngineListRequest{}); return err }, pluginapi.CodePermissionDenied, "ListEngines denied")
		assertSDKCode(t, func() error { _, err := run.Host.RegisterResourceScheme(ctx, "jira", ""); return err }, pluginapi.CodePermissionDenied, "RegisterResourceScheme denied")
		assertSDKCode(t, func() error { _, err := run.Host.UnregisterResourceScheme(ctx, "jira"); return err }, pluginapi.CodePermissionDenied, "UnregisterResourceScheme denied")
		return pluginapi.ToolResult{Content: "ok"}, nil
	}); err != nil {
		t.Fatalf("register tool: %v", err)
	}

	h := plugintest.New(t, srv, plugintest.WithSessionID("sess-deny"))
	if _, err := h.CallTool("check_denied", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("CallTool failed: %v", err)
	}
}
