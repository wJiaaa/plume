// media_pr_cards_test.go 验证可见卡片多窗格切换与回收、受控媒体复制/另存为/揭示，
// 以及目录/通知/工作树告警聚合。
package actions

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/shell/pluginui"
	"plume/internal/app/shell/turnhost/sessionops"
	"plume/internal/app/state"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	vcsworktree "plume/internal/plugin/builtin/vcs/worktree"
	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/ui/engines/pluginsurface"
)

func makeTinyPNGWithColor(t *testing.T, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, c)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func makeTinyPNG(t *testing.T) []byte {
	t.Helper()
	return makeTinyPNGWithColor(t, color.RGBA{R: 255, G: 100, B: 50, A: 255})
}

func TestVisibleCardsMultiPaneTrackingAndEviction(t *testing.T) {
	dataDir := t.TempDir()
	app, rt, _ := newTestAppWithSerialUI(t, dataDir)
	pluginRT := pluginruntime.NewWithOptions(dataDir, rt.Dispatch, func(string) bool { return true })
	t.Cleanup(func() { _ = pluginRT.Close(context.Background()) })

	manifest := pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              "plume.card-probe",
		DisplayName:     "Card Probe",
		Version:         "1.0.0",
		API:             pluginapi.V2_13Range,
		Runtime:         pluginapi.RuntimeNativeBin,
		Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
		UISlots: []pluginapi.UISlotDecl{
			{Kind: pluginapi.UISlotToolCard, ID: "tool-card", Title: "Card"},
			{Kind: pluginapi.UISlotCodeBlock, ID: "code-card", Title: "Code"},
		},
	}
	if err := pluginRT.RegisterBuiltinContractPlugin(pluginruntime.BuiltinContractSpec{
		Manifest:  manifest,
		RunStream: serveSimplePluginStream(manifest.ID, manifest.Version, nil, nil, nil),
	}); err != nil {
		t.Fatalf("RegisterBuiltinContractPlugin: %v", err)
	}
	if err := pluginRT.RefreshAndSync(context.Background()); err != nil {
		t.Fatalf("RefreshAndSync: %v", err)
	}

	mgr := pluginui.NewManager(pluginui.ManagerConfig{Runtime: pluginRT})
	t.Cleanup(mgr.Close)

	h := New(Deps{
		App:         app,
		RT:          rt,
		PluginRT:    func() *pluginruntime.Runtime { return pluginRT },
		PluginUIMgr: func() *pluginui.Manager { return mgr },
	})
	defer h.Close()

	// 1. 主副两窗同时可见 call-1，主窗另含代码块 blk-1。
	h.RecordVisiblePluginCodeBlock("primary", "blk-1")
	h.SyncVisiblePluginCards("primary", "sess-1", VisibleCards{
		CallIDs: map[string]struct{}{"call-1": {}},
	})
	h.SyncVisiblePluginCards("secondary", "sess-1", VisibleCards{
		CallIDs: map[string]struct{}{"call-1": {}},
	})

	callSurf := "ext:plume.card-probe:tool-card:call-1"
	codeSurf := "ext:plume.card-probe:code-card:blk-1"
	if _, ok := h.visibleCards["primary"][callSurf]; !ok {
		t.Fatalf("primary 应记录可见卡片 %q", callSurf)
	}
	if _, ok := h.visibleCards["primary"][codeSurf]; !ok {
		t.Fatalf("primary 应合并本帧代码块 %q", codeSurf)
	}
	if len(h.frameCodeBlocks["primary"]) != 0 {
		t.Fatal("SyncVisiblePluginCards 消费后必须清空 frameCodeBlocks")
	}

	// 2. 主窗滚走 call-1 与 blk-1，副窗仍保留 call-1。
	h.SyncVisiblePluginCards("primary", "sess-1", VisibleCards{})
	if _, exists := h.visibleCards["primary"]; exists {
		t.Fatal("primary 无可见卡片时应清理窗格键")
	}
	if !hasVisibleCardElsewhere(h.visibleCards, "primary", callSurf) {
		t.Fatal("副窗仍持有 call-1 时 hasVisibleCardElsewhere 必须为 true")
	}
	if hasVisibleCardElsewhere(h.visibleCards, "primary", codeSurf) {
		t.Fatal("无其他窗格持有 blk-1 时应判定可回收")
	}

	// 3. 副窗也滚走 call-1，表清空。
	h.SyncVisiblePluginCards("secondary", "sess-1", VisibleCards{})
	if len(h.visibleCards) != 0 {
		t.Fatalf("全部窗格滚走后 visibleCards 应清空，实际=%v", h.visibleCards)
	}
}

