// t5_gallery_lineage_contract_test.go 覆盖需求 #011 T5 的旧 ParentImageID 持久化索引解码、谱系连通、追加保存与重开往返。
package image

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestT5LegacyParentImageIDIndexRoundTripAndMixedLineage(t *testing.T) {
	dataDir := t.TempDir()
	idxDir := filepath.Join(dataDir, "image-gallery")
	if err := os.MkdirAll(idxDir, 0o700); err != nil {
		t.Fatal(err)
	}

	// 1. 构造旧格式 index.json：省略 kind（应按 drawn 兼容）且仅用 parentImageId 描述衍生关系，无 sourceMedia。
	legacyJSON := `{
  "version": 1,
  "records": [
    {
      "id": "img-root",
      "sessionId": "s1",
      "prompt": "a red fox",
      "model": "gpt-image-1",
      "mediaPath": "root-fox.png",
      "mediaType": "image/png",
      "createdAt": "2026-01-01T10:00:00Z"
    },
    {
      "id": "img-legacy-edit",
      "sessionId": "s1",
      "prompt": "a red fox in snow",
      "model": "gpt-image-1",
      "mediaPath": "snow-fox.png",
      "mediaType": "image/png",
      "parentImageId": "img-root",
      "createdAt": "2026-01-01T10:05:00Z"
    }
  ]
}`
	if err := os.WriteFile(filepath.Join(idxDir, "index.json"), []byte(legacyJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	st, err := NewStore(dataDir)
	if err != nil {
		t.Fatalf("加载旧格式画廊索引失败：%v", err)
	}

	// 2. 验证旧 ParentImageID 谱系与 IndexRecords 家族规模。
	anc, kids := st.Lineage("img-legacy-edit")
	if len(anc) != 1 || anc[0].ID != "img-root" || len(kids) != 0 {
		t.Fatalf("旧记录 Lineage 解析异常：anc=%+v kids=%+v", anc, kids)
	}
	idx := IndexRecords(st.ListTopLevelRecords())
	if !slices.Equal(idx.Nodes["snow-fox.png"].Parents, []string{"root-fox.png"}) {
		t.Fatalf("IndexRecords 未将旧 ParentImageID 映射为父媒体路径：got=%v", idx.Nodes["snow-fox.png"].Parents)
	}
	if idx.FamilySizes["root-fox.png"] != 2 || idx.FamilySizes["snow-fox.png"] != 2 {
		t.Fatalf("旧谱系家族连通规模异常：%+v", idx.FamilySizes)
	}

	// 3. 在旧索引上追加新格式衍生记录（同时含 SourceMedia 与 ParentImageID），保存并重开往返。
	if err := st.Add(Record{
		ID:            "img-modern-edit",
		Kind:          RecordKindDrawn,
		SessionID:     "s1",
		Prompt:        "a red fox in snow with lantern",
		Model:         "gpt-image-1",
		MediaPath:     "lantern-fox.png",
		MediaType:     "image/png",
		ParentImageID: "img-legacy-edit",
		SourceMedia:   []string{"snow-fox.png"},
		CreatedAt:     time.Date(2026, 1, 1, 10, 10, 0, 0, time.UTC),
	}); err != nil {
		t.Fatalf("追加新格式衍生记录失败：%v", err)
	}

	reopened, err := NewStore(dataDir)
	if err != nil {
		t.Fatalf("重开保存后的画廊索引失败：%v", err)
	}
	anc2, _ := reopened.Lineage("img-modern-edit")
	if len(anc2) != 2 || anc2[0].ID != "img-root" || anc2[1].ID != "img-legacy-edit" {
		t.Fatalf("重开后三代谱系链路断裂：anc=%+v", anc2)
	}
	idx2 := IndexRecords(reopened.ListTopLevelRecords())
	if !slices.Equal(idx2.Nodes["lantern-fox.png"].Parents, []string{"snow-fox.png"}) {
		t.Fatalf("同时带 SourceMedia 与 ParentImageID 时应自动去重为单一父媒体：got=%v", idx2.Nodes["lantern-fox.png"].Parents)
	}
	if idx2.FamilySizes["root-fox.png"] != 3 || idx2.FamilySizes["lantern-fox.png"] != 3 {
		t.Fatalf("重开后三代家族连通规模异常：%+v", idx2.FamilySizes)
	}
}
