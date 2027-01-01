// plugin_pr_image_flow_test.go 在无头壳层中验证通用媒体资产血缘、跨会话附加与 Markdown 灯箱授权边界、
// TSX 通用媒体桥接（media:// 解析、MediaBitmaps.Bump() 驱动 ImageReadyRev、AnnotateMedia 批注保存/取消/越权拦截）
// 以及采屏宿主（SaveMedia 自动登记 screenshot 资产 + RevealMediaFile 路径解析与越权拦截）。
package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"

	deskannotate "plume/internal/app/desktop/annotate"
	"plume/internal/app/shell/pluginops/actions"
	"plume/internal/app/shell/pluginui"
	"plume/internal/app/shell/turnhost/sessionops"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/plugin/runtime/capext"
	engannotate "plume/internal/ui/engines/annotate"
)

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
	h.app.Prefs.SetReduceMotion("on")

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
	if err := h.app.bootstrapPluginHosts(pluginRT, h.app.DataDir); err != nil {
		t.Fatal(err)
	}
	unregV2, err := h.app.wirePluginRuntimeV2(pluginRT, h.store)
	if err != nil {
		t.Fatalf("wirePluginRuntimeV2 failed: %v", err)
	}
	t.Cleanup(unregV2)

	h.tester.SetLocale("zh-Hans")
	h.tester.Resize(1440, 900)
	h.settle()
	return h, pluginRT
}

