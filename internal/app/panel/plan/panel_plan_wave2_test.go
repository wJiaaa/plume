package plan

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
)

func TestPlanPanelExternalAppDropdownAndCentered896Layout(t *testing.T) {
	tmp := t.TempDir()
	planPath := filepath.Join(tmp, "plan.md")
	if err := os.WriteFile(planPath, []byte("# 实施计划\n\n第一段说明正文。\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	a := &state.App{}
	tab := &state.PanelTab{
		Id:   1,
		Kind: state.PanelPlan,
		Plan: &statewf.PlanPanelState{
			SessionID: "s1",
			Title:     "实施计划",
			FilePath:  planPath,
			Markdown:  "# 实施计划\n\n第一段说明正文。\n",
		},
	}
	v := &view{App: a, host: &Host{}}
	p := kit.PlumePalette(false, ui.Hex("#3b82f6"), 0)

	tt := ui.NewTester(func(c *ui.Context) {
		v.buildPlanPane(c, tab, p)
	}, 1400, 720)
	tt.Frame()
	tt.Frame()

	// 验证文档正文在宽屏（1400px）下受 896px 上限限制并水平居中。
	rect, ok := tt.Find("第一段说明正文。")
	if !ok {
		t.Fatalf("未找到计划文档正文，画面=%q", tt.Texts())
	}
	if rect.W > 896.5 {
		t.Fatalf("计划面板文档正文宽度应 ≤ 896px，got=%.1f", rect.W)
	}
	if rect.X < 200 {
		t.Fatalf("1400px 宽屏下 896px 居中正文左偏移应明显居中（≥200），got X=%.1f W=%.1f", rect.X, rect.W)
	}

	// 验证顶栏外部应用切换下拉箭头及弹层菜单。
	if !tt.HasText("切换外部应用") {
		t.Fatalf("计划面板顶栏应包含「切换外部应用」下拉按钮，画面=%q", tt.Texts())
	}
	if err := tt.Click("切换外部应用"); err != nil {
		t.Fatalf("点击「切换外部应用」下拉按钮失败: %v", err)
	}
	tt.Frame()
	m := locales.In("")
	if !tt.HasText(m.PreviewOpenDefault()) {
		t.Fatalf("展开外部应用菜单后应展示系统默认打开项，画面=%q", tt.Texts())
	}
}
