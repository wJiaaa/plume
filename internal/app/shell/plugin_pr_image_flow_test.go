// plugin_pr_image_flow_test.go 在无头壳层中验证生图纯契约插件及宿主原生富视图：
//  1. image_generate 父子谱系、画廊灯箱联动与 media:// 跨会话越权附加拦截；
//  2. 开始页生图摘要渲染及跳转路由。
package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	setproviders "plume/internal/app/settings/providers"
	"sync/atomic"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/shell/pluginops/actions"
	"plume/internal/app/shell/pluginops/capabilities"
	"plume/internal/app/shell/turnhost/sessionops"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/infra/locales"
	opsimage "plume/internal/plugin/builtin/ops/image"
	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/plugin/runtime/capext"
	"plume/internal/plugin/runtime/capext/media"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

type plan08MockImageModelOps struct {
	base    capext.ModelOps
	dataDir string
	store   *session.Store
	seq     atomic.Int64
}

func (m *plan08MockImageModelOps) Complete(ctx context.Context, req capext.ModelCompleteRequest) (capext.ModelCompleteResponse, error) {
	if m.base != nil {
		return m.base.Complete(ctx, req)
	}
	return capext.ModelCompleteResponse{}, nil
}

func (m *plan08MockImageModelOps) ScanUsage(ctx context.Context, req capext.UsageScanRequest) (json.RawMessage, error) {
	if m.base != nil {
		return m.base.ScanUsage(ctx, req)
	}
	return json.RawMessage(`{}`), nil
}

func (m *plan08MockImageModelOps) GenerateImage(ctx context.Context, req media.ModelImageRequest) (media.ModelImageResponse, error) {
	idx := int(m.seq.Add(1))
	pngBytes := makePlan08SolidPNG(12, 12, color.RGBA{R: uint8(40 * idx), G: 120, B: 210, A: 255})
	ref, err := (sessionops.PluginMediaStore{DataDir: m.dataDir, Store: m.store}).Save(ctx, sessionops.ImageGenMediaSessionID, "image/png", pngBytes)
	if err != nil {
		return media.ModelImageResponse{}, err
	}
	return media.ModelImageResponse{
		Images: []media.ImageResult{{
			Ref:     ref,
			MIME:    "image/png",
			Width:   12,
			Height:  12,
			Caption: req.Prompt,
		}},
		MediaRef: ref,
		MIME:     "image/png",
	}, nil
}

func makePlan08SolidPNG(w, h int, c color.RGBA) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func setupPlan08AcceptanceHarness(t *testing.T) (*harness, *pluginruntime.Runtime) {
	t.Helper()
	h := newHarness(t)
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
	h.app.Prefs.ReduceMotion = "on"

	pluginRT := pluginruntime.NewWithOptions(h.app.DataDir, h.app.RT.Dispatch, func(id string) bool {
		return h.app.RT.Config().IsPluginEnabled(id, true)
	})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = pluginRT.Close(ctx)
	})
	h.app.pluginRT.Store(pluginRT)
	h.app.PluginSurfaces.SetActionCallback(pluginRT.OnAction)
	pluginRT.Attach(h.app.PluginSurfaces.SetSurfaces)
	if err := h.app.bootstrapBuiltinPlugins(pluginRT, h.app.DataDir); err != nil {
		t.Fatal(err)
	}
	unregV2, err := h.app.wirePluginRuntimeV2(pluginRT, h.store)
	if err != nil {
		t.Fatalf("wirePluginRuntimeV2 failed: %v", err)
	}
	t.Cleanup(unregV2)

	h.tester.SetLocale("zh-Hans")
	h.tester.Resize(1440, 900)
	h.applyUntil("纯契约内置插件 plume.image 就绪", func() bool {
		for _, e := range pluginRT.CatalogSnapshot() {
			if e.ID == opsimage.PluginID && e.Phase == "ready" {
				return true
			}
		}
		return false
	})
	h.settle()
	return h, pluginRT
}

