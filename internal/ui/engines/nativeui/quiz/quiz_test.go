// quiz_test.go 验证答案归一、单选/多选/考试判分、分值汇总与内容诊断。
package quiz

import (
	"slices"
	"strconv"
	"testing"
)

var judgeLabels = [2]string{"对", "错"}

func mustQuestion(t *testing.T, raw RawQuestion) Question {
	t.Helper()
	q, problems := NewQuestion(raw, judgeLabels)
	if len(problems) > 0 {
		t.Fatalf("题目应无内容问题，实际 %v", problems)
	}
	return q
}

func TestResolveAnswerAcceptsTextAndLetters(t *testing.T) {
	options := []string{"null", "object", "undefined", "Object"}
	cases := []struct {
		answer string
		want   int
		ok     bool
	}{
		{"object", 1, true},
		{"Object", 3, true},
		{"B", 1, true},
		{"b", 1, true},
		{"(C)", 2, true},
		{"D.", 3, true},
		{"选项 A", 0, true},
		{"B. object", 1, true},
		{"`undefined`", 2, true},
		{"UNDEFINED", 2, true},
		{"OBJECT", 0, false},
		{"E", 0, false},
		{"number", 0, false},
		{"", 0, false},
	}
	for _, tc := range cases {
		got, ok := ResolveAnswer(options, tc.answer)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Errorf("ResolveAnswer(%q) = %d,%v，期望 %d,%v", tc.answer, got, ok, tc.want, tc.ok)
		}
	}
	if idx, ok := ResolveAnswer([]string{"B", "A"}, "B"); !ok || idx != 0 {
		t.Fatalf("选项原文优先于字母，实际 %d,%v", idx, ok)
	}
	if idx, ok := ResolveAnswer([]string{"2", "1"}, "1"); !ok || idx != 1 {
		t.Fatalf("数字答案只按原文匹配，实际 %d,%v", idx, ok)
	}
}

func TestLetterAnswersReachFullScore(t *testing.T) {
	raws := []RawQuestion{
		{Prompt: "typeof null 的结果是？", Options: []string{"null", "object", "undefined"}, Answer: []string{"B"}},
		{Prompt: "0.1 + 0.2 === 0.3 的结果是？", Options: []string{"true", "false"}, Answer: []string{"B"}},
		{Prompt: "以下写法会得到几？", Options: []string{"A. 11", "B. 22", "C. 33"}, Answer: []string{"B"}},
		{Prompt: "let 有块级作用域。", Answer: []string{"true"}},
	}
	z := Quiz{}
	for _, raw := range raws {
		z.Questions = append(z.Questions, mustQuestion(t, raw))
	}
	p := Progress{}
	for i, option := range []int{1, 1, 1, 0} {
		p = z.Pick(p, i, option)
	}
	res := z.Grade(p)
	if res.Correct != 4 || res.Count != 4 || res.Score != 100 || res.Full != 100 || !res.Finished {
		t.Fatalf("全部答对应为满分，实际 %+v", res)
	}
	if z.Questions[2].Options[0] != "11" {
		t.Fatalf("选项前缀应由界面绘制，实际 %q", z.Questions[2].Options[0])
	}
}

func TestMultiChoiceNeedsConfirmAndExactMatch(t *testing.T) {
	z := Quiz{Questions: []Question{mustQuestion(t, RawQuestion{
		Prompt: "哪些是基本类型？", Options: []string{"string", "Array", "number"}, Answer: []string{"A", "C"},
	})}}
	p := z.Pick(z.Pick(Progress{}, 0, 2), 0, 0)
	if z.Revealed(p, 0) || z.Grade(p).Correct != 0 {
		t.Fatal("多选题确认前不应判分")
	}
	p = z.Confirm(p, 0)
	if !z.Revealed(p, 0) || !z.Correct(p, 0) {
		t.Fatal("多选题顺序不同也应判对")
	}
	if again := z.Pick(p, 0, 1); !slices.Equal(again.Picked(0), []int{0, 2}) {
		t.Fatalf("判分后不得再改选项，实际 %v", again.Picked(0))
	}
	partial := z.Confirm(z.Pick(Progress{}, 0, 0), 0)
	if z.Correct(partial, 0) {
		t.Fatal("漏选不应判对")
	}
}

