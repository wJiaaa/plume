package content_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"plume/internal/core/agent/runtime/mcp/content"
	"plume/internal/core/workspace/scratch"
)

func TestQualifiedToolNameDeterministicHashAndTruncation(t *testing.T) {
	validRe := regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

	// 普通安全短名直接返回 mcp__<srv>__<tool>。
	plain := content.QualifiedToolName("github", "list_issues", nil)
	if plain != "mcp__github__list_issues" {
		t.Fatalf("unexpected plain name: %q", plain)
	}

	// 超长名称确定性截短至 ≤64 并带 8 位 hex 哈希。
	longSrv := strings.Repeat("server", 8)
	longTool := strings.Repeat("operation", 8)
	truncA := content.QualifiedToolName(longSrv, longTool, nil)
	truncB := content.QualifiedToolName(longSrv, longTool, nil)
	if truncA != truncB {
		t.Fatalf("hash truncation must be deterministic: %q vs %q", truncA, truncB)
	}
	if len(truncA) != 64 || !validRe.MatchString(truncA) {
		t.Fatalf("invalid truncated name %q (len=%d)", truncA, len(truncA))
	}

	// 清洗改字（含中文/点号）必带稳定哈希防不同原名撞车。
	zh1 := content.QualifiedToolName("财务服务", "查.账", nil)
	zh2 := content.QualifiedToolName("财务服务", "查 账", nil)
	if zh1 == zh2 || !validRe.MatchString(zh1) || !validRe.MatchString(zh2) {
		t.Fatalf("sanitized names should differ by hash and stay valid: %q vs %q", zh1, zh2)
	}

	// 已被占用时追加哈希防碰撞。
	taken := map[string]bool{"mcp__github__list_issues": true}
	collided := content.QualifiedToolName("github", "list_issues", taken)
	if collided == plain || !validRe.MatchString(collided) {
		t.Fatalf("collision should append hash, got %q", collided)
	}
}

func TestNormalizeInputSchemaFillsArrayItems(t *testing.T) {
	norm := content.NormalizeInputSchema(map[string]any{
		"type": "object",
		"properties": map[string]any{
			"tags": map[string]any{"type": "array"},
		},
	})
	props := norm["properties"].(map[string]any)
	tags := props["tags"].(map[string]any)
	if _, ok := tags["items"]; !ok {
		t.Fatalf("expected missing array items to be filled: %+v", tags)
	}

	fallback := content.NormalizeInputSchema("not-an-object")
	if fallback["type"] != "object" {
		t.Fatalf("expected fallback object schema, got %+v", fallback)
	}
}

func TestImageTiersAudioAndLongTextSpill(t *testing.T) {
	dataDir := t.TempDir()
	sc := scratch.NewManager(dataDir)
	deps := content.ResultDeps{
		SessionID:  "sess-media",
		Scratch:    sc,
		ReaderTool: "read",
	}

	smallImg := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x89}, 100*1024))        // 100 KiB <= 200 KiB
	mediumImg := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x42}, 300*1024))       // 300 KiB in (200KiB, 5MB]
	hugeImg := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x7F}, 5*1024*1024+4096)) // > 5 MB
	svgImg := base64.StdEncoding.EncodeToString([]byte("<svg></svg>"))

	res := content.ProcessToolResult(content.ResultInput{
		Content: []map[string]any{
			{"type": "image", "mimeType": "image/png", "data": smallImg},
			{"type": "image", "mimeType": "image/jpeg", "data": mediumImg},
			{"type": "image", "mimeType": "image/png", "data": hugeImg},
			{"type": "image", "mimeType": "image/svg+xml", "data": svgImg},
			{"type": "audio", "mimeType": "audio/mpeg", "data": "AAAA"},
		},
	}, deps)

	if len(res.Images) != 1 || res.Images[0].MimeType != "image/png" {
		t.Fatalf("expected 1 inline image <=200KiB, got %d", len(res.Images))
	}
	if len(res.ShownImages) != 1 || res.ShownImages[0].Path == "" {
		t.Fatalf("expected 1 medium image saved to mcp-images, got %+v", res.ShownImages)
	}
	if !strings.Contains(filepath.ToSlash(res.ShownImages[0].Path), "/mcp-images/") {
		t.Fatalf("medium image path should reside in mcp-images/: %q", res.ShownImages[0].Path)
	}
	if _, err := os.Stat(res.ShownImages[0].Path); err != nil {
		t.Fatalf("saved medium image missing on disk: %v", err)
	}
	if !strings.Contains(res.Output, "over the 5 MB limit") {
		t.Fatalf("expected >5MB omission note, got: %s", res.Output)
	}
	if !strings.Contains(res.Output, "only PNG, JPEG, GIF and WebP") {
		t.Fatalf("expected unsupported image type note, got: %s", res.Output)
	}
	if !strings.Contains(res.Output, "does not pass audio") {
		t.Fatalf("expected audio omission note, got: %s", res.Output)
	}

	// 超长文本 > 32,000 字符应截断中间并落盘 spill/ 返回 artifact:// 引用。
	longText := strings.Repeat("A", 20_000) + strings.Repeat("M", 20_000) + strings.Repeat("Z", 10_000)
	longRes := content.ProcessToolResult(content.ResultInput{
		Content: []map[string]any{{"type": "text", "text": longText}},
	}, deps)
	if longRes.Spill == nil || !strings.HasPrefix(longRes.Spill.Address, "artifact://") {
		t.Fatalf("expected spill artifact ref, got %+v", longRes.Spill)
	}
	if !strings.Contains(longRes.Output, longRes.Spill.Address) {
		t.Fatalf("expected output to reference spill address %s", longRes.Spill.Address)
	}
	artID := strings.TrimPrefix(longRes.Spill.Address, "artifact://")
	art, err := sc.Artifacts().Get("sess-media", artID)
	if err != nil || art.Content != longText {
		t.Fatalf("spilled artifact mismatch: err=%v len=%d", err, len(art.Content))
	}
}

