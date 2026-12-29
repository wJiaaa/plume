// panel_test.go 覆盖侧栏 BuildPanel 的核心交互：空态与初始加载错态恢复、弹出副窗移交、过期事件拒收、
// 放回对话后卸载视口不回弹、切走窗口照常保留、隐藏时让出视口，以及网页不可用与自动打开。
package preview

import (
	"errors"
	"image/color"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/infra/locales"
	"plume/internal/ui/engines/pluginsurface"
)

func TestPreviewPanelEmptyHeaderPopoutHandoffAndErrorRecovery(t *testing.T) {
	mZH := locales.In("zh-Hans")
	bus := newMockEventBus()
	snapID := "snap-panel-1"

	// 1. 初始拉取失败：面板空态展示错误条与重试按钮，修复后点击重试恢复活动预览。
	rpc := newMockPreviewRPC(pluginapi.WebSurfaceStateResponse{Mode: "preview", MountSeq: 5})
	rpc.stateErr = errors.New("preview backend temporary unavailable")
	rpc.syncMountResp = pluginapi.WebSurfaceSyncMountResponse{
		OK:           true,
		MountSeq:     5,
		ResourceID:   snapID,
		ReloadNeeded: true,
	}

	var (
		vpMounts   int
		vpMounted  bool
		mountedSig = ui.NewSignal(true)
	)
	view := pluginsurface.View{
		PluginID:  "plume.preview",
		SlotID:    "preview-panel",
		SurfaceID: "ext:plume.preview:preview-panel",
		SessionID: "sess-pan",
		TabID:     7,
		WindowID:  "popout-win-2",
		Popout:    true,
		MountSeq:  5,
		Call:      rpc.call,
		Subscribe: bus.subscribe,
	}
	deps := Deps{
		BuildViewport: func(resID string) {
			vpMounts++
			vpMounted = true
			ui.OnCleanup(func() { vpMounted = false })
			ui.Text("PANEL_VP_" + resID)
		},
	}

	tt, _ := newThemedTester(540, 620, false, func() {
		ui.Show(mountedSig.Get, func() {
			BuildPanel(view, deps)
		})
	})
	tt.Frame()
	tt.Frame()
	assertCleanReactive(t, tt)

	// 校验副窗移交同步参数完整透传（Popout/WindowID/MountSeq/IsPanel）。
	syncReqs := rpc.syncMountRequests()
	if len(syncReqs) == 0 || !syncReqs[0].Popout || !syncReqs[0].IsPanel || syncReqs[0].WindowID != "popout-win-2" || syncReqs[0].MountSeq != 5 {
		t.Fatalf("副窗移交 sync_mount 参数错误：%+v", syncReqs)
	}
	if !tt.HasText("preview backend temporary unavailable") || !tt.HasText(mZH.CommonRetry()) {
		t.Fatalf("初始加载失败应展示错误与重试按钮：%v", tt.Texts())
	}

	// 恢复后端状态并点击重试：进入活动预览并挂载受控视口。
	rpc.stateErr = nil
	rpc.syncMountResp.ReloadNeeded = false
	rpc.stateResp = pluginapi.WebSurfaceStateResponse{
		Mode: "preview", MountSeq: 5, ActiveID: snapID,
		Artifacts: []pluginapi.PreviewArtifactView{{
			SnapshotID: snapID, SessionID: "sess-pan", Title: "Popout Dashboard", Height: 420, Published: true, InPanel: true,
		}},
	}
	if err := tt.Click(mZH.CommonRetry()); err != nil {
		t.Fatalf("点击重试失败：%v", err)
	}
	tt.Frame()
	if !vpMounted || tt.HasText("Popout Dashboard") || !tt.HasText("PANEL_VP_"+snapID) {
		t.Fatalf("重试后面板应恢复活动视口，且不重复标签页上的标题：vpMounted=%v texts=%v", vpMounted, tt.Texts())
	}

	// 2. 过期 MountSeq（<5）与其他会话的推送事件必须被严格忽略。
	bus.emit(eventSurfaceUpdated, mustJSON(t, map[string]any{
		"mountSeq":   3,
		"sessionId":  "sess-pan",
		"snapshotId": snapID,
		"reason":     actionReturnFromPanel,
	}))
	bus.emit(eventSurfaceUpdated, mustJSON(t, map[string]any{
		"mountSeq":   5,
		"sessionId":  "sess-other",
		"snapshotId": snapID,
		"reason":     actionReturnFromPanel,
	}))
	tt.Frame()
	if !vpMounted {
		t.Fatal("旧 MountSeq 或其他会话的推送事件绝不得卸载当前面板视口")
	}

	// 3. 在对话里点「放回对话」后服务端推送 return_from_panel，面板应卸载视口且不回弹。
	rpc.stateResp.Artifacts[0].InPanel = false
	bus.emit(eventSurfaceUpdated, mustJSON(t, map[string]any{
		"mountSeq": 5, "sessionId": "sess-pan", "snapshotId": snapID, "reason": actionReturnFromPanel, "refresh": true,
	}))
	tt.Frame()
	if vpMounted || !tt.HasText(mZH.PreviewWebPanelDesc()) {
		t.Fatalf("返回对话流后应卸载面板视口并回到空态，禁止刷新回弹：vpMounted=%v texts=%v", vpMounted, tt.Texts())
	}
	if vpMounts < 1 {
		t.Fatalf("期望至少完成 1 次面板视口挂载，实际=%d", vpMounts)
	}

	// 4. 卸载面板必须注销订阅，防止内存与回调泄漏。
	mountedSig.Set(false)
	tt.Frame()
	if bus.unsubs != 1 || len(bus.subs) != 0 {
		t.Fatalf("卸载面板后应注销事件订阅：unsubs=%d active=%d", bus.unsubs, len(bus.subs))
	}
	assertCleanReactive(t, tt)
}

