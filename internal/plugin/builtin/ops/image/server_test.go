// server_test.go 通过 plugintest 端到端验证 plume.image 纯契约插件的：
// v2.11 按需激活清单声明与外部独立发行校验、ContractSpec 热重启收敛、
// 语言切换对生图摘要与卡片标题的影响、以及 media.rw/upsert_asset 元数据与衍生血缘落库保真性。
package image

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
	"github.com/wJiaaa/plume/pkg/pluginsdk/plugintest"
)

func allImageCapabilities() []pluginapi.Capability {
	return []pluginapi.Capability{
		pluginapi.CapModelImage,
		pluginapi.CapMediaRW,
		pluginapi.CapWorkspaceRead,
		pluginapi.CapApprovalRequest,
		pluginapi.CapSessionsRead,
	}
}

func TestManifestDefaultsAndExternalPortabilityValidation(t *testing.T) {
	wantAPI := pluginapi.VersionRange{Major: 2, MinMinor: 11, MaxMinor: 11}
	srv, m := NewServer(pluginapi.Identity{})
	if srv.Identity().ID != PluginID || srv.Identity().Version != "1.0.0" || srv.Identity().API != wantAPI {
		t.Fatalf("unexpected default identity: %+v", srv.Identity())
	}
	if m.ManifestVersion != pluginapi.ManifestVersion ||
		m.ID != PluginID ||
		m.DisplayName != "AI 生图" ||
		m.Runtime != pluginapi.RuntimeNativeBin ||
		m.API != wantAPI ||
		m.Activation.Mode != pluginapi.ActivationOnDemand {
		t.Fatalf("unexpected manifest header: %+v", m)
	}

	wantCaps := allImageCapabilities()
	if len(m.Capabilities) != len(wantCaps) {
		t.Fatalf("manifest capabilities count = %d, want %d (%+v)", len(m.Capabilities), len(wantCaps), m.Capabilities)
	}
	seenCaps := make(map[pluginapi.Capability]bool, len(m.Capabilities))
	for _, cg := range m.Capabilities {
		seenCaps[cg.Name] = true
	}
	for _, c := range wantCaps {
		if !seenCaps[c] {
			t.Fatalf("manifest missing required capability %q", c)
		}
	}

	if len(m.Events) != 0 {
		t.Fatalf("manifest must not subscribe to lifecycle events, got %+v", m.Events)
	}

	if len(m.Tools) != 1 || m.Tools[0].Name != ToolName || m.Tools[0].ReadOnly {
		t.Fatalf("unexpected manifest tools: %+v", m.Tools)
	}
	if err := pluginapi.ValidateJSONSchema(m.Tools[0].InputSchema); err != nil {
		t.Fatalf("image_generate inputSchema invalid: %v", err)
	}

	if len(m.UISlots) != 2 {
		t.Fatalf("expected 2 UISlots (image-card + image-tool-line), got %+v", m.UISlots)
	}
	cardSlot := m.UISlots[0]
	if cardSlot.Kind != pluginapi.UISlotToolCard ||
		cardSlot.ID != toolCardSlotID ||
		cardSlot.Entry != "" ||
		cardSlot.Order != pluginSlotOrder ||
		len(cardSlot.Tools) != 1 ||
		cardSlot.Tools[0] != ToolName ||
		cardSlot.Locales[pluginapi.LocaleEn].Title != "Image Generation" {
		t.Fatalf("unexpected image-card slot: %+v", cardSlot)
	}
	lineSlot := m.UISlots[1]
	if lineSlot.Kind != pluginapi.UISlotToolLine ||
		lineSlot.ID != toolLineSlotID ||
		lineSlot.Entry != "" ||
		len(lineSlot.Tools) != 1 ||
		lineSlot.Tools[0] != ToolName ||
		lineSlot.Locales[pluginapi.LocaleEn].Title != "Generate image" {
		t.Fatalf("unexpected image-tool-line slot: %+v", lineSlot)
	}
	var lineRule struct {
		Tool       string            `json:"tool"`
		Verb       string            `json:"verb"`
		VerbByLang map[string]string `json:"verbByLang"`
		TargetExpr string            `json:"targetExpr"`
	}
	if err := json.Unmarshal(lineSlot.ToolLine, &lineRule); err != nil {
		t.Fatalf("decode image-tool-line rule: %v", err)
	}
	if lineRule.Tool != ToolName ||
		lineRule.Verb != "Generate image" ||
		lineRule.VerbByLang["zh"] != "生成图片" ||
		lineRule.TargetExpr != "args.prompt" {
		t.Fatalf("unexpected image-tool-line rule: %+v", lineRule)
	}

	// 注入外部非保留身份与二进制产物后必须完整通过外部清单严格校验（可零源码改动仓库外独立发行）。
	extID := pluginapi.Identity{ID: "com.example.image-studio", Version: "2.1.0", API: wantAPI}
	extManifest, runStream := ContractSpec(extID)
	if runStream == nil {
		t.Fatal("ContractSpec returned nil runner")
	}
	extManifest.Artifacts = map[string]pluginapi.Artifact{
		"darwin-arm64": {
			Path:   "bin/darwin-arm64/plugin",
			SHA256: strings.Repeat("a", 64),
			Size:   1024,
		},
	}
	if err := extManifest.Validate(); err != nil {
		t.Fatalf("external manifest validation failed: %v", err)
	}

	// 验证 ContractSpec 返回的流运行器可以正常处理干净 EOF 并退出。
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- runStream(ctx, inR, outW)
		_ = outW.Close()
	}()
	_ = inW.Close()
	_ = outR.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("ContractSpec runner exited with error on clean EOF: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ContractSpec runner did not exit on EOF")
	}
}

