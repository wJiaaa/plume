// Package quiz 实现智能界面测验的统一判分与渲染：题目、选项、答案和解析由模型填写，
// 答案归一、计分、对错标记与重做全部由程序完成。
//
// quiz.go 定义题目模型、答案归一与计分规则。
package quiz

import (
	"math"
	"slices"
	"strconv"
	"strings"
)

// 题目内容问题的稳定诊断码，供生成结束后要求模型更正。
const (
	ProblemPrompt    = "quiz_empty_prompt"
	ProblemOptions   = "quiz_few_options"
	ProblemDuplicate = "quiz_duplicate_options"
	ProblemAnswer    = "quiz_answer_mismatch"
)

const (
	minOptions = 2
	maxOptions = 12
)

// RawQuestion 是模型填写的未归一题目；Answer 可为选项原文、选项字母、布尔值或它们的数组。
type RawQuestion struct {
	Prompt  string
	Options []string
	Answer  []string
	Explain string
	Points  float64
	Multi   bool
}

// Question 是归一后的题目，Answer 为正确选项下标（升序去重）；为空表示没有可用的标准答案，不计分。
type Question struct {
	Prompt  string
	Options []string
	Answer  []int
	Explain string
	Points  float64
	Multi   bool
}

// Scored 报告该题是否具备可判分的标准答案。
func (q Question) Scored() bool { return len(q.Answer) > 0 }

// Quiz 是一份完整测验；Exam 为真时交卷后统一判分，否则作答即判分。
type Quiz struct {
	Title     string
	Exam      bool
	Questions []Question
}

// Progress 是可持久化的作答进度，题号以十进制下标为键。
type Progress struct {
	Picks     map[string][]int `json:"picks,omitempty"`
	Confirmed map[string]bool  `json:"confirmed,omitempty"`
	Submitted bool             `json:"submitted,omitempty"`
}

// Result 是一份测验当前的得分汇总；Points 模式下 Score 与Full 为题目分值之和，否则为百分制。
type Result struct {
	Correct  int
	Answered int
	Count    int
	Score    float64
	Full     float64
	Finished bool
}

// NewQuestion 归一模型填写的题目并返回内容问题诊断码；judge 为判断题缺省选项（对、错）。
func NewQuestion(raw RawQuestion, judge [2]string) (Question, []string) {
	var problems []string
	q := Question{
		Prompt:  fenceCode(strings.TrimSpace(raw.Prompt)),
		Explain: strings.TrimSpace(raw.Explain),
		Points:  raw.Points,
		Multi:   raw.Multi || len(raw.Answer) > 1,
	}
	if q.Prompt == "" {
		problems = append(problems, ProblemPrompt)
	}
	q.Options = stripOptionLetters(raw.Options)
	answers := raw.Answer
	if len(q.Options) == 0 && len(answers) == 1 {
		if yes, ok := parseJudgeAnswer(answers[0]); ok {
			q.Options = []string{judge[0], judge[1]}
			answers = []string{judge[1]}
			if yes {
				answers = []string{judge[0]}
			}
		}
	}
	if len(q.Options) > maxOptions {
		q.Options = q.Options[:maxOptions]
	}
	if len(q.Options) < minOptions {
		problems = append(problems, ProblemOptions)
	}
	if hasDuplicate(q.Options) {
		problems = append(problems, ProblemDuplicate)
	}
	resolved := len(answers) > 0
	for _, a := range answers {
		idx, ok := ResolveAnswer(q.Options, a)
		if !ok {
			resolved = false
			break
		}
		if !slices.Contains(q.Answer, idx) {
			q.Answer = append(q.Answer, idx)
		}
	}
	if !resolved {
		q.Answer = nil
		problems = append(problems, ProblemAnswer)
	}
	slices.Sort(q.Answer)
	return q, problems
}

