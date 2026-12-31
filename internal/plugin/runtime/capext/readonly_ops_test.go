package capext

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	stdimage "image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/agent"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/runtime/capimpl"
)

type stubWebSearchOps struct {
	lastReq pluginapi.WebSearchRequest
	resp    pluginapi.WebSearchResponse
	err     error
}

func (s *stubWebSearchOps) Search(_ context.Context, req pluginapi.WebSearchRequest) (pluginapi.WebSearchResponse, error) {
	s.lastReq = req
	if s.err != nil {
		return pluginapi.WebSearchResponse{}, s.err
	}
	return s.resp, nil
}

func makeTinyPNGBytes(t *testing.T) []byte {
	t.Helper()
	img := stdimage.NewRGBA(stdimage.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			img.Set(x, y, color.RGBA{R: 10, G: 20, B: 30, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func makeTinyZipBytes(t *testing.T, entryName, content string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create(entryName)
	if err != nil {
		t.Fatalf("create zip entry: %v", err)
	}
	if _, err := w.Write([]byte(content)); err != nil {
		t.Fatalf("write zip entry: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

func TestModelCompleteMultimodalAndStructuredJSON(t *testing.T) {
	pngData := makeTinyPNGBytes(t)
	mediaStub := &extFakeMediaOps{
		items: map[string]extFakeMediaItem{
			"media://sess-1/pic.png":      {mime: "image/png", data: pngData},
			"media://_imagegen/gen.png":   {mime: "image/png", data: pngData},
			"media://sess-1/document.pdf": {mime: "application/pdf", data: []byte("%PDF-1.4")},
		},
	}

	// 自定义响应体包装以便测试 JSON 围栏剥离与 Schema 校验。
	customModel := &customCompleteModelOps{}
	r2 := capimpl.New(capimpl.Config{DataDir: t.TempDir()})
	RegisterAll(r2, Deps{ModelOps: customModel, MediaOps: mediaStub})

	caller := capgate.CallerIdentity{
		PluginID:     "com.example.vision",
		Capabilities: []pluginapi.CapabilityGrant{{Name: pluginapi.CapModelComplete}},
	}

	// 1. 多模态图片 + json_schema 成功，剥离 markdown 围栏并返回规范化 json 字段。
	customModel.reply = ModelCompleteResponse{Text: "```json\n{\"score\": 9, \"label\": \"ok\"}\n```", Model: "m1", InputTokens: 50, OutputTokens: 12}
	raw, err := r2.Invoke(context.Background(), capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapModelComplete,
		Action:     "complete",
		SessionID:  "sess-1",
		Payload: extMustJSON(t, map[string]any{
			"model":  "m1",
			"system": "grade image",
			"messages": []map[string]any{{
				"role":      "user",
				"content":   "inspect",
				"mediaRefs": []string{"media://sess-1/pic.png", "media://_imagegen/gen.png"},
			}},
			"responseFormat": map[string]any{
				"type":   "json_schema",
				"name":   "grade",
				"strict": true,
				"schema": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"score": map[string]any{"type": "integer"},
						"label": map[string]any{"type": "string"},
					},
					"required":             []string{"score", "label"},
					"additionalProperties": false,
				},
			},
		}),
	})
	if err != nil {
		t.Fatalf("multimodal structured complete failed: %v", err)
	}
	if len(customModel.lastReq.Messages) != 1 || len(customModel.lastReq.Messages[0].Images()) != 2 {
		t.Fatalf("expected 2 attached images in llm.Message, got %+v", customModel.lastReq.Messages)
	}
	if !strings.Contains(customModel.lastReq.System, "JSON Schema") {
		t.Fatalf("expected schema instruction appended to system prompt, got %q", customModel.lastReq.System)
	}
	var resp ModelCompleteResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if string(resp.JSON) != `{"score":9,"label":"ok"}` {
		t.Fatalf("unexpected compact JSON: %s", string(resp.JSON))
	}

	// 2. 跨会话媒体越权必须被拒绝。
	_, err = r2.Invoke(context.Background(), capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapModelComplete,
		SessionID:  "sess-1",
		Payload: extMustJSON(t, map[string]any{
			"messages": []map[string]any{{
				"role":      "user",
				"content":   "steal",
				"mediaRefs": []string{"media://other-sess/secret.png"},
			}},
		}),
	})
	extAssertErrCode(t, err, pluginapi.CodePermissionDenied)

	// 3. 非图片 MIME 必须被拒绝。
	_, err = r2.Invoke(context.Background(), capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapModelComplete,
		SessionID:  "sess-1",
		Payload: extMustJSON(t, map[string]any{
			"messages": []map[string]any{{
				"role":      "user",
				"content":   "pdf",
				"mediaRefs": []string{"media://sess-1/document.pdf"},
			}},
		}),
	})
	extAssertErrCode(t, err, pluginapi.CodeInvalidArgument)

	// 4. 模型输出不符合 Schema 必须返回 invalid_result。
	customModel.reply = ModelCompleteResponse{Text: `{"score":"not-int","label":"ok"}`}
	_, err = r2.Invoke(context.Background(), capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapModelComplete,
		SessionID:  "sess-1",
		Payload: extMustJSON(t, map[string]any{
			"messages": []map[string]any{{"role": "user", "content": "hi"}},
			"responseFormat": map[string]any{
				"type":   "json_schema",
				"schema": map[string]any{"type": "object", "properties": map[string]any{"score": map[string]any{"type": "integer"}}, "required": []string{"score"}},
			},
		}),
	})
	extAssertErrCode(t, err, pluginapi.CodeInvalidResult)

	// 5. json_object 拒绝非对象 JSON（如数组）。
	customModel.reply = ModelCompleteResponse{Text: `[1,2,3]`}
	_, err = r2.Invoke(context.Background(), capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapModelComplete,
		SessionID:  "sess-1",
		Payload: extMustJSON(t, map[string]any{
			"messages":       []map[string]any{{"role": "user", "content": "hi"}},
			"responseFormat": map[string]any{"type": "json_object"},
		}),
	})
	extAssertErrCode(t, err, pluginapi.CodeInvalidResult)
}

