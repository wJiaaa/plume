// chat_tools_swap.go 把工具组标题、工具行的说法画成一格会换句的文字（对齐旧 Plume ToolGroup 的 SwapText + LabelWords + Marks）。
package tools

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// toolMarks 是句尾的记号：失败、人按的停、取消，和改了几行。
type toolMarks struct {
	status         string
	added, removed int
}

// toolMarkSpans 对齐旧 Marks：和标签同字号，每个记号左边空 6px（.tool-mark），−N 紧跟 +N 时只空 4px（ml-1）；
// 行数用界面字体的等宽数字（.tool-count），不用等宽字体。
func toolMarkSpans(m locales.Messages, marks toolMarks, fontSize float32, p theme.Palette) []ui.Span {
	var spans []ui.Span
	switch marks.status {
	case "failed":
		spans = append(spans, ui.Span{Text: m.ToolStatusFailed(), Size: fontSize, Color: p.Danger, PaddingStart: 6})
	case "stopped":
		spans = append(spans, ui.Span{Text: m.ToolStatusStopped(), Size: fontSize, Color: p.InkFaint, PaddingStart: 6})
	case "denied":
		spans = append(spans, ui.Span{Text: m.ToolStatusCanceled(), Size: fontSize, Color: p.InkFaint, PaddingStart: 6})
	case "unanswered":
		unansweredText := "没人回答"
		if strings.EqualFold(strings.TrimSpace(m.ToolStatusUnanswered()), "unanswered") {
			unansweredText = "No answer"
		}
		spans = append(spans, ui.Span{Text: unansweredText, Size: fontSize, Color: p.InkFaint, PaddingStart: 6})
	}
	if marks.added > 0 {
		spans = append(spans, ui.Span{Text: "+" + strconv.Itoa(marks.added), Size: fontSize, Color: p.Ok, Features: "tnum", PaddingStart: 6})
	}
	if marks.removed > 0 {
		gap := float32(6)
		if marks.added > 0 {
			gap = 4
		}
		spans = append(spans, ui.Span{Text: "−" + strconv.Itoa(marks.removed), Size: fontSize, Color: p.Danger, Features: "tnum", PaddingStart: gap})
	}
	return spans
}

// toolLabelSpans 对齐旧 LabelWords：动词、点名的对象、附注连成一句行内文字，中间是空格，附注同字号淡一档。
func toolLabelSpans(lbl ToolCallLabel, verbCol, subjectCol, noteCol ui.Color, fontSize float32) []ui.Span {
	spans := make([]ui.Span, 0, 3)
	if lbl.Verb != "" {
		spans = append(spans, ui.Span{Text: lbl.Verb, Size: fontSize, Color: verbCol, Features: "tnum"})
	}
	if lbl.Subject != "" {
		spans = append(spans, ui.Span{Text: " " + lbl.Subject, Size: fontSize, Color: subjectCol, Features: "tnum"})
	}
	if lbl.Note != "" {
		spans = append(spans, ui.Span{Text: " " + lbl.Note, Size: fontSize, Color: noteCol, Features: "tnum"})
	}
	return spans
}

// toolWordsSwap 画工具标题或工具行的那句话。swapKey 换了才交叉淡入淡出（跑着→跑完、说明晚到），
// 同一 swapKey 里字变长（参数流进来、汇总的数在长）只缓宽度。glide 时整句扫光（点名的对象和附注跟着一起扫，
// 对齐 .plume-glide .tool-label-subject 透明），句尾记号保持各自的颜色画在后面。
func toolWordsSwap(c *ui.Context, key, swapKey, plain string, glide bool, words, marks []ui.Span, fontSize float32, fadeBg ui.Color, p theme.Palette, reduced bool) {
	var width, height float32
	if glide {
		width, height = c.MeasureText(0, ui.Span{Text: plain, Size: fontSize, Features: "tnum"})
		if len(marks) > 0 {
			markW, _ := c.MeasureText(0, marks...)
			width += markW
		}
	} else {
		all := make([]ui.Span, 0, len(words)+len(marks))
		all = append(append(all, words...), marks...)
		words = all
		width, height = c.MeasureText(0, words...)
	}
	draw := func(moving bool) {
		if glide {
			anim.PlumeGlideText(c, plain, fontSize, p.InkFaint, p.Ink, reduced)
			if len(marks) > 0 {
				ui.RichText(c, marks...).NoWrap().Shrink(0)
			}
			return
		}
		text := ui.RichText(c, words...)
		if moving {
			text.NoWrap()
		} else {
			text.SingleLine().Shrink(1).MinWidth(0)
		}
	}
	anim.PlumeSwapContent(c, key, swapKey, width, max(height, fontSize*1.45), anim.SwapStyleSwap, fadeBg, reduced, draw)
}

