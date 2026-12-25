// ask_user_reply.go 实现 ask_user 答复的后端强类型二次校验、差异化语气强化提示词构造与 5 分钟超时自动推进辅助。
package workflow

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

const (
	// 当用户提供自定义文字、自由文本答案、补充说明或在聊天框直回时，前置强约束指令防模型忽视并机械沿用原假设。
	askFreeformEscalationPrefix = "IMPORTANT: The user provided custom instructions or free-text feedback below. Read their exact words carefully before proceeding, treat their input as authoritative over your prior assumptions or plan, and reconsider or adjust your approach accordingly.\n\n"
	askRepliedInChatPrefix      = "IMPORTANT: Instead of clicking a card option, the user replied directly in chat below. Read their message verbatim, treat it as authoritative over your prior assumptions or plan, and adjust your next steps accordingly:\n\n"
)

// BuildAskAutoProceedResult 构造完全访问（bypass）或子会话 5 分钟无人作答时的自动推进结果。
// 优先采用每题的 DefaultOptionIndex / Recommended 选项，无推荐项时引导模型选择安全默认方案并在需真人外部动作时停下说明。
func BuildAskAutoProceedResult(in AskUserInput) (summary, resultText, status string) {
	qs := in.Questions
	if len(qs) == 1 {
		if def, ok := ResolveAskQuestionDefaultOption(qs[0]); ok {
			return "超时未作答（按推荐：" + def.Label + "）",
				fmt.Sprintf("The user did not answer within 5 minutes (expired). Proceed with the recommended default option: %q. If this option requires a manual user action you cannot perform yourself (such as logging into a website), do not assume it was completed—pick a safe fallback you can execute or pause and explain what is needed.", def.Label),
				"unanswered"
		}
		return "没人回答", "The user did not answer within 5 minutes (expired). Proceed with a sensible, safe default or pause and explain what is needed.", "unanswered"
	}

	var b strings.Builder
	b.WriteString("The user did not answer within 5 minutes (expired). Proceed with recommended defaults where specified (do not assume any manual external user action was completed—pick a safe fallback you can execute or pause and explain what is needed):\n")
	hasAnyDefault := false
	for i, q := range qs {
		if def, ok := ResolveAskQuestionDefaultOption(q); ok {
			hasAnyDefault = true
			fmt.Fprintf(&b, "%d. %s\n   Recommended default: %q\n", i+1, q.Question, def.Label)
		} else {
			fmt.Fprintf(&b, "%d. %s\n   No default specified; proceed with a sensible, safe default or pause and explain what is needed.\n", i+1, q.Question)
		}
	}
	if hasAnyDefault {
		return "超时未作答（按推荐继续）", strings.TrimSpace(b.String()), "unanswered"
	}
	return "没人回答", strings.TrimSpace(b.String()), "unanswered"
}

// CheckAskReply 对前端卡片或对话直回传回的 AskUserReply 执行后端强类型校验，返回摘要、回传给模型的正文、工具状态与错误。
// - dismissed 返回 status="denied"；expired 返回 status="unanswered"（优先按推荐项继续）；
// - 若包含 CustomText、Kind==text、Notes 或 replied_in_chat，自动前置差异化强约束提示防止模型机械沿用原假设。
func CheckAskReply(in AskUserInput, reply AskUserReply) (summary, resultText, status string, err error) {
	if len(in.Questions) == 0 {
		return "", "", "", fmt.Errorf("ask_user: questions is required")
	}
	switch reply.Outcome {
	case AskOutcomeExpired:
		sum, txt, st := BuildAskAutoProceedResult(in)
		return sum, txt, st, nil

	case AskOutcomeDismissed:
		if len(in.Questions) == 1 {
			return "已取消", "The user dismissed the question without answering.", "denied", nil
		}
		return "已取消", "The user dismissed the questions without answering.", "denied", nil

	case AskOutcomeRepliedInChat:
		msg := strings.TrimSpace(reply.ChatMessage)
		if msg == "" {
			return "", "", "", fmt.Errorf("ask_user reply rejected: replied_in_chat requires non-empty chatMessage")
		}
		return "已在对话中回复", askRepliedInChatPrefix + msg, "", nil

	case AskOutcomeAnswered:
		return checkAnsweredAskReply(in, reply.Answers)

	default:
		return "", "", "", fmt.Errorf("ask_user reply rejected: unsupported outcome %q", reply.Outcome)
	}
}

