// choices.go 实现模型末尾 ```choices 决策选择卡的提示词片段、单一常量源严格 JSON 解析、
// 与 :followup[...] 尾部互斥解析、状态推导及纯文本复制转换。
package workflow

import (
	"encoding/json"
	"fmt"
	"strings"

	"plume/internal/core/session"
)

const (
	// MinChoices 是 ```choices 决策选择卡允许的最少选项数（提示词与解析器共用单一事实源）。
	MinChoices = 2
	// MaxChoices 是 ```choices 决策选择卡允许的最多选项数（提示词与解析器共用单一事实源）。
	MaxChoices = 6

	followupDirectivePrefix = ":followup["
	maxFollowupDirectiveLen = 280
)

// ChoicesPrompt 仅在顶层非隔离且非只读会话注入，由 MinChoices..MaxChoices 单一常量源生成，
// 并显式声明与回复末尾 :followup[...] 建议行互斥。
var ChoicesPrompt = fmt.Sprintf(`Choice card:
When your final reply of a turn leaves the user one decision between %d to %d concrete options (plans you laid out, directions to take), end that reply with one fenced block:
`+"```choices"+`
{"summary": "Where things stand", "question": "The decision?", "options": [{"label": "Option B", "send": "Go with option B: ...", "recommended": true}, {"label": "Option A", "send": "Go with option A: ..."}]}
`+"```"+`
The app draws it as a card, and clicking an option sends its "send" text as the user's next message. Most replies need no card.
- Explain and compare the options in the reply itself; the card only collects the answer. Write plain text in the user's language, no Markdown.
- summary: one or two sentences on what is settled and what has not been done yet. question: the one decision, ending in a question mark. label: a few words, naming the option as the reply does. send: a full sentence in the user's voice that makes sense without the card.
- Put the option you recommend first and mark it recommended; mark at most one.
- Valid JSON, one card per reply, nothing after it, and never in a reply that calls tools.
- Never combine a `+"```choices"+` card with a trailing `+"`:followup[...]`"+` line in the same reply — they are mutually exclusive at the reply tail.
- No card for a choice you can make yourself, for "shall I continue?", for an open question, or when the user has already decided. If you cannot go on mid-task without the answer, call `+"`ask_user`"+` instead; never use both for the same question.`, MinChoices, MaxChoices)

// ChoiceItem 表示决策选择卡中的单个选项（携带稳定 OptionID 供结构化 OutcomeReply 回传匹配）。
type ChoiceItem struct {
	OptionID    string `json:"optionId,omitempty"`
	Label       string `json:"label"`
	Send        string `json:"send"`
	Recommended bool   `json:"recommended,omitempty"`
}

// ChoicesBlock 表示解析校验通过的一组决策选择卡（落盘时绑定稳定 CardID）。
type ChoicesBlock struct {
	CardID   string       `json:"cardId,omitempty"`
	Summary  string       `json:"summary,omitempty"`
	Question string       `json:"question"`
	Items    []ChoiceItem `json:"options"`
}

// OutcomeReply 复用 session.RecordOutcomeReply，标识用户点击选择卡选项后附带的结构化凭据。
type OutcomeReply = session.RecordOutcomeReply

// ChoiceFollowupTurn 表示选择卡之后的单条后续用户消息（包含可选结构化 OutcomeReply 与正文）。
type ChoiceFollowupTurn struct {
	Text         string
	OutcomeReply *OutcomeReply
}

// BuildChoiceCardID 为落盘助手记录生成稳定的决策选择卡标识。
func BuildChoiceCardID(sessionID string, recordSeq int) string {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return fmt.Sprintf("choice:seq:%d", recordSeq)
	}
	return fmt.Sprintf("choice:%s:%d", sid, recordSeq)
}

// BuildChoiceCardIDForStep 按会话与唯一单步标识生成稳定选择卡 ID，支持在单次原子落盘中写入记录。
func BuildChoiceCardIDForStep(sessionID, stepID string) string {
	sid := strings.TrimSpace(sessionID)
	step := strings.TrimSpace(stepID)
	switch {
	case sid != "" && step != "":
		return fmt.Sprintf("choice:%s:%s", sid, step)
	case step != "":
		return "choice:step:" + step
	default:
		return "choice:session:" + sid
	}
}

