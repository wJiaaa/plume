// dsl_test.go 验证 nativeui/dsl 纯标准库解析、宽容修补、预算门限与回调式单选答案解析。
package dsl

import (
	"strings"
	"testing"
)

func TestParseAndLenientRepair(t *testing.T) {
	blk, err := Parse(`<Card title="Demo"><Stat label="Total" value={sum(range(1, 4))} /></Card>`)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if len(blk.Roots) != 1 || blk.Roots[0].Type != CompCard || len(blk.Roots[0].Children) != 1 {
		t.Fatalf("unexpected AST: %#v", blk)
	}
	if _, err := Parse(`<Card onclick="alert(1)" />`); err == nil {
		t.Fatal("expected forbidden on* attribute to fail")
	}
	if _, err := Parse(`<Text><script>alert(1)</script></Text>`); err == nil {
		t.Fatal("expected <script> payload to fail")
	}

	// 宽容模式应归位游离题目并修补漏括号坐标（纯数字解码为 JSON 数组，表达式保留为修补后 Expr）。
	lenientSrc := `<Quiz title="Q"></Quiz><Question prompt="P" /><Point at={2 55} /><Point at={x 55} />`
	lblk, _, err := ParseLenient(lenientSrc, false)
	if err != nil {
		t.Fatalf("ParseLenient failed: %v", err)
	}
	if len(lblk.Roots) != 3 || lblk.Roots[0].Type != CompQuiz || len(lblk.Roots[0].Children) != 1 {
		t.Fatalf("expected stray <Question> gathered under <Quiz>, got %#v", lblk.Roots)
	}
	ptNum, ok := lblk.Roots[1].Props["at"].Raw.([]any)
	if !ok || len(ptNum) != 2 || ptNum[0] != 2.0 || ptNum[1] != 55.0 {
		t.Fatalf("expected repaired literal coordinate [2 55], got %#v", lblk.Roots[1].Props["at"])
	}
	if got := lblk.Roots[2].Props["at"].Expr; got != "[x, 55]" {
		t.Fatalf("expected repaired expr coordinate [x, 55], got %q", got)
	}
}

func TestEvalBudgetChoiceResolverAndLimits(t *testing.T) {
	b := NewEvalBudget(MaxEvalSteps)
	b.Choices = map[string][]string{"pick": {"Red", "Blue"}}
	b.ResolveChoice = func(options []string, text string) (int, bool) {
		if text == "B" && len(options) > 1 {
			return 1, true
		}
		return -1, false
	}
	got, err := EvalExprWithBudget(`pick == "B"`, map[string]any{"pick": "Blue"}, b, 0)
	if err != nil || got != true {
		t.Fatalf("expected choice resolver match true, got (%#v, %v)", got, err)
	}

	tight := NewEvalBudget(5)
	if _, err := EvalExprWithBudget("range(1, 20)", nil, tight, 0); err == nil || !strings.Contains(err.Error(), "eval_steps") {
		t.Fatalf("expected eval_steps error, got %v", err)
	}
}