func buildPlan08CapextDeps(t *testing.T, h *harness, pluginRT *pluginruntime.Runtime) capext.Deps {
	t.Helper()
	backend := capabilities.NewBackend(capabilities.BackendDeps{
		RT:          h.app.RT,
		PluginRT:    pluginRT,
		Store:       h.store,
		DataDir:     h.app.DataDir,
		ProviderReg: h.app.ProviderRegistry,
	})
	desktop := capabilities.NewDesktop(backend, capabilities.DesktopDeps{
		App:                &h.app.App,
		Steward:            h.app.steward,
		SendToSession:      h.app.turns.SendToSession,
		ApplyComposerDraft: h.app.sessions.ApplyComposerDraft,
		StopSession:        h.app.turns.StopSession,
		ReloadSessions:     h.app.sessions.ReloadSessions,
		FormatModels:       setproviders.FormatCapextModels,
		ResolveTurnModel:   func(want string) (agent.Model, string) { return setproviders.ResolveTurnModel(&h.app.App, want) },
		RunTextCompletion:  setproviders.RunTextCompletion,
	})
	capDeps, err := capabilities.BuildCapextDeps(capabilities.BindOptions{
		Backend: backend,
		Desktop: desktop,
		Steward: h.app.steward,
		ExtraDeps: func(deps *capext.Deps) error {
			deps.DesktopOps = h.app.screenHost
			deps.WorktreeOps = h.app.sessions.WorktreeOps(h.store)
			h.app.collab.BindCapextDeps(deps, h.store)
			deps.WebHost = h.app.web
			return nil
		},
	})
	if err != nil {
		t.Fatalf("capabilities.BuildCapextDeps failed: %v", err)
	}
	return capDeps
}

