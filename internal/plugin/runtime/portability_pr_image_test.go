// portability_pr_image_test.go 验证 ops/image 在仓库外独立 Go 1.22.0 模块零源码改写编译后，
// 跑通进程内内置 v1.0.0、官方 Ed25519 签名 v1.1.0 真实 OS SandboxLauncher 沙箱接替（含 KV/MediaOps 无损衔接）、
// 第三方未授权密钥伪造 v2.0.0 拒载以及卸载市场包无损回落内置 v1.0.0 的完整双路径闭环。
package pluginruntime

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	stdimage "image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	opsimage "plume/internal/plugin/builtin/ops/image"
	pluginhost "plume/internal/plugin/host"
	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/runtime/capext"
	"plume/internal/plugin/runtime/capext/media"
	"plume/internal/ui/engines/pluginsurface"
)

const (
	portableImageOfficialKeyID   = "plume-official-image-k1"
	portableImageThirdPartyKeyID = "third-party-image-k1"
	portableSpoofImageID         = "plume.spoof-image"
)

type portabilityTempMediaOps struct {
	rootDir string

	mu     sync.Mutex
	seq    int
	clock  int64
	metaBy map[string]media.MediaMetaItem
}

var (
	_ media.MediaOps     = (*portabilityTempMediaOps)(nil)
	_ media.MediaMetaOps = (*portabilityTempMediaOps)(nil)
)

func newPortabilityTempMediaOps(rootDir string) *portabilityTempMediaOps {
	return &portabilityTempMediaOps{
		rootDir: rootDir,
		clock:   1_765_600_000,
		metaBy:  make(map[string]media.MediaMetaItem),
	}
}

func (m *portabilityTempMediaOps) Save(_ context.Context, sessionID, mimeType string, data []byte) (string, error) {
	targetSID, err := media.AuthorizeMediaSession(sessionID, sessionID)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(m.rootDir, targetSID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}

	m.mu.Lock()
	m.seq++
	m.clock++
	fileName := fmt.Sprintf("img-%03d.png", m.seq)
	updatedAt := m.clock
	m.mu.Unlock()

	diskPath := filepath.Join(dir, fileName)
	if err := os.WriteFile(diskPath, data, 0o600); err != nil {
		return "", err
	}

	w, h := 0, 0
	if cfg, _, decErr := stdimage.DecodeConfig(bytes.NewReader(data)); decErr == nil {
		w, h = cfg.Width, cfg.Height
	}
	ref := "media://" + targetSID + "/" + fileName

	m.mu.Lock()
	m.metaBy[ref] = media.MediaMetaItem{
		MediaRef:      ref,
		ThumbRef:      ref,
		SessionID:     targetSID,
		MIME:          mimeType,
		Size:          int64(len(data)),
		Width:         w,
		Height:        h,
		UpdatedAtUnix: updatedAt,
	}
	m.mu.Unlock()
	return ref, nil
}

func (m *portabilityTempMediaOps) Read(_ context.Context, sessionID, mediaRef string) (string, []byte, error) {
	targetSID, fileName, err := media.ValidateAuthorizedMediaRef(sessionID, mediaRef)
	if err != nil {
		return "", nil, err
	}
	raw, err := os.ReadFile(filepath.Join(m.rootDir, targetSID, fileName))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil, pluginapi.NewError(pluginapi.CodeNotFound, "media object not found")
		}
		return "", nil, err
	}
	return "image/png", raw, nil
}

func (m *portabilityTempMediaOps) List(_ context.Context, sessionID string) ([]string, error) {
	targetSID, err := media.AuthorizeMediaSession(sessionID, sessionID)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(filepath.Join(m.rootDir, targetSID))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		out = append(out, "media://"+targetSID+"/"+entry.Name())
	}
	return out, nil
}

func (m *portabilityTempMediaOps) ListMeta(_ context.Context, sessionID string) ([]media.MediaMetaItem, error) {
	refs, err := m.List(context.Background(), sessionID)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]media.MediaMetaItem, 0, len(refs))
	for _, ref := range refs {
		if item, ok := m.metaBy[ref]; ok {
			out = append(out, item)
		}
	}
	return out, nil
}

func (m *portabilityTempMediaOps) diskPathForRef(mediaRef string) string {
	rest := strings.TrimPrefix(strings.TrimSpace(mediaRef), "media://")
	return filepath.Join(m.rootDir, filepath.FromSlash(rest))
}

type portabilityImageModelOps struct {
	media *portabilityTempMediaOps

	mu    sync.Mutex
	calls []media.ModelImageRequest
	dims  [][2]int
}

var _ capext.ModelOps = (*portabilityImageModelOps)(nil)

func newPortabilityImageModelOps(media *portabilityTempMediaOps) *portabilityImageModelOps {
	return &portabilityImageModelOps{
		media: media,
		dims:  [][2]int{{24, 16}, {32, 24}, {40, 20}, {28, 28}},
	}
}

func (m *portabilityImageModelOps) Complete(context.Context, capext.ModelCompleteRequest) (capext.ModelCompleteResponse, error) {
	return capext.ModelCompleteResponse{}, pluginapi.NewError(pluginapi.CodeUnsupported, "complete unused")
}

func (m *portabilityImageModelOps) ScanUsage(context.Context, capext.UsageScanRequest) (json.RawMessage, error) {
	return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "usage scan unused")
}