func TestLocaleChangedUpdatesSummaryAndCardTitle(t *testing.T) {
	srv, _ := NewServer(pluginapi.Identity{})
	h := plugintest.New(t, srv,
		plugintest.WithSessionID("sess-locale"),
		plugintest.WithCapabilities(allImageCapabilities()...),
		plugintest.WithCapabilityHandler(pluginapi.CapModelImage, func(_ context.Context, _ pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			raw, _ := json.Marshal(pluginsdk.ImageGenResult{
				Model: "gpt-image-1",
				Images: []pluginsdk.GeneratedImage{{
					Ref:    "media://sess-locale/cover.png",
					Mime:   "image/png",
					Width:  1024,
					Height: 1024,
				}},
			})
			return pluginapi.CapabilityResult{Data: raw}, nil
		}),
	)

	if err := h.EmitStateSync(pluginapi.StateSyncBody{
		Scope: pluginapi.StateScopeLocale,
		Data:  json.RawMessage(`{"locale":"en"}`),
	}); err != nil {
		t.Fatalf("EmitStateSync locale=en failed: %v", err)
	}
	waitForImageServerLocale(t, srv, "en")

	outEn, err := h.CallTool(ToolName, json.RawMessage(`{"prompt":"minimalist book cover"}`))
	if err != nil || outEn.Result.IsError {
		t.Fatalf("generate(en) failed: err=%v res=%+v", err, outEn.Result)
	}
	if !strings.HasPrefix(outEn.Result.Summary, "Generated 1 image") {
		t.Fatalf("expected English summary, got %q", outEn.Result.Summary)
	}
	var detEn ToolOutputDetails
	if err := json.Unmarshal(outEn.Result.Details, &detEn); err != nil || detEn.Title != "Image Generation" {
		t.Fatalf("expected English card title, got %+v err=%v", detEn, err)
	}

	if err := h.EmitStateSync(pluginapi.StateSyncBody{
		Scope: pluginapi.StateScopeLocale,
		Data:  json.RawMessage(`{"locale":"zh-Hans"}`),
	}); err != nil {
		t.Fatalf("EmitStateSync locale=zh-Hans failed: %v", err)
	}
	waitForImageServerLocale(t, srv, "zh-Hans")

	outZh, err := h.CallTool(ToolName, json.RawMessage(`{"prompt":"极简封面"}`))
	if err != nil || outZh.Result.IsError {
		t.Fatalf("generate(zh) failed: err=%v res=%+v", err, outZh.Result)
	}
	if !strings.HasPrefix(outZh.Result.Summary, "已使用") {
		t.Fatalf("expected Chinese summary, got %q", outZh.Result.Summary)
	}
	var detZh ToolOutputDetails
	if err := json.Unmarshal(outZh.Result.Details, &detZh); err != nil || detZh.Title != "AI 生图" {
		t.Fatalf("expected Chinese card title, got %+v err=%v", detZh, err)
	}
}