// toolSwapKey 对齐旧 ToolGroup 的 swapKey：跑着还是跑完、有没有说明，三者之一变了才算换了一句。
func toolSwapKey(prefix string, live bool, lbl ToolCallLabel) string {
	key := prefix + ":done"
	if live {
		key = prefix + ":now"
	}
	if lbl.Note != "" {
		key += ":note"
	}
	return key
}

func (a *view) activeBgJobForCall(sessionID string, tc *state.ToolCallEntry) (bgjobs.JobSnapshot, bool) {
	snap, ok := a.bgJobSnapshotForCall(sessionID, tc)
	if !ok || (snap.Status != bgjobs.StatusRunning && snap.Status != bgjobs.StatusStopping) {
		return bgjobs.JobSnapshot{}, false
	}
	return snap, true
}

func (a *view) bgJobSnapshotForCall(sessionID string, tc *state.ToolCallEntry) (bgjobs.JobSnapshot, bool) {
	if tc == nil || !tc.Done || (a.RT == nil || a.RT.BgJobs == nil) {
		return bgjobs.JobSnapshot{}, false
	}
	if tc.Name == "bash" || tc.Name == "monitor" {
		if snap, ok := a.RT.BgJobs.JobByToolCall(sessionID, tc.Id); ok {
			return snap, true
		}
	}
	if tc.Name == "bash_output" {
		jobID := strings.TrimSpace(ExtractToolJSONString(tc.Details, "jobId"))
		if jobID == "" {
			jobID = strings.TrimSpace(ExtractToolJSONString(tc.EffectiveInput(), "job_id"))
		}
		if jobID != "" {
			for _, snap := range a.RT.BgJobs.List(sessionID) {
				if snap.ID == jobID {
					return snap, true
				}
			}
		}
	}
	return bgjobs.JobSnapshot{}, false
}

// effectiveToolCallStatus 计算工具调用最终展示状态标记（补齐 monitor / 后台命令 / 定时唤醒取消后的「已停止」标记）。
func (a *view) effectiveToolCallStatus(sessionID string, tc *state.ToolCallEntry) string {
	if tc == nil {
		return ""
	}
	if tc.Status != "" {
		return tc.Status
	}
	if tc.Done {
		if extractToolJSONBool(tc.Details, "cancelled") {
			return "stopped"
		}
		if snap, ok := a.bgJobSnapshotForCall(sessionID, tc); ok && snap.Status == bgjobs.StatusStopped {
			return "stopped"
		}
		if (tc.Name == "cron_create" || tc.Name == "schedule_wakeup") &&
			a.RT != nil && a.RT.Wakeups != nil && a.RT.Wakeups.IsCallDropped(sessionID, tc.Id) {
			return "stopped"
		}
	}
	return ""
}