func TestExamGradesOnlyAfterSubmit(t *testing.T) {
	z := Quiz{Exam: true}
	for i := range 4 {
		z.Questions = append(z.Questions, mustQuestion(t, RawQuestion{
			Prompt: strconv.Itoa(i), Options: []string{"甲", "乙"}, Answer: []string{"乙"}, Points: float64(5 * (i + 1)),
		}))
	}
	p := z.Pick(Progress{}, 3, 1)
	p = z.Pick(p, 0, 0)
	if res := z.Grade(p); res.Correct != 0 || res.Answered != 2 || res.Finished {
		t.Fatalf("交卷前不应露出得分，实际 %+v", res)
	}
	p = z.Pick(p, 0, 1)
	p.Submitted = true
	res := z.Grade(p)
	if res.Correct != 2 || res.Score != 25 || res.Full != 50 || !res.Finished {
		t.Fatalf("交卷后按分值汇总，实际 %+v", res)
	}
}

func TestQuestionProblemsAreReported(t *testing.T) {
	cases := []struct {
		name string
		raw  RawQuestion
		want string
	}{
		{"缺题干", RawQuestion{Options: []string{"甲", "乙"}, Answer: []string{"A"}}, ProblemPrompt},
		{"选项不足", RawQuestion{Prompt: "题", Options: []string{"甲"}, Answer: []string{"A"}}, ProblemOptions},
		{"选项重复", RawQuestion{Prompt: "题", Options: []string{"甲", "甲"}, Answer: []string{"A"}}, ProblemDuplicate},
		{"答案不在选项里", RawQuestion{Prompt: "题", Options: []string{"甲", "乙"}, Answer: []string{"丙"}}, ProblemAnswer},
		{"没有答案", RawQuestion{Prompt: "题", Options: []string{"甲", "乙"}}, ProblemAnswer},
	}
	for _, tc := range cases {
		q, problems := NewQuestion(tc.raw, judgeLabels)
		if !slices.Contains(problems, tc.want) {
			t.Errorf("%s：应报告 %s，实际 %v", tc.name, tc.want, problems)
		}
		if tc.want == ProblemAnswer && q.Scored() {
			t.Errorf("%s：没有标准答案的题目不得计分", tc.name)
		}
	}
	z := Quiz{Questions: []Question{{Prompt: "题", Options: []string{"甲", "乙"}}}}
	if res := z.Grade(z.Pick(Progress{}, 0, 0)); res.Count != 0 || res.Full != 0 {
		t.Fatalf("没有标准答案的题目不计入总分，实际 %+v", res)
	}
}

func TestResolveAnswerIgnoresQuotesWhenUnique(t *testing.T) {
	options := []string{`"null"`, `"object"`, `"undefined"`, "ReferenceError"}
	if idx, ok := ResolveAnswer(options, "object"); !ok || idx != 1 {
		t.Errorf("选项带引号、答案没带时应对得上，实际 %d,%v", idx, ok)
	}
	if _, ok := ResolveAnswer([]string{`"1"`, "'1'", "2"}, "1"); ok {
		t.Error("去掉引号后有两个相同选项时不能猜")
	}
}

func TestPromptCodeKeepsItsLayout(t *testing.T) {
	cases := []struct{ name, prompt, want string }{
		{"只有一段", "typeof null 的结果是什么？", "typeof null 的结果是什么？"},
		{"单行代码", "输出什么？\n\nconsole.log(typeof null)", "输出什么？\n\n```\nconsole.log(typeof null)\n```"},
		{"带缩进的循环", "会打印什么？\n\nfor (var i = 0; i < 3; i++) {\n  setTimeout(() => console.log(i), 100)\n}\n\n怎么修复？",
			"会打印什么？\n\n```\nfor (var i = 0; i < 3; i++) {\n  setTimeout(() => console.log(i), 100)\n}\n```\n\n怎么修复？"},
		{"紧跟在说明后面", "结果是？\nlet a = 1\nvar b = a", "结果是？\n\n```\nlet a = 1\nvar b = a\n```"},
		{"代码中间空一行", "输出？\n\nlet a = [1];\n\nconsole.log(a);", "输出？\n\n```\nlet a = [1];\n\nconsole.log(a);\n```"},
		{"数学式不是代码", "已知\n\ny = 2x + 1\n\n求 y 的截距", "已知\n\ny = 2x + 1\n\n求 y 的截距"},
		{"英文题面", "Read the text.\n\nHe went home (at 5 pm).\n\nWhere did he go?", "Read the text.\n\nHe went home (at 5 pm).\n\nWhere did he go?"},
		{"已经标好", "看代码\n\n```js\nf();\n```", "看代码\n\n```js\nf();\n```"},
	}
	for _, tc := range cases {
		if got := fenceCode(tc.prompt); got != tc.want {
			t.Errorf("%s：得到 %q，期望 %q", tc.name, got, tc.want)
		}
	}
}
