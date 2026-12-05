// choices.go 实现模型末尾 ```choices 决策选择卡的提示词片段、严格 JSON 解析、状态推导与纯文本复制转换。
package workflow

import (
	"encoding/json"
	"strings"
)

// ChoicesPrompt 仅在顶层非代管会话注入，引导模型在合适的分支决策处给出可点击的 ```choices 卡片（对齐 Electron choices.ts）。
const ChoicesPrompt = `Choice card:
When your final reply of a turn leaves the user one decision between 2 to 4 concrete options (plans you laid out, directions to take), end that reply with one fenced block:
` + "```choices" + `
{"summary": "Where things stand", "question": "The decision?", "options": [{"label": "Option B", "send": "Go with option B: ...", "recommended": true}, {"label": "Option A", "send": "Go with option A: ..."}]}
` + "```" + `
The app draws it as a card, and clicking an option sends its "send" text as the user's next message. Most replies need no card.
- Explain and compare the options in the reply itself; the card only collects the answer. Write plain text in the user's language, no Markdown.
- summary: one or two sentences on what is settled and what has not been done yet. question: the one decision, ending in a question mark. label: a few words, naming the option as the reply does. send: a full sentence in the user's voice that makes sense without the card.
- Put the option you recommend first and mark it recommended; mark at most one.
- Valid JSON, one card per reply, nothing after it, and never in a reply that calls tools.
- No card for a choice you can make yourself, for "shall I continue?", for an open question, or when the user has already decided. If you cannot go on mid-task without the answer, call ` + "`ask_user`" + ` instead; never use both for the same question.`

// ChoiceItem 表示决策选择卡中的单个选项。
type ChoiceItem struct {
	Label       string `json:"label"`
	Send        string `json:"send"`
	Recommended bool   `json:"recommended,omitempty"`
}

// ChoicesBlock 表示解析校验通过的一组决策选择卡。
type ChoicesBlock struct {
	Summary  string       `json:"summary,omitempty"`
	Question string       `json:"question"`
	Items    []ChoiceItem `json:"options"`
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

// ParseChoicesBlock 严格校验 ```choices JSON：非空 question、可选 summary、2–6 项（优先 options，兼容旧 choices）、
// 每项非空 label/send 且 send 互异、至多首个标记 recommended 的项生效（对齐 Electron readChoices）。
func ParseChoicesBlock(raw string) (ChoicesBlock, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !strings.HasPrefix(trimmed, "{") {
		return ChoicesBlock{}, false
	}
	var wire struct {
		Summary  *string      `json:"summary"`
		Question string       `json:"question"`
		Options  []ChoiceItem `json:"options"`
		Choices  []ChoiceItem `json:"choices"`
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
	if len(src) == 0 {
		src = wire.Choices
	}
	if len(src) < 2 || len(src) > 6 {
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
		items = append(items, ChoiceItem{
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

// OutcomeOf 根据该选择卡之后的后续人类消息（含排队消息）推导生命周期状态：
// 只看第一条非空人类消息，精确命中某一项 send 即为 ChoicePicked，否则为 ChoiceSuperseded（对齐 Electron outcomeOf）。
func OutcomeOf(block ChoicesBlock, laterUserTexts []string) (ChoiceOutcome, int) {
	for _, raw := range laterUserTexts {
		t := strings.TrimSpace(raw)
		if t == "" {
			continue
		}
		for i, item := range block.Items {
			if t == strings.TrimSpace(item.Send) {
				return ChoicePicked, i
			}
		}
		return ChoiceSuperseded, -1
	}
	return ChoicePending, -1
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
