// media_assets_test.go 验证通用媒体资产与血缘强类型 DTO（v2.11）、media.rw/list_meta DTO、
// manifest-v2.schema.json 清旧同步，以及分页、路径穿越、危险链接、Extra JSON 对象与血缘防自环等安全边界。
package pluginapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/internal/strictjson"
)

func TestMediaAssetConstantsAndManifestSchemaCleanup(t *testing.T) {
	if MediaAssetActionUpsert != "upsert_asset" ||
		MediaAssetActionQuery != "query_assets" ||
		MediaAssetActionLineage != "lineage" ||
		MediaAssetActionDelete != "delete_asset" ||
		FilesExportActionReveal != "reveal" {
		t.Fatal("unexpected v2.11 media/files action constants")
	}
	if MaxMediaAssetExtraBytes != 16*1024 || MaxMediaAssetParents != 16 || MaxAttachMediaRefs != 16 {
		t.Fatalf("unexpected media asset bounds: extra=%d parents=%d attach=%d",
			MaxMediaAssetExtraBytes, MaxMediaAssetParents, MaxAttachMediaRefs)
	}

	m := baseManifestForSlotTest([]UISlotDecl{
		{
			Kind:         UISlotPage,
			ID:           "diff-bench",
			Title:        "Diff Workspace",
			Presentation: PresentationHTML,
			Entry:        "ui/diff.html",
		},
		{
			Kind:         UISlotPage,
			ID:           "gallery",
			Title:        "Gallery",
			Presentation: PresentationTSX,
			Entry:        "ui/GalleryPage.tsx",
		},
	})
	m.API = V2_12Range
	m.UIAssets = []AssetDigest{
		{Path: "ui/diff.html", SHA256: strings.Repeat("b", 64)},
		{Path: "ui/GalleryPage.tsx", SHA256: strings.Repeat("c", 64)},
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	parsed, err := ParseManifest(raw)
	if err != nil {
		t.Fatalf("ParseManifest v2.11 with html/tsx slots failed: %v", err)
	}
	if len(parsed.UISlots) != 2 ||
		parsed.UISlots[0].Entry != "ui/diff.html" ||
		parsed.UISlots[1].Entry != "ui/GalleryPage.tsx" {
		t.Fatalf("unexpected parsed slots: %+v", parsed.UISlots)
	}

	// 反例：外置包声明废弃 host_native / nativeView 必须被 ParseManifest 拒载。
	for _, bad := range []string{
		`{"manifestVersion":2,"id":"com.acme.diff","version":"1.0.0","displayName":"Diff","api":{"major":2,"minMinor":0,"maxMinor":11},"runtime":"native-bin","artifacts":{"darwin-arm64":{"path":"bin/darwin-arm64/plugin","sha256":"` + strings.Repeat("a", 64) + `"}},"uiSlots":[{"kind":"page","id":"diff-bench","presentation":"host_native","nativeView":"diff_workspace"}]}`,
		`{"manifestVersion":2,"id":"com.acme.gallery","version":"1.0.0","displayName":"Gallery","api":{"major":2,"minMinor":0,"maxMinor":11},"runtime":"native-bin","artifacts":{"darwin-arm64":{"path":"bin/darwin-arm64/plugin","sha256":"` + strings.Repeat("a", 64) + `"}},"uiSlots":[{"kind":"panel","id":"media-lib","presentation":"host_native","nativeView":"media_gallery"}]}`,
	} {
		if _, err := ParseManifest([]byte(bad)); err == nil {
			t.Fatalf("expected retired nativeView manifest rejected: %s", bad)
		}
	}

	// 验证 manifest-v2.schema.json 为严格 JSON 且已彻底移除废弃 nativeView 枚举值。
	schemaBytes, err := os.ReadFile("manifest-v2.schema.json")
	if err != nil {
		t.Fatalf("read manifest-v2.schema.json: %v", err)
	}
	if _, err := strictjson.Parse(schemaBytes, 24); err != nil {
		t.Fatalf("manifest-v2.schema.json invalid strict JSON: %v", err)
	}
	schemaText := string(schemaBytes)
	for _, tok := range []string{`"host_native"`, `"nativeView"`, `"diff_workspace"`, `"media_gallery"`} {
		if strings.Contains(schemaText, tok) {
			t.Fatalf("manifest-v2.schema.json must not contain retired %s", tok)
		}
	}
}

func TestMediaAndViewSafetyHelpers(t *testing.T) {
	if !IsSafeMediaRef("media://sess-1/shot.png") || !IsSafeMediaRef("media://_screencap/2026/img.webp") {
		t.Fatal("expected valid media:// refs accepted")
	}
	for _, bad := range []string{
		"",
		"http://example.com/a.png",
		"media://",
		"media:///abs.png",
		"media://../escape.png",
		"media://sess/../other.png",
		"media://sess\\a.png",
		"media://sess/a:b.png",
		"media://sess/a\x00.png",
	} {
		if IsSafeMediaRef(bad) {
			t.Fatalf("expected unsafe mediaRef %q rejected", bad)
		}
	}

	if !IsSafeViewFilePath("pkg/pluginapi/media_assets.go") || !IsSafeViewFilePath("README.md") {
		t.Fatal("expected valid relative file paths accepted")
	}
	for _, bad := range []string{
		"",
		"/etc/passwd",
		"a/",
		"../secret.go",
		"a/../b.go",
		"./a.go",
		"a//b.go",
		`a\b.go`,
		"C:file.go",
		"bad\npath.go",
		strings.Repeat("a", MaxViewPathBytes+1),
	} {
		if IsSafeViewFilePath(bad) {
			t.Fatalf("expected unsafe view file path %q rejected", bad)
		}
	}

	if !IsSafeHTTPURL("https://example.com/org/repo/pull/42?tab=files#diff-1") ||
		!IsSafeHTTPURL("http://localhost:8080/review/1") {
		t.Fatal("expected valid http(s) URLs accepted")
	}
	for _, bad := range []string{
		"",
		"javascript:alert(1)",
		"file:///etc/passwd",
		"data:text/html,hi",
		"https:///no-host",
		"https://user:pass@example.com/a",
		"https://@example.com/a",
		"https://example.com/a b",
		"https://example.com/\n",
		"https://example.com/" + strings.Repeat("a", MaxViewURLLen),
	} {
		if IsSafeHTTPURL(bad) {
			t.Fatalf("expected unsafe URL %q rejected", bad)
		}
	}

	if err := ValidateViewPage(0, 0); err != nil {
		t.Fatalf("expected default page valid: %v", err)
	}
	if err := ValidateViewPage(20, MaxViewListLimit); err != nil {
		t.Fatalf("expected boundary page valid: %v", err)
	}
	for _, tc := range []struct{ off, lim int }{{-1, 10}, {0, -1}, {0, MaxViewListLimit + 1}} {
		if err := ValidateViewPage(tc.off, tc.lim); err == nil {
			t.Fatalf("expected page (%d,%d) rejected", tc.off, tc.lim)
		}
	}
}

func TestMediaAssetsAndMetaDTORoundtripAndBounds(t *testing.T) {
	extra := json.RawMessage(`{"seed":42,"steps":28,"workflow":"studio"}`)
	upsertReq := MediaAssetUpsertRequest{
		MediaRef:    "media://_imagegen/gen-2.png",
		Kind:        "generated",
		Source:      "plume.image",
		Title:       "Studio Concept v2",
		Prompt:      "Minimalist feather icon\non clean backdrop",
		Model:       "imagen-3",
		AspectRatio: "1:1",
		SessionID:   "sess-1",
		CallID:      "call-9",
		BatchIndex:  1,
		Width:       1024,
		Height:      1024,
		Extra:       extra,
		Parents: []MediaAssetParent{
			{MediaRef: "media://_imagegen/gen-1.png", Relation: "edit"},
		},
	}

	assetItem := MediaAssetItem{
		ObjectID:      "gen-2.png",
		MediaRef:      "media://_imagegen/gen-2.png",
		ThumbRef:      "media://_imagegen/gen-2-thumb.webp",
		Scope:         "_imagegen",
		Kind:          "generated",
		Source:        "plume.image",
		MIME:          "image/png",
		Title:         "Studio Concept v2",
		Prompt:        "Minimalist feather icon\non clean backdrop",
		Model:         "imagen-3",
		AspectRatio:   "1:1",
		SessionID:     "sess-1",
		SessionTitle:  "Brand Assets",
		CallID:        "call-9",
		Width:         1024,
		Height:        1024,
		Size:          65536,
		BatchIndex:    1,
		FamilySize:    3,
		Extra:         extra,
		CreatedAtUnix: 1700000500,
		UpdatedAtUnix: 1700000600,
		ParentIDs:     []string{"gen-1.png"},
		ChildIDs:      []string{"gen-3.png"},
	}

	queryReq := MediaAssetQueryRequest{
		Scopes:    []string{"_imagegen", "_screencap"},
		Kind:      "generated",
		Source:    "plume.image",
		SessionID: "sess-1",
		Query:     "feather",
		Offset:    0,
		Limit:     40,
	}
	queryResp := MediaAssetQueryResponse{
		Items:   []MediaAssetItem{assetItem},
		Total:   1,
		Offset:  0,
		Limit:   40,
		HasMore: false,
	}

	lineageReq := MediaAssetLineageRequest{MediaRef: "media://_imagegen/gen-2.png"}
	lineageResp := MediaAssetLineageResponse{
		Root:  assetItem,
		Items: []MediaAssetItem{assetItem},
		Edges: []MediaLineageEdge{{
			ParentID:      "gen-1.png",
			ChildID:       "gen-2.png",
			Relation:      "edit",
			CreatedAtUnix: 1700000500,
		}},
	}
	deleteReq := MediaAssetDeleteRequest{MediaRef: "media://_imagegen/gen-2.png"}

	metaReq := MediaListMetaRequest{SessionID: "sess-1", Offset: 0, Limit: 50}
	metaResp := MediaListMetaResponse{
		SessionID: "sess-1",
		Items: []MediaMetaItem{{
			MediaRef:      "media://sess-1/gen-1.png",
			ThumbRef:      "media://sess-1/gen-1-thumb.webp",
			SessionID:     "sess-1",
			MIME:          "image/png",
			Size:          65536,
			Width:         1024,
			Height:        1024,
			UpdatedAtUnix: 1700000600,
		}},
		Total:   1,
		Offset:  0,
		Limit:   50,
		HasMore: false,
	}

	assertDTOValidRoundtrip(
		t,
		"MediaAssetUpsertRequest",
		upsertReq,
		&MediaAssetUpsertRequest{},
		"mediaRef", "kind", "source", "title", "prompt", "model", "aspectRatio",
		"sessionId", "callId", "batchIndex", "width", "height", "extra", "parents", "relation",
	)
	assertDTOValidRoundtrip(
		t,
		"MediaAssetQueryRequest",
		queryReq,
		&MediaAssetQueryRequest{},
		"scopes", "kind", "source", "sessionId", "query", "limit",
	)
	assertDTOValidRoundtrip(
		t,
		"MediaAssetQueryResponse",
		queryResp,
		&MediaAssetQueryResponse{},
		"objectId", "mediaRef", "thumbRef", "scope", "source", "callId", "size",
		"familySize", "extra", "createdAtUnix", "updatedAtUnix", "parentIds", "childIds", "total", "hasMore",
	)
	assertDTOValidRoundtrip(t, "MediaAssetLineageRequest", lineageReq, &MediaAssetLineageRequest{}, "mediaRef")
	assertDTOValidRoundtrip(
		t,
		"MediaAssetLineageResponse",
		lineageResp,
		&MediaAssetLineageResponse{},
		"root", "items", "edges", "parentId", "childId", "relation", "createdAtUnix",
	)
	assertDTOValidRoundtrip(t, "MediaAssetDeleteRequest", deleteReq, &MediaAssetDeleteRequest{}, "mediaRef")
	assertDTOValidRoundtrip(t, "MediaListMetaRequest", metaReq, &MediaListMetaRequest{}, "sessionId", "limit")
	assertDTOValidRoundtrip(
		t,
		"MediaListMetaResponse",
		metaResp,
		&MediaListMetaResponse{},
		"mediaRef", "thumbRef", "size", "width", "height", "updatedAtUnix", "hasMore",
	)

	// 边界值放行：恰 16 个 parents 与恰 16 KiB 的紧凑 Extra JSON 对象必须合法。
	maxParents := make([]MediaAssetParent, MaxMediaAssetParents)
	for i := range maxParents {
		maxParents[i] = MediaAssetParent{MediaRef: fmt.Sprintf("media://_imagegen/p-%d.png", i), Relation: "edit"}
	}
	exactExtraVal := strings.Repeat("x", MaxMediaAssetExtraBytes-len(`{"k":""}`))
	boundaryUpsert := MediaAssetUpsertRequest{
		MediaRef: "media://_imagegen/exact.png",
		Extra:    json.RawMessage(`{"k":"` + exactExtraVal + `"}`),
		Parents:  maxParents,
	}
	if err := boundaryUpsert.Validate(); err != nil {
		t.Fatalf("expected boundary upsert (16 parents + 16 KiB extra) valid, got %v", err)
	}

	overflowParents := append(append([]MediaAssetParent(nil), maxParents...), MediaAssetParent{MediaRef: "media://_imagegen/p-over.png"})
	oversizedExtra := json.RawMessage(`{"k":"` + exactExtraVal + `x"}`)

	badCases := []struct {
		name string
		val  viewValidatable
	}{
		{"upsert empty mediaRef", MediaAssetUpsertRequest{}},
		{"upsert unsafe mediaRef", MediaAssetUpsertRequest{MediaRef: "media://../escape.png"}},
		{"upsert non-media ref", MediaAssetUpsertRequest{MediaRef: "https://example.com/a.png"}},
		{"upsert extra null", MediaAssetUpsertRequest{MediaRef: "media://_imagegen/a.png", Extra: json.RawMessage(`null`)}},
		{"upsert extra array", MediaAssetUpsertRequest{MediaRef: "media://_imagegen/a.png", Extra: json.RawMessage(`[1,2]`)}},
		{"upsert extra string", MediaAssetUpsertRequest{MediaRef: "media://_imagegen/a.png", Extra: json.RawMessage(`"bad"`)}},
		{"upsert extra duplicate key", MediaAssetUpsertRequest{MediaRef: "media://_imagegen/a.png", Extra: json.RawMessage(`{"a":1,"a":2}`)}},
		{"upsert extra overflow 16KiB", MediaAssetUpsertRequest{MediaRef: "media://_imagegen/a.png", Extra: oversizedExtra}},
		{"upsert parents overflow", MediaAssetUpsertRequest{MediaRef: "media://_imagegen/a.png", Parents: overflowParents}},
		{"upsert parent unsafe ref", MediaAssetUpsertRequest{MediaRef: "media://_imagegen/a.png", Parents: []MediaAssetParent{{MediaRef: "file:///a.png"}}}},
		{"upsert parent self-loop", MediaAssetUpsertRequest{MediaRef: "media://_imagegen/a.png", Parents: []MediaAssetParent{{MediaRef: "media://_imagegen/a.png"}}}},
		{"upsert negative width", MediaAssetUpsertRequest{MediaRef: "media://_imagegen/a.png", Width: -1}},
		{"upsert negative batchIndex", MediaAssetUpsertRequest{MediaRef: "media://_imagegen/a.png", BatchIndex: -1}},
		{"item missing objectId", MediaAssetItem{MediaRef: "media://_imagegen/a.png"}},
		{"item unsafe mediaRef", MediaAssetItem{ObjectID: "a.png", MediaRef: "media://../a.png"}},
		{"item unsafe thumbRef", MediaAssetItem{ObjectID: "a.png", MediaRef: "media://_imagegen/a.png", ThumbRef: "http://example.com/t.png"}},
		{"item unsafe scope", MediaAssetItem{ObjectID: "a.png", MediaRef: "media://_imagegen/a.png", Scope: "../bad"}},
		{"item negative familySize", MediaAssetItem{ObjectID: "a.png", MediaRef: "media://_imagegen/a.png", FamilySize: -1}},
		{"item negative size", MediaAssetItem{ObjectID: "a.png", MediaRef: "media://_imagegen/a.png", Size: -1}},
		{"item extra non-object", MediaAssetItem{ObjectID: "a.png", MediaRef: "media://_imagegen/a.png", Extra: json.RawMessage(`42`)}},
		{"item extra overflow", MediaAssetItem{ObjectID: "a.png", MediaRef: "media://_imagegen/a.png", Extra: oversizedExtra}},
		{"item parentId self-loop", MediaAssetItem{ObjectID: "a.png", MediaRef: "media://_imagegen/a.png", ParentIDs: []string{"a.png"}}},
		{"item childId self-loop", MediaAssetItem{ObjectID: "a.png", MediaRef: "media://_imagegen/a.png", ChildIDs: []string{"a.png"}}},
		{"query negative offset", MediaAssetQueryRequest{Offset: -1}},
		{"query limit overflow", MediaAssetQueryRequest{Limit: MaxViewListLimit + 1}},
		{"query unsafe scope", MediaAssetQueryRequest{Scopes: []string{"../escape"}}},
		{"query scopes overflow", MediaAssetQueryRequest{Scopes: makeScopesForTest(MaxMediaAssetScopes + 1)}},
		{"lineage empty mediaRef", MediaAssetLineageRequest{}},
		{"lineage unsafe mediaRef", MediaAssetLineageRequest{MediaRef: "media://a/../b.png"}},
		{"lineage edge self-loop", MediaLineageEdge{ParentID: "a.png", ChildID: "a.png", Relation: "edit"}},
		{"lineage edge empty parent", MediaLineageEdge{ParentID: "", ChildID: "b.png"}},
		{"lineage edge negative ts", MediaLineageEdge{ParentID: "a.png", ChildID: "b.png", CreatedAtUnix: -5}},
		{"lineage response invalid root", MediaAssetLineageResponse{Root: MediaAssetItem{ObjectID: "a.png"}}},
		{"delete empty mediaRef", MediaAssetDeleteRequest{}},
		{"delete unsafe mediaRef", MediaAssetDeleteRequest{MediaRef: "https://example.com/a.png"}},
		{"media meta negative size", MediaMetaItem{MediaRef: "media://s/a.png", Size: -1}},
		{"media meta unsafe ref", MediaMetaItem{MediaRef: "media://../a.png"}},
		{"media list meta negative offset", MediaListMetaRequest{Offset: -2}},
		{"media list meta limit overflow", MediaListMetaRequest{Limit: MaxViewListLimit + 1}},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.val.Validate()
			var perr *Error
			if !errors.As(err, &perr) || perr.Code != CodeInvalidArgument {
				t.Fatalf("expected CodeInvalidArgument for %s, got %v", tc.name, err)
			}
		})
	}
}

func assertDTOValidRoundtrip[T viewValidatable](t *testing.T, name string, in T, dst *T, wantKeys ...string) {
	t.Helper()
	if err := in.Validate(); err != nil {
		t.Fatalf("%s Validate failed: %v", name, err)
	}
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("%s Marshal failed: %v", name, err)
	}
	for _, key := range wantKeys {
		if !strings.Contains(string(raw), `"`+key+`"`) {
			t.Fatalf("%s JSON missing key %q: %s", name, key, string(raw))
		}
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		t.Fatalf("%s Unmarshal failed: %v", name, err)
	}
	if err := (*dst).Validate(); err != nil {
		t.Fatalf("%s roundtrip Validate failed: %v", name, err)
	}
}

func makeScopesForTest(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("scope-%d", i)
	}
	return out
}