func (m *portabilityImageModelOps) GenerateImage(ctx context.Context, req media.ModelImageRequest) (media.ModelImageResponse, error) {
	m.mu.Lock()
	idx := len(m.calls)
	m.calls = append(m.calls, req)
	dim := m.dims[idx%len(m.dims)]
	m.mu.Unlock()

	sid := strings.TrimSpace(req.SessionID)
	if sid == "" {
		sid = media.MediaNamespaceImageGen
	}
	pngBytes, err := encodeSolidPNG(dim[0], dim[1], color.NRGBA{
		R: uint8((40 + idx*55) % 255),
		G: uint8((120 + idx*35) % 255),
		B: uint8((200 + idx*25) % 255),
		A: 255,
	})
	if err != nil {
		return media.ModelImageResponse{}, err
	}
	savedRef, err := m.media.Save(ctx, sid, "image/png", pngBytes)
	if err != nil {
		return media.ModelImageResponse{}, err
	}
	// 故意将返回宽高置 0，强制 ops/image 通过真实 media.rw/read 回读磁盘 PNG 字节并校验魔数与像素尺寸。
	return media.ModelImageResponse{
		Images: []media.ImageResult{{
			Ref:     savedRef,
			MIME:    "image/png",
			Caption: "revised: " + req.Prompt,
		}},
	}, nil
}