func TestMediaStoreLineageAttachAuthAndMarkdownLightbox(t *testing.T) {
	h, _ := setupPlan08AcceptanceHarness(t)
	ctx := context.Background()

	wsDir := t.TempDir()
	s1, err := h.store.CreateWithOptions(ctx, session.CreateOptions{
		Title:     "视觉设计会话",
		CWD:       wsDir,
		ProjectID: "proj-art",
	})
	if err != nil {
		t.Fatalf("create s1: %v", err)
	}
	sOther, err := h.store.CreateWithOptions(ctx, session.CreateOptions{
		Title:     "他人私有会话",
		CWD:       wsDir,
		ProjectID: "proj-art",
	})
	if err != nil {
		t.Fatalf("create sOther: %v", err)
	}
	h.app.ReplaceSessionList(append(h.app.Sessions, s1, sOther))
	h.app.sessions.OpenSession(s1.ID)
	waitSessionLoaded(t, h, s1.ID)

	mediaStore := sessionops.PluginMediaStore{DataDir: h.app.DataDir, Store: h.store}
	ref1, err := mediaStore.Save(ctx, sessionops.ImageGenMediaSessionID, "image/png", makePlan08SolidPNG(12, 12, color.RGBA{R: 40, G: 120, B: 210, A: 255}))
	if err != nil {
		t.Fatalf("save ref1: %v", err)
	}
	ref2, err := mediaStore.Save(ctx, sessionops.ImageGenMediaSessionID, "image/png", makePlan08SolidPNG(12, 12, color.RGBA{R: 80, G: 120, B: 210, A: 255}))
	if err != nil {
		t.Fatalf("save ref2: %v", err)
	}
	otherRef, err := mediaStore.Save(ctx, sOther.ID, "image/png", makePlan08SolidPNG(8, 8, color.RGBA{R: 220, G: 40, B: 40, A: 255}))
	if err != nil {
		t.Fatalf("save otherRef: %v", err)
	}

	// 1. 登记 v8 资产与父子血缘边，验证 QueryAssets 与 Lineage 通用持久化能力完好。
	if err := mediaStore.UpsertAsset(ctx, s1.ID, pluginapi.MediaAssetUpsertRequest{
		MediaRef: ref1, Kind: "generated", Source: "com.plumeai.image", Prompt: "cyberpunk skyline base", Width: 12, Height: 12,
	}); err != nil {
		t.Fatalf("UpsertAsset ref1: %v", err)
	}
	if err := mediaStore.UpsertAsset(ctx, s1.ID, pluginapi.MediaAssetUpsertRequest{
		MediaRef: ref2, Kind: "generated", Source: "com.plumeai.image", Prompt: "cyberpunk skyline neon rain", Width: 12, Height: 12,
		Parents: []pluginapi.MediaAssetParent{{MediaRef: ref1, Relation: "edit"}},
	}); err != nil {
		t.Fatalf("UpsertAsset ref2: %v", err)
	}
	qResp, err := mediaStore.QueryAssets(ctx, "", pluginapi.MediaAssetQueryRequest{Query: "cyberpunk skyline"})
	if err != nil || len(qResp.Items) != 2 {
		t.Fatalf("v8 QueryAssets 应返回 2 张生图资产: resp=%+v err=%v", qResp, err)
	}
	linResp, err := mediaStore.Lineage(ctx, "", ref2)
	if err != nil || len(linResp.Items) != 2 || len(linResp.Edges) != 1 || linResp.Edges[0].Relation != "edit" {
		t.Fatalf("v8 Lineage 应包含 2 节点 1 条 edit 血缘边: resp=%+v err=%v", linResp, err)
	}

	// 2. 安全边界回归：未授权跨会话 media:// 引用必须在输入框附加路径被严格拦截。
	expectedAbsPath, _, err := mediaStore.ResolveMediaFile(ctx, ref2)
	if err != nil {
		t.Fatalf("resolve ref2 failed: %v", err)
	}
	if got := actions.ResolveAuthorizedAttachMediaPaths(ctx, mediaStore, s1.ID, []any{otherRef}); len(got) != 0 {
		t.Fatalf("跨会话未授权 media:// 附加必须被拦截，实际放行=%v", got)
	}
	if got := actions.ResolveAuthorizedAttachMediaPaths(ctx, mediaStore, s1.ID, []any{ref2, otherRef}); len(got) != 0 {
		t.Fatalf("包含越权引用的混合附加批次必须整批拒绝，实际放行=%v", got)
	}
	if got := actions.ResolveAuthorizedAttachMediaPaths(ctx, mediaStore, s1.ID, []any{ref2}); len(got) != 1 || filepath.Clean(got[0]) != filepath.Clean(expectedAbsPath) {
		t.Fatalf("同会话已授权 media:// 应解析为本地落盘文件，got=%v want=%q", got, expectedAbsPath)
	}
	if _, statErr := os.Stat(expectedAbsPath); statErr != nil {
		t.Fatalf("已授权落盘图片文件缺失: %v", statErr)
	}

	// 3. Markdown media:// 正式协议：跨会话越权与穿越路径拦截，同会话/_imagegen 授权引用直开当前窗格看图灯箱。
	h.app.CloseImageLightbox()
	if h.app.chat.markdown.OpenMediaRef(s1.ID, "", otherRef) {
		t.Fatal("跨会话未授权 media:// Markdown 链接必须被拦截")
	}
	if h.app.chat.markdown.OpenMediaRef(s1.ID, "", "media://../escape.png") {
		t.Fatal("路径穿越 media:// Markdown 链接必须被拦截")
	}
	if h.app.MainWindow().Lightbox.PeekActive() != nil {
		t.Fatalf("越权或非法 media:// 链接被拦截后不得打开灯箱，实际=%+v", h.app.MainWindow().Lightbox.PeekActive())
	}
	if !h.app.chat.markdown.OpenMediaRef(s1.ID, "", ref2) {
		t.Fatalf("同会话已授权 media:// Markdown 链接应打开看图灯箱，ref=%q", ref2)
	}
	lb := h.app.MainWindow().Lightbox.PeekActive()
	if lb == nil || len(lb.Images) != 1 || lb.Images[0].Path != filepath.Base(expectedAbsPath) {
		t.Fatalf("Markdown media:// 打开的灯箱状态异常：lb=%+v wantPath=%q", lb, filepath.Base(expectedAbsPath))
	}
	h.app.CloseImageLightbox()
	assertTesterDiagnosticsClean(t, h.tester)
}

