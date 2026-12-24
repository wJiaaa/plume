// clients_media_test.go 验证 MediaClient（List/ListMeta/UpsertAsset/QueryAssets/Lineage/DeleteAsset）、
// FilesExportClient.Reveal 及 NewAttachMediaDraftAction / NewSendMediaAction 的端到端行为与边界反例。
package pluginsdk_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
	"github.com/wJiaaa/plume/pkg/pluginsdk/plugintest"
	"github.com/wJiaaa/plume/pkg/uischema"
)

func TestMediaClientListAndListMeta(t *testing.T) {
	var seenActions []string
	var badMetaMode bool

	srv := pluginsdk.New(pluginapi.Identity{ID: "com.example.mediameta", Version: "1.0.0", API: pluginapi.V2_13Range})
	if err := srv.Tool("probe_media", json.RawMessage(`{"type":"object"}`), func(ctx context.Context, run pluginsdk.ToolRun) (pluginapi.ToolResult, error) {
		var nilMedia *pluginsdk.MediaClient
		if _, err := nilMedia.List(ctx); err == nil {
			t.Errorf("expected nil MediaClient.List rejected")
		}
		if _, err := nilMedia.ListMeta(ctx, pluginapi.MediaListMetaRequest{}); err == nil {
			t.Errorf("expected nil MediaClient.ListMeta rejected")
		}
		if _, err := run.Media().ListMeta(ctx, pluginapi.MediaListMetaRequest{Limit: pluginapi.MaxViewListLimit + 1}); err == nil {
			t.Errorf("expected oversized ListMeta limit rejected locally")
		}

		refs, err := run.Media().List(ctx)
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		meta, err := run.Host.Media().ListMeta(ctx, pluginapi.MediaListMetaRequest{
			SessionID: "sess-1",
			Offset:    0,
			Limit:     20,
		})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}

		badMetaMode = true
		_, badErr := run.Media().ListMeta(ctx, pluginapi.MediaListMetaRequest{SessionID: "sess-1"})
		var perr *pluginapi.Error
		if !errors.As(badErr, &perr) || perr.Code != pluginapi.CodeInvalidResult {
			t.Errorf("expected CodeInvalidResult on malformed list_meta response, got %v", badErr)
		}

		out, _ := json.Marshal(map[string]any{"refs": refs, "meta": meta})
		return pluginapi.ToolResult{Output: out}, nil
	}); err != nil {
		t.Fatalf("register tool: %v", err)
	}

	h := plugintest.New(t, srv,
		plugintest.WithSessionID("sess-1"),
		plugintest.WithCapabilities(pluginapi.CapMediaRW),
		plugintest.WithCapabilityHandler(pluginapi.CapMediaRW, func(_ context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			seenActions = append(seenActions, req.Action)
			switch req.Action {
			case "list":
				b, _ := json.Marshal(map[string]any{
					"mediaRefs": []string{"media://sess-1/a.png", "media://sess-1/b.png"},
				})
				return pluginapi.CapabilityResult{Data: b}, nil
			case "list_meta":
				if badMetaMode {
					b, _ := json.Marshal(pluginapi.MediaListMetaResponse{
						Items: []pluginapi.MediaMetaItem{{MediaRef: "media://../escape.png"}},
					})
					return pluginapi.CapabilityResult{Data: b}, nil
				}
				b, _ := json.Marshal(pluginapi.MediaListMetaResponse{
					SessionID: "sess-1",
					Items: []pluginapi.MediaMetaItem{{
						MediaRef:      "media://sess-1/a.png",
						ThumbRef:      "media://sess-1/a-thumb.webp",
						SessionID:     "sess-1",
						MIME:          "image/png",
						Size:          4096,
						Width:         512,
						Height:        512,
						UpdatedAtUnix: 1700000100,
					}},
					Total:   2,
					Offset:  0,
					Limit:   20,
					HasMore: true,
				})
				return pluginapi.CapabilityResult{Data: b}, nil
			default:
				return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "unexpected action")
			}
		}),
	)

	res, err := h.CallTool("probe_media", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("CallTool probe_media failed: %v", err)
	}
	if len(seenActions) != 3 || seenActions[0] != "list" || seenActions[1] != "list_meta" || seenActions[2] != "list_meta" {
		t.Fatalf("unexpected media.rw actions: %v", seenActions)
	}

	var decoded struct {
		Refs []string                        `json:"refs"`
		Meta pluginapi.MediaListMetaResponse `json:"meta"`
	}
	if err := json.Unmarshal(res.Result.Output, &decoded); err != nil {
		t.Fatalf("unmarshal tool output: %v", err)
	}
	if len(decoded.Refs) != 2 || decoded.Refs[0] != "media://sess-1/a.png" {
		t.Fatalf("unexpected refs: %+v", decoded.Refs)
	}
	if decoded.Meta.Total != 2 || !decoded.Meta.HasMore || len(decoded.Meta.Items) != 1 || decoded.Meta.Items[0].Width != 512 {
		t.Fatalf("unexpected meta response: %+v", decoded.Meta)
	}
}