// NewInteractionCard 将解析校验通过的 ChoicesBlock 转换为持久化 session.RecordInteractionCard 快照。
func NewInteractionCard(cardID string, block ChoicesBlock) *session.RecordInteractionCard {
	if len(block.Items) < MinChoices || strings.TrimSpace(block.Question) == "" {
		return nil
	}
	cid := strings.TrimSpace(cardID)
	if cid == "" {
		cid = strings.TrimSpace(block.CardID)
	}
	opts := make([]session.RecordChoiceOption, len(block.Items))
	for i, it := range block.Items {
		oid := strings.TrimSpace(it.OptionID)
		if oid == "" {
			oid = fmt.Sprintf("opt-%d", i)
		}
		opts[i] = session.RecordChoiceOption{
			OptionID:    oid,
			Label:       it.Label,
			Send:        it.Send,
			Recommended: it.Recommended,
		}
	}
	return &session.RecordInteractionCard{
		CardID:   cid,
		Kind:     string(InteractionChoices),
		Summary:  block.Summary,
		Question: block.Question,
		Options:  opts,
	}
}

// ChoicesBlockFromCard 将持久化 RecordInteractionCard 还原为带稳定 CardID 与 OptionID 的 ChoicesBlock。
func ChoicesBlockFromCard(card *session.RecordInteractionCard) (ChoicesBlock, bool) {
	if card == nil || len(card.Options) < MinChoices || strings.TrimSpace(card.Question) == "" {
		return ChoicesBlock{}, false
	}
	items := make([]ChoiceItem, len(card.Options))
	for i, opt := range card.Options {
		oid := strings.TrimSpace(opt.OptionID)
		if oid == "" {
			oid = fmt.Sprintf("opt-%d", i)
		}
		items[i] = ChoiceItem{
			OptionID:    oid,
			Label:       opt.Label,
			Send:        opt.Send,
			Recommended: opt.Recommended,
		}
	}
	return ChoicesBlock{
		CardID:   strings.TrimSpace(card.CardID),
		Summary:  card.Summary,
		Question: card.Question,
		Items:    items,
	}, true
}

// ChoiceOutcome 表示选择卡结合后续消息后的生命周期状态。
type ChoiceOutcome int

const (
	// ChoicePending 尚无后续用户消息，处于可点击待选状态。
	ChoicePending ChoiceOutcome = iota
	// ChoicePicked 后续首条用户消息精确命中了某一项 send，卡片显示已选答案。
	ChoicePicked
	// ChoiceSuperseded 用户直接键入了其他消息，卡片从界面静默移除。
	ChoiceSuperseded
)

// ReplyTailInteraction 汇总助手回复尾部的互斥非阻塞交互解析结果（Choices 与 Followup 至多其一生效）。
type ReplyTailInteraction struct {
	Choices     *ChoicesBlock
	Followup    string
	DisplayText string
}

// ParseChoicesBlock 严格校验 ```choices JSON：非空 question、可选 summary、MinChoices..MaxChoices 项标准 options、
// 每项非空 label/send 且 send 互异、至多首个标记 recommended 的项生效。
func ParseChoicesBlock(raw string) (ChoicesBlock, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !strings.HasPrefix(trimmed, "{") {
		return ChoicesBlock{}, false
	}
	var wire struct {
		Summary  *string      `json:"summary"`
		Question string       `json:"question"`
		Options  []ChoiceItem `json:"options"`
	}
	if err := json.Unmarshal([]byte(trimmed), &wire); err != nil {
		return ChoicesBlock{}, false
	}
	question := strings.TrimSpace(wire.Question)
	if question == "" {
		return ChoicesBlock{}, false
	}
	summary := ""
	if wire.Summary != nil {
		summary = strings.TrimSpace(*wire.Summary)
	}
	src := wire.Options
	if len(src) < MinChoices || len(src) > MaxChoices {
		return ChoicesBlock{}, false
	}
	seenSend := make(map[string]bool, len(src))
	items := make([]ChoiceItem, 0, len(src))
	recUsed := false
	for _, it := range src {
		lbl := strings.TrimSpace(it.Label)
		send := strings.TrimSpace(it.Send)
		if lbl == "" || send == "" {
			return ChoicesBlock{}, false
		}
		if seenSend[send] {
			return ChoicesBlock{}, false
		}
		seenSend[send] = true
		rec := false
		if it.Recommended && !recUsed {
			rec = true
			recUsed = true
		}
		oid := strings.TrimSpace(it.OptionID)
		if oid == "" {
			oid = fmt.Sprintf("opt-%d", len(items))
		}
		items = append(items, ChoiceItem{
			OptionID:    oid,
			Label:       lbl,
			Send:        send,
			Recommended: rec,
		})
	}
	return ChoicesBlock{
		Summary:  summary,
		Question: question,
		Items:    items,
	}, true
}