// TrimOrdinal 去掉题干开头与题号 n 重复的编号（「1. 」「（1）」「第1题：」），界面会自己标题号；小数开头的题干不受影响。
func TrimOrdinal(prompt string, n int) string {
	text, num := strings.TrimSpace(prompt), strconv.Itoa(n)
	for _, lead := range []string{"第" + num + "题", "第 " + num + " 题", "Q" + num, "(" + num + ")", "（" + num + "）", num} {
		rest, ok := strings.CutPrefix(text, lead)
		if !ok {
			continue
		}
		body := strings.TrimLeft(rest, ".．、:：)）")
		closed := lead != num && lead != "Q"+num
		if body == "" || (body == rest && !closed) || (strings.HasPrefix(rest, ".") && body[0] >= '0' && body[0] <= '9') {
			return text
		}
		return strings.TrimSpace(body)
	}
	return text
}

// Letter 返回第 idx 个选项的字母编号。
func Letter(idx int) string { return string(rune('A' + idx)) }

// ResolveAnswer 将答案文本对应到选项下标：依次匹配选项原文、去掉「B. 」前缀后的原文、忽略大小写的唯一原文、去掉引号后的唯一原文和单个选项字母。
func ResolveAnswer(options []string, answer string) (int, bool) {
	trimmed := strings.TrimSpace(answer)
	if trimmed == "" {
		return 0, false
	}
	if idx := slices.Index(options, answer); idx >= 0 {
		return idx, true
	}
	want := normalizeOption(trimmed)
	if idx, ok := uniqueOption(options, func(o string) bool { return normalizeOption(o) == want }); ok {
		return idx, true
	}
	if idx, ok := uniqueOption(options, func(o string) bool { return strings.EqualFold(normalizeOption(o), want) }); ok {
		return idx, true
	}
	// 代码题的选项常带引号，答案却没写：选项 "object"，答案 object。
	bare := func(t string) string { return strings.Trim(normalizeOption(t), "\"'`“”‘’ ") }
	if idx, ok := uniqueOption(options, func(o string) bool { return bare(o) != "" && bare(o) == bare(trimmed) }); ok {
		return idx, true
	}
	if letter, rest, ok := cutOptionLetter(trimmed); ok && rest == "" && letter < len(options) {
		return letter, true
	}
	return 0, false
}

func uniqueOption(options []string, match func(string) bool) (int, bool) {
	found := -1
	for i, o := range options {
		if !match(o) {
			continue
		}
		if found >= 0 {
			return 0, false
		}
		found = i
	}
	return found, found >= 0
}

// cutOptionLetter 识别「B」「(B)」「B. 内容」「选项 B」写法，返回字母下标与去掉前缀后的内容。
func cutOptionLetter(text string) (letter int, rest string, ok bool) {
	t := strings.TrimSpace(text)
	for _, prefix := range []string{"选项", "Option ", "option "} {
		t = strings.TrimSpace(strings.TrimPrefix(t, prefix))
	}
	opened := false
	for _, p := range []string{"(", "（"} {
		if strings.HasPrefix(t, p) {
			t, opened = strings.TrimPrefix(t, p), true
		}
	}
	if t == "" {
		return 0, "", false
	}
	ch := t[0] &^ 0x20
	if ch < 'A' || ch >= 'A'+maxOptions {
		return 0, "", false
	}
	tail := t[1:]
	if tail == "" {
		return int(ch - 'A'), "", !opened
	}
	for _, sep := range []string{")", "）", ".", "．", "、", ":", "："} {
		after, found := strings.CutPrefix(tail, sep)
		if !found {
			continue
		}
		// 「B.length」这类代码不是选项前缀，点号后须为空白或结尾。
		if sep == "." && after != "" && !strings.HasPrefix(after, " ") {
			return 0, "", false
		}
		return int(ch - 'A'), strings.TrimSpace(after), true
	}
	return 0, "", false
}

func normalizeOption(text string) string {
	t := strings.TrimSpace(text)
	if _, rest, ok := cutOptionLetter(t); ok && rest != "" {
		t = rest
	}
	return strings.Trim(t, "`")
}

// stripOptionLetters 仅当全部选项依次带有 A、B、C… 前缀时统一去掉，字母由界面绘制。
func stripOptionLetters(options []string) []string {
	out := make([]string, 0, len(options))
	for _, o := range options {
		if t := strings.TrimSpace(o); t != "" {
			out = append(out, t)
		}
	}
	bare := make([]string, len(out))
	for i, o := range out {
		letter, rest, ok := cutOptionLetter(o)
		if !ok || letter != i || rest == "" {
			return out
		}
		bare[i] = rest
	}
	return bare
}

