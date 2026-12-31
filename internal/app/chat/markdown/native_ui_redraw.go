// native_ui_redraw.go 让同一轮里重写好的界面内容回到写错那块的原位置：写好之前旧内容照常显示，重写稿自己不再另占一块地方。
package markdown

import (
	"regexp"
	"strings"

	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/ui/engines/nativeui"
)

type blockRef struct {
	msgID int
	line  int
}

// blockSlot 是读者看到的一个位置：home 是最初写在这里的那块，last 与 body 是目前最新的一版内容。
type blockSlot struct {
	home, last blockRef
	body       string
	wrong      bool // 仍有问题，等下一步回复更正
}

// partialUIFence 匹配正文末尾还没写全的 ```ui 开头，避免它先被当成普通代码块闪一下。
var partialUIFence = regexp.MustCompile("(?:^|\n)[`~]{1,3}(?:u|ui)?[ \t]*$")

// redrawSlots 依次看同一轮的各步回复，返回全部位置，以及下一步回复要对应的那一批。
func redrawSlots(steps []*statetranscript.ChatMessage) (all, latest []*blockSlot) {
	for _, m := range steps {
		blocks := replyUIBlocks(m)
		if len(blocks) == 0 {
			continue
		}
		// 只有自然写完的回复才会被退回更正；接着调用工具或中断的不会。
		settled := m.Done && len(m.ToolCalls) == 0 && !m.Stopped && m.Failed == ""
		wait := awaitingRedraw(latest, len(blocks))
		next := make([]*blockSlot, 0, len(blocks)+len(wait))
		for i, b := range blocks {
			ref := blockRef{msgID: m.Id, line: b.Line}
			switch {
			case i >= len(wait):
				slot := &blockSlot{home: ref, last: ref, body: b.Body, wrong: settled && len(b.Problems) > 0}
				all, next = append(all, slot), append(next, slot)
				continue
			case m.Done && b.Draws:
				wait[i].last, wait[i].body, wait[i].wrong = ref, b.Body, settled && len(b.Problems) > 0
			}
			next = append(next, wait[i])
		}
		latest = append(next, wait[min(len(blocks), len(wait)):]...)
	}
	return all, latest
}

// awaitingRedraw 返回下一步回复里的 n 块内容依次对应哪些旧位置：通常只重写写错的，整条重发时逐块对应。
func awaitingRedraw(latest []*blockSlot, n int) []*blockSlot {
	var wrong []*blockSlot
	for _, slot := range latest {
		if slot.wrong {
			wrong = append(wrong, slot)
		}
	}
	if len(wrong) > 0 && n == len(latest) {
		return latest
	}
	return wrong
}

func replyUIBlocks(m *statetranscript.ChatMessage) []nativeui.MarkdownBlock {
	if m == nil || m.Mine || !strings.Contains(m.Text, "ui") || !strings.Contains(m.Text, "```") && !strings.Contains(m.Text, "~~~") {
		return nil
	}
	if !m.Done {
		return nativeui.MarkdownBlocks(m.Text, false)
	}
	if m.UIBlocksText != m.Text {
		m.UIBlocks, m.UIBlocksText = nativeui.MarkdownBlocks(m.Text, true), m.Text
	}
	return m.UIBlocks
}

// turnReplies 返回 m 所在的一段连续回复，以及 m 在其中的位置；找不到时返回 -1。
func turnReplies(messages []*statetranscript.ChatMessage, m *statetranscript.ChatMessage) ([]*statetranscript.ChatMessage, int) {
	at := len(messages) - 1
	for at >= 0 && messages[at] != m {
		at--
	}
	if at < 0 {
		return nil, -1
	}
	isReply := func(i int) bool { return messages[i] != nil && !messages[i].Mine }
	start, end := at, at+1
	for start > 0 && isReply(start-1) {
		start--
	}
	for end < len(messages) && isReply(end) {
		end++
	}
	return messages[start:end], at - start
}

// StripRedraws 从一条回复的正文里去掉用来更正前面内容的界面块，它们画在写错那块的原位置。
func StripRedraws(messages []*statetranscript.ChatMessage, m *statetranscript.ChatMessage, text string) string {
	steps, at := turnReplies(messages, m)
	if at <= 0 {
		return text
	}
	_, latest := redrawSlots(steps[:at])
	if len(awaitingRedraw(latest, 0)) == 0 {
		return text
	}
	moved := len(awaitingRedraw(latest, len(nativeui.MarkdownBlocks(text, false))))
	out := nativeui.RewriteUIBlocks(text, func(int, string, bool) (string, bool) {
		moved--
		return "", moved >= 0
	})
	if !m.Done {
		out = partialUIFence.ReplaceAllString(out, "")
	}
	return out
}

// latestDraw 返回 own 这个位置此刻该画的内容：写错的内容由后面的回复重写好以后换成新的，在那之前继续画旧的。
func (b *nativeBlock) latestDraw(own blockSlot) blockSlot {
	sv := b.view.resolveSessionView(b.sessionID)
	if sig := b.view.app.ViewSignal(b.sid, sv); sig != nil {
		_ = sig.WatchMessages()
	}
	if sv == nil {
		return own
	}
	steps, at := turnReplies(sv.Messages, findOwnerMessage(sv, own.home.msgID))
	if at < 0 || at == len(steps)-1 {
		return own
	}
	all, _ := redrawSlots(steps)
	for _, slot := range all {
		if slot.home == own.home && slot.last != own.home {
			own.last, own.body = slot.last, slot.body
		}
	}
	return own
}

// redrawing 报告内容画不出来、而这一轮回复还没结束：模型多半正在重写，先保持生成中的样子，不露出降级文字。
func (b *nativeBlock) redrawing() bool {
	sv, owner, _ := b.current()
	if sv == nil {
		return false
	}
	if sig := b.view.app.ViewSignal(b.sid, sv); sig != nil {
		_, _ = sig.WatchMessages(), sig.WatchRunning()
	}
	steps, at := turnReplies(sv.Messages, owner)
	return sv.Cancel != nil && at >= 0 && steps[len(steps)-1] == sv.Messages[len(sv.Messages)-1] && !nativeui.CanDraw(b.code())
}

// canRedraw 报告画不出来的内容此刻能否请模型重画：只在最后一段回复里提供，后面已经聊了别的就不再打扰。
func (b *nativeBlock) canRedraw() bool {
	if !b.meta().canSend {
		return false
	}
	sv, owner, _ := b.current()
	if sv == nil {
		return false
	}
	if sig := b.view.app.ViewSignal(b.sid, sv); sig != nil {
		_ = sig.WatchMessages()
	}
	steps, at := turnReplies(sv.Messages, owner)
	return at >= 0 && steps[len(steps)-1] == sv.Messages[len(sv.Messages)-1]
}
