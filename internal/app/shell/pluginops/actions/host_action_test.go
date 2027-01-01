// host_action_test.go 脱离完整 *shell.app 验证 Host.Handle、跨插件拦截、目录/导出授权、OpenURL 与 Publish。
package actions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	webpage "plume/internal/app/desktop/bridge/web/page"
	"plume/internal/app/shell/pluginui"
	"plume/internal/app/shell/pluginui/htmlhost"
	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/commands"
	pluginruntime "plume/internal/plugin/runtime"
)

func TestHostHandleMetadataValidationAndCloseCancel(t *testing.T) {
	app, rt, _ := newTestAppWithSerialUI(t, "")
	mgr := htmlhost.NewManager(htmlhost.ManagerConfig{})
	t.Cleanup(mgr.Close)

	h := New(Deps{
		App:         app,
		RT:          rt,
		PluginUIMgr: func() *htmlhost.Manager { return mgr },
	})
	defer h.Close()

	// 无效动作必须直接拒绝。
	if _, err := h.Handle(context.Background(), "ext.demo", uischema.HostAction{}); err == nil {
		t.Fatal("期望空 HostAction 校验失败")
	}

	// SetBadge / SetTitle / SetUnread / Resize 直接并发安全返回。
	raw, err := h.Handle(context.Background(), "ext.demo", uischema.HostAction{
		Kind:    uischema.HostActionSetBadge,
		Target:  "ext:ext.demo:panel",
		Payload: map[string]any{"count": "7"},
	})
	if err != nil {
		t.Fatalf("SetBadge failed: %v", err)
	}
	var badgeRes map[string]any
	if err := json.Unmarshal(raw, &badgeRes); err != nil || badgeRes["count"] != float64(7) {
		t.Fatalf("SetBadge 结果异常: raw=%s err=%v", string(raw), err)
	}
	if ParseHostBadgeCount(map[string]any{"count": -3}) != 0 {
		t.Fatal("负数角标必须钳制为 0")
	}

	if _, err := h.Handle(context.Background(), "ext.demo", uischema.HostAction{
		Kind:    uischema.HostActionSetTitle,
		Target:  "ext:ext.demo:panel",
		Payload: map[string]any{"title": "新标题"},
	}); err != nil {
		t.Fatalf("SetTitle failed: %v", err)
	}
	if _, err := h.Handle(context.Background(), "ext.demo", uischema.HostAction{
		Kind:    uischema.HostActionSetUnread,
		Target:  "ext:ext.demo:panel",
		Payload: map[string]any{"unread": true},
	}); err != nil {
		t.Fatalf("SetUnread failed: %v", err)
	}
	if _, err := h.Handle(context.Background(), "ext.demo", uischema.HostAction{
		Kind:    uischema.HostActionResize,
		Payload: map[string]any{"height": 240},
	}); err != nil {
		t.Fatalf("Resize failed: %v", err)
	}

	// N004: 挂起中的异步 CallUI 在 Host.Close() 时必须立即被取消。
	blockedStarted := make(chan struct{})
	app2, rt2 := newTestAppAndRuntime(t, "", func(_ func()) {
		// 模拟主线程尚未消费异步派发任务，使 CallUI 停留在等待态。
		select {
		case blockedStarted <- struct{}{}:
		default:
		}
	})
	h2 := New(Deps{App: app2, RT: rt2})
	errCh := make(chan error, 1)
	go func() {
		_, hErr := h2.Handle(context.Background(), "ext.demo", uischema.HostAction{
			Kind:   uischema.HostActionNotify,
			Target: "hello",
		})
		errCh <- hErr
	}()
	select {
	case <-blockedStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("等待 CallUI 进入派发超时")
	}
	h2.Close()
	select {
	case hErr := <-errCh:
		if !errors.Is(hErr, context.Canceled) {
			t.Fatalf("Host.Close 应取消在途 Handle，实际 err=%v", hErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Host.Close 后 Handle 未及时退出")
	}
	if _, closedErr := h2.Handle(context.Background(), "ext.demo", uischema.HostAction{Kind: uischema.HostActionResize}); !errors.Is(closedErr, context.Canceled) {
		t.Fatalf("已关闭宿主应拒绝后续 Handle，实际 err=%v", closedErr)
	}
}

func TestHostHandleOpenClosePanelCrossPluginHijackAndFilePreview(t *testing.T) {
	app, rt, uiLoop := newTestAppWithSerialUI(t, "")
	mgr := htmlhost.NewManager(htmlhost.ManagerConfig{})
	t.Cleanup(mgr.Close)
	extUI := newTestExtUI(t, mgr, []pluginui.ExternalSlotEntry{
		{
			PluginID: "plume.image", Origin: "builtin", DisplayName: "Image", Generation: "g1",
			Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPage, ID: "gallery", Title: "Image"},
		},
		{
			PluginID: "plume.browser", Origin: "builtin", DisplayName: "Browser", Generation: "g1",
			Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPanel, ID: "browser-panel", Title: "Browser"},
		},
		{
			PluginID: "ext.evil", Origin: "local", DisplayName: "Evil", Generation: "g1",
			Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPanel, ID: "evil-panel", Title: "Evil"},
		},
	})

	var launched []statewf.PanelTabKind
	var closedTabs []int
	var forceClosedTabs []int
	var previewedPaths []string
	var sentText, sentSID string
	var draftedSID, draftedText string
	var draftedPaths []string

	tabs := map[int]statewf.PanelTabRef{
		10: {ID: 10, Kind: "ext:plume.browser:browser-panel"},
		20: {ID: 20, Kind: "ext:ext.evil:evil-panel"},
	}

	h := New(Deps{
		App:         app,
		RT:          rt,
		PluginUIMgr: func() *htmlhost.Manager { return mgr },
		ExtUI:       func() *pluginui.ExternalUIAdapter { return extUI },
		LaunchPanelKind: func(kind statewf.PanelTabKind) {
			launched = append(launched, kind)
		},
		ClosePanelTab: func(tabID int) {
			closedTabs = append(closedTabs, tabID)
		},
		ForceClosePanelTab: func(tabID int) {
			forceClosedTabs = append(forceClosedTabs, tabID)
		},
		TabByID: func(tabID int) (statewf.PanelTabRef, bool) {
			ref, ok := tabs[tabID]
			return ref, ok
		},
		MainTabIDsByKind: func(kind statewf.PanelTabKind) []int {
			var ids []int
			for id, ref := range tabs {
				if ref.Kind == string(kind) {
					ids = append(ids, id)
				}
			}
			return ids
		},
		ResolveFilePreviewPath: func(_, rawPath string) (string, error) {
			if strings.Contains(rawPath, "..") {
				return "", errors.New("path traversal blocked")
			}
			return "/safe/" + rawPath, nil
		},
		OpenFilePreview: func(absPath string, line int) {
			if line > 0 {
				previewedPaths = append(previewedPaths, fmt.Sprintf("%s:%d", absPath, line))
				return
			}
			previewedPaths = append(previewedPaths, absPath)
		},
		SendToSession: func(sessionID, text string, _ commands.Delivery) (string, error) {
			sentSID = sessionID
			sentText = text
			return "turn-1", nil
		},
		ApplyComposerDraft: func(target state.DraftTarget, text string, _ bool, attachPaths []string) {
			draftedSID = target.SessionID
			draftedText = text
			draftedPaths = attachPaths
		},
	})
	defer h.Close()

	// 1. 跨插件面板与独立页劫持全部拒绝。
	for _, bad := range []string{
		"ext:plume.browser:browser-panel",
		"ext:plume.image:gallery",
		"terminal",
		"files",
		"unregistered",
	} {
		_, err := h.Handle(context.Background(), "ext.evil", uischema.HostAction{
			Kind:         uischema.HostActionOpenPanel,
			Target:       bad,
			GestureToken: "g1",
		})
		if err == nil {
			t.Fatalf("跨插件或核心面板目标 %q 必须被拒绝", bad)
		}
	}
	if len(launched) != 0 {
		t.Fatalf("越权打开不应调用 LaunchPanelKind，实际=%v", launched)
	}

	// 2. 本插件自有面板与自有独立页放行。
	if _, err := h.Handle(context.Background(), "ext.evil", uischema.HostAction{
		Kind:         uischema.HostActionOpenPanel,
		Target:       "evil-panel",
		GestureToken: "g2",
	}); err != nil {
		t.Fatalf("本插件自有面板应放行: %v", err)
	}
	if len(launched) != 1 || launched[0] != "ext:ext.evil:evil-panel" {
		t.Fatalf("期望打开 ext:ext.evil:evil-panel，实际=%v", launched)
	}

	if _, err := h.Handle(context.Background(), "plume.image", uischema.HostAction{
		Kind:         uischema.HostActionOpenPanel,
		Target:       "gallery",
		GestureToken: "g3",
	}); err != nil {
		t.Fatalf("本插件自有独立页应放行: %v", err)
	}
	var activeRail string
	uiLoop.Run(func() { activeRail = app.MainWindow().ActivePluginRailPage })
	if activeRail != "ext:plume.image:gallery" {
		t.Fatalf("期望切换到自有独立页，实际=%q", activeRail)
	}

	// 3. ClosePanel 跨插件与跨 tabId 严格隔离，越权请求必须返回错误。
	if _, err := h.Handle(context.Background(), "ext.evil", uischema.HostAction{
		Kind:   uischema.HostActionClosePanel,
		Target: "ext:plume.browser:browser-panel",
	}); err == nil {
		t.Fatal("跨插件 ClosePanel 必须返回错误")
	}
	if _, err := h.Handle(context.Background(), "ext.evil", uischema.HostAction{
		Kind:    uischema.HostActionClosePanel,
		Target:  "evil-panel",
		Payload: map[string]any{"tabId": 10},
	}); err == nil {
		t.Fatal("ClosePanel 越权 tabId 必须返回错误")
	}
	if len(closedTabs) != 0 || len(forceClosedTabs) != 0 {
		t.Fatalf("跨插件关闭或越权 tabId 不得关闭任何标签: closed=%v force=%v", closedTabs, forceClosedTabs)
	}
	if _, err := h.Handle(context.Background(), "ext.evil", uischema.HostAction{
		Kind:    uischema.HostActionClosePanel,
		Target:  "evil-panel",
		Payload: map[string]any{"surfaceId": "ext:ext.evil:evil-panel:20", "force": true},
	}); err != nil {
		t.Fatalf("本插件精确 surfaceId 强关失败: %v", err)
	}
	if len(forceClosedTabs) != 1 || forceClosedTabs[0] != 20 {
		t.Fatalf("期望强制关闭 tab 20，实际=%v", forceClosedTabs)
	}

	// 4. file_preview 路径校验与正常打开。
	if _, err := h.Handle(context.Background(), "ext.evil", uischema.HostAction{
		Kind:         uischema.HostActionOpenPanel,
		Target:       "file_preview",
		Payload:      map[string]any{"path": "../secret"},
		GestureToken: "g-bad-preview",
	}); err == nil {
		t.Fatal("非法 file_preview 路径应返回错误")
	}
	if _, err := h.Handle(context.Background(), "ext.evil", uischema.HostAction{
		Kind:         uischema.HostActionOpenPanel,
		Target:       "file_preview",
		Payload:      map[string]any{"path": "notes.md"},
		GestureToken: "g-ok-preview",
	}); err != nil {
		t.Fatalf("合法 file_preview 失败: %v", err)
	}
	if len(previewedPaths) != 1 || previewedPaths[0] != "/safe/notes.md" {
		t.Fatalf("期望打开 /safe/notes.md，实际=%v", previewedPaths)
	}

	// 4b. file_preview 带行号定位并在设置弹窗打开时自动收起设置浮层。
	uiLoop.Run(func() { app.Settings.SetOpen(true) })
	if _, err := h.Handle(context.Background(), "ext.evil", uischema.HostAction{
		Kind:         uischema.HostActionOpenPanel,
		Target:       "file_preview",
		Payload:      map[string]any{"path": "notes.md", "line": 42},
		GestureToken: "g-ok-preview-line",
	}); err != nil {
		t.Fatalf("带行号 file_preview 失败: %v", err)
	}
	if len(previewedPaths) != 2 || previewedPaths[1] != "/safe/notes.md:42" {
		t.Fatalf("期望带行号打开 /safe/notes.md:42，实际=%v", previewedPaths)
	}
	var settingsStillOpen bool
	uiLoop.Run(func() { settingsStillOpen = app.Settings.IsOpen() })
	if settingsStillOpen {
		t.Fatal("从设置页触发 file_preview 后应自动收起设置弹窗")
	}

	// 5. Send 与 DraftInSession 路径。
	if _, err := h.Handle(context.Background(), "ext.evil", uischema.HostAction{
		Kind:         uischema.HostActionSend,
		Target:       "sess-1",
		Payload:      map[string]any{"text": "  "},
		GestureToken: "g4",
	}); err == nil {
		t.Fatal("空文本 Send 必须拒绝")
	}
	if _, err := h.Handle(context.Background(), "ext.evil", uischema.HostAction{
		Kind:         uischema.HostActionSend,
		Target:       "sess-1",
		Payload:      map[string]any{"text": "hello agent"},
		GestureToken: "g5",
	}); err != nil {
		t.Fatalf("Send 失败: %v", err)
	}
	if sentSID != "sess-1" || sentText != "hello agent" {
		t.Fatalf("Send 参数不匹配: sid=%q text=%q", sentSID, sentText)
	}

	if _, err := h.Handle(context.Background(), "ext.evil", uischema.HostAction{
		Kind:         uischema.HostActionDraftInSession,
		Target:       "sess-1",
		Payload:      map[string]any{"text": "draft body", "attachMediaRefs": []any{"media://other-sess/a.png"}},
		GestureToken: "g6",
	}); err == nil || !strings.Contains(err.Error(), "media.rw") {
		t.Fatalf("PluginRT 为空时 attachMediaRefs 必须 fail-closed 拒绝，实际=%v", err)
	}
	if _, err := h.Handle(context.Background(), "ext.evil", uischema.HostAction{
		Kind:         uischema.HostActionDraftInSession,
		Target:       "sess-1",
		Payload:      map[string]any{"text": "draft body"},
		GestureToken: "g6-text",
	}); err != nil {
		t.Fatalf("DraftInSession 失败: %v", err)
	}
	if draftedSID != "sess-1" || draftedText != "draft body" || len(draftedPaths) != 0 {
		t.Fatalf("DraftInSession 参数异常: sid=%q text=%q paths=%v", draftedSID, draftedText, draftedPaths)
	}
}