func encodeSolidPNG(w, h int, c color.NRGBA) ([]byte, error) {
	img := stdimage.NewNRGBA(stdimage.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func invokeMountedUIRPCJSON[Req any, Resp interface{ Validate() error }](
	t *testing.T,
	ctx context.Context,
	rt *Runtime,
	pluginID, gen string,
	seq uint64,
	surfaceID, sessionID, method string,
	req Req,
) Resp {
	t.Helper()
	rawArgs, err := json.Marshal(req)
	e2eMust(t, err, "marshal ui.rpc args "+method)
	rpcResp, err := rt.InvokeUIRPC(ctx, pluginID, gen, seq, pluginapi.UIRPCRequest{
		SurfaceID: surfaceID,
		SessionID: sessionID,
		Method:    method,
		Args:      rawArgs,
	})
	e2eMust(t, err, "InvokeUIRPC "+pluginID+" "+method)

	var out Resp
	e2eMust(t, json.Unmarshal(rpcResp.Result, &out), "unmarshal ui.rpc response "+method)
	e2eMust(t, out.Validate(), "validate ui.rpc response "+method)
	return out
}

func invokeUIRPCJSON[Req any, Resp interface{ Validate() error }](
	t *testing.T,
	ctx context.Context,
	rt *Runtime,
	pluginID, surfaceID, sessionID, method string,
	req Req,
) Resp {
	t.Helper()
	rawArgs, err := json.Marshal(req)
	e2eMust(t, err, "marshal ui.rpc args "+method)
	gen, seq := ensureTestSurfaceMounted(t, ctx, rt, pluginID, surfaceID, sessionID, method)
	rpcResp, err := rt.InvokeUIRPC(ctx, pluginID, gen, seq, pluginapi.UIRPCRequest{
		SurfaceID: surfaceID,
		SessionID: sessionID,
		Method:    method,
		Args:      rawArgs,
	})
	e2eMust(t, err, "InvokeUIRPC "+pluginID+" "+method)

	var out Resp
	e2eMust(t, json.Unmarshal(rpcResp.Result, &out), "unmarshal ui.rpc response "+method)
	e2eMust(t, out.Validate(), "validate ui.rpc response "+method)
	return out
}

func assertNoSecretLeak(t *testing.T, label, text, secret string) {
	t.Helper()
	if strings.Contains(text, secret) {
		t.Fatalf("%s leaked plaintext secret token", label)
	}
}

// stripExternalEmptyMountableSlots 按依赖成对剔除尚未提供隔离 HTML 入口的第一层可挂载槽位及绑定其 pageId 的专属 page_sidebar，
// 满足外置清单 ParseManifest 的无入口拒载门禁并避免残留孤立 page_sidebar 触发 unknown pageId。
func stripExternalEmptyMountableSlots(m pluginapi.Manifest) pluginapi.Manifest {
	removedPages := make(map[string]bool)
	for _, sl := range m.UISlots {
		if sl.Kind == pluginapi.UISlotPage && pluginapi.IsMountableViewSlot(sl.Kind) && strings.TrimSpace(sl.Entry) == "" {
			removedPages[sl.ID] = true
		}
	}
	kept := make([]pluginapi.UISlotDecl, 0, len(m.UISlots))
	for _, sl := range m.UISlots {
		if pluginapi.IsMountableViewSlot(sl.Kind) && strings.TrimSpace(sl.Entry) == "" {
			continue
		}
		if sl.Kind == pluginapi.UISlotPageSidebar && removedPages[sl.PageID] {
			continue
		}
		kept = append(kept, sl)
	}
	m.UISlots = kept
	return m
}

// assertExternalEmptyEntryPageRejected 验证外置包保留空入口第一层大页槽位会被 ParseManifest 与 RefreshAndSync 严格拒载，
// 且若只删 page 不成对删 page_sidebar 会触发 unknown pageId 校验失败。
func assertExternalEmptyEntryPageRejected(
	t *testing.T,
	ctx context.Context,
	rt *Runtime,
	pluginsDir string,
	rawManifest pluginapi.Manifest,
	binBytes []byte,
	binSHA string,
	keyID string,
	priv ed25519.PrivateKey,
) {
	t.Helper()
	// 若清单同时声明空入口 page 与绑定其 pageId 的 page_sidebar，仅删 page 不删 page_sidebar 必须触发 unknown pageId。
	hasPairedSidebar := false
	onlyPageStripped := rawManifest
	onlyPageStripped.UISlots = nil
	for _, sl := range rawManifest.UISlots {
		if sl.Kind == pluginapi.UISlotPage && strings.TrimSpace(sl.Entry) == "" {
			continue
		}
		if sl.Kind == pluginapi.UISlotPageSidebar {
			hasPairedSidebar = true
		}
		onlyPageStripped.UISlots = append(onlyPageStripped.UISlots, sl)
	}
	if hasPairedSidebar {
		onlyPageStripped.Artifacts = map[string]pluginapi.Artifact{
			pluginhost.CurrentPlatform(): {
				Path:   "bin/" + pluginhost.CurrentPlatform() + "/plugin" + e2eExeExt(),
				SHA256: binSHA,
				Size:   int64(len(binBytes)),
			},
		}
		if err := onlyPageStripped.Validate(); err == nil || !strings.Contains(err.Error(), "unknown pageId") {
			t.Fatalf("expected unknown pageId when stripping page without paired page_sidebar for %s, got err=%v", rawManifest.ID, err)
		}
	}

	// 外置清单直接保留空入口 UISlotPage 时，ParseManifest 必须拒绝（requires html entry），
	// 且落盘签名后经 RefreshAndSync 严禁以启用/就绪态加载或拉起任何外部子进程。
	pluginDir := installOfficialSignedPlumePlugin(t, pluginsDir, rawManifest, binBytes, binSHA, nil, keyID, priv)
	t.Cleanup(func() { _ = os.RemoveAll(pluginDir) })

	rawBytes, err := os.ReadFile(filepath.Join(pluginDir, "manifest.json"))
	e2eMust(t, err, "read rejected manifest.json "+rawManifest.ID)
	if _, parseErr := pluginapi.ParseManifest(rawBytes); parseErr == nil || !strings.Contains(parseErr.Error(), "requires html entry") {
		t.Fatalf("ParseManifest must reject external empty-entry mountable slot for %s, got err=%v", rawManifest.ID, parseErr)
	}

	e2eMust(t, rt.RefreshAndSync(ctx), "RefreshAndSync with external empty-entry page "+rawManifest.ID)
	if entry, found := e2eFindEntry(rt, rawManifest.ID); found {
		if entry.Status == pluginhost.StatusEnabled && entry.Phase == pluginhost.PhaseReady {
			t.Fatalf("external empty-entry page plugin %s must never become enabled+ready: %+v", rawManifest.ID, entry)
		}
	}
	if pid, running := rt.Host().RunningPID(rawManifest.ID); running || pid != 0 {
		t.Fatalf("external empty-entry page plugin %s must never launch subprocess, got running=%v pid=%d", rawManifest.ID, running, pid)
	}
	e2eMust(t, os.RemoveAll(pluginDir), "cleanup rejected empty-entry plugin "+rawManifest.ID)
	e2eMust(t, rt.RefreshAndSync(ctx), "RefreshAndSync after cleaning rejected plugin "+rawManifest.ID)
}

func runImageGenerateTool(
	t *testing.T,
	ctx context.Context,
	rt *Runtime,
	agentReg *agent.Registry,
	mediaOps *portabilityTempMediaOps,
	sessID, workDir, callID string,
	args map[string]any,
	wantW, wantH int,
) (opsimage.ToolOutputDetails, string) {
	t.Helper()
	toolName := opsimage.PluginID + "/" + opsimage.ToolName
	imgTool, ok := agentReg.LookupFor(sessID, toolName, rt.ToolFilter())
	if !ok {
		t.Fatalf("expected %s active in agent.Registry", toolName)
	}
	rawArgs, err := json.Marshal(args)
	e2eMust(t, err, "marshal image_generate args")

	var progressMu sync.Mutex
	var progressBuf strings.Builder
	out := imgTool.Execute(ctx, &agent.ToolContext{
		CallID:     callID,
		SessionID:  sessID,
		IsTopLevel: true,
		Scope:      workspace.Scope{CWD: workDir},
		OnOutput: func(chunk string) {
			progressMu.Lock()
			progressBuf.WriteString(chunk)
			progressMu.Unlock()
		},
	}, rawArgs)
	if out.IsError {
		t.Fatalf("image_generate (%s) returned error: %+v", callID, out)
	}

	var det opsimage.ToolOutputDetails
	e2eMust(t, json.Unmarshal(out.Details, &det), "unmarshal image_generate ToolOutputDetails")
	if len(det.Records) != 1 || len(det.MediaRefs) != 1 {
		t.Fatalf("expected 1 generated image record/ref for %s, got %+v", callID, det)
	}
	rec := det.Records[0]
	if rec.Width != wantW || rec.Height != wantH {
		t.Fatalf("expected probed PNG dimensions %dx%d for %s, got %dx%d", wantW, wantH, callID, rec.Width, rec.Height)
	}
	if _, statErr := os.Stat(mediaOps.diskPathForRef(det.MediaRefs[0])); statErr != nil {
		t.Fatalf("generated PNG missing on disk for %s (%s): %v", callID, det.MediaRefs[0], statErr)
	}

	progressMu.Lock()
	progressLog := progressBuf.String()
	progressMu.Unlock()
	for _, stage := range []string{`"stage":"generating"`, `"stage":"saving"`, `"stage":"completed"`} {
		if !strings.Contains(progressLog, stage) {
			t.Fatalf("image_generate (%s) missing streaming progress %s:\n%s", callID, stage, progressLog)
		}
	}
	if lastProg, ok := opsimage.LastProgressPayload(progressLog); !ok || lastProg.Stage != "completed" {
		t.Fatalf("image_generate (%s) LastProgressPayload = (%+v, %v), want completed", callID, lastProg, ok)
	}
	return det, progressLog
}

func assertMediaOpsCrossSessionIsolation(
	t *testing.T,
	ctx context.Context,
	rt *Runtime,
	mainSessID, otherSessID, targetMediaRef string,
) {
	t.Helper()

	listRaw, err := rt.InvokeCapability(ctx, opsimage.PluginID, pluginapi.CapMediaRW, "list", mainSessID, json.RawMessage(`{}`))
	e2eMust(t, err, "CapMediaRW list for main session")
	var listResp struct {
		Items []string `json:"items"`
		Total int      `json:"total"`
	}
	e2eMust(t, json.Unmarshal(listRaw, &listResp), "decode media.rw list")
	if listResp.Total < 2 || !slices.Contains(listResp.Items, targetMediaRef) {
		t.Fatalf("expected media.rw list to include %s (total>=2), got %+v", targetMediaRef, listResp)
	}

	metaRaw, err := rt.InvokeCapability(ctx, opsimage.PluginID, pluginapi.CapMediaRW, "list_meta", mainSessID, json.RawMessage(`{}`))
	e2eMust(t, err, "CapMediaRW list_meta for main session")
	var metaResp pluginapi.MediaListMetaResponse
	e2eMust(t, json.Unmarshal(metaRaw, &metaResp), "decode media.rw list_meta")
	if metaResp.Total < 2 || len(metaResp.Items) < 2 {
		t.Fatalf("expected >=2 items in media.rw list_meta, got %+v", metaResp)
	}
	for _, it := range metaResp.Items {
		if it.Width <= 0 || it.Height <= 0 || it.Size <= 0 {
			t.Fatalf("expected real disk dimensions/size in list_meta item, got %+v", it)
		}
	}

	// 同会话读取必须放行且返回真实 PNG 字节，跨会话读取必须严格返回 CodePermissionDenied。
	readPayload, err := json.Marshal(map[string]string{"mediaRef": targetMediaRef})
	e2eMust(t, err, "marshal media.rw read payload")
	okReadRaw, err := rt.InvokeCapability(ctx, opsimage.PluginID, pluginapi.CapMediaRW, "read", mainSessID, readPayload)
	e2eMust(t, err, "same-session CapMediaRW read")
	var okReadResp struct {
		MIME       string `json:"mime"`
		DataBase64 string `json:"dataBase64"`
		Size       int    `json:"size"`
	}
	e2eMust(t, json.Unmarshal(okReadRaw, &okReadResp), "decode same-session media.rw read")
	if okReadResp.MIME != "image/png" || okReadResp.Size <= 0 || okReadResp.DataBase64 == "" {
		t.Fatalf("unexpected same-session media.rw read response: %+v", okReadResp)
	}

	if _, err := rt.InvokeCapability(ctx, opsimage.PluginID, pluginapi.CapMediaRW, "read", otherSessID, readPayload); err == nil {
		t.Fatalf("cross-session media.rw read of %s from %s must fail", targetMediaRef, otherSessID)
	} else {
		var perr *pluginapi.Error
		if !errors.As(err, &perr) || perr.Code != pluginapi.CodePermissionDenied {
			t.Fatalf("expected CodePermissionDenied on cross-session media read, got %v", err)
		}
	}

	listOtherPayload, err := json.Marshal(map[string]string{"sessionId": mainSessID})
	e2eMust(t, err, "marshal cross-session list_meta payload")
	if _, err := rt.InvokeCapability(ctx, opsimage.PluginID, pluginapi.CapMediaRW, "list_meta", otherSessID, listOtherPayload); err == nil {
		t.Fatalf("cross-session media.rw list_meta for %s from %s must fail", mainSessID, otherSessID)
	} else {
		var perr *pluginapi.Error
		if !errors.As(err, &perr) || perr.Code != pluginapi.CodePermissionDenied {
			t.Fatalf("expected CodePermissionDenied on cross-session list_meta, got %v", err)
		}
	}
}

func assertLineageEdgePresent(t *testing.T, edges []pluginapi.MediaGalleryLineageEdge, parentID, childID, wantRel string) {
	t.Helper()
	for _, e := range edges {
		if e.ParentID == parentID && e.ChildID == childID && e.Relation == wantRel {
			return
		}
	}
	t.Fatalf("missing expected lineage edge %s -> %s (%s) in %+v", parentID, childID, wantRel, edges)
}

func assertImageStartPanePublished(
	t *testing.T,
	surfMu *sync.Mutex,
	surfState *pluginsurface.State,
	sessID, wantGenerationNot, label string,
) string {
	t.Helper()
	var matchedGen string
	e2eWaitUntil(t, 5*time.Second, label+" plume.image StartPaneItem published", func() bool {
		surfMu.Lock()
		defer surfMu.Unlock()
		for _, item := range surfState.StartPaneItems(sessID) {
			if item.Owner != opsimage.PluginID ||
				item.Kind != "image" ||
				item.TargetSlotID != "gallery" ||
				item.TargetSessionID != sessID {
				continue
			}
			if wantGenerationNot != "" && item.Generation == wantGenerationNot {
				continue
			}
			matchedGen = item.Generation
			return true
		}
		return false
	})
	return matchedGen
}

func TestPortabilityImage(t *testing.T) {
	t.Setenv(pluginapi.EnvPluginLocale, "")
	ctx := context.Background()
	repoRoot := portabilityRepoRoot(t)

	// 1. 仓库外独立 Go 1.22.0 模块零源码改写编译 image@1.1.0。
	imageMainSrc := `package main

import (
	"context"
	"os"

	"example.com/portable-image/image"
	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func main() {
	srv, _ := image.NewServer(pluginapi.Identity{
		ID:      "plume.image",
		Version: "1.1.0",
		API:     pluginapi.V2_2Range,
	})
	if err := srv.Run(context.Background()); err != nil {
		os.Exit(1)
	}
}
`
	imageBin, imageSHA := buildOutOfRepoPortablePlugin(
		t,
		repoRoot,
		"example.com/portable-image",
		"image",
		"internal/plugin/builtin/ops/image",
		imageMainSrc,
	)

	// 2. 装配隔离 DataDir、真实 session.Store、临时 MediaOps 与 Mock ModelOps。
	dataDir := e2eEvalDir(t.TempDir())
	pluginsDir := filepath.Join(dataDir, "plugins")
	stagingDir := filepath.Join(dataDir, ".plugin-staging")
	workDir := e2eEvalDir(t.TempDir())
	mediaRoot := e2eEvalDir(t.TempDir())

	sessStore, err := session.Open(ctx, filepath.Join(dataDir, "sessions.db"))
	e2eMust(t, err, "open session store")
	t.Cleanup(func() { _ = sessStore.Close() })

	mainSess, err := sessStore.CreateWithOptions(ctx, session.CreateOptions{
		ProjectID: "proj-image",
		CWD:       workDir,
		Title:     "Image Portability Session",
	})
	e2eMust(t, err, "create main session")
	e2eMust(t, sessStore.Append(ctx, mainSess.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: "Generate a sunset lighthouse poster for release notes"}},
	}), "append main session user prompt")

	otherSess, err := sessStore.CreateWithOptions(ctx, session.CreateOptions{
		ProjectID: "proj-image-isolated",
		CWD:       e2eEvalDir(t.TempDir()),
		Title:     "Other Isolated Session",
	})
	e2eMust(t, err, "create isolated other session")

	mediaOps := newPortabilityTempMediaOps(mediaRoot)
	modelOps := newPortabilityImageModelOps(mediaOps)

	policy, officialPriv := newOfficialPlumeTrustPolicy(t, portableImageOfficialKeyID, []string{"plume.", "com.plumeai."})
	thirdPartyPriv := addThirdPartyTrustKey(t, &policy, portableImageThirdPartyKeyID, []string{"plume.", "thirdparty."})

	// 预装未授权第三方密钥签名的独立伪造包 plume.spoof-image@2.0.0，验证零越权加载。
	_, spoofManifest := opsimage.NewServer(pluginapi.Identity{
		ID:      portableSpoofImageID,
		Version: "2.0.0",
		API:     pluginapi.V2_2Range,
	})
	spoofManifest = stripExternalEmptyMountableSlots(spoofManifest)
	installOfficialSignedPlumePlugin(t, pluginsDir, spoofManifest, imageBin, imageSHA, nil, portableImageThirdPartyKeyID, thirdPartyPriv)

	sandboxLauncher := newRealSandboxLauncher(t)
	var surfMu sync.Mutex
	surfState := pluginsurface.NewState(nil)
	rt := NewWithConfig(pluginhost.Config{
		DataDir:    dataDir,
		StagingDir: stagingDir,
		PluginRoots: []pluginhost.PluginRoot{
			{Origin: pluginhost.OriginMarket, Dir: pluginsDir},
		},
		Launcher:        sandboxLauncher,
		TrustPolicy:     policy,
		CapabilityQuota: capgate.QuotaConfig{MaxRequests: 500, Window: time.Minute},
	}, func(fn func()) {
		surfMu.Lock()
		defer surfMu.Unlock()
		fn()
	})
	t.Cleanup(func() {
		_ = rt.Close(context.Background())
		sandboxLauncher.assertZeroResidual(t)
	})
	rt.Attach(surfState.SetSurfaces)

	agentReg := agent.NewRegistry()
	rt.BindAgent(agentReg)
	rt.BindExtendedCapabilities(capext.Deps{
		Store:    sessStore,
		ModelOps: modelOps,
		MediaOps: mediaOps,
		DataDir:  dataDir,
	})

	builtinImgManifest, builtinImgRun := opsimage.ContractSpec(pluginapi.Identity{
		ID:      opsimage.PluginID,
		Version: "1.0.0",
		API:     pluginapi.V2_2Range,
	})
	e2eMust(t, rt.RegisterBuiltinContractPlugin(BuiltinContractSpec{
		Manifest:  builtinImgManifest,
		RunStream: builtinImgRun,
	}), "register builtin plume.image@1.0.0")

	e2eMust(t, rt.RefreshAndSync(ctx), "initial RefreshAndSync")

	var (
		builtinImgGen string
		parentID      string
		parentRef     string
		childID       string
		childRef      string
		annot1ID      string
		grandchildID  string
		annot2ID      string
	)

	// 路径 A：进程内 OriginBuiltin v1.0.0 全量业务闭环。
	if !t.Run("PathA_BuiltinInProcess_v1_0_0", func(t *testing.T) {
		assertForgedBuiltinNamespaceRejected(t, rt, portableSpoofImageID)
		if _, leaked := agentReg.LookupFor(mainSess.ID, portableSpoofImageID+"/"+opsimage.ToolName, rt.ToolFilter()); leaked {
			t.Fatalf("forged %s must never register tools in agent.Registry", portableSpoofImageID)
		}

		assertCatalogPhaseReady(t, rt, opsimage.PluginID, pluginhost.OriginBuiltin)
		if stats := rt.Host().Stats(); stats.RunningProcs != 0 {
			t.Fatalf("builtin v1.0.0 must run in-process with 0 external procs, got %+v", stats)
		}
		if procPID, running := rt.Host().RunningPID(opsimage.PluginID); !running || procPID != 0 {
			t.Fatalf("builtin %s expected running=true pid=0, got running=%v pid=%d", opsimage.PluginID, running, procPID)
		}

		// plume.image：父图生成 -> 引用 #1 生成子图 -> 流式进度 -> StartPaneItem -> MediaOps 跨会话隔离 -> 画廊谱系与标注。
		parentDet, _ := runImageGenerateTool(t, ctx, rt, agentReg, mediaOps, mainSess.ID, workDir, "call-img-parent-builtin", map[string]any{
			"prompt":       "Golden sunset over a coastal lighthouse",
			"aspect_ratio": "4:3",
			"model":        "mock-img-v1",
		}, 24, 16)
		parentID = parentDet.Records[0].ID
		parentRef = parentDet.MediaRefs[0]

		childDet, childProgress := runImageGenerateTool(t, ctx, rt, agentReg, mediaOps, mainSess.ID, workDir, "call-img-child-builtin", map[string]any{
			"prompt": "Add storm clouds and dramatic lightning to the lighthouse",
			"images": []string{"#1"},
			"model":  "mock-img-v1",
		}, 32, 24)
		if !childDet.Edit || childDet.Records[0].ParentImageID != parentID || !slices.Contains(childDet.SourceMedias, parentRef) {
			t.Fatalf("expected child image lineage pointing to parent (%s / %s), got %+v", parentID, parentRef, childDet)
		}
		if !strings.Contains(childProgress, `"edit":true`) {
			t.Fatalf("expected child image streaming progress to report edit=true:\n%s", childProgress)
		}
		childID = childDet.Records[0].ID
		childRef = childDet.MediaRefs[0]

		builtinImgGen = assertImageStartPanePublished(t, &surfMu, surfState, mainSess.ID, "", "PathA_Builtin")
		assertMediaOpsCrossSessionIsolation(t, ctx, rt, mainSess.ID, otherSess.ID, parentRef)

		_, imgMountGen, err := rt.MountUI(ctx, opsimage.PluginID, pluginapi.UIMountRequest{
			Kind:      pluginapi.UISlotPage,
			SurfaceID: "gallery",
			SlotID:    "gallery",
			SessionID: mainSess.ID,
			MountSeq:  1,
		})
		e2eMust(t, err, "mount builtin image gallery page")

		galList := invokeMountedUIRPCJSON[pluginapi.MediaGalleryListRequest, pluginapi.MediaGalleryListResponse](
			t, ctx, rt, opsimage.PluginID, imgMountGen, 1, "gallery", mainSess.ID, pluginapi.MediaGalleryRPCList,
			pluginapi.MediaGalleryListRequest{SessionID: mainSess.ID, Limit: 10},
		)
		if galList.Total != 2 || len(galList.Items) != 2 || galList.EmptyLibrary {
			t.Fatalf("unexpected builtin media_gallery.list: %+v", galList)
		}
		if galList.Items[0].ID != childID || galList.Items[1].ID != parentID {
			t.Fatalf("expected newest-first [child, parent], got [%s, %s]", galList.Items[0].ID, galList.Items[1].ID)
		}

		galDet := invokeMountedUIRPCJSON[pluginapi.MediaGalleryDetailRequest, pluginapi.MediaGalleryDetailResponse](
			t, ctx, rt, opsimage.PluginID, imgMountGen, 1, "gallery", mainSess.ID, pluginapi.MediaGalleryRPCDetail,
			pluginapi.MediaGalleryDetailRequest{ItemID: childID},
		)
		if len(galDet.Family) != 2 {
			t.Fatalf("expected 2-node parent-child lineage family, got %d: %+v", len(galDet.Family), galDet.Family)
		}
		assertLineageEdgePresent(t, galDet.Edges, parentID, childID, "edit")

		attachRes := invokeMountedUIRPCJSON[pluginapi.MediaGalleryActionRequest, pluginapi.MediaGalleryActionResponse](
			t, ctx, rt, opsimage.PluginID, imgMountGen, 1, "gallery", mainSess.ID, pluginapi.MediaGalleryRPCAction,
			pluginapi.MediaGalleryActionRequest{ItemID: childID, ActionID: "attach"},
		)
		if !attachRes.OK || len(attachRes.AttachMediaRefs) != 1 || attachRes.AttachMediaRefs[0] != childRef {
			t.Fatalf("unexpected attach action response: %+v", attachRes)
		}
		validatedRefs, valErr := media.ValidateAttachMediaRefs(mainSess.ID, attachRes.AttachMediaRefs, 0)
		e2eMust(t, valErr, "ValidateAttachMediaRefs for builtin attach")
		if len(validatedRefs) != 1 || validatedRefs[0] != childRef {
			t.Fatalf("unexpected validated attach refs: %v", validatedRefs)
		}

		annotPNG, err := encodeSolidPNG(20, 14, color.NRGBA{R: 250, G: 80, B: 60, A: 255})
		e2eMust(t, err, "encode annotation 1 png")
		annotRef, err := mediaOps.Save(ctx, media.MediaNamespaceImageGen, "image/png", annotPNG)
		e2eMust(t, err, "save annotation 1 png")

		annotRes := invokeMountedUIRPCJSON[pluginapi.MediaGalleryActionRequest, pluginapi.MediaGalleryActionResponse](
			t, ctx, rt, opsimage.PluginID, imgMountGen, 1, "gallery", mainSess.ID, pluginapi.MediaGalleryRPCAction,
			pluginapi.MediaGalleryActionRequest{
				ItemID:   childID,
				ActionID: "record_annotation",
				Params: map[string]string{
					"mediaRef":  annotRef,
					"sessionId": mainSess.ID,
					"askText":   "Highlight lighthouse beacon",
				},
			},
		)
		if !annotRes.OK || !annotRes.Refresh || annotRes.SelectItemID == "" {
			t.Fatalf("unexpected record_annotation response: %+v", annotRes)
		}
		annot1ID = annotRes.SelectItemID

		galDetAfterAnnot := invokeMountedUIRPCJSON[pluginapi.MediaGalleryDetailRequest, pluginapi.MediaGalleryDetailResponse](
			t, ctx, rt, opsimage.PluginID, imgMountGen, 1, "gallery", mainSess.ID, pluginapi.MediaGalleryRPCDetail,
			pluginapi.MediaGalleryDetailRequest{ItemID: childID},
		)
		if len(galDetAfterAnnot.Family) != 3 {
			t.Fatalf("expected 3-node lineage family after annotation, got %d", len(galDetAfterAnnot.Family))
		}
		assertLineageEdgePresent(t, galDetAfterAnnot.Edges, parentID, childID, "edit")
		assertLineageEdgePresent(t, galDetAfterAnnot.Edges, childID, annot1ID, "annotation")
	}) {
		return
	}

	// 构造官方签名 v1.1.0 清单：仓外打包夹具剔除空入口大页，同时在下方反例验证未剔除时必拒载。
	_, rawOfficialImgV11 := opsimage.NewServer(pluginapi.Identity{
		ID:      opsimage.PluginID,
		Version: "1.1.0",
		API:     pluginapi.V2_2Range,
	})
	officialImgV11 := stripExternalEmptyMountableSlots(rawOfficialImgV11)

	// 外置无入口大页拒载反例：保留空入口 page 必须被严格拦截。
	if !t.Run("Security_ExternalEmptyEntryPageRejected", func(t *testing.T) {
		_, rejectImg := opsimage.NewServer(pluginapi.Identity{
			ID:      "com.plumeai.reject-empty-image",
			Version: "1.1.0",
			API:     pluginapi.V2_2Range,
		})
		assertExternalEmptyEntryPageRejected(t, ctx, rt, pluginsDir, rejectImg, imageBin, imageSHA, portableImageOfficialKeyID, officialPriv)
	}) {
		return
	}

	// 路径 B：官方 Ed25519 签名 v1.1.0 真实 OS SandboxLauncher 子进程接替，验证 KV / MediaOps 无损衔接。
	if !t.Run("PathB_OfficialSignedSandbox_v1_1_0", func(t *testing.T) {
		installOfficialSignedPlumePlugin(t, pluginsDir, officialImgV11, imageBin, imageSHA, nil, portableImageOfficialKeyID, officialPriv)

		e2eMust(t, rt.RefreshAndSync(ctx), "RefreshAndSync for official v1.1.0 supersede")
		imgPID := assertOfficialMarketSupersedesBuiltin(t, rt, opsimage.PluginID, "1.1.0")
		if imgPID <= 0 {
			t.Fatalf("expected positive OS sandbox subprocess PID for image, got=%d", imgPID)
		}

		// 核验外置市场包目录已剔除无入口大页与工具卡，仅保留轻槽位声明。
		if imgSnap, ok := findCatalogSnapshotEntry(rt, opsimage.PluginID); ok {
			for _, sl := range imgSnap.UISlots {
				if sl.ID == "gallery" || sl.ID == "image-card" {
					t.Fatalf("external market image must strip empty-entry page & tool_card, got %+v", imgSnap.UISlots)
				}
			}
		}

		// 核验沙箱 v1.1.0 plume.image 挂载保留的 start-image 轻槽位后无损承接既有 3 节点谱系，并继续引用 #1 生成孙图与第二条标注。
		_, marketImgGen, err := rt.MountUI(ctx, opsimage.PluginID, pluginapi.UIMountRequest{
			Kind:      pluginapi.UISlotStartPaneItem,
			SurfaceID: "start-image",
			SlotID:    "start-image",
			SessionID: mainSess.ID,
			MountSeq:  1,
		})
		e2eMust(t, err, "mount market v1.1.0 image start-image slot")

		preDetail := invokeMountedUIRPCJSON[pluginapi.MediaGalleryDetailRequest, pluginapi.MediaGalleryDetailResponse](
			t, ctx, rt, opsimage.PluginID, marketImgGen, 1, "start-image", mainSess.ID, pluginapi.MediaGalleryRPCDetail,
			pluginapi.MediaGalleryDetailRequest{ItemID: childID},
		)
		if len(preDetail.Family) != 3 {
			t.Fatalf("sandbox v1.1.0 must preserve prior 3-node lineage from KV, got %d", len(preDetail.Family))
		}
		assertLineageEdgePresent(t, preDetail.Edges, parentID, childID, "edit")
		assertLineageEdgePresent(t, preDetail.Edges, childID, annot1ID, "annotation")

		grandDet, grandProgress := runImageGenerateTool(t, ctx, rt, agentReg, mediaOps, mainSess.ID, workDir, "call-img-grandchild-sandbox", map[string]any{
			"prompt": "Refine reflections on the waves under the stormy lighthouse",
			"images": []string{"#1"},
			"model":  "mock-img-v1",
		}, 40, 20)
		if !grandDet.Edit || grandDet.Records[0].ParentImageID != childID || !slices.Contains(grandDet.SourceMedias, childRef) {
			t.Fatalf("expected sandbox grandchild image to reference child (%s / %s), got %+v", childID, childRef, grandDet)
		}
		if !strings.Contains(grandProgress, `"edit":true`) {
			t.Fatalf("expected sandbox grandchild streaming progress edit=true:\n%s", grandProgress)
		}
		grandchildID = grandDet.Records[0].ID
		grandRef := grandDet.MediaRefs[0]

		assertImageStartPanePublished(t, &surfMu, surfState, mainSess.ID, builtinImgGen, "PathB_Sandbox_v1_1_0")

		sandboxGalList := invokeMountedUIRPCJSON[pluginapi.MediaGalleryListRequest, pluginapi.MediaGalleryListResponse](
			t, ctx, rt, opsimage.PluginID, marketImgGen, 1, "start-image", mainSess.ID, pluginapi.MediaGalleryRPCList,
			pluginapi.MediaGalleryListRequest{SessionID: mainSess.ID, Limit: 10},
		)
		if sandboxGalList.Total != 3 || len(sandboxGalList.Items) != 3 || sandboxGalList.Items[0].ID != grandchildID {
			t.Fatalf("unexpected sandbox media_gallery.list after grandchild gen: %+v", sandboxGalList)
		}

		attachRes := invokeMountedUIRPCJSON[pluginapi.MediaGalleryActionRequest, pluginapi.MediaGalleryActionResponse](
			t, ctx, rt, opsimage.PluginID, marketImgGen, 1, "start-image", mainSess.ID, pluginapi.MediaGalleryRPCAction,
			pluginapi.MediaGalleryActionRequest{ItemID: grandchildID, ActionID: "attach"},
		)
		if !attachRes.OK || len(attachRes.AttachMediaRefs) != 1 || attachRes.AttachMediaRefs[0] != grandRef {
			t.Fatalf("unexpected sandbox attach response: %+v", attachRes)
		}
		if _, err := media.ValidateAttachMediaRefs(mainSess.ID, attachRes.AttachMediaRefs, 0); err != nil {
			t.Fatalf("ValidateAttachMediaRefs failed in sandbox path: %v", err)
		}

		annot2PNG, err := encodeSolidPNG(18, 18, color.NRGBA{R: 50, G: 220, B: 140, A: 255})
		e2eMust(t, err, "encode annotation 2 png")
		annot2Ref, err := mediaOps.Save(ctx, media.MediaNamespaceImageGen, "image/png", annot2PNG)
		e2eMust(t, err, "save annotation 2 png")

		annot2Res := invokeMountedUIRPCJSON[pluginapi.MediaGalleryActionRequest, pluginapi.MediaGalleryActionResponse](
			t, ctx, rt, opsimage.PluginID, marketImgGen, 1, "start-image", mainSess.ID, pluginapi.MediaGalleryRPCAction,
			pluginapi.MediaGalleryActionRequest{
				ItemID:   grandchildID,
				ActionID: "record_annotation",
				Params: map[string]string{
					"mediaRef":  annot2Ref,
					"sessionId": mainSess.ID,
					"askText":   "Mark wave highlights in sandbox",
				},
			},
		)
		if !annot2Res.OK || !annot2Res.Refresh || annot2Res.SelectItemID == "" {
			t.Fatalf("unexpected sandbox record_annotation response: %+v", annot2Res)
		}
		annot2ID = annot2Res.SelectItemID

		finalDet := invokeMountedUIRPCJSON[pluginapi.MediaGalleryDetailRequest, pluginapi.MediaGalleryDetailResponse](
			t, ctx, rt, opsimage.PluginID, marketImgGen, 1, "start-image", mainSess.ID, pluginapi.MediaGalleryRPCDetail,
			pluginapi.MediaGalleryDetailRequest{ItemID: grandchildID},
		)
		if len(finalDet.Family) != 5 {
			t.Fatalf("expected 5-node lineage family in sandbox v1.1.0, got %d", len(finalDet.Family))
		}
		assertLineageEdgePresent(t, finalDet.Edges, parentID, childID, "edit")
		assertLineageEdgePresent(t, finalDet.Edges, childID, annot1ID, "annotation")
		assertLineageEdgePresent(t, finalDet.Edges, childID, grandchildID, "edit")
		assertLineageEdgePresent(t, finalDet.Edges, grandchildID, annot2ID, "annotation")
	}) {
		return
	}

	// 安全对抗：第三方未授权密钥（AllowReservedPlume=false）签名 v2.0.0 企图窃取 plume.* 保留命名空间必须严格拒载。
	if !t.Run("Security_ThirdPartySpoof_v2_0_0_Rejected", func(t *testing.T) {
		_, spoofImgV2 := opsimage.NewServer(pluginapi.Identity{
			ID:      opsimage.PluginID,
			Version: "2.0.0",
			API:     pluginapi.V2_2Range,
		})
		spoofImgV2 = stripExternalEmptyMountableSlots(spoofImgV2)
		installOfficialSignedPlumePlugin(t, pluginsDir, spoofImgV2, imageBin, imageSHA, nil, portableImageThirdPartyKeyID, thirdPartyPriv)

		e2eMust(t, rt.RefreshAndSync(ctx), "RefreshAndSync after third-party v2.0.0 spoof")
		assertFallbackToBuiltinInProcess(t, rt, opsimage.PluginID, "1.0.0")
		assertForgedBuiltinNamespaceRejected(t, rt, portableSpoofImageID)
		if stats := rt.Host().Stats(); stats.RunningProcs != 0 {
			t.Fatalf("third-party v2.0.0 spoof must launch 0 external procs, got %+v", stats)
		}
	}) {
		return
	}

	// 无损回落：先确认官方 v1.1.0 处于真实沙箱运行态，随后卸载磁盘市场包并刷新，验证外部 PID 归零且恢复内置 v1.0.0 正常工作。
	t.Run("LosslessFallback_UninstallOfficialMarket", func(t *testing.T) {
		installOfficialSignedPlumePlugin(t, pluginsDir, officialImgV11, imageBin, imageSHA, nil, portableImageOfficialKeyID, officialPriv)
		e2eMust(t, rt.RefreshAndSync(ctx), "re-install official v1.1.0 before uninstall test")
		assertOfficialMarketSupersedesBuiltin(t, rt, opsimage.PluginID, "1.1.0")

		e2eMust(t, os.RemoveAll(filepath.Join(pluginsDir, opsimage.PluginID)), "uninstall official market plume.image")
		e2eMust(t, os.RemoveAll(filepath.Join(pluginsDir, portableSpoofImageID)), "remove spoof plugin dir")
		e2eMust(t, rt.RefreshAndSync(ctx), "RefreshAndSync after uninstalling official market packages")

		assertFallbackToBuiltinInProcess(t, rt, opsimage.PluginID, "1.0.0")
		assertCatalogPhaseReady(t, rt, opsimage.PluginID, pluginhost.OriginBuiltin)
		if stats := rt.Host().Stats(); stats.RunningProcs != 0 {
			t.Fatalf("expected 0 external RunningProcs after uninstall fallback, got %+v", stats)
		}
		entry, found := e2eFindEntry(rt, opsimage.PluginID)
		if !found || len(entry.Shadows) != 0 {
			t.Fatalf("expected %s Shadows cleared after uninstall, found=%v shadows=%v", opsimage.PluginID, found, entry.Shadows)
		}

		// 验证无损回落内置 v1.0.0 后，5 节点画廊谱系全部正常工作。
		_, fallbackImgGen, err := rt.MountUI(ctx, opsimage.PluginID, pluginapi.UIMountRequest{
			Kind:      pluginapi.UISlotPage,
			SurfaceID: "gallery",
			SlotID:    "gallery",
			SessionID: mainSess.ID,
			MountSeq:  1,
		})
		e2eMust(t, err, "mount fallback builtin image gallery page")

		fallbackGalDet := invokeMountedUIRPCJSON[pluginapi.MediaGalleryDetailRequest, pluginapi.MediaGalleryDetailResponse](
			t, ctx, rt, opsimage.PluginID, fallbackImgGen, 1, "gallery", mainSess.ID, pluginapi.MediaGalleryRPCDetail,
			pluginapi.MediaGalleryDetailRequest{ItemID: grandchildID},
		)
		if len(fallbackGalDet.Family) != 5 {
			t.Fatalf("builtin fallback must preserve full 5-node lineage family, got %d", len(fallbackGalDet.Family))
		}
		assertLineageEdgePresent(t, fallbackGalDet.Edges, parentID, childID, "edit")
		assertLineageEdgePresent(t, fallbackGalDet.Edges, childID, annot1ID, "annotation")
		assertLineageEdgePresent(t, fallbackGalDet.Edges, childID, grandchildID, "edit")
		assertLineageEdgePresent(t, fallbackGalDet.Edges, grandchildID, annot2ID, "annotation")
	})
}
