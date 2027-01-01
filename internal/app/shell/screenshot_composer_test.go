// screenshot_composer_test.go 验证外部插件纯图标 composer_item、动态设置左侧导航注册、窄栏退让防溢出及截屏手势校验。
package shell

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
	"github.com/wJiaaa/plume/pkg/uischema"

	deskmedia "plume/internal/app/desktop/media"
	"plume/internal/app/shell/pluginui"
	"plume/internal/app/shell/pluginui/htmlhost"
	"plume/internal/app/shell/screenhost"
	"plume/internal/app/shell/turnhost/sessionops"
	statenav "plume/internal/app/state/interaction/navigation"
	stateoverlay "plume/internal/app/state/interaction/overlay"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/workspace"
	"plume/internal/infra/locales"
	"plume/internal/infra/platform/screencap"
	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/ui/engines/pluginsurface"
)

// TestExternalComposerIconButtonDynamicSettingsNavAndMediaDraft 验证独立外部插件通过通用原语实现：
// 1) 纯图标 composer_item 显隐、点击携带 gestureToken 与窄栏防溢出；
// 2) settingsNavGroup 自动注册至设置左侧导航栏，卸载/清空后自动消失；
// 3) HostActionDraftInSession 支持通过 attachMediaRefs 将截屏 media:// 附件插入当前会话草稿。
func TestExternalComposerIconButtonDynamicSettingsNavAndMediaDraft(t *testing.T) {
	h := newHarness(t)
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
	h.app.Prefs.SetPermissionMode(string(agent.PermissionBypass))

	gestureMgr := htmlhost.NewManager(htmlhost.ManagerConfig{})
	t.Cleanup(gestureMgr.Close)
	h.app.PluginSurfaces.SetGestureIssuer(func(owner, generation, surfaceID, actionID, targetID string) (string, error) {
		return gestureMgr.IssueDeclarativeGesture(owner, generation, surfaceID, actionID, targetID)
	})
	var gotAction uischema.ActionEvent
	h.app.PluginSurfaces.SetActionCallback(func(_, _, _, _ string, ev uischema.ActionEvent) error {
		gotAction = ev
		return nil
	})

	enabled := true
	extAdapter := pluginui.NewExternalUIAdapter(pluginui.ExternalUIAdapterConfig{
		Surfaces: h.app.PluginSurfaces,
		CatalogFn: func() []pluginui.ExternalSlotEntry {
			if !enabled {
				return nil
			}
			return []pluginui.ExternalSlotEntry{{
				PluginID:    "com.plumeai.screenshot",
				DisplayName: "截屏",
				Generation:  "g1",
				Slot: pluginapi.UISlotDecl{
					Kind:             pluginapi.UISlotNativeSettings,
					ID:               "settings",
					Title:            "截屏",
					Icon:             "camera",
					SettingsNavGroup: pluginapi.SettingsNavAgent,
					Order:            70,
				},
			}}
		},
	})
	h.app.extUI = extAdapter

	// 1. 发布纯图标 composer_item 与 native_settings，验证按钮显示、点击携带 gestureToken。
	h.app.PluginSurfaces.SetSurfaces([]pluginsurface.Surface{
		{
			Owner: "com.plumeai.screenshot", OwnerName: "截屏", Generation: "g1", Revision: 1,
			Document: uischema.Document{
				SchemaVersion: uischema.SchemaVersion,
				Slot:          uischema.SlotComposerItem,
				ID:            "capture",
				Icon:          "camera",
				Tooltip:       "截屏 (⌥ A)",
			},
		},
		{
			Owner: "com.plumeai.screenshot", OwnerName: "截屏", Generation: "g1", Revision: 1,
			Document: uischema.Document{
				SchemaVersion: uischema.SchemaVersion,
				Slot:          uischema.SlotNativeSettings,
				ID:            "settings",
				Title:         "截屏",
				Subtitle:      "全局快捷键截屏",
				Nodes: []uischema.Node{
					{Kind: uischema.NodeToggle, ID: "enabled", Label: "启用屏幕截图", Value: true, SubmitOnChange: true},
				},
			},
		},
	})
	h.notifyAll()
	h.tester.Resize(1280, 760)
	h.settle()

	shotRect, ok := h.tester.Find("截屏 (⌥ A)")
	if !ok || shotRect.W <= 0 {
		t.Fatalf("发布纯图标 composer_item 后应显示圆形截图按钮，texts=%q", h.tester.Texts())
	}
	if err := h.tester.Click("截屏 (⌥ A)"); err != nil {
		t.Fatalf("点击外部截图按钮失败: %v", err)
	}
	h.settle()
	if gotAction.ActionID != "capture" || gotAction.GestureToken == "" {
		t.Fatalf("点击纯图标 composer_item 应提交 capture 且携带 gestureToken，got=%+v", gotAction)
	}

	// 2. 窄栏下按 Level 2 自动收起外部按钮，发送按钮绝不溢出卡片右边界。
	h.app.SetSidebarOpen(true)
	h.setPanelOpen(true)
	h.app.Prefs.SetPanelWidth(340)
	h.notifyAll()
	h.tester.Resize(960, 760)
	h.settle()
	inputRect, ok := h.tester.Find("消息")
	if !ok {
		t.Fatal("窄栏下未找到输入框")
	}
	sendRect, ok := h.tester.Find("发送")
	if !ok {
		t.Fatal("窄栏下未找到发送按钮")
	}
	if sendRect.X+sendRect.W > inputRect.X+inputRect.W+1-8 {
		t.Fatalf("窄栏下发送按钮溢出卡片边界：send=%+v input=%+v", sendRect, inputRect)
	}

	// 3. 打开设置弹窗：验证外部插件动态注册进「智能体与能力」分组并能渲染其原生设置页；停用后自动消失。
	h.tester.Resize(1280, 760)
	h.app.OpenSettings(statenav.SettingsSectionID("ext-settings:com.plumeai.screenshot"))
	h.notifyAll()
	h.settle()
	if !h.tester.HasText("截屏") || !h.tester.HasText("启用屏幕截图") {
		t.Fatalf("动态设置页未渲染外部插件配置，texts=%q", h.tester.Texts())
	}
	enabled = false
	extAdapter.InvalidateCatalogCache()
	h.app.OpenSettings(statenav.SecGeneral)
	h.notifyAll()
	h.settle()
	if h.tester.HasText("启用屏幕截图") {
		t.Fatalf("切离且停用外部插件后不应再显示其配置")
	}
	if len(h.app.settings.dialog.Plugins.SettingsNavEntries(locales.In("zh-Hans"))) != 0 {
		t.Fatalf("停用外部插件后动态设置左侧导航应自动清空")
	}

	// 4. 验证 HostActionDraftInSession 支持通过 attachMediaRefs 插入截屏图片附件。
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	mediaRef, err := (sessionops.PluginMediaStore{DataDir: h.app.DataDir, Store: h.store}).Save(
		context.Background(), sessionops.ScreenCaptureMediaSessionID, "image/png", buf.Bytes(),
	)
	if err != nil {
		t.Fatalf("save capture media failed: %v", err)
	}
	pluginRT := pluginruntime.NewWithOptions(h.app.DataDir, h.app.RT.Dispatch, func(string) bool { return true })
	t.Cleanup(func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = pluginRT.Close(closeCtx)
	})
	if rerr := pluginRT.RegisterTestInProcessPlugin(pluginruntime.TestInProcessPluginSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              "com.plumeai.screenshot",
			Version:         "1.0.0",
			DisplayName:     "截屏",
			API:             pluginapi.V2_15Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
			Capabilities: []pluginapi.CapabilityGrant{
				{Name: pluginapi.CapUIHostAction, Reason: "test"},
				{Name: pluginapi.CapScreenCapture, Reason: "test"},
			},
		},
		RunStream: func(rCtx context.Context, r io.Reader, w io.Writer) error {
			return pluginsdk.New(pluginapi.Identity{ID: "com.plumeai.screenshot", Version: "1.0.0", API: pluginapi.V2_15Range}).RunStream(rCtx, r, w)
		},
	}); rerr != nil {
		t.Fatalf("register screenshot plugin: %v", rerr)
	}
	if rerr := pluginRT.RefreshAndSync(context.Background()); rerr != nil {
		t.Fatalf("refresh pluginRT: %v", rerr)
	}
	h.app.pluginRT.Store(pluginRT)
	h.app.CloseSettings()
	actErrCh := make(chan error, 1)
	go func() {
		_, actErr := h.app.actions.Handle(context.Background(), "com.plumeai.screenshot", uischema.HostAction{
			Kind:         uischema.HostActionDraftInSession,
			GestureToken: gotAction.GestureToken,
			Payload: map[string]any{
				"append":          true,
				"attachMediaRefs": []any{mediaRef},
			},
		})
		actErrCh <- actErr
	}()
	var draftErr error
	h.applyUntil("HostActionDraftInSession 插入截屏图片附件", func() bool {
		select {
		case draftErr = <-actErrCh:
			return true
		default:
			return false
		}
	})
	if draftErr != nil {
		t.Fatalf("HostActionDraftInSession 失败: %v", draftErr)
	}
	if len(h.app.Composer.Attachments) != 1 {
		t.Fatalf("attachMediaRefs 应插入 1 个图片附件到当前输入框，got=%d", len(h.app.Composer.Attachments))
	}
}