func TestHostPickDirectoryAuthFailure(t *testing.T) {
	exportDir := t.TempDir()
	app, rt, _ := newTestAppWithSerialUI(t, "")
	app.Host.OpenDirDialog = func(mygo.OpenDialogOptions) ([]string, error) {
		return []string{exportDir}, nil
	}

	authErr := errors.New("export dir persistence failed")
	h := New(Deps{
		App: app,
		RT:  rt,
		AllowExportDir: func(_, _ string) error {
			return authErr
		},
	})
	defer h.Close()

	// 1. HostActionPickDirectory 授权失败不得返回路径且目录下零文件。
	raw, err := h.Handle(context.Background(), "ext.export", uischema.HostAction{
		Kind:         uischema.HostActionPickDirectory,
		GestureToken: "g-dir",
	})
	if !errors.Is(err, authErr) || len(raw) != 0 {
		t.Fatalf("PickDirectory 授权失败必须返回错误且无载荷: raw=%s err=%v", string(raw), err)
	}
	entries, readErr := os.ReadDir(exportDir)
	if readErr != nil || len(entries) != 0 {
		t.Fatalf("A015: 导出授权失败目录下不得产生任何未授权文件: entries=%v err=%v", entries, readErr)
	}

	// 2. HostActionPickDirectory 授权成功时正常返回授权目录路径。
	var authorizedPlugin, authorizedDir string
	hOK := New(Deps{
		App: app,
		RT:  rt,
		AllowExportDir: func(pluginID, dir string) error {
			authorizedPlugin = pluginID
			authorizedDir = dir
			return nil
		},
	})
	defer hOK.Close()

	rawOK, errOK := hOK.Handle(context.Background(), "ext.export", uischema.HostAction{
		Kind:         uischema.HostActionPickDirectory,
		GestureToken: "g-dir-ok",
	})
	if errOK != nil || !strings.Contains(string(rawOK), exportDir) || authorizedPlugin != "ext.export" || authorizedDir != exportDir {
		t.Fatalf("PickDirectory 授权成功结果异常: raw=%s err=%v plugin=%q dir=%q", string(rawOK), errOK, authorizedPlugin, authorizedDir)
	}
}

