// host_action_media_test.go 验证 HostActionOpenSession 离页、HostActionDraftInSession 的 openSession 导航，
// 以及 HostActionSend 附带 attachMediaRefs（含空文本仅发标绘图）在空闲直发与忙碌/有草稿降级分支的契约。
package actions

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/app/shell/turnhost/sessionops"
	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/commands"
	"plume/internal/core/session"
	pluginruntime "plume/internal/plugin/runtime"
)

func makeActionTestPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	img.Set(0, 0, color.RGBA{R: 255, G: 80, B: 40, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func TestHostActionOpenSessionDraftOpenAndSendMediaLifecycle(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	app, rt, uiLoop := newTestAppWithSerialUI(t, dataDir)

	sess, err := rt.Data.Store.CreateWithOptions(ctx, session.CreateOptions{Title: "画廊来源会话"})
	if err != nil {
		t.Fatal(err)
	}
	uiLoop.Run(func() {
		app.InsertSessionSummary(sess, 0)
		app.AttachSessionView(sess.ID, &state.SessionView{Id: sess.ID})
		app.MainWindow().ActivePluginRailPage = "ext:com.plumeai.gallery:gallery"
	})

	mediaStore := sessionops.PluginMediaStore{DataDir: dataDir, Store: rt.Data.Store}
	genRef, err := mediaStore.Save(ctx, sessionops.ImageGenMediaSessionID, "image/png", makeActionTestPNG(t))
	if err != nil {
		t.Fatal(err)
	}

	var openedSessions []string
	var directSentText string
	var directSentAtts int
	var draftedText string
	var draftedAppend bool
	var draftedPaths []string
	sendShouldAccept := true

	pluginRT := pluginruntime.NewWithOptions(dataDir, rt.Dispatch, func(string) bool { return true })
	t.Cleanup(func() { _ = pluginRT.Close(ctx) })
	if rerr := pluginRT.RegisterTestInProcessPlugin(pluginruntime.TestInProcessPluginSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              "com.plumeai.gallery",
			Version:         "1.0.0",
			DisplayName:     "Gallery",
			API:             pluginapi.V2_15Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
			Capabilities: []pluginapi.CapabilityGrant{
				{Name: pluginapi.CapUIHostAction, Reason: "test"},
				{Name: pluginapi.CapMediaRW, Reason: "test"},
			},
		},
		RunStream: func(rCtx context.Context, r io.Reader, w io.Writer) error {
			return pluginsdk.New(pluginapi.Identity{ID: "com.plumeai.gallery", Version: "1.0.0", API: pluginapi.V2_15Range}).RunStream(rCtx, r, w)
		},
	}); rerr != nil {
		t.Fatalf("register gallery plugin: %v", rerr)
	}
	if err := pluginRT.RefreshAndSync(ctx); err != nil {
		t.Fatal(err)
	}

	h := New(Deps{
		App:      app,
		RT:       rt,
		DataDir:  dataDir,
		PluginRT: func() *pluginruntime.Runtime { return pluginRT },
		OpenSession: func(sessionID string) {
			openedSessions = append(openedSessions, sessionID)
		},
		SendToView: func(_ *state.SessionView, _ bool, raw string, atts []pane.PendingAttachment, _ []pane.DraftQuote, _ commands.Delivery, _ bool) bool {
			directSentText = raw
			directSentAtts = len(atts)
			return sendShouldAccept
		},
		ApplyComposerDraft: func(_ state.DraftTarget, text string, appendMode bool, attachPaths []string) {
			draftedText = text
			draftedAppend = appendMode
			draftedPaths = append([]string(nil), attachPaths...)
		},
	})
	defer h.Close()

	// 1. HostActionOpenSession 打开会话前离开当前插件独立页。
	if _, err := h.Handle(ctx, "com.plumeai.gallery", uischema.HostAction{
		Kind:         uischema.HostActionOpenSession,
		Target:       sess.ID,
		GestureToken: "g-open",
	}); err != nil {
		t.Fatalf("HostActionOpenSession failed: %v", err)
	}
	var railAfterOpen string
	uiLoop.Run(func() { railAfterOpen = app.MainWindow().ActivePluginRailPage })
	if railAfterOpen != "" || len(openedSessions) != 1 || openedSessions[0] != sess.ID {
		t.Fatalf("OpenSession 应离开插件页并打开会话：rail=%q opened=%v", railAfterOpen, openedSessions)
	}

	// 2. HostActionDraftInSession 带 openSession=true 时先离页并打开目标会话再写草稿。
	uiLoop.Run(func() { app.MainWindow().ActivePluginRailPage = "ext:com.plumeai.gallery:gallery" })
	if _, err := h.Handle(ctx, "com.plumeai.gallery", uischema.HostAction{
		Kind:   uischema.HostActionDraftInSession,
		Target: sess.ID,
		Payload: map[string]any{
			"text":            "参考这张图",
			"append":          true,
			"openSession":     true,
			"attachMediaRefs": []any{genRef},
		},
		GestureToken: "g-draft-open",
	}); err != nil {
		t.Fatalf("HostActionDraftInSession(openSession) failed: %v", err)
	}
	uiLoop.Run(func() { railAfterOpen = app.MainWindow().ActivePluginRailPage })
	if railAfterOpen != "" || len(openedSessions) != 2 || draftedText != "参考这张图" || !draftedAppend || len(draftedPaths) != 1 {
		t.Fatalf("DraftInSession(openSession) 状态异常：rail=%q opened=%v text=%q append=%v paths=%v",
			railAfterOpen, openedSessions, draftedText, draftedAppend, draftedPaths)
	}

	// 3. HostActionSend 空闲无草稿 + 空文本 + 非空 attachMediaRefs：放行直发并返回 sent=true, mode=sent。
	uiLoop.Run(func() { app.MainWindow().ActivePluginRailPage = "ext:com.plumeai.gallery:gallery" })
	rawSend, err := h.Handle(ctx, "com.plumeai.gallery", uischema.HostAction{
		Kind:   uischema.HostActionSend,
		Target: sess.ID,
		Payload: map[string]any{
			"text":            "",
			"openSession":     true,
			"attachMediaRefs": []any{genRef},
		},
		GestureToken: "g-send-empty-text",
	})
	if err != nil {
		t.Fatalf("HostActionSend 空文本+标绘图直发失败: %v", err)
	}
	var sendRes map[string]any
	if err := json.Unmarshal(rawSend, &sendRes); err != nil || sendRes["sent"] != true || sendRes["mode"] != "sent" || sendRes["sessionId"] != sess.ID {
		t.Fatalf("期望直发返回 sent=true mode=sent，实际 raw=%s err=%v", rawSend, err)
	}
	if directSentText != "" || directSentAtts != 1 {
		t.Fatalf("SendToView 应收到空文本与 1 个附件，实际 text=%q atts=%d", directSentText, directSentAtts)
	}

	// 4. 会话正在生成（Cancel != nil）时，空文本+标绘图安全降级为追加写草稿并返回 sent=false, mode=drafted。
	draftedText = "sentinel"
	draftedPaths = nil
	uiLoop.Run(func() {
		app.Views[sess.ID].Cancel = func() {}
	})
	rawBusy, err := h.Handle(ctx, "com.plumeai.gallery", uischema.HostAction{
		Kind:   uischema.HostActionSend,
		Target: sess.ID,
		Payload: map[string]any{
			"text":            "",
			"openSession":     true,
			"attachMediaRefs": []any{genRef},
		},
		GestureToken: "g-send-busy",
	})
	if err != nil {
		t.Fatalf("HostActionSend 忙碌降级草稿失败: %v", err)
	}
	var busyRes map[string]any
	if err := json.Unmarshal(rawBusy, &busyRes); err != nil || busyRes["sent"] != false || busyRes["mode"] != "drafted" || busyRes["sessionId"] != sess.ID {
		t.Fatalf("忙碌态应返回 sent=false mode=drafted，实际 raw=%s err=%v", rawBusy, err)
	}
	if draftedText != "" || !draftedAppend || len(draftedPaths) != 1 {
		t.Fatalf("忙碌态降级写草稿参数不符：text=%q append=%v paths=%v", draftedText, draftedAppend, draftedPaths)
	}

	// 5. 未授权跨会话 attachMediaRefs 必须报错拒绝。
	if _, err := h.Handle(ctx, "com.plumeai.gallery", uischema.HostAction{
		Kind:   uischema.HostActionSend,
		Target: sess.ID,
		Payload: map[string]any{
			"text":            "edit",
			"openSession":     true,
			"attachMediaRefs": []any{"media://other-sess/secret.png"},
		},
		GestureToken: "g-send-unauth",
	}); err == nil {
		t.Fatal("未授权 attachMediaRefs 必须拒绝")
	}
}