func TestPreviewPanelKeepsPageOnBlurAndYieldsWhenHidden(t *testing.T) {
	snapID := "snap-focus"
	shownSig := ui.NewSignal(true)
	anyFocused := true

	rpc := newMockPreviewRPC(pluginapi.WebSurfaceStateResponse{
		Mode: "preview", MountSeq: 2, ActiveID: snapID,
		Artifacts: []pluginapi.PreviewArtifactView{{
			SnapshotID: snapID, SessionID: "sess-foc", Title: "Focus Panel", Published: true, InPanel: true,
		}},
	})
	posterBmp := makeTestBitmap(t, 120, 90, color.RGBA{R: 120, G: 160, B: 230, A: 255})
	var vpMounted bool
	vpMounts := 0

	view := pluginsurface.View{
		PluginID: "plume.preview", SlotID: "preview-panel", SurfaceID: "panel-focus",
		SessionID: "sess-foc", TabID: 3, MountSeq: 2,
		Shown: shownSig,
		Call:  rpc.call,
	}
	deps := Deps{
		BuildViewport: func(resID string) {
			vpMounts++
			vpMounted = true
			ui.OnCleanup(func() { vpMounted = false })
			ui.Text("FOCUS_VP_" + resID)
		},
		Focused: func() bool { return anyFocused },
		Poster:  func(string) *ui.Bitmap { return posterBmp },
	}

	tt, _ := newThemedTester(520, 560, false, func() {
		BuildPanel(view, deps)
	})
	tt.Frame()
	tt.Frame()
	if !vpMounted {
		t.Fatal("初始聚焦且可见时面板应挂载活视口")
	}

	// 1. 切走窗口：网页照常保留，只把焦点状态如实同步给宿主。
	anyFocused = false
	tt.SetWindowActive(false)
	tt.Frame()
	if !vpMounted || vpMounts != 1 {
		t.Fatalf("切走窗口不得卸载网页：mounted=%v mounts=%d", vpMounted, vpMounts)
	}
	lastSync := rpc.syncMountRequests()[len(rpc.syncMountRequests())-1]
	if lastSync.Focused {
		t.Fatalf("失焦后 sync_mount 应上报 Focused=false：%+v", lastSync)
	}
	anyFocused = true
	tt.SetWindowActive(true)
	tt.Frame()

	// 2. 面板切至隐藏态（v.Shown=false）让出视口并上报 Visible=false，重新显示后恢复。
	shownSig.Set(false)
	tt.Frame()
	if vpMounted {
		t.Fatal("v.Shown=false 隐藏态必须暂停并卸载面板视口")
	}
	hiddenSync := rpc.syncMountRequests()[len(rpc.syncMountRequests())-1]
	if hiddenSync.Visible {
		t.Fatalf("隐藏态 sync_mount 应上报 Visible=false：%+v", hiddenSync)
	}

	shownSig.Set(true)
	tt.Frame()
	if !vpMounted {
		t.Fatal("v.Shown 恢复 true 后面板应重新挂载活视口")
	}
	resumedSync := rpc.syncMountRequests()[len(rpc.syncMountRequests())-1]
	if !resumedSync.Visible || !resumedSync.Focused {
		t.Fatalf("恢复显态后 sync_mount 应上报 Visible=true, Focused=true：%+v", resumedSync)
	}
	assertCleanReactive(t, tt)
}