func TestHostOpenURLSecurityGuards(t *testing.T) {
	app, rt, _ := newTestAppWithSerialUI(t, "")
	var opened []string
	h := New(Deps{
		App: app,
		RT:  rt,
		OpenExternal: func(raw string) error {
			opened = append(opened, raw)
			return nil
		},
	})
	defer h.Close()

	// 危险协议与无 Host 链接全部拦截。
	for _, bad := range []string{
		"",
		"file:///etc/passwd",
		"smb://fileserver/share",
		`\\server\share\file`,
		"//evil.example/path",
		"javascript:alert(1)",
		"https://",
	} {
		if _, err := ValidateSafeExternalURL(bad); err == nil {
			t.Fatalf("ValidateSafeExternalURL(%q) 必须拒绝", bad)
		}
		if err := h.OpenURL(bad, "sess-1", true); err == nil {
			t.Fatalf("OpenURL(%q, forceExternal=true) 必须拒绝", bad)
		}
	}

	// 本地 .html 文件在 forceExternal 或无 LinkOpener 接管时绝不落入 OpenExternal。
	localHTML := "file://" + filepath.Join(t.TempDir(), "index.html")
	var blocked *webpage.SchemeBlockedError
	if err := h.OpenURL(localHTML, "sess-1", true); !errors.As(err, &blocked) {
		t.Fatalf("forceExternal 本地 html 应返回 SchemeBlockedError，实际=%v", err)
	}
	if err := h.OpenURL(localHTML, "sess-1", false); !errors.As(err, &blocked) {
		t.Fatalf("未接管本地 html 应返回 SchemeBlockedError，实际=%v", err)
	}
	if len(opened) != 0 {
		t.Fatalf("被拦截 URL 不得流入 OpenExternal，实际=%v", opened)
	}

	// 合法 https 外链经 actions.OpenURL -> DefaultOpenExternalURL 单向放行且零递归。
	if err := h.OpenURL("https://example.com/docs", "sess-1", true); err != nil {
		t.Fatalf("合法 https 外链打开失败: %v", err)
	}
	if len(opened) != 1 || opened[0] != "https://example.com/docs" {
		t.Fatalf("期望打开 https://example.com/docs，实际=%v", opened)
	}

	// SetOpenExternal 可原子替换外链打开器。
	var replaced []string
	h.SetOpenExternal(func(raw string) error {
		replaced = append(replaced, raw)
		return nil
	})
	if err := h.OpenURL("https://example.com/next", "sess-1", true); err != nil {
		t.Fatalf("替换后合法 https 外链打开失败: %v", err)
	}
	if len(replaced) != 1 || replaced[0] != "https://example.com/next" {
		t.Fatalf("期望替换为新回调打开 https://example.com/next，实际=%v", replaced)
	}

	// OpenExternalURL 供进程内已完成受信任点击核验的 TSX 宿主后台安全调用：合法 https 经 CallUI 放行，危险协议与本地文件被拒，宿主关闭后返回 context.Canceled。
	if err := h.OpenExternalURL(context.Background(), "https://example.com/tsx-ext", "sess-1"); err != nil {
		t.Fatalf("OpenExternalURL 合法 https 打开失败: %v", err)
	}
	if len(replaced) != 2 || replaced[1] != "https://example.com/tsx-ext" {
		t.Fatalf("期望 OpenExternalURL 打开 https://example.com/tsx-ext，实际=%v", replaced)
	}
	if err := h.OpenExternalURL(context.Background(), localHTML, "sess-1"); !errors.As(err, &blocked) {
		t.Fatalf("OpenExternalURL 本地 html 应返回 SchemeBlockedError，实际=%v", err)
	}
	if err := h.OpenExternalURL(context.Background(), "javascript:alert(1)", "sess-1"); err == nil {
		t.Fatal("OpenExternalURL 危险协议必须拒绝")
	}
	h.Close()
	if err := h.OpenExternalURL(context.Background(), "https://example.com/after-close", "sess-1"); !errors.Is(err, context.Canceled) {
		t.Fatalf("宿主关闭后 OpenExternalURL 应返回 context.Canceled，实际=%v", err)
	}
}

