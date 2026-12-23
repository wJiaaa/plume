// plugin_media_assets_test.go 验证 PluginMediaStore 实现 media.MediaAssetOps 的尺寸自动探测、
// 会话标题与项目名补齐、受控作用域隔离、血缘上限保护及共享作用域安全删除语义。
package sessionops

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/core/session"
	"plume/internal/core/workspace/project"
)

func TestPluginMediaStoreAssetsUpsertQueryLineageAndDelete(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	workDir := filepath.Join(t.TempDir(), "brand-studio")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	proj, err := project.New(workDir, "Brand Studio")
	if err != nil {
		t.Fatal(err)
	}
	if err := project.Save(dataDir, []project.Project{proj}); err != nil {
		t.Fatal(err)
	}

	sessStore := openTestMediaSessionStore(t, dataDir)
	s1, err := sessStore.CreateWithOptions(ctx, session.CreateOptions{
		Title:     "海报设计讨论",
		ProjectID: proj.ID,
		CWD:       workDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	s2, err := sessStore.CreateWithOptions(ctx, session.CreateOptions{Title: "其他私有会话"})
	if err != nil {
		t.Fatal(err)
	}

	store := PluginMediaStore{DataDir: dataDir, Store: sessStore}
	rootPNG := makeTestPNGBytes(t, 64, 48)
	childPNG := makeTestPNGBytes(t, 96, 72)
	privPNG := makeTestPNGBytes(t, 32, 32)

	rootRef, err := store.Save(ctx, ImageGenMediaSessionID, "image/png", rootPNG)
	if err != nil {
		t.Fatal(err)
	}
	childRef, err := store.Save(ctx, ImageGenMediaSessionID, "image/png", childPNG)
	if err != nil {
		t.Fatal(err)
	}
	// 同时将 childRef 登记到 s1 私有作用域，验证共享画廊删除不影响会话消息引用。
	childObjID, err := store.ResolveAuthorizedObject(ctx, s1.ID, childRef)
	if err != nil {
		t.Fatal(err)
	}
	if err := sessStore.RecordMediaRef(ctx, s1.ID, childObjID, "image/png"); err != nil {
		t.Fatal(err)
	}
	privRef, err := store.Save(ctx, s2.ID, "image/png", privPNG)
	if err != nil {
		t.Fatal(err)
	}

	// 1. UpsertAsset 自动探测缺失宽高、保留已有 extra.projectName、并在缺省时从会话工作区安全补齐 projectName。
	if err := store.UpsertAsset(ctx, s1.ID, pluginapi.MediaAssetUpsertRequest{
		MediaRef:  rootRef,
		Kind:      "generated",
		Source:    "plume.image",
		Title:     "初版海报",
		Prompt:    "minimal poster",
		Model:     "gpt-image-1",
		SessionID: s1.ID,
		Extra:     json.RawMessage(`{"quality":"high"}`),
	}); err != nil {
		t.Fatalf("UpsertAsset root failed: %v", err)
	}
	if err := store.UpsertAsset(ctx, s1.ID, pluginapi.MediaAssetUpsertRequest{
		MediaRef:  childRef,
		Kind:      "generated",
		Source:    "plume.image",
		Title:     "改版海报",
		Prompt:    "minimal poster warm tone",
		Model:     "gpt-image-1",
		SessionID: s1.ID,
		Extra:     json.RawMessage(`{"projectName":"Explicit Override","steps":24}`),
		Parents:   []pluginapi.MediaAssetParent{{MediaRef: rootRef, Relation: "edit"}},
	}); err != nil {
		t.Fatalf("UpsertAsset child failed: %v", err)
	}
	if err := store.UpsertAsset(ctx, s2.ID, pluginapi.MediaAssetUpsertRequest{
		MediaRef:  privRef,
		Kind:      "reference",
		Source:    "user",
		Title:     "私有参考图",
		SessionID: s2.ID,
	}); err != nil {
		t.Fatalf("UpsertAsset priv failed: %v", err)
	}

	// 2. QueryAssets 默认仅查共享域，通过 Validate()，补齐尺寸、SessionTitle、projectName 与 FamilySize。
	resp, err := store.QueryAssets(ctx, s1.ID, pluginapi.MediaAssetQueryRequest{Query: "poster"})
	if err != nil {
		t.Fatalf("QueryAssets failed: %v", err)
	}
	if err := resp.Validate(); err != nil {
		t.Fatalf("QueryAssets response failed Validate: %v", err)
	}
	if resp.Total != 2 || len(resp.Items) != 2 {
		t.Fatalf("expected 2 shared poster assets, got total=%d items=%+v", resp.Total, resp.Items)
	}
	byRef := map[string]pluginapi.MediaAssetItem{}
	for _, it := range resp.Items {
		byRef[it.MediaRef] = it
	}
	gotRoot := byRef[rootRef]
	if gotRoot.Width != 64 || gotRoot.Height != 48 || gotRoot.SessionTitle != "海报设计讨论" ||
		gotRoot.FamilySize != 2 || gotRoot.CreatedAtUnix <= 0 {
		t.Fatalf("root asset enrichment mismatch: %+v", gotRoot)
	}
	var rootExtra map[string]any
	if err := json.Unmarshal(gotRoot.Extra, &rootExtra); err != nil || rootExtra["projectName"] != "Brand Studio" || rootExtra["quality"] != "high" {
		t.Fatalf("root extra should auto-fill projectName without dropping existing fields: %s err=%v", gotRoot.Extra, err)
	}
	var childExtra map[string]any
	if err := json.Unmarshal(byRef[childRef].Extra, &childExtra); err != nil || childExtra["projectName"] != "Explicit Override" {
		t.Fatalf("existing extra.projectName must not be overwritten: %s err=%v", byRef[childRef].Extra, err)
	}

	// 跨会话查询必须拒绝。
	if _, err := store.QueryAssets(ctx, s1.ID, pluginapi.MediaAssetQueryRequest{Scopes: []string{s2.ID}}); err == nil {
		t.Fatal("cross-session QueryAssets must be denied")
	}

	// 3. Lineage 返回合法根资产、家族成员与有向边，且拒绝跨会话节点。
	lin, err := store.Lineage(ctx, s1.ID, childRef)
	if err != nil {
		t.Fatalf("Lineage failed: %v", err)
	}
	if err := lin.Validate(); err != nil {
		t.Fatalf("Lineage response failed Validate: %v", err)
	}
	if lin.Root.MediaRef != childRef || len(lin.Items) != 2 || len(lin.Edges) != 1 || lin.Edges[0].Relation != "edit" {
		t.Fatalf("Lineage mismatch: %+v", lin)
	}
	if _, err := store.Lineage(ctx, s1.ID, privRef); err == nil {
		t.Fatal("cross-session Lineage must be denied")
	}

	// 4. DeleteSharedAsset 拒绝私有作用域，摘除 _imagegen 后清理元数据但保留 s1 会话私有引用。
	var perr *pluginapi.Error
	if err := store.DeleteSharedAsset(ctx, s2.ID, privRef); !errors.As(err, &perr) || perr.Code != pluginapi.CodePermissionDenied {
		t.Fatalf("private DeleteSharedAsset must return CodePermissionDenied, got %v", err)
	}
	if err := store.DeleteSharedAsset(ctx, "", childRef); err != nil {
		t.Fatalf("DeleteSharedAsset failed: %v", err)
	}
	if _, _, err := store.Read(ctx, s1.ID, "media://"+s1.ID+"/"+childObjID); err != nil {
		t.Fatalf("chat session private media ref must stay readable after gallery delete: %v", err)
	}
	afterDel, err := store.QueryAssets(ctx, "", pluginapi.MediaAssetQueryRequest{})
	if err != nil || afterDel.Total != 1 || afterDel.Items[0].MediaRef != rootRef {
		t.Fatalf("expected only rootRef remaining in shared gallery, got %+v err=%v", afterDel, err)
	}
}

func TestUpsertSharedChildPromotesPrivateParentReferenceAcrossSessions(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	sessStore := openTestMediaSessionStore(t, dataDir)
	sA, err := sessStore.CreateWithOptions(ctx, session.CreateOptions{Title: "来源会话 A"})
	if err != nil {
		t.Fatal(err)
	}
	sB, err := sessStore.CreateWithOptions(ctx, session.CreateOptions{Title: "其他会话 B"})
	if err != nil {
		t.Fatal(err)
	}
	store := PluginMediaStore{DataDir: dataDir, Store: sessStore}

	// sA 上传两张私有图：refParent 被选作共享子图父节点，unrelatedPriv 未参与任何共享衍生。
	refParentRef, err := store.Save(ctx, sA.ID, "image/png", makeTestPNGBytes(t, 40, 30))
	if err != nil {
		t.Fatal(err)
	}
	unrelatedPrivRef, err := store.Save(ctx, sA.ID, "image/png", makeTestPNGBytes(t, 24, 24))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertAsset(ctx, sA.ID, pluginapi.MediaAssetUpsertRequest{
		MediaRef:  unrelatedPrivRef,
		Kind:      "reference",
		Title:     "未共享私有图",
		SessionID: sA.ID,
	}); err != nil {
		t.Fatal(err)
	}
	childRef, err := store.Save(ctx, ImageGenMediaSessionID, "image/png", makeTestPNGBytes(t, 80, 60))
	if err != nil {
		t.Fatal(err)
	}

	// 仅对共享子图调用 UpsertAsset（模拟直接对聊天上传图批注或改图），未先单独 upsert 父参考图。
	if err := store.UpsertAsset(ctx, sA.ID, pluginapi.MediaAssetUpsertRequest{
		MediaRef:  childRef,
		Kind:      "annotated",
		Source:    "host.annotate",
		Title:     "标绘派生图",
		SessionID: sA.ID,
		Parents:   []pluginapi.MediaAssetParent{{MediaRef: refParentRef, Relation: "annotate"}},
	}); err != nil {
		t.Fatalf("UpsertAsset shared child with private parent failed: %v", err)
	}

	parentObjID, err := store.ResolveAuthorizedObject(ctx, sA.ID, refParentRef)
	if err != nil {
		t.Fatal(err)
	}
	wantSharedParentRef := "media://" + ImageGenMediaSessionID + "/" + parentObjID

	// 分别以全局画廊（callerSID=""）与另一会话（callerSID=sB.ID）查询：
	// 子图 FamilySize 必为 2，父节点以 media://_imagegen/<refObj> 返回且可授权读取，而未选作父节点的私有图保持不可见。
	for _, callerSID := range []string{"", sB.ID} {
		qResp, qErr := store.QueryAssets(ctx, callerSID, pluginapi.MediaAssetQueryRequest{Kind: "annotated"})
		if qErr != nil || qResp.Total != 1 || len(qResp.Items) != 1 {
			t.Fatalf("caller=%q QueryAssets(annotated) mismatch: resp=%+v err=%v", callerSID, qResp, qErr)
		}
		if qResp.Items[0].FamilySize != 2 || len(qResp.Items[0].ParentIDs) != 1 || qResp.Items[0].ParentIDs[0] != parentObjID {
			t.Fatalf("caller=%q child FamilySize/ParentIDs broken: %+v", callerSID, qResp.Items[0])
		}

		lin, lErr := store.Lineage(ctx, callerSID, childRef)
		if lErr != nil {
			t.Fatalf("caller=%q Lineage failed: %v", callerSID, lErr)
		}
		if err := lin.Validate(); err != nil {
			t.Fatalf("caller=%q Lineage Validate failed: %v", callerSID, err)
		}
		if len(lin.Items) != 2 || len(lin.Edges) != 1 || lin.Edges[0].ParentID != parentObjID {
			t.Fatalf("caller=%q Lineage items/edges mismatch: %+v", callerSID, lin)
		}
		var foundParent *pluginapi.MediaAssetItem
		for i := range lin.Items {
			if lin.Items[i].ObjectID == parentObjID {
				foundParent = &lin.Items[i]
			}
		}
		if foundParent == nil || foundParent.MediaRef != wantSharedParentRef || foundParent.Kind != "reference" ||
			foundParent.Width != 40 || foundParent.Height != 30 || foundParent.SessionTitle != "来源会话 A" {
			t.Fatalf("caller=%q promoted parent asset mismatch: %+v", callerSID, foundParent)
		}
		if _, raw, rErr := store.Read(ctx, callerSID, wantSharedParentRef); rErr != nil || len(raw) == 0 {
			t.Fatalf("caller=%q promoted parent mediaRef must be readable: len=%d err=%v", callerSID, len(raw), rErr)
		}

		// 未被选作父节点的普通 sA 私有图绝不可泄露。
		allShared, aErr := store.QueryAssets(ctx, callerSID, pluginapi.MediaAssetQueryRequest{})
		if aErr != nil {
			t.Fatalf("caller=%q QueryAssets(all) failed: %v", callerSID, aErr)
		}
		for _, it := range allShared.Items {
			if it.MediaRef == unrelatedPrivRef || it.Title == "未共享私有图" {
				t.Fatalf("caller=%q leaked unrelated private media: %+v", callerSID, it)
			}
		}
	}

	// 从共享画廊删除被提升的参考图仅摘除 _imagegen 引用，原 sA 会话私有附件依然可读。
	if err := store.DeleteSharedAsset(ctx, "", wantSharedParentRef); err != nil {
		t.Fatalf("DeleteSharedAsset promoted parent failed: %v", err)
	}
	if _, _, err := store.Read(ctx, sA.ID, refParentRef); err != nil {
		t.Fatalf("deleting promoted parent from gallery must preserve sA chat ref: %v", err)
	}
	if _, _, err := store.Read(ctx, "", wantSharedParentRef); err == nil {
		t.Fatal("deleted promoted parent must no longer be readable via _imagegen")
	}
}
