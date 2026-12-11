package image

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"plume/internal/core/agent"
	imgclient "plume/internal/core/llm/images"
	"plume/internal/core/workspace"
)

func makeTestPNGBytes(t *testing.T, r, g, b uint8) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 24, 24))
	for y := range 24 {
		for x := range 24 {
			img.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: b, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func TestSaveContentAddressedThumbnailsAndSkipsGIF(t *testing.T) {
	dir := t.TempDir()
	pngRaw := makeTestPNGBytes(t, 40, 120, 220)
	name, w, h, mt, err := SaveContentAddressed(dir, pngRaw, "image/png")
	if err != nil {
		t.Fatalf("save png: %v", err)
	}
	if w != 24 || h != 24 || mt != "image/png" {
		t.Fatalf("unexpected png metadata: %dx%d %s", w, h, mt)
	}
	if _, err := os.Stat(ThumbPath(dir, name, thumbLargeMax)); err != nil {
		t.Fatalf("expected 800px thumb generated: %v", err)
	}
	if _, err := os.Stat(ThumbPath(dir, name, thumbSmallMax)); err != nil {
		t.Fatalf("expected 128px thumb generated: %v", err)
	}

	// GIF 必须跳过缩略图生成以保留动效
	pal := color.Palette{color.Black, color.White}
	f1 := image.NewPaletted(image.Rect(0, 0, 8, 8), pal)
	var gifBuf bytes.Buffer
	if err := gif.EncodeAll(&gifBuf, &gif.GIF{Image: []*image.Paletted{f1}, Delay: []int{10}}); err != nil {
		t.Fatalf("encode gif: %v", err)
	}
	gifName, _, _, gifMT, err := SaveContentAddressed(dir, gifBuf.Bytes(), "image/gif")
	if err != nil || gifMT != "image/gif" {
		t.Fatalf("save gif failed: err=%v mt=%s", err, gifMT)
	}
	if _, err := os.Stat(ThumbPath(dir, gifName, thumbLargeMax)); !os.IsNotExist(err) {
		t.Fatal("expected GIF thumbnails to be skipped")
	}
}

func TestImageToolHashEditLineageOutsideApprovalAndGalleryFiltering(t *testing.T) {
	dir := t.TempDir()
	wsDir := t.TempDir()
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "outside.png")
	if err := os.WriteFile(outsideFile, makeTestPNGBytes(t, 200, 100, 50), 0o600); err != nil {
		t.Fatalf("write outside file: %v", err)
	}

	img1B64 := base64.StdEncoding.EncodeToString(makeTestPNGBytes(t, 10, 180, 120))
	img2B64 := base64.StdEncoding.EncodeToString(makeTestPNGBytes(t, 180, 60, 160))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/images/edits" {
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{"b64_json": img2B64}}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{"b64_json": img1B64}}})
	}))
	defer srv.Close()

	st, err := NewStore(dir)
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	tool := NewTool(ToolHost{
		DataDir: dir,
		Store:   st,
		Client:  imgclient.NewClient(nil),
		ResolveModel: func(context.Context, string) (ModelEndpoint, error) {
			return ModelEndpoint{BaseURL: srv.URL, ModelID: "gpt-image-1"}, nil
		},
		SessionMetaFor: func(sid string) SessionMeta {
			if sid == "child-sess" {
				return SessionMeta{Title: "Sub", ParentID: "main-sess"}
			}
			return SessionMeta{Title: "Main"}
		},
	})

	// 1. 首次生成 #1
	var emitted string
	tc := &agent.ToolContext{
		SessionID: "main-sess",
		CallID:    "call-1",
		Scope:     workspace.Scope{CWD: wsDir},
		OnOutput:  func(chunk string) { emitted = chunk },
	}
	out1 := tool.Execute(context.Background(), tc, json.RawMessage(`{"prompt":"sunset lighthouse","aspect_ratio":"16:9"}`))
	if out1.IsError || len(out1.Images) != 1 || emitted == "" {
		t.Fatalf("first generate failed: out=%+v emitted=%q", out1, emitted)
	}
	var det1 ToolOutputDetails
	_ = json.Unmarshal(out1.Details, &det1)
	if len(det1.Records) != 1 {
		t.Fatalf("expected 1 record in details, got %d", len(det1.Records))
	}
	firstRecID := det1.Records[0].ID

	// 2. 使用 #1 历史改图 -> 必须关联 ParentImageID 形成衍生谱系
	tc2 := &agent.ToolContext{SessionID: "main-sess", CallID: "call-2", Scope: workspace.Scope{CWD: wsDir}}
	out2 := tool.Execute(context.Background(), tc2, json.RawMessage(`{"prompt":"add northern lights","images":["#1"]}`))
	if out2.IsError {
		t.Fatalf("edit #1 failed: %s", out2.Content)
	}
	var det2 ToolOutputDetails
	_ = json.Unmarshal(out2.Details, &det2)
	if len(det2.Records) != 1 || det2.Records[0].ParentImageID != firstRecID {
		t.Fatalf("expected lineage parent %q, got %+v", firstRecID, det2.Records)
	}
	ancestors, children := st.Lineage(det2.Records[0].ID)
	if len(ancestors) != 1 || ancestors[0].ID != firstRecID || len(children) != 0 {
		t.Fatalf("unexpected lineage: anc=%+v ch=%+v", ancestors, children)
	}
	_, childrenOfFirst := st.Lineage(firstRecID)
	if len(childrenOfFirst) != 1 || childrenOfFirst[0].ID != det2.Records[0].ID {
		t.Fatalf("expected first record to have 1 derivative child, got %+v", childrenOfFirst)
	}

	// 3. 子会话生图不应出现在画廊主页按天汇总中
	childTC := &agent.ToolContext{SessionID: "child-sess", CallID: "call-3", Scope: workspace.Scope{CWD: wsDir}}
	if outChild := tool.Execute(context.Background(), childTC, json.RawMessage(`{"prompt":"hidden child image"}`)); outChild.IsError {
		t.Fatalf("child generate failed: %s", outChild.Content)
	}
	groups := st.ListTopLevelByDay("")
	totalTop := 0
	for _, g := range groups {
		totalTop += len(g.Records)
	}
	if totalTop != 2 {
		t.Fatalf("expected 2 top-level images in gallery (excluding child session), got %d", totalTop)
	}

	// 4. 请求批准模式下，项目外路径在无审批器时必须拒绝（status=denied）
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "isolated-tmp"))
	askTC := &agent.ToolContext{
		SessionID:  "main-sess",
		CallID:     "call-ask-outside",
		Scope:      workspace.Scope{CWD: wsDir, DataDir: dir},
		Permission: agent.PermissionAsk,
	}
	outDenied := tool.Execute(context.Background(), askTC, json.RawMessage(`{"prompt":"edit outside","images":[`+strconvQuote(outsideFile)+`]}`))
	if !outDenied.IsError || outDenied.Status != "denied" {
		t.Fatalf("expected denied for outside workspace image path in PermissionAsk, got %+v", outDenied)
	}
}

