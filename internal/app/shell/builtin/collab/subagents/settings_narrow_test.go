// settings_narrow_test.go 回归验证子智能体设置页在窄容器下编辑区与右侧模型/思考控件零重叠、无溢出。
package subagents

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func rectsOverlap(a, b ui.Rect) bool {
	return a.X < b.X+b.W-1 && a.X+a.W > b.X+1 && a.Y < b.Y+b.H-1 && a.Y+a.H > b.Y+1
}

func TestSettingsAgentRowsNoOverlapOnNarrowWidth(t *testing.T) {
	for _, width := range []int{400, 520, 640} {
		h := newUITestHarness(t)
		tester := ui.NewTester(func() {
			pal := theme.Compute(true, theme.AccentBlue, 0.6)
			pal.Reduced = true
			m := locales.In(ui.Current().Locale())
			ui.ScrollView().Key("narrow-subagents-scroll").Style(
				s.Width(s.Fill), s.Height(s.Fill), s.Background(pal.Shell),
			).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(16)).Children(func() {
					h.plugin.BuildSettingsBody(pal, m)
				})
			})
		}, float32(width), 720)
		tester.SetLocale("zh-Hans")
		tester.Frame()
		tester.Frame()

		maxRight := float32(width) - 15
		searchIn, okS := tester.AccessByRole(ui.RoleTextField, "搜索智能体...")
		if !okS || searchIn.Bounds.W < 100 || searchIn.Bounds.X+searchIn.Bounds.W > maxRight {
			t.Fatalf("width=%d 工具栏搜索框异常：ok=%v bounds=%#v maxRight=%.1f", width, okS, searchIn.Bounds, maxRight)
		}

		editBtn, okE := tester.AccessByRole(ui.RoleButton, "编辑 general")
		modelBtn, okM := tester.AccessByRole(ui.RoleButton, "general 跟随主会话 · Claude Sonnet")
		thinkBtn, okT := tester.AccessByRole(ui.RoleButton, "general 默认 · 中")
		swCtrl, okSw := tester.AccessByRole(ui.RoleSwitch, "启用 general")
		copyBtn, okC := tester.AccessByRole(ui.RoleButton, "将 general 复制为新智能体")
		if !okE || !okM || !okT || !okSw || !okC {
			t.Fatalf("width=%d 缺少智能体行控件：okE=%v okM=%v okT=%v okSw=%v okC=%v", width, okE, okM, okT, okSw, okC)
		}
		if editBtn.Bounds.W < 180 {
			t.Fatalf("width=%d 智能体左侧编辑区被挤压过窄：%#v", width, editBtn.Bounds)
		}
		for name, r := range map[string]ui.Rect{
			"model": modelBtn.Bounds, "think": thinkBtn.Bounds, "switch": swCtrl.Bounds, "copy": copyBtn.Bounds,
		} {
			if rectsOverlap(editBtn.Bounds, r) {
				t.Fatalf("width=%d 智能体编辑区与 %s 重叠：edit=%#v ctrl=%#v", width, name, editBtn.Bounds, r)
			}
			if r.X+r.W > maxRight {
				t.Fatalf("width=%d 智能体行控件 %s 溢出容器右边界：ctrl=%#v maxRight=%.1f", width, name, r, maxRight)
			}
		}
		assertCleanReactive(t, tester)
	}

	t.Run("en_long_project_400", func(t *testing.T) {
		h := newUITestHarness(t)
		h.app.Projects = []project.Project{
			{ID: "p1", Name: "Very Long Multi-Word Enterprise Workspace Name", Path: h.wsDir},
		}
		h.plugin.settings.projectPath = h.wsDir
		tester := ui.NewTester(func() {
			pal := theme.Compute(true, theme.AccentBlue, 0.6)
			pal.Reduced = true
			m := locales.In(ui.Current().Locale())
			ui.ScrollView().Key("narrow-subagents-en-scroll").Style(
				s.Width(s.Fill), s.Height(s.Fill), s.Background(pal.Shell),
			).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(16)).Children(func() {
					h.plugin.BuildSettingsBody(pal, m)
				})
			})
		}, 400, 720)
		tester.SetLocale("en")
		tester.Frame()
		tester.Frame()

		maxRight := float32(400) - 15
		editBtn, okE := tester.AccessByRole(ui.RoleButton, "Edit general")
		copyBtn, okC := tester.AccessByRole(ui.RoleButton, "Duplicate general as a new subagent")
		if !okE || !okC {
			t.Fatalf("en 400px missing controls: okE=%v okC=%v", okE, okC)
		}
		if rectsOverlap(editBtn.Bounds, copyBtn.Bounds) || copyBtn.Bounds.X+copyBtn.Bounds.W > maxRight {
			t.Fatalf("en 400px row overlap or overflow: edit=%#v copy=%#v maxRight=%.1f", editBtn.Bounds, copyBtn.Bounds, maxRight)
		}
		assertCleanReactive(t, tester)
	})
}
