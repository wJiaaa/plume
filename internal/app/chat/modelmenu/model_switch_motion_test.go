// model_switch_motion_test.go 真渲染验证模型切换具备宽度弹簧微动效与先退后进零重影翻落，且下拉菜单关闭零残影。
package modelmenu

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/ui/tokens/theme"
)

func saveModelSwitchPNG(t *testing.T, name string, tt *ui.Tester) {
	t.Helper()
	dir := strings.TrimSpace(os.Getenv("PLUME_MODEL_SWITCH_VISUAL_DIR"))
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

func TestModelSwitchTriggerHasNoOverlapGhostAndMenuClosesCleanly(t *testing.T) {
	a := &state.App{
		Models: []state.ComposerModel{
			{Id: "qwen/qwen4", ProviderID: "qwen", Provider: "Qwen", ModelID: "qwen4", Name: "qwen4", ContextTokens: 128_000},
			{Id: "openai/gpt-6-astra", ProviderID: "openai", Provider: "OpenAI", ModelID: "gpt-6-astra", Name: "gpt-6-astra", ContextTokens: 400_000},
			{Id: "openai/gpt-5.6-sol", ProviderID: "openai", Provider: "OpenAI", ModelID: "gpt-5.6-sol", Name: "gpt-5.6-sol", ContextTokens: 256_000},
		},
		CurrentID: "s-model-switch",
		ModelIdx:  0,
	}
	a.Prefs.ReduceMotion = "off"
	a.EnsurePanes()
	a.Composer.Panes.Primary.SessionID = "s-model-switch"

	tester := ui.NewTester(func() {
		p := theme.Compute(false, s.Hex("#339cff"), 0.5)
		p.Reduced = a.ReduceMotion()
		theme.ApplyContextWithFont(p, "")
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(24), s.Justify(s.End)).Children(func() {
			// 模拟输入框卡片（含上方占位文字 + 模型触发器 + 右侧思考档位哨兵），验证宽度弹簧平滑推动与零重影接力翻落。
			ui.Column().Key("mock-composer").Style(
				s.Width(s.Fill), s.Padding(14, 18, 10, 18), s.Gap(14),
				s.Radius(p.RDialog), s.Background(p.Float), s.BorderWidth(1), s.BorderColor(p.Line),
			).Children(func() {
				ui.Text("输入消息，/ 命令，$ 技能，@ 引用").Style(s.FontSize(14), s.TextColor(p.InkFaint))
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
					BuildModelTriggerFor(a, nil, p, false, a.Composer.Panes.Primary)
					ui.Text("高").Style(s.FontSize(13), s.TextColor(p.InkMuted), s.SingleLine(true), s.NoShrink(true))
				})
			})
		})
		BuildModelMenu(a, nil, p)
	}, 520, 340)

	tester.Frame()
	tester.Advance(300 * time.Millisecond)
	saveModelSwitchPNG(t, "01_initial_qwen4", tester)

	placeholderRect, okPH := tester.Find("输入消息，/ 命令，$ 技能，@ 引用")
	if !okPH {
		t.Fatalf("未找到输入框占位文案，texts=%q", tester.Texts())
	}
	tail0, okTail := tester.Find("高")
	if !okTail {
		t.Fatalf("未找到右侧跟随控件哨兵，texts=%q", tester.Texts())
	}
	cropPlaceholder := func() []byte {
		img := tester.Image()
		x0 := max(0, int(placeholderRect.X)-4)
		y0 := max(0, int(placeholderRect.Y)-4)
		x1 := min(img.Bounds().Max.X, int(placeholderRect.X+placeholderRect.W)+4)
		y1 := min(img.Bounds().Max.Y, int(placeholderRect.Y+placeholderRect.H)+4)
		var out []byte
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				off := img.PixOffset(x, y)
				out = append(out, img.Pix[off:off+4]...)
			}
		}
		return out
	}
	cleanPlaceholderPix := cropPlaceholder()

	// 1. 打开模型菜单。
	if err := tester.Click("qwen4"); err != nil {
		t.Fatalf("点击 qwen4 打开模型菜单失败：%v", err)
	}
	tester.Advance(240 * time.Millisecond)
	if !a.Overlays.ModelMenuOpen || !tester.HasText("gpt-6-astra") {
		t.Fatalf("模型菜单应打开并展示 gpt-6-astra，open=%v texts=%q", a.Overlays.ModelMenuOpen, tester.Texts())
	}
	saveModelSwitchPNG(t, "02_menu_open", tester)

	// 2. 点击切换为 gpt-6-astra：
	// - 当帧菜单瞬间收起，输入框占位区绝无半透明残影；
	// - 0~75ms 仅旧项向下轻快淡出，新项因 AfterExits 保持隐藏，杜绝新旧叠绘拖影；
	// - 75~245ms 旧项彻底清零后新项优雅落入，且按钮宽度按临界阻尼弹簧平滑推开右侧「高」。
	if err := tester.Click("gpt-6-astra"); err != nil {
		t.Fatalf("点击选择 gpt-6-astra 失败：%v", err)
	}
	tester.Frame()
	saveModelSwitchPNG(t, "03_switch_0ms_exit_start", tester)
	if a.Overlays.ModelMenuOpen {
		t.Fatal("选中模型后菜单应关闭")
	}
	if !bytes.Equal(cleanPlaceholderPix, cropPlaceholder()) {
		t.Fatal("选中模型关闭菜单当帧，输入框占位文字区不应出现菜单半透明退场残影")
	}

	// +35ms（< 75ms 退旧期）：右侧哨兵正随弹簧平滑右移（尚未跳到终点）。
	tester.Advance(35 * time.Millisecond)
	saveModelSwitchPNG(t, "04_switch_35ms_exiting_old", tester)
	tail35, _ := tester.Find("高")
	if !bytes.Equal(cleanPlaceholderPix, cropPlaceholder()) {
		t.Fatal("切换 +35ms 时输入框占位区不应残留菜单淡出叠影")
	}

	// +115ms（> 75ms 退旧完毕、处于接力入场中段）：旧项彻底卸载，仅新项柔和滑入，宽度继续平滑推进。
	tester.Advance(80 * time.Millisecond)
	saveModelSwitchPNG(t, "05_switch_115ms_entering_new", tester)
	tail115, _ := tester.Find("高")
	if tester.HasText("qwen4") {
		t.Fatalf("切换 +115ms（旧项 75ms 退场结束后）不得再残留 qwen4，texts=%q", tester.Texts())
	}
	if !tester.HasText("gpt-6-astra") {
		t.Fatalf("切换 +115ms 应已接力进入 gpt-6-astra，texts=%q", tester.Texts())
	}

	// +280ms（完全落定）：宽度弹簧平滑抵达终点。
	tester.Advance(165 * time.Millisecond)
	saveModelSwitchPNG(t, "06_switch_280ms_settled", tester)
	tailEnd, _ := tester.Find("高")

	if !(tail0.X < tail35.X && tail35.X < tail115.X && tail115.X <= tailEnd.X) || tailEnd.X-tail0.X < 24 {
		t.Fatalf("模型切换按钮宽度应按无过冲弹簧平滑推开右侧控件：t0=%.1f t35=%.1f t115=%.1f end=%.1f",
			tail0.X, tail35.X, tail115.X, tailEnd.X)
	}

	// 3. 验证 ReduceMotion 下瞬时切换无等待。
	a.Prefs.ReduceMotion = "on"
	if err := tester.Click("gpt-6-astra"); err != nil {
		t.Fatalf("ReduceMotion 下打开菜单失败：%v", err)
	}
	tester.Frame()
	if err := tester.Click("gpt-5.6-sol"); err != nil {
		t.Fatalf("ReduceMotion 下选择 gpt-5.6-sol 失败：%v", err)
	}
	tester.Frame()
	if tester.HasText("gpt-6-astra") || !tester.HasText("gpt-5.6-sol") {
		t.Fatalf("ReduceMotion 下应单帧瞬切至 gpt-5.6-sol，texts=%q", tester.Texts())
	}

	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if ow := tester.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned writes: %v", ow)
	}
	if se := tester.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
}
