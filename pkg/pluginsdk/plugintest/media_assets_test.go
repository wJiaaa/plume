// media_assets_test.go 端到端验证 plugintest 内存假宿主对 media.rw/{upsert_asset,query_assets,lineage,delete_asset,list,list_meta}
// 与 files.export/reveal 的权限隔离、跨页连通家族计数、血缘追踪及删除语义。
package plugintest_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
	"github.com/wJiaaa/plume/pkg/pluginsdk/plugintest"
)

func TestFakeHostMediaAssetsQueryLineageAndScopes(t *testing.T) {
	srv := pluginsdk.NewV2(pluginapi.Identity{
		ID:      "com.example.gallery-headless",
		Version: "1.0.0",
		API:     pluginapi.V2_11Range,
	})

	if err := srv.OnUIRPC(func(ctx context.Context, req pluginapi.UIRPCRequest, host *pluginsdk.Host) (pluginapi.UIRPCResponse, error) {
		switch req.Method {
		case "query":
			var q pluginapi.MediaAssetQueryRequest
			if len(req.Args) > 0 {
				if err := json.Unmarshal(req.Args, &q); err != nil {
					return pluginapi.UIRPCResponse{}, err
				}
			}
			resp, err := host.Media().QueryAssets(ctx, q)
			if err != nil {
				return pluginapi.UIRPCResponse{}, err
			}
			b, _ := json.Marshal(resp)
			return pluginapi.UIRPCResponse{Result: b}, nil
		case "upsert":
			var u pluginapi.MediaAssetUpsertRequest
			if err := json.Unmarshal(req.Args, &u); err != nil {
				return pluginapi.UIRPCResponse{}, err
			}
			if err := host.Media().UpsertAsset(ctx, u); err != nil {
				return pluginapi.UIRPCResponse{}, err
			}
			return pluginapi.UIRPCResponse{Result: json.RawMessage(`{"ok":true}`)}, nil
		case "lineage":
			var l pluginapi.MediaAssetLineageRequest
			if err := json.Unmarshal(req.Args, &l); err != nil {
				return pluginapi.UIRPCResponse{}, err
			}
			resp, err := host.Media().Lineage(ctx, l)
			if err != nil {
				return pluginapi.UIRPCResponse{}, err
			}
			b, _ := json.Marshal(resp)
			return pluginapi.UIRPCResponse{Result: b}, nil
		case "delete":
			var d pluginapi.MediaAssetDeleteRequest
			if err := json.Unmarshal(req.Args, &d); err != nil {
				return pluginapi.UIRPCResponse{}, err
			}
			if err := host.Media().DeleteAsset(ctx, d); err != nil {
				return pluginapi.UIRPCResponse{}, err
			}
			return pluginapi.UIRPCResponse{Result: json.RawMessage(`{"ok":true}`)}, nil
		case "reveal":
			var r struct {
				MediaRef     string `json:"mediaRef"`
				GestureToken string `json:"gestureToken"`
			}
			if err := json.Unmarshal(req.Args, &r); err != nil {
				return pluginapi.UIRPCResponse{}, err
			}
			if err := host.FilesExport().Reveal(ctx, r.MediaRef, r.GestureToken); err != nil {
				return pluginapi.UIRPCResponse{}, err
			}
			return pluginapi.UIRPCResponse{Result: json.RawMessage(`{"ok":true}`)}, nil
		default:
			return pluginapi.UIRPCResponse{}, pluginapi.NewError(pluginapi.CodeUnsupported, "unknown method")
		}
	}); err != nil {
		t.Fatalf("OnUIRPC: %v", err)
	}

	h := plugintest.New(t, srv,
		plugintest.WithSessionID("sess-A"),
		plugintest.WithSessions(
			pluginsdk.SessionSummary{ID: "sess-A", Title: "Design Sprint"},
			pluginsdk.SessionSummary{ID: "sess-B", Title: "Private Chat"},
		),
		plugintest.WithCapabilities(pluginapi.CapMediaRW, pluginapi.CapFilesExport),
		plugintest.WithMediaAssets(
			pluginapi.MediaAssetItem{
				ObjectID:      "g1.png",
				MediaRef:      "media://_imagegen/g1.png",
				Scope:         "_imagegen",
				Kind:          "generated",
				Source:        "plume.image",
				MIME:          "image/png",
				Title:         "Cyberpunk Fox",
				Prompt:        "neon fox rain alley",
				Model:         "imagen-3",
				SessionID:     "sess-A",
				Width:         1024,
				Height:        1024,
				Size:          20480,
				Extra:         json.RawMessage(`{"seed":7,"steps":30}`),
				CreatedAtUnix: 1700000100,
			},
			pluginapi.MediaAssetItem{
				ObjectID:      "g2.png",
				MediaRef:      "media://_imagegen/g2.png",
				Scope:         "_imagegen",
				Kind:          "annotated",
				Source:        "host.annotate",
				MIME:          "image/png",
				Title:         "Cyberpunk Fox Marked",
				Prompt:        "neon fox red arrow",
				SessionID:     "sess-A",
				Width:         1024,
				Height:        1024,
				Size:          24576,
				CreatedAtUnix: 1700000200,
			},
			pluginapi.MediaAssetItem{
				ObjectID:      "s1.png",
				MediaRef:      "media://_screencap/s1.png",
				Scope:         "_screencap",
				Kind:          "screenshot",
				Source:        "com.plumeai.screenshot",
				MIME:          "image/png",
				Title:         "Window Capture",
				Width:         1440,
				Height:        900,
				Size:          40960,
				CreatedAtUnix: 1700000300,
			},
			pluginapi.MediaAssetItem{
				ObjectID:      "priv-b.png",
				MediaRef:      "media://sess-B/priv-b.png",
				Scope:         "sess-B",
				Kind:          "reference",
				Source:        "plume.image",
				Title:         "Private Reference",
				SessionID:     "sess-B",
				CreatedAtUnix: 1700000400,
			},
		),
		plugintest.WithMediaLineage(
			pluginapi.MediaLineageEdge{ParentID: "g1.png", ChildID: "g2.png", Relation: "annotate", CreatedAtUnix: 1700000200},
			// 跨会话私有节点即使有边也不得泄露给 sess-A。
			pluginapi.MediaLineageEdge{ParentID: "priv-b.png", ChildID: "g1.png", Relation: "edit", CreatedAtUnix: 1700000100},
		),
	)

	// 1. 默认查询返回共享命名空间（_imagegen + _screencap），按 CreatedAtUnix DESC 排序，屏蔽 sess-B，且正确计算 FamilySize。
	qRaw, err := h.CallUIRPC(pluginapi.UIRPCRequest{SurfaceID: "gallery", Method: "query", Args: json.RawMessage(`{"limit":2}`)})
	if err != nil {
		t.Fatalf("query page 1 failed: %v", err)
	}
	var q1 pluginapi.MediaAssetQueryResponse
	if err := json.Unmarshal(qRaw.Result, &q1); err != nil {
		t.Fatalf("unmarshal q1: %v", err)
	}
	if q1.Total != 3 || !q1.HasMore || len(q1.Items) != 2 {
		t.Fatalf("unexpected page 1 summary: %+v", q1)
	}
	if q1.Items[0].ObjectID != "s1.png" || q1.Items[0].FamilySize != 1 {
		t.Fatalf("expected s1.png first with FamilySize=1, got %+v", q1.Items[0])
	}
	// g2.png 在分页中虽仅与 g1.png 连通（跨页），FamilySize 仍必须准确为 2 且不计入不可见的 priv-b.png。
	if q1.Items[1].ObjectID != "g2.png" || q1.Items[1].FamilySize != 2 || q1.Items[1].SessionTitle != "Design Sprint" {
		t.Fatalf("expected g2.png second with FamilySize=2, got %+v", q1.Items[1])
	}

	// 2. 多词大小写不敏感检索 + source 过滤。
	qSearchRaw, err := h.CallUIRPC(pluginapi.UIRPCRequest{
		SurfaceID: "gallery",
		Method:    "query",
		Args:      json.RawMessage(`{"query":"NEON rain","source":"plume.image"}`),
	})
	if err != nil {
		t.Fatalf("query search failed: %v", err)
	}
	var qSearch pluginapi.MediaAssetQueryResponse
	if err := json.Unmarshal(qSearchRaw.Result, &qSearch); err != nil {
		t.Fatalf("unmarshal qSearch: %v", err)
	}
	if qSearch.Total != 1 || len(qSearch.Items) != 1 || qSearch.Items[0].ObjectID != "g1.png" {
		t.Fatalf("unexpected search result: %+v", qSearch)
	}
	// priv-b.png 不在共享作用域内，g1.png 的 ParentIDs 不得泄露 priv-b.png。
	if len(qSearch.Items[0].ParentIDs) != 0 || len(qSearch.Items[0].ChildIDs) != 1 || qSearch.Items[0].ChildIDs[0] != "g2.png" {
		t.Fatalf("unexpected filtered lineage refs on g1.png: parents=%v children=%v", qSearch.Items[0].ParentIDs, qSearch.Items[0].ChildIDs)
	}

	// 3. 越权查询其他会话作用域必须返回 CodePermissionDenied。
	_, err = h.CallUIRPC(pluginapi.UIRPCRequest{
		SurfaceID: "gallery",
		Method:    "query",
		Args:      json.RawMessage(`{"scopes":["sess-B"]}`),
	})
	assertFakeErrCode(t, err, pluginapi.CodePermissionDenied, "cross-session query_assets")

	// 4. upsert_asset 省略 source 时自动回填当前插件 ID，并支持追加血缘边。
	if _, err := h.CallUIRPC(pluginapi.UIRPCRequest{
		SurfaceID: "gallery",
		Method:    "upsert",
		Args:      json.RawMessage(`{"mediaRef":"media://_imagegen/g3.png","kind":"generated","title":"Fox Final","parents":[{"mediaRef":"media://_imagegen/g2.png","relation":"edit"}]}`),
	}); err != nil {
		t.Fatalf("upsert g3 failed: %v", err)
	}

	// 5. lineage 返回 3 节点完整连通家族（g1 -> g2 -> g3），依然严格过滤 sess-B 的 priv-b.png。
	linRaw, err := h.CallUIRPC(pluginapi.UIRPCRequest{
		SurfaceID: "gallery",
		Method:    "lineage",
		Args:      json.RawMessage(`{"mediaRef":"media://_imagegen/g2.png"}`),
	})
	if err != nil {
		t.Fatalf("lineage g2 failed: %v", err)
	}
	var lin pluginapi.MediaAssetLineageResponse
	if err := json.Unmarshal(linRaw.Result, &lin); err != nil {
		t.Fatalf("unmarshal lineage: %v", err)
	}
	if lin.Root.ObjectID != "g2.png" || lin.Root.FamilySize != 3 || len(lin.Items) != 3 || len(lin.Edges) != 2 {
		t.Fatalf("unexpected 3-node lineage: root=%+v items=%d edges=%+v", lin.Root, len(lin.Items), lin.Edges)
	}
	var foundG3 bool
	for _, item := range lin.Items {
		if item.ObjectID == "priv-b.png" {
			t.Fatal("lineage must not leak private session asset priv-b.png")
		}
		if item.ObjectID == "g3.png" {
			foundG3 = true
			if item.Source != "com.example.gallery-headless" {
				t.Fatalf("expected default Source to calling plugin ID, got %q", item.Source)
			}
		}
	}
	if !foundG3 {
		t.Fatal("expected g3.png in lineage items")
	}

	// 6. lineage 不存在的资产返回 CodeNotFound。
	_, err = h.CallUIRPC(pluginapi.UIRPCRequest{
		SurfaceID: "gallery",
		Method:    "lineage",
		Args:      json.RawMessage(`{"mediaRef":"media://_imagegen/missing.png"}`),
	})
	assertFakeErrCode(t, err, pluginapi.CodeNotFound, "missing asset lineage")

	// 7. delete_asset 拒绝删除会话私有附件，放行删除共享作用域资产并同步清理关联血缘边。
	_, err = h.CallUIRPC(pluginapi.UIRPCRequest{
		SurfaceID: "gallery",
		Method:    "delete",
		Args:      json.RawMessage(`{"mediaRef":"media://sess-A/local.png"}`),
	})
	assertFakeErrCode(t, err, pluginapi.CodePermissionDenied, "delete session-private media")

	if _, err := h.CallUIRPC(pluginapi.UIRPCRequest{
		SurfaceID: "gallery",
		Method:    "delete",
		Args:      json.RawMessage(`{"mediaRef":"media://_imagegen/g3.png"}`),
	}); err != nil {
		t.Fatalf("delete shared asset g3 failed: %v", err)
	}
	for _, a := range h.MediaAssets() {
		if a.ObjectID == "g3.png" {
			t.Fatal("g3.png should be deleted from fake host MediaAssets")
		}
	}
	for _, e := range h.MediaLineageEdges() {
		if e.ParentID == "g3.png" || e.ChildID == "g3.png" {
			t.Fatalf("lineage edge referencing deleted g3.png remained: %+v", e)
		}
	}

	// 8. files.export/reveal 校验跨会话授权并记录合法调用。
	_, err = h.CallUIRPC(pluginapi.UIRPCRequest{
		SurfaceID: "gallery",
		Method:    "reveal",
		Args:      json.RawMessage(`{"mediaRef":"media://sess-B/priv-b.png","gestureToken":"gt-1"}`),
	})
	assertFakeErrCode(t, err, pluginapi.CodePermissionDenied, "cross-session reveal")

	if _, err := h.CallUIRPC(pluginapi.UIRPCRequest{
		SurfaceID: "gallery",
		Method:    "reveal",
		Args:      json.RawMessage(`{"mediaRef":"media://_screencap/s1.png","gestureToken":"gt-2"}`),
	}); err != nil {
		t.Fatalf("reveal shared screenshot failed: %v", err)
	}
	revealed := h.RevealedMedia()
	if len(revealed) != 1 || revealed[0].MediaRef != "media://_screencap/s1.png" || revealed[0].GestureToken != "gt-2" {
		t.Fatalf("unexpected revealed calls: %+v", revealed)
	}
}

