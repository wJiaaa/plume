// group_process.go 渲染群对话右侧按需打开的完整过程侧栏：某位成员这次回复所在会话的只读全过程，
// 等你确认的操作也在这里处理；平时不占位置，从消息流里的回复或正在回复的那一行点开。
package bots

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

const (
	processSheetWidth = 440
	processAvatarSize = 20
)

// sheetShown 报告完整过程侧栏此刻是否打开：只在对话页、且点开了某次回复时显示。
func (p *pageCtrl) sheetShown(c *groupConv) bool {
	return p.ws.tab.Get() == tabChat && c.detail.Get() != 0
}

// buildProcessSheet 渲染侧栏外框：宽屏时贴在消息右边，窄屏时占满主区；换看另一次回复时整栏重建。
func (p *pageCtrl) buildProcessSheet(c *groupConv) {
	r := theme.Reader()
	ui.Column().Key("bots-process-"+c.gid).Style(
		s.Height(s.Fill), s.MinHeight(0), s.NoShrink(true), s.BorderWidth(0, 0, 0, 1),
		// 打开、关闭时沿横向展开 / 折叠，从右侧滑出。
		theme.MotionAttr(motion.CollapseSpec()),
		s.Dynamic(func() s.Attr {
			if p.narrow() {
				return s.Of(s.Width(s.Fill), s.Grow(1))
			}
			return s.Width(processSheetWidth)
		}),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.BorderColor(cur.LineSoft), s.Background(cur.Sidebar))
		}),
	).Children(func() {
		ui.DynamicOn(c.detail.Get, func(jobID int64) {
			if jobID != 0 {
				p.buildProcess(c, jobID)
			}
		})
	})
}

// buildProcess 是侧栏内容：顶栏写明是谁的回复、出错或停止时标一个词，右边关闭；下面是该成员会话的只读全过程。
func (p *pageCtrl) buildProcess(c *groupConv, jobID int64) {
	r := theme.Reader()
	ws, deps, gid := p.ws, p.deps, c.gid
	j := ui.Untrack(func() replyJob { return c.job(jobID) })
	ui.Row().Key("bots-process-hdr-"+gid).Style(
		s.Width(s.Fill), s.Height(40), s.NoShrink(true), s.Padding(0, theme.Space6, 0, theme.Space16),
		s.Align(s.Center), s.Gap(theme.Space8), s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })),
	).Children(func() {
		buildAvatar("bots-process-av-"+gid, deps, func() string { return ws.readRecord(j.BotID).Avatar }, processAvatarSize)
		ui.Text(func() string { return locales.BotsFlowDetail(ws.botName(j.BotID)) }).Style(
			s.FontSize(theme.FontControl), s.FontWeight(theme.WeightSemibold), s.Grow(1), s.MinWidth(0), s.SingleLine(true),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
		)
		ui.DynamicOn(func() string { return c.job(jobID).State }, func(state string) { buildJobState(r, state) })
		action.IconButton(action.IconSpec{
			Key: "bots-process-close-" + gid, Icon: icons.Close, Label: locales.ExtClose, Size: 26, IconSize: 14,
			OnClick: func() { c.detail.Set(0) },
		})
	})
	ui.Column().Key("bots-process-body-"+gid).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
		if j.ID == 0 || j.SessionID == "" || deps.Chat == nil {
			p.buildChatUnavailable()
			return
		}
		deps.Chat(chatSpec{SessionID: j.SessionID, ReadOnly: true, Unavailable: p.buildChatUnavailable})
	})
}

// buildJobState 只给排队、停止和出错写一个词；回复中和已回复不标，下面的过程已经说明了。
func buildJobState(r ui.Reader[theme.Palette], state string) {
	label := map[string]func() string{
		jobQueued: locales.BotsJobQueued, jobStopped: locales.BotsJobStopped, jobFailed: locales.BotsJobFailed,
	}[state]
	if label == nil {
		return
	}
	ui.Text(label).Style(
		s.FontSize(theme.FontLabel), s.SingleLine(true), s.NoShrink(true),
		s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color {
			if state == jobFailed {
				return cur.Danger
			}
			return cur.InkFaint
		})),
	)
}

// job 按 ID 在全部轮次里找一次回复；找不到返回零值。
func (c *groupConv) job(id int64) replyJob {
	_ = c.rev.Get()
	for _, rd := range c.rounds {
		if i := slices.IndexFunc(rd.Jobs, func(j replyJob) bool { return j.ID == id }); i >= 0 {
			return rd.Jobs[i]
		}
	}
	return replyJob{}
}

// replyJobFor 找写下这条回复（或失败说明）的那次回复；找不到返回零值。
func (c *groupConv) replyJobFor(seq int64) replyJob {
	_ = c.rev.Get()
	for _, rd := range c.rounds {
		if i := slices.IndexFunc(rd.Jobs, func(j replyJob) bool { return j.ReplySeq == seq }); i >= 0 {
			return rd.Jobs[i]
		}
	}
	return replyJob{}
}
