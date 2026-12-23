// media_assets_test.go 验证 capext/media 的 upsert_asset、query_assets、lineage 与 delete_asset 网关校验与安全边界。
package media

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

type fakeMediaAssetStore struct {
	fakeMediaStore
	lastUpsertCaller string
	lastUpsertReq    pluginapi.MediaAssetUpsertRequest
	lastQueryReq     pluginapi.MediaAssetQueryRequest
	lastLineageRef   string
	lastDeleteRef    string
	queryResp        pluginapi.MediaAssetQueryResponse
	lineageResp      pluginapi.MediaAssetLineageResponse
}

func (f *fakeMediaAssetStore) UpsertAsset(_ context.Context, callerSessionID string, req pluginapi.MediaAssetUpsertRequest) error {
	f.lastUpsertCaller = callerSessionID
	f.lastUpsertReq = req
	return nil
}

func (f *fakeMediaAssetStore) QueryAssets(_ context.Context, _ string, req pluginapi.MediaAssetQueryRequest) (pluginapi.MediaAssetQueryResponse, error) {
	f.lastQueryReq = req
	return f.queryResp, nil
}

func (f *fakeMediaAssetStore) Lineage(_ context.Context, _, mediaRef string) (pluginapi.MediaAssetLineageResponse, error) {
	f.lastLineageRef = mediaRef
	return f.lineageResp, nil
}

func (f *fakeMediaAssetStore) DeleteSharedAsset(_ context.Context, _, mediaRef string) error {
	f.lastDeleteRef = mediaRef
	return nil
}