func TestHostPublishGenerationFenceAndWebForward(t *testing.T) {
	dataDir := t.TempDir()
	app, rt, _ := newTestAppWithSerialUI(t, dataDir)
	pluginRT := pluginruntime.NewWithOptions(dataDir, rt.Dispatch, func(string) bool { return true })
	t.Cleanup(func() { _ = pluginRT.Close(context.Background()) })

	manifest := pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              "com.test.browser-probe",
		DisplayName:     "Browser Probe",
		Version:         "1.0.0",
		API:             pluginapi.V2_15Range,
		Runtime:         pluginapi.RuntimeNativeBin,
		Capabilities:    []pluginapi.CapabilityGrant{{Name: pluginapi.CapBrowser}},
		Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
		Commands: []pluginapi.CommandDecl{
			{Name: "browser-probe", Prefix: "/", Description: "Probe browser runtime"},
		},
	}
	if err := pluginRT.RegisterTestInProcessPlugin(pluginruntime.TestInProcessPluginSpec{
		Manifest:  manifest,
		RunStream: serveSimplePluginStream(manifest.ID, manifest.Version, nil, nil, nil),
	}); err != nil {
		t.Fatalf("RegisterTestInProcessPlugin: %v", err)
	}
	if err := pluginRT.RefreshAndSync(context.Background()); err != nil {
		t.Fatalf("RefreshAndSync: %v", err)
	}
	// 触发按需启动获取真实实例代际（利用 CommandHub 空列表触发或 EnsurePluginStarted）。
	_ = pluginRT.SetPluginEnabled(context.Background(), manifest.ID, true)

	mgr := htmlhost.NewManager(htmlhost.ManagerConfig{Runtime: pluginRT})
	t.Cleanup(mgr.Close)

	h := New(Deps{
		App:         app,
		RT:          rt,
		PluginRT:    func() *pluginruntime.Runtime { return pluginRT },
		PluginUIMgr: func() *htmlhost.Manager { return mgr },
	})
	defer h.Close()

	// 1. 确认 HasEnabledPluginCapability 按启用状态与声明能力精确判定。
	if !h.HasEnabledPluginCapability(manifest.ID, pluginapi.CapBrowser) {
		t.Fatal("期望启用且声明 CapBrowser 的插件返回 true")
	}
	if h.HasEnabledPluginCapability(manifest.ID, pluginapi.CapClipboardWrite) {
		t.Fatal("未声明能力不应返回 true")
	}

	// 2. 触发真实实例代际后，Publish 在过期代际、合法代际与 Close() 后均安全无 panic。
	_ = pluginRT.CommandHub().ListAll(context.Background())
	genTag, _ := pluginRT.InstanceGeneration(manifest.ID)
	if genTag == "" {
		t.Fatal("期望取得真实实例代际标签")
	}
	h.Publish(manifest.ID, "inst:stale:999999", pluginapi.UIPublishBody{SurfaceID: "ext:demo:panel", Event: "ping"})
	h.Publish(manifest.ID, genTag, pluginapi.UIPublishBody{SurfaceID: "ext:demo:panel", Event: "ping"})
	h.Close()
	h.Publish(manifest.ID, genTag, pluginapi.UIPublishBody{SurfaceID: "ext:demo:panel", Event: "ping"})

	// 3. 验证 OpenURL 链接分流优先级：NativeOpenLink 接管 -> 未接管回退系统浏览器 -> forceExternal 跳过内置浏览器。
	var nativeCalls, externalCalls int
	nativeHandled := true
	hRoute := New(Deps{
		App: app,
		RT:  &state.Runtime{},
		OpenExternal: func(string) error {
			externalCalls++
			return nil
		},
		NativeOpenLink: func(_, _ string, _ bool) (bool, error) {
			nativeCalls++
			return nativeHandled, nil
		},
	})
	defer hRoute.Close()

	if err := hRoute.OpenURL("https://example.com", "s1", false); err != nil {
		t.Fatalf("native link route failed: %v", err)
	}
	if nativeCalls != 1 || externalCalls != 0 {
		t.Fatalf("expected native browser handle link, got native=%d external=%d", nativeCalls, externalCalls)
	}
	nativeHandled = false
	if err := hRoute.OpenURL("https://example.com", "s1", false); err != nil {
		t.Fatalf("fallback external route failed: %v", err)
	}
	if nativeCalls != 2 || externalCalls != 1 {
		t.Fatalf("expected fallback to system browser, got native=%d external=%d", nativeCalls, externalCalls)
	}
	nativeHandled = true
	if err := hRoute.OpenURL("https://example.com", "s1", true); err != nil {
		t.Fatalf("forceExternal route failed: %v", err)
	}
	if nativeCalls != 2 || externalCalls != 2 {
		t.Fatalf("expected forceExternal to skip native browser, got native=%d external=%d", nativeCalls, externalCalls)
	}
}