type customCompleteModelOps struct {
	extFakeModelOps
	lastReq ModelCompleteRequest
	reply   ModelCompleteResponse
}

func (c *customCompleteModelOps) Complete(_ context.Context, req ModelCompleteRequest) (ModelCompleteResponse, error) {
	c.lastReq = req
	return c.reply, nil
}

func TestDocumentsExtractMediaWorkspaceAndSecurityGuards(t *testing.T) {
	workDir := t.TempDir()
	dataDir := t.TempDir()
	outsideDir := t.TempDir()

	zipBytes := makeTinyZipBytes(t, "notes/readme.txt", "hello world")
	inWorkZip := filepath.Join(workDir, "archive.zip")
	if err := os.WriteFile(inWorkZip, zipBytes, 0o600); err != nil {
		t.Fatalf("write zip: %v", err)
	}
	outsideZip := filepath.Join(outsideDir, "outside.zip")
	if err := os.WriteFile(outsideZip, zipBytes, 0o600); err != nil {
		t.Fatalf("write outside zip: %v", err)
	}
	symlinkZip := filepath.Join(workDir, "escape.zip")
	if err := os.Symlink(outsideZip, symlinkZip); err != nil {
		t.Fatalf("create symlink: %v", err)
	}

	mediaStub := &extFakeMediaOps{
		items: map[string]extFakeMediaItem{
			"media://sess-1/bundle.zip": {mime: "application/zip", data: zipBytes},
			"media://sess-1/raw.bin":    {mime: "application/octet-stream", data: []byte{1, 2, 3}},
			"media://sess-1/locked.pdf": {mime: "application/pdf", data: []byte("%PDF-1.4\n1 0 obj <</Type/Pages/Kids[2 0 R]/Count 1>> endobj\n2 0 obj <</Type/Page/Parent 1 0 R>> endobj\ntrailer <</Encrypt 9 0 R>>\nstartxref\n0\n%%EOF")},
		},
	}
	r := capimpl.New(capimpl.Config{DataDir: dataDir})
	RegisterAll(r, Deps{DataDir: dataDir, MediaOps: mediaStub})
	r.BindCall("call-doc", "com.example.docs", "", 0, &agent.ToolContext{
		SessionID: "sess-1",
		Scope:     workspace.Scope{CWD: workDir, DataDir: dataDir},
	})
	defer r.UnbindCall("call-doc")

	caller := capgate.CallerIdentity{
		PluginID:     "com.example.docs",
		Capabilities: []pluginapi.CapabilityGrant{{Name: pluginapi.CapDocumentsExtract}},
	}

	// 1. 从 media:// 提取 ZIP 清单。
	raw, err := r.Invoke(context.Background(), capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapDocumentsExtract,
		Action:     "extract",
		SessionID:  "sess-1",
		Payload:    extMustJSON(t, pluginapi.DocumentExtractRequest{MediaRef: "media://sess-1/bundle.zip"}),
	})
	if err != nil {
		t.Fatalf("extract from media failed: %v", err)
	}
	var docResp pluginapi.DocumentExtractResponse
	if err := json.Unmarshal(raw, &docResp); err != nil {
		t.Fatalf("unmarshal docResp: %v", err)
	}
	if !docResp.Supported || docResp.Ext != ".zip" || !strings.Contains(docResp.Text, "notes/readme.txt") {
		t.Fatalf("unexpected media extract result: %+v", docResp)
	}

	// 2. 从工作区相对路径提取并验证 maxChars 截断。
	raw, err = r.Invoke(context.Background(), capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapDocumentsExtract,
		CallID:     "call-doc",
		SessionID:  "sess-1",
		Payload:    extMustJSON(t, pluginapi.DocumentExtractRequest{Path: "archive.zip", MaxChars: 12}),
	})
	if err != nil {
		t.Fatalf("extract from workspace failed: %v", err)
	}
	var cutResp pluginapi.DocumentExtractResponse
	if err := json.Unmarshal(raw, &cutResp); err != nil {
		t.Fatalf("unmarshal cutResp: %v", err)
	}
	if !cutResp.Supported || !cutResp.Truncated || len([]rune(cutResp.Text)) != 12 {
		t.Fatalf("expected 12-rune truncated text, got %+v", cutResp)
	}

	// 3. 不支持的扩展名和加密的 PDF 诚实返回 Supported=false，不能让插件当成空文件或扫描件。
	for _, ref := range []string{"media://sess-1/raw.bin", "media://sess-1/locked.pdf"} {
		raw, err = r.Invoke(context.Background(), capgate.Request{
			Caller:     caller,
			Capability: pluginapi.CapDocumentsExtract,
			SessionID:  "sess-1",
			Payload:    extMustJSON(t, pluginapi.DocumentExtractRequest{MediaRef: ref}),
		})
		if err != nil {
			t.Fatalf("%s should not error: %v", ref, err)
		}
		var unsup pluginapi.DocumentExtractResponse
		if err := json.Unmarshal(raw, &unsup); err != nil || unsup.Supported || unsup.ImageOnly {
			t.Fatalf("%s: expected Supported=false, got %+v (err=%v)", ref, unsup, err)
		}
	}

	// 4. 工作区外路径、软链逃逸和跨会话 media:// 均严格拒绝。
	_, err = r.Invoke(context.Background(), capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapDocumentsExtract,
		CallID:     "call-doc",
		Payload:    extMustJSON(t, pluginapi.DocumentExtractRequest{Path: outsideZip}),
	})
	extAssertErrCode(t, err, pluginapi.CodePermissionDenied)

	_, err = r.Invoke(context.Background(), capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapDocumentsExtract,
		CallID:     "call-doc",
		Payload:    extMustJSON(t, pluginapi.DocumentExtractRequest{Path: "escape.zip"}),
	})
	extAssertErrCode(t, err, pluginapi.CodePermissionDenied)

	_, err = r.Invoke(context.Background(), capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapDocumentsExtract,
		SessionID:  "sess-1",
		Payload:    extMustJSON(t, pluginapi.DocumentExtractRequest{MediaRef: "media://other-sess/bundle.zip"}),
	})
	extAssertErrCode(t, err, pluginapi.CodePermissionDenied)

	// 5. ExtraRoots 下的常规文件放行，但经 ExtraRoots 中间软链目录访问必须拦截。
	extraRoot := t.TempDir()
	extraRealDir := filepath.Join(extraRoot, "real")
	if err := os.MkdirAll(extraRealDir, 0o700); err != nil {
		t.Fatalf("mkdir extra real: %v", err)
	}
	extraZip := filepath.Join(extraRealDir, "extra.zip")
	if err := os.WriteFile(extraZip, zipBytes, 0o600); err != nil {
		t.Fatalf("write extra zip: %v", err)
	}
	extraLinkDir := filepath.Join(extraRoot, "linked")
	if err := os.Symlink(extraRealDir, extraLinkDir); err != nil {
		t.Fatalf("create extra symlink dir: %v", err)
	}
	r.BindCall("call-doc-extra", "com.example.docs", "", 0, &agent.ToolContext{
		SessionID: "sess-1",
		Scope:     workspace.Scope{CWD: workDir, ExtraRoots: []string{extraRoot}, DataDir: dataDir},
	})
	defer r.UnbindCall("call-doc-extra")

	if _, err := r.Invoke(context.Background(), capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapDocumentsExtract,
		CallID:     "call-doc-extra",
		SessionID:  "sess-1",
		Payload:    extMustJSON(t, pluginapi.DocumentExtractRequest{Path: extraZip}),
	}); err != nil {
		t.Fatalf("extract regular file under ExtraRoot failed: %v", err)
	}
	_, err = r.Invoke(context.Background(), capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapDocumentsExtract,
		CallID:     "call-doc-extra",
		SessionID:  "sess-1",
		Payload:    extMustJSON(t, pluginapi.DocumentExtractRequest{Path: filepath.Join(extraLinkDir, "extra.zip")}),
	})
	extAssertErrCode(t, err, pluginapi.CodePermissionDenied)
}