func TestEmbeddedDocumentsLimitsNoExternalFetchAndPreviewOpener(t *testing.T) {
	var externalHits atomic.Int32
	extSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		externalHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer extSrv.Close()

	docStore := content.NewDocumentStore(filepath.Join(t.TempDir(), "documents"))
	deps := content.ResultDeps{
		SessionID: "sess-docs",
		Documents: docStore,
	}

	// 构造 18 份嵌入 xlsx 文档 + 1 份指向本地 httptest 的外链 resource_link。
	var blocks []map[string]any
	for i := 0; i < 18; i++ {
		raw := []byte("doc-body-" + string(rune('a'+i)))
		blocks = append(blocks, map[string]any{
			"type": "resource",
			"resource": map[string]any{
				"uri":  "resource://reports/file-" + string(rune('a'+i)) + ".xlsx",
				"blob": base64.StdEncoding.EncodeToString(raw),
			},
		})
	}
	blocks = append(blocks, map[string]any{
		"type":     "resource_link",
		"uri":      extSrv.URL + "/remote-report.xlsx",
		"mimeType": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
		"title":    "Remote Report",
	})

	res := content.ProcessToolResult(content.ResultInput{Content: blocks}, deps)
	if len(res.Documents) != content.MaxDocuments {
		t.Fatalf("expected capped at %d documents, got %d", content.MaxDocuments, len(res.Documents))
	}
	if externalHits.Load() != 0 {
		t.Fatalf("resource_link must NEVER be auto-fetched, got %d hits", externalHits.Load())
	}
	if !strings.Contains(res.Output, "[resource link] Remote Report") {
		t.Fatalf("expected resource_link description in output: %s", res.Output)
	}

	// 验证 64 MiB 累计体积上限：3 份 25 MiB 文档只能落盘前 2 份（50 MiB），第 3 份超 64 MiB 被拒。
	bigChunk := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{'X'}, 25*1024*1024))
	bigRes := content.ProcessToolResult(content.ResultInput{
		Content: []map[string]any{
			{"type": "resource", "resource": map[string]any{"uri": "mem://a.docx", "blob": bigChunk}},
			{"type": "resource", "resource": map[string]any{"uri": "mem://b.docx", "blob": bigChunk}},
			{"type": "resource", "resource": map[string]any{"uri": "mem://c.docx", "blob": bigChunk}},
		},
	}, deps)
	if len(bigRes.Documents) != 2 {
		t.Fatalf("expected 2 docs within 64 MiB budget, got %d", len(bigRes.Documents))
	}

	// 验证 DocumentPreviewOpener 回调接口与跨会话隔离。
	var opened []byte
	opener := content.DocumentPreviewOpenerFunc(func(ctx context.Context, req content.DocumentPreviewRequest) error {
		b, err := req.ReadBytes(ctx)
		if err != nil {
			return err
		}
		opened = b
		return nil
	})
	firstDoc := res.Documents[0]
	if err := opener.OpenDocumentPreview(context.Background(), docStore.BuildPreviewRequest("sess-docs", firstDoc)); err != nil {
		t.Fatalf("open preview failed: %v", err)
	}
	if string(opened) != "doc-body-a" {
		t.Fatalf("unexpected preview bytes: %q", string(opened))
	}
	if _, err := docStore.Read(context.Background(), "other-session", firstDoc.ID); err == nil {
		t.Fatalf("expected cross-session document read to fail")
	}
}