func TestMediaCopySaveRevealAndImageCardDeps(t *testing.T) {
	dataDir := t.TempDir()
	app, rt, uiLoop := newTestAppWithSerialUI(t, dataDir)
	app.ReplaceSessionList([]session.Summary{{ID: "sess-a"}, {ID: "sess-b"}})
	app.Views["sess-a"] = &state.SessionView{Id: "sess-a"}

	store := sessionops.PluginMediaStore{DataDir: dataDir, Store: rt.Data.Store}
	pngBytes := makeTinyPNG(t)
	refA, err := store.Save(context.Background(), "sess-a", "image/png", pngBytes)
	if err != nil {
		t.Fatalf("save sess-a png: %v", err)
	}
	refB, err := store.Save(context.Background(), "sess-b", "image/png", pngBytes)
	if err != nil {
		t.Fatalf("save sess-b png: %v", err)
	}
	refGen, err := store.Save(context.Background(), sessionops.ImageGenMediaSessionID, "image/png", pngBytes)
	if err != nil {
		t.Fatalf("save _imagegen png: %v", err)
	}
	refTxt, err := store.Save(context.Background(), "sess-a", "text/plain", []byte("not an image"))
	if err != nil {
		t.Fatalf("save txt: %v", err)
	}

	var clipboardBytes []byte
	app.Host.WriteClipboardImage = func(raw []byte) error {
		clipboardBytes = append([]byte(nil), raw...)
		return nil
	}

	// 1. 跨会话媒体与非图片扩展名必须拒绝复制。
	if err := CopyAuthorizedDeviceMediaImageWithWriter(context.Background(), "sess-a", store, refB, app.Host.WriteClipboardImage); err == nil {
		t.Fatal("跨会话 mediaRef 复制必须拒绝")
	}
	if err := CopyAuthorizedDeviceMediaImageWithWriter(context.Background(), "sess-a", store, refTxt, app.Host.WriteClipboardImage); err == nil {
		t.Fatal("非图片扩展名 mediaRef 复制必须拒绝")
	}
	if err := CopyAuthorizedDeviceMediaImageWithWriter(context.Background(), "sess-a", store, refA, app.Host.WriteClipboardImage); err != nil {
		t.Fatalf("同会话图片复制失败: %v", err)
	}
	if len(clipboardBytes) == 0 {
		t.Fatal("剪贴板应收到编码后的 PNG 字节")
	}

	// 2. 另存为与文件管理器定位跨会话拦截与正常写盘。
	savedTarget := filepath.Join(t.TempDir(), "exported.png")
	saveDone := make(chan struct{})
	app.Host.SaveFileDialog = func(mygo.SaveDialogOptions) (string, error) {
		return savedTarget, nil
	}
	var revealedPath string
	var openedPreviewPath string
	var draftApplied atomic.Int32
	var draftAttachCount atomic.Int32
	var annotateSavedFn func([]byte)
	var annotateSrcPath string

	h := New(Deps{
		App:     app,
		RT:      rt,
		DataDir: dataDir,
		OpenFilePreview: func(absPath string, _ int) {
			openedPreviewPath = absPath
		},
		OpenAnnotate: func(absPath, _ string, onSaved func([]byte)) {
			annotateSrcPath = absPath
			annotateSavedFn = onSaved
		},
		ApplyComposerDraft: func(_ state.DraftTarget, _ string, _ bool, attachPaths []string) {
			draftApplied.Add(1)
			draftAttachCount.Store(int32(len(attachPaths)))
		},
	})
	h.showItemInFolder = func(absPath string) {
		revealedPath = absPath
	}
	defer h.Close()

	viewA := pluginsurface.View{SessionID: "sess-a"}
	if err := h.SaveAuthorizedDeviceMediaImage(viewA, refB); err == nil {
		t.Fatal("跨会话另存为必须拒绝")
	}
	if err := h.RevealAuthorizedDeviceMediaImage(viewA, refB); err == nil {
		t.Fatal("跨会话定位显示必须拒绝")
	}
	if err := h.RevealAuthorizedDeviceMediaImage(viewA, refA); err != nil {
		t.Fatalf("合法图片定位显示失败: %v", err)
	}
	if revealedPath == "" || !strings.HasPrefix(revealedPath, dataDir) {
		t.Fatalf("期望定位受控目录内文件，实际=%q", revealedPath)
	}

	uiLoop.Run(func() {
		if err := h.SaveAuthorizedDeviceMediaImage(viewA, refGen); err != nil {
			t.Errorf("触发受控另存为失败: %v", err)
		}
	})
	go func() {
		waitUntil(t, "另存为落盘完成", func() bool {
			info, statErr := os.Stat(savedTarget)
			return statErr == nil && info.Size() > 0
		})
		close(saveDone)
	}()
	select {
	case <-saveDone:
	case <-time.After(3 * time.Second):
		t.Fatal("等待受控另存为落盘超时")
	}
	// 等待保存完成后的成功 Toast 在串行 UI 队列中落账。
	uiLoop.Run(func() {})

	// 3. 验证 ImageCardDeps 窄回调：CopyMedia / AttachMedia / OpenInTab 权限隔离与 Annotate 血缘闭环。
	var derivedRef string
	uiLoop.Run(func() {
		deps := h.ImageCardDeps(viewA)
		clipboardBytes = nil
		if err := deps.CopyMedia(refB); err == nil {
			t.Errorf("ImageCardDeps.CopyMedia 必须拒绝跨会话 mediaRef")
		}
		if err := deps.CopyMedia(refA); err != nil || len(clipboardBytes) == 0 {
			t.Errorf("ImageCardDeps.CopyMedia 复制已授权图片失败: err=%v len=%d", err, len(clipboardBytes))
		}
		if err := deps.AttachMedia("sess-a", refB); err == nil {
			t.Errorf("ImageCardDeps.AttachMedia 必须拒绝跨会话 mediaRef")
		}
		if err := deps.AttachMedia("sess-a", refGen); err != nil || draftApplied.Load() != 1 || draftAttachCount.Load() != 1 {
			t.Errorf("ImageCardDeps.AttachMedia 附加已授权图片失败: err=%v drafts=%d attach=%d", err, draftApplied.Load(), draftAttachCount.Load())
		}
		if deps.OpenInTab(refB) {
			t.Errorf("ImageCardDeps.OpenInTab 必须拒绝跨会话 mediaRef")
		}
		if !deps.OpenInTab(refA) || openedPreviewPath == "" {
			t.Errorf("ImageCardDeps.OpenInTab 应打开已授权图片预览: path=%q", openedPreviewPath)
		}

		// 跨会话 refB 不得拉起批注编辑器。
		annotateSrcPath = ""
		annotateSavedFn = nil
		deps.Annotate(refB, func(string) { t.Errorf("跨会话 refB 不得触发批注保存") })
		if annotateSrcPath != "" || annotateSavedFn != nil {
			t.Errorf("跨会话 refB 不得拉起批注编辑器: src=%q", annotateSrcPath)
		}

		// 合法私有父图 refA 拉起批注并保存不同像素派生图后，应写入 _imagegen CAS、登记 annotated 资产并自动提升父节点建边。
		annotatedPNG := makeTinyPNGWithColor(t, color.RGBA{R: 30, G: 210, B: 120, A: 255})
		deps.Annotate(refA, func(ref string) { derivedRef = ref })
		if annotateSrcPath == "" || annotateSavedFn == nil {
			t.Errorf("已授权 refA 应拉起批注编辑器")
		} else {
			annotateSavedFn(annotatedPNG)
		}
	})

	if !strings.HasPrefix(derivedRef, "media://"+sessionops.ImageGenMediaSessionID+"/") {
		t.Fatalf("批注保存应生成 _imagegen 派生引用，实际=%q", derivedRef)
	}
	lin, err := store.Lineage(context.Background(), "", derivedRef)
	if err != nil {
		t.Fatalf("查询批注派生图全局血缘失败: %v", err)
	}
	if lin.Root.Kind != "annotated" || lin.Root.Source != "host.annotate" || lin.Root.SessionID != "sess-a" {
		t.Fatalf("批注派生资产元数据异常: %+v", lin.Root)
	}
	if len(lin.Edges) != 1 || lin.Edges[0].Relation != "annotate" || lin.Edges[0].ChildID != lin.Root.ObjectID {
		t.Fatalf("批注血缘边应精确记录 parent -> derived (annotate)，实际=%+v", lin.Edges)
	}
	if len(lin.Items) != 2 {
		t.Fatalf("私有父图经 #22 自动提升后全局血缘应含父子 2 个节点，实际=%+v", lin.Items)
	}

	_ = h.UsageDeps()
}

