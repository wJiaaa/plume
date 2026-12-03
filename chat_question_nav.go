// chat_question_nav.go 负责对话时间分割线与右侧历史提问快速跳转导航条。
package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/locales"
)

// buildConversationTime 对齐旧 Plume QuestionNav.tsx 的 ConversationTime：居中极淡时间分隔线。
func (a *app) buildConversationTime(c *ui.Context, at, now time.Time, p palette) {
	if at.IsZero() {
		return
	}
	m := locales.In(c.Locale())
	ui.Row(c).FillWidth().Padding(8, 0).Justify(ui.Center).Children(func() {
		ui.Text(c, formatConversationTimeFor(m, at, now)).FontSize(12).TextColor(p.inkFaint).FontFeatures("tnum")
	})
}

// formatConversationTime 对齐旧 Plume conversationTime：「今天 14:28」「昨天 9:05」「3月2日 9:05」，非今年带年份。
func formatConversationTime(at, now time.Time) string {
	return formatConversationTimeFor(locales.In(i18n.Locale()), at, now)
}

func formatConversationTimeFor(m locales.Messages, at, now time.Time) string {
	if at.IsZero() {
		return ""
	}
	timePart := fmt.Sprintf("%d:%02d", at.Hour(), at.Minute())
	if sameCalendarDay(at, now) {
		return m.ChatTimeToday(timePart)
	}
	if sameCalendarDay(at, now.AddDate(0, 0, -1)) {
		return m.ChatTimeYesterday(timePart)
	}
	if at.Year() != now.Year() {
		return m.ChatDateWithYear(at, timePart)
	}
	return m.ChatDateThisYear(at, timePart)
}

func sessionAgeIfValid(m locales.Messages, unixMs int64, now time.Time) string {
	if unixMs <= 0 {
		return ""
	}
	return sessionAgeFor(m, time.UnixMilli(unixMs), now)
}

type navQuestion struct {
	itemIdx int
	text    string
	answer  string
}

