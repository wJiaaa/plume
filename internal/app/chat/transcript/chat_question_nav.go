// chat_question_nav.go 负责对话时间分割线与右侧历史提问快速跳转导航条。
package transcript

import (
	"fmt"
	"plume/internal/app/state/kit"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// buildConversationTime 对齐旧 Plume QuestionNav.tsx 的 ConversationTime：居中极淡时间分隔线。
func (a *view) buildConversationTime(c *ui.Context, at, now time.Time, p theme.Palette) {
	if at.IsZero() {
		return
	}
	m := locales.In(c.Locale())
	ui.Row(c).FillWidth().Padding(8, 0).Justify(ui.Center).Children(func() {
		ui.Text(c, FormatConversationTimeFor(m, at, now)).FontSize(12).TextColor(p.InkFaint).FontFeatures("tnum")
	})
}

// formatConversationTime 对齐旧 Plume conversationTime：「今天 14:28」「昨天 9:05」「3月2日 9:05」，非今年带年份。
func formatConversationTime(at, now time.Time) string {
	return FormatConversationTimeFor(locales.In(i18n.Locale()), at, now)
}

func FormatConversationTimeFor(m locales.Messages, at, now time.Time) string {
	if at.IsZero() {
		return ""
	}
	timePart := fmt.Sprintf("%d:%02d", at.Hour(), at.Minute())
	if kit.SameCalendarDay(at, now) {
		return m.ChatTimeToday(timePart)
	}
	if kit.SameCalendarDay(at, now.AddDate(0, 0, -1)) {
		return m.ChatTimeYesterday(timePart)
	}
	if at.Year() != now.Year() {
		return m.ChatDateWithYear(at, timePart)
	}
	return m.ChatDateThisYear(at, timePart)
}

type navQuestion struct {
	itemIdx int
	text    string
	answer  string
}

func collectNavQuestions(items []state.TranscriptItem, messages []*state.ChatMessage) []navQuestion {
	return collectNavQuestionsFor(locales.In(i18n.Locale()), items, messages)
}

func truncateUTF8Runes(s string, maxRunes int) string {
	if len(s) <= maxRunes {
		return s
	}
	n := 0
	for i := range s {
		if n == maxRunes {
			return s[:i]
		}
		n++
	}
	return s
}

func collectNavQuestionsFor(msgs locales.Messages, items []state.TranscriptItem, messages []*state.ChatMessage) []navQuestion {
	// 仅统计用户提问条目，不足 2 条时外层不展示导航，避免每次流式重绘都扫描和分配 map。
	userCount := 0
	for _, it := range items {
		if it.Kind == state.ItemUser && it.Msg != nil && !it.Msg.Steered {
			userCount++
		}
	}
	if userCount == 0 {
		return nil
	}
	// 按消息对象找到每条非插话用户提问后面的最后一段助手正文作为预览回答，仅对最终命中文本做零分配 UTF-8 截断。
	answerByUserID := make(map[int]string, userCount)
	lastUserID := 0
	for _, m := range messages {
		if m.Mine {
			if !m.Steered {
				lastUserID = m.Id
			}
			continue
		}
		if lastUserID != 0 {
			if t := strings.TrimSpace(m.Text); t != "" {
				answerByUserID[lastUserID] = t
			}
		}
	}

	out := make([]navQuestion, 0, userCount)
	for idx, it := range items {
		if it.Kind != state.ItemUser || it.Msg == nil || it.Msg.Steered {
			continue
		}
		text := kit.MessagePreviewFallback(it.Msg.SpokenText(), it.Msg.Images, it.Msg.FileRefs, msgs)
		ans := truncateUTF8Runes(answerByUserID[it.Msg.Id], 600)
		out = append(out, navQuestion{
			itemIdx: idx,
			text:    text,
			answer:  ans,
		})
	}
	return out
}

func questionWindowBounds(total, center int) (start, end int) {
	size := min(questionNavLimit, total)
	start = max(0, min(total-size, center-size/2))
	return start, start + size
}

// buildQuestionNav 对齐旧 Plume QuestionNav.tsx：
// - 位于对话列左侧（<520px 贴 0px，>=520px 距左 12px）、垂直居中、宽 28px；
// - 最多展示 15 道刻痕，悬停时呈放大镜波浪梯度（24 / 19 / 14 / 9 / 6px）平滑过渡；
// - 悬停刻痕时右侧浮出单问预览卡片（2 行问题 + 3 行回答摘要），点击立即跳转并收起预览。
func (a *view) buildQuestionNavFor(c *ui.Context, view *state.SessionView, cp *pane.ChatPane, items []state.TranscriptItem, paneW float32, p theme.Palette) {
	if cp != nil && cp.Mode == pane.ModeChild {
		return
	}
	userCount := 0
	for _, it := range items {
		if it.Kind == state.ItemUser && it.Msg != nil && !it.Msg.Steered {
			userCount++
			if userCount >= 2 {
				break
			}
		}
	}
	if userCount < 2 {
		return
	}
	m := locales.In(c.Locale())
	questions := collectNavQuestionsFor(m, items, view.Messages)
	if len(questions) < 2 {
		return
	}
	vp := a.TranscriptViewportFor(cp, view)
	firstVis, _ := vp.ListState.Visible()
	activePos := 0
	for i, q := range questions {
		if q.itemIdx <= firstVis {
			activePos = i
		} else {
			break
		}
	}
	if vp.QnavLastCount != len(questions) {
		vp.QnavLastCount = len(questions)
		if !vp.QnavEngaged {
			vp.QnavCenter = activePos
		}
	}
	if !vp.QnavEngaged {
		vp.QnavCenter = activePos
	}
	start, end := questionWindowBounds(len(questions), vp.QnavCenter)

	left := float32(0)
	if paneW >= 520 {
		left = 12
	}
	nav := ui.Box(paneKey(cp, c, "question-nav-rail")).Absolute().Left(left).Top(12).Bottom(12).
		Width(28).Justify(ui.Center).PassThrough().ZIndex(20).Role(ui.RoleGroup).Label(m.ChatQuestionNavLabel())

	nav.Children(func() {
		rail := ui.Column(paneKey(cp, c, "qnav-rail")).FillWidth().AlignItems(ui.Start)
		railHovered := rail.Hovered()
		railFocus := rail.FocusWithin()
		if !railFocus {
			vp.QnavKeyboard = false
		}
		keyboardActive := vp.QnavKeyboard && railFocus
		// 对齐极简参考图：问题导航条默认隐形，仅鼠标靠近左缘热区或键盘聚焦时平滑淡入，不干扰对话流视野。
		anim.AnimatePoseOrInstant(rail, anim.FadeRevealPose(railHovered || keyboardActive), anim.HoverFadeAnimation(), a.ReduceMotion(c))
		prevHovered := vp.QnavHovered
		prevDismissed := vp.QnavDismissed
		if !railHovered && !keyboardActive {
			vp.QnavEngaged = false
			vp.QnavHovered = -1
			vp.QnavDismissed = false
		}

		// 键盘导航与窗口上下翻动。
		if rail.Shortcut(0, ui.KeyUp) {
			next := max(0, max(vp.QnavHovered, vp.QnavCenter)-1)
			vp.QnavKeyboard = true
			keyboardActive = true
			vp.QnavEngaged = true
			vp.QnavHovered = next
			vp.QnavCenter = next
			vp.QnavDismissed = false
			vp.Returning = false
			vp.ListState.HoldPlace()
			vp.ListState.ScrollTo(questions[next].itemIdx, ui.Start)
		}
		if rail.Shortcut(0, ui.KeyDown) {
			next := min(len(questions)-1, max(0, vp.QnavHovered)+1)
			vp.QnavKeyboard = true
			keyboardActive = true
			vp.QnavEngaged = true
			vp.QnavHovered = next
			vp.QnavCenter = next
			vp.QnavDismissed = false
			vp.Returning = false
			vp.ListState.HoldPlace()
			vp.ListState.ScrollTo(questions[next].itemIdx, ui.Start)
		}

		hoveredThisFrame := -1
		rail.Children(func() {
			if start > 0 && (railHovered || keyboardActive) {
				upBtn := ui.ButtonBase(paneKey(cp, c, "qnav-prev-win")).Size(28, 14).Padding(0, 0, 0, 6).
					AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(m.ChatQuestionNavEarlier())
				upBtn.Children(func() {
					ui.Icon(c, icons.ChevronUp).Size(10, 10).TextColor(p.InkFaint)
				})
				upBtn.OnClick(func() {
					vp.QnavEngaged = true
					vp.QnavCenter = max(0, vp.QnavCenter-3)
				})
			}

			for slot := 0; slot < end-start; slot++ {
				at := start + slot
				q := questions[at]
				btn := ui.ButtonBase(paneKey(cp, c, fmt.Sprintf("qnav-mark-%d", q.itemIdx))).Size(28, 12).
					Padding(0, 0, 0, 6).AlignItems(ui.Center).Cursor(ui.CursorPointer).
					Label(m.ChatQuestionNavJump(at+1, q.text))
				if btn.Hovered() {
					hoveredThisFrame = at
				}

				dist := 5
				if vp.QnavHovered >= 0 {
					dist = at - vp.QnavHovered
					if dist < 0 {
						dist = -dist
					}
				}
				targetW := float32(6)
				if dist < 4 {
					targetW = float32(24 - dist*5)
				} else if vp.QnavHovered < 0 && at == activePos {
					targetW = 12
				}
				barCol := p.InkFaint.Alpha(0.40)
				if dist == 0 {
					barCol = p.Ink
				} else if at == activePos {
					barCol = p.InkMuted
				}

				btn.Children(func() {
					navAnim := ui.Animation{Duration: 150 * time.Millisecond, Ease: anim.EasePlumeOut}
					bar := ui.Box(paneKey(cp, c, fmt.Sprintf("qnav-bar-%d", q.itemIdx))).Height(2).Radius(1).Background(barCol)
					w := anim.AnimateToOrJump(bar, "qnav-w", targetW, navAnim, a.ReduceMotion(c) || vp.QnavDismissed)
					bar.Width(w)
				})
				targetItemIdx := q.itemIdx
				btn.OnClick(func() {
					vp.QnavKeyboard = false
					vp.QnavEngaged = true
					vp.QnavDismissed = true
					vp.Returning = false
					vp.ListState.HoldPlace()
					vp.ListState.ScrollTo(targetItemIdx, ui.Start)
				})
			}

			if end < len(questions) && (railHovered || keyboardActive) {
				dnBtn := ui.ButtonBase(paneKey(cp, c, "qnav-next-win")).Size(28, 14).Padding(0, 0, 0, 6).
					AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(m.ChatQuestionNavLater())
				dnBtn.Children(func() {
					ui.Icon(c, icons.ChevronDown).Size(10, 10).TextColor(p.InkFaint)
				})
				dnBtn.OnClick(func() {
					vp.QnavEngaged = true
					vp.QnavCenter = min(len(questions)-1, vp.QnavCenter+3)
				})
			}

			if hoveredThisFrame >= 0 {
				vp.QnavKeyboard = false
				if hoveredThisFrame != vp.QnavHovered {
					vp.QnavDismissed = false
				}
				vp.QnavEngaged = true
				vp.QnavHovered = hoveredThisFrame
			} else if !railHovered && !keyboardActive {
				vp.QnavHovered = -1
			}
			if vp.QnavHovered != prevHovered || vp.QnavDismissed != prevDismissed {
				c.AnimationFrame()
			}

			// 悬停某道刻痕时在右侧浮出单问预览卡片（对齐 .plume-question-preview）。
			if vp.QnavHovered >= start && vp.QnavHovered < end && !vp.QnavDismissed {
				pq := questions[vp.QnavHovered]
				slot := vp.QnavHovered - start
				previewY := max(float32(-24), min(float32((end-start)*12-80), float32(slot*12-24)))
				cardW := min(float32(320), max(float32(180), paneW-60))
				card := ui.Column(paneKey(cp, c, "qnav-preview")).Absolute().Left(36).Top(previewY).Width(cardW).
					Padding(12).Gap(4).Radius(p.RCard).Background(p.Float).Border(1, p.Line).
					IgnoreInput(true).ZIndex(30)
				p.Motion(card, motion.Popover())
				kit.ApplyDialogShadow(card, p)
				card.Children(func() {
					ui.Text(c, pq.text).FontSize(13.5).FontWeight(500).LineHeight(1.45).TextColor(p.Ink).MaxLines(2)
					if excerpt := markdownExcerpt(pq.answer); excerpt != "" {
						ui.Text(c, excerpt).FontSize(13).LineHeight(1.5).TextColor(p.InkMuted).MaxLines(3)
					}
				})
			}
		})
	})
}

// markdownExcerpt 剥离常见 Markdown 语法符号，供左侧问题导航预览卡显示干净的回答前几行（对齐旧 Plume markdownExcerpt）。
func markdownExcerpt(src string) string {
	if src == "" {
		return ""
	}
	var out []string
	inFence := false
	for _, rawLine := range strings.Split(src, "\n") {
		line := strings.TrimSpace(rawLine)
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			inFence = !inFence
			continue
		}
		if line == "" || inFence {
			continue
		}
		// 跳过 Markdown 表格分隔线（如 | --- | --- |）并把表格单元格竖线转为空格。
		if strings.HasPrefix(line, "|") {
			trimmedCols := strings.Trim(line, "|:- \t")
			if trimmedCols == "" {
				continue
			}
			line = strings.Join(strings.Fields(strings.ReplaceAll(line, "|", " ")), " ")
		}
		for strings.HasPrefix(line, "#") || strings.HasPrefix(line, ">") {
			line = strings.TrimSpace(line[1:])
		}
		for _, prefix := range []string{"- [ ] ", "- [x] ", "- [X] ", "- ", "* ", "+ "} {
			if strings.HasPrefix(line, prefix) {
				line = strings.TrimSpace(line[len(prefix):])
				break
			}
		}
		line = strings.NewReplacer("**", "", "__", "", "~~", "", "`", "").Replace(line)
		line = strings.TrimSpace(line)
		if line != "" {
			out = append(out, line)
			if len(out) >= 4 {
				break
			}
		}
	}
	return strings.Join(out, " ")
}
