// plan_mode_test.go 验证内嵌计划模式系统提示词模板的结构化 goal/steps 与 Keep planning 引导契约。
package prompt

import (
	"strings"
	"testing"
)

func TestPlanModePromptTemplate(t *testing.T) {
	base := PlanModePrompt("")
	for _, want := range []string{
		"Plan Mode (Read-Only):",
		"`goal`",
		"`steps`",
		"`detail_markdown`",
		"`files`",
		"`submit_plan`",
		"`Keep planning`",
		"`suggested: true`",
		"`todo_write`",
	} {
		if !strings.Contains(base, want) {
			t.Fatalf("PlanModePrompt 缺少关键引导 %q:\n%s", want, base)
		}
	}
	if strings.Contains(base, "Submitted plans are saved under") {
		t.Fatalf("空 plansDir 时不应附加落盘路径行:\n%s", base)
	}

	withDir := PlanModePrompt(`C:\tmp\scratch\plans`)
	if !strings.Contains(withDir, "Submitted plans are saved under `C:/tmp/scratch/plans`.") {
		t.Fatalf("传入 plansDir 时应规范化为正斜杠并附在末尾:\n%s", withDir)
	}
}