func TestCatalogNotificationsWorktreeWarningAndStartPane(t *testing.T) {
	dataDir := t.TempDir()
	app, rt, _ := newTestAppWithSerialUI(t, dataDir)
	pluginRT := pluginruntime.NewWithOptions(dataDir, rt.Dispatch, func(string) bool { return true })
	t.Cleanup(func() { _ = pluginRT.Close(context.Background()) })

	for _, id := range []string{"plume.ops", "plume.subagents", vcsworktree.PluginID} {
		m := pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              id,
			DisplayName:     id,
			Version:         "1.0.0",
			API:             pluginapi.V2_13Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
		}
		if err := pluginRT.RegisterBuiltinContractPlugin(pluginruntime.BuiltinContractSpec{
			Manifest:  m,
			RunStream: serveSimplePluginStream(m.ID, m.Version, nil, nil, nil),
		}); err != nil {
			t.Fatalf("register %s: %v", id, err)
		}
	}
	if err := pluginRT.RefreshAndSync(context.Background()); err != nil {
		t.Fatalf("RefreshAndSync: %v", err)
	}

	mgr := pluginui.NewManager(pluginui.ManagerConfig{Runtime: pluginRT})
	t.Cleanup(mgr.Close)
	extUI := newTestExtUI(t, mgr, []pluginui.ExternalSlotEntry{
		{
			PluginID: "plume.ops", Origin: "builtin", DisplayName: "Ops", Generation: "g1",
			Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPage, ID: "ops", Title: "Ops"},
		},
	})

	rt.Collab.Tasks().Upsert(delivery.TaskRecord{
		ID:              "task-1",
		ParentSessionID: "sess-parent",
		ChildSessionID:  "sess-child",
		Origin:          delivery.TaskOriginLocal,
		Agent:           "reviewer",
		Description:     "Review changes",
		State:           delivery.TaskRunning,
		StartedAt:       time.Now().Add(-3 * time.Second).UnixMilli(),
	})

	hasCoord := true
	railPages := extUI.RailPages(locales.Messages{})
	if len(railPages) != 1 || railPages[0].ID != "ext:plume.ops:ops" {
		t.Fatalf("期望 extUI 注册真实独立页槽位，实际=%+v", railPages)
	}
	opsPageID := railPages[0].ID
	verbatimTitle := "prod-box: " + strings.Repeat("a", 60)
	if _, err := pluginRT.Notifications().UpsertNotification(vcsworktree.PluginID, pluginapi.NotificationSpec{
		ID:       "sched-1",
		Title:    "Nightly",
		Tone:     pluginapi.NotificationToneDanger,
		Unread:   true,
		Priority: 2,
	}); err != nil {
		t.Fatalf("UpsertNotification: %v", err)
	}
	pluginRT.Notifications().ReplacePluginNotifications("plume.ops", []pluginapi.NotificationSpec{{
		ID:             "ops-apr-1",
		Title:          verbatimTitle,
		Tone:           pluginapi.NotificationToneWarning,
		Unread:         true,
		Priority:       1,
		PageSlotID:     "ops",
		SessionID:      "sess-1",
		AutoReadOnPage: true,
	}}, false)
	h := New(Deps{
		App:                    app,
		RT:                     rt,
		PluginRT:               func() *pluginruntime.Runtime { return pluginRT },
		PluginUIMgr:            func() *pluginui.Manager { return mgr },
		ExtUI:                  func() *pluginui.ExternalUIAdapter { return extUI },
		HasWorktreeCoordinator: func() bool { return hasCoord },
	})
	defer h.Close()

	// 1. Catalog / DetailMeta / InstalledPluginMetaMap。
	catalog := h.PluginCatalog(locales.Messages{})
	if len(catalog) < 3 {
		t.Fatalf("期望目录包含 3 个插件，实际=%d", len(catalog))
	}
	detail, ok := h.PluginDetailMeta("plume.ops")
	if !ok || detail.ID != "plume.ops" {
		t.Fatalf("PluginDetailMeta 结果异常: ok=%v detail=%+v", ok, detail)
	}
	metaMap := h.InstalledPluginMetaMap()
	if _, exists := metaMap["plume.ops"]; !exists {
		t.Fatalf("InstalledPluginMetaMap 缺少 plume.ops")
	}

	// 2. NotificationItems 聚合通用通知与审批通知：按优先级排序、普通对话页 Unread==true、点击跳转独立页，切到目标页后 Unread==false。
	notifs := h.NotificationItems(locales.Messages{})
	if len(notifs) != 2 || notifs[0].ID != "plume.ops:ops-apr-1" || notifs[1].ID != "plume.worktree:sched-1" {
		t.Fatalf("NotificationItems 结果异常: %+v", notifs)
	}
	if !notifs[0].Unread || notifs[0].Title != verbatimTitle || notifs[0].SessionID != "sess-1" || notifs[0].Priority != 1 {
		t.Fatalf("审批通知未读态或字段透传异常: %+v", notifs[0])
	}
	app.MainWindow().SetNotifyOpen(true)
	notifs[0].OnClick()
	if app.MainWindow().IsNotifyOpen() || app.MainWindow().ActivePluginRailPage != opsPageID {
		t.Fatalf("点击审批通知应关闭弹窗并打开目标页: notify=%v page=%q", app.MainWindow().IsNotifyOpen(), app.MainWindow().ActivePluginRailPage)
	}
	if onPageNotifs := h.NotificationItems(locales.Messages{}); len(onPageNotifs) != 2 || onPageNotifs[0].Unread {
		t.Fatalf("位于目标独立页时通知应判为已读: %+v", onPageNotifs)
	}

	// 2b. 空 pageSlotId 保护：主窗位于普通对话视图（ActivePluginRailPage==""）不得误判为已读，且无 pageSlotId/sessionID 时点击不导航。
	app.LeavePluginRailPage()
	pluginRT.Notifications().ReplacePluginNotifications("plume.ops", []pluginapi.NotificationSpec{{
		ID:             "ops-apr-empty",
		Title:          verbatimTitle,
		Tone:           pluginapi.NotificationToneWarning,
		Unread:         true,
		Priority:       1,
		AutoReadOnPage: true,
	}}, false)
	emptyNotifs := h.NotificationItems(locales.Messages{})
	if len(emptyNotifs) != 2 || !emptyNotifs[0].Unread {
		t.Fatalf("空 pageSlotId 在普通对话页下必须保持 Unread==true: %+v", emptyNotifs)
	}
	app.MainWindow().SetNotifyOpen(true)
	emptyNotifs[0].OnClick()
	if app.MainWindow().ActivePluginRailPage != "" {
		t.Fatalf("空 pageSlotId 点击不得误导航独立页: page=%q", app.MainWindow().ActivePluginRailPage)
	}
	pluginRT.Notifications().ReplacePluginNotifications("plume.ops", []pluginapi.NotificationSpec{{
		ID:             "ops-apr-1",
		Title:          verbatimTitle,
		Tone:           pluginapi.NotificationToneWarning,
		Unread:         true,
		Priority:       1,
		PageSlotID:     "ops",
		SessionID:      "sess-1",
		AutoReadOnPage: true,
	}}, false)

	// 3. CollectStartPanePlugins 汇总子代理任务与去重活动栏页。
	startSnap := h.CollectStartPanePlugins("sess-parent", "", locales.Messages{})
	if len(startSnap.Subagents) != 1 || startSnap.Subagents[0].TaskID != "task-1" || !startSnap.Subagents[0].Running {
		t.Fatalf("CollectStartPanePlugins 子代理列表异常: %+v", startSnap.Subagents)
	}
	if len(startSnap.RailPages) != 1 || startSnap.RailPages[0].ID != "ext:plume.ops:ops" {
		t.Fatalf("CollectStartPanePlugins 独立页列表异常: %+v", startSnap.RailPages)
	}

	// 4. InspectLocalPluginDir 校验无效目录返回错误。
	if _, err := InspectLocalPluginDir(t.TempDir()); err == nil {
		t.Fatal("空目录 InspectLocalPluginDir 应返回错误")
	}
	// 5. OnPluginUninstalled 与 PrepareDeleteWarning 空态安全返回。
	h.OnPluginUninstalled("plume.ops")
	if _, hasImm, probeRPC := h.PrepareDeleteWarning("sess-1"); hasImm || (probeRPC != nil && func() bool { _, ok := probeRPC(); return ok }()) {
		t.Fatal("无删除说明时 PrepareDeleteWarning 应返回 false")
	}
	if err := h.SetPluginEnabled("plume.ops", false); err != nil {
		t.Fatalf("SetPluginEnabled(false) 失败: %v", err)
	}
	if h.IsPluginEnabled("plume.ops") {
		t.Fatal("停用后 IsPluginEnabled 应返回 false")
	}
	// OnPluginUninstalled 已清空 plume.ops 通知，停用后再补一条验证 SnapshotEnabled 按启用状态过滤。
	pluginRT.Notifications().ReplacePluginNotifications("plume.ops", []pluginapi.NotificationSpec{{
		ID: "ops-after-disable", Title: "hidden", Unread: true, Priority: 1,
	}}, false)
	if afterDisable := h.NotificationItems(locales.Messages{}); len(afterDisable) != 1 || afterDisable[0].ID != "plume.worktree:sched-1" {
		t.Fatalf("plume.ops 停用后应隐藏审批通知，实际=%+v", afterDisable)
	}
	if err := h.RefreshPlugins(context.Background()); err != nil {
		t.Fatalf("RefreshPlugins 失败: %v", err)
	}
	// 确认无运行时时 SetPluginEnabled 返回错误。
	hNoRT := New(Deps{})
	if err := hNoRT.SetPluginEnabled("plume.ops", true); err == nil {
		t.Fatal("无运行时时 SetPluginEnabled 必须返回错误")
	}
}