func TestPreviewPanelUnavailableNoticeAndAutoOpen(t *testing.T) {
	mZH := locales.In("zh-Hans")
	snapID := "snap-avail"
	art := pluginapi.PreviewArtifactView{
		SnapshotID: snapID, SessionID: "sess-avail", Title: "Preview Panel",
		Published: true, InPanel: true,
	}

	// 1. WebViewAvailable()==false 时即使 BuildViewport 非空也应降级展示不可用提示。
	rpc1 := newMockPreviewRPC(pluginapi.WebSurfaceStateResponse{
		Mode: "preview", MountSeq: 1, ActiveID: snapID, Artifacts: []pluginapi.PreviewArtifactView{art},
	})
	tt1, _ := newThemedTester(520, 480, false, func() {
		BuildPanel(pluginsurface.View{
			PluginID: "plume.preview", SlotID: "preview-panel", SurfaceID: "p-unavail",
			SessionID: "sess-avail", MountSeq: 1, Call: rpc1.call,
		}, Deps{
			BuildViewport:    func(resID string) { ui.Text("SHOULD_NOT_MOUNT_" + resID) },
			WebViewAvailable: func() bool { return false },
		})
	})
	tt1.Frame()
	tt1.Frame()
	if tt1.HasText("SHOULD_NOT_MOUNT_"+snapID) || !tt1.HasText(mZH.PreviewWebUnavailable()) {
		t.Fatalf("WebView 不可用时应渲染不可用占位，texts=%v", tt1.Texts())
	}

	// 2. 面板可见但网页还没打开时自动打开，且不冒充用户手势。
	rpc2 := newMockPreviewRPC(pluginapi.WebSurfaceStateResponse{
		Mode: "preview", MountSeq: 2, ActiveID: snapID, Artifacts: []pluginapi.PreviewArtifactView{art},
	})
	tt2, _ := newThemedTester(520, 620, false, func() {
		BuildPanel(pluginsurface.View{
			PluginID: "plume.preview", SlotID: "preview-panel", SurfaceID: "p-popout",
			SessionID: "sess-avail", MountSeq: 2, Call: rpc2.call,
		}, Deps{
			BuildViewport:    func(resID string) { ui.Text("LIVE_" + resID) },
			WebViewAvailable: func() bool { return true },
			HasLiveHandle:    func(string) bool { return false },
		})
	})
	tt2.Frame()
	tt2.Frame()
	acts := rpc2.actionRequests()
	hasAutoMove := false
	for _, a := range acts {
		if a.ActionID == actionMoveToPanel && a.ResourceID == snapID && a.GestureToken == "" {
			hasAutoMove = true
		}
	}
	if !hasAutoMove {
		t.Fatalf("无活句柄可见面板应自动触发 move_to_panel，实际动作=%+v", acts)
	}
	assertCleanReactive(t, tt2)
}