func TestHostMetadataActionsRequirePluginUIMgr(t *testing.T) {
	app, rt, _ := newTestAppWithSerialUI(t, "")
	h := New(Deps{App: app, RT: rt})
	defer h.Close()

	for _, act := range []uischema.HostAction{
		{Kind: uischema.HostActionSetBadge, Target: "ext:ext.demo:panel", Payload: map[string]any{"count": 3}},
		{Kind: uischema.HostActionSetTitle, Target: "ext:ext.demo:panel", Payload: map[string]any{"title": "demo"}},
		{Kind: uischema.HostActionSetUnread, Target: "ext:ext.demo:panel", Payload: map[string]any{"unread": true}},
	} {
		raw, err := h.Handle(context.Background(), "ext.demo", act)
		if err == nil || len(raw) != 0 {
			t.Fatalf("%s 在 PluginUIMgr 为空时必须返回错误且无载荷: raw=%s err=%v", act.Kind, string(raw), err)
		}
	}
}

func TestHostClosePanelErrorPaths(t *testing.T) {
	var nilHost *Host
	if err := nilHost.ClosePanel("ext.demo", "panel", nil); err == nil {
		t.Fatal("nil Host 调用 ClosePanel 必须返回错误")
	}

	app, rt, _ := newTestAppWithSerialUI(t, "")
	mgr := htmlhost.NewManager(htmlhost.ManagerConfig{})
	t.Cleanup(mgr.Close)
	extUI := newTestExtUI(t, mgr, []pluginui.ExternalSlotEntry{
		{
			PluginID: "ext.owner", Origin: "local", DisplayName: "Owner", Generation: "g1",
			Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPanel, ID: "owner-panel", Title: "Owner"},
		},
		{
			PluginID: "ext.other", Origin: "local", DisplayName: "Other", Generation: "g1",
			Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPanel, ID: "other-panel", Title: "Other"},
		},
	})
	baseDeps := Deps{
		App:         app,
		RT:          rt,
		PluginUIMgr: func() *htmlhost.Manager { return mgr },
		ExtUI:       func() *pluginui.ExternalUIAdapter { return extUI },
	}
	tabs := map[int]statewf.PanelTabRef{
		1: {ID: 1, Kind: "ext:ext.owner:owner-panel"},
		2: {ID: 2, Kind: "ext:ext.other:other-panel"},
	}

	cases := []struct {
		name     string
		deps     func(Deps) Deps
		pluginID string
		target   string
		payload  map[string]any
	}{
		{
			name:     "unregistered target",
			deps:     func(d Deps) Deps { return d },
			pluginID: "ext.owner",
			target:   "missing-panel",
		},
		{
			name:     "cross-plugin target",
			deps:     func(d Deps) Deps { return d },
			pluginID: "ext.owner",
			target:   "ext:ext.other:other-panel",
		},
		{
			name:     "missing TabByID",
			deps:     func(d Deps) Deps { return d },
			pluginID: "ext.owner",
			target:   "owner-panel",
			payload:  map[string]any{"tabId": 1},
		},
		{
			name: "tabId owned by another plugin",
			deps: func(d Deps) Deps {
				d.TabByID = func(id int) (statewf.PanelTabRef, bool) { ref, ok := tabs[id]; return ref, ok }
				d.ClosePanelTab = func(int) { t.Fatal("不得关闭其他插件的标签") }
				return d
			},
			pluginID: "ext.owner",
			target:   "owner-panel",
			payload:  map[string]any{"tabId": 2},
		},
		{
			name:     "missing MainTabIDsByKind",
			deps:     func(d Deps) Deps { return d },
			pluginID: "ext.owner",
			target:   "owner-panel",
		},
		{
			name: "missing ClosePanelTab",
			deps: func(d Deps) Deps {
				d.MainTabIDsByKind = func(statewf.PanelTabKind) []int { return []int{1} }
				return d
			},
			pluginID: "ext.owner",
			target:   "owner-panel",
		},
		{
			name: "missing ForceClosePanelTab",
			deps: func(d Deps) Deps {
				d.MainTabIDsByKind = func(statewf.PanelTabKind) []int { return []int{1} }
				return d
			},
			pluginID: "ext.owner",
			target:   "owner-panel",
			payload:  map[string]any{"force": true},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := New(tc.deps(baseDeps))
			defer h.Close()
			if err := h.ClosePanel(tc.pluginID, tc.target, tc.payload); err == nil {
				t.Fatalf("%s: 期望 ClosePanel 返回错误", tc.name)
			}
		})
	}
}