// FindLastChoicesBlock 扫描回复中的合法 ```choices / ~~~choices 围栏块，返回最后一个有效选择卡。
func FindLastChoicesBlock(md string) (ChoicesBlock, bool) {
	if !strings.Contains(md, "```") && !strings.Contains(md, "~~~") {
		return ChoicesBlock{}, false
	}
	lines := strings.Split(md, "\n")
	var found ChoicesBlock
	okFound := false
	for i := 0; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		fence := ""
		switch {
		case strings.EqualFold(trimmed, "```choices"):
			fence = "```"
		case strings.EqualFold(trimmed, "~~~choices"):
			fence = "~~~"
		}
		if fence == "" {
			continue
		}
		j := i + 1
		for j < len(lines) && strings.TrimSpace(lines[j]) != fence {
			j++
		}
		if j < len(lines) {
			body := strings.Join(lines[i+1:j], "\n")
			if block, ok := ParseChoicesBlock(body); ok {
				found = block
				okFound = true
			}
			i = j
		}
	}
	return found, okFound
}

// ResolveReplyTail 按尾部互斥规则解析回复中的 ```choices 卡片与末尾 :followup[...] 建议：
// 当回复包含有效 ```choices 卡片时，禁止同时激活 :followup[...]，并将误输出的末尾 :followup[...] 行从可见正文剥离。
func ResolveReplyTail(reply string) ReplyTailInteraction {
	stripped, followup, hasFollowup := extractTailFollowup(reply)
	if block, hasChoices := FindLastChoicesBlock(stripped); hasChoices {
		cp := block
		display := reply
		if hasFollowup {
			display = stripped
		}
		return ReplyTailInteraction{
			Choices:     &cp,
			Followup:    "",
			DisplayText: display,
		}
	}
	if hasFollowup {
		return ReplyTailInteraction{
			Followup:    followup,
			DisplayText: stripped,
		}
	}
	return ReplyTailInteraction{DisplayText: reply}
}

func extractTailFollowup(text string) (stripped string, suggestion string, ok bool) {
	start, end, found := lastNonEmptyLineBounds(text)
	if !found {
		return text, "", false
	}
	lastLine := strings.TrimSpace(text[start:end])
	if !strings.HasPrefix(lastLine, followupDirectivePrefix) || !strings.HasSuffix(lastLine, "]") {
		return text, "", false
	}
	inner := strings.TrimSpace(lastLine[len(followupDirectivePrefix) : len(lastLine)-1])
	if inner == "" || len([]rune(inner)) > maxFollowupDirectiveLen || strings.ContainsAny(inner, "\r\n\x00") {
		return text, "", false
	}
	if prefixInsideUnclosedFence(text[:start]) {
		return text, "", false
	}
	return trimPrecedingBlankLines(text, start), inner, true
}

func lastNonEmptyLineBounds(text string) (start, end int, ok bool) {
	pos := len(text)
	for pos > 0 {
		nl := strings.LastIndexByte(text[:pos], '\n')
		lineStart := nl + 1
		if strings.TrimSpace(text[lineStart:pos]) != "" {
			return lineStart, pos, true
		}
		if nl < 0 {
			break
		}
		pos = nl
	}
	return 0, 0, false
}

func trimPrecedingBlankLines(text string, lineStart int) string {
	if lineStart <= 0 {
		return ""
	}
	_, cutEnd, found := lastNonEmptyLineBounds(text[:lineStart-1])
	if !found {
		return ""
	}
	if cutEnd > 0 && text[cutEnd-1] == '\r' {
		cutEnd--
	}
	kept := text[:cutEnd]
	if strings.Contains(kept, "\r\n") {
		return strings.ReplaceAll(kept, "\r\n", "\n")
	}
	return kept
}

