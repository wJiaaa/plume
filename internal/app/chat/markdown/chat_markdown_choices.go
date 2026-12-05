// chat_markdown_choices.go 拦截并渲染回复末尾的 ```choices 决策选择卡（流式隐藏、已选折叠、打字移除与持久化关闭）。
package markdown

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/agent/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// tryBuildChoicesBlock 尝试将顶层助手正文中的 ```choices 围栏块渲染为交互决策选择卡；
// 返回 true 表示已接管（含流式隐藏、已打字取代移除或正常渲染），返回 false 表示非顶层助手正文或坏块回退普通代码块。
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
	var ownerMsg *state.ChatMessage
	for _, m := range view.Messages {
		if m != nil && m.Id == msgID {
			ownerMsg = m
			break
		}
	}
	if ownerMsg == nil || ownerMsg.Mine {
		return false
	}

	streaming := markdown.StreamingActive(c)
	// 流式尚未闭合围栏时静默隐藏，防止界面闪烁裸 JSON。
	if streaming && b.Open {
		return true
	}
	block, ok := workflow.ParseChoicesBlock(b.Code())
	if !ok {
		return false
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

	laterUserTexts := collectLaterUserTexts(view, msgID)
	outcome, pickedIdx := workflow.OutcomeOf(block, laterUserTexts)
	if outcome == workflow.ChoiceSuperseded {
		return true
	}

	m := locales.In(c.Locale())
	if outcome == workflow.ChoicePicked && pickedIdx >= 0 && pickedIdx < len(block.Items) {
		picked := block.Items[pickedIdx]
		ui.Row(c.Key("choice-picked-"+renderKey)).FillWidth().Padding(8, 12).Margin(4, 0).Gap(8).
			Radius(p.RCard).Background(p.Card).Border(1, p.LineSoft).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, icons.Check).Size(13, 13).TextColor(p.Ok).Shrink(0)
			ui.Text(c, m.ChoiceCardPickedLabel(picked.Label)).FontSize(12.5).TextColor(p.InkMuted).SingleLine().Grow(1).MinWidth(0)
		})
		return true
	}

	// 检查 1000ms 发送中乐观锁是否仍有效（统一采用 UI 时钟源 c.Now()）。
	nowMs := c.Now().UnixMilli()
	picking := false
	if ts, ok := a.AgentRuntime.Workflow.ChoicePicking[cardKey]; ok {
		if nowMs-ts < 1000 {
			picking = true
			c.After(time.Duration(1000-(nowMs-ts)) * time.Millisecond)
		} else {
			delete(a.AgentRuntime.Workflow.ChoicePicking, cardKey)
		}
	}
	errMsg := a.AgentRuntime.Workflow.ChoiceError[cardKey]
	disabled := streaming || picking || view.Cancel != nil

	card := ui.Column(c.Key("choice-card-"+renderKey)).FillWidth().MaxWidth(560).Margin(6, 0).
		Padding(10, 12).Gap(8).Radius(p.RCard).Background(p.Card).Border(1, p.Line)
	card.Children(func() {
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			title := block.Question
			if title == "" {
				title = m.ChoiceCardDefaultTitle()
			}
			ui.Icon(c, icons.Sparkles).Size(13.5, 13.5).TextColor(p.Accent).Shrink(0)
			ui.Text(c, title).FontSize(13).FontWeight(500).TextColor(p.Ink).Grow(1).MinWidth(0)
			if !streaming && a.Bus.DismissChoiceCard != nil {
				closeBtn := ui.ButtonBase(c.Key("choice-close-"+renderKey)).Size(22, 22).Radius(p.RSM).
					Center().Cursor(ui.CursorPointer).Label(m.ChoiceCardDismissTip()).Tooltip(m.ChoiceCardDismissTip())
				closeBg := ui.Transparent
				if closeBtn.Hovered() {
					closeBg = p.CardHover
				}
				p.Hover(closeBtn.Background(closeBg)).Children(func() {
					ui.Icon(c, icons.Close).Size(12, 12).TextColor(p.InkFaint)
				})
				closeBtn.OnClick(func() {
					a.Bus.DismissChoiceCard(targetSessionID, persistKey)
				})
			}
		})

		ui.Column(c).FillWidth().Gap(6).Children(func() {
			for idx, item := range block.Items {
				it := item
				btn := ui.ButtonBase(c.Key(fmt.Sprintf("choice-opt-%s-%d", renderKey, idx))).FillWidth().
					Padding(8, 10).Radius(p.RBtn).Disabled(disabled).Label(it.Label)
				bg := p.Shell
				bd := p.LineSoft
				if it.Recommended {
					bd = p.Accent.Alpha(0.45)
				}
				if !disabled {
					btn.Cursor(ui.CursorPointer)
					if btn.Hovered() {
						bg = p.CardHover
						bd = p.Line
					}
				}
				p.Hover(btn.Background(bg).Border(1, bd))
				btn.Children(func() {
					ui.Column(c).FillWidth().Gap(2).Children(func() {
						ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
							ui.Text(c, it.Label).FontSize(13).FontWeight(500).TextColor(p.Ink).Grow(1).MinWidth(0)
							if it.Recommended {
								ui.Box(c).Padding(1, 6).Radius(p.RSM).Background(p.AccentDim).Shrink(0).Children(func() {
									ui.Text(c, m.AskUserRecommendedBadge()).FontSize(11).TextColor(p.Accent).SingleLine()
								})
							}
						})
						if it.Description != "" {
							ui.Text(c, it.Description).FontSize(12).TextColor(p.InkMuted).LineHeight(1.4)
						}
					})
				})
				btn.OnClick(func() {
					if a.Bus.SendChoiceCardMessageFor != nil {
						a.Bus.SendChoiceCardMessageFor(c, targetSessionID, cardKey, it.Send)
						return
					}
					if a.Bus.SendChoiceCardMessage != nil {
						a.Bus.SendChoiceCardMessage(c, cardKey, it.Send)
					}
				})
			}
		})

		if errMsg != "" {
			ui.Text(c, errMsg).FontSize(12).TextColor(p.Danger).LineHeight(1.35)
		}
	})
	return true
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
	return out
}
