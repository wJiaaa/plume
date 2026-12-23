// media_assets_test.go 覆盖 sessions.db v7→v8 迁移、media_assets 原子 upsert、分页与多词检索、
// 受控作用域连通血缘 BFS、共享作用域删除语义及孤儿媒体死元数据同步清理。
package session

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"plume/internal/core/llm"
)

func TestSchemaUpgradeV7ToV8CreatesMediaAssetTables(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	v7Path := filepath.Join(tmp, "legacy-v7.db")

	v7Stmts := append([]string(nil), sessionBaselineDDL[:18]...)
	v7Stmts = append(v7Stmts,
		`INSERT INTO sessions (id, updated_at, summary) VALUES ('s-v7', 1000, '{"id":"s-v7","title":"V7会话","createdAt":1000,"updatedAt":1000}')`,
		`INSERT INTO records (session_id, seq, body) VALUES ('s-v7', 0, '{"role":"user","content":[{"type":"text","text":"v7保留消息"}]}')`,
		`INSERT INTO media_refs (scope, object_id, mime, created_at) VALUES ('_imagegen', 'v7-existing.png', 'image/png', 1000)`,
		`PRAGMA user_version = 7`,
	)
	execSQLStatements(t, ctx, v7Path, v7Stmts)

	st, err := Open(ctx, v7Path)
	if err != nil {
		t.Fatalf("v7 -> v8 迁移失败：%v", err)
	}
	assertSchemaEqualsCurrent(t, "migrated-v7-to-v8", inspectSchemaSnapshot(t, ctx, st))
	if _, err := os.Stat(v7Path + ".v7.bak"); err != nil {
		t.Fatalf("v7 升级前应生成 .v7.bak 热备：%v", err)
	}

	recs, err := st.Records(ctx, "s-v7")
	if err != nil || len(recs) != 1 || recs[0].Message.Text() != "v7保留消息" {
		t.Fatalf("v7 升级后原有会话消息丢失：%+v err=%v", recs, err)
	}
	if has, err := st.HasMediaRef(ctx, MediaScopeImageGen, "v7-existing.png"); err != nil || !has {
		t.Fatalf("v7 升级后原有 media_refs 丢失：has=%v err=%v", has, err)
	}
	if err := st.UpsertMediaAsset(ctx, MediaAsset{
		ObjectID: "v7-existing.png",
		Scope:    MediaScopeImageGen,
		Kind:     "generated",
		Title:    "升级后补充元数据",
	}, nil); err != nil {
		t.Fatalf("v8 写入 media_assets 失败：%v", err)
	}
	items, total, err := st.QueryMediaAssets(ctx, MediaAssetQuery{Scopes: []string{MediaScopeImageGen}})
	if err != nil || total != 1 || len(items) != 1 || items[0].Title != "升级后补充元数据" {
		t.Fatalf("v8 查询 media_assets 失败：total=%d items=%+v err=%v", total, items, err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(ctx, v7Path)
	if err != nil {
		t.Fatalf("重开 v8 库失败：%v", err)
	}
	defer func() { _ = reopened.Close() }()
	assertSchemaEqualsCurrent(t, "reopened-v8", inspectSchemaSnapshot(t, ctx, reopened))
	if _, err := os.Stat(v7Path + ".v8.bak"); !os.IsNotExist(err) {
		t.Fatalf("已是 v8 的库重开不应生成 .v8.bak")
	}
}

func TestUpsertMediaAssetPreservesCreatedAtFillsMissingAndSkipsSelfLoop(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "upsert.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	if err := st.RecordMediaRef(ctx, MediaScopeImageGen, "parent.png", "image/png"); err != nil {
		t.Fatal(err)
	}
	if err := st.RecordMediaRef(ctx, MediaScopeImageGen, "child.png", "image/png"); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertMediaAsset(ctx, MediaAsset{
		ObjectID:  "parent.png",
		Scope:     MediaScopeImageGen,
		Kind:      "generated",
		Title:     "原图",
		CreatedAt: 1000,
		UpdatedAt: 1000,
	}, nil); err != nil {
		t.Fatal(err)
	}

	// 首次写入部分字段。
	if err := st.UpsertMediaAsset(ctx, MediaAsset{
		ObjectID:  "child.png",
		Scope:     MediaScopeImageGen,
		Kind:      "generated",
		Title:     "首次标题",
		ExtraJSON: `{"seed":1}`,
		CreatedAt: 2000,
		UpdatedAt: 2000,
	}, nil); err != nil {
		t.Fatalf("首次 UpsertMediaAsset 失败：%v", err)
	}

	// 二次写入：保留首次 created_at 与已有非空字段，补全缺失字段，更新 extra_json 与 updated_at，跳过自环并去重血缘边。
	if err := st.UpsertMediaAsset(ctx, MediaAsset{
		ObjectID:    "child.png",
		Scope:       "sess-other",
		Kind:        "reference",
		Source:      "plume.image",
		MIME:        "image/png",
		Width:       1024,
		Height:      768,
		Size:        40960,
		SessionID:   "sess-1",
		CallID:      "call-1",
		Title:       "不应覆盖已有标题",
		Prompt:      "a corgi wearing a red hat",
		Model:       "gpt-image-1",
		AspectRatio: "4:3",
		BatchIndex:  2,
		ExtraJSON:   `{"seed":42,"steps":28}`,
		CreatedAt:   9999,
		UpdatedAt:   3500,
	}, []MediaLineageEdge{
		{ParentID: "child.png", Relation: "edit"},
		{ParentID: "child.png", ChildID: "child.png", Relation: "annotate"},
		{ParentID: "parent.png", Relation: "edit", CreatedAt: 2100},
		{ParentID: "parent.png", ChildID: "child.png", Relation: "edit", CreatedAt: 2200},
	}); err != nil {
		t.Fatalf("二次 UpsertMediaAsset 失败：%v", err)
	}

	items, total, err := st.QueryMediaAssets(ctx, MediaAssetQuery{
		Scopes: []string{MediaScopeImageGen},
		Query:  "corgi",
	})
	if err != nil || total != 1 || len(items) != 1 {
		t.Fatalf("查询补全后资产失败：total=%d items=%+v err=%v", total, items, err)
	}
	got := items[0]
	if got.CreatedAt != 2000 || got.UpdatedAt != 3500 {
		t.Fatalf("时间戳合并错误：created=%d updated=%d", got.CreatedAt, got.UpdatedAt)
	}
	if got.Scope != MediaScopeImageGen || got.Kind != "generated" || got.Title != "首次标题" {
		t.Fatalf("已有非空字段不应被覆盖：scope=%q kind=%q title=%q", got.Scope, got.Kind, got.Title)
	}
	if got.Source != "plume.image" || got.MIME != "image/png" || got.Width != 1024 || got.Height != 768 ||
		got.Size != 40960 || got.SessionID != "sess-1" || got.CallID != "call-1" ||
		got.Prompt != "a corgi wearing a red hat" || got.Model != "gpt-image-1" ||
		got.AspectRatio != "4:3" || got.BatchIndex != 2 || got.ExtraJSON != `{"seed":42,"steps":28}` {
		t.Fatalf("缺失字段补全或 extra_json 更新异常：%+v", got)
	}
	if !slices.Equal(got.ParentIDs, []string{"parent.png"}) || got.FamilySize != 2 {
		t.Fatalf("自环应跳过且有效父边应生效：parents=%v familySize=%d", got.ParentIDs, got.FamilySize)
	}

	// 验证 extra_json 16 KiB 硬上限与非法输入校验。
	exact16K := `{"p":"` + strings.Repeat("a", MaxMediaAssetExtraJSONBytes-8) + `"}`
	if len(exact16K) != MaxMediaAssetExtraJSONBytes {
		t.Fatalf("测试夹具构造错误：len=%d", len(exact16K))
	}
	if err := st.UpsertMediaAsset(ctx, MediaAsset{ObjectID: "child.png", ExtraJSON: exact16K}, nil); err != nil {
		t.Fatalf("恰好 16 KiB 的 extra_json 应放行：%v", err)
	}
	tooLarge := `{"p":"` + strings.Repeat("a", MaxMediaAssetExtraJSONBytes-7) + `"}`
	if err := st.UpsertMediaAsset(ctx, MediaAsset{ObjectID: "child.png", ExtraJSON: tooLarge}, nil); !errors.Is(err, ErrMediaAssetExtraTooLarge) {
		t.Fatalf("超过 16 KiB 的 extra_json 必须返回 ErrMediaAssetExtraTooLarge，got=%v", err)
	}
	for _, bad := range []MediaAsset{
		{ObjectID: "../escape.png"},
		{ObjectID: "child.png", Width: -1},
		{ObjectID: "child.png", ExtraJSON: `[1,2,3]`},
		{ObjectID: "child.png", ExtraJSON: `{not-json`},
	} {
		if err := st.UpsertMediaAsset(ctx, bad, nil); !errors.Is(err, ErrInvalidMediaAsset) {
			t.Fatalf("非法资产 %+v 必须返回 ErrInvalidMediaAsset，got=%v", bad, err)
		}
	}
	if err := st.UpsertMediaAsset(ctx, MediaAsset{ObjectID: "child.png"}, []MediaLineageEdge{
		{ParentID: "parent.png", ChildID: "other.png"},
	}); !errors.Is(err, ErrInvalidMediaAsset) {
		t.Fatalf("ChildID 不匹配当前资产必须返回 ErrInvalidMediaAsset，got=%v", err)
	}
}

func TestQueryMediaAssetsFiltersScopesSearchAndPagination(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "query.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	seed := func(scope string, asset MediaAsset, parents ...MediaLineageEdge) {
		t.Helper()
		if scope != "" {
			if err := st.RecordMediaRef(ctx, scope, asset.ObjectID, asset.MIME); err != nil {
				t.Fatal(err)
			}
		}
		if err := st.UpsertMediaAsset(ctx, asset, parents); err != nil {
			t.Fatal(err)
		}
	}

	seed(MediaScopeImageGen, MediaAsset{
		ObjectID: "a-tie.png", Scope: MediaScopeImageGen, Kind: "generated", Source: "plume.image",
		SessionID: "sess-1", Title: "小狗红帽子", Prompt: "corgi with red hat 100%_raw", Model: "gpt-image-1",
		CreatedAt: 3000,
	})
	seed(MediaScopeImageGen, MediaAsset{
		ObjectID: "b-tie.png", Scope: MediaScopeImageGen, Kind: "generated", Source: "plume.image",
		SessionID: "sess-1", Title: "Café Morning", Prompt: "sunlit espresso cup", Model: "flux-pro",
		CreatedAt: 3000,
	}, MediaLineageEdge{ParentID: "a-tie.png", Relation: "edit"})
	seed(MediaScopeScreenCap, MediaAsset{
		ObjectID: "c-cap.png", Scope: MediaScopeScreenCap, Kind: "screenshot", Source: "com.plumeai.screenshot",
		SessionID: "sess-2", Title: "桌面截图", Prompt: "window capture", Model: "",
		CreatedAt: 2000,
	}, MediaLineageEdge{ParentID: "b-tie.png", Relation: "annotate"})
	seed("sess-a", MediaAsset{
		ObjectID: "d-priv-a.png", Scope: "sess-a", Kind: "reference", Source: "user",
		SessionID: "sess-a", Title: "私有参考图A", Prompt: "corgi private",
		CreatedAt: 4000,
	})
	seed("sess-b", MediaAsset{
		ObjectID: "e-priv-b.png", Scope: "sess-b", Kind: "reference", Source: "user",
		SessionID: "sess-b", Title: "私有参考图B", Prompt: "corgi secret",
		CreatedAt: 5000,
	})
	// 无 media_refs 的孤儿元数据必须被自动屏蔽。
	seed("", MediaAsset{
		ObjectID: "orphan.png", Scope: MediaScopeImageGen, Kind: "generated", Source: "plume.image",
		Title: "孤儿图", Prompt: "corgi orphan", CreatedAt: 6000,
	})

	// 空 Scopes 白名单默认拒绝放行。
	emptyItems, emptyTotal, err := st.QueryMediaAssets(ctx, MediaAssetQuery{})
	if err != nil || emptyTotal != 0 || len(emptyItems) != 0 {
		t.Fatalf("空 Scopes 必须返回空结果，got total=%d items=%+v err=%v", emptyTotal, emptyItems, err)
	}

	// 共享白名单：排序 (created_at DESC, object_id ASC) + 分页总数 + 跨页 FamilySize 准确统计。
	page1, total, err := st.QueryMediaAssets(ctx, MediaAssetQuery{
		Scopes: []string{MediaScopeImageGen, MediaScopeScreenCap},
		Offset: 0,
		Limit:  2,
	})
	if err != nil || total != 3 || len(page1) != 2 {
		t.Fatalf("共享作用域第 1 页异常：total=%d len=%d err=%v", total, len(page1), err)
	}
	if page1[0].ObjectID != "a-tie.png" || page1[1].ObjectID != "b-tie.png" {
		t.Fatalf("同时间戳应按 object_id ASC 排序：got=%s,%s", page1[0].ObjectID, page1[1].ObjectID)
	}
	// a-tie -> b-tie -> c-cap 共 3 节点，即使 c-cap 在第 2 页，第 1 页的 FamilySize 也应为 3。
	if page1[0].FamilySize != 3 || page1[1].FamilySize != 3 {
		t.Fatalf("跨页连通家族大小应为 3：got=%d,%d", page1[0].FamilySize, page1[1].FamilySize)
	}
	if !slices.Equal(page1[1].ParentIDs, []string{"a-tie.png"}) || !slices.Equal(page1[1].ChildIDs, []string{"c-cap.png"}) {
		t.Fatalf("直接父子节点填充错误：parents=%v children=%v", page1[1].ParentIDs, page1[1].ChildIDs)
	}

	// 仅授权 _imagegen 时，c-cap.png（_screencap）不可见，家族大小自动收窄为 2 且不泄露 c-cap.png。
	onlyGen, genTotal, err := st.QueryMediaAssets(ctx, MediaAssetQuery{
		Scopes: []string{MediaScopeImageGen},
	})
	if err != nil || genTotal != 2 || len(onlyGen) != 2 {
		t.Fatalf("仅 _imagegen 查询异常：total=%d len=%d err=%v", genTotal, len(onlyGen), err)
	}
	if onlyGen[1].FamilySize != 2 || len(onlyGen[1].ChildIDs) != 0 {
		t.Fatalf("未授权作用域节点不得计入 FamilySize 或 ChildIDs：size=%d children=%v", onlyGen[1].FamilySize, onlyGen[1].ChildIDs)
	}

	// 第 2 页与超界分页。
	page2, total2, err := st.QueryMediaAssets(ctx, MediaAssetQuery{
		Scopes: []string{MediaScopeImageGen, MediaScopeScreenCap},
		Offset: 2,
		Limit:  2,
	})
	if err != nil || total2 != 3 || len(page2) != 1 || page2[0].ObjectID != "c-cap.png" {
		t.Fatalf("第 2 页异常：total=%d items=%+v err=%v", total2, page2, err)
	}
	beyond, totalBeyond, err := st.QueryMediaAssets(ctx, MediaAssetQuery{
		Scopes: []string{MediaScopeImageGen, MediaScopeScreenCap},
		Offset: 10,
		Limit:  2,
	})
	if err != nil || totalBeyond != 3 || len(beyond) != 0 {
		t.Fatalf("超界分页应返回空切片并保留总数：total=%d len=%d err=%v", totalBeyond, len(beyond), err)
	}

	// kind / source / session_id 过滤。
	filtered, fTotal, err := st.QueryMediaAssets(ctx, MediaAssetQuery{
		Scopes:    []string{MediaScopeImageGen, MediaScopeScreenCap},
		Kind:      "screenshot",
		Source:    "com.plumeai.screenshot",
		SessionID: "sess-2",
	})
	if err != nil || fTotal != 1 || len(filtered) != 1 || filtered[0].ObjectID != "c-cap.png" {
		t.Fatalf("组合过滤失败：total=%d items=%+v err=%v", fTotal, filtered, err)
	}

	// 多词空白分词大小写不敏感检索（跨 title/prompt/model）、LIKE 特殊字符转义与非 ASCII 大小写折叠。
	for _, tc := range []struct {
		name  string
		query string
		want  []string
	}{
		{name: "multi-token across title prompt model", query: "红帽子  HAT  GPT-IMAGE", want: []string{"a-tie.png"}},
		{name: "literal percent and underscore", query: "100%_raw", want: []string{"a-tie.png"}},
		{name: "non-matching percent literal", query: "1000_raw", want: nil},
		{name: "unicode case folding", query: "CAFÉ  FLUX", want: []string{"b-tie.png"}},
	} {
		got, cnt, qerr := st.QueryMediaAssets(ctx, MediaAssetQuery{
			Scopes: []string{MediaScopeImageGen, MediaScopeScreenCap},
			Query:  tc.query,
		})
		if qerr != nil {
			t.Fatalf("[%s] 查询出错：%v", tc.name, qerr)
		}
		var ids []string
		for _, item := range got {
			ids = append(ids, item.ObjectID)
		}
		if cnt != len(tc.want) || !slices.Equal(ids, tc.want) {
			t.Fatalf("[%s] query=%q got=%v (total=%d), want=%v", tc.name, tc.query, ids, cnt, tc.want)
		}
	}

	// 会话白名单仅可见自身与共享作用域，隔离其他私有会话。
	sessItems, sessTotal, err := st.QueryMediaAssets(ctx, MediaAssetQuery{
		Scopes: []string{"sess-a"},
	})
	if err != nil || sessTotal != 1 || len(sessItems) != 1 || sessItems[0].ObjectID != "d-priv-a.png" || sessItems[0].FamilySize != 1 {
		t.Fatalf("私有会话白名单隔离失败：total=%d items=%+v err=%v", sessTotal, sessItems, err)
	}
}