func TestMediaClientAssetsLineageAndValidation(t *testing.T) {
	srv := pluginsdk.New(pluginapi.Identity{ID: "com.example.gallery", Version: "1.0.0", API: pluginapi.V2_13Range})
	if err := srv.Tool("asset_flow", json.RawMessage(`{"type":"object"}`), func(ctx context.Context, run pluginsdk.ToolRun) (pluginapi.ToolResult, error) {
		var nilMedia *pluginsdk.MediaClient
		assertPluginErrCode(t, nilMedia.UpsertAsset(ctx, pluginapi.MediaAssetUpsertRequest{MediaRef: "media://_imagegen/a.png"}), pluginapi.CodeProcessExited)
		_, qNilErr := nilMedia.QueryAssets(ctx, pluginapi.MediaAssetQueryRequest{})
		assertPluginErrCode(t, qNilErr, pluginapi.CodeProcessExited)
		_, lNilErr := nilMedia.Lineage(ctx, pluginapi.MediaAssetLineageRequest{MediaRef: "media://_imagegen/a.png"})
		assertPluginErrCode(t, lNilErr, pluginapi.CodeProcessExited)
		assertPluginErrCode(t, nilMedia.DeleteAsset(ctx, pluginapi.MediaAssetDeleteRequest{MediaRef: "media://_imagegen/a.png"}), pluginapi.CodeProcessExited)

		// 客户端本地边界拦截，不得触达宿主。
		assertPluginErrCode(t, run.Media().UpsertAsset(ctx, pluginapi.MediaAssetUpsertRequest{
			MediaRef: "media://_imagegen/a.png",
			Extra:    json.RawMessage(`[]`),
		}), pluginapi.CodeInvalidArgument)
		_, badQErr := run.Media().QueryAssets(ctx, pluginapi.MediaAssetQueryRequest{Limit: pluginapi.MaxViewListLimit + 1})
		assertPluginErrCode(t, badQErr, pluginapi.CodeInvalidArgument)
		_, badLErr := run.Media().Lineage(ctx, pluginapi.MediaAssetLineageRequest{MediaRef: "https://example.com/a.png"})
		assertPluginErrCode(t, badLErr, pluginapi.CodeInvalidArgument)
		assertPluginErrCode(t, run.Media().DeleteAsset(ctx, pluginapi.MediaAssetDeleteRequest{MediaRef: "media://../bad.png"}), pluginapi.CodeInvalidArgument)

		// 正常写入父子资产、查询、谱系追踪与删除。
		if err := run.Media().UpsertAsset(ctx, pluginapi.MediaAssetUpsertRequest{
			MediaRef:    "media://_imagegen/root.png",
			Kind:        "generated",
			Title:       "Feather Icon",
			Prompt:      "Minimalist feather icon",
			Model:       "imagen-3",
			AspectRatio: "1:1",
			SessionID:   "sess-1",
			Width:       1024,
			Height:      1024,
			Extra:       json.RawMessage(`{"seed":100}`),
		}); err != nil {
			return pluginapi.ToolResult{}, err
		}
		if err := run.Media().UpsertAsset(ctx, pluginapi.MediaAssetUpsertRequest{
			MediaRef:  "media://_imagegen/child.png",
			Kind:      "generated",
			Title:     "Feather Icon v2",
			Prompt:    "Refined feather icon warm light",
			Model:     "imagen-3",
			SessionID: "sess-1",
			Width:     1024,
			Height:    1024,
			Parents: []pluginapi.MediaAssetParent{
				{MediaRef: "media://_imagegen/root.png", Relation: "edit"},
			},
		}); err != nil {
			return pluginapi.ToolResult{}, err
		}

		qResp, err := run.Media().QueryAssets(ctx, pluginapi.MediaAssetQueryRequest{
			Kind:  "generated",
			Query: "feather",
			Limit: 10,
		})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		linResp, err := run.Media().Lineage(ctx, pluginapi.MediaAssetLineageRequest{
			MediaRef: "media://_imagegen/child.png",
		})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		if err := run.Media().DeleteAsset(ctx, pluginapi.MediaAssetDeleteRequest{
			MediaRef: "media://_imagegen/child.png",
		}); err != nil {
			return pluginapi.ToolResult{}, err
		}
		afterDel, err := run.Media().QueryAssets(ctx, pluginapi.MediaAssetQueryRequest{Limit: 10})
		if err != nil {
			return pluginapi.ToolResult{}, err
		}

		out, _ := json.Marshal(map[string]any{
			"query":    qResp,
			"lineage":  linResp,
			"afterDel": afterDel,
		})
		return pluginapi.ToolResult{Output: out}, nil
	}); err != nil {
		t.Fatalf("register asset_flow: %v", err)
	}

	h := plugintest.New(t, srv,
		plugintest.WithSessionID("sess-1"),
		plugintest.WithSessions(pluginsdk.SessionSummary{ID: "sess-1", Title: "Brand Icons"}),
		plugintest.WithCapabilities(pluginapi.CapMediaRW),
	)

	res, err := h.CallTool("asset_flow", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("CallTool asset_flow failed: %v", err)
	}

	var decoded struct {
		Query    pluginapi.MediaAssetQueryResponse   `json:"query"`
		Lineage  pluginapi.MediaAssetLineageResponse `json:"lineage"`
		AfterDel pluginapi.MediaAssetQueryResponse   `json:"afterDel"`
	}
	if err := json.Unmarshal(res.Result.Output, &decoded); err != nil {
		t.Fatalf("unmarshal asset_flow output: %v", err)
	}
	if decoded.Query.Total != 2 || len(decoded.Query.Items) != 2 {
		t.Fatalf("expected 2 assets from QueryAssets, got %+v", decoded.Query)
	}
	if decoded.Query.Items[0].FamilySize != 2 || decoded.Query.Items[0].SessionTitle != "Brand Icons" {
		t.Fatalf("expected FamilySize=2 and SessionTitle populated, got %+v", decoded.Query.Items[0])
	}
	if decoded.Lineage.Root.ObjectID != "child.png" || len(decoded.Lineage.Items) != 2 || len(decoded.Lineage.Edges) != 1 {
		t.Fatalf("unexpected lineage response: %+v", decoded.Lineage)
	}
	if decoded.Lineage.Edges[0].ParentID != "root.png" || decoded.Lineage.Edges[0].ChildID != "child.png" || decoded.Lineage.Edges[0].Relation != "edit" {
		t.Fatalf("unexpected lineage edge: %+v", decoded.Lineage.Edges[0])
	}
	if decoded.AfterDel.Total != 1 || len(decoded.AfterDel.Items) != 1 || decoded.AfterDel.Items[0].ObjectID != "root.png" {
		t.Fatalf("expected only root.png after delete, got %+v", decoded.AfterDel)
	}
	if decoded.AfterDel.Items[0].FamilySize != 1 {
		t.Fatalf("expected root.png FamilySize=1 after child deleted, got %d", decoded.AfterDel.Items[0].FamilySize)
	}
}