func TestReferenceImageStrictFormatValidationBlocksSecrets(t *testing.T) {
	// L3-03: 严禁把非图片文本文件或伪造魔数头静默当成 image/png 上传给上游模型
	dir := t.TempDir()
	wsDir := t.TempDir()

	secretFile := filepath.Join(wsDir, ".env")
	if err := os.WriteFile(secretFile, []byte("OPENAI_API_KEY=sk-secret-value\n"), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}
	fakePNG := filepath.Join(wsDir, "fake.png")
	if err := os.WriteFile(fakePNG, []byte("not really a png"), 0o600); err != nil {
		t.Fatalf("write fake.png: %v", err)
	}
	spoofMagic := filepath.Join(wsDir, "spoof.png")
	if err := os.WriteFile(spoofMagic, append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, []byte("PRIVATE KEY DATA")...), 0o600); err != nil {
		t.Fatalf("write spoof.png: %v", err)
	}
	validPNG := filepath.Join(wsDir, "valid.png")
	if err := os.WriteFile(validPNG, makeTestPNGBytes(t, 10, 20, 30), 0o600); err != nil {
		t.Fatalf("write valid.png: %v", err)
	}

	upstreamHits := 0
	imgB64 := base64.StdEncoding.EncodeToString(makeTestPNGBytes(t, 50, 150, 250))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits++
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{"b64_json": imgB64}}})
	}))
	defer srv.Close()

	st, err := NewStore(dir)
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	tool := NewTool(ToolHost{
		DataDir: dir,
		Store:   st,
		Client:  imgclient.NewClient(nil),
		ResolveModel: func(context.Context, string) (ModelEndpoint, error) {
			return ModelEndpoint{BaseURL: srv.URL, ModelID: "gpt-image-1"}, nil
		},
	})
	tc := &agent.ToolContext{SessionID: "sec-sess", CallID: "c1", Scope: workspace.Scope{CWD: wsDir}}

	for _, bad := range []string{".env", "fake.png", "spoof.png"} {
		out := tool.Execute(context.Background(), tc, json.RawMessage(`{"prompt":"edit","images":[`+strconvQuote(bad)+`]}`))
		if !out.IsError {
			t.Fatalf("expected non-image reference %q to be rejected", bad)
		}
	}
	if upstreamHits != 0 {
		t.Fatalf("rejected non-image files must never reach upstream API, hits=%d", upstreamHits)
	}

	// 合法工作区图片必须正常放行
	okOut := tool.Execute(context.Background(), tc, json.RawMessage(`{"prompt":"edit","images":["valid.png"]}`))
	if okOut.IsError || upstreamHits != 1 {
		t.Fatalf("valid workspace PNG should succeed: out=%+v hits=%d", okOut, upstreamHits)
	}
}

func strconvQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