func TestTSXMediaBridgeResolveAnnotateLineageAndScreenHostUpsert(t *testing.T) {
	h, pluginRT := setupPlan08AcceptanceHarness(t)
	ctx := context.Background()

	s1, err := h.store.CreateWithOptions(ctx, session.CreateOptions{Title: "TSX 媒体桥接会话", CWD: t.TempDir()})
	if err != nil {
		t.Fatalf("create s1: %v", err)
	}
	sOther, err := h.store.CreateWithOptions(ctx, session.CreateOptions{Title: "隔离他人会话", CWD: t.TempDir()})
	if err != nil {
		t.Fatalf("create sOther: %v", err)
	}
	h.app.ReplaceSessionList(append(h.app.Sessions, s1, sOther))
	h.app.sessions.OpenSession(s1.ID)
	waitSessionLoaded(t, h, s1.ID)

	mediaStore := sessionops.PluginMediaStore{DataDir: h.app.DataDir, Store: h.store}
	sharedPNG := makePlan08SolidPNG(24, 18, color.RGBA{R: 60, G: 130, B: 230, A: 255})
	privatePNG := makePlan08SolidPNG(16, 16, color.RGBA{R: 230, G: 90, B: 60, A: 255})
	otherPNG := makePlan08SolidPNG(16, 16, color.RGBA{R: 40, G: 40, B: 40, A: 255})

	sharedRef, err := mediaStore.Save(ctx, sessionops.ImageGenMediaSessionID, "image/png", sharedPNG)
	if err != nil {
		t.Fatalf("save shared media: %v", err)
	}
	privateRef, err := mediaStore.Save(ctx, s1.ID, "image/png", privatePNG)
	if err != nil {
		t.Fatalf("save private media: %v", err)
	}
	otherRef, err := mediaStore.Save(ctx, sOther.ID, "image/png", otherPNG)
	if err != nil {
		t.Fatalf("save other media: %v", err)
	}

	// 1. 截屏落盘 SaveMedia 自动登记 kind="screenshot" / source="com.plumeai.screenshot" 与自动探测宽高。
	shotPNG := makePlan08SolidPNG(32, 20, color.RGBA{R: 30, G: 190, B: 120, A: 255})
	shotRef, err := saveScreenCaptureMedia(ctx, mediaStore, "image/png", shotPNG)
	if err != nil {
		t.Fatalf("saveScreenCaptureMedia 失败: %v", err)
	}
	if !strings.HasPrefix(shotRef, "media://"+sessionops.ScreenCaptureMediaSessionID+"/") {
		t.Fatalf("截屏应落盘至 _screencap，实际=%q", shotRef)
	}
	shotQuery, err := mediaStore.QueryAssets(ctx, "", pluginapi.MediaAssetQueryRequest{
		Kind:   "screenshot",
		Source: "com.plumeai.screenshot",
	})
	if err != nil || len(shotQuery.Items) != 1 || shotQuery.Items[0].MediaRef != shotRef ||
		shotQuery.Items[0].Width != 32 || shotQuery.Items[0].Height != 20 {
		t.Fatalf("截屏应自动入库并探测宽高 32x20，实际=%+v err=%v", shotQuery, err)
	}

	// 2. 验证 screenhost.RevealMediaFile 经 initScreenHost 接线 ResolveMediaPath 拒绝跨会话 media://。
	if h.app.screenHost == nil {
		t.Fatal("bootstrapPluginHosts 后 screenHost 不应为空")
	}
	gestTok, err := h.app.pluginUIMgr.IssueDeclarativeGesture("com.plumeai.gallery", "gen-1", "ext:com.plumeai.gallery:gallery", "files.export", "reveal")
	if err != nil {
		t.Fatalf("签发手势失败: %v", err)
	}
	if err := h.app.screenHost.RevealMediaFile(ctx, "com.plumeai.gallery", s1.ID, capext.RevealMediaRequest{
		MediaRef:     otherRef,
		GestureToken: gestTok,
	}); err == nil {
		t.Fatal("screenhost.RevealMediaFile 必须拒绝跨会话越权 media://")
	}

	// 3. 先注册具备 media.rw 的测试画廊插件与无媒体权限的对照插件，验证 TSXMediaHooks 权限门控、media:// 解析与 ImageReadyRev 递增。
	const (
		galleryPID  = "com.plumeai.gallery"
		gallerySlot = "gallery-modal"
		gallerySurf = "ext:com.plumeai.gallery:gallery-modal"
		noPermPID   = "com.example.noperm"
	)
	for _, spec := range []pluginruntime.TestInProcessPluginSpec{
		{
			Manifest: pluginapi.Manifest{
				ManifestVersion: pluginapi.ManifestVersion,
				ID:              galleryPID,
				Version:         "1.0.0",
				DisplayName:     "Gallery Test",
				API:             pluginapi.V2_15Range,
				Runtime:         pluginapi.RuntimeNativeBin,
				Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
				Capabilities: []pluginapi.CapabilityGrant{
					{Name: pluginapi.CapMediaRW, Reason: "test gallery media access"},
				},
				UISlots: []pluginapi.UISlotDecl{{
					Kind:  pluginapi.UISlotModal,
					ID:    gallerySlot,
					Title: "Gallery Modal",
				}},
			},
			RunStream: func(rCtx context.Context, r io.Reader, w io.Writer) error {
				srv := pluginsdk.New(pluginapi.Identity{ID: galleryPID, Version: "1.0.0", API: pluginapi.V2_15Range})
				return srv.RunStream(rCtx, r, w)
			},
		},
		{
			Manifest: pluginapi.Manifest{
				ManifestVersion: pluginapi.ManifestVersion,
				ID:              noPermPID,
				Version:         "1.0.0",
				DisplayName:     "No Media Perm",
				API:             pluginapi.V2_15Range,
				Runtime:         pluginapi.RuntimeNativeBin,
				Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
			},
			RunStream: func(rCtx context.Context, r io.Reader, w io.Writer) error {
				srv := pluginsdk.New(pluginapi.Identity{ID: noPermPID, Version: "1.0.0", API: pluginapi.V2_15Range})
				return srv.RunStream(rCtx, r, w)
			},
		},
	} {
		if err := pluginRT.RegisterTestInProcessPlugin(spec); err != nil {
			t.Fatalf("注册测试插件 %s 失败: %v", spec.Manifest.ID, err)
		}
	}
	if err := pluginRT.RefreshAndSync(ctx); err != nil {
		t.Fatalf("RefreshAndSync 失败: %v", err)
	}
	h.app.extUI.InvalidateCatalogCache()

	var mediaCleanups []func()
	mediaHooks := h.app.bindTSXMedia(h.app.extUI, h.store, func(fn func()) {
		mediaCleanups = append(mediaCleanups, fn)
	})
	t.Cleanup(func() {
		for i := len(mediaCleanups) - 1; i >= 0; i-- {
			mediaCleanups[i]()
		}
	})
	if mediaHooks.ResolveImageRef == nil || mediaHooks.ImageReadyRev == nil || mediaHooks.AnnotateMedia == nil {
		t.Fatalf("bindTSXMedia 后 TSXMediaHooks 必须完整接线: %+v", mediaHooks)
	}
	revBefore := mediaHooks.ImageReadyRev()
	h.app.Composer.MediaBitmaps.Bump()
	if revAfter := mediaHooks.ImageReadyRev(); revAfter <= revBefore {
		t.Fatalf("MediaBitmaps.Bump() 必须驱动 TSXMediaHooks.ImageReadyRev 递增: before=%d after=%d", revBefore, revAfter)
	}

	// 未声明 media.rw 的插件与跨会话私有 media:// 绝不可解析。
	if bmp, ready := mediaHooks.ResolveImageRef(noPermPID, sharedRef, 128); ready || bmp != nil {
		t.Fatalf("未声明 media.rw 的插件不得解析 media:// 位图: ready=%v bmp=%v", ready, bmp)
	}
	if bmp, ready := mediaHooks.ResolveImageRef(galleryPID, otherRef, 128); ready || bmp != nil {
		t.Fatalf("跨会话 media:// 不得被 TSX ResolveImageRef 解析: ready=%v bmp=%v", ready, bmp)
	}
	// 授权共享 _imagegen、_screencap 与活跃会话私有 media:// 均可异步解码就绪（缩略图 + 原图）。
	h.applyUntil("TSX ResolveImageRef 解析共享缩略图就绪", func() bool {
		bmp, ready := mediaHooks.ResolveImageRef(galleryPID, sharedRef, 128)
		return ready && bmp != nil
	})
	h.applyUntil("TSX ResolveImageRef 解析截屏原图就绪", func() bool {
		bmp, ready := mediaHooks.ResolveImageRef(galleryPID, shotRef, 0)
		return ready && bmp != nil
	})
	h.applyUntil("TSX ResolveImageRef 解析当前会话私有图就绪", func() bool {
		bmp, ready := mediaHooks.ResolveImageRef(galleryPID, privateRef, 128)
		return ready && bmp != nil
	})

	// 4. 验证 TSXMediaHooks.AnnotateMedia：无 media.rw 拒错、跨会话越权拒错不泄路径、取消回报 canceled、保存写 CAS 并登记血缘、关闭表面安全取消。
	var galleryGen string
	for _, entry := range pluginRT.CatalogSnapshot() {
		if entry.ID == galleryPID {
			galleryGen = entry.Generation
			break
		}
	}
	if !h.app.extUI.OpenNativeModalForSession(galleryPID, gallerySlot, s1.ID) {
		t.Fatal("打开测试画廊模态表面失败")
	}
	if !h.app.extUI.IsAnyPluginSurfaceAlive(galleryPID, galleryGen, gallerySurf) {
		t.Fatalf("测试表面应处于活跃存活态: gen=%q surf=%q", galleryGen, gallerySurf)
	}

	noPermCh := make(chan pluginui.TSXMediaAnnotateResult, 1)
	mediaHooks.AnnotateMedia(noPermPID, "1", "ext:com.example.noperm:page", s1.ID, sharedRef, func(res pluginui.TSXMediaAnnotateResult) {
		noPermCh <- res
	})
	if res := <-noPermCh; res.Status != "error" || !strings.Contains(res.Error, "media.rw") {
		t.Fatalf("未声明 media.rw 的 AnnotateMedia 应拒绝，实际=%+v", res)
	}

	// 4a. 越权跨会话 mediaRef 必须返回 error 且不泄露本地路径。
	errCh := make(chan pluginui.TSXMediaAnnotateResult, 1)
	mediaHooks.AnnotateMedia(galleryPID, galleryGen, gallerySurf, s1.ID, otherRef, func(res pluginui.TSXMediaAnnotateResult) {
		errCh <- res
	})
	select {
	case res := <-errCh:
		if res.Status != "error" || strings.Contains(res.Error, h.app.DataDir) || strings.Contains(res.Error, string(filepath.Separator)) {
			t.Fatalf("越权 AnnotateMedia 应返回不含本地路径的 error，实际=%+v", res)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("等待越权 AnnotateMedia 结果超时")
	}

	// 4b. 合法图片拉起批注后用户取消，必须回调 {Status: "canceled"}。
	cancelCh := make(chan pluginui.TSXMediaAnnotateResult, 1)
	go mediaHooks.AnnotateMedia(galleryPID, galleryGen, gallerySurf, s1.ID, privateRef, func(res pluginui.TSXMediaAnnotateResult) {
		cancelCh <- res
	})
	h.applyUntil("批注编辑器打开（取消场景）", func() bool {
		return deskannotate.HasOpen(&h.app.desktop.annotate)
	})
	deskannotate.Close(&h.app.desktop.annotate)
	select {
	case res := <-cancelCh:
		if res.Status != "canceled" || res.MediaRef != "" {
			t.Fatalf("取消批注应回报 canceled，实际=%+v", res)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("等待批注取消回调超时")
	}

	// 4c. 合法图片拉起批注并确认保存，写入 _imagegen CAS + media_assets(annotated) + media_lineage(annotate)，并回报 saved。
	saveCh := make(chan pluginui.TSXMediaAnnotateResult, 1)
	go mediaHooks.AnnotateMedia(galleryPID, galleryGen, gallerySurf, s1.ID, privateRef, func(res pluginui.TSXMediaAnnotateResult) {
		saveCh <- res
	})
	h.applyUntil("批注编辑器打开（保存场景）", func() bool {
		return deskannotate.HasOpen(&h.app.desktop.annotate)
	})
	// 在画布上添加一个标注矩形以保证导出 PNG 与原图字节不同（非 CAS 同哈希自环）。
	if sess := deskannotate.Active(&h.app.desktop.annotate); sess != nil && sess.Doc != nil {
		sess.Doc.AddItem(engannotate.Item{
			Kind:        engannotate.ToolRect,
			Color:       color.NRGBA{R: 255, G: 0, B: 0, A: 255},
			StrokeWidth: 2,
			Start:       engannotate.Point{X: 1, Y: 1},
			End:         engannotate.Point{X: 12, Y: 12},
		})
	}
	if err := deskannotate.CommitInsertToComposer(&h.app.desktop.annotate, locales.In("zh-Hans")); err != nil {
		t.Fatalf("CommitInsertToComposer 失败: %v", err)
	}

	var savedRes pluginui.TSXMediaAnnotateResult
	select {
	case savedRes = <-saveCh:
	case <-time.After(3 * time.Second):
		t.Fatal("等待批注保存回调超时")
	}
	if savedRes.Status != "saved" || !strings.HasPrefix(savedRes.MediaRef, "media://"+sessionops.ImageGenMediaSessionID+"/") {
		t.Fatalf("批注保存应回报合法 _imagegen mediaRef，实际=%+v", savedRes)
	}
	lin, err := mediaStore.Lineage(ctx, "", savedRes.MediaRef)
	if err != nil {
		t.Fatalf("查询 TSX 批注派生图全局血缘失败: %v", err)
	}
	if lin.Root.Kind != "annotated" || lin.Root.Source != "host.annotate" || lin.Root.SessionID != s1.ID {
		t.Fatalf("TSX 批注资产元数据异常: %+v", lin.Root)
	}
	if len(lin.Edges) != 1 || lin.Edges[0].Relation != "annotate" || len(lin.Items) != 2 {
		t.Fatalf("TSX 批注血缘边与父节点提升异常: items=%+v edges=%+v", lin.Items, lin.Edges)
	}

	// 4d. 表面关闭后再调 AnnotateMedia 必须直接回报 canceled 且不打开批注编辑器。
	h.app.extUI.CloseNativeModal(galleryPID, gallerySlot)
	closedCh := make(chan pluginui.TSXMediaAnnotateResult, 1)
	go mediaHooks.AnnotateMedia(galleryPID, galleryGen, gallerySurf, s1.ID, privateRef, func(res pluginui.TSXMediaAnnotateResult) {
		closedCh <- res
	})
	var closedRes pluginui.TSXMediaAnnotateResult
	h.applyUntil("已关闭表面 AnnotateMedia 回报 canceled", func() bool {
		select {
		case closedRes = <-closedCh:
			return true
		default:
			return false
		}
	})
	if closedRes.Status != "canceled" || deskannotate.HasOpen(&h.app.desktop.annotate) {
		t.Fatalf("已关闭表面应直接取消且不打开批注编辑器: res=%+v open=%v", closedRes, deskannotate.HasOpen(&h.app.desktop.annotate))
	}

	_ = pluginRT
}

func TestResolveMediaFileFnAndTSXMediaCapFailClosed(t *testing.T) {
	h, pluginRT := setupPlan08AcceptanceHarness(t)
	ctx := context.Background()

	sess, err := h.store.CreateWithOptions(ctx, session.CreateOptions{Title: "媒体鉴权会话"})
	if err != nil {
		t.Fatal(err)
	}
	h.app.ReplaceSessionList(append(h.app.Sessions, sess))
	h.app.sessions.OpenSession(sess.ID)
	waitSessionLoaded(t, h, sess.ID)

	mediaStore := sessionops.PluginMediaStore{DataDir: h.app.DataDir, Store: h.store}
	genRef, err := mediaStore.Save(ctx, sessionops.ImageGenMediaSessionID, "image/png", makePlan08SolidPNG(4, 4, color.RGBA{R: 1, G: 2, B: 3, A: 255}))
	if err != nil {
		t.Fatal(err)
	}
	shotRef, err := mediaStore.Save(ctx, sessionops.ScreenCaptureMediaSessionID, "image/png", makePlan08SolidPNG(4, 4, color.RGBA{R: 4, G: 5, B: 6, A: 255}))
	if err != nil {
		t.Fatal(err)
	}
	sessRef, err := mediaStore.Save(ctx, sess.ID, "image/png", makePlan08SolidPNG(4, 4, color.RGBA{R: 7, G: 8, B: 9, A: 255}))
	if err != nil {
		t.Fatal(err)
	}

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
	register("com.test.noperm", pluginapi.CapUIHostAction)
	register("com.test.screencap", pluginapi.CapScreenCapture)
	register("com.test.mediarw", pluginapi.CapMediaRW)
	if err := pluginRT.RefreshAndSync(ctx); err != nil {
		t.Fatal(err)
	}

	resolveFn := h.app.pluginUIMgr.Config().ResolveMediaFileFn
	if resolveFn == nil {
		t.Fatal("ResolveMediaFileFn must be wired")
	}
	for _, ref := range []string{genRef, shotRef, sessRef} {
		if _, _, err := resolveFn("com.test.noperm", "", ref); !os.IsPermission(err) {
			t.Fatalf("unprivileged plugin must be denied %s, got err=%v", ref, err)
		}
		if _, _, err := resolveFn("", "", ref); !os.IsPermission(err) {
			t.Fatalf("empty pluginID must be denied %s, got err=%v", ref, err)
		}
	}
	if _, _, err := resolveFn("com.test.screencap", "", shotRef); err != nil {
		t.Fatalf("screen.capture plugin should read _screencap ref, got err=%v", err)
	}
	for _, ref := range []string{genRef, sessRef} {
		if _, _, err := resolveFn("com.test.screencap", "", ref); !os.IsPermission(err) {
			t.Fatalf("screen.capture plugin must be denied %s, got err=%v", ref, err)
		}
	}
	for _, ref := range []string{genRef, shotRef, sessRef} {
		if _, _, err := resolveFn("com.test.mediarw", "", ref); err != nil {
			t.Fatalf("media.rw plugin should read %s, got err=%v", ref, err)
		}
	}

	// pluginRT 为 nil 时 HTML 与 TSX 媒体能力检查必须双双 fail-closed。
	h.app.pluginRT.Store(nil)
	if h.app.hasTSXMediaRefCapability("com.test.mediarw", genRef) {
		t.Fatal("hasTSXMediaRefCapability must return false when pluginRT is nil")
	}
	if _, _, err := resolveFn("com.test.mediarw", "", genRef); !os.IsPermission(err) {
		t.Fatalf("ResolveMediaFileFn must fail closed when pluginRT is nil, got err=%v", err)
	}
}

func mustMarshalJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("json.Marshal(%T) failed: %v", v, err)
	}
	return json.RawMessage(raw)
}