func TestImageGenerateUpsertAssetLineageAndExtraFidelity(t *testing.T) {
	srv, _ := NewServer(pluginapi.Identity{})
	refPNG := makeTestPNGBytes(t, 48, 36, 120, 140, 160)
	var genSeq int

	h := plugintest.New(t, srv,
		plugintest.WithSessionID("sess-asset"),
		plugintest.WithCWD("/workspace"),
		plugintest.WithCapabilities(allImageCapabilities()...),
		plugintest.WithWorkspaceFiles(map[string]string{
			"sketch.png": base64.StdEncoding.EncodeToString(refPNG),
		}),
		plugintest.WithSessions(pluginsdk.SessionSummary{
			ID:             "sess-asset",
			Title:          "图标工作流",
			ProjectName:    "Plume Studio",
			UserUtterances: []string{"画一个深海灯塔图标"},
			IsTopLevel:     true,
		}),
		plugintest.WithCapabilityHandler(pluginapi.CapModelImage, func(_ context.Context, _ pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			genSeq++
			switch genSeq {
			case 1:
				raw, _ := json.Marshal(pluginsdk.ImageGenResult{
					Model: "gpt-image-1.5",
					Images: []pluginsdk.GeneratedImage{
						{
							Ref:           "media://sess-asset/shot-1.png",
							Mime:          "image/png",
							Width:         1536,
							Height:        1024,
							RevisedPrompt: "deep ocean lighthouse icon, clean vector lighting",
						},
						{
							Ref:           "media://sess-asset/shot-2.png",
							Mime:          "image/png",
							Width:         1536,
							Height:        1024,
							RevisedPrompt: "stormy lighthouse icon, warm lantern glow",
						},
					},
				})
				return pluginapi.CapabilityResult{Data: raw}, nil
			default:
				raw, _ := json.Marshal(pluginsdk.ImageGenResult{
					Model: "gpt-image-1.5",
					Images: []pluginsdk.GeneratedImage{{
						Ref:           "media://sess-asset/shot-3.png",
						Mime:          "image/png",
						Width:         1024,
						Height:        1024,
						RevisedPrompt: strings.Repeat("润", 6000),
					}},
				})
				return pluginapi.CapabilityResult{Data: raw}, nil
			}
		}),
	)

	// 1. 基于工作区参考图生成 2 张图：参考图落库为 reference，2 张成图落库为 generated 并携带完整 extra 与 edit 血缘。
	out1, err := h.CallTool(ToolName, json.RawMessage(`{
		"prompt": "lighthouse icon",
		"images": ["sketch.png"],
		"count": 2,
		"aspect_ratio": "16:9",
		"quality": "high"
	}`))
	if err != nil || out1.Result.IsError {
		t.Fatalf("first generate failed: err=%v res=%+v", err, out1.Result)
	}

	assetsByObj := make(map[string]pluginapi.MediaAssetItem)
	for _, a := range h.MediaAssets() {
		assetsByObj[a.ObjectID] = a
	}

	shot1, ok := assetsByObj["shot-1.png"]
	if !ok {
		t.Fatalf("missing generated asset shot-1.png in %+v", h.MediaAssets())
	}
	if shot1.Kind != "generated" ||
		shot1.Source != PluginID ||
		shot1.Title != "画一个深海灯塔图标" ||
		shot1.Prompt != "lighthouse icon" ||
		shot1.Model != "gpt-image-1.5" ||
		shot1.AspectRatio != "16:9" ||
		shot1.SessionID != "sess-asset" ||
		shot1.BatchIndex != 0 ||
		shot1.Width != 1536 ||
		shot1.Height != 1024 {
		t.Fatalf("unexpected shot-1.png asset metadata: %+v", shot1)
	}

	var extra1 map[string]any
	if err := json.Unmarshal(shot1.Extra, &extra1); err != nil {
		t.Fatalf("unmarshal shot-1.png extra failed: %v raw=%s", err, string(shot1.Extra))
	}
	if extra1["revisedPrompt"] != "deep ocean lighthouse icon, clean vector lighting" ||
		extra1["quality"] != "high" ||
		extra1["modelName"] != "gpt-image-1.5" ||
		extra1["projectName"] != "Plume Studio" ||
		extra1["batchCount"] != float64(2) {
		t.Fatalf("shot-1.png extra mismatch: %+v", extra1)
	}
	if dur, ok := extra1["durationMs"].(float64); !ok || dur < 1 {
		t.Fatalf("shot-1.png extra missing positive durationMs: %+v", extra1)
	}

	shot2, ok := assetsByObj["shot-2.png"]
	if !ok || shot2.BatchIndex != 1 {
		t.Fatalf("unexpected shot-2.png asset: %+v", shot2)
	}

	var refAsset pluginapi.MediaAssetItem
	foundRef := false
	for _, a := range h.MediaAssets() {
		if a.Kind == "reference" {
			refAsset = a
			foundRef = true
			break
		}
	}
	if !foundRef || refAsset.Width != 48 || refAsset.Height != 36 || refAsset.SessionID != "sess-asset" {
		t.Fatalf("expected workspace sketch registered as reference asset, got found=%v asset=%+v", foundRef, refAsset)
	}
	var refExtra map[string]any
	if err := json.Unmarshal(refAsset.Extra, &refExtra); err != nil || refExtra["projectName"] != "Plume Studio" {
		t.Fatalf("reference asset missing projectName extra: %s err=%v", string(refAsset.Extra), err)
	}

	// 2. 基于已生成的 shot-1.png 再次改图，且 revisedPrompt 超 16 KiB：
	//    不得把 shot-1.png 覆写为 reference，且 shot-3.png 的 extra 自动截断至 <= 16 KiB 并保留其余字段。
	out2, err := h.CallTool(ToolName, json.RawMessage(`{
		"prompt": "make lantern brighter",
		"images": ["media://sess-asset/shot-1.png"],
		"quality": "max"
	}`))
	if err != nil || out2.Result.IsError {
		t.Fatalf("second generate failed: err=%v res=%+v", err, out2.Result)
	}

	assetsByObj = make(map[string]pluginapi.MediaAssetItem)
	for _, a := range h.MediaAssets() {
		assetsByObj[a.ObjectID] = a
	}
	if assetsByObj["shot-1.png"].Kind != "generated" {
		t.Fatalf("existing generated parent must not be downgraded to reference, got %+v", assetsByObj["shot-1.png"])
	}
	shot3, ok := assetsByObj["shot-3.png"]
	if !ok || len(shot3.Extra) == 0 || len(shot3.Extra) > pluginapi.MaxMediaAssetExtraBytes {
		t.Fatalf("shot-3.png extra must be compacted <= 16 KiB, len=%d asset=%+v", len(shot3.Extra), shot3)
	}
	var extra3 map[string]any
	if err := json.Unmarshal(shot3.Extra, &extra3); err != nil {
		t.Fatalf("unmarshal shot-3.png extra failed: %v", err)
	}
	if extra3["quality"] != "max" || extra3["projectName"] != "Plume Studio" || extra3["modelName"] != "gpt-image-1.5" {
		t.Fatalf("shot-3.png compacted extra lost core fields: %+v", extra3)
	}

	foundEditEdge := false
	for _, e := range h.MediaLineageEdges() {
		if e.ParentID == "shot-1.png" && e.ChildID == "shot-3.png" && e.Relation == "edit" {
			foundEditEdge = true
			break
		}
	}
	if !foundEditEdge {
		t.Fatalf("expected lineage edge shot-1.png -> shot-3.png (edit), got %+v", h.MediaLineageEdges())
	}
}