func prefixInsideUnclosedFence(prefix string) bool {
	var fenceChar byte
	fenceLen := 0
	for _, line := range strings.Split(prefix, "\n") {
		trimmed := strings.TrimLeft(strings.TrimRight(line, "\r"), " \t")
		if len(trimmed) < 3 {
			continue
		}
		ch := trimmed[0]
		if ch != '`' && ch != '~' {
			continue
		}
		run := 0
		for run < len(trimmed) && trimmed[run] == ch {
			run++
		}
		if run < 3 {
			continue
		}
		rest := strings.TrimSpace(trimmed[run:])
		if fenceChar == 0 {
			if ch == '`' && strings.ContainsRune(rest, '`') {
				continue
			}
			fenceChar = ch
			fenceLen = run
		} else if ch == fenceChar && run >= fenceLen && rest == "" {
			fenceChar = 0
			fenceLen = 0
		}
	}
	return fenceChar != 0
}

// ResolveChoiceOutcome 严格按结构化 OutcomeReply{CardID, OptionID} 推导选择卡生命周期状态：
// 仅检验选择卡之后的第一条非空后续用户回合——必须携带匹配的 CardID（当卡片有 CardID 时）与有效 OptionID
// 才判定为 ChoicePicked；任何未携带结构化 OutcomeReply 的自由文本输入一律判定为 ChoiceSuperseded，
// 绝不做可被碰巧撞文案欺骗的纯文本 send 等值回退。
func ResolveChoiceOutcome(block ChoicesBlock, later []ChoiceFollowupTurn) (ChoiceOutcome, int) {
	cardID := strings.TrimSpace(block.CardID)
	state := InteractionPending
	pickedIdx := -1
	for _, turn := range later {
		if state.IsTerminal() {
			break
		}
		hasOutcome := turn.OutcomeReply != nil &&
			(strings.TrimSpace(turn.OutcomeReply.CardID) != "" || strings.TrimSpace(turn.OutcomeReply.OptionID) != "")
		if !hasOutcome && strings.TrimSpace(turn.Text) == "" {
			continue
		}
		if !hasOutcome {
			state, _ = TransitionInteraction(state, InteractionSuperseded)
			break
		}
		replyCard := strings.TrimSpace(turn.OutcomeReply.CardID)
		replyOpt := strings.TrimSpace(turn.OutcomeReply.OptionID)
		if replyOpt == "" || (cardID != "" && replyCard != cardID) {
			state, _ = TransitionInteraction(state, InteractionSuperseded)
			break
		}
		matched := -1
		for i, item := range block.Items {
			oid := strings.TrimSpace(item.OptionID)
			if oid == "" {
				oid = fmt.Sprintf("opt-%d", i)
			}
			if oid == replyOpt {
				matched = i
				break
			}
		}
		if matched >= 0 {
			state, _ = TransitionInteraction(state, InteractionResolved)
			pickedIdx = matched
		} else {
			state, _ = TransitionInteraction(state, InteractionSuperseded)
		}
	}
	switch state {
	case InteractionResolved:
		return ChoicePicked, pickedIdx
	case InteractionSuperseded:
		return ChoiceSuperseded, -1
	default:
		return ChoicePending, -1
	}
}

// ChoicesText 将决策选择卡渲染为干净的纯文本（摘要、问题与短横线选项列表），用于消息复制（对齐 Electron choicesText）。
func ChoicesText(block ChoicesBlock) string {
	lines := make([]string, 0, len(block.Items)+3)
	if block.Summary != "" {
		lines = append(lines, block.Summary, "")
	}
	if block.Question != "" {
		lines = append(lines, block.Question)
	}
	for _, it := range block.Items {
		lines = append(lines, "- "+it.Label)
	}
	return strings.Join(lines, "\n")
}

// RenderChoicesForCopy 将 Markdown 正文中合法的 ```choices 围栏块替换为人类可读纯文本，保留坏块原样。
func RenderChoicesForCopy(md string) string {
	if !strings.Contains(md, "```choices") && !strings.Contains(md, "~~~choices") {
		return md
	}
	lines := strings.Split(md, "\n")
	var out []string
	for i := 0; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		fence := ""
		switch {
		case strings.EqualFold(trimmed, "```choices"):
			fence = "```"
		case strings.EqualFold(trimmed, "~~~choices"):
			fence = "~~~"
		}
		if fence != "" {
			j := i + 1
			for j < len(lines) && strings.TrimSpace(lines[j]) != fence {
				j++
			}
			if j < len(lines) {
				body := strings.Join(lines[i+1:j], "\n")
				if block, ok := ParseChoicesBlock(body); ok {
					out = append(out, ChoicesText(block))
					i = j
					continue
				}
			}
		}
		out = append(out, lines[i])
	}
	return strings.Join(out, "\n")
}