func (a *view) buildSingleBgJobBadge(c *ui.Context, cp *state.ChatPane, groupKey string, snap bgjobs.JobSnapshot, fallbackStart time.Time, p theme.Palette) {
	en := !strings.HasPrefix(strings.ToLower(c.Locale()), "zh")
	label, fg, bg := "后台运行中", p.Accent, p.AccentDim
	if en {
		label = "Running in background"
	}
	if snap.Status == bgjobs.StatusStopping {
		label, fg, bg = "正在停止", p.Warning, p.Warning.Alpha(0.14)
		if en {
			label = "Stopping"
		}
	}
	if sum := strings.TrimSpace(snap.Description); sum != "" {
		label += " · " + sum
	} else if snap.PID > 0 {
		label += fmt.Sprintf(" · PID %d", snap.PID)
	}
	startAt := snap.StartedAt
	if startAt.IsZero() {
		startAt = fallbackStart
	}
	elapsedText := ""
	if !startAt.IsZero() {
		elapsed := max(time.Duration(0), c.Now().Sub(startAt))
		c.After(time.Second - elapsed%time.Second)
		elapsedText = kit.FormatElapsed(elapsed)
	}
	btn := ui.ButtonBase(paneKey(cp, c, "toolgrp-bgbadge-"+groupKey)).Height(20).Padding(0, 7).Radius(p.RSM).
		AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(label)
	if btn.Hovered() {
		bg = bg.Alpha(0.85)
	}
	p.Hover(btn.Background(bg)).Children(func() {
		ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
			ui.Text(c, label).FontSize(11.5).FontWeight(500).TextColor(fg).SingleLine()
			if elapsedText != "" {
				ui.Text(c, elapsedText).FontSize(11).FontFeatures("tnum").TextColor(fg.Alpha(0.85)).SingleLine()
			}
		})
	})
	btn.OnClick(func() {
		if a.host.OpenTasksPanel != nil {
			a.host.OpenTasksPanel(c, snap.ID)
		}
	})
}

func approvalClaimed(a *state.App, sessionID string) bool {
	return a != nil && sessionID != "" && a.RT != nil && a.RT.ApprovalClaims != nil && a.RT.ApprovalClaims.IsClaimed(sessionID)
}

func isUnclaimedDirectChildApproval(a *state.App, parentSID, reqSID string) bool {
	if a == nil || parentSID == "" || reqSID == "" || parentSID == reqSID || approvalClaimed(a, reqSID) {
		return false
	}
	child, ok := a.FindSession(reqSID)
	return ok && child.IsSubsession() && child.ParentID() == parentSID
}

func approvalJumpTarget(a *state.App, reqSID string) string {
	if a == nil || reqSID == "" {
		return reqSID
	}
	if s, ok := a.FindSession(reqSID); ok && s.IsSubsession() && s.ParentID() != "" {
		return s.ParentID()
	}
	return reqSID
}

func approvalSourceLabel(a *state.App, paneSID, reqSID string) string {
	if reqSID == "" || reqSID == paneSID {
		return ""
	}
	if a != nil {
		if s, ok := a.FindSession(reqSID); ok {
			if title := strings.TrimSpace(s.Title); title != "" {
				return title
			}
		}
	}
	return reqSID
}

func buildApprovalSourceBadge(c *ui.Context, key, label string, p theme.Palette) {
	label = strings.TrimSpace(label)
	if c == nil || label == "" {
		return
	}
	prefix := "来自 "
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(c.Locale())), "en") {
		prefix = "From "
	}
	ui.Box(c.Key(key)).Height(18).Padding(0, 6).Radius(p.RSM).Shrink(0).Center().
		Background(p.AccentDim).Children(func() {
		ui.Text(c, prefix+label).FontSize(11).FontWeight(500).TextColor(p.Accent).SingleLine()
	})
}

// collectPaneApprovals 按窗格归属收集当前应展示的审批请求（父窗格自动冒泡未被认领的直接子会话审批），
// 并过滤已被 ChildPane 认领或已在其他可见分屏中展示的审批以避免误报「其他会话待审批」。
func collectPaneApprovals(a *state.App, cp *state.ChatPane, sid string, isActive bool) (current []*state.PendingApproval, other *state.PendingApproval) {
	isChild := cp != nil && cp.IsChild()
	isPopout := cp != nil && cp.IsPopout()
	visibleIDs := a.Composer.Panes.VisibleSessionIDs()
	for _, pa := range a.Overlays.Approvals {
		reqSID := pa.Req.SessionID
		switch {
		case reqSID == "" && !isPopout && (!a.Composer.Panes.IsSplit() || isActive):
			current = append(current, pa)
		case reqSID != "" && reqSID == sid:
			current = append(current, pa)
		case !isChild && isUnclaimedDirectChildApproval(a, sid, reqSID):
			current = append(current, pa)
		case !isChild && !isPopout && other == nil && reqSID != "" && reqSID != sid &&
			!approvalClaimed(a, reqSID) &&
			!slices.Contains(visibleIDs, reqSID) &&
			!slices.Contains(visibleIDs, approvalJumpTarget(a, reqSID)):
			other = pa
		}
	}
	return current, other
}

