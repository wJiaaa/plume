package shell

import (
	"context"
	"fmt"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"

	"plume/internal/app/shell/pluginui"
	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/ui/engines/pluginsurface"
)

func hasShellStatusRole(tt *ui.Tester) bool {
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleStatus {
			return true
		}
	}
	return false
}

func dumpRailSwitchShot(t *testing.T, h *harness, name string) {
	t.Helper()
	dir := os.Getenv("PLUME_DUMP_RAIL_SWITCH_SHOTS")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("创建切页验证截图目录失败: %v", err)
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatalf("创建切页验证截图失败: %v", err)
	}
	defer func() { _ = f.Close() }()
	if err := png.Encode(f, h.tester.Image()); err != nil {
		t.Fatalf("编码切页验证截图失败: %v", err)
	}
}

func TestRailPageSwitchBotsAndGalleryNoSkeletonFlicker(t *testing.T) {
	t.Setenv(pluginapi.EnvPluginLocale, "zh-Hans")
	h := newSplitE2EHarness(t)
	pluginRT := attachContractPluginsForCollabE2E(t, h)
	const (
		testWorkspacePluginID = "com.plumeai.test-workspace"
		testGalleryPluginID   = "com.plumeai.test-gallery"
	)
	if err := pluginRT.RegisterBuiltinContractPlugin(pluginruntime.BuiltinContractSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              testWorkspacePluginID,
			Version:         "1.0.0",
			DisplayName:     "工作区",
			Description:     "切页零骨架回归测试用带侧栏独立页",
			API:             pluginapi.V2_15Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnStartup},
			Capabilities: []pluginapi.CapabilityGrant{
				{Name: pluginapi.CapUIPublish},
			},
			UISlots: []pluginapi.UISlotDecl{
				{Kind: pluginapi.UISlotPage, ID: "workspace", Title: "工作区", Icon: "orbit", Order: 15},
				{Kind: pluginapi.UISlotPageSidebar, ID: "workspace-sidebar", PageID: "workspace", Title: "工作区侧栏"},
			},
		},
		RunStream: func(ctx context.Context, r io.Reader, w io.Writer) error {
			srv := pluginsdk.New(pluginapi.Identity{ID: testWorkspacePluginID, Version: "1.0.0", API: pluginapi.V2_15Range})
			_ = srv.OnUIMount(func(_ context.Context, _ pluginapi.UIMountRequest, _ *pluginsdk.Host) error { return nil })
			return srv.RunStream(ctx, r, w)
		},
	}); err != nil {
		t.Fatalf("注册测试工作区独立页失败: %v", err)
	}
	if err := h.app.pluginUIMgr.RegisterNativeView(
		pluginui.NativeViewKey{PluginID: testWorkspacePluginID, Slot: pluginapi.UISlotPage, SlotID: "workspace"},
		func(pluginsurface.View) {
			ui.Text("工作区测试空态")
		},
	); err != nil {
		t.Fatalf("注册测试工作区主页原生视图失败: %v", err)
	}
	if err := h.app.pluginUIMgr.RegisterNativeView(
		pluginui.NativeViewKey{PluginID: testWorkspacePluginID, Slot: pluginapi.UISlotPageSidebar, SlotID: "workspace-sidebar"},
		func(pluginsurface.View) {
			ui.Text("新建工作区项")
		},
	); err != nil {
		t.Fatalf("注册测试工作区侧栏原生视图失败: %v", err)
	}
	if err := pluginRT.RegisterBuiltinContractPlugin(pluginruntime.BuiltinContractSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              testGalleryPluginID,
			Version:         "1.0.0",
			DisplayName:     "画廊",
			Description:     "切页零骨架回归测试用外置形态画廊独立页",
			API:             pluginapi.V2_15Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnStartup},
			Capabilities: []pluginapi.CapabilityGrant{
				{Name: pluginapi.CapUIPublish},
			},
			UISlots: []pluginapi.UISlotDecl{{
				Kind:  pluginapi.UISlotPage,
				ID:    "gallery",
				Title: "画廊",
				Icon:  "images",
				Order: 20,
			}},
		},
		RunStream: func(ctx context.Context, r io.Reader, w io.Writer) error {
			srv := pluginsdk.New(pluginapi.Identity{ID: testGalleryPluginID, Version: "1.0.0", API: pluginapi.V2_15Range})
			_ = srv.OnUIMount(func(_ context.Context, _ pluginapi.UIMountRequest, _ *pluginsdk.Host) error { return nil })
			return srv.RunStream(ctx, r, w)
		},
	}); err != nil {
		t.Fatalf("注册测试画廊独立页失败: %v", err)
	}
	if err := h.app.pluginUIMgr.RegisterNativeView(
		pluginui.NativeViewKey{PluginID: testGalleryPluginID, Slot: pluginapi.UISlotPage, SlotID: "gallery"},
		func(pluginsurface.View) {
			ui.Text("外置画廊测试页")
		},
	); err != nil {
		t.Fatalf("注册测试画廊原生视图失败: %v", err)
	}
	if err := pluginRT.RefreshAndSync(context.Background()); err != nil {
		t.Fatalf("刷新插件目录失败: %v", err)
	}
	h.app.extUI.InvalidateCatalogCache()
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
	h.app.SetSidebarOpen(true)
	h.app.Prefs.SetTheme("dark")
	h.app.Prefs.SetReduceMotion("off")

	workspacePageID := "ext:" + testWorkspacePluginID + ":workspace"
	galleryPageID := "ext:" + testGalleryPluginID + ":gallery"
	h.app.Prefs.SetSidebarTopNav([]string{"home", workspacePageID, galleryPageID})
	h.notifyAll()
	h.tester.SetDark(true)
	h.tester.Resize(1280, 760)
	h.tester.SetLocale("zh-Hans")
	h.settle()

	// 1. 首次切入「工作区」，等待挂载落定。
	if err := h.tester.Click("工作区"); err != nil {
		t.Fatalf("点击顶部导航「工作区」失败: %v", err)
	}
	h.applyUntil("首次切入工作区并呈现空态", func() bool {
		h.tester.Frame()
		return h.app.MainWindow().ActivePluginRailPage == workspacePageID &&
			h.tester.HasText("工作区测试空态")
	})
	h.settle()
	dumpRailSwitchShot(t, h, "01_workspace_steady")

	// 2. 从「工作区」切到「画廊」：本地快加载不得在任何过渡帧出现骨架屏或重影。
	if err := h.tester.Click("画廊"); err != nil {
		t.Fatalf("点击顶部导航「画廊」失败: %v", err)
	}
	for i := range 25 {
		h.tester.Advance(16 * time.Millisecond)
		if hasShellStatusRole(h.tester) {
			t.Fatalf("切入画廊第 %d 帧不应闪出骨架屏遮罩", i)
		}
		if i == 1 || i == 3 || i == 6 || i == 20 {
			dumpRailSwitchShot(t, h, fmt.Sprintf("02_to_gallery_f%02d", i))
		}
	}
	h.applyUntil("画廊页落定", func() bool {
		h.tester.Frame()
		return h.app.MainWindow().ActivePluginRailPage == galleryPageID
	})
	h.settle()
	if hasShellStatusRole(h.tester) {
		t.Fatal("画廊页落定后不得残留骨架屏")
	}

	// 3. 离开「工作区」后再切回：首帧即渲染工作区侧栏且绝不重播骨架屏，25 帧过渡全程零骨架并稳定收敛。
	if err := h.tester.Click("工作区"); err != nil {
		t.Fatalf("切回顶部导航「工作区」失败: %v", err)
	}
	h.tester.Frame()
	if hasShellStatusRole(h.tester) {
		t.Fatal("切回已访问过的工作区页首帧绝不得重播骨架屏")
	}
	if !h.tester.HasText("新建工作区项") {
		t.Fatalf("切回工作区页首帧应即刻展示工作区侧栏入口，texts=%v", h.tester.Texts())
	}
	dumpRailSwitchShot(t, h, "03_back_to_workspace_f00")
	for i := 1; i <= 25; i++ {
		h.tester.Advance(16 * time.Millisecond)
		if hasShellStatusRole(h.tester) {
			t.Fatalf("切回工作区页第 %d 帧绝不得出现骨架屏重播", i)
		}
		if i == 2 || i == 5 || i == 18 {
			dumpRailSwitchShot(t, h, fmt.Sprintf("03_back_to_workspace_f%02d", i))
		}
	}
	h.applyUntil("切回工作区页收敛至空态", func() bool {
		h.tester.Frame()
		return h.app.MainWindow().ActivePluginRailPage == workspacePageID &&
			h.tester.HasText("工作区测试空态")
	})
	h.settle()
	if hasShellStatusRole(h.tester) {
		t.Fatal("切回工作区页收敛后不得残留骨架屏")
	}
	if h.tester.Animating() {
		t.Fatal("切回工作区页收敛后应严格 0fps 停钟")
	}
}