func TestImageGenerateToolCardGalleryLightboxLineageAndAttachAuth(t *testing.T) {
	h, pluginRT := setupPlan08AcceptanceHarness(t)

	// 覆写 ModelOps 注入受控 PNG 生成桩，复用真实 PluginMediaStore 落盘。
	capDeps := buildPlan08CapextDeps(t, h, pluginRT)
	capDeps.ModelOps = &plan08MockImageModelOps{base: capDeps.ModelOps, dataDir: h.app.DataDir, store: h.store}
	pluginRT.BindExtendedCapabilities(capDeps)

	wsDir := t.TempDir()
	s1, err := h.store.CreateWithOptions(context.Background(), session.CreateOptions{
		Title:     "视觉设计会话",
		CWD:       wsDir,
		ProjectID: "proj-art",
	})
	if err != nil {
		t.Fatalf("create s1: %v", err)
	}
	sOther, err := h.store.CreateWithOptions(context.Background(), session.CreateOptions{
		Title:     "他人私有会话",
		CWD:       wsDir,
		ProjectID: "proj-art",
	})
	if err != nil {
		t.Fatalf("create sOther: %v", err)
	}
	h.app.Sessions = append(h.app.Sessions, s1, sOther)
	h.app.sessions.OpenSession(s1.ID)
	waitSessionLoaded(t, h, s1.ID)

	// 为隔离会话 sOther 落盘一张受保护私有图片，用于验证跨会话附加与剪贴板越权拦截。
	mediaStore := sessionops.PluginMediaStore{DataDir: h.app.DataDir, Store: h.store}
	otherRef, err := mediaStore.Save(
		context.Background(), sOther.ID, "image/png",
		makePlan08SolidPNG(8, 8, color.RGBA{R: 220, G: 40, B: 40, A: 255}),
	)
	if err != nil {
		t.Fatalf("save other session image: %v", err)
	}

	// 1. 连续调用两次 image_generate（第二次引用第一张 media:// 引用），在插件 KV 中建立父子谱系。
	in1, _ := json.Marshal(map[string]any{
		"prompt":       "cyberpunk skyline base",
		"aspect_ratio": "1:1",
	})
	out1 := runAgentToolWithHarness(t, h, pluginRT, "plume.image/image_generate", &agent.ToolContext{
		SessionID:  s1.ID,
		CallID:     "call-plan08-img-1",
		IsTopLevel: true,
		Scope:      workspace.Scope{CWD: wsDir},
	}, in1)
	if out1.IsError {
		t.Fatalf("第一次 image_generate 失败: %s", out1.Content)
	}
	var det1 opsimage.ToolOutputDetails
	if err := json.Unmarshal(out1.Details, &det1); err != nil || len(det1.MediaRefs) != 1 {
		t.Fatalf("第一次 image_generate details 异常: err=%v raw=%s", err, out1.Details)
	}
	ref1 := det1.MediaRefs[0]

	in2, _ := json.Marshal(map[string]any{
		"prompt":       "cyberpunk skyline neon rain",
		"images":       []string{ref1},
		"aspect_ratio": "1:1",
	})
	out2 := runAgentToolWithHarness(t, h, pluginRT, "plume.image/image_generate", &agent.ToolContext{
		SessionID:  s1.ID,
		CallID:     "call-plan08-img-2",
		IsTopLevel: true,
		Scope:      workspace.Scope{CWD: wsDir},
	}, in2)
	if out2.IsError {
		t.Fatalf("第二次 image_generate（带谱系改图）失败: %s", out2.Content)
	}
	var det2 opsimage.ToolOutputDetails
	if err := json.Unmarshal(out2.Details, &det2); err != nil || len(det2.MediaRefs) != 1 {
		t.Fatalf("第二次 image_generate details 异常: err=%v raw=%s", err, out2.Details)
	}
	ref2 := det2.MediaRefs[0]

	// 2. 渲染对话流原生 media_gallery 工具卡，点击「在画廊中打开」经 HostActionOpenPanel 路由至画廊独立页。
	palSig := ui.NewSignal(theme.Compute(false, s.Color{}, 0))
	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Column().Style(s.Width(s.Fill), s.Padding(12)).Children(func() {
			h.app.extUI.BuildToolCard(locales.In("zh-Hans"), stateplugins.ToolCardReq{
				SessionID: s1.ID,
				CallID:    "call-plan08-img-2",
				ToolName:  "plume.image/image_generate",
				Input:     in2,
				Details:   out2.Details,
				Summary:   out2.Summary,
				Done:      true,
				Width:     640,
			})
		})
	}, 720, 420)
	t.Cleanup(func() {
		assertTesterDiagnosticsClean(t, tt)
		tt.Close()
	})
	tt.SetLocale("zh-Hans")
	tt.Advance(200 * time.Millisecond)
	tt.Frame()

	// V18 1:1 还原极简卡片布局：呈现尺寸与「查看大图」入口（操作菜单置于右键菜单而非内联按钮条）。
	if !tt.HasText("12×12") || !tt.HasText(locales.ImgGenMenuView()) {
		t.Fatalf("V18 生图工具卡缺少预期尺寸或查看大图入口，实际文本=%q", tt.Texts())
	}

	// 工具卡切暗色主题验证零违例后切回浅色。
	palSig.Set(theme.Compute(true, s.Color{}, 0))
	tt.SetDark(true)
	tt.Advance(240 * time.Millisecond)
	tt.Frame()
	palSig.Set(theme.Compute(false, s.Color{}, 0))
	tt.SetDark(false)
	tt.Advance(120 * time.Millisecond)
	tt.Frame()

	// 3. 打开主壳画廊独立页（V17），验证两张生成作品、父子谱系（2 步）并通过受控附加将授权图片挂入活跃会话。
	h.app.actions.OpenPluginSlot(opsimage.PluginID, "gallery")
	m := locales.In("zh-Hans")
	h.applyUntil("画廊独立页加载两张生成作品", func() bool {
		h.tester.Frame()
		return h.app.MainWindow().ActivePluginRailPage == "ext:plume.image:gallery" &&
			h.tester.HasText(m.GalleryCountLabel(2))
	})

	if err := h.tester.Click("cyberpunk skyline neon rain"); err != nil {
		// 若画廊卡片以缩略图呈现而非全文标题，点击「2」步谱系徽标或直接切入第一张卡片详情。
		if _, found := h.tester.Find(m.GalleryChainTip(2)); found {
			_ = h.tester.Click(m.GalleryChainTip(2))
		}
	}
	h.applyUntil("画廊详情展示父子谱系与提示词", func() bool {
		h.tester.Frame()
		return h.tester.HasText(m.GalleryDetailLineage()) &&
			h.tester.HasText(m.GalleryStepsCount(2)) &&
			h.tester.HasText("cyberpunk skyline neon rain")
	})

	// 经主壳统一附加动作回流，将已授权的衍生图 media:// 附加至活跃会话输入框。
	if _, err := h.app.actions.ApplyImageNativeActionOutcome(pluginsurface.View{SessionID: s1.ID}, false, pluginapi.MediaGalleryActionResponse{
		OK:              true,
		AttachMediaRefs: []string{ref2},
	}); err != nil {
		t.Fatalf("ApplyImageNativeActionOutcome 附加已授权图片失败: %v", err)
	}
	expectedAbsPath, _, err := mediaStore.ResolveMediaFile(context.Background(), ref2)
	if err != nil {
		t.Fatalf("resolve ref2 failed: %v", err)
	}
	h.applyUntil("已授权 media:// 图片附加至活跃会话输入框", func() bool {
		for _, att := range h.app.ActivePane().EnsureComposer().Attachments {
			if filepath.Clean(att.SourcePath) == filepath.Clean(expectedAbsPath) {
				return true
			}
		}
		return false
	})

	// 4. 安全边界回归：未授权跨会话 media:// 引用必须在输入框附加与剪贴板复制路径被严格拦截。
	if got := actions.ResolveAuthorizedAttachMediaPaths(context.Background(), mediaStore, s1.ID, []any{otherRef}); len(got) != 0 {
		t.Fatalf("跨会话未授权 media:// 附加必须被拦截，实际放行=%v", got)
	}
	if got := actions.ResolveAuthorizedAttachMediaPaths(context.Background(), mediaStore, s1.ID, []any{ref2, otherRef}); len(got) != 0 {
		t.Fatalf("包含越权引用的混合附加批次必须整批拒绝，实际放行=%v", got)
	}
	if got := actions.ResolveAuthorizedAttachMediaPaths(context.Background(), mediaStore, s1.ID, []any{ref2}); len(got) != 1 || filepath.Clean(got[0]) != filepath.Clean(expectedAbsPath) {
		t.Fatalf("同会话已授权 media:// 应解析为本地落盘文件，got=%v want=%q", got, expectedAbsPath)
	}
	if _, statErr := os.Stat(expectedAbsPath); statErr != nil {
		t.Fatalf("已授权落盘图片文件缺失: %v", statErr)
	}

	var copiedPNG []byte
	h.app.Host.WriteClipboardImage = func(pngData []byte) error {
		copiedPNG = append([]byte(nil), pngData...)
		return nil
	}
	var denyErr error
	h.runOffUI(func() {
		denyErr = h.app.actions.CopyAuthorizedDeviceMediaImage(otherRef)
	})
	if denyErr == nil || errors.Is(denyErr, context.DeadlineExceeded) {
		t.Fatalf("跨会话未授权 media:// 剪贴板复制必须被授权校验明确拦截（不得为空或 CallUI 超时），实际=%v", denyErr)
	}
	if len(copiedPNG) != 0 {
		t.Fatal("越权剪贴板复制被拦截时不得写入剪贴板")
	}
	// 与真实 media_gallery.action 一致，从受控后台协程触发 CopyAuthorizedDeviceMediaImage 并泵送 UI 队列。
	var copyErr error
	h.runOffUI(func() {
		copyErr = h.app.actions.CopyAuthorizedDeviceMediaImage(ref2)
	})
	if copyErr != nil {
		t.Fatalf("同会话已授权图片剪贴板复制失败: %v", copyErr)
	}
	if len(copiedPNG) == 0 {
		t.Fatal("同会话已授权图片剪贴板复制未写入 PNG 字节")
	}

	assertTesterDiagnosticsClean(t, tt)
	assertTesterDiagnosticsClean(t, h.tester)
}

