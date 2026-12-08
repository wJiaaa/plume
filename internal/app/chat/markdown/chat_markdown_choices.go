// chat_markdown_choices.go 拦截并渲染回复末尾的 ```choices 决策选择卡（1:1 对齐 Electron ChoiceCard 的布局、按钮样式、即时已选态、队列感知与持久化关闭）。
package markdown

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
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
// 返回 true 表示已接管（含流式隐藏、已关闭隐藏、已打字取代移除或正常渲染），返回 false 表示非顶层助手正文。
func (a *view) tryBuildChoicesBlock(b *markdown.CodeBlockView, p theme.Palette, msgID int, sessionID, paneID string) bool {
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

	c := ui.Current()
	srcLine := b.SourceLine()
	var cancelSettle func()
	ui.OnCleanup(func() {
		if cancelSettle != nil {
			cancelSettle()
			cancelSettle = nil
		}
	})

	ui.Dynamic(func() {
		open := b.Open()
		code := b.Code()
		_ = a.Signals.Watch(kit.DomainChat)

		streaming := open || !ownerMsg.Done
		// 流式尚未闭合围栏或 JSON 尚未写完时静默隐藏，防止界面闪烁裸 JSON（对齐 Electron ChoiceBlock）。
		if streaming && open {
			return
		}
		block, ok := workflow.ParseChoicesBlock(code)
		if !ok {
			if !streaming {
				a.renderPlainCodeBlock(b, p, msgID, sessionID, paneID)
			}
			return
		}

		a.AgentRuntime.Workflow.EnsureInit()
		targetSessionID := resolvedSID
		// 使用基于数据库消息序号的稳定持久键，跨重启后仍精准命中已关闭记录。
		persistKey := fmt.Sprintf("msg:%d:idx:%d", msgID, srcLine)
		if ownerMsg.Seq >= 0 {
			persistKey = fmt.Sprintf("seq:%d:idx:%d", ownerMsg.Seq, srcLine)
		}
		cardKey := fmt.Sprintf("%s:%s", targetSessionID, persistKey)
		renderKey := fmt.Sprintf("choice-%s-%d-%d", view.UiKey(), msgID, srcLine)
		if paneID != "" {
			renderKey = fmt.Sprintf("choice-%s-%s-%d-%d", paneID, view.UiKey(), msgID, srcLine)
		}

		if isChoiceCardDismissed(a.AgentRuntime.Workflow.ChoiceDismissed[targetSessionID], persistKey, cardKey) {
			return
		}

		outcome := workflow.ChoicePending
		pickedIdx := -1
		if !streaming {
			laterUserTexts := collectLaterUserTexts(view, msgID)
			outcome, pickedIdx = workflow.OutcomeOf(block, laterUserTexts)
		}
		if outcome == workflow.ChoiceSuperseded {
			delete(a.AgentRuntime.Workflow.ChoicePicking, cardKey)
			return
		}

		pickedLabel := ""
		if outcome == workflow.ChoicePicked && pickedIdx >= 0 && pickedIdx < len(block.Items) {
			delete(a.AgentRuntime.Workflow.ChoicePicking, cardKey)
			pickedLabel = block.Items[pickedIdx].Label
		} else {
			pickedLabel = a.resolveChoicePicking(c, view, cardKey, &cancelSettle)
		}

		canSend := !streaming && (a.host.SendChoiceCardMessageFor != nil || a.host.SendChoiceCardMessage != nil)
		errMsg := a.AgentRuntime.Workflow.ChoiceError[cardKey]
		locale := ""
		if cur := activeUICtx(c); cur != nil {
			locale = cur.Locale()
		}
		m := locales.In(locale)
		reduced := a.ReduceMotion() || p.Reduced

		// 外框与 Electron .plume-choice 一致：max-width 480px、14×16 内边距、gap 12px、30% card 浅底、选完前后同宽。
		card := ui.Column().Key("choice-card-"+renderKey).Style(
			s.Width(s.Fill), s.MaxWidth(480), s.Margin(14, 0, 0, 0),
			s.Padding(14, 16), s.Gap(12), s.Radius(p.RCard),
			s.Background(p.Card.Alpha(0.30)), s.BorderWidth(1), s.BorderColor(p.Line),
		)
		card.Children(func() {
			if block.Summary != "" {
				ui.Text(block.Summary).Style(
					s.FontSize(theme.FontControl), s.LineHeight(1.5),
					s.TextColor(p.InkMuted), s.Padding(0, 32, 0, 0),
				)
			}

			if pickedLabel != "" {
				// 已选态保留卡片、摘要与问题，答案紧跟问题（间距 4px，对齐 Electron gap:12px + margin-top:-8px）。
				ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
					qStyle := []s.Attr{
						s.FontSize(theme.FontTitle), s.FontWeight(theme.WeightMedium),
						s.LineHeight(1.5), s.TextColor(p.Ink),
					}
					if block.Summary == "" {
						qStyle = append(qStyle, s.Padding(0, 32, 0, 0))
					}
					ui.Text(block.Question).Style(qStyle...)
					ui.Text(pickedLabel).Style(s.FontSize(theme.FontTitle), s.LineHeight(1.5), s.TextColor(p.InkMuted))
				})
				return
			}

			qStyle := []s.Attr{
				s.FontSize(theme.FontTitle), s.FontWeight(theme.WeightMedium),
				s.LineHeight(1.5), s.TextColor(p.Ink),
			}
			if block.Summary == "" {
				qStyle = append(qStyle, s.Padding(0, 32, 0, 0))
			}
			ui.Text(block.Question).Style(qStyle...)

			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
				for idx, item := range block.Items {
					a.renderChoiceOptionButton(p, renderKey, idx, targetSessionID, cardKey, item, canSend)
				}
			})

			if errMsg != "" {
				ui.Text(errMsg).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(p.Danger))
			}

			if canSend && a.host.DismissChoiceCard != nil {
				closeBtn := ui.ButtonBase().Key("choice-close-"+renderKey).Group().Style(
					s.Position(s.Absolute), s.Top(8), s.Right(8),
					s.Width(theme.HeightMD), s.Height(theme.HeightMD), s.Radius(p.RBtn),
					s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
					s.Background(s.Transparent), s.TextColor(p.InkFaint),
					s.Hover(s.Background(p.CardHover), s.TextColor(p.Ink)),
					s.Pressed(s.Background(p.Elevated), s.TextColor(p.Ink)),
					theme.HoverAttr(p.Animating),
				).Label(m.ChoiceCardDismissTip()).Tooltip(m.ChoiceCardDismissTip())
				closeBtn.Children(func() {
					kit.AnimatedIconGroup("choice-close-ico-"+renderKey, icons.Close, 16, s.Color{}, reduced)
				})
				closeBtn.OnClick(func() {
					a.host.DismissChoiceCard(targetSessionID, persistKey)
					a.Signals.Notify(kit.DomainChat)
				})
			}
		})
	})
	return true
}

