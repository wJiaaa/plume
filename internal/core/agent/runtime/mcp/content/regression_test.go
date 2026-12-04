package content_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"math"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"plume/internal/core/agent/runtime/mcp/content"
	"plume/internal/core/workspace/scratch"
)

// TestInvalidAndOversizedImageBase64Guard 回归测试 P1 #13a：
// 1. 非法 Base64 图片必须被丢弃，绝不塞进 Images 或 ShownImages；
// 2. 超 5MB 图片在解码前即按 estimateB64Bytes 拦下；
// 3. 中图落盘 mcp-images 后 ShownImages 清空重复 Base64 避免内存/序列化膨胀。
func TestInvalidAndOversizedImageBase64Guard(t *testing.T) {
	sc := scratch.NewManager(t.TempDir())
	deps := content.ResultDeps{
		SessionID: "sess-img-guard",
		Scratch:   sc,
	}

	// 非法 Base64（短串与超过 200KiB 的串）均不得进入 Images/ShownImages。
	badShort := "!!!not-valid-base64!!!"
	badMedium := strings.Repeat("!", 320*1024)
	// 超 5MB 的非合法字符串也应在解码前就被上限拦截。
	oversized := strings.Repeat("A", 7_500_000)
	// 合法中图（300KiB）。
	mediumOK := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x42}, 300*1024))

	res := content.ProcessToolResult(content.ResultInput{
		Content: []map[string]any{
			{"type": "image", "mimeType": "image/png", "data": badShort},
			{"type": "image", "mimeType": "image/png", "data": badMedium},
			{"type": "image", "mimeType": "image/png", "data": oversized},
			{"type": "image", "mimeType": "image/jpeg", "data": mediumOK},
		},
	}, deps)

	if len(res.Images) != 0 {
		t.Fatalf("invalid base64 must NOT enter Images, got %d", len(res.Images))
	}
	if len(res.ShownImages) != 1 {
		t.Fatalf("expected only 1 valid medium image in ShownImages, got %d", len(res.ShownImages))
	}
	if res.ShownImages[0].Path == "" {
		t.Fatalf("expected valid medium image to be saved to disk")
	}
	if res.ShownImages[0].Data != "" {
		t.Fatalf("saved ShownImage should drop redundant base64 Data once persisted, got len=%d", len(res.ShownImages[0].Data))
	}
	if !strings.Contains(res.Output, "over the 5 MB limit") {
		t.Fatalf("expected oversized image omission note, got %q", res.Output)
	}
}

// TestChineseLongDocumentNameRuneByteConsistency 回归测试 P1 #13b：
// 100 个中文字符（100 rune，300 byte > 240 byte）的文档经 Save 落盘后，
// IsValidDocumentList 必须按 rune 校验通过，与 resolveDocumentName 截断单位一致。
func TestChineseLongDocumentNameRuneByteConsistency(t *testing.T) {
	ds := content.NewDocumentStore(filepath.Join(t.TempDir(), "docs"))
	zhName := strings.Repeat("财报", 55) + ".xlsx" // 115 runes, >330 UTF-8 bytes
	b64 := base64.StdEncoding.EncodeToString([]byte("xlsx-bytes"))

	ref, err := ds.Save("sess-zh", "resource://reports/"+zhName, "", b64)
	if err != nil || ref == nil {
		t.Fatalf("Save Chinese filename failed: ref=%+v err=%v", ref, err)
	}
	if !content.IsValidDocumentList([]content.DocumentRef{*ref}) {
		t.Fatalf("IsValidDocumentList rejected valid Chinese doc ref (len=%d bytes, name=%q)", len(ref.Name), ref.Name)
	}

	// 验证 SaveBytes 原子写入并发读写零半截文件与内容寻址去重。
	payload := bytes.Repeat([]byte("EXCEL-BINARY-CHUNK-"), 4096)
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, serr := ds.SaveBytes("sess-atomic", payload, "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", "report.xlsx")
			if serr != nil || r == nil {
				errs <- serr
				return
			}
			got, rerr := ds.Read(context.Background(), "sess-atomic", r.ID)
			if rerr != nil {
				errs <- rerr
				return
			}
			if !bytes.Equal(got, payload) {
				errs <- context.DeadlineExceeded
			}
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		if e != nil {
			t.Fatalf("concurrent SaveBytes/Read failed: %v", e)
		}
	}
}