func TestMediaClientRejectsMalformedAssetResponses(t *testing.T) {
	srv := pluginsdk.New(pluginapi.Identity{ID: "com.example.badresp", Version: "1.0.0", API: pluginapi.V2_13Range})
	if err := srv.Tool("probe_bad", json.RawMessage(`{"type":"object"}`), func(ctx context.Context, run pluginsdk.ToolRun) (pluginapi.ToolResult, error) {
		_, qErr := run.Media().QueryAssets(ctx, pluginapi.MediaAssetQueryRequest{})
		assertPluginErrCode(t, qErr, pluginapi.CodeInvalidResult)
		_, lErr := run.Media().Lineage(ctx, pluginapi.MediaAssetLineageRequest{MediaRef: "media://_imagegen/a.png"})
		assertPluginErrCode(t, lErr, pluginapi.CodeInvalidResult)
		return pluginapi.ToolResult{Content: "ok"}, nil
	}); err != nil {
		t.Fatalf("register probe_bad: %v", err)
	}

	h := plugintest.New(t, srv,
		plugintest.WithCapabilities(pluginapi.CapMediaRW),
		plugintest.WithCapabilityHandler(pluginapi.CapMediaRW, func(_ context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			switch req.Action {
			case pluginapi.MediaAssetActionQuery:
				b, _ := json.Marshal(pluginapi.MediaAssetQueryResponse{
					Items: []pluginapi.MediaAssetItem{{ObjectID: "a.png", MediaRef: "http://bad.invalid/a.png"}},
				})
				return pluginapi.CapabilityResult{Data: b}, nil
			case pluginapi.MediaAssetActionLineage:
				b, _ := json.Marshal(pluginapi.MediaAssetLineageResponse{
					Root:  pluginapi.MediaAssetItem{ObjectID: "a.png", MediaRef: "media://_imagegen/a.png"},
					Edges: []pluginapi.MediaLineageEdge{{ParentID: "a.png", ChildID: "a.png"}},
				})
				return pluginapi.CapabilityResult{Data: b}, nil
			default:
				return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeUnsupported, "unexpected")
			}
		}),
	)

	if _, err := h.CallTool("probe_bad", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("CallTool probe_bad failed: %v", err)
	}
}

