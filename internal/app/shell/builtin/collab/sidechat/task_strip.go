// task_strip.go 实现对齐 Electron TaskStrip 的轻量化无边框回执行（含排队态立即执行/撤回回填/移除与失败中断态重试/移除）。
package sidechat

import (
	"context"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/core/agent/delivery"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const recentCompletedTasksKept = 3

func (p *Plugin) isTaskDismissed(taskID string) bool {
	return p.dismissedTasks[taskID]
}

func (p *Plugin) dismissTask(taskID string) {
	if strings.TrimSpace(taskID) == "" {
		return
	}
	if p.dismissedTasks == nil {
		p.dismissedTasks = map[string]bool{}
	}
	p.dismissedTasks[taskID] = true
	p.notifyDomains(kit.DomainPanel)
}

func isInterruptedCancel(tk delivery.ChildTask) bool {
	return tk.Status == delivery.ChildTaskCancelled && (tk.CancelledBy == "stop" || tk.CancelledBy == "parent_stop")
}

func (p *Plugin) visibleChildTasks(childID string) []delivery.ChildTask {
	if p.app == nil || p.app.RT.ChildTasks == nil || childID == "" {
		return nil
	}
	all := p.app.RT.ChildTasks.ListForChild(childID)
	if len(all) == 0 {
		return nil
	}

	var recentDone []delivery.ChildTask
	var active []delivery.ChildTask
	for _, tk := range all {
		if p.isTaskDismissed(tk.ID) {
			continue
		}
		switch tk.Status {
		case delivery.ChildTaskQueued, delivery.ChildTaskRunning:
			active = append(active, tk)
		case delivery.ChildTaskDone, delivery.ChildTaskFailed:
			recentDone = append(recentDone, tk)
		case delivery.ChildTaskCancelled:
			if isInterruptedCancel(tk) {
				recentDone = append(recentDone, tk)
			}
		}
	}
	if len(recentDone) > recentCompletedTasksKept {
		recentDone = recentDone[len(recentDone)-recentCompletedTasksKept:]
	}
	shown := make([]delivery.ChildTask, 0, len(recentDone)+len(active))
	shown = append(shown, recentDone...)
	shown = append(shown, active...)
	return shown
}

// buildTaskStrip 在侧边聊天转录与输入框之间渲染无边框、无底色的极简回执行（对齐 Electron TaskStrip.tsx）：
// 仅保留最近 3 条已收场（完成/失败/随主会话中断）+ 全部排队/运行中任务，操作按钮仅在悬停时显露。
func (p *Plugin) buildTaskStrip(pal theme.Palette, tr sideMessages, parentID, childID string) {
	if p.app == nil || p.app.RT.ChildTasks == nil || childID == "" {
		return
	}
	revSig := p.mountUISignal()
	ui.DynamicOn(func() [2]uint64 {
		return [2]uint64{revSig.Get(), p.app.Signals.Watch(kit.DomainPanel)}
	}, func([2]uint64) {
		shown := p.visibleChildTasks(childID)
		if len(shown) == 0 {
			return
		}
		// 对齐 Electron side-chat.css `.plume-side-tasks-list`：窄栏铺满、宽栏按 ChatMaxWidth 居中，左右 8px、底 4px。
		ui.Row().Key("sidechat-taskstrip-"+childID).Style(
			s.Width(s.Fill), s.NoShrink(true), s.Justify(s.Center),
		).Children(func() {
			ui.Column().Style(
				s.Grow(1), s.MinWidth(0), s.MaxWidth(p.app.ChatMaxWidth()),
				s.Padding(0, theme.Space8, theme.Space4, theme.Space8), s.Gap(1),
			).Children(func() {
				for _, task := range shown {
					p.buildTaskStripRow(pal, tr, parentID, task)
				}
			})
		})
	})
}

func (p *Plugin) buildTaskStripRow(pal theme.Palette, tr sideMessages, parentID string, tk delivery.ChildTask) {
	title := strings.TrimSpace(tk.Title)
	if title == "" {
		title = strings.TrimSpace(tk.Instruction)
	}
	ic, icCol, statusText := taskRowLook(tk.Status, pal, tr)
	tip := title + "\n\n" + statusText
	if strings.TrimSpace(tk.Error) != "" {
		tip += ": " + strings.TrimSpace(tk.Error)
	}

	row := ui.Row().Key("sidechat-task-row-"+tk.ID).Group().Style(
		s.Width(s.Fill), s.Align(s.Center),
		s.Padding(theme.Space4, theme.Space6), s.Gap(theme.Space6), s.Radius(pal.RSM),
		s.Background(s.Transparent),
		s.Hover(s.Background(pal.CardHover)),
	).Tooltip(tip)
	pal.Hover(row)

	row.Children(func() {
		ui.Icon(ic).Style(s.Width(12), s.Height(12), s.TextColor(icCol), s.NoShrink(true))
		ui.Text(title).Style(
			s.FontSize(theme.FontLabel), s.TextColor(pal.InkMuted),
			s.SingleLine(true), s.Grow(1), s.MinWidth(0),
		)

		switch {
		case tk.Status == delivery.ChildTaskQueued:
			buildTaskHoverIconBtn(pal, "sidechat-task-runnow-"+tk.ID, icons.Play, tr.RunNowTaskTooltip(), func() {
				p.runDispatchedTaskNow(parentID, tk)
			})
			buildTaskHoverIconBtn(pal, "sidechat-task-withdraw-"+tk.ID, icons.Undo, tr.CancelTaskTooltip(), func() {
				p.withdrawDispatchedTask(parentID, tk)
			})
			buildTaskHoverIconBtn(pal, "sidechat-task-remove-"+tk.ID, icons.Close, tr.RemoveTaskTooltip(), func() {
				p.cancelDispatchedTask(parentID, tk.ID)
				p.dismissTask(tk.ID)
			})
		case tk.Status == delivery.ChildTaskFailed || isInterruptedCancel(tk):
			buildTaskHoverIconBtn(pal, "sidechat-task-retry-"+tk.ID, icons.RotateCcw, tr.RetryTaskTooltip(), func() {
				p.retryDispatchedTask(parentID, tk)
			})
			buildTaskHoverIconBtn(pal, "sidechat-task-dismiss-"+tk.ID, icons.Close, tr.RemoveTaskTooltip(), func() {
				p.dismissTask(tk.ID)
			})
		}
	})
}

func buildTaskHoverIconBtn(pal theme.Palette, key string, icon *ui.SVG, label string, onClick func()) {
	btn := ui.ButtonBase().Key(key).Style(
		s.Width(18), s.Height(18), s.Radius(pal.RXS),
		s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(s.CursorPointer), s.NoShrink(true),
		s.Background(s.Transparent), s.Opacity(0),
		s.GroupHover(s.Opacity(1)),
		s.GroupFocusWithin(s.Opacity(1)),
		s.Hover(s.Background(pal.Elevated), s.Opacity(1)),
		s.Focused(s.Background(pal.Elevated), s.Opacity(1)),
	).Label(label).Tooltip(label)
	pal.Hover(btn)
	btn.Children(func() {
		ui.Icon(icon).Style(s.Width(11), s.Height(11), s.TextColor(pal.InkMuted))
	})
	btn.OnClick(onClick)
}

func (p *Plugin) cancelDispatchedTask(parentID, taskID string) {
	if p.app == nil {
		return
	}
	if p.app.RT.ChildTasks != nil {
		p.app.RT.ChildTasks.Cancel(taskID, "user")
	}
	if p.app.RT.Store != nil && strings.TrimSpace(parentID) != "" {
		_ = p.app.RT.Store.RemoveQueueItem(context.Background(), parentID, taskID)
	}
	if v := p.app.Views[parentID]; v != nil {
		if p.shellHost.RemoveQueueItem != nil {
			p.shellHost.RemoveQueueItem(v, taskID)
		} else {
			kept := v.Queue[:0]
			for _, it := range v.Queue {
				if it.ID != taskID {
					kept = append(kept, it)
				}
			}
			v.Queue = kept
		}
	}
}

func (p *Plugin) runDispatchedTaskNow(parentID string, tk delivery.ChildTask) {
	if p.app == nil || strings.TrimSpace(parentID) == "" {
		return
	}
	v := p.ensureSessionView(parentID)
	if p.shellHost.SendQueueItemNow != nil && v != nil {
		p.shellHost.SendQueueItemNow(v, tk.ID)
		if p.app.RT.ChildTasks != nil {
			p.app.RT.ChildTasks.MarkRunning(tk.ID)
		}
		return
	}
	if p.app.RT.Store != nil {
		_ = p.app.RT.Store.RemoveQueueItem(context.Background(), parentID, tk.ID)
	}
	if v != nil {
		kept := v.Queue[:0]
		for _, it := range v.Queue {
			if it.ID != tk.ID {
				kept = append(kept, it)
			}
		}
		v.Queue = kept
	}
	if p.app.RT.ChildTasks != nil {
		p.app.RT.ChildTasks.MarkRunning(tk.ID)
	}
	text := strings.TrimSpace(tk.Instruction)
	if text == "" {
		text = strings.TrimSpace(tk.Title)
	}
	if text != "" {
		p.sendToSessionView(parentID, text, nil, nil)
	}
	p.notifyDomains(kit.DomainPanel, kit.DomainChat)
}

func (p *Plugin) withdrawDispatchedTask(parentID string, tk delivery.ChildTask) {
	p.cancelDispatchedTask(parentID, tk.ID)
	draft := strings.TrimSpace(tk.Instruction)
	if draft == "" {
		draft = strings.TrimSpace(tk.Title)
	}
	if draft == "" || strings.TrimSpace(tk.ChildID) == "" {
		p.notifyDomains(kit.DomainPanel)
		return
	}
	if paneID := p.paneIDForSideSession(tk.ChildID); paneID != "" {
		if cp := p.childPane.Pane(paneID); cp != nil {
			cp.SessionID = tk.ChildID
			cp.Composer.Input = draft
			cp.Composer.PendingDraft = draft
			cp.Composer.PendingDraftSet = true
			cp.Composer.PendingFocus = true
			cp.Composer.PendingFocusEnd = true
			if cp.Composer.InputHandle != (ui.Element{}) {
				cp.Composer.InputHandle.Focus()
			}
		}
	}
	p.notifyDomains(kit.DomainPanel, kit.DomainComposer)
}

func (p *Plugin) paneIDForSideSession(sideID string) string {
	sid := strings.TrimSpace(sideID)
	if sid == "" {
		return ""
	}
	p.mu.RLock()
	bs := p.bindings
	p.mu.RUnlock()
	for panelTabID, bindingTabID := range p.panelTabBindings {
		if bs != nil {
			if b, ok := bs.Get(bindingTabID); ok && b.SideID() == sid {
				return sideChatPaneID(panelTabID)
			}
		}
	}
	if p.app != nil {
		if active := p.app.ActivePanelTab(); active != nil && p.sideIDForPanelTab(active.Id) == sid {
			return sideChatPaneID(active.Id)
		}
	}
	return ""
}

func (p *Plugin) retryDispatchedTask(parentID string, tk delivery.ChildTask) {
	if p.app == nil || strings.TrimSpace(parentID) == "" {
		return
	}
	p.dismissTask(tk.ID)
	inst := strings.TrimSpace(tk.Instruction)
	if inst == "" {
		if p.shellHost.ContinueSession != nil {
			p.shellHost.ContinueSession(parentID)
		}
		return
	}
	ctrl := &appParentController{plugin: p}
	item, err := ctrl.EnqueueFromChild(context.Background(), parentID, tk.ChildID, tk.Title, inst)
	if err != nil {
		return
	}
	p.app.RT.ChildTasks.Enqueue(delivery.ChildTask{
		ID:          item.ID,
		ParentID:    parentID,
		ChildID:     tk.ChildID,
		Title:       tk.Title,
		Instruction: inst,
		Status:      delivery.ChildTaskQueued,
	})
}

func taskRowLook(st delivery.ChildTaskStatus, pal theme.Palette, tr sideMessages) (*ui.SVG, s.Color, string) {
	switch st {
	case delivery.ChildTaskQueued:
		return icons.Clock, pal.InkFaint, tr.TaskStatusQueued()
	case delivery.ChildTaskRunning:
		return icons.RefreshCw, pal.InkMuted, tr.TaskStatusRunning()
	case delivery.ChildTaskDone:
		return icons.Check, pal.Ok, tr.TaskStatusDone()
	case delivery.ChildTaskFailed:
		return icons.TriangleAlert, pal.Danger, tr.TaskStatusFailed()
	case delivery.ChildTaskCancelled:
		return icons.Close, pal.InkFaint, tr.TaskStatusCancelled()
	default:
		return icons.Clock, pal.InkFaint, string(st)
	}
}
