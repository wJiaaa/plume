// chat_markdown_choices.go 拦截并渲染回复末尾的 ```choices 决策选择卡（1:1 对齐 Electron ChoiceCard 的布局、按钮样式、即时已选态、队列感知与持久化关闭）。
package markdown

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const choiceSettleMS int64 = 1000

// tryBuildChoicesBlock 尝试将顶层助手正文中的 ```choices 围栏块渲染为交互决策选择卡；
// 返回 true 表示已接管（含流式隐藏、已关闭隐藏、已打字取代移除或正常渲染），返回 false 表示非顶层助手正文或坏块回退普通代码块。
func (a *view) tryBuildChoicesBlock(c *ui.Context, b *markdown.CodeBlockView, p theme.Palette, msgID int, sessionID, paneID string) bool {
	if !strings.EqualFold(strings.TrimSpace(b.Language), "choices") {
		return false
	}
	// 仅在聊天流助手正文消息中启用，文件预览、计划面板（msgID<=0）与用户气泡或子会话均按普通代码块展示。
	if msgID <= 0 {
		return false
	}
	view := a.resolveSessionView(sessionID)
	if view == nil {
		return false
	}
	resolvedSID := view.Id
	if resolvedSID == "" {
		resolvedSID = sessionID
	}
	if resolvedSID != "" {
		if sum, ok := a.FindSession(resolvedSID); ok && sum.IsSubsession() {
			return false
		}
	}
	ownerMsg := findOwnerMessage(view, msgID)
	if ownerMsg == nil || ownerMsg.Mine {
		return false
	}

	streaming := markdown.StreamingActive(c)
	// 流式尚未闭合围栏或 JSON 尚未写完时静默隐藏，防止界面闪烁裸 JSON（对齐 Electron ChoiceBlock）。
	if streaming && b.Open {
		return true
	}
	block, ok := workflow.ParseChoicesBlock(b.Code())
	if !ok {
		return streaming
	}

	a.AgentRuntime.Workflow.EnsureInit()
	targetSessionID := resolvedSID
	// 使用基于数据库消息序号的稳定持久键，跨重启后仍精准命中已关闭记录。
	persistKey := fmt.Sprintf("msg:%d:idx:%d", msgID, b.Index)
	if ownerMsg.Seq >= 0 {
		persistKey = fmt.Sprintf("seq:%d:idx:%d", ownerMsg.Seq, b.Index)
	}
	cardKey := fmt.Sprintf("%s:%s", targetSessionID, persistKey)
	renderKey := fmt.Sprintf("choice-%s-%d-%d", view.UiKey(), msgID, b.Index)
	if paneID != "" {
		renderKey = fmt.Sprintf("choice-%s-%s-%d-%d", paneID, view.UiKey(), msgID, b.Index)
	}

	if isChoiceCardDismissed(a.AgentRuntime.Workflow.ChoiceDismissed[targetSessionID], persistKey, cardKey) {
		return true
	}

	outcome := workflow.ChoicePending
	pickedIdx := -1
	if !streaming {
		laterUserTexts := collectLaterUserTexts(view, msgID)
		outcome, pickedIdx = workflow.OutcomeOf(block, laterUserTexts)
	}
	if outcome == workflow.ChoiceSuperseded {
		delete(a.AgentRuntime.Workflow.ChoicePicking, cardKey)
		return true
	}

	pickedLabel := ""
	if outcome == workflow.ChoicePicked && pickedIdx >= 0 && pickedIdx < len(block.Items) {
		delete(a.AgentRuntime.Workflow.ChoicePicking, cardKey)
		pickedLabel = block.Items[pickedIdx].Label
	} else {
		pickedLabel = a.resolveChoicePicking(c, view, cardKey)
	}

	canSend := !streaming && (a.host.SendChoiceCardMessageFor != nil || a.host.SendChoiceCardMessage != nil)
	errMsg := a.AgentRuntime.Workflow.ChoiceError[cardKey]
	m := locales.In(c.Locale())

	// 外框与 Electron .plume-choice 一致：max-width 480px、14×16 内边距、gap 12px、30% card 浅底、选完前后同宽。
	card := ui.Column(c.Key("choice-card-"+renderKey)).FillWidth().MaxWidth(480).Margin(14, 0, 0, 0).
		Padding(14, 16).Gap(12).Radius(p.RCard).Background(p.Card.Alpha(0.30)).Border(1, p.Line)
	card.Children(func() {
		if block.Summary != "" {
			ui.Text(c, block.Summary).FontSize(theme.FontControl).LineHeight(1.5).
				TextColor(p.InkMuted).Padding(0, 32, 0, 0)
		}

		if pickedLabel != "" {
			// 已选态保留卡片、摘要与问题，答案紧跟问题（间距 4px，对齐 Electron gap:12px + margin-top:-8px）。
			ui.Column(c).FillWidth().Gap(theme.Space4).Children(func() {
				qText := ui.Text(c, block.Question).FontSize(theme.FontTitle).FontWeight(theme.WeightMedium).
					LineHeight(1.5).TextColor(p.Ink)
				if block.Summary == "" {
					qText.Padding(0, 32, 0, 0)
				}
				ui.Text(c, pickedLabel).FontSize(theme.FontTitle).LineHeight(1.5).TextColor(p.InkMuted)
			})
			return
		}

		qText := ui.Text(c, block.Question).FontSize(theme.FontTitle).FontWeight(theme.WeightMedium).
			LineHeight(1.5).TextColor(p.Ink)
		if block.Summary == "" {
			qText.Padding(0, 32, 0, 0)
		}

		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			for idx, item := range block.Items {
				a.renderChoiceOptionButton(c, p, renderKey, idx, targetSessionID, cardKey, item, canSend)
			}
		})

		if errMsg != "" {
			ui.Text(c, errMsg).FontSize(theme.FontCaption).LineHeight(1.4).TextColor(p.Danger)
		}

		if canSend && a.host.DismissChoiceCard != nil {
			closeBtn := ui.ButtonBase(c.Key("choice-close-"+renderKey)).Absolute().Top(8).Right(8).
				Size(theme.HeightMD, theme.HeightMD).Radius(p.RBtn).Center().Cursor(ui.CursorPointer).
				Label(m.ChoiceCardDismissTip()).Tooltip(m.ChoiceCardDismissTip())
			closeBg, closeFg := ui.Transparent, p.InkFaint
			if closeBtn.Pressed() {
				closeBg, closeFg = p.Elevated, p.Ink
			} else if closeBtn.Hovered() {
				closeBg, closeFg = p.CardHover, p.Ink
			}
			p.Hover(closeBtn.Background(closeBg)).TextColor(closeFg).Children(func() {
				ui.Icon(c, icons.Close).Size(16, 16).TextColor(closeFg)
			})
			closeBtn.OnClick(func() {
				a.host.DismissChoiceCard(targetSessionID, persistKey)
			})
		}
	})
	return true
}

