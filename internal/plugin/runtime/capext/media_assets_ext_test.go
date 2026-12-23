// media_assets_ext_test.go 验证 capext Router 对 media.rw/{upsert_asset,query_assets,lineage,delete_asset} 的路由与来源防伪造。
package capext

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/runtime/capext/media"
	"plume/internal/plugin/runtime/capimpl"
)

type stubMediaAssetGatewayOps struct {
	lastUpsert  pluginapi.MediaAssetUpsertRequest
	lastQuery   pluginapi.MediaAssetQueryRequest
	lastLineage string
	lastDelete  string
}

func (s *stubMediaAssetGatewayOps) Save(context.Context, string, string, []byte) (string, error) {
	return "media://_imagegen/a.png", nil
}

func (s *stubMediaAssetGatewayOps) Read(context.Context, string, string) (string, []byte, error) {
	return "image/png", []byte("png"), nil
}

func (s *stubMediaAssetGatewayOps) List(context.Context, string) ([]string, error) {
	return nil, nil
}

func (s *stubMediaAssetGatewayOps) UpsertAsset(_ context.Context, _ string, req pluginapi.MediaAssetUpsertRequest) error {
	s.lastUpsert = req
	return nil
}

func (s *stubMediaAssetGatewayOps) QueryAssets(_ context.Context, _ string, req pluginapi.MediaAssetQueryRequest) (pluginapi.MediaAssetQueryResponse, error) {
	s.lastQuery = req
	return pluginapi.MediaAssetQueryResponse{
		Items: []pluginapi.MediaAssetItem{{
			ObjectID: "a.png", MediaRef: "media://_imagegen/a.png", Scope: media.MediaNamespaceImageGen, FamilySize: 1,
		}},
		Total: 1,
	}, nil
}

func (s *stubMediaAssetGatewayOps) Lineage(_ context.Context, _, ref string) (pluginapi.MediaAssetLineageResponse, error) {
	s.lastLineage = ref
	return pluginapi.MediaAssetLineageResponse{
		Root:  pluginapi.MediaAssetItem{ObjectID: "a.png", MediaRef: ref},
		Items: []pluginapi.MediaAssetItem{{ObjectID: "a.png", MediaRef: ref}},
		Edges: []pluginapi.MediaLineageEdge{},
	}, nil
}

func (s *stubMediaAssetGatewayOps) DeleteSharedAsset(_ context.Context, _, ref string) error {
	s.lastDelete = ref
	return nil
}

func TestHandleMediaRWAssetActionsRouting(t *testing.T) {
	ctx := context.Background()
	r := capimpl.New(capimpl.Config{})
	ops := &stubMediaAssetGatewayOps{}
	RegisterAll(r, Deps{MediaOps: ops})
	caller := capgate.CallerIdentity{PluginID: "com.plumeai.gallery"}

	if _, err := r.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapMediaRW, Action: pluginapi.MediaAssetActionUpsert,
		SessionID: "sess-1",
		Payload:   json.RawMessage(`{"mediaRef":"media://_imagegen/a.png","kind":"generated","source":"spoofed.id"}`),
	}); err != nil {
		t.Fatalf("upsert_asset route failed: %v", err)
	}
	if ops.lastUpsert.Source != caller.PluginID {
		t.Fatalf("expected source pinned to caller pluginID, got %q", ops.lastUpsert.Source)
	}

	rawQ, err := r.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapMediaRW, Action: pluginapi.MediaAssetActionQuery,
		Payload: json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatalf("query_assets route failed: %v", err)
	}
	var qResp pluginapi.MediaAssetQueryResponse
	if err := json.Unmarshal(rawQ, &qResp); err != nil || qResp.Total != 1 {
		t.Fatalf("unexpected query_assets result: %s err=%v", rawQ, err)
	}

	if _, err := r.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapMediaRW, Action: pluginapi.MediaAssetActionLineage,
		Payload: json.RawMessage(`{"mediaRef":"media://_imagegen/a.png"}`),
	}); err != nil {
		t.Fatalf("lineage route failed: %v", err)
	}
	if ops.lastLineage != "media://_imagegen/a.png" {
		t.Fatalf("unexpected lineage ref: %q", ops.lastLineage)
	}

	if _, err := r.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapMediaRW, Action: pluginapi.MediaAssetActionDelete,
		Payload: json.RawMessage(`{"mediaRef":"media://_imagegen/a.png"}`),
	}); err != nil {
		t.Fatalf("delete_asset route failed: %v", err)
	}
	if ops.lastDelete != "media://_imagegen/a.png" {
		t.Fatalf("unexpected delete ref: %q", ops.lastDelete)
	}
}