type stubScreenHotkeyBinder struct {
	fn func()
}

func (b *stubScreenHotkeyBinder) Register(_ string, fn func()) error {
	b.fn = fn
	return nil
}

func (b *stubScreenHotkeyBinder) Unregister(_ string) { b.fn = nil }

type stubScreenWindow struct {
	onClosed func()
}

func (w *stubScreenWindow) Close() {
	if w.onClosed != nil {
		w.onClosed()
	}
}
func (w *stubScreenWindow) Focus() {}
func (w *stubScreenWindow) OnClosed(fn func()) func() {
	w.onClosed = fn
	return func() { w.onClosed = nil }
}

// TestScreenHostGesturesVerifyWithPluginUIManager 验证 screenhost 签发的快捷键与截屏手势令牌
// 必须来自 htmlhost.Manager 单源登记表，且能被 VerifyHostActionGesture 一次性核验通过，
// 同时拒绝重放、跨插件冒用与旧实例代际。
func TestScreenHostGesturesVerifyWithPluginUIManager(t *testing.T) {
	const (
		pluginID = "com.plumeai.screenshot"
		gen      = "inst:com.plumeai.screenshot:1"
	)
	mgr := htmlhost.NewManager(htmlhost.ManagerConfig{})
	t.Cleanup(mgr.Close)

	activeGen := gen
	issuer := mgr.NewActivePluginGestureIssuer(func(pid string) (string, bool) {
		if pid == pluginID && activeGen != "" {
			return activeGen, true
		}
		return "", false
	})

	binder := &stubScreenHotkeyBinder{}
	var gotShortcut pluginapi.ShortcutTriggeredEvent
	svc := screenhost.New(screenhost.Config{
		HotkeyBinder: binder,
		OnShortcutTriggered: func(_ string, ev pluginapi.ShortcutTriggeredEvent) {
			gotShortcut = ev
		},
		IssueGesture:        issuer,
		PermissionAllowedFn: func() bool { return true },
		CaptureScreenFn: func(context.Context) (*screencap.CaptureResult, error) {
			img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
			return &screencap.CaptureResult{Image: img, Bounds: img.Bounds(), Scale: 1}, nil
		},
		WindowFactory: func(mygo.WindowOptions) screenhost.WindowHandle { return &stubScreenWindow{} },
	})
	t.Cleanup(svc.CloseAll)

	if st, err := svc.RegisterShortcut(context.Background(), pluginID, "capture", "Alt+A", 1); err != nil || !st.Registered {
		t.Fatalf("RegisterShortcut failed: st=%+v err=%v", st, err)
	}
	if binder.fn == nil {
		t.Fatal("hotkey handler was not registered")
	}
	binder.fn()
	if gotShortcut.GestureToken == "" {
		t.Fatal("shortcut event must include a gestureToken")
	}
	if mgr.VerifyHostActionGesture("com.other.plugin", gen, "", string(uischema.HostActionDraftInSession), "", gotShortcut.GestureToken) {
		t.Fatal("gestureToken must be rejected for another plugin")
	}
	if mgr.VerifyHostActionGesture(pluginID, "inst:com.plumeai.screenshot:2", "", string(uischema.HostActionDraftInSession), "", gotShortcut.GestureToken) {
		t.Fatal("gestureToken must be rejected for a different generation")
	}
	if !mgr.VerifyHostActionGesture(pluginID, gen, "", string(uischema.HostActionDraftInSession), "", gotShortcut.GestureToken) {
		t.Fatalf("shortcut gestureToken %q was rejected by htmlhost.Manager.VerifyHostActionGesture", gotShortcut.GestureToken)
	}
	if mgr.VerifyHostActionGesture(pluginID, gen, "", string(uischema.HostActionDraftInSession), "", gotShortcut.GestureToken) {
		t.Fatalf("replayed shortcut gestureToken %q must be rejected", gotShortcut.GestureToken)
	}

	// 验证未运行的插件不会获签手势令牌，以及 capture 动作的签发令牌可经同一校验链通过。
	if tok := issuer(pluginID, "capture:copy"); tok == "" || !mgr.VerifyHostActionGesture(pluginID, gen, "", string(uischema.HostActionDraftInSession), "", tok) {
		t.Fatalf("capture gestureToken %q must verify for HostActionDraftInSession", tok)
	}
	activeGen = ""
	if tok := issuer(pluginID, "capture:copy"); tok != "" {
		t.Fatalf("inactive plugin must not receive gestureToken, got %q", tok)
	}
}