func TestHostActionAttachMediaRefsCapabilityGate(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	app, rt, uiLoop := newTestAppWithSerialUI(t, dataDir)

	sess, err := rt.Data.Store.CreateWithOptions(ctx, session.CreateOptions{Title: "权限门控会话"})
	if err != nil {
		t.Fatal(err)
	}
	uiLoop.Run(func() {
		app.InsertSessionSummary(sess, 0)
		app.AttachSessionView(sess.ID, &state.SessionView{Id: sess.ID})
	})

	mediaStore := sessionops.PluginMediaStore{DataDir: dataDir, Store: rt.Data.Store}
	genRef, err := mediaStore.Save(ctx, sessionops.ImageGenMediaSessionID, "image/png", makeActionTestPNG(t))
	if err != nil {
		t.Fatal(err)
	}
	shotRef, err := mediaStore.Save(ctx, sessionops.ScreenCaptureMediaSessionID, "image/png", makeActionTestPNG(t))
	if err != nil {
		t.Fatal(err)
	}

	pluginRT := pluginruntime.NewWithOptions(dataDir, rt.Dispatch, func(string) bool { return true })
	t.Cleanup(func() { _ = pluginRT.Close(ctx) })

	registerCapPlugin := func(id string, caps ...pluginapi.Capability) {
		grants := make([]pluginapi.CapabilityGrant, 0, len(caps))
		for _, c := range caps {
			grants = append(grants, pluginapi.CapabilityGrant{Name: c, Reason: "test"})
		}
		if rerr := pluginRT.RegisterTestInProcessPlugin(pluginruntime.TestInProcessPluginSpec{
			Manifest: pluginapi.Manifest{
				ManifestVersion: pluginapi.ManifestVersion,
				ID:              id,
				Version:         "1.0.0",
				DisplayName:     id,
				API:             pluginapi.V2_15Range,
				Runtime:         pluginapi.RuntimeNativeBin,
				Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
				Capabilities:    grants,
			},
			RunStream: func(rCtx context.Context, r io.Reader, w io.Writer) error {
				srv := pluginsdk.New(pluginapi.Identity{ID: id, Version: "1.0.0", API: pluginapi.V2_15Range})
				return srv.RunStream(rCtx, r, w)
			},
		}); rerr != nil {
			t.Fatalf("register %s: %v", id, rerr)
		}
	}
	registerCapPlugin("com.example.noperm", pluginapi.CapUIHostAction)
	registerCapPlugin("com.plumeai.screenshot", pluginapi.CapUIHostAction, pluginapi.CapScreenCapture)
	registerCapPlugin("com.plumeai.gallery", pluginapi.CapUIHostAction, pluginapi.CapMediaRW)
	if err := pluginRT.RefreshAndSync(ctx); err != nil {
		t.Fatal(err)
	}

	var draftedCount int
	h := New(Deps{
		App:      app,
		RT:       rt,
		DataDir:  dataDir,
		PluginRT: func() *pluginruntime.Runtime { return pluginRT },
		ApplyComposerDraft: func(_ state.DraftTarget, _ string, _ bool, attachPaths []string) {
			draftedCount += len(attachPaths)
		},
		SendToView: func(_ *state.SessionView, _ bool, _ string, _ []pane.PendingAttachment, _ []pane.DraftQuote, _ commands.Delivery, _ bool) bool {
			return true
		},
	})
	defer h.Close()

	// 未获授 media.rw 或 screen.capture 的插件必须被拒绝附加任何 media:// 引用。
	if _, err := h.Handle(ctx, "com.example.noperm", uischema.HostAction{
		Kind:         uischema.HostActionDraftInSession,
		Target:       sess.ID,
		Payload:      map[string]any{"attachMediaRefs": []any{genRef}},
		GestureToken: "g-noperm-1",
	}); err == nil || !strings.Contains(err.Error(), "media.rw") {
		t.Fatalf("expected DraftInSession without media.rw to fail on capability gate, got %v", err)
	}
	if _, err := h.Handle(ctx, "com.example.noperm", uischema.HostAction{
		Kind:         uischema.HostActionSend,
		Target:       sess.ID,
		Payload:      map[string]any{"attachMediaRefs": []any{genRef}},
		GestureToken: "g-noperm-2",
	}); err == nil || !strings.Contains(err.Error(), "media.rw") {
		t.Fatalf("expected Send without media.rw to fail on capability gate, got %v", err)
	}

	// screen.capture 插件仅可附加 _screencap 引用，不可越权附加 _imagegen 引用。
	if _, err := h.Handle(ctx, "com.plumeai.screenshot", uischema.HostAction{
		Kind:         uischema.HostActionDraftInSession,
		Target:       sess.ID,
		Payload:      map[string]any{"attachMediaRefs": []any{shotRef}},
		GestureToken: "g-shot-ok",
	}); err != nil {
		t.Fatalf("expected screenshot plugin _screencap attach to succeed: %v", err)
	}
	if _, err := h.Handle(ctx, "com.plumeai.screenshot", uischema.HostAction{
		Kind:         uischema.HostActionDraftInSession,
		Target:       sess.ID,
		Payload:      map[string]any{"attachMediaRefs": []any{genRef}},
		GestureToken: "g-shot-denied",
	}); err == nil || !strings.Contains(err.Error(), "media.rw") {
		t.Fatalf("expected screenshot plugin _imagegen attach without media.rw to fail, got %v", err)
	}

	// media.rw 插件可正常附加受权共享引用。
	if _, err := h.Handle(ctx, "com.plumeai.gallery", uischema.HostAction{
		Kind:         uischema.HostActionSend,
		Target:       sess.ID,
		Payload:      map[string]any{"attachMediaRefs": []any{genRef}},
		GestureToken: "g-gal-ok",
	}); err != nil {
		t.Fatalf("expected gallery plugin media.rw send to succeed: %v", err)
	}
	if draftedCount != 1 {
		t.Fatalf("expected exactly 1 drafted attachment from screenshot plugin, got %d", draftedCount)
	}
}

