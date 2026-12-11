package catalog

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestBundledCatalogGzipMatchesSourceJSON(t *testing.T) {
	if len(bundledCatalogGzip) == 0 {
		t.Fatal("bundledCatalogGzip 不应为空")
	}
	decompressed, err := decodeBundledCatalog(bundledCatalogGzip)
	if err != nil {
		t.Fatalf("解压 bundledCatalogGzip 失败: %v", err)
	}
	srcJSON, err := os.ReadFile(filepath.Join("catalogdata", "model-catalog.json"))
	if err != nil {
		t.Fatalf("读取 catalogdata/model-catalog.json 失败: %v", err)
	}
	if !bytes.Equal(decompressed, srcJSON) {
		t.Fatal("model-catalog.json.gz 解压内容与 model-catalog.json 不一致，请运行 make optimize-assets 同步")
	}
	if len(bundledCatalogGzip) >= len(srcJSON)/4 {
		t.Fatalf("model-catalog.json.gz 压缩率异常: gz=%d raw=%d", len(bundledCatalogGzip), len(srcJSON))
	}
	doc, err := ParseCatalog(decompressed)
	if err != nil || doc.ModelCount() == 0 {
		t.Fatalf("ParseCatalog 解压校验失败: err=%v count=%d", err, doc.ModelCount())
	}
}