func TestFilesExportRevealClient(t *testing.T) {
	srv := pluginsdk.New(pluginapi.Identity{ID: "com.example.reveal", Version: "1.0.0", API: pluginapi.V2_13Range})
	if err := srv.Tool("reveal_media", json.RawMessage(`{"type":"object"}`), func(ctx context.Context, run pluginsdk.ToolRun) (pluginapi.ToolResult, error) {
		var nilExport *pluginsdk.FilesExportClient
		assertPluginErrCode(t, nilExport.Reveal(ctx, "media://_imagegen/a.png", "gt-1"), pluginapi.CodeProcessExited)
		assertPluginErrCode(t, run.Host.FilesExport().Reveal(ctx, "https://example.com/a.png", "gt-1"), pluginapi.CodeInvalidArgument)
		assertPluginErrCode(t, run.Host.FilesExport().Reveal(ctx, "media://_imagegen/a.png", ""), pluginapi.CodePermissionDenied)

		if err := run.Host.FilesExport().Reveal(ctx, "media://_imagegen/a.png", "gt-reveal-1"); err != nil {
			return pluginapi.ToolResult{}, err
		}
		return pluginapi.ToolResult{Content: "revealed"}, nil
	}); err != nil {
		t.Fatalf("register reveal_media: %v", err)
	}

	h := plugintest.New(t, srv, plugintest.WithCapabilities(pluginapi.CapFilesExport))
	if _, err := h.CallTool("reveal_media", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("CallTool reveal_media failed: %v", err)
	}
	revealed := h.RevealedMedia()
	if len(revealed) != 1 || revealed[0].MediaRef != "media://_imagegen/a.png" || revealed[0].GestureToken != "gt-reveal-1" {
		t.Fatalf("unexpected revealed calls: %+v", revealed)
	}

	// 未授予 CapFilesExport 时必须返回 CodePermissionDenied。
	denySrv := pluginsdk.New(pluginapi.Identity{ID: "com.example.reveal.deny", Version: "1.0.0", API: pluginapi.V2_13Range})
	if err := denySrv.Tool("try_reveal", json.RawMessage(`{"type":"object"}`), func(ctx context.Context, run pluginsdk.ToolRun) (pluginapi.ToolResult, error) {
		return pluginapi.ToolResult{}, run.Host.FilesExport().Reveal(ctx, "media://_imagegen/a.png", "gt-1")
	}); err != nil {
		t.Fatalf("register try_reveal: %v", err)
	}
	denyH := plugintest.New(t, denySrv)
	_, err := denyH.CallTool("try_reveal", json.RawMessage(`{}`))
	assertPluginErrCode(t, err, pluginapi.CodePermissionDenied)
}