func (a *view) renderChoiceOptionButton(
	c *ui.Context,
	p theme.Palette,
	renderKey string,
	idx int,
	targetSessionID, cardKey string,
	it workflow.ChoiceItem,
	canSend bool,
) {
	btn := ui.ButtonBase(c.Key(fmt.Sprintf("choice-opt-%s-%d", renderKey, idx))).
		MinHeight(32).MaxWidthPercent(100).MinWidth(0).Padding(4, 12).Radius(p.RBtn).
		AlignItems(ui.Center).Justify(ui.Start).Disabled(!canSend).Label(it.Label)

	var bg, fg ui.Color
	weight := theme.WeightRegular
	if it.Recommended {
		// 对齐 Electron primary：bg-ink text-shell font-medium hover:opacity-90 disabled:opacity-40。
		bg, fg, weight = p.Ink, p.Shell, theme.WeightMedium
		if !canSend {
			btn.Opacity(0.40)
		} else if btn.Pressed() {
			bg = p.Ink.Mix(p.Shell, 0.18)
		} else if btn.Hovered() {
			bg = p.Ink.Mix(p.Shell, 0.10)
		}
	} else {
		// 对齐 Electron .plume-choice-plain：前景薄纱 5% / hover 10% / active 14%。
		bg, fg = p.Ink.Alpha(0.05), p.Ink
		if !canSend {
			btn.Opacity(0.45)
		} else if btn.Pressed() {
			bg = p.Ink.Alpha(0.14)
		} else if btn.Hovered() {
			bg = p.Ink.Alpha(0.10)
		}
	}
	if canSend {
		btn.Cursor(ui.CursorPointer)
	}
	p.Hover(btn.Background(bg))
	btn.Children(func() {
		ui.Text(c, it.Label).FontSize(theme.FontTitle).FontWeight(weight).LineHeight(1.5).
			TextColor(fg).TextAlign(ui.Start).MinWidth(0).Shrink(1)
	})
	if canSend {
		btn.OnClick(func() {
			// 先写入标签占位（StartedAt 保持 0），由 turnhost.SendChoiceCardMessageFor 校验通过后激活瞬时已选态；
			// 若校验失败则由 turnhost 清理并写入 ChoiceError，不干扰只做回调断言的单测桩。
			a.AgentRuntime.Workflow.PrimeChoicePickLabel(cardKey, it.Label)
			if a.host.SendChoiceCardMessageFor != nil {
				a.host.SendChoiceCardMessageFor(c, targetSessionID, cardKey, it.Send)
				return
			}
			if a.host.SendChoiceCardMessage != nil {
				a.host.SendChoiceCardMessage(c, cardKey, it.Send)
			}
		})
	}
}