func TestMediaAssetLineageBFSBoundsAndScopeIsolation(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "lineage.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	addNode := func(scope, id string, ts int64, parents ...MediaLineageEdge) {
		t.Helper()
		if err := st.RecordMediaRef(ctx, scope, id, "image/png"); err != nil {
			t.Fatal(err)
		}
		if err := st.UpsertMediaAsset(ctx, MediaAsset{
			ObjectID:  id,
			Scope:     scope,
			Kind:      "generated",
			CreatedAt: ts,
		}, parents); err != nil {
			t.Fatal(err)
		}
	}

	addNode(MediaScopeImageGen, "root.png", 1000)
	addNode(MediaScopeImageGen, "edit1.png", 2000, MediaLineageEdge{ParentID: "root.png", Relation: "edit", CreatedAt: 2000})
	addNode(MediaScopeImageGen, "ann1.png", 3000, MediaLineageEdge{ParentID: "edit1.png", Relation: "annotate", CreatedAt: 3000})
	addNode(MediaScopeImageGen, "edit2.png", 2500, MediaLineageEdge{ParentID: "root.png", Relation: "edit", CreatedAt: 2500})
	addNode("sess-secret", "priv.png", 3500, MediaLineageEdge{ParentID: "edit2.png", Relation: "edit", CreatedAt: 3500})
	addNode(MediaScopeImageGen, "behind-priv.png", 4000, MediaLineageEdge{ParentID: "priv.png", Relation: "edit", CreatedAt: 4000})
	addNode(MediaScopeImageGen, "isolated.png", 5000)

	// 从中间节点出发，仅允许 _imagegen：必须完整连通 4 个共享节点，且绝不泄露或穿越 priv.png。
	assets, edges, err := st.MediaAssetLineage(ctx, "edit1.png", []string{MediaScopeImageGen}, 50)
	if err != nil {
		t.Fatalf("MediaAssetLineage 失败：%v", err)
	}
	var gotIDs []string
	for _, a := range assets {
		gotIDs = append(gotIDs, a.ObjectID)
		if a.FamilySize != 4 {
			t.Fatalf("节点 %s 的 FamilySize 应为 4，got=%d", a.ObjectID, a.FamilySize)
		}
	}
	wantIDs := []string{"root.png", "edit1.png", "edit2.png", "ann1.png"}
	if !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("家族节点列表不符：got=%v want=%v", gotIDs, wantIDs)
	}
	if len(edges) != 3 {
		t.Fatalf("应返回 3 条共享内有向边，got=%+v", edges)
	}

	// 同时放行 _imagegen 与 sess-secret 时，6 个连通节点全部可见。
	fullAssets, fullEdges, err := st.MediaAssetLineage(ctx, "root.png", []string{MediaScopeImageGen, "sess-secret"}, 50)
	if err != nil || len(fullAssets) != 6 || len(fullEdges) != 5 {
		t.Fatalf("完整作用域血缘查询异常：assets=%d edges=%d err=%v", len(fullAssets), len(fullEdges), err)
	}

	// maxNodes 上限生效，且仅返回入选节点集合之间的有向边。
	boundedAssets, boundedEdges, err := st.MediaAssetLineage(ctx, "root.png", []string{MediaScopeImageGen}, 2)
	if err != nil || len(boundedAssets) != 2 || len(boundedEdges) != 1 {
		t.Fatalf("maxNodes=2 截断异常：assets=%+v edges=%+v err=%v", boundedAssets, boundedEdges, err)
	}

	// 越权起点节点返回空结果。
	deniedAssets, deniedEdges, err := st.MediaAssetLineage(ctx, "priv.png", []string{MediaScopeImageGen}, 50)
	if err != nil || len(deniedAssets) != 0 || len(deniedEdges) != 0 {
		t.Fatalf("未授权起点节点应返回空：assets=%+v edges=%+v err=%v", deniedAssets, deniedEdges, err)
	}

	// 孤立节点返回自身 1 个节点、0 条边、FamilySize=1。
	isoAssets, isoEdges, err := st.MediaAssetLineage(ctx, "isolated.png", []string{MediaScopeImageGen}, 50)
	if err != nil || len(isoAssets) != 1 || isoAssets[0].FamilySize != 1 || len(isoEdges) != 0 {
		t.Fatalf("孤立节点血缘异常：assets=%+v edges=%+v err=%v", isoAssets, isoEdges, err)
	}
}