func TestHostDraftInSessionRequiresAppAndDraftTarget(t *testing.T) {
	app, rt, _ := newTestAppWithSerialUI(t, "")

	var openCalls int
	hNoApp := New(Deps{
		RT: rt,
		OpenSession: func(string) {
			openCalls++
		},
		ApplyComposerDraft: func(state.DraftTarget, string, bool, []string) {
			t.Fatal("App 为空时不得调用 ApplyComposerDraft")
		},
	})
	defer hNoApp.Close()
	if _, err := hNoApp.Handle(context.Background(), "ext.demo", uischema.HostAction{
		Kind:         uischema.HostActionDraftInSession,
		Target:       "sess-1",
		Payload:      map[string]any{"text": "draft", "openSession": true},
		GestureToken: "g-no-app",
	}); err == nil {
		t.Fatal("App 为空时 DraftInSession 必须返回错误")
	}
	if openCalls != 0 {
		t.Fatalf("App 为空时不得触发 OpenSession，实际=%d", openCalls)
	}

	hNoDraft := New(Deps{
		App: app,
		RT:  rt,
		OpenSession: func(string) {
			openCalls++
		},
	})
	defer hNoDraft.Close()
	if _, err := hNoDraft.Handle(context.Background(), "ext.demo", uischema.HostAction{
		Kind:         uischema.HostActionDraftInSession,
		Target:       "sess-1",
		Payload:      map[string]any{"text": "draft", "openSession": true},
		GestureToken: "g-no-draft",
	}); err == nil {
		t.Fatal("ApplyComposerDraft 为空时 DraftInSession 必须返回错误")
	}
	if openCalls != 0 {
		t.Fatalf("ApplyComposerDraft 为空时不得触发 OpenSession，实际=%d", openCalls)
	}
}