func TestHostActionMediaFailClosedAndFilePreviewAuth(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	app, rt, uiLoop := newTestAppWithSerialUI(t, dataDir)

	activeSess, err := rt.Data.Store.CreateWithOptions(ctx, session.CreateOptions{Title: "活跃会话"})
	if err != nil {
		t.Fatal(err)
	}
	victimSess, err := rt.Data.Store.CreateWithOptions(ctx, session.CreateOptions{Title: "他人会话"})
	if err != nil {
		t.Fatal(err)
	}
	ownedSess, err := rt.Data.Store.CreateWithOptions(ctx, session.CreateOptions{Title: "插件自有会话", Owner: "com.plumeai.gallery"})
	if err != nil {
		t.Fatal(err)
	}
	uiLoop.Run(func() {
		app.InsertSessionSummary(activeSess, 0)
		app.InsertSessionSummary(victimSess, 1)
		app.InsertSessionSummary(ownedSess, 2)
		app.CommitActiveSession(activeSess.ID)
	})

	mediaStore := sessionops.PluginMediaStore{DataDir: dataDir, Store: rt.Data.Store}
	genRef, err := mediaStore.Save(ctx, sessionops.ImageGenMediaSessionID, "image/png", makeActionTestPNG(t))
	if err != nil {
		t.Fatal(err)
	}
	shotRef, err := mediaStore.Save(ctx, sessionops.ScreenCaptureMediaSessionID, "image/png", makeActionTestPNG(t))
	if err != nil {
		t.Fatal(err)
	}
	victimRef, err := mediaStore.Save(ctx, victimSess.ID, "image/png", makeActionTestPNG(t))
	if err != nil {
		t.Fatal(err)
	}
	ownedRef, err := mediaStore.Save(ctx, ownedSess.ID, "image/png", makeActionTestPNG(t))
	if err != nil {
		t.Fatal(err)
	}

	// 1. PluginRT 为 nil 时 attachMediaRefs 与 file_preview media:// 全部 fail-closed。
	var previewCalled int
	hNilRT := New(Deps{
		App:     app,
		RT:      rt,
		DataDir: dataDir,
		ResolveFilePreviewPath: func(sid, raw string) (string, error) {
			previewCalled++
			return raw, nil
		},
		OpenFilePreview: func(string, int) { previewCalled++ },
	})
	defer hNilRT.Close()
	if _, err := hNilRT.Handle(ctx, "com.plumeai.gallery", uischema.HostAction{
		Kind:         uischema.HostActionOpenPanel,
		Target:       "file_preview",
		Payload:      map[string]any{"path": genRef},
		GestureToken: "g-nil-preview",
	}); err == nil || !strings.Contains(err.Error(), "media.rw") {
		t.Fatalf("expected file_preview media:// with nil PluginRT to fail closed, got %v", err)
	}
	if _, err := hNilRT.Handle(ctx, "com.plumeai.gallery", uischema.HostAction{
		Kind:         uischema.HostActionSend,
		Target:       activeSess.ID,
		Payload:      map[string]any{"text": "hi", "attachMediaRefs": []any{genRef}},
		GestureToken: "g-nil-send",
	}); err == nil || !strings.Contains(err.Error(), "media.rw") {
		t.Fatalf("expected Send attachMediaRefs with nil PluginRT to fail closed, got %v", err)
	}
	if previewCalled != 0 {
		t.Fatalf("denied file_preview must not invoke resolver or opener, got %d calls", previewCalled)
	}

	// 2. 注册不同权限插件，核验 file_preview media:// 的能力门控与跨会话 sessionId 探测拦截。
	pluginRT := pluginruntime.NewWithOptions(dataDir, rt.Dispatch, func(string) bool { return true })
	t.Cleanup(func() { _ = pluginRT.Close(ctx) })
	register := func(id string, caps ...pluginapi.Capability) {
		grants := make([]pluginapi.CapabilityGrant, 0, len(caps))
		for _, c := range caps {
			grants = append(grants, pluginapi.CapabilityGrant{Name: c, Reason: "test"})
		}
		if rerr := pluginRT.RegisterTestInProcessPlugin(pluginruntime.TestInProcessPluginSpec{
			Manifest: pluginapi.Manifest{
				ManifestVersion: pluginapi.ManifestVersion,
				ID:              id,
				Version:         "1.0.0",
				DisplayName:     id,
				API:             pluginapi.V2_15Range,
				Runtime:         pluginapi.RuntimeNativeBin,
				Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
				Capabilities:    grants,
			},
			RunStream: func(rCtx context.Context, r io.Reader, w io.Writer) error {
				return pluginsdk.New(pluginapi.Identity{ID: id, Version: "1.0.0", API: pluginapi.V2_15Range}).RunStream(rCtx, r, w)
			},
		}); rerr != nil {
			t.Fatalf("register %s: %v", id, rerr)
		}
	}
	register("com.example.noperm", pluginapi.CapUIHostAction)
	register("com.plumeai.screenshot", pluginapi.CapUIHostAction, pluginapi.CapScreenCapture)
	register("com.plumeai.gallery", pluginapi.CapUIHostAction, pluginapi.CapMediaRW)
	if err := pluginRT.RefreshAndSync(ctx); err != nil {
		t.Fatal(err)
	}

	var openedPaths []string
	h := New(Deps{
		App:      app,
		RT:       rt,
		DataDir:  dataDir,
		PluginRT: func() *pluginruntime.Runtime { return pluginRT },
		ResolveFilePreviewPath: func(sid, raw string) (string, error) {
			return "/safe/" + sid + ":" + raw, nil
		},
		OpenFilePreview: func(absPath string, _ int) { openedPaths = append(openedPaths, absPath) },
	})
	defer h.Close()

	// 无权限插件拒绝 preview media://。
	if _, err := h.Handle(ctx, "com.example.noperm", uischema.HostAction{
		Kind:         uischema.HostActionOpenPanel,
		Target:       "file_preview",
		Payload:      map[string]any{"path": genRef},
		GestureToken: "g-no-cap",
	}); err == nil || !strings.Contains(err.Error(), "media.rw") {
		t.Fatalf("expected noperm preview media:// denied, got %v", err)
	}
	// screen.capture 仅放行 _screencap，拒绝 _imagegen。
	if _, err := h.Handle(ctx, "com.plumeai.screenshot", uischema.HostAction{
		Kind:         uischema.HostActionOpenPanel,
		Target:       "file_preview",
		Payload:      map[string]any{"path": shotRef},
		GestureToken: "g-shot-preview",
	}); err != nil {
		t.Fatalf("expected screen.capture _screencap preview allowed, got %v", err)
	}
	if _, err := h.Handle(ctx, "com.plumeai.screenshot", uischema.HostAction{
		Kind:         uischema.HostActionOpenPanel,
		Target:       "file_preview",
		Payload:      map[string]any{"path": genRef},
		GestureToken: "g-shot-deny-gen",
	}); err == nil || !strings.Contains(err.Error(), "media.rw") {
		t.Fatalf("expected screen.capture _imagegen preview denied, got %v", err)
	}
	// 即使持有 media.rw，伪造他方 sessionId 探测受害会话 media:// 也必须统一拒绝。
	if _, err := h.Handle(ctx, "com.plumeai.gallery", uischema.HostAction{
		Kind:         uischema.HostActionOpenPanel,
		Target:       "file_preview",
		Payload:      map[string]any{"path": victimRef, "sessionId": victimSess.ID},
		GestureToken: "g-idor-probe",
	}); err == nil || !strings.Contains(err.Error(), "unauthorized") {
		t.Fatalf("expected cross-session file_preview probe denied, got %v", err)
	}
	// 持有 media.rw 时访问插件自有会话或当前活跃会话放行。
	if _, err := h.Handle(ctx, "com.plumeai.gallery", uischema.HostAction{
		Kind:         uischema.HostActionOpenPanel,
		Target:       "file_preview",
		Payload:      map[string]any{"path": ownedRef, "sessionId": ownedSess.ID},
		GestureToken: "g-owned-preview",
	}); err != nil {
		t.Fatalf("expected owned-session file_preview allowed, got %v", err)
	}
	if len(openedPaths) != 2 {
		t.Fatalf("expected exactly 2 authorized previews opened, got %v", openedPaths)
	}
}