func TestFakeHostFilesExportRevealCustomHandlerAndListMeta(t *testing.T) {
	srv := pluginsdk.NewV2(pluginapi.Identity{
		ID:      "com.example.reveal-hook",
		Version: "1.0.0",
		API:     pluginapi.V2_11Range,
	})
	if err := srv.Tool("probe", emptyObjSchema, func(ctx context.Context, run pluginsdk.ToolRun) (pluginapi.ToolResult, error) {
		refs, err := run.Media().List(ctx)
		if err != nil || len(refs) != 1 {
			return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeHandlerError, "unexpected list result")
		}
		meta, err := run.Media().ListMeta(ctx, pluginapi.MediaListMetaRequest{SessionID: "_imagegen", Limit: 10})
		if err != nil || meta.Total != 1 || meta.Items[0].Width != 800 {
			return pluginapi.ToolResult{}, pluginapi.NewError(pluginapi.CodeHandlerError, "unexpected list_meta result")
		}
		if err := run.Host.FilesExport().Reveal(ctx, "media://_imagegen/shot.png", "gt-hook"); err != nil {
			return pluginapi.ToolResult{}, err
		}
		return pluginapi.ToolResult{Content: "ok"}, nil
	}); err != nil {
		t.Fatal(err)
	}

	var hookRef, hookTok string
	h := plugintest.New(t, srv,
		plugintest.WithCapabilities(pluginapi.CapMediaRW, pluginapi.CapFilesExport),
		plugintest.WithMediaAssets(pluginapi.MediaAssetItem{
			ObjectID: "shot.png",
			MediaRef: "media://_imagegen/shot.png",
			Scope:    "_imagegen",
			MIME:     "image/png",
			Width:    800,
			Height:   600,
			Size:     12345,
		}),
		plugintest.WithFilesExportRevealHandler(func(_ context.Context, mediaRef, gestureToken string) error {
			hookRef = mediaRef
			hookTok = gestureToken
			return nil
		}),
	)

	if _, err := h.CallTool("probe", nil); err != nil {
		t.Fatalf("CallTool probe failed: %v", err)
	}
	if hookRef != "media://_imagegen/shot.png" || hookTok != "gt-hook" {
		t.Fatalf("reveal hook mismatch: ref=%q tok=%q", hookRef, hookTok)
	}
}

func assertFakeErrCode(t *testing.T, err error, want pluginapi.Code, label string) {
	t.Helper()
	var perr *pluginapi.Error
	if !errors.As(err, &perr) || perr.Code != want {
		t.Fatalf("%s: expected error code %q, got %v", label, want, err)
	}
}