func TestMediaAssetHandlersSecurityAndContracts(t *testing.T) {
	ctx := context.Background()

	// 未实现 MediaAssetOps 时统一返回 CodeUnsupported。
	plain := &fakeMediaStore{}
	if _, err := HandleUpsertAsset(ctx, plain, "sess-a", "plume.image", json.RawMessage(`{"mediaRef":"media://_imagegen/a.png"}`)); err == nil {
		t.Fatal("expected CodeUnsupported")
	} else {
		assertErrCode(t, err, pluginapi.CodeUnsupported)
	}

	store := &fakeMediaAssetStore{
		queryResp: pluginapi.MediaAssetQueryResponse{
			Items: []pluginapi.MediaAssetItem{{
				ObjectID:   "a.png",
				MediaRef:   "media://_imagegen/a.png",
				Scope:      MediaNamespaceImageGen,
				FamilySize: 2,
			}},
			Total: 3,
		},
		lineageResp: pluginapi.MediaAssetLineageResponse{
			Root:  pluginapi.MediaAssetItem{ObjectID: "a.png", MediaRef: "media://_imagegen/a.png"},
			Items: []pluginapi.MediaAssetItem{{ObjectID: "a.png", MediaRef: "media://_imagegen/a.png"}},
			Edges: []pluginapi.MediaLineageEdge{},
		},
	}

	// 1. HandleUpsertAsset：以 pluginID 强制覆盖 source 防伪造、拒绝跨会话引用/父引用、拒绝超限 extra。
	if _, err := HandleUpsertAsset(ctx, store, "sess-a", "com.demo.studio", json.RawMessage(`{
		"mediaRef": "media://_imagegen/a.png",
		"kind": "generated",
		"source": "plume.image",
		"extra": { "seed": 7 },
		"parents": [
			{"mediaRef": "media://a.png", "relation": "edit"},
			{"mediaRef": "media://sess-a/ref.png", "relation": "edit"}
		]
	}`)); err != nil {
		t.Fatalf("HandleUpsertAsset failed: %v", err)
	}
	if store.lastUpsertReq.Source != "com.demo.studio" {
		t.Fatalf("source must be pinned to caller pluginID, got %q", store.lastUpsertReq.Source)
	}
	if string(store.lastUpsertReq.Extra) != `{"seed":7}` {
		t.Fatalf("extra must be compacted, got %s", store.lastUpsertReq.Extra)
	}
	if len(store.lastUpsertReq.Parents) != 1 || store.lastUpsertReq.Parents[0].MediaRef != "media://sess-a/ref.png" {
		t.Fatalf("canonical self-loop should be skipped and valid parent normalized: %+v", store.lastUpsertReq.Parents)
	}

	// 跨会话 mediaRef 与跨会话父引用均返回 CodePermissionDenied。
	_, err := HandleUpsertAsset(ctx, store, "sess-a", "com.demo.studio", json.RawMessage(`{"mediaRef":"media://sess-b/a.png"}`))
	assertErrCode(t, err, pluginapi.CodePermissionDenied)
	_, err = HandleUpsertAsset(ctx, store, "sess-a", "com.demo.studio", json.RawMessage(`{
		"mediaRef": "media://_imagegen/a.png",
		"parents": [{"mediaRef": "media://sess-b/p.png"}]
	}`))
	assertErrCode(t, err, pluginapi.CodePermissionDenied)

	// 超出 16 KiB extra 或非对象 JSON 返回 CodeInvalidArgument。
	oversize := `{"mediaRef":"media://_imagegen/a.png","extra":{"d":"` + strings.Repeat("x", pluginapi.MaxMediaAssetExtraBytes) + `"}}`
	_, err = HandleUpsertAsset(ctx, store, "sess-a", "com.demo.studio", json.RawMessage(oversize))
	assertErrCode(t, err, pluginapi.CodeInvalidArgument)
	_, err = HandleUpsertAsset(ctx, store, "sess-a", "com.demo.studio", json.RawMessage(`{"mediaRef":"media://_imagegen/a.png","extra":[1,2]}`))
	assertErrCode(t, err, pluginapi.CodeInvalidArgument)

	// 2. HandleQueryAssets：空 scopes 默认 _imagegen + _screencap，拒绝跨会话 scope。
	rawQ, err := HandleQueryAssets(ctx, store, "", json.RawMessage(`{"limit":1}`))
	if err != nil {
		t.Fatalf("HandleQueryAssets failed: %v", err)
	}
	var qResp pluginapi.MediaAssetQueryResponse
	if err := json.Unmarshal(rawQ, &qResp); err != nil || !qResp.HasMore || qResp.Total != 3 || len(qResp.Items) != 1 {
		t.Fatalf("unexpected query_assets response: %s err=%v", rawQ, err)
	}
	if len(store.lastQueryReq.Scopes) != 2 || store.lastQueryReq.Scopes[0] != MediaNamespaceImageGen || store.lastQueryReq.Scopes[1] != MediaNamespaceScreenCap {
		t.Fatalf("default scopes mismatch: %+v", store.lastQueryReq.Scopes)
	}
	_, err = HandleQueryAssets(ctx, store, "sess-a", json.RawMessage(`{"scopes":["sess-b"]}`))
	assertErrCode(t, err, pluginapi.CodePermissionDenied)

	// 3. HandleLineage：跨会话拒绝，合法引用规范化透传。
	if _, err := HandleLineage(ctx, store, "sess-a", json.RawMessage(`{"mediaRef":"media://_imagegen/a.png"}`)); err != nil {
		t.Fatalf("HandleLineage failed: %v", err)
	}
	if store.lastLineageRef != "media://_imagegen/a.png" {
		t.Fatalf("unexpected lineage ref: %q", store.lastLineageRef)
	}
	_, err = HandleLineage(ctx, store, "sess-a", json.RawMessage(`{"mediaRef":"media://sess-b/a.png"}`))
	assertErrCode(t, err, pluginapi.CodePermissionDenied)

	// 4. HandleDeleteAsset：仅放行 _imagegen / _screencap，拒绝私有会话媒体。
	if _, err := HandleDeleteAsset(ctx, store, "", json.RawMessage(`{"mediaRef":"media://_imagegen/a.png"}`)); err != nil {
		t.Fatalf("HandleDeleteAsset shared failed: %v", err)
	}
	if store.lastDeleteRef != "media://_imagegen/a.png" {
		t.Fatalf("unexpected delete ref: %q", store.lastDeleteRef)
	}
	_, err = HandleDeleteAsset(ctx, store, "sess-a", json.RawMessage(`{"mediaRef":"media://sess-a/a.png"}`))
	assertErrCode(t, err, pluginapi.CodePermissionDenied)
}