func TestNewAttachMediaDraftAndSendMediaActions(t *testing.T) {
	draftAct := pluginsdk.NewAttachMediaDraftAction(pluginsdk.AttachMediaDraftOptions{
		SessionID:    " sess-9 ",
		Text:         "Please edit this render",
		MediaRefs:    []string{" media://sess-9/img1.png ", "", "media://sess-9/img2.png"},
		Append:       true,
		FocusWindow:  true,
		OpenSession:  true,
		GestureToken: "gesture-tok-1",
	})
	if draftAct.Kind != uischema.HostActionDraftInSession || draftAct.Target != "sess-9" || draftAct.GestureToken != "gesture-tok-1" {
		t.Fatalf("unexpected draft HostAction header: %+v", draftAct)
	}
	if err := draftAct.Validate(); err != nil {
		t.Fatalf("draft HostAction.Validate failed: %v", err)
	}
	if draftAct.Payload["text"] != "Please edit this render" ||
		draftAct.Payload["append"] != true ||
		draftAct.Payload["focusWindow"] != true ||
		draftAct.Payload["openSession"] != true {
		t.Fatalf("unexpected draft payload flags: %+v", draftAct.Payload)
	}
	refs, ok := draftAct.Payload["attachMediaRefs"].([]string)
	if !ok || len(refs) != 2 || refs[0] != "media://sess-9/img1.png" || refs[1] != "media://sess-9/img2.png" {
		t.Fatalf("unexpected draft attachMediaRefs: %#v", draftAct.Payload["attachMediaRefs"])
	}

	sendAct := pluginsdk.NewSendMediaAction(pluginsdk.SendMediaOptions{
		SessionID:    " sess-9 ",
		Text:         "Change background to sunset",
		MediaRefs:    []string{" media://_imagegen/img1.png ", " "},
		FocusWindow:  true,
		OpenSession:  true,
		GestureToken: "gesture-send-1",
	})
	if sendAct.Kind != uischema.HostActionSend || sendAct.Target != "sess-9" || sendAct.GestureToken != "gesture-send-1" {
		t.Fatalf("unexpected send HostAction header: %+v", sendAct)
	}
	if err := sendAct.Validate(); err != nil {
		t.Fatalf("send HostAction.Validate failed: %v", err)
	}
	if sendAct.Payload["text"] != "Change background to sunset" ||
		sendAct.Payload["focusWindow"] != true ||
		sendAct.Payload["openSession"] != true {
		t.Fatalf("unexpected send payload flags: %+v", sendAct.Payload)
	}
	sendRefs, ok := sendAct.Payload["attachMediaRefs"].([]string)
	if !ok || len(sendRefs) != 1 || sendRefs[0] != "media://_imagegen/img1.png" {
		t.Fatalf("unexpected send attachMediaRefs: %#v", sendAct.Payload["attachMediaRefs"])
	}

	// 验证经 Host.HostAction / Host.HostActionWithResult 线协议往返（plugintest fake host 严格解码校验）。
	srv := pluginsdk.New(pluginapi.Identity{ID: "com.example.actions", Version: "1.0.0", API: pluginapi.V2_13Range})
	if err := srv.Tool("dispatch_media_actions", json.RawMessage(`{"type":"object"}`), func(ctx context.Context, run pluginsdk.ToolRun) (pluginapi.ToolResult, error) {
		a := pluginsdk.NewAttachMediaDraftAction(pluginsdk.AttachMediaDraftOptions{
			SessionID:   "sess-9",
			Text:        "Attached",
			MediaRefs:   []string{"media://sess-9/img1.png"},
			FocusWindow: true,
			OpenSession: true,
		})
		a.GestureToken = "gesture-tok-2"
		if err := run.Host.HostAction(ctx, a); err != nil {
			return pluginapi.ToolResult{}, err
		}
		s := pluginsdk.NewSendMediaAction(pluginsdk.SendMediaOptions{
			SessionID:    "sess-9",
			Text:         "Continue editing",
			MediaRefs:    []string{"media://_imagegen/img1.png"},
			OpenSession:  true,
			GestureToken: "gesture-tok-3",
		})
		raw, err := run.Host.HostActionWithResult(ctx, s)
		if err != nil {
			return pluginapi.ToolResult{}, err
		}
		return pluginapi.ToolResult{Output: raw}, nil
	}); err != nil {
		t.Fatalf("register tool: %v", err)
	}
	h := plugintest.New(t, srv,
		plugintest.WithCapabilities(pluginapi.CapUIHostAction),
		plugintest.WithHostActionHandler(func(_ context.Context, act uischema.HostAction) (json.RawMessage, error) {
			if act.Kind == uischema.HostActionSend {
				return json.RawMessage(`{"sent":true,"mode":"sent","sessionId":"sess-9"}`), nil
			}
			return json.RawMessage(`{"ok":true}`), nil
		}),
	)
	out, err := h.CallTool("dispatch_media_actions", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("CallTool dispatch_media_actions failed: %v", err)
	}
	if string(out.Result.Output) != `{"sent":true,"mode":"sent","sessionId":"sess-9"}` {
		t.Fatalf("unexpected send action result: %s", string(out.Result.Output))
	}
	acts := h.HostActions()
	if len(acts) != 2 || acts[0].Kind != uischema.HostActionDraftInSession || acts[1].Kind != uischema.HostActionSend {
		t.Fatalf("unexpected recorded host actions: %+v", acts)
	}
	if acts[0].Payload["openSession"] != true || acts[1].Payload["openSession"] != true {
		t.Fatalf("expected openSession=true preserved across wire: %+v", acts)
	}
}