func TestUpsertAssetFailureDoesNotBlockGenerationResult(t *testing.T) {
	srv, _ := NewServer(pluginapi.Identity{})
	h := plugintest.New(t, srv,
		plugintest.WithSessionID("sess-nonblock"),
		plugintest.WithCapabilities(allImageCapabilities()...),
		plugintest.WithCapabilityHandler(pluginapi.CapMediaRW, func(_ context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			if req.Action == pluginapi.MediaAssetActionUpsert {
				return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeHandlerError, "simulated db failure")
			}
			return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeNotFound, "not found")
		}),
		plugintest.WithCapabilityHandler(pluginapi.CapModelImage, func(_ context.Context, _ pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			raw, _ := json.Marshal(pluginsdk.ImageGenResult{
				Model: "gpt-image-1",
				Images: []pluginsdk.GeneratedImage{{
					Ref:    "media://sess-nonblock/ok.png",
					Mime:   "image/png",
					Width:  512,
					Height: 512,
				}},
			})
			return pluginapi.CapabilityResult{Data: raw}, nil
		}),
	)

	out, err := h.CallTool(ToolName, json.RawMessage(`{"prompt":"sunny meadow"}`))
	if err != nil || out.Result.IsError {
		t.Fatalf("UpsertAsset failure must not block generation result: err=%v res=%+v", err, out.Result)
	}
	var det ToolOutputDetails
	if err := json.Unmarshal(out.Result.Details, &det); err != nil || len(det.Items) != 1 || det.Items[0].MediaRef != "media://sess-nonblock/ok.png" {
		t.Fatalf("unexpected details when UpsertAsset fails: %+v err=%v", det, err)
	}
}