func TestUsageReadSummaryHourlyAndOwnedScopeIsolation(t *testing.T) {
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("open session store: %v", err)
	}
	defer store.Close()

	ownedSess, err := store.CreateWithOptions(ctx, session.CreateOptions{Owner: "com.example.owned", Title: "Owned"})
	if err != nil {
		t.Fatalf("create owned session: %v", err)
	}
	otherSess, err := store.CreateWithOptions(ctx, session.CreateOptions{Owner: "com.example.other", Title: "Other"})
	if err != nil {
		t.Fatalf("create other session: %v", err)
	}

	baseTs := int64(1_700_000_000_000)
	if _, err := store.RecordSpend(ctx, session.SpendRecord{
		SessionID: ownedSess.ID, Timestamp: baseTs, Provider: "openai", Model: "gpt-4o",
		Input: 100, Output: 50, CacheRead: 20, Cost: 0.25, Priced: true,
	}); err != nil {
		t.Fatalf("record spend 1: %v", err)
	}
	if _, err := store.RecordSpend(ctx, session.SpendRecord{
		SessionID: otherSess.ID, Timestamp: baseTs + 3_600_000, Provider: "anthropic", Model: "claude-sonnet",
		Input: 200, Output: 80, Cost: 0.75, Priced: false,
	}); err != nil {
		t.Fatalf("record spend 2: %v", err)
	}

	r := capimpl.New(capimpl.Config{DataDir: t.TempDir()})
	RegisterAll(r, Deps{Store: store})

	globalCaller := capgate.CallerIdentity{
		PluginID:     "com.example.meter",
		Capabilities: []pluginapi.CapabilityGrant{{Name: pluginapi.CapUsageRead}},
	}
	raw, err := r.Invoke(ctx, capgate.Request{
		Caller:     globalCaller,
		Capability: pluginapi.CapUsageRead,
		Action:     pluginapi.UsageReadActionSummary,
		Payload:    extMustJSON(t, pluginapi.UsageSummaryRequest{}),
	})
	if err != nil {
		t.Fatalf("global usage summary failed: %v", err)
	}
	var sum pluginapi.UsageSummaryResponse
	if err := json.Unmarshal(raw, &sum); err != nil {
		t.Fatalf("unmarshal summary: %v", err)
	}
	if sum.Entries != 2 || sum.UnpricedCount != 1 || sum.Usage.Input != 300 || len(sum.ByModel) != 2 || len(sum.ByProvider) != 2 {
		t.Fatalf("unexpected global summary: %+v", sum)
	}
	if sum.ByModel[0].Model != "claude-sonnet" {
		t.Fatalf("expected models sorted by cost desc, got %+v", sum.ByModel)
	}

	raw, err = r.Invoke(ctx, capgate.Request{
		Caller:     globalCaller,
		Capability: pluginapi.CapUsageRead,
		Action:     pluginapi.UsageReadActionHourly,
		Payload:    extMustJSON(t, pluginapi.UsageHourlyRequest{FromMs: baseTs, ToMs: baseTs + 7_200_000}),
	})
	if err != nil {
		t.Fatalf("hourly usage failed: %v", err)
	}
	var hourly pluginapi.UsageHourlyResponse
	if err := json.Unmarshal(raw, &hourly); err != nil {
		t.Fatalf("unmarshal hourly: %v", err)
	}
	if len(hourly.Buckets) != 2 {
		t.Fatalf("expected 2 hourly buckets, got %+v", hourly.Buckets)
	}

	// owned scope 仅允许查归属会话，查他人会话或小时桶全库汇总必须拒绝。
	ownedCaller := capgate.CallerIdentity{
		PluginID:     "com.example.owned",
		Capabilities: []pluginapi.CapabilityGrant{{Name: pluginapi.CapUsageRead, Scope: "owned"}},
	}
	raw, err = r.Invoke(ctx, capgate.Request{
		Caller:     ownedCaller,
		Capability: pluginapi.CapUsageRead,
		Action:     pluginapi.UsageReadActionSummary,
		Payload:    extMustJSON(t, pluginapi.UsageSummaryRequest{SessionID: ownedSess.ID}),
	})
	if err != nil {
		t.Fatalf("owned usage summary failed: %v", err)
	}
	var ownedSum pluginapi.UsageSummaryResponse
	if err := json.Unmarshal(raw, &ownedSum); err != nil || ownedSum.Entries != 1 || ownedSum.Usage.Input != 100 {
		t.Fatalf("unexpected owned summary: %+v (err=%v)", ownedSum, err)
	}

	_, err = r.Invoke(ctx, capgate.Request{
		Caller:     ownedCaller,
		Capability: pluginapi.CapUsageRead,
		Action:     pluginapi.UsageReadActionSummary,
		Payload:    extMustJSON(t, pluginapi.UsageSummaryRequest{SessionID: otherSess.ID}),
	})
	extAssertErrCode(t, err, pluginapi.CodePermissionDenied)

	_, err = r.Invoke(ctx, capgate.Request{
		Caller:     ownedCaller,
		Capability: pluginapi.CapUsageRead,
		Action:     pluginapi.UsageReadActionHourly,
		Payload:    extMustJSON(t, pluginapi.UsageHourlyRequest{}),
	})
	extAssertErrCode(t, err, pluginapi.CodePermissionDenied)

	// 半开放全表扫描边界：封堵 (0, 9e15) 与 (1, 0)，放行合法近窗 (now-7d, 0)。
	_, err = r.Invoke(ctx, capgate.Request{
		Caller:     globalCaller,
		Capability: pluginapi.CapUsageRead,
		Action:     pluginapi.UsageReadActionHourly,
		Payload:    extMustJSON(t, pluginapi.UsageHourlyRequest{FromMs: 0, ToMs: 9_000_000_000_000_000}),
	})
	extAssertErrCode(t, err, pluginapi.CodeInvalidArgument)

	_, err = r.Invoke(ctx, capgate.Request{
		Caller:     globalCaller,
		Capability: pluginapi.CapUsageRead,
		Action:     pluginapi.UsageReadActionHourly,
		Payload:    extMustJSON(t, pluginapi.UsageHourlyRequest{FromMs: 1, ToMs: 0}),
	})
	extAssertErrCode(t, err, pluginapi.CodeInvalidArgument)

	recentTs := time.Now().Add(-2 * time.Hour).UnixMilli()
	if _, err := store.RecordSpend(ctx, session.SpendRecord{
		SessionID: ownedSess.ID, Timestamp: recentTs, Provider: "openai", Model: "gpt-4o",
		Input: 40, Output: 10, Cost: 0.05, Priced: true,
	}); err != nil {
		t.Fatalf("record recent spend: %v", err)
	}
	sevenDaysAgoMs := time.Now().Add(-7 * 24 * time.Hour).UnixMilli()
	raw, err = r.Invoke(ctx, capgate.Request{
		Caller:     globalCaller,
		Capability: pluginapi.CapUsageRead,
		Action:     pluginapi.UsageReadActionHourly,
		Payload:    extMustJSON(t, pluginapi.UsageHourlyRequest{FromMs: sevenDaysAgoMs, ToMs: 0}),
	})
	if err != nil {
		t.Fatalf("recent half-open hourly query (now-7d, 0) must succeed: %v", err)
	}
	var recentHourly pluginapi.UsageHourlyResponse
	if err := json.Unmarshal(raw, &recentHourly); err != nil {
		t.Fatalf("unmarshal recent hourly: %v", err)
	}
	if len(recentHourly.Buckets) != 1 || recentHourly.Buckets[0].Usage.Input != 40 {
		t.Fatalf("unexpected recent hourly buckets: %+v", recentHourly.Buckets)
	}
}