func TestPromptParsingAndFormValidation(t *testing.T) {
	cmdName, rest, ok := content.ParseSlashCommand(`/mcp:github:review-pr repo="org/my repo" pr=42`)
	if !ok || cmdName != "mcp:github:review-pr" || rest != `repo="org/my repo" pr=42` {
		t.Fatalf("unexpected slash parse: ok=%v name=%q rest=%q", ok, cmdName, rest)
	}

	// 单参数：整段填入唯一参数。
	singleArgs, missing := content.BindPromptArguments([]content.PromptArg{{Name: "text", Required: true}}, "summarize this whole paragraph please")
	if len(missing) != 0 || singleArgs["text"] != "summarize this whole paragraph please" {
		t.Fatalf("single arg binding failed: args=%v missing=%v", singleArgs, missing)
	}

	// 多参数：k=v + 引号值 + Windows 路径保留反斜杠。
	multiDecl := []content.PromptArg{
		{Name: "repo", Required: true},
		{Name: "path", Required: true},
		{Name: "note", Required: false},
	}
	multiArgs, missing := content.BindPromptArguments(multiDecl, `repo="my org/app" path=C:\Users\dev\a.go extra trailing words`)
	if len(missing) != 0 {
		t.Fatalf("unexpected missing args: %v", missing)
	}
	if multiArgs["repo"] != "my org/app" || multiArgs["path"] != `C:\Users\dev\a.go` || multiArgs["note"] != "extra trailing words" {
		t.Fatalf("unexpected multi args: %+v", multiArgs)
	}

	// 多参数边界：空串、单引号空格、空引号（空值被清洗并计入 missing）、k="v 1"、Windows 反斜杠路径 C:\foo\bar。
	emptyArgs, emptyMissing := content.BindPromptArguments(multiDecl, "")
	if len(emptyArgs) != 0 || len(emptyMissing) != 2 || emptyMissing[0] != "repo" || emptyMissing[1] != "path" {
		t.Fatalf("empty rest binding failed: args=%+v missing=%v", emptyArgs, emptyMissing)
	}
	edgeArgs, edgeMissing := content.BindPromptArguments(multiDecl, `repo='single quoted repo' path=C:\foo\bar note=""`)
	if len(edgeMissing) != 0 || edgeArgs["repo"] != "single quoted repo" || edgeArgs["path"] != `C:\foo\bar` {
		t.Fatalf("edge multi args binding failed: args=%+v missing=%v", edgeArgs, edgeMissing)
	}
	if _, exists := edgeArgs["note"]; exists {
		t.Fatalf("empty quoted optional arg should be omitted after cleanup: %+v", edgeArgs)
	}
	kvDecl := []content.PromptArg{{Name: "k", Required: true}, {Name: "win", Required: true}}
	kvArgs, kvMissing := content.BindPromptArguments(kvDecl, `k="v 1" C:\foo\bar`)
	if len(kvMissing) != 0 || kvArgs["k"] != "v 1" || kvArgs["win"] != `C:\foo\bar` {
		t.Fatalf("k=\"v 1\" / windows path binding failed: args=%+v missing=%v", kvArgs, kvMissing)
	}

	// Elicitation 表单 Schema 解析与校验。
	fields, err := content.ParseFormSchema(map[string]any{
		"type":     "object",
		"required": []any{"email", "count"},
		"properties": map[string]any{
			"email": map[string]any{"type": "string", "format": "email"},
			"count": map[string]any{"type": "integer", "minimum": float64(1), "maximum": float64(10)},
			"env":   map[string]any{"type": "string", "enum": []any{"dev", "prod"}},
		},
	})
	if err != nil || len(fields) != 3 {
		t.Fatalf("parse form schema failed: err=%v fields=%+v", err, fields)
	}
	if _, probs := content.ValidateFormValues(fields, map[string]any{"email": "bad-email", "count": float64(0), "env": "staging"}); len(probs) != 3 {
		t.Fatalf("expected 3 validation problems, got %+v", probs)
	}
	vals, probs := content.ValidateFormValues(fields, map[string]any{"email": "a@b.com", "count": float64(5), "env": "prod"})
	if len(probs) != 0 || vals["email"] != "a@b.com" || vals["count"] != int64(5) || vals["env"] != "prod" {
		t.Fatalf("valid form values failed: vals=%+v probs=%+v", vals, probs)
	}
}
