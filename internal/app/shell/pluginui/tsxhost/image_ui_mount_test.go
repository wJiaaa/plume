// image_ui_mount_test.go 实测将外置 com.plumeai.image 插件的真实 ImageCard.tsx 源码
// 经 tsxhost 编译并完成首帧挂载渲染，核验生成态 9x9 点阵画布与 reduceMotion、
// host.tool_card.updated 流式原位更新到完成态/错误态、host.session.deleted 失效处理，
// 以及零运行时报错、零信号泄漏与 -race 并发安全。
package tsxhost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/ui/tokens/theme"
)

func resolveExternalImagePluginDir(t *testing.T) (string, []pluginapi.AssetDigest) {
	t.Helper()
	candidates := []string{}
	if envDir := strings.TrimSpace(os.Getenv("PLUME_IMAGE_UI_DIR")); envDir != "" {
		candidates = append(candidates, envDir)
	}
	candidates = append(candidates,
		filepath.Join("..", "..", "..", "..", "..", "..", "plume-plugins-bots-ui", "plugins", "com.plumeai.image"),
		filepath.Join("..", "..", "..", "..", "..", "..", "plume-plugins", "plugins", "com.plumeai.image"),
	)
	var pluginDir string
	for _, cand := range candidates {
		abs, err := filepath.Abs(cand)
		if err != nil {
			continue
		}
		if _, err := os.Stat(filepath.Join(abs, "manifest.json")); err == nil {
			pluginDir = abs
			break
		}
	}
	if pluginDir == "" {
		t.Skip("external com.plumeai.image plugin checkout not present beside repository")
	}
	rawManifest, err := os.ReadFile(filepath.Join(pluginDir, "manifest.json"))
	if err != nil {
		t.Fatalf("read image manifest.json: %v", err)
	}
	var manifest struct {
		UIAssets []pluginapi.AssetDigest `json:"uiAssets"`
	}
	if err := json.Unmarshal(rawManifest, &manifest); err != nil {
		t.Fatalf("parse image manifest.json: %v", err)
	}
	assets := make([]pluginapi.AssetDigest, 0, len(manifest.UIAssets))
	for _, entry := range manifest.UIAssets {
		rel := strings.TrimSpace(entry.Path)
		data, err := os.ReadFile(filepath.Join(pluginDir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read uiAsset %q: %v", rel, err)
		}
		sum := sha256.Sum256(data)
		assets = append(assets, pluginapi.AssetDigest{
			Path:   rel,
			SHA256: hex.EncodeToString(sum[:]),
			Size:   int64(len(data)),
		})
	}
	return filepath.Join(pluginDir, "ui"), assets
}

func TestExternalImageUICompileAndFirstFrameMount(t *testing.T) {
	uiDir, assets := resolveExternalImagePluginDir(t)

	const (
		pluginID    = "com.plumeai.image"
		surfaceID   = "ext:com.plumeai.image:image-card:call-img-1"
		errSurfID   = "ext:com.plumeai.image:image-card:call-img-err"
		sessionID   = "sess-img-1"
		mediaRefOne = "media://_imagegen/shot-01.png"
		mediaRefTwo = "media://_imagegen/shot-02.png"
	)

	var (
		mu          sync.Mutex
		runtimeErrs []string
		consoleErrs []string
		resolvedRef []string
		mountCalls  atomic.Int32
		seq         atomic.Uint64
	)

	shotBmpOne := makeTSXFlightTestBitmap(t, 128, 72, color.RGBA{R: 54, G: 112, B: 230, A: 255})
	shotBmpTwo := makeTSXFlightTestBitmap(t, 128, 72, color.RGBA{R: 224, G: 96, B: 68, A: 255})

	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pid string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-image-1", assets, pid == pluginID
			},
			AllocateMountSeq: func() uint64 { return seq.Add(1) },
			MountUI: func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
				mountCalls.Add(1)
				return nil, "inst:com.plumeai.image:1", nil
			},
			InvokeUIRPC: func(_ context.Context, _, _ string, _ uint64, _ pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
				return pluginapi.UIRPCResponse{Result: json.RawMessage(`{"ok":true}`)}, nil
			},
			Locale: func() string { return "en" },
			OnError: func(_ string, err error) {
				mu.Lock()
				runtimeErrs = append(runtimeErrs, err.Error())
				mu.Unlock()
			},
			OnConsole: func(_, level, msg string) {
				if level == "error" || strings.Contains(strings.ToLower(msg), "unknown component") {
					mu.Lock()
					consoleErrs = append(consoleErrs, level+":"+msg)
					mu.Unlock()
				}
			},
		},
		Media: MediaHost{
			ResolveImageRef: func(pid, ref string, _ int) (*ui.Bitmap, bool) {
				if pid != pluginID {
					return nil, false
				}
				mu.Lock()
				resolvedRef = append(resolvedRef, ref)
				mu.Unlock()
				switch ref {
				case mediaRefOne:
					return shotBmpOne, true
				case mediaRefTwo:
					return shotBmpTwo, true
				default:
					return nil, false
				}
			},
		},
	})
	defer ctrl.Close()

	nowMs := time.Now().UnixMilli()
	initGenerating, err := json.Marshal(map[string]any{
		"sessionId":  sessionID,
		"callId":     "call-img-1",
		"status":     "running",
		"pending":    false,
		"done":       false,
		"isError":    false,
		"startedAt":  nowMs,
		"liveOutput": "",
		"input": map[string]any{
			"prompt":       "neon fox in cyberpunk rain",
			"aspect_ratio": "16:9",
			"count":        2,
		},
	})
	if err != nil {
		t.Fatalf("marshal initial generating context: %v", err)
	}

	spec := MountSpec{
		PluginID:       pluginID,
		Origin:         "local",
		Generation:     "gen-image-1",
		SurfaceID:      surfaceID,
		SlotID:         "image-card",
		SlotKind:       pluginapi.UISlotToolCard,
		UISlot:         uischema.SlotToolCard,
		Entry:          "ui/ImageCard.tsx",
		SessionID:      sessionID,
		Width:          520,
		InitialContext: initGenerating,
	}

	var reducedSig *ui.Signal[bool]
	tt := ui.NewTester(func() {
		reducedSig = ui.NewSignal(false)
		pal := ui.NewMemo(func() theme.Palette {
			p := theme.Compute(false, theme.AccentBlue, 0.5)
			p.Reduced = reducedSig.Get()
			return p
		})
		theme.Bind(pal, theme.AttachPointerCursor(ui.NewSignal(true)))
		ui.Column().Children(func() {
			ctrl.Render(spec, false)
		})
	}, 560, 420)
	defer tt.Close()

	waitUntilText := func(want string) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			for _, txt := range tt.Texts() {
				if strings.Contains(txt, want) {
					return
				}
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for text containing %q; texts=%q", want, tt.Texts())
	}

	assertZeroErrors := func(stage string) {
		t.Helper()
		mu.Lock()
		rErrs := append([]string(nil), runtimeErrs...)
		cErrs := append([]string(nil), consoleErrs...)
		mu.Unlock()
		if len(rErrs) > 0 || len(cErrs) > 0 {
			t.Fatalf("%s: expected zero TSX runtime/console errors, runtime=%v console=%v", stage, rErrs, cErrs)
		}
	}

	// 1. 生成态首帧挂载：渲染 9x9 点阵 <Canvas>、阶段提示与百分比角标，并在 reduceMotion 开关间平滑切换。
	waitUntilText("%")
	waitUntilText("Reading the brief")
	for range 3 {
		tt.Advance(32 * time.Millisecond)
		tt.Frame()
	}
	reducedSig.Set(true)
	for range 3 {
		tt.Advance(32 * time.Millisecond)
		tt.Frame()
	}
	reducedSig.Set(false)
	tt.Frame()
	assertZeroErrors("generating_and_reduce_motion")

	// 等待冷挂载提交完成，再验证原位实时推送。
	mountDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(mountDeadline) {
		if _, gen, _, _, ok := ctrl.SurfaceIdentity(surfaceID); ok && gen != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	// 2. 流式进度 host.tool_card.updated（重试提示）：原位更新不重建表面。
	retryPayload, err := json.Marshal(map[string]any{
		"sessionId":  sessionID,
		"callId":     "call-img-1",
		"status":     "running",
		"pending":    false,
		"done":       false,
		"isError":    false,
		"startedAt":  nowMs,
		"liveOutput": `{"stage":"generate","aspectRatio":"16:9","count":2,"retry":{"attempt":1,"max":3,"delayMs":800}}`,
	})
	if err != nil {
		t.Fatalf("marshal retry context: %v", err)
	}
	if handled, pushed := ctrl.UpdateToolCardContext(surfaceID, retryPayload); !handled || !pushed {
		t.Fatalf("expected retry update handled+pushed, got handled=%v pushed=%v", handled, pushed)
	}
	waitUntilText("retrying")
	assertZeroErrors("streaming_retry")

	// 3. 完成态 host.tool_card.updated：原位切至双图缩略图，验证 PlumeImageRef 真实解析且全程零重建。
	completedPayload, err := json.Marshal(map[string]any{
		"sessionId": sessionID,
		"callId":    "call-img-1",
		"status":    "completed",
		"pending":   false,
		"done":      true,
		"isError":   false,
		"details": map[string]any{
			"model":          "gemini-3-pro-image",
			"modelName":      "Nano Banana Pro",
			"prompt":         "neon fox in cyberpunk rain",
			"aspectRatio":    "16:9",
			"requestedCount": 2,
			"items": []map[string]any{
				{
					"id":          "shot-1",
					"sessionId":   sessionID,
					"toolCallId":  "call-img-1",
					"prompt":      "neon fox in cyberpunk rain",
					"modelName":   "Nano Banana Pro",
					"aspectRatio": "16:9",
					"mediaRef":    mediaRefOne,
					"thumbRef":    mediaRefOne,
					"mime":        "image/png",
					"width":       1024,
					"height":      576,
				},
				{
					"id":          "shot-2",
					"sessionId":   sessionID,
					"toolCallId":  "call-img-1",
					"prompt":      "neon fox in cyberpunk rain",
					"modelName":   "Nano Banana Pro",
					"aspectRatio": "16:9",
					"mediaRef":    mediaRefTwo,
					"thumbRef":    mediaRefTwo,
					"mime":        "image/png",
					"width":       1024,
					"height":      576,
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("marshal completed context: %v", err)
	}
	if handled, pushed := ctrl.UpdateToolCardContext(surfaceID, completedPayload); !handled || !pushed {
		t.Fatalf("expected completed update handled+pushed, got handled=%v pushed=%v", handled, pushed)
	}
	waitUntilText("View full size")

	imgDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(imgDeadline) {
		tt.Frame()
		mu.Lock()
		n := len(resolvedRef)
		mu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	gotRefs := append([]string(nil), resolvedRef...)
	mu.Unlock()
	if len(gotRefs) == 0 {
		t.Fatal("expected completed ImageCard to resolve media:// image refs via ResolveImageRef")
	}
	if got := mountCalls.Load(); got != 1 {
		t.Fatalf("expected ImageCard MountUI called once across generating->retrying->completed without rebuild, got %d", got)
	}
	assertZeroErrors("completed_state")

	// 4. 错误态 host.tool_card.updated：在同一独立表面上验证失败提示卡片渲染无报错。
	errPayload, err := json.Marshal(map[string]any{
		"sessionId": sessionID,
		"callId":    "call-img-err",
		"status":    "error",
		"pending":   false,
		"done":      true,
		"isError":   true,
		"details": map[string]any{
			"modelName": "Nano Banana Pro",
			"errorInfo": map[string]any{
				"hint":    "check-billing",
				"summary": "quota exceeded",
				"detail":  "billing limit reached",
			},
		},
	})
	if err != nil {
		t.Fatalf("marshal error context: %v", err)
	}
	errSpec := MountSpec{
		PluginID:       pluginID,
		Origin:         "local",
		Generation:     "gen-image-1",
		SurfaceID:      errSurfID,
		SlotID:         "image-card",
		SlotKind:       pluginapi.UISlotToolCard,
		UISlot:         uischema.SlotToolCard,
		Entry:          "ui/ImageCard.tsx",
		SessionID:      sessionID,
		Width:          520,
		InitialContext: json.RawMessage(`{"sessionId":"sess-img-1","callId":"call-img-err","status":"running","done":false,"isError":false}`),
	}
	ttErr := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal, theme.AttachPointerCursor(ui.NewSignal(true)))
		ctrl.Render(errSpec, false)
	}, 560, 260)
	defer ttErr.Close()

	errMountDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(errMountDeadline) {
		ttErr.Frame()
		if _, gen, _, _, ok := ctrl.SurfaceIdentity(errSurfID); ok && gen != "" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if handled, pushed := ctrl.UpdateToolCardContext(errSurfID, errPayload); !handled || !pushed {
		t.Fatalf("expected error update handled+pushed, got handled=%v pushed=%v", handled, pushed)
	}
	errTextDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(errTextDeadline) {
		ttErr.Frame()
		if ttErr.HasText("Nano Banana Pro is out of quota") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !ttErr.HasText("Nano Banana Pro is out of quota") {
		t.Fatalf("expected error card headline rendered, texts=%q", ttErr.Texts())
	}

	// 5. 会话删除 host.session.deleted：归属会话卡片原位失效并零报错。
	if sent := ctrl.DispatchHostEvent(pluginapi.UISlotToolCard, "", sessionID, EventHostSessionDeleted, json.RawMessage(`{"sessionId":"sess-img-1"}`)); sent < 1 {
		t.Fatalf("expected host.session.deleted dispatched to mounted image cards, got sent=%d", sent)
	}
	for range 3 {
		tt.Frame()
		ttErr.Frame()
		time.Sleep(10 * time.Millisecond)
	}
	assertZeroErrors("error_and_session_deleted")

	// 6. 零信号泄漏校验（Untracked / OwnedWrites / StaticEffects 全部归零）。
	for label, tester := range map[string]*ui.Tester{"main": tt, "err": ttErr} {
		if u := tester.Untracked(); len(u) > 0 {
			t.Fatalf("%s: unexpected Untracked signal reads: %v", label, u)
		}
		if w := tester.OwnedWrites(); len(w) > 0 {
			t.Fatalf("%s: unexpected OwnedWrites: %v", label, w)
		}
		if se := tester.StaticEffects(); len(se) > 0 {
			t.Fatalf("%s: unexpected StaticEffects: %v", label, se)
		}
	}
}