func TestDeleteSharedMediaAssetPreservesSessionRefsAndOtherSharedScopes(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := Open(ctx, filepath.Join(tmp, "delete-shared.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	// 拒绝删除非共享作用域。
	if err := st.DeleteSharedMediaAsset(ctx, "sess-1", "img.png"); !errors.Is(err, ErrMediaScopeForbidden) {
		t.Fatalf("私有会话作用域必须返回 ErrMediaScopeForbidden，got=%v", err)
	}

	// 场景 A：同时归属 _imagegen 与 _screencap，摘除 _imagegen 后仍保留元数据、血缘与 _screencap 引用。
	for _, sc := range []string{MediaScopeImageGen, MediaScopeScreenCap} {
		if err := st.RecordMediaRef(ctx, sc, "dual.png", "image/png"); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.RecordMediaRef(ctx, MediaScopeScreenCap, "dual-parent.png", "image/png"); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertMediaAsset(ctx, MediaAsset{ObjectID: "dual-parent.png", Scope: MediaScopeScreenCap, Kind: "screenshot"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertMediaAsset(ctx, MediaAsset{
		ObjectID: "dual.png", Scope: MediaScopeImageGen, Kind: "generated", Title: "双共享图",
	}, []MediaLineageEdge{{ParentID: "dual-parent.png", Relation: "annotate"}}); err != nil {
		t.Fatal(err)
	}

	if err := st.DeleteSharedMediaAsset(ctx, MediaScopeImageGen, "dual.png"); err != nil {
		t.Fatalf("摘除 _imagegen 失败：%v", err)
	}
	if has, err := st.HasMediaRef(ctx, MediaScopeImageGen, "dual.png"); err != nil || has {
		t.Fatalf("_imagegen 引用应已摘除：has=%v err=%v", has, err)
	}
	capItems, capTotal, err := st.QueryMediaAssets(ctx, MediaAssetQuery{Scopes: []string{MediaScopeScreenCap}, Query: "双共享图"})
	if err != nil || capTotal != 1 || len(capItems) != 1 || capItems[0].Scope != MediaScopeScreenCap || capItems[0].FamilySize != 2 {
		t.Fatalf("仍有其他共享引用时元数据与血缘不得被删：total=%d items=%+v err=%v", capTotal, capItems, err)
	}

	// 场景 B：归属 _imagegen + 会话 s1，摘除 _imagegen 后清除元数据与血缘，但保留 s1 私有引用与物理文件。
	s1, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Append(ctx, s1.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "image", Path: "chat-shared.png", MediaType: "image/png"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.RecordMediaRef(ctx, MediaScopeImageGen, "chat-shared.png", "image/png"); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertMediaAsset(ctx, MediaAsset{
		ObjectID: "chat-shared.png", Scope: MediaScopeImageGen, Kind: "generated", Title: "对话配图",
	}, []MediaLineageEdge{{ParentID: "dual-parent.png", Relation: "edit"}}); err != nil {
		t.Fatal(err)
	}

	mediaDir := llm.MediaRoot(tmp)
	blobsDir := llm.MediaBlobsDir(mediaDir)
	if err := os.MkdirAll(blobsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	blobPath := filepath.Join(blobsDir, "chat-shared.png")
	if err := os.WriteFile(blobPath, []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := st.DeleteSharedMediaAsset(ctx, MediaScopeImageGen, "chat-shared.png"); err != nil {
		t.Fatalf("删除共享画廊资产失败：%v", err)
	}
	if hasSess, err := st.HasMediaRef(ctx, s1.ID, "chat-shared.png"); err != nil || !hasSess {
		t.Fatalf("删除画廊资产不得影响对话会话私有 media_refs：has=%v err=%v", hasSess, err)
	}
	var assetCount, edgeCount int
	if row, ok, err := st.eng.QueryRowRO(ctx, "SELECT COUNT(*) FROM media_assets WHERE object_id = ?", "chat-shared.png"); err != nil || !ok {
		t.Fatalf("查询 media_assets 失败：%v", err)
	} else {
		assetCount = row.Int(0)
	}
	if row, ok, err := st.eng.QueryRowRO(ctx, "SELECT COUNT(*) FROM media_lineage WHERE parent_id = ? OR child_id = ?", "chat-shared.png", "chat-shared.png"); err != nil || !ok {
		t.Fatalf("查询 media_lineage 失败：%v", err)
	} else {
		edgeCount = row.Int(0)
	}
	if assetCount != 0 || edgeCount != 0 {
		t.Fatalf("无共享引用后应清理元数据与血缘：assets=%d edges=%d", assetCount, edgeCount)
	}
	// 会话仍存活时 GC 不得误删物理文件；删除会话后 GC 自动清理物理文件。
	if _, err := st.GarbageCollectMediaWithGrace(ctx, mediaDir, nil, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(blobPath); err != nil {
		t.Fatalf("会话仍引用时物理文件不应被回收：%v", err)
	}
	if err := st.Delete(ctx, s1.ID); err != nil {
		t.Fatal(err)
	}
	if removed, err := st.GarbageCollectMediaWithGrace(ctx, mediaDir, nil, 0); err != nil || removed != 1 {
		t.Fatalf("会话删除后物理文件应被 GC 回收：removed=%d err=%v", removed, err)
	}

	// 场景 C：仅归属私有会话的资产，对 _imagegen 调用 DeleteSharedMediaAsset 不得误删私有元数据。
	s2, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.RecordMediaRef(ctx, s2.ID, "only-private.png", "image/png"); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertMediaAsset(ctx, MediaAsset{ObjectID: "only-private.png", Scope: s2.ID, Kind: "reference"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteSharedMediaAsset(ctx, MediaScopeImageGen, "only-private.png"); err != nil {
		t.Fatalf("幂等删除未命中共享项不应报错：%v", err)
	}
	privItems, privTotal, err := st.QueryMediaAssets(ctx, MediaAssetQuery{Scopes: []string{s2.ID}})
	if err != nil || privTotal != 1 || len(privItems) != 1 {
		t.Fatalf("私有会话元数据不得被误删：total=%d items=%+v err=%v", privTotal, privItems, err)
	}
}

func TestGarbageCollectMediaPrunesOrphanAssetsAndLineage(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := Open(ctx, filepath.Join(tmp, "gc-meta.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	s1, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s2, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// dead.png 仅属于 s1；alive.png 与 alive-child.png 归属 _imagegen；queued.png 在 s2 排队队列中；draft.png 由 keepSet 保护。
	if err := st.RecordMediaRef(ctx, s1.ID, "dead.png", "image/png"); err != nil {
		t.Fatal(err)
	}
	if err := st.RecordMediaRef(ctx, MediaScopeImageGen, "alive.png", "image/png"); err != nil {
		t.Fatal(err)
	}
	if err := st.RecordMediaRef(ctx, MediaScopeImageGen, "alive-child.png", "image/png"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Enqueue(ctx, s2.ID, QueueItem{
		Text:        "queued",
		Attachments: []llm.Content{{Type: "image", Path: "queued.png", MediaType: "image/png"}},
	}); err != nil {
		t.Fatal(err)
	}

	if err := st.UpsertMediaAsset(ctx, MediaAsset{ObjectID: "dead.png", Scope: s1.ID, Kind: "reference"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertMediaAsset(ctx, MediaAsset{ObjectID: "alive.png", Scope: MediaScopeImageGen, Kind: "generated"}, []MediaLineageEdge{
		{ParentID: "dead.png", Relation: "edit"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertMediaAsset(ctx, MediaAsset{ObjectID: "alive-child.png", Scope: MediaScopeImageGen, Kind: "generated"}, []MediaLineageEdge{
		{ParentID: "alive.png", Relation: "edit"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertMediaAsset(ctx, MediaAsset{ObjectID: "queued.png", Scope: s2.ID, Kind: "reference"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertMediaAsset(ctx, MediaAsset{ObjectID: "draft.png", Scope: s2.ID, Kind: "reference"}, nil); err != nil {
		t.Fatal(err)
	}

	// 删除 s1 使 dead.png 成为无引用孤儿，再运行 GC。
	if err := st.Delete(ctx, s1.ID); err != nil {
		t.Fatal(err)
	}
	mediaDir := llm.MediaRoot(tmp)
	if _, err := st.GarbageCollectMediaWithGrace(ctx, mediaDir, map[string]bool{"draft.png": true}, 0); err != nil {
		t.Fatalf("GarbageCollectMediaWithGrace 失败：%v", err)
	}

	countRow := func(sql string, args ...any) int {
		t.Helper()
		row, ok, qerr := st.eng.QueryRowRO(ctx, sql, args...)
		if qerr != nil || !ok {
			t.Fatalf("查询 %q 失败：ok=%v err=%v", sql, ok, qerr)
		}
		return row.Int(0)
	}
	if n := countRow("SELECT COUNT(*) FROM media_assets WHERE object_id = ?", "dead.png"); n != 0 {
		t.Fatalf("孤儿 dead.png 的 media_assets 行应被清理，got=%d", n)
	}
	if n := countRow("SELECT COUNT(*) FROM media_lineage WHERE parent_id = ? OR child_id = ?", "dead.png", "dead.png"); n != 0 {
		t.Fatalf("孤儿 dead.png 关联的 media_lineage 死边应被清理，got=%d", n)
	}
	for _, keepID := range []string{"alive.png", "alive-child.png", "queued.png", "draft.png"} {
		if n := countRow("SELECT COUNT(*) FROM media_assets WHERE object_id = ?", keepID); n != 1 {
			t.Fatalf("受保护资产 %s 不应被清理，got=%d", keepID, n)
		}
	}
	if n := countRow("SELECT COUNT(*) FROM media_lineage WHERE parent_id = ? AND child_id = ?", "alive.png", "alive-child.png"); n != 1 {
		t.Fatalf("存活节点之间的血缘边不应被误删，got=%d", n)
	}
}

func TestMediaAssetDerivesSessionFromMediaRefsSingleSource(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	sFirst, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sSecond, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}

	for _, id := range []string{"shot-sent.png", "shot-standalone.png", "gen-owned.png"} {
		scope := MediaScopeScreenCap
		if id == "gen-owned.png" {
			scope = MediaScopeImageGen
		}
		if err := st.RecordMediaRef(ctx, scope, id, "image/png"); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.UpsertMediaAsset(ctx, MediaAsset{
		ObjectID: "shot-sent.png", Scope: MediaScopeScreenCap, Kind: "screenshot",
	}, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertMediaAsset(ctx, MediaAsset{
		ObjectID: "shot-standalone.png", Scope: MediaScopeScreenCap, Kind: "screenshot",
	}, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertMediaAsset(ctx, MediaAsset{
		ObjectID: "gen-owned.png", Scope: MediaScopeImageGen, Kind: "generated", SessionID: sFirst.ID,
	}, nil); err != nil {
		t.Fatal(err)
	}

	// 1. 截屏随真实会话消息落库后，media_assets 无需任何回填写操作，直接从 media_refs + sessions 解析归属会话。
	if err := st.Append(ctx, sFirst.ID, llm.Message{
		Role: llm.RoleUser,
		Content: []llm.Content{
			{Type: "image", Path: "shot-sent.png", MediaType: "image/png"},
			{Type: "text", Text: "看看这张截屏"},
		},
	}); err != nil {
		t.Fatalf("Append message with screenshot failed: %v", err)
	}
	// 已有显式来源会话的生图被发入第二个会话时，仍优先保留其显式来源会话 sFirst。
	if err := st.Append(ctx, sSecond.ID, llm.Message{
		Role: llm.RoleUser,
		Content: []llm.Content{
			{Type: "image", Path: "gen-owned.png", MediaType: "image/png"},
		},
	}); err != nil {
		t.Fatalf("Append message with generated image failed: %v", err)
	}

	items, _, err := st.QueryMediaAssets(ctx, MediaAssetQuery{
		Scopes: []string{MediaScopeScreenCap, MediaScopeImageGen},
		Limit:  20,
	})
	if err != nil {
		t.Fatalf("QueryMediaAssets 失败：%v", err)
	}
	got := make(map[string]string, len(items))
	for _, it := range items {
		got[it.ObjectID] = it.SessionID
	}
	if got["shot-sent.png"] != sFirst.ID {
		t.Fatalf("已发入会话的截屏应从 media_refs 解析出 session_id=%q，实际=%q", sFirst.ID, got["shot-sent.png"])
	}
	if got["shot-standalone.png"] != "" {
		t.Fatalf("未发入任何会话的独立截屏 session_id 应为空，实际=%q", got["shot-standalone.png"])
	}
	if got["gen-owned.png"] != sFirst.ID {
		t.Fatalf("已有显式 session_id 不应被第二会话覆盖，期望=%q 实际=%q", sFirst.ID, got["gen-owned.png"])
	}

	// 2. 按 SessionID 过滤查询与 MediaAssetLineage 也应命中从 media_refs 派生的会话。
	filtered, total, err := st.QueryMediaAssets(ctx, MediaAssetQuery{
		Scopes:    []string{MediaScopeScreenCap, MediaScopeImageGen},
		SessionID: sFirst.ID,
		Limit:     20,
	})
	if err != nil || total != 2 || len(filtered) != 2 {
		t.Fatalf("按来源会话过滤应包含截屏与生图两项：total=%d items=%+v err=%v", total, filtered, err)
	}
	linAssets, _, err := st.MediaAssetLineage(ctx, "shot-sent.png", []string{MediaScopeScreenCap}, 10)
	if err != nil || len(linAssets) != 1 || linAssets[0].SessionID != sFirst.ID {
		t.Fatalf("MediaAssetLineage 应解析出 session_id=%q，实际=%+v err=%v", sFirst.ID, linAssets, err)
	}

	// 3. 删除来源会话后，截屏自动不再指向已删会话。
	if err := st.Delete(ctx, sFirst.ID); err != nil {
		t.Fatalf("Delete sFirst failed: %v", err)
	}
	afterDel, _, err := st.MediaAssetLineage(ctx, "shot-sent.png", []string{MediaScopeScreenCap}, 10)
	if err != nil || len(afterDel) != 1 || afterDel[0].SessionID != "" {
		t.Fatalf("删除会话后截屏不应再指向失效会话，实际=%+v err=%v", afterDel, err)
	}
}
