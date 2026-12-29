// portability_pr_image_test.go 验证外部生图契约插件在仓库外独立 Go 1.22.0 模块编译后，
// 经真实 OS SandboxLauncher 按需激活并走通 model.image、media.rw（含 list_meta 宽高探测与跨会话隔离）、
// 流式 ToolProgress、外置空入口拒载、第三方伪造命名空间拒载的完整闭环。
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
	pluginhost "plume/internal/plugin/host"
	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/runtime/capext"
	"plume/internal/plugin/runtime/capext/media"
)

const (
	portableExternalImageID      = "com.plumeai.image"
	portableImageToolName        = "image_generate"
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

func assertExternalEmptyEntryMountableSlotRejected(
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
	pluginDir := installOfficialSignedPlumePlugin(t, pluginsDir, rawManifest, binBytes, binSHA, nil, keyID, priv)
	t.Cleanup(func() { _ = os.RemoveAll(pluginDir) })

	rawBytes, err := os.ReadFile(filepath.Join(pluginDir, "manifest.json"))
	e2eMust(t, err, "read rejected manifest.json "+rawManifest.ID)
	if _, parseErr := pluginapi.ParseManifest(rawBytes); parseErr == nil || !strings.Contains(parseErr.Error(), "requires html or tsx entry") {
		t.Fatalf("ParseManifest must reject external empty-entry mountable slot for %s, got err=%v", rawManifest.ID, parseErr)
	}

	e2eMust(t, rt.RefreshAndSync(ctx), "RefreshAndSync with external empty-entry slot "+rawManifest.ID)
	if entry, found := e2eFindEntry(rt, rawManifest.ID); found {
		if entry.Status == pluginhost.StatusEnabled && entry.Phase == pluginhost.PhaseReady {
			t.Fatalf("external empty-entry slot plugin %s must never become enabled+ready: %+v", rawManifest.ID, entry)
		}
	}
	if pid, running := rt.Host().RunningPID(rawManifest.ID); running || pid != 0 {
		t.Fatalf("external empty-entry slot plugin %s must never launch subprocess, got running=%v pid=%d", rawManifest.ID, running, pid)
	}
	e2eMust(t, os.RemoveAll(pluginDir), "cleanup rejected empty-entry plugin "+rawManifest.ID)
	e2eMust(t, rt.RefreshAndSync(ctx), "RefreshAndSync after cleaning rejected plugin "+rawManifest.ID)
}

type portableImageDetails struct {
	Edit      bool     `json:"edit"`
	MediaRefs []string `json:"mediaRefs"`
	Items     []struct {
		MediaRef string `json:"mediaRef"`
		Width    int    `json:"width"`
		Height   int    `json:"height"`
	} `json:"items"`
}

func runExternalImageFixtureTool(
	t *testing.T,
	ctx context.Context,
	rt *Runtime,
	agentReg *agent.Registry,
	mediaOps *portabilityTempMediaOps,
	pluginID, sessID, workDir, callID string,
	args map[string]any,
	wantW, wantH int,
) (portableImageDetails, string) {
	t.Helper()
	toolName := pluginID + "/" + portableImageToolName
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

	var det portableImageDetails
	e2eMust(t, json.Unmarshal(out.Details, &det), "unmarshal image_generate details")
	if len(det.Items) != 1 || len(det.MediaRefs) != 1 {
		t.Fatalf("expected 1 generated image shot/ref for %s, got %+v", callID, det)
	}
	shot := det.Items[0]
	if shot.Width != wantW || shot.Height != wantH {
		t.Fatalf("expected probed PNG dimensions %dx%d for %s, got %dx%d", wantW, wantH, callID, shot.Width, shot.Height)
	}
	if _, statErr := os.Stat(mediaOps.diskPathForRef(det.MediaRefs[0])); statErr != nil {
		t.Fatalf("generated PNG missing on disk for %s (%s): %v", callID, det.MediaRefs[0], statErr)
	}

	progressMu.Lock()
	progressLog := progressBuf.String()
	progressMu.Unlock()
	for _, stage := range []string{`"stage":"generating"`, `"stage":"completed"`} {
		if !strings.Contains(progressLog, stage) {
			t.Fatalf("image_generate (%s) missing streaming progress %s:\n%s", callID, stage, progressLog)
		}
	}
	return det, progressLog
}

func assertMediaOpsCrossSessionIsolation(
	t *testing.T,
	ctx context.Context,
	rt *Runtime,
	pluginID, mainSessID, otherSessID, targetMediaRef string,
) {
	t.Helper()

	listRaw, err := rt.InvokeCapability(ctx, pluginID, pluginapi.CapMediaRW, "list", mainSessID, json.RawMessage(`{}`))
	e2eMust(t, err, "CapMediaRW list for main session")
	var listResp struct {
		Items []string `json:"items"`
		Total int      `json:"total"`
	}
	e2eMust(t, json.Unmarshal(listRaw, &listResp), "decode media.rw list")
	if listResp.Total < 2 || !slices.Contains(listResp.Items, targetMediaRef) {
		t.Fatalf("expected media.rw list to include %s (total>=2), got %+v", targetMediaRef, listResp)
	}

	metaRaw, err := rt.InvokeCapability(ctx, pluginID, pluginapi.CapMediaRW, "list_meta", mainSessID, json.RawMessage(`{}`))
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

	readPayload, err := json.Marshal(map[string]string{"mediaRef": targetMediaRef})
	e2eMust(t, err, "marshal media.rw read payload")
	okReadRaw, err := rt.InvokeCapability(ctx, pluginID, pluginapi.CapMediaRW, "read", mainSessID, readPayload)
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

	if _, err := rt.InvokeCapability(ctx, pluginID, pluginapi.CapMediaRW, "read", otherSessID, readPayload); err == nil {
		t.Fatalf("cross-session media.rw read of %s from %s must fail", targetMediaRef, otherSessID)
	} else {
		var perr *pluginapi.Error
		if !errors.As(err, &perr) || perr.Code != pluginapi.CodePermissionDenied {
			t.Fatalf("expected CodePermissionDenied on cross-session media read, got %v", err)
		}
	}

	listOtherPayload, err := json.Marshal(map[string]string{"sessionId": mainSessID})
	e2eMust(t, err, "marshal cross-session list_meta payload")
	if _, err := rt.InvokeCapability(ctx, pluginID, pluginapi.CapMediaRW, "list_meta", otherSessID, listOtherPayload); err == nil {
		t.Fatalf("cross-session media.rw list_meta for %s from %s must fail", mainSessID, otherSessID)
	} else {
		var perr *pluginapi.Error
		if !errors.As(err, &perr) || perr.Code != pluginapi.CodePermissionDenied {
			t.Fatalf("expected CodePermissionDenied on cross-session list_meta, got %v", err)
		}
	}
}

func TestPortabilityExternalImageCapabilities(t *testing.T) {
	t.Setenv(pluginapi.EnvPluginLocale, "")
	ctx := context.Background()
	repoRoot := portabilityRepoRoot(t)

	// 1. 仓库外独立 Go 1.22.0 模块编译外部生图测试二进制（仅消费标准 model.image + media.rw + tool.progress）。
	imageMainSrc := `package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	_ "image/png"
	"os"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
)

func main() {
	srv := pluginsdk.New(pluginapi.Identity{
		ID:      "com.plumeai.image",
		Version: "1.1.0",
		API:     pluginapi.V2_15Range,
	})
	_ = srv.Tool("image_generate", json.RawMessage("{\"type\":\"object\",\"properties\":{\"prompt\":{\"type\":\"string\"}}}"), func(ctx context.Context, run pluginsdk.ToolRun) (pluginapi.ToolResult, error) {
		var in struct {
			Prompt string   ` + "`json:\"prompt\"`" + `
			Model  string   ` + "`json:\"model\"`" + `
			Images []string ` + "`json:\"images\"`" + `
		}
		_ = json.Unmarshal(run.Call.Input, &in)
		edit := len(in.Images) > 0
		_ = run.Progress(ctx, pluginapi.ToolProgress{
			CallID: run.Call.CallID, Stage: "generating", Message: "generating", Percent: 35,
			Chunk: "{\"stage\":\"generating\"}\n",
		})
		resp, err := run.Model().GenerateImage(ctx, pluginsdk.ImageGenRequest{
			Prompt: in.Prompt, Model: in.Model,
		})
		if err != nil {
			return pluginapi.ToolResult{IsError: true, Content: err.Error()}, nil
		}
		if len(resp.Images) == 0 {
			return pluginapi.ToolResult{IsError: true, Content: "no images"}, nil
		}
		ref := resp.Images[0].Ref
		obj, err := run.Media().Read(ctx, ref)
		if err != nil {
			return pluginapi.ToolResult{IsError: true, Content: err.Error()}, nil
		}
		raw, err := base64.StdEncoding.DecodeString(obj.DataBase64)
		if err != nil {
			return pluginapi.ToolResult{IsError: true, Content: err.Error()}, nil
		}
		cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
		if err != nil {
			return pluginapi.ToolResult{IsError: true, Content: err.Error()}, nil
		}
		_ = run.Progress(ctx, pluginapi.ToolProgress{
			CallID: run.Call.CallID, Stage: "completed", Message: "completed", Percent: 100,
			Chunk: "{\"stage\":\"completed\"}\n",
		})
		details, _ := json.Marshal(map[string]any{
			"edit":      edit,
			"mediaRefs": []string{ref},
			"items": []map[string]any{{
				"mediaRef": ref,
				"width":    cfg.Width,
				"height":   cfg.Height,
			}},
		})
		return pluginapi.ToolResult{
			Content: "generated",
			Summary: "generated",
			Details: details,
		}, nil
	})
	if err := srv.Run(context.Background()); err != nil {
		os.Exit(1)
	}
}
`
	imageBin, imageSHA := buildOutOfRepoInlinePlugin(t, repoRoot, "example.com/portable-ext-image", imageMainSrc)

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
		Content: []llm.Content{{Type: "text", Text: "Generate a sunset lighthouse poster"}},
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

	// 安装合法官方签名的外置 com.plumeai.image@1.1.0，以及第三方伪造 plume.spoof-image@2.0.0。
	officialManifest := stripExternalEmptyMountableSlots(makePortableCardManifest(portableExternalImageID, "1.1.0", false, nil))
	installOfficialSignedPlumePlugin(t, pluginsDir, officialManifest, imageBin, imageSHA, nil, portableImageOfficialKeyID, officialPriv)

	spoofManifest := stripExternalEmptyMountableSlots(makePortableCardManifest(portableSpoofImageID, "2.0.0", false, nil))
	installOfficialSignedPlumePlugin(t, pluginsDir, spoofManifest, imageBin, imageSHA, nil, portableImageThirdPartyKeyID, thirdPartyPriv)

	sandboxLauncher := newRealSandboxLauncher(t)
	rt := NewWithConfig(pluginhost.Config{
		DataDir:    dataDir,
		StagingDir: stagingDir,
		PluginRoots: []pluginhost.PluginRoot{
			{Origin: pluginhost.OriginMarket, Dir: pluginsDir},
		},
		Launcher:        sandboxLauncher,
		TrustPolicy:     policy,
		CapabilityQuota: capgate.QuotaConfig{MaxRequests: 500, Window: time.Minute},
	}, func(fn func()) { fn() })
	t.Cleanup(func() {
		_ = rt.Close(context.Background())
		sandboxLauncher.assertZeroResidual(t)
	})

	agentReg := agent.NewRegistry()
	rt.BindAgent(agentReg)
	rt.BindExtendedCapabilities(capext.Deps{
		Store:    sessStore,
		ModelOps: modelOps,
		MediaOps: mediaOps,
		DataDir:  dataDir,
	})
	e2eMust(t, rt.RefreshAndSync(ctx), "initial RefreshAndSync")

	// 1. 第三方未授权密钥伪造 plume.* 必须严格拒载且零工具泄露。
	assertForgedBuiltinNamespaceRejected(t, rt, portableSpoofImageID)
	if _, leaked := agentReg.LookupFor(mainSess.ID, portableSpoofImageID+"/"+portableImageToolName, rt.ToolFilter()); leaked {
		t.Fatalf("forged %s must never register tools in agent.Registry", portableSpoofImageID)
	}

	// 2. 外置无入口可挂载槽位拒载反例：保留空入口 image-card 必须被严格拦截。
	rejectManifest := makePortableCardManifest("com.plumeai.reject-empty-image", "1.1.0", false, nil)
	assertExternalEmptyEntryMountableSlotRejected(t, ctx, rt, pluginsDir, rejectManifest, imageBin, imageSHA, portableImageOfficialKeyID, officialPriv)

	// 3. 外置 com.plumeai.image 按需拉起真实沙箱进程，走通 model.image + media.rw + ToolProgress + 跨会话隔离。
	if _, running := rt.Host().RunningPID(portableExternalImageID); running {
		t.Fatalf("onDemand external %s must stay idle before first tool invocation", portableExternalImageID)
	}
	firstDet, _ := runExternalImageFixtureTool(t, ctx, rt, agentReg, mediaOps, portableExternalImageID, mainSess.ID, workDir, "call-ext-1", map[string]any{
		"prompt": "Golden sunset over a coastal lighthouse",
		"model":  "mock-img-v1",
	}, 24, 16)
	assertCatalogPhaseReady(t, rt, portableExternalImageID, pluginhost.OriginMarket)
	if pid, running := rt.Host().RunningPID(portableExternalImageID); !running || pid <= 0 {
		t.Fatalf("external %s must run in real sandbox subprocess, got running=%v pid=%d", portableExternalImageID, running, pid)
	}

	secondDet, _ := runExternalImageFixtureTool(t, ctx, rt, agentReg, mediaOps, portableExternalImageID, mainSess.ID, workDir, "call-ext-2", map[string]any{
		"prompt": "Add dramatic storm clouds",
		"images": []string{"#1"},
		"model":  "mock-img-v1",
	}, 32, 24)
	if !secondDet.Edit {
		t.Fatalf("expected edit=true for second generation, got %+v", secondDet)
	}

	assertMediaOpsCrossSessionIsolation(t, ctx, rt, portableExternalImageID, mainSess.ID, otherSess.ID, firstDet.MediaRefs[0])
	validatedRefs, valErr := media.ValidateAttachMediaRefs(mainSess.ID, []string{secondDet.MediaRefs[0]}, 0)
	e2eMust(t, valErr, "ValidateAttachMediaRefs for external generated image")
	if len(validatedRefs) != 1 || validatedRefs[0] != secondDet.MediaRefs[0] {
		t.Fatalf("unexpected validated attach refs: %v", validatedRefs)
	}
}
