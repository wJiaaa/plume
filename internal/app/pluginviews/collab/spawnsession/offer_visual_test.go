// offer_visual_test.go 真渲染验证 OfferCard 480px 左对齐限宽、配置行（28px）与决策行（30px）控件等高对齐、
// 深浅色切换及「就在这里做 ▾」分体菜单展开渲染表现。
package spawnsession

import (
	"encoding/json"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

func saveOfferTestPNG(t *testing.T, dir, name string, img image.Image) {
	t.Helper()
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("创建快照目录失败: %v", err)
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatalf("创建快照文件失败: %v", err)
	}
	defer func() {
		if cerr := f.Close(); cerr != nil {
			t.Fatalf("关闭快照文件失败: %v", cerr)
		}
	}()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("编码快照失败: %v", err)
	}
}

func TestOfferCardVisualAndControlHeightParity(t *testing.T) {
	resetOfferCoordinator()
	t.Cleanup(resetOfferCoordinator)

	palSig := ui.NewSignal(testPalette(true, true))
	initCtx, _ := json.Marshal(offerCardPayload{
		OfferID:           "offer-visual-1",
		SessionID:         "sess-visual",
		Title:             "审查工作区未提交的审批与提问机制改动",
		ThinkingEffort:    "high",
		UseWorktree:       false,
		WorktreeSupported: boolPtr(true),
		Pending:           boolPtr(true),
	})

	deps := Deps{
		ResolveThinking: func(_, _ string) ModelThinkingInfo {
			return ModelThinkingInfo{
				SupportsThinking: true,
				DefaultEffort:    "high",
				Options: []ThinkingOption{
					{ID: "off", Label: "关闭"},
					{ID: "low", Label: "低"},
					{ID: "medium", Label: "中"},
					{ID: "high", Label: "高"},
				},
			}
		},
	}

	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		c := ui.Current()
		exp := c.Now().Add(29*time.Minute + 36*time.Second)
		ui.Column().Key("offer-visual-root").Style(
			s.Width(s.Fill), s.Height(s.Fill), s.Padding(24),
			s.Background(theme.ColorOf(palSig, func(cur theme.Palette) s.Color { return cur.Shell })),
		).Children(func() {
			BuildOffer(pluginsurface.View{
				PluginID:          "plume.spawn-session",
				SlotID:            "offer-request",
				SurfaceID:         "offer-visual-1",
				SessionID:         "sess-visual",
				PaneID:            "primary",
				ExpiresAt:         exp,
				HostManagedMotion: true,
				InitialContext:    initCtx,
			}, deps)
		})
	}, 760, 320)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()

	cardAcc, ok := tt.AccessByRole(ui.RoleDialog, "要另开一个会话吗？")
	if !ok {
		t.Fatalf("应渲染询问卡对话框，texts=%q", tt.Texts())
	}
	if cardAcc.Bounds.W < 360 || cardAcc.Bounds.W > offerCardMaxWidth+2 {
		t.Fatalf("询问卡宽度应落在 [360, %.0f]，实际 W=%.1f", offerCardMaxWidth, cardAcc.Bounds.W)
	}

	modelBtn, ok := tt.AccessByRole(ui.RoleButton, "默认模型")
	if !ok {
		t.Fatalf("应渲染模型配置触发器，texts=%q", tt.Texts())
	}
	wtBtn, ok := tt.AccessByRole(ui.RoleButton, textWorktreeLabel())
	if !ok {
		t.Fatalf("应渲染带文字工作树开关，texts=%q", tt.Texts())
	}
	if math.Abs(float64(modelBtn.Bounds.H-wtBtn.Bounds.H)) > 1 {
		t.Fatalf("配置行控件应严格等高：modelH=%.1f worktreeH=%.1f", modelBtn.Bounds.H, wtBtn.Bounds.H)
	}

	stayBtn, ok := tt.AccessByRole(ui.RoleButton, "就在这里做")
	if !ok {
		t.Fatalf("应渲染「就在这里做」按钮，texts=%q", tt.Texts())
	}
	moreBtn, ok := tt.AccessByRole(ui.RoleButton, "更多选项")
	if !ok {
		t.Fatalf("应渲染分体下拉按钮「更多选项」，texts=%q", tt.Texts())
	}
	openBtn, ok := tt.AccessByRole(ui.RoleButton, "开新会话")
	if !ok {
		t.Fatalf("应渲染「开新会话」主按钮，texts=%q", tt.Texts())
	}
	if math.Abs(float64(stayBtn.Bounds.H-openBtn.Bounds.H)) > 1 || math.Abs(float64(moreBtn.Bounds.H-openBtn.Bounds.H)) > 1 {
		t.Fatalf("决策栏控件应严格等高：stayH=%.1f moreH=%.1f openH=%.1f", stayBtn.Bounds.H, moreBtn.Bounds.H, openBtn.Bounds.H)
	}
	// 配置行应位于决策栏上方，二者清晰分层。
	if wtBtn.Bounds.Y+wtBtn.Bounds.H > openBtn.Bounds.Y+1 {
		t.Fatalf("配置行应位于决策栏上方：wtBottom=%.1f openTop=%.1f", wtBtn.Bounds.Y+wtBtn.Bounds.H, openBtn.Bounds.Y)
	}

	snapDir := os.Getenv("PLUME_OFFER_SNAPSHOT_DIR")
	saveOfferTestPNG(t, snapDir, "01_dark_default", tt.Image())

	// 打开工作树开关 + 展开分体「更多选项」菜单验证深色交互态。
	if err := tt.Click(textWorktreeLabel()); err != nil {
		t.Fatalf("点击工作树开关失败: %v", err)
	}
	if err := tt.Click("更多选项"); err != nil {
		t.Fatalf("点击更多选项失败: %v", err)
	}
	tt.Frame()
	if !tt.HasText("以后不再问") {
		t.Fatalf("展开分体菜单后应显示「以后不再问」，texts=%q", tt.Texts())
	}
	saveOfferTestPNG(t, snapDir, "02_dark_wt_on_menu_open", tt.Image())

	// 切换浅色模式验证对比度与层级。
	palSig.Set(testPalette(false, true))
	tt.Frame()
	saveOfferTestPNG(t, snapDir, "03_light_wt_on_menu_open", tt.Image())

	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	saveOfferTestPNG(t, snapDir, "04_light_wt_on", tt.Image())

	assertCleanReactive(t, tt)
}