func TestImageCardUIMountAndUnmountLifecycle(t *testing.T) {
	srv, _ := NewServer(pluginapi.Identity{})
	h := plugintest.New(t, srv,
		plugintest.WithSessionID("sess-mount"),
		plugintest.WithCapabilities(allImageCapabilities()...),
	)

	// 合法 image-card 工具卡槽位挂载与卸载均成功。
	if err := h.MountUI(pluginapi.UIMountRequest{
		SurfaceID: "tool-card:call-1",
		SlotID:    toolCardSlotID,
		Kind:      pluginapi.UISlotToolCard,
		MountSeq:  1,
	}); err != nil {
		t.Fatalf("MountUI(image-card) failed: %v", err)
	}
	if err := h.MountUI(pluginapi.UIMountRequest{
		SurfaceID: "tool-card:call-2",
		SlotID:    toolCardSlotID,
		Kind:      pluginapi.UISlotToolCard,
		MountSeq:  2,
	}); err != nil {
		t.Fatalf("MountUI(second image-card) failed: %v", err)
	}
	if err := h.UnmountUI(pluginapi.UIUnmountBody{
		SurfaceID: "tool-card:call-1",
		Reason:    "closed",
		MountSeq:  1,
	}); err != nil {
		t.Fatalf("UnmountUI(image-card) failed: %v", err)
	}

	// 已清除的旧画廊/开始页槽位与缺失 surfaceId 必须返回明确协议错误。
	invalidCases := []struct {
		name     string
		req      pluginapi.UIMountRequest
		wantCode pluginapi.Code
	}{
		{
			name: "missing_surface_id",
			req: pluginapi.UIMountRequest{
				SlotID: toolCardSlotID,
				Kind:   pluginapi.UISlotToolCard,
			},
			wantCode: pluginapi.CodeInvalidArgument,
		},
		{
			name: "removed_gallery_page",
			req: pluginapi.UIMountRequest{
				SurfaceID: "page:gallery",
				SlotID:    "gallery",
				Kind:      pluginapi.UISlotPage,
			},
			wantCode: pluginapi.CodeNotFound,
		},
		{
			name: "unknown_tool_card_slot",
			req: pluginapi.UIMountRequest{
				SurfaceID: "tool-card:bad",
				SlotID:    "gallery",
				Kind:      pluginapi.UISlotToolCard,
			},
			wantCode: pluginapi.CodeNotFound,
		},
		{
			name: "removed_start_pane_slot",
			req: pluginapi.UIMountRequest{
				SurfaceID: "start-image",
				SlotID:    "start-image",
				Kind:      pluginapi.UISlotStartPaneItem,
			},
			wantCode: pluginapi.CodeNotFound,
		},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			err := h.MountUI(tc.req)
			var perr *pluginapi.Error
			if !errors.As(err, &perr) || perr.Code != tc.wantCode {
				t.Fatalf("MountUI(%s) err = %v, want code %s", tc.name, err, tc.wantCode)
			}
		})
	}

	// 确认保持零业务 UI RPC 处理器（调用任何 ui.rpc 返回 CodeUnsupported）。
	_, rpcErr := h.CallUIRPC(pluginapi.UIRPCRequest{
		SurfaceID: "tool-card:call-2",
		Method:    "gallery.list",
	})
	var perr *pluginapi.Error
	if !errors.As(rpcErr, &perr) || perr.Code != pluginapi.CodeUnsupported {
		t.Fatalf("expected CodeUnsupported for ui.rpc, got %v", rpcErr)
	}
}

func waitForImageServerLocale(t *testing.T, srv *pluginsdk.Server, want string) {
	t.Helper()
	if srv.Locale() == want {
		return
	}
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	timeout := time.NewTimer(2 * time.Second)
	defer timeout.Stop()
	for {
		select {
		case <-ticker.C:
			if srv.Locale() == want {
				return
			}
		case <-timeout.C:
			t.Fatalf("timed out waiting for server locale=%q, got %q", want, srv.Locale())
		}
	}
}