// TestFormIntegerOverflowRejected 回归测试 P1 #13c：
// 大浮点（1e20、-1e20、float64(math.MaxInt64)=2^63）转 int64 会静默溢出，必须被 ValidateFormValues 拒绝。
func TestFormIntegerOverflowRejected(t *testing.T) {
	fields, err := content.ParseFormSchema(map[string]any{
		"type":     "object",
		"required": []any{"count"},
		"properties": map[string]any{
			"count": map[string]any{"type": "integer"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	overflows := []float64{
		1e20,
		-1e20,
		float64(math.MaxInt64), // 舍入为 +2^63 (0x1p63)，强转 int64 溢出为 MinInt64
		math.MaxFloat64,
		-math.MaxFloat64,
	}
	for _, val := range overflows {
		if out, probs := content.ValidateFormValues(fields, map[string]any{"count": val}); len(probs) == 0 {
			t.Fatalf("expected overflow float %g to be rejected, but got %+v", val, out)
		}
	}

	// 合法边界值（含 int64(math.MaxInt64) 与 float64(-0x1p63)）应正常通过。
	if out, probs := content.ValidateFormValues(fields, map[string]any{"count": int64(math.MaxInt64)}); len(probs) != 0 || out["count"] != int64(math.MaxInt64) {
		t.Fatalf("exact int64 MaxInt64 should pass, got out=%+v probs=%+v", out, probs)
	}
	if out, probs := content.ValidateFormValues(fields, map[string]any{"count": float64(-0x1p63)}); len(probs) != 0 || out["count"] != int64(math.MinInt64) {
		t.Fatalf("float64 MinInt64 (-2^63) should pass, got out=%+v probs=%+v", out, probs)
	}
}

// TestFormMinMaxLengthOverflowRejected 回归测试 P2-4：
// string 字段的 minLength / maxLength 为超大浮点（如 1e20、float64(math.MaxInt64)）或非整数时，
// intProp 必须拒绝（返回 nil），绝不能溢出翻转为负数导致合法字符串校验失败。
func TestFormMinMaxLengthOverflowRejected(t *testing.T) {
	badValues := []any{
		1e20,
		-1e20,
		float64(math.MaxInt64),
		math.MaxFloat64,
		-math.MaxFloat64,
		math.NaN(),
		math.Inf(1),
		3.5,
		-1.0,
	}
	for _, bad := range badValues {
		fields, err := content.ParseFormSchema(map[string]any{
			"type":     "object",
			"required": []any{"name"},
			"properties": map[string]any{
				"name": map[string]any{
					"type":      "string",
					"minLength": bad,
					"maxLength": bad,
				},
			},
		})
		if err != nil {
			t.Fatalf("ParseFormSchema unexpected error for %v: %v", bad, err)
		}
		if len(fields) != 1 || fields[0].MinLength != nil || fields[0].MaxLength != nil {
			t.Fatalf("expected overflowing/invalid length %v to be ignored (nil), got min=%v max=%v", bad, fields[0].MinLength, fields[0].MaxLength)
		}
		if out, probs := content.ValidateFormValues(fields, map[string]any{"name": "hello"}); len(probs) != 0 || out["name"] != "hello" {
			t.Fatalf("valid string must not fail due to overflowed length bound %v: probs=%+v", bad, probs)
		}
	}

	// 合法非负整数边界仍应正常生效。
	fields, err := content.ParseFormSchema(map[string]any{
		"type":     "object",
		"required": []any{"name"},
		"properties": map[string]any{
			"name": map[string]any{"type": "string", "minLength": float64(2), "maxLength": float64(4)},
		},
	})
	if err != nil || len(fields) != 1 || fields[0].MinLength == nil || *fields[0].MinLength != 2 || fields[0].MaxLength == nil || *fields[0].MaxLength != 4 {
		t.Fatalf("valid minLength/maxLength failed to parse: err=%v fields=%+v", err, fields)
	}
	if _, probs := content.ValidateFormValues(fields, map[string]any{"name": "a"}); probs["name"] != "minLength" {
		t.Fatalf("expected minLength problem, got %+v", probs)
	}
	if _, probs := content.ValidateFormValues(fields, map[string]any{"name": "abcde"}); probs["name"] != "maxLength" {
		t.Fatalf("expected maxLength problem, got %+v", probs)
	}
}
