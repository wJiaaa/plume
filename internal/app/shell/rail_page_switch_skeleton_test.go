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
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/infra/locales"
	pluginruntime "plume/internal/plugin/runtime"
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
	const testGalleryPluginID = "com.plumeai.test-gallery"
	if err := pluginRT.RegisterBuiltinContractPlugin(pluginruntime.BuiltinContractSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              testGalleryPluginID,
			Version:         "1.0.0",
			DisplayName:     "画廊",
			Description:     "切页零骨架回归测试用外置形态画廊独立页",
			API:             pluginapi.V2_11Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnStartup},
			Capabilities: []pluginapi.CapabilityGrant{
				{Name: pluginapi.CapUIPublish},
			},
			UISlots: []pluginapi.UISlotDecl{{
				Kind:         pluginapi.UISlotPage,
				ID:           "gallery",
				Title:        "画廊",
				Icon:         "images",
				Presentation: pluginapi.PresentationDeclarative,
				Order:        20,
			}},
		},
		RunStream: func(ctx context.Context, r io.Reader, w io.Writer) error {
			srv := pluginsdk.New(pluginapi.Identity{ID: testGalleryPluginID, Version: "1.0.0", API: pluginapi.V2_11Range})
			_ = srv.OnStarted(func(sCtx context.Context, host *pluginsdk.Host) {
				_ = host.PublishDocument(sCtx, 1, uischema.Document{
					SchemaVersion: uischema.SchemaVersion,
					Slot:          uischema.SlotPage,
					ID:            "gallery",
					Title:         "画廊",
					Nodes:         []uischema.Node{{Kind: uischema.NodeText, Text: "外置画廊测试页"}},
				})
			})
			return srv.RunStream(ctx, r, w)
		},
	}); err != nil {
		t.Fatalf("注册测试画廊独立页失败: %v", err)
	}
	if err := pluginRT.RefreshAndSync(context.Background()); err != nil {
		t.Fatalf("刷新插件目录失败: %v", err)
	}
	h.app.extUI.InvalidateCatalogCache()
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
	h.app.SidebarOpen = true
	h.app.Prefs.Theme = "dark"
	h.app.Prefs.ReduceMotion = "off"

	botsPageID := "ext:plume.bots:bots"
	galleryPageID := "ext:" + testGalleryPluginID + ":gallery"
	h.app.Prefs.SetSidebarTopNav([]string{"home", botsPageID, galleryPageID})
	h.notifyAll()
	h.tester.SetDark(true)
	h.tester.Resize(1280, 760)
	h.tester.SetLocale("zh-Hans")
	h.settle()

	m := locales.In("zh-Hans")

	// 1. 首次切入「拍档」（无拍档空态），等待本地 RPC 落定。
	if err := h.tester.Click("拍档"); err != nil {
		t.Fatalf("点击顶部导航「拍档」失败: %v", err)
	}
	h.applyUntil("首次切入拍档并呈现空态", func() bool {
		h.tester.Frame()
		return h.app.MainWindow().ActivePluginRailPage == botsPageID &&
			h.tester.HasText(m.BotsEmptyTitle())
	})
	h.settle()
	dumpRailSwitchShot(t, h, "01_bots_steady")

	// 2. 从「拍档」切到「画廊」：本地快加载不得在任何过渡帧出现骨架屏或重影。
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

	// 3. 离开「拍档」后再切回：首帧即渲染拍档侧栏且绝不重播骨架屏，25 帧过渡全程零骨架并稳定收敛至空态。
	if err := h.tester.Click("拍档"); err != nil {
		t.Fatalf("切回顶部导航「拍档」失败: %v", err)
	}
	h.tester.Frame()
	if hasShellStatusRole(h.tester) {
		t.Fatal("切回已访问过的拍档页首帧绝不得重播骨架屏")
	}
	if !h.tester.HasText(m.BotsNewAgent()) {
		t.Fatalf("切回拍档页首帧应即刻展示拍档侧栏入口，texts=%v", h.tester.Texts())
	}
	dumpRailSwitchShot(t, h, "03_back_to_bots_f00")
	for i := 1; i <= 25; i++ {
		h.tester.Advance(16 * time.Millisecond)
		if hasShellStatusRole(h.tester) {
			t.Fatalf("切回拍档页第 %d 帧绝不得出现骨架屏重播", i)
		}
		if i == 2 || i == 5 || i == 18 {
			dumpRailSwitchShot(t, h, fmt.Sprintf("03_back_to_bots_f%02d", i))
		}
	}
	h.applyUntil("切回拍档页收敛至空态", func() bool {
		h.tester.Frame()
		return h.app.MainWindow().ActivePluginRailPage == botsPageID &&
			h.tester.HasText(m.BotsEmptyTitle())
	})
	h.settle()
	if hasShellStatusRole(h.tester) {
		t.Fatal("切回拍档页收敛后不得残留骨架屏")
	}
	if h.tester.Animating() {
		t.Fatal("切回拍档页收敛后应严格 0fps 停钟")
	}
}
