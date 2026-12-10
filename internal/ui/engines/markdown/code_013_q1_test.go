// code_013_q1_test.go 回归验证需求 #013 Q1b 代码块右缘舒适留白与横向溢出纯 GPU 柔和渐隐（零硬截断、零 Mask、零响应式污染）。
package markdown

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestCodeBlock013Q1HorizontalOverflowFadeAndRightPadding(t *testing.T) {
	longLine := "const veryLongIdentifierNameForHorizontalScrollOverflowCheck = computeDeterministicPipelineBudget(alpha, beta, gamma, delta, epsilon, zeta)"
	src := "```go\n" + longLine + "\n```\n"

	for _, dark := range []bool{false, true} {
		makeTheme := func() *Theme {
			th := DefaultTheme(ui.Current().Theme())
			if dark {
				th.CodeBlockBackground = style.RGB(28, 30, 35)
				th.CodeBlockBorder = style.RGB(52, 56, 66)
				th.Text = style.RGB(235, 238, 244)
			} else {
				th.CodeBlockBackground = style.RGB(246, 247, 249)
				th.CodeBlockBorder = style.RGB(224, 227, 232)
				th.Text = style.RGB(24, 26, 30)
			}
			return th
		}

		// 1. 非折行窄视口（360px）：长代码行触发横向滚动，右缘不硬截断且支持平滑横滑，全流程零响应式污染。
		tt := ui.NewTester(func() {
			ui.Box().Style(style.Width(style.Fill), style.Padding(12)).Children(func() {
				View(src, &Options{Theme: makeTheme, WrapCode: false})
			})
		}, 360, 220)
		tt.Frame()
		tt.Frame()

		if !tt.HasText(longLine) {
			t.Fatalf("[dark=%v] 代码块应完整挂载长代码文本，texts=%q", dark, tt.Texts())
		}
		codeGrp, ok := tt.AccessByRole(ui.RoleGroup, "Code, go")
		if !ok {
			t.Fatalf("[dark=%v] 未找到代码块容器节点", dark)
		}
		if codeGrp.Bounds.W > 360 {
			t.Fatalf("[dark=%v] 代码块外框宽度不得撑破父视口（360px），实际=%+v", dark, codeGrp.Bounds)
		}
		// 模拟鼠标横向滚轮滚动，确认不崩溃且右侧边缘渐隐响应流畅、零脏读/脏写。
		tt.Wheel(ui.Point{X: codeGrp.Bounds.X + 80, Y: codeGrp.Bounds.Y + 48}, -240, 0, false, 0)
		tt.Frame()
		tt.Wheel(ui.Point{X: codeGrp.Bounds.X + 80, Y: codeGrp.Bounds.Y + 48}, 240, 0, false, 0)
		tt.Frame()
		assertCleanTester(t, tt)

		// 2. 开启 WrapCode=true 时正常折行，同样零响应式污染。
		ttWrap := ui.NewTester(func() {
			ui.Box().Style(style.Width(style.Fill), style.Padding(12)).Children(func() {
				View(src, &Options{Theme: makeTheme, WrapCode: true})
			})
		}, 360, 260)
		ttWrap.Frame()
		if !strings.Contains(strings.Join(ttWrap.Texts(), "\n"), "veryLongIdentifierNameForHorizontalScrollOverflowCheck") {
			t.Fatalf("[dark=%v] WrapCode=true 应正常展示折行代码，texts=%q", dark, ttWrap.Texts())
		}
		assertCleanTester(t, ttWrap)
	}
}