func checkAnsweredAskReply(in AskUserInput, rawAnswers []AskAnswer) (summary, resultText, status string, err error) {
	ordered, err := alignAskAnswers(in.Questions, rawAnswers)
	if err != nil {
		return "", "", "", err
	}

	if len(in.Questions) == 1 {
		sum, txt, freeform, cerr := checkSingleAskAnswer(in.Questions[0], ordered[0])
		if cerr != nil {
			return "", "", "", cerr
		}
		if freeform {
			txt = askFreeformEscalationPrefix + txt
		}
		return sum, txt, "", nil
	}

	var b strings.Builder
	answeredCount := 0
	anyFreeform := false
	for i, q := range in.Questions {
		_, txt, freeform, cerr := checkSingleAskAnswer(q, ordered[i])
		if cerr != nil {
			return "", "", "", fmt.Errorf("questions[%d]: %w", i, cerr)
		}
		if freeform {
			anyFreeform = true
		}
		if !ordered[i].Skipped {
			answeredCount++
		}
		label := q.Question
		if q.Header != "" {
			label = fmt.Sprintf("[%s] %s", q.Header, q.Question)
		}
		fmt.Fprintf(&b, "%d. %s\n   %s\n", i+1, label, txt)
	}

	switch answeredCount {
	case 0:
		summary = "已跳过全部问题"
	case len(in.Questions):
		summary = fmt.Sprintf("已回答 %d 个问题", answeredCount)
	default:
		summary = fmt.Sprintf("已回答 %d/%d 个问题", answeredCount, len(in.Questions))
	}
	body := fmt.Sprintf("User answered %d questions:\n%s", len(in.Questions), strings.TrimSpace(b.String()))
	if anyFreeform {
		body = askFreeformEscalationPrefix + body
	}
	return summary, body, "", nil
}

func alignAskAnswers(qs []AskQuestion, answers []AskAnswer) ([]AskAnswer, error) {
	if len(answers) != len(qs) {
		return nil, fmt.Errorf("ask_user reply rejected: expected %d answers, got %d", len(qs), len(answers))
	}
	indexByID := make(map[string]int, len(qs))
	for i, q := range qs {
		if id := strings.TrimSpace(q.ID); id != "" {
			indexByID[id] = i
		}
	}

	ordered := make([]AskAnswer, len(qs))
	filled := make([]bool, len(qs))
	for i, ans := range answers {
		target := i
		if qid := strings.TrimSpace(ans.QuestionID); qid != "" {
			idx, ok := indexByID[qid]
			if !ok {
				return nil, fmt.Errorf("ask_user reply rejected: unknown questionId %q", qid)
			}
			target = idx
		}
		if filled[target] {
			return nil, fmt.Errorf("ask_user reply rejected: duplicate answer for question index %d", target)
		}
		ordered[target] = ans
		filled[target] = true
	}
	return ordered, nil
}

func checkSingleAskAnswer(q AskQuestion, ans AskAnswer) (summary, resultText string, freeform bool, err error) {
	notes := strings.TrimSpace(ans.Notes)
	if notes != "" {
		freeform = true
	}

	if ans.Skipped {
		if !q.AllowSkip {
			return "", "", false, fmt.Errorf("ask_user reply rejected: skipping is not allowed for this question")
		}
		if q.EffectiveKind() == AskKindChoice && q.DefaultOptionIndex != nil && *q.DefaultOptionIndex >= 0 && *q.DefaultOptionIndex < len(q.Options) {
			def := q.Options[*q.DefaultOptionIndex].Label
			summary = "已跳过（默认：" + def + "）"
			resultText = fmt.Sprintf("User skipped and accepted the default option: %s", def)
		} else {
			summary = "已跳过"
			resultText = "User skipped this question."
		}
		if notes != "" {
			resultText += "\n   Notes: " + notes
		}
		return summary, resultText, freeform, nil
	}

	switch q.EffectiveKind() {
	case AskKindChoice:
		summary, resultText, freeform, err = checkChoiceAskAnswer(q, ans, notes)
	case AskKindText:
		summary, resultText, freeform, err = checkTextAskAnswer(ans, notes)
	case AskKindNumber:
		summary, resultText, freeform, err = checkNumberAskAnswer(q, ans, notes)
	default:
		return "", "", false, fmt.Errorf("ask_user reply rejected: unsupported question kind %q", q.Kind)
	}
	return summary, resultText, freeform, err
}