func TestStartPaneImageSummaryRenderAndRouting(t *testing.T) {
	h, pluginRT := setupPlan08AcceptanceHarness(t)

	capDeps := buildPlan08CapextDeps(t, h, pluginRT)
	capDeps.ModelOps = &plan08MockImageModelOps{base: capDeps.ModelOps, dataDir: h.app.DataDir, store: h.store}
	pluginRT.BindExtendedCapabilities(capDeps)

	wsDir := t.TempDir()
	s1, err := h.store.CreateWithOptions(context.Background(), session.CreateOptions{
		Title:     "开始页生图汇总验证",
		CWD:       wsDir,
		ProjectID: "proj-start",
	})
	if err != nil {
		t.Fatalf("create s1: %v", err)
	}
	h.app.Sessions = append(h.app.Sessions, s1)
	h.app.sessions.OpenSession(s1.ID)
	waitSessionLoaded(t, h, s1.ID)

	// 1. 执行 image_generate 发布生图 StartPaneItem。
	imgInput, _ := json.Marshal(map[string]any{
		"prompt":       "startpane aurora cover",
		"aspect_ratio": "16:9",
	})
	imgOut := runAgentToolWithHarness(t, h, pluginRT, "plume.image/image_generate", &agent.ToolContext{
		SessionID:  s1.ID,
		CallID:     "call-plan08-start-img-1",
		IsTopLevel: true,
		Scope:      workspace.Scope{CWD: wsDir},
	}, imgInput)
	if imgOut.IsError {
		t.Fatalf("image_generate 失败: %s", imgOut.Content)
	}

	// 2. 打开真实右侧 PanelStart，验证 AI 生图摘要项正常渲染。
	h.resetPanelToStart()
	h.app.Signals.Notify(kit.DomainPanel, kit.DomainPlugins)

	const imgStartSubtitle = "startpane aurora cover"
	h.applyUntil("真实 startpane 渲染生图 StartPaneItem", func() bool {
		h.tester.Frame()
		return h.tester.HasText(imgStartSubtitle) &&
			h.tester.HasText("1 张图片")
	})

	// 3. 点击生图 StartPaneItem 直接经 TargetSlotID 路由至画廊独立页。
	if err := h.tester.Click(imgStartSubtitle); err != nil {
		t.Fatalf("点击 startpane 生图摘要项失败: %v", err)
	}
	h.applyUntil("点击生图 StartPaneItem 路由至画廊独立页", func() bool {
		h.tester.Frame()
		return h.app.MainWindow().ActivePluginRailPage == "ext:plume.image:gallery" &&
			h.tester.HasText("startpane aurora cover")
	})

	// 退出画廊后验证 openPluginSlot 也可独立路由至画廊独立页。
	h.app.MainWindow().ActivePluginRailPage = ""
	h.app.Signals.Notify(kit.DomainLayout, kit.DomainPanel)
	h.settle()
	h.app.actions.OpenPluginSlot(opsimage.PluginID, "gallery")
	h.applyUntil("openPluginSlot 路由至画廊独立页", func() bool {
		h.tester.Frame()
		return h.app.MainWindow().ActivePluginRailPage == "ext:plume.image:gallery" &&
			h.tester.HasText("startpane aurora cover")
	})

	// 暗色主题切换与响应式诊断清洁验证。
	h.app.Prefs.Theme = "dark"
	h.tester.SetDark(true)
	h.app.Signals.Notify(kit.DomainTheme)
	h.tester.Advance(300 * time.Millisecond)
	h.settle()
	h.app.Prefs.Theme = "light"
	h.tester.SetDark(false)
	h.app.Signals.Notify(kit.DomainTheme)
	h.settle()
	assertTesterDiagnosticsClean(t, h.tester)
}

func mustMarshalJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("json.Marshal(%T) failed: %v", v, err)
	}
	return json.RawMessage(raw)
}