func approvalExpiryText(c *ui.Context, m locales.Messages, expiresAt time.Time) string {
	if expiresAt.IsZero() {
		return ""
	}
	rem := expiresAt.Sub(c.Now())
	if rem <= 0 {
		return ""
	}
	secs := int(rem.Seconds())
	wait := rem % time.Second
	if wait <= 0 {
		wait = time.Second
	}
	c.After(wait)
	return m.ApprovalExpiresIn(fmt.Sprintf("%d:%02d", secs/60, secs%60))
}

func (a *view) hasAnyBlockingModalForAsk() bool {
	return a.host.HasModalBackdropOpen != nil && a.host.HasModalBackdropOpen()
}

func (a *view) isHumanCardPaneActive(c *ui.Context, cp *state.ChatPane) bool {
	if cp == nil {
		return true
	}
	if cp.IsChild() {
		return cp.PaneHandle.FocusWithin(c)
	}
	return a.IsActivePane(cp)
}

// canConsumeHumanCardShortcutForPane 焦点与激活窗格守卫：双分屏同时存在卡片时仅激活屏消费快捷键，
// 同时避免模态、非模态 Popover、输入框或右侧面板/终端聚焦时抢键。
func (a *view) canConsumeHumanCardShortcutForPane(c *ui.Context, cp *state.ChatPane) bool {
	if !a.isHumanCardPaneActive(c, cp) || a.hasAnyBlockingModalForAsk() ||
		(a.host.HasAnyOverlayOpen != nil && a.host.HasAnyOverlayOpen()) ||
		a.Composer.InputHandle.Focused(c) || (cp != nil && cp.Composer.InputHandle.Focused(c)) ||
		(a.host.PanelFocusWithin != nil && a.host.PanelFocusWithin(c)) {
		return false
	}
	return true
}

// ActiveHumanRequestWaitingForSession 返回指定会话队首待响应请求类型及可选自定义等待文案（供运行行展示）。
func ActiveHumanRequestWaitingForSession(a *state.App, sessionID string) (statewf.HumanRequestKind, string) {
	if a == nil {
		return "", ""
	}
	for _, pa := range a.Overlays.Approvals {
		if pa.Req.SessionID == "" || pa.Req.SessionID == sessionID {
			kind := pa.Kind
			if kind == "" {
				kind = statewf.RequestKindApproval
			}
			return kind, strings.TrimSpace(pa.WaitingText)
		}
	}
	return "", ""
}

// ActiveHumanRequestKindForSession 返回指定会话队首待响应请求类型（审批 / 问答 / 计划 / 另开会话询问），供主窗与独立会话窗隔离使用。
func ActiveHumanRequestKindForSession(a *state.App, sessionID string) statewf.HumanRequestKind {
	kind, _ := ActiveHumanRequestWaitingForSession(a, sessionID)
	return kind
}

// ActiveHumanRequestKindForCurrent 返回当前会话队首待响应请求类型（审批 / 问答 / 计划），无则返回空串。
func ActiveHumanRequestKindForCurrent(a *state.App) statewf.HumanRequestKind {
	if a == nil {
		return ""
	}
	return ActiveHumanRequestKindForSession(a, a.CurrentID)
}

// HasActiveHumanCardForCurrent 报告当前会话是否正展开（未折叠）ask_user、submit_plan 或活跃的 MCP Elicitation 交互卡（阻止全局 Esc 抢跑停机）。
func HasActiveHumanCardForCurrent(a *state.App) bool {
	if a == nil {
		return false
	}
	if active := a.AgentRuntime.Elicitation.Active; active != nil && active.SessionID == a.CurrentID {
		return true
	}
	for _, pa := range a.Overlays.Approvals {
		if pa.Req.SessionID == "" || pa.Req.SessionID == a.CurrentID {
			if pa.Kind == statewf.RequestKindPlan {
				return true
			}
			if pa.Req.ID != "" && pa.Req.ID == a.Overlays.CollapsedApprovalID {
				return false
			}
			return pa.Kind == statewf.RequestKindQuestion
		}
	}
	return false
}