// resolveChoicePicking 维护点击后的瞬时已选过渡态，对齐 Electron SETTLE_MS(1000ms) 结算释放逻辑。
func (a *view) resolveChoicePicking(c *ui.Context, view *state.SessionView, cardKey string) string {
	pick, ok := a.AgentRuntime.Workflow.ChoicePicking[cardKey]
	if !ok || pick.StartedAt <= 0 {
		return ""
	}
	nowMs := c.Now().UnixMilli()
	running := view.Cancel != nil
	queued := len(view.Queue) > 0
	if running {
		if !pick.SeenRun || pick.SettleAt != 0 {
			pick.SeenRun = true
			pick.SettleAt = 0
			a.AgentRuntime.Workflow.ChoicePicking[cardKey] = pick
		}
		return pick.Label
	}
	if queued {
		if pick.SettleAt != 0 {
			pick.SettleAt = 0
			a.AgentRuntime.Workflow.ChoicePicking[cardKey] = pick
		}
		return pick.Label
	}
	// 会话既未运行也无排队：自观察到停稳起满 1000ms 仍未进入会话则放开重选。
	if pick.SettleAt == 0 {
		pick.SettleAt = nowMs
		a.AgentRuntime.Workflow.ChoicePicking[cardKey] = pick
		c.After(time.Duration(choiceSettleMS) * time.Millisecond)
		return pick.Label
	}
	elapsed := nowMs - pick.SettleAt
	if elapsed >= choiceSettleMS {
		delete(a.AgentRuntime.Workflow.ChoicePicking, cardKey)
		return ""
	}
	c.After(time.Duration(choiceSettleMS-elapsed) * time.Millisecond)
	return pick.Label
}

func findOwnerMessage(view *state.SessionView, msgID int) *state.ChatMessage {
	for _, m := range view.Messages {
		if m != nil && m.Id == msgID {
			return m
		}
	}
	return nil
}

func isChoiceCardDismissed(stored, persistKey, cardKey string) bool {
	if stored == "" {
		return false
	}
	for _, part := range strings.Split(stored, ",") {
		p := strings.TrimSpace(part)
		if p != "" && (p == persistKey || p == cardKey) {
			return true
		}
	}
	return false
}

// collectLaterUserTexts 收集该助手消息之后的人类消息文本，并在末尾拼接排队中的人类消息（对齐 Electron outcomeOf）。
func collectLaterUserTexts(view *state.SessionView, msgID int) []string {
	if view == nil {
		return nil
	}
	seen := false
	var out []string
	for _, m := range view.Messages {
		if m == nil {
			continue
		}
		if !seen {
			if m.Id == msgID {
				seen = true
			}
			continue
		}
		if m.Mine {
			if spoken := strings.TrimSpace(m.SpokenText()); spoken != "" {
				out = append(out, spoken)
			}
		}
	}
	if seen {
		for _, q := range view.Queue {
			if q.Origin == "background" || q.Origin == "subagent" {
				continue
			}
			if spoken := strings.TrimSpace(kit.UserSpokenText(q.Text, q.DisplayText)); spoken != "" {
				out = append(out, spoken)
			}
		}
	}
	return out
}