func makeScreenshotProbePNG(t *testing.T, w, h int, seed byte) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{
				R: byte((x*7 + y*3 + int(seed)*19) % 256),
				G: byte((x*5 + y*11 + int(seed)*31) % 256),
				B: byte((x*13 + y*17 + int(seed)*47) % 256),
				A: 255,
			})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode probe png: %v", err)
	}
	return buf.Bytes()
}

func serveScreenshotProbeStream(pluginID string, onInvoke func(pluginapi.ToolCall) pluginapi.ToolResult) func(context.Context, io.Reader, io.Writer) error {
	return func(ctx context.Context, r io.Reader, w io.Writer) error {
		br := bufio.NewReader(r)
		sendResp := func(id string, body any) {
			raw, _ := json.Marshal(body)
			env := pluginapi.Envelope{
				V:    pluginapi.ProtocolVersion,
				Kind: pluginapi.KindResponse,
				ID:   id,
				OK:   pluginapi.BoolPtr(true),
				Body: raw,
			}
			line, _ := json.Marshal(env)
			_, _ = w.Write(append(line, '\n'))
		}
		for {
			env, err := pluginapi.ReadFrame(br)
			if err != nil {
				if errors.Is(err, io.EOF) || ctx.Err() != nil {
					return nil
				}
				return err
			}
			if env.Kind != pluginapi.KindRequest {
				continue
			}
			switch env.Op {
			case pluginapi.OpHello:
				var req pluginapi.HelloRequest
				_ = json.Unmarshal(env.Body, &req)
				sendResp(env.ID, pluginapi.HelloResponse{
					PluginID:       pluginID,
					PluginVersion:  "1.0.0",
					ManifestSHA256: req.ManifestSHA256,
					Selected:       pluginapi.Version{Major: 2, Minor: 15},
					Nonce:          req.Nonce,
					Concurrency:    4,
				})
			case pluginapi.OpPing:
				sendResp(env.ID, map[string]any{"pong": true})
			case pluginapi.OpShutdown:
				sendResp(env.ID, map[string]any{"ok": true})
				return nil
			case pluginapi.OpToolCall:
				var call pluginapi.ToolCall
				_ = json.Unmarshal(env.Body, &call)
				sendResp(env.ID, onInvoke(call))
			default:
				sendResp(env.ID, map[string]any{"ok": true})
			}
		}
	}
}