func checkChoiceAskAnswer(q AskQuestion, ans AskAnswer, notes string) (string, string, bool, error) {
	if ans.Number != nil {
		return "", "", false, fmt.Errorf("ask_user reply rejected: choice question must not carry number answer")
	}
	custom := strings.TrimSpace(ans.CustomText)
	if custom != "" && !q.AllowCustomInput {
		return "", "", false, fmt.Errorf("ask_user reply rejected: custom input is disabled for this question")
	}
	seenIdx := make(map[int]bool, len(ans.Selected))
	labels := make([]string, 0, len(ans.Selected)+1)
	for _, idx := range ans.Selected {
		if idx < 0 || idx >= len(q.Options) {
			return "", "", false, fmt.Errorf("ask_user reply rejected: selected option index %d out of range [0, %d)", idx, len(q.Options))
		}
		if seenIdx[idx] {
			continue
		}
		seenIdx[idx] = true
		labels = append(labels, q.Options[idx].Label)
	}

	isMulti := strings.EqualFold(strings.TrimSpace(q.SelectionMode), "multi")
	if !isMulti {
		if len(labels) > 1 || (len(labels) > 0 && custom != "") {
			return "", "", false, fmt.Errorf("ask_user reply rejected: single-select accepts exactly one option or custom input")
		}
	}
	if custom != "" {
		labels = append(labels, custom)
	}
	if len(labels) == 0 {
		return "", "", false, fmt.Errorf("ask_user reply rejected: no valid selection provided")
	}

	joined := strings.Join(labels, ", ")
	freeform := custom != "" || notes != ""
	var resultText string
	if custom != "" && len(seenIdx) == 0 {
		resultText = fmt.Sprintf("User provided custom answer: %s", custom)
	} else {
		resultText = fmt.Sprintf("User selected: %s", joined)
	}
	if notes != "" {
		resultText += "\n   Notes: " + notes
	}
	return "已选择：" + joined, resultText, freeform, nil
}

func checkTextAskAnswer(ans AskAnswer, notes string) (string, string, bool, error) {
	if len(ans.Selected) > 0 || ans.Number != nil {
		return "", "", false, fmt.Errorf("ask_user reply rejected: text question accepts customText only")
	}
	text := strings.TrimSpace(ans.CustomText)
	if text == "" {
		return "", "", false, fmt.Errorf("ask_user reply rejected: text answer cannot be empty")
	}
	resultText := fmt.Sprintf("User answered: %s", text)
	if notes != "" {
		resultText += "\n   Notes: " + notes
	}
	return "已回复：" + text, resultText, true, nil
}

func checkNumberAskAnswer(q AskQuestion, ans AskAnswer, notes string) (string, string, bool, error) {
	if len(ans.Selected) > 0 || strings.TrimSpace(ans.CustomText) != "" {
		return "", "", false, fmt.Errorf("ask_user reply rejected: number question accepts numeric value only")
	}
	if ans.Number == nil {
		return "", "", false, fmt.Errorf("ask_user reply rejected: number answer is required")
	}
	val := *ans.Number
	if math.IsNaN(val) || math.IsInf(val, 0) {
		return "", "", false, fmt.Errorf("ask_user reply rejected: number answer must be finite")
	}
	if q.Min != nil && val < *q.Min {
		return "", "", false, fmt.Errorf("ask_user reply rejected: number %g is below min %g", val, *q.Min)
	}
	if q.Max != nil && val > *q.Max {
		return "", "", false, fmt.Errorf("ask_user reply rejected: number %g exceeds max %g", val, *q.Max)
	}
	formatted := strconv.FormatFloat(val, 'f', -1, 64)
	if q.Unit != "" {
		formatted += " " + q.Unit
	}
	resultText := fmt.Sprintf("User entered: %s", formatted)
	if notes != "" {
		resultText += "\n   Notes: " + notes
	}
	return "已输入：" + formatted, resultText, notes != "", nil
}