func TestWebSearchCapabilityForwardingAndValidation(t *testing.T) {
	stub := &stubWebSearchOps{
		resp: pluginapi.WebSearchResponse{
			ProviderID: "tavily",
			Query:      "go 1.27",
			Count:      1,
			Sources:    []pluginapi.WebSearchSource{{Title: "Go", URL: "https://go.dev", Snippet: "Release notes"}},
		},
	}
	r := capimpl.New(capimpl.Config{DataDir: t.TempDir()})
	RegisterAll(r, Deps{WebSearchOps: stub})

	caller := capgate.CallerIdentity{
		PluginID:     "com.example.research",
		Capabilities: []pluginapi.CapabilityGrant{{Name: pluginapi.CapWebSearch}},
	}
	raw, err := r.Invoke(context.Background(), capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapWebSearch,
		Action:     pluginapi.WebSearchActionSearch,
		Payload:    extMustJSON(t, pluginapi.WebSearchRequest{Query: "go 1.27", Topic: "news", MaxResults: 5}),
	})
	if err != nil {
		t.Fatalf("web.search failed: %v", err)
	}
	if stub.lastReq.Query != "go 1.27" || stub.lastReq.Topic != "news" || stub.lastReq.MaxResults != 5 {
		t.Fatalf("unexpected forwarded request: %+v", stub.lastReq)
	}
	var resp pluginapi.WebSearchResponse
	if err := json.Unmarshal(raw, &resp); err != nil || resp.Count != 1 || resp.ProviderID != "tavily" {
		t.Fatalf("unexpected search response: %+v (err=%v)", resp, err)
	}

	_, err = r.Invoke(context.Background(), capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapWebSearch,
		Action:     "search",
		Payload:    extMustJSON(t, pluginapi.WebSearchRequest{Query: "bad", MaxResults: 99}),
	})
	extAssertErrCode(t, err, pluginapi.CodeInvalidArgument)
}