// TestPluginScreenshotUnifiedMediaPipeline 验证插件截图落盘到展示、模型回传与删会话 GC 的完整统一媒体链路：
//  1. PluginMediaStore.Save 落盘 <DataDir>/media/blobs/<object_id> 并登记会话作用域 media_refs；
//  2. 插件工具经真实 wirePluginRuntimeV2/agentbridge 返回 media:// 引用时，本会话引用归一为单段 <object_id>，
//     跨会话与旧 _session 引用均在桥接层 fail-closed 拦截；
//  3. desktop/media 内联缩略图、media/thumbs/ 缓存、灯箱原图与 llm.ResolveWireImageBase64Budget 模型回传（含 media/wire/）全部命中；
//  4. 删除会话后执行统一 GC，回收孤立 blob/thumbs/wire，同时保留持久化 _imagegen 作品。
func TestPluginScreenshotUnifiedMediaPipeline(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	s1, err := h.store.Create(ctx)
	if err != nil {
		t.Fatalf("create s1: %v", err)
	}
	s2, err := h.store.Create(ctx)
	if err != nil {
		t.Fatalf("create s2: %v", err)
	}

	mediaStore := sessionops.PluginMediaStore{DataDir: h.app.DataDir, Store: h.store}
	pngS1 := makeScreenshotProbePNG(t, 1200, 800, 1)
	pngS2 := makeScreenshotProbePNG(t, 32, 24, 2)
	pngGen := makeScreenshotProbePNG(t, 24, 24, 3)

	refS1, err := mediaStore.Save(ctx, s1.ID, "image/png", pngS1)
	if err != nil {
		t.Fatalf("Save s1 screenshot: %v", err)
	}
	refS2, err := mediaStore.Save(ctx, s2.ID, "image/png", pngS2)
	if err != nil {
		t.Fatalf("Save s2 screenshot: %v", err)
	}
	refGen, err := mediaStore.Save(ctx, sessionops.ImageGenMediaSessionID, "image/png", pngGen)
	if err != nil {
		t.Fatalf("Save _imagegen image: %v", err)
	}
	wantObjS1 := strings.TrimPrefix(refS1, "media://"+s1.ID+"/")
	wantObjGen := strings.TrimPrefix(refGen, "media://"+sessionops.ImageGenMediaSessionID+"/")

	pluginRT := pluginruntime.NewWithOptions(h.app.DataDir, h.app.RT.Dispatch, func(string) bool { return true })
	t.Cleanup(func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = pluginRT.Close(closeCtx)
	})
	const probeID = "com.test.shot-probe"
	if err := pluginRT.RegisterTestInProcessPlugin(pluginruntime.TestInProcessPluginSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              probeID,
			DisplayName:     "Shot Probe",
			Version:         "1.0.0",
			API:             pluginapi.V2_15Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
			Capabilities:    []pluginapi.CapabilityGrant{{Name: pluginapi.CapMediaRW}},
			Tools: []pluginapi.ToolDef{{
				Name:        "capture",
				Description: "capture screenshot probe",
				ReadOnly:    true,
				InputSchema: json.RawMessage(`{"type":"object"}`),
			}},
		},
		RunStream: serveScreenshotProbeStream(probeID, func(pluginapi.ToolCall) pluginapi.ToolResult {
			return pluginapi.ToolResult{
				Content: "screenshot captured",
				Images: []pluginapi.MediaRef{
					{URI: refS1, MimeType: "image/png"},
					{URI: refS2, MimeType: "image/png"},
					{URI: "media://_session/" + wantObjS1, MimeType: "image/png"},
				},
			}
		}),
	}); err != nil {
		t.Fatalf("RegisterTestInProcessPlugin: %v", err)
	}
	unregV2, err := h.app.wirePluginRuntimeV2(pluginRT, h.store)
	if err != nil {
		t.Fatalf("wirePluginRuntimeV2: %v", err)
	}
	t.Cleanup(unregV2)
	if err := pluginRT.RefreshAndSync(ctx); err != nil {
		t.Fatalf("RefreshAndSync: %v", err)
	}

	// 1. 执行插件截图工具：仅 s1 合法截图通过鉴权并归一为单段 object_id，跨会话与旧 _session 均被拦截。
	out := runAgentToolWithHarness(t, h, pluginRT, probeID+"/capture", &agent.ToolContext{
		SessionID:  s1.ID,
		CallID:     "call-shot-probe-1",
		IsTopLevel: true,
		Scope:      workspace.Scope{CWD: h.app.DataDir},
	}, json.RawMessage(`{}`))
	if out.IsError {
		t.Fatalf("capture tool failed: %s", out.Content)
	}
	if len(out.Images) != 1 {
		t.Fatalf("期望仅放行 1 张本会话授权截图，实际=%+v", out.Images)
	}
	gotImg := out.Images[0]
	if gotImg.Path != wantObjS1 || !llm.IsSafeMediaObjectID(gotImg.Path) || strings.Contains(gotImg.Path, "/") {
		t.Fatalf("桥接后图片路径应为单段 object_id=%q，实际=%+v", wantObjS1, gotImg)
	}

	// 2. 落库工具结果后，桌面内联缩略图（含磁盘 thumbs 缓存）与灯箱原图均成功解析。
	if err := h.store.Append(ctx, s1.ID, llm.Message{
		Role: llm.RoleUser,
		Content: []llm.Content{{
			Type:      "tool_result",
			ToolUseID: "call-shot-probe-1",
			Result:    out.Content,
			Images:    out.Images,
		}},
	}); err != nil {
		t.Fatalf("append tool_result: %v", err)
	}
	mediaRoot := llm.MediaRoot(h.app.DataDir)

	var thumbSrc any
	h.applyUntil("内联截图缩略图解码就绪", func() bool {
		src, loading := deskmedia.MediaInlineThumbBitmapState(&h.app.App, gotImg.Path, "", gotImg.MediaType, deskmedia.MediaThumbCardMax)
		if src != nil && !loading {
			thumbSrc = src
			return true
		}
		return false
	})
	if thumbSrc == nil {
		t.Fatal("内联截图缩略图源不应为空")
	}
	thumbDiskPath := deskmedia.MediaThumbPath(mediaRoot, gotImg.Path, deskmedia.MediaThumbCardMax)
	if info, err := os.Stat(thumbDiskPath); err != nil || info.Size() == 0 {
		t.Fatalf("磁盘缩略图缓存应已写入 %q: err=%v", thumbDiskPath, err)
	}

	lbRaw, err := deskmedia.ReadLightboxImageBytes(&h.app.App, stateoverlay.LightboxImage{Path: gotImg.Path})
	if err != nil || !bytes.Equal(lbRaw, pngS1) {
		t.Fatalf("灯箱原图字节读取异常: len=%d want=%d err=%v", len(lbRaw), len(pngS1), err)
	}
	h.applyUntil("灯箱原图位图源就绪", func() bool {
		src, loading := deskmedia.ResolveLightboxSource(&h.app.App, stateoverlay.LightboxImage{Path: gotImg.Path})
		return src != nil && !loading
	})

	// 3. LLM 多模态回传解析：成功输出可解码 Base64 并在 media/wire/ 写入压缩缓存。
	wireMT, wireB64, err := llm.ResolveWireImageBase64Budget(gotImg, mediaRoot, 9)
	if err != nil || wireMT == "" || wireB64 == "" {
		t.Fatalf("ResolveWireImageBase64Budget 失败: mt=%q len=%d err=%v", wireMT, len(wireB64), err)
	}
	wireRaw, err := base64.StdEncoding.DecodeString(wireB64)
	if err != nil {
		t.Fatalf("wire base64 非法: %v", err)
	}
	if _, _, err := image.Decode(bytes.NewReader(wireRaw)); err != nil {
		t.Fatalf("wire 回传图片无法解码: %v", err)
	}
	wireEntries, err := os.ReadDir(llm.MediaWireDir(mediaRoot))
	if err != nil || len(wireEntries) == 0 {
		t.Fatalf("1200x800 截图按 9 图预算回传后应写入 media/wire 缓存: entries=%v err=%v", wireEntries, err)
	}

	// 4. 删除源会话并执行统一 GC：清理 s1 孤立 blob/thumbs/wire，保留持久化 _imagegen 作品。
	if err := h.store.Delete(ctx, s1.ID); err != nil {
		t.Fatalf("Delete s1: %v", err)
	}
	if _, err := h.store.GarbageCollectMediaWithGrace(ctx, mediaRoot, nil, 0); err != nil {
		t.Fatalf("GarbageCollectMediaWithGrace: %v", err)
	}
	if _, err := os.Stat(filepath.Join(llm.MediaBlobsDir(mediaRoot), wantObjS1)); !os.IsNotExist(err) {
		t.Fatalf("孤立 blob 应被统一 GC 清除，stat err=%v", err)
	}
	if _, err := os.Stat(thumbDiskPath); !os.IsNotExist(err) {
		t.Fatalf("孤立缩略图应被统一 GC 清除，stat err=%v", err)
	}
	if leftWire, _ := os.ReadDir(llm.MediaWireDir(mediaRoot)); len(leftWire) != 0 {
		t.Fatalf("孤立 wire 缓存应被统一 GC 清除，剩余=%v", leftWire)
	}
	if _, err := os.Stat(filepath.Join(llm.MediaBlobsDir(mediaRoot), wantObjGen)); err != nil {
		t.Fatalf("持久化 _imagegen 作品 blob 不得被 GC 误删: %v", err)
	}
	if _, gotGen, err := mediaStore.Read(ctx, s2.ID, refGen); err != nil || !bytes.Equal(gotGen, pngGen) {
		t.Fatalf("删除 s1 后 _imagegen 作品应仍可读: err=%v", err)
	}
}