func parseJudgeAnswer(answer string) (yes, ok bool) {
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "true", "yes", "对", "正确", "是", "√":
		return true, true
	case "false", "no", "错", "错误", "否", "×":
		return false, true
	}
	return false, false
}

func hasDuplicate(options []string) bool {
	seen := make(map[string]bool, len(options))
	for _, o := range options {
		if seen[o] {
			return true
		}
		seen[o] = true
	}
	return false
}

func questionKey(idx int) string { return strconv.Itoa(idx) }

// Picked 返回指定题目已选的有效选项下标。
func (p Progress) Picked(idx int) []int { return p.Picks[questionKey(idx)] }

// Revealed 报告指定题目是否已经判分：考试看是否交卷，练习看是否已作答（多选题须确认）。
func (z Quiz) Revealed(p Progress, idx int) bool {
	if idx < 0 || idx >= len(z.Questions) {
		return false
	}
	if z.Exam {
		return p.Submitted
	}
	if z.Questions[idx].Multi {
		return p.Confirmed[questionKey(idx)]
	}
	return len(p.Picked(idx)) > 0
}

// Correct 报告指定题目的作答是否与标准答案完全一致。
func (z Quiz) Correct(p Progress, idx int) bool {
	if idx < 0 || idx >= len(z.Questions) || !z.Questions[idx].Scored() {
		return false
	}
	picked := slices.Clone(p.Picked(idx))
	slices.Sort(picked)
	return slices.Equal(picked, z.Questions[idx].Answer)
}

// Pick 返回选中指定选项后的新进度；单选替换、多选切换，已判分的题目保持不变。
func (z Quiz) Pick(p Progress, idx, option int) Progress {
	if idx < 0 || idx >= len(z.Questions) || option < 0 || option >= len(z.Questions[idx].Options) || z.Revealed(p, idx) {
		return p
	}
	next := p.clone()
	key := questionKey(idx)
	if !z.Questions[idx].Multi {
		next.Picks[key] = []int{option}
		return next
	}
	picked := next.Picks[key]
	if at := slices.Index(picked, option); at >= 0 {
		picked = slices.Delete(picked, at, at+1)
	} else {
		picked = append(picked, option)
	}
	slices.Sort(picked)
	if len(picked) == 0 {
		delete(next.Picks, key)
		return next
	}
	next.Picks[key] = picked
	return next
}

// Confirm 返回确认指定多选题后的新进度；尚未选择时保持不变。
func (z Quiz) Confirm(p Progress, idx int) Progress {
	if len(p.Picked(idx)) == 0 {
		return p
	}
	next := p.clone()
	next.Confirmed[questionKey(idx)] = true
	return next
}

func (p Progress) clone() Progress {
	next := Progress{Picks: make(map[string][]int, len(p.Picks)+1), Confirmed: make(map[string]bool, len(p.Confirmed)+1), Submitted: p.Submitted}
	for k, v := range p.Picks {
		next.Picks[k] = slices.Clone(v)
	}
	for k, v := range p.Confirmed {
		next.Confirmed[k] = v
	}
	return next
}

// Grade 汇总当前得分；没有标准答案的题目不计入题数和总分。
func (z Quiz) Grade(p Progress) Result {
	var res Result
	pointed := false
	for _, q := range z.Questions {
		pointed = pointed || q.Points > 0
	}
	open := 0
	for i, q := range z.Questions {
		revealed := z.Revealed(p, i)
		if len(p.Picked(i)) > 0 {
			res.Answered++
		}
		if !revealed {
			open++
		}
		if !q.Scored() {
			continue
		}
		worth := 1.0
		if pointed {
			worth = max(0, q.Points)
		}
		res.Count++
		res.Full += worth
		if revealed && z.Correct(p, i) {
			res.Correct++
			res.Score += worth
		}
	}
	res.Finished = len(z.Questions) > 0 && open == 0
	if !pointed && res.Full > 0 {
		res.Score = math.Round(res.Score / res.Full * 100)
		res.Full = 100
	}
	return res
}
