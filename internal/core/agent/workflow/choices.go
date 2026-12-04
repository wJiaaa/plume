// choices.go 实现模型末尾 ```choices 决策选择卡的提示词片段、严格 JSON 解析、状态推导与纯文本复制转换。
package workflow

import (
	"encoding/json"
	"fmt"
	"strings"
)

// ChoicesPrompt 仅在顶层非代管会话注入，引导模型在合适的分支决策处给出可点击的 ```choices 卡片。
const ChoicesPrompt = `Interactive Choice Cards:
When your reply naturally ends with 2 to 6 concrete, mutually distinct next-step choices for the user to pick from (and you do not need to block mid-turn via ask_user), you may append a fenced JSON block tagged ` + "```choices" + ` at the very end of your message:
` + "```choices" + `
{
  "question": "Short prompt describing the decision",
  "choices": [
    { "label": "Option title", "description": "Optional brief rationale", "send": "Exact message sent when clicked", "recommended": true },
    { "label": "Alternative", "description": "Optional trade-off", "send": "Distinct message sent when clicked" }
  ]
}
` + "```" + `
Rules for choices blocks:
- Include between 2 and 6 items.
- Every item must have a non-empty "label" and a unique non-empty "send".
- Mark at most the first item as "recommended": true.
- Only use a choices block when there is a real user decision; do not emit one for simple factual answers.`

// ChoiceItem 表示决策选择卡中的单个选项。
type ChoiceItem struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	Send        string `json:"send"`
	Recommended bool   `json:"recommended,omitempty"`
}

// ChoicesBlock 表示解析校验通过的一组决策选择卡。
type ChoicesBlock struct {
	Question string       `json:"question,omitempty"`
	Items    []ChoiceItem `json:"choices"`
}

// ChoiceOutcome 表示选择卡结合后续消息后的生命周期状态。
type ChoiceOutcome int

const (
	// ChoicePending 尚无后续用户消息，处于可点击待选状态。
	ChoicePending ChoiceOutcome = iota
	// ChoicePicked 后续用户消息精确命中了某一项 send，卡片折叠为已选态。
	ChoicePicked
	// ChoiceSuperseded 用户直接键入了其他消息，卡片从界面静默移除。
	ChoiceSuperseded
)

// ParseChoicesBlock 严格校验 ```choices JSON：2–6 项、非空 label/send、send 互异、至多首个推荐。
func ParseChoicesBlock(raw string) (ChoicesBlock, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !strings.HasPrefix(trimmed, "{") {
		return ChoicesBlock{}, false
	}
	var wire struct {
		Question string       `json:"question"`
		Choices  []ChoiceItem `json:"choices"`
		Options  []ChoiceItem `json:"options"`
	}
	if err := json.Unmarshal([]byte(trimmed), &wire); err != nil {
		return ChoicesBlock{}, false
	}
	src := wire.Choices
	if len(src) == 0 {
		src = wire.Options
	}
	if len(src) < 2 || len(src) > 6 {
		return ChoicesBlock{}, false
	}
	seenSend := make(map[string]bool, len(src))
	items := make([]ChoiceItem, 0, len(src))
	recUsed := false
	for i, it := range src {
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
		if it.Recommended && i == 0 && !recUsed {
			rec = true
			recUsed = true
		}
		items = append(items, ChoiceItem{
			Label:       lbl,
			Description: strings.TrimSpace(it.Description),
			Send:        send,
			Recommended: rec,
		})
	}
	return ChoicesBlock{
		Question: strings.TrimSpace(wire.Question),
		Items:    items,
	}, true
}

// OutcomeOf 根据该选择卡之后的全部用户消息文本，推导其处于待选、已选（返回命中索引）或已被打字取代状态。
func OutcomeOf(block ChoicesBlock, laterUserTexts []string) (ChoiceOutcome, int) {
	hasLater := false
	for _, raw := range laterUserTexts {
		t := strings.TrimSpace(raw)
		if t == "" {
			continue
		}
		hasLater = true
		for i, item := range block.Items {
			if t == strings.TrimSpace(item.Send) {
				return ChoicePicked, i
			}
		}
	}
	if hasLater {
		return ChoiceSuperseded, -1
	}
	return ChoicePending, -1
}

// ChoicesText 将决策选择卡渲染为干净的纯文本（问题 + 编号选项），用于消息复制。
func ChoicesText(block ChoicesBlock) string {
	var b strings.Builder
	if block.Question != "" {
		b.WriteString(block.Question)
		b.WriteString("\n")
	}
	for i, it := range block.Items {
		line := fmt.Sprintf("%d. %s", i+1, it.Label)
		if it.Description != "" {
			line += " — " + it.Description
		}
		b.WriteString(line)
		if i+1 < len(block.Items) {
			b.WriteString("\n")
		}
	}
	return b.String()
}

// RenderChoicesForCopy 将 Markdown 正文中合法的 ```choices 围栏块替换为人类可读纯文本，保留坏块原样。
func RenderChoicesForCopy(md string) string {
	if !strings.Contains(md, "```choices") {
		return md
	}
	lines := strings.Split(md, "\n")
	var out []string
	for i := 0; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if strings.EqualFold(trimmed, "```choices") {
			j := i + 1
			for j < len(lines) && strings.TrimSpace(lines[j]) != "```" {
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