func (a *view) renderChoiceOptionButton(
	p theme.Palette,
	renderKey string,
	idx int,
	targetSessionID, cardKey string,
	it workflow.ChoiceItem,
	canSend bool,
) {
	attrs := []s.Attr{
		s.MinHeight(32), s.MaxWidth(s.Percent(100)), s.MinWidth(0),
		s.Padding(4, 12), s.Radius(p.RBtn),
		s.Align(s.Center), s.Justify(s.Start),
		theme.HoverAttr(p.Animating),
	}
	var fg s.Color
	weight := theme.WeightRegular
	if it.Recommended {
		// 对齐 Electron primary：bg-ink text-shell font-medium hover:opacity-90 disabled:opacity-40。
		fg, weight = p.Shell, theme.WeightMedium
		attrs = append(attrs, s.Background(p.Ink))
		if !canSend {
			attrs = append(attrs, s.Opacity(0.40))
		} else {
			attrs = append(attrs,
				s.Cursor(s.CursorPointer),
				s.Hover(s.Background(p.Ink.Mix(p.Shell, 0.10))),
				s.Pressed(s.Background(p.Ink.Mix(p.Shell, 0.18))),
			)
		}
	} else {
		// 对齐 Electron .plume-choice-plain：前景薄纱 5% / hover 10% / active 14%。
		fg = p.Ink
		attrs = append(attrs, s.Background(p.Ink.Alpha(0.05)))
		if !canSend {
			attrs = append(attrs, s.Opacity(0.45))
		} else {
			attrs = append(attrs,
				s.Cursor(s.CursorPointer),
				s.Hover(s.Background(p.Ink.Alpha(0.10))),
				s.Pressed(s.Background(p.Ink.Alpha(0.14))),
			)
		}
	}

	btn := ui.ButtonBase().Key(fmt.Sprintf("choice-opt-%s-%d", renderKey, idx)).Style(attrs...).
		Disabled(!canSend).Label(it.Label)
	btn.Children(func() {
		ui.Text(it.Label).Style(
			s.FontSize(theme.FontTitle), s.FontWeight(weight), s.LineHeight(1.5),
			s.TextColor(fg), s.TextAlign(s.Start), s.MinWidth(0), s.Shrink(1),
		)
	})
	if canSend {
		btn.OnClick(func() {
			// 先写入标签占位（StartedAt 保持 0），由 turnhost.SendChoiceCardMessageFor 校验通过后激活瞬时已选态；
			// 若校验失败则由 turnhost 清理并写入 ChoiceError，不干扰只做回调断言的单测桩。
			a.AgentRuntime.Workflow.PrimeChoicePickLabel(cardKey, it.Label)
			if a.host.SendChoiceCardMessageFor != nil {
				a.host.SendChoiceCardMessageFor(targetSessionID, cardKey, it.Send)
			} else if a.host.SendChoiceCardMessage != nil {
				a.host.SendChoiceCardMessage(cardKey, it.Send)
			}
			a.Signals.Notify(kit.DomainChat)
		})
	}
}

// resolveChoicePicking 维护点击后的瞬时已选过渡态，对齐 Electron SETTLE_MS(1000ms) 结算释放逻辑。
func (a *view) resolveChoicePicking(c *ui.Context, view *state.SessionView, cardKey string, cancelSettle *func()) string {
	pick, ok := a.AgentRuntime.Workflow.ChoicePicking[cardKey]
	if !ok || pick.StartedAt <= 0 {
		return ""
	}
	now := time.Now()
	if cur := activeUICtx(c); cur != nil {
		now = cur.Now()
	}
	nowMs := now.UnixMilli()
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
	}
	elapsed := nowMs - pick.SettleAt
	if elapsed >= choiceSettleMS {
		delete(a.AgentRuntime.Workflow.ChoicePicking, cardKey)
		return ""
	}
	if cur := activeUICtx(c); cur != nil {
		if *cancelSettle != nil {
			(*cancelSettle)()
		}
		wait := time.Duration(choiceSettleMS-elapsed) * time.Millisecond
		*cancelSettle = cur.After(wait, func() {
			*cancelSettle = nil
			a.Signals.Notify(kit.DomainChat)
		})
	}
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