func collectNavQuestions(items []transcriptItem, messages []*chatMessage) []navQuestion {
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

func collectNavQuestionsFor(msgs locales.Messages, items []transcriptItem, messages []*chatMessage) []navQuestion {
	// 仅统计用户提问条目，不足 2 条时外层不展示导航，避免每次流式重绘都扫描和分配 map。
	userCount := 0
	for _, it := range items {
		if it.kind == itemUser && it.msg != nil {
			userCount++
		}
	}
	if userCount == 0 {
		return nil
	}
	// 按消息对象找到每条用户提问后面的最后一段助手正文作为预览回答，仅对最终命中文本做零分配 UTF-8 截断。
	answerByUserID := make(map[int]string, userCount)
	lastUserID := 0
	for _, m := range messages {
		if m.mine {
			lastUserID = m.id
			continue
		}
		if lastUserID != 0 {
			if t := strings.TrimSpace(m.text); t != "" {
				answerByUserID[lastUserID] = t
			}
		}
	}

	out := make([]navQuestion, 0, userCount)
	for idx, it := range items {
		if it.kind != itemUser || it.msg == nil {
			continue
		}
		text := strings.TrimSpace(it.msg.text)
		if text == "" && len(it.msg.images) > 0 {
			text = msgs.ChatImageMessageFallback()
		}
		ans := truncateUTF8Runes(answerByUserID[it.msg.id], 600)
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
func (a *app) buildQuestionNav(c *ui.Context, view *sessionView, items []transcriptItem, paneW float32, p palette) {
	userCount := 0
	for _, it := range items {
		if it.kind == itemUser && it.msg != nil {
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
	questions := collectNavQuestionsFor(m, items, view.messages)
	if len(questions) < 2 {
		return
	}
	firstVis, _ := view.listState.Visible()
	activePos := 0
	for i, q := range questions {
		if q.itemIdx <= firstVis {
			activePos = i
		} else {
			break
		}
	}
	if view.qnavLastCount != len(questions) {
		view.qnavLastCount = len(questions)
		if !view.qnavEngaged {
			view.qnavCenter = activePos
		}
	}
	if !view.qnavEngaged {
		view.qnavCenter = activePos
	}
	start, end := questionWindowBounds(len(questions), view.qnavCenter)

	left := float32(0)
	if paneW >= 520 {
		left = 12
	}
	nav := ui.Box(c.Key("question-nav-rail")).Absolute().Left(left).Top(12).Bottom(12).
		Width(28).Justify(ui.Center).PassThrough().ZIndex(20).Role(ui.RoleGroup).Label(m.ChatQuestionNavLabel())

	nav.Children(func() {
		rail := ui.Column(c.Key("qnav-rail")).FillWidth().AlignItems(ui.Start)
		railHovered := rail.Hovered()
		railFocus := rail.FocusWithin()
		if !railFocus {
			view.qnavKeyboard = false
		}
		keyboardActive := view.qnavKeyboard && railFocus
		prevHovered := view.qnavHovered
		prevDismissed := view.qnavDismissed
		if !railHovered && !keyboardActive {
			view.qnavEngaged = false
			view.qnavHovered = -1
			view.qnavDismissed = false
		}

		// 键盘导航与窗口上下翻动。
		if rail.Shortcut(0, ui.KeyUp) {
			next := max(0, max(view.qnavHovered, view.qnavCenter)-1)
			view.qnavKeyboard = true
			keyboardActive = true
			view.qnavEngaged = true
			view.qnavHovered = next
			view.qnavCenter = next
			view.qnavDismissed = false
			view.returning = false
			view.listState.HoldPlace()
			view.listState.ScrollTo(questions[next].itemIdx, ui.Start)
		}
		if rail.Shortcut(0, ui.KeyDown) {
			next := min(len(questions)-1, max(0, view.qnavHovered)+1)
			view.qnavKeyboard = true
			keyboardActive = true
			view.qnavEngaged = true
			view.qnavHovered = next
			view.qnavCenter = next
			view.qnavDismissed = false
			view.returning = false
			view.listState.HoldPlace()
			view.listState.ScrollTo(questions[next].itemIdx, ui.Start)
		}

		hoveredThisFrame := -1
		rail.Children(func() {
			if start > 0 && (railHovered || keyboardActive) {
				upBtn := ui.ButtonBase(c.Key("qnav-prev-win")).Size(28, 14).Padding(0, 0, 0, 6).
					AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(m.ChatQuestionNavEarlier())
				upBtn.Children(func() {
					ui.Icon(c, iconChevronUp).Size(10, 10).TextColor(p.inkFaint)
				})
				upBtn.OnClick(func() {
					view.qnavEngaged = true
					view.qnavCenter = max(0, view.qnavCenter-3)
				})
			}

			for slot := 0; slot < end-start; slot++ {
				at := start + slot
				q := questions[at]
				btn := ui.ButtonBase(c.Key(fmt.Sprintf("qnav-mark-%d", q.itemIdx))).Size(28, 12).
					Padding(0, 0, 0, 6).AlignItems(ui.Center).Cursor(ui.CursorPointer).
					Label(m.ChatQuestionNavJump(at+1, q.text))
				if btn.Hovered() {
					hoveredThisFrame = at
				}

				dist := 5
				if view.qnavHovered >= 0 {
					dist = at - view.qnavHovered
					if dist < 0 {
						dist = -dist
					}
				}
				targetW := float32(6)
				if dist < 4 {
					targetW = float32(24 - dist*5)
				} else if view.qnavHovered < 0 && at == activePos {
					targetW = 12
				}
				barCol := p.inkFaint.Alpha(0.40)
				if dist == 0 {
					barCol = p.ink
				} else if at == activePos {
					barCol = p.inkMuted
				}

				btn.Children(func() {
					anim := ui.Animation{Duration: 150 * time.Millisecond, Ease: easePlumeOut}
					bar := ui.Box(c.Key(fmt.Sprintf("qnav-bar-%d", q.itemIdx))).Height(2).Radius(1).Background(barCol)
					w := animateToOrJump(bar, "qnav-w", targetW, anim, a.reduceMotion(c) || view.qnavDismissed)
					bar.Width(w)
				})
				targetItemIdx := q.itemIdx
				btn.OnClick(func() {
					view.qnavKeyboard = false
					view.qnavEngaged = true
					view.qnavDismissed = true
					view.returning = false
					view.listState.HoldPlace()
					view.listState.ScrollTo(targetItemIdx, ui.Start)
				})
			}

			if end < len(questions) && (railHovered || keyboardActive) {
				dnBtn := ui.ButtonBase(c.Key("qnav-next-win")).Size(28, 14).Padding(0, 0, 0, 6).
					AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(m.ChatQuestionNavLater())
				dnBtn.Children(func() {
					ui.Icon(c, iconChevronDown).Size(10, 10).TextColor(p.inkFaint)
				})
				dnBtn.OnClick(func() {
					view.qnavEngaged = true
					view.qnavCenter = min(len(questions)-1, view.qnavCenter+3)
				})
			}

			if hoveredThisFrame >= 0 {
				view.qnavKeyboard = false
				if hoveredThisFrame != view.qnavHovered {
					view.qnavDismissed = false
				}
				view.qnavEngaged = true
				view.qnavHovered = hoveredThisFrame
			} else if !railHovered && !keyboardActive {
				view.qnavHovered = -1
			}
			if view.qnavHovered != prevHovered || view.qnavDismissed != prevDismissed {
				c.AnimationFrame()
			}

			// 悬停某道刻痕时在右侧浮出单问预览卡片（对齐 .plume-question-preview）。
			if view.qnavHovered >= start && view.qnavHovered < end && !view.qnavDismissed {
				pq := questions[view.qnavHovered]
				slot := view.qnavHovered - start
				previewY := max(float32(-24), min(float32((end-start)*12-80), float32(slot*12-24)))
				cardW := min(float32(320), max(float32(180), paneW-60))
				card := ui.Column(c.Key("qnav-preview")).Absolute().Left(36).Top(previewY).Width(cardW).
					Padding(12).Gap(4).Radius(p.rCard).Background(p.float).Border(1, p.line).
					IgnoreInput(true).ZIndex(30)
				p.motion(card, motion.Popover())
				a.applyDialogShadow(card, p)
				card.Children(func() {
					ui.Text(c, pq.text).FontSize(13.5).FontWeight(500).LineHeight(1.45).TextColor(p.ink).MaxLines(2)
					if excerpt := markdownExcerpt(pq.answer); excerpt != "" {
						ui.Text(c, excerpt).FontSize(13).LineHeight(1.5).TextColor(p.inkMuted).MaxLines(3)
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
