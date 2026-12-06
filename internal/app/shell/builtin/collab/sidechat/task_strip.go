// task_strip.go 实现对齐 Electron TaskStrip 的轻量化无边框回执行（含排队态立即执行/撤回回填/移除与失败中断态重试/移除），以及交办卡/设置页共用的模型下拉弹层。
package sidechat

import (
	"context"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/modelpicker"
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
}

func isInterruptedCancel(tk delivery.ChildTask) bool {
	return tk.Status == delivery.ChildTaskCancelled && (tk.CancelledBy == "stop" || tk.CancelledBy == "parent_stop")
}

// buildTaskStrip 在侧边聊天转录与输入框之间渲染无边框、无底色的极简回执行（对齐 Electron TaskStrip.tsx）：
// 仅保留最近 3 条已收场（完成/失败/随主会话中断）+ 全部排队/运行中任务，操作按钮仅在悬停时显露。
func (p *Plugin) buildTaskStrip(c *ui.Context, pal theme.Palette, tr sideMessages, parentID, childID string) {
	if p.app == nil || p.app.RT.ChildTasks == nil || childID == "" {
		return
	}
	all := p.app.RT.ChildTasks.ListForChild(childID)
	if len(all) == 0 {
		return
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
	if len(shown) == 0 {
		return
	}

	// 对齐 Electron side-chat.css `.plume-side-tasks-list`：窄栏铺满、宽栏按 ChatMaxWidth 居中，左右 8px、底 4px。
	ui.Row(c.Key("sidechat-taskstrip-" + childID)).FillWidth().Shrink(0).Justify(ui.Center).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).MaxWidth(p.app.ChatMaxWidth()).
			Padding(0, theme.Space8, theme.Space4, theme.Space8).Gap(1).Children(func() {
			for _, task := range shown {
				p.buildTaskStripRow(c, pal, tr, parentID, task)
			}
		})
	})
}

func (p *Plugin) buildTaskStripRow(c *ui.Context, pal theme.Palette, tr sideMessages, parentID string, tk delivery.ChildTask) {
	title := strings.TrimSpace(tk.Title)
	if title == "" {
		title = strings.TrimSpace(tk.Instruction)
	}
	ic, icCol, statusText := taskRowLook(tk.Status, pal, tr)
	tip := title + "\n\n" + statusText
	if strings.TrimSpace(tk.Error) != "" {
		tip += ": " + strings.TrimSpace(tk.Error)
	}

	row := ui.Row(c.Key("sidechat-task-row-"+tk.ID)).FillWidth().AlignItems(ui.Center).
		Padding(theme.Space4, theme.Space6).Gap(theme.Space6).Radius(pal.RSM).Tooltip(tip)
	hovered := row.Hovered()
	bg := ui.Transparent
	if hovered {
		bg = pal.CardHover
	}
	pal.Hover(row.Background(bg))

	row.Children(func() {
		ui.Icon(c, ic).Size(12, 12).TextColor(icCol).Shrink(0)
		ui.Text(c, title).FontSize(theme.FontLabel).TextColor(pal.InkMuted).SingleLine().Grow(1).MinWidth(0)

		switch {
		case tk.Status == delivery.ChildTaskQueued:
			buildTaskHoverIconBtn(c, pal, "sidechat-task-runnow-"+tk.ID, icons.Play, tr.RunNowTaskTooltip(), hovered, func() {
				p.runDispatchedTaskNow(parentID, tk)
				c.Invalidate()
			})
			buildTaskHoverIconBtn(c, pal, "sidechat-task-withdraw-"+tk.ID, icons.Undo, tr.CancelTaskTooltip(), hovered, func() {
				p.withdrawDispatchedTask(c, parentID, tk)
				c.Invalidate()
			})
			buildTaskHoverIconBtn(c, pal, "sidechat-task-remove-"+tk.ID, icons.Close, tr.RemoveTaskTooltip(), hovered, func() {
				p.cancelDispatchedTask(parentID, tk.ID)
				p.dismissTask(tk.ID)
				c.Invalidate()
			})
		case tk.Status == delivery.ChildTaskFailed || isInterruptedCancel(tk):
			buildTaskHoverIconBtn(c, pal, "sidechat-task-retry-"+tk.ID, icons.RotateCcw, tr.RetryTaskTooltip(), hovered, func() {
				p.retryDispatchedTask(parentID, tk)
				c.Invalidate()
			})
			buildTaskHoverIconBtn(c, pal, "sidechat-task-dismiss-"+tk.ID, icons.Close, tr.RemoveTaskTooltip(), hovered, func() {
				p.dismissTask(tk.ID)
				c.Invalidate()
			})
		}
	})
}

func buildTaskHoverIconBtn(c *ui.Context, pal theme.Palette, key string, icon *ui.SVG, label string, rowHovered bool, onClick func()) {
	btn := ui.ButtonBase(c.Key(key)).Size(18, 18).Radius(pal.RXS).
		Center().Cursor(ui.CursorPointer).Shrink(0).Label(label).Tooltip(label)
	btnHovered := btn.Hovered()
	op := float32(0)
	if rowHovered || btnHovered {
		op = 1
	}
	btnBg := ui.Transparent
	if btnHovered {
		btnBg = pal.Elevated
	}
	pal.Hover(btn.Background(btnBg).Opacity(op))
	btn.Children(func() {
		ui.Icon(c, icon).Size(11, 11).TextColor(pal.InkMuted)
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
}

func (p *Plugin) withdrawDispatchedTask(c *ui.Context, parentID string, tk delivery.ChildTask) {
	p.cancelDispatchedTask(parentID, tk.ID)
	draft := strings.TrimSpace(tk.Instruction)
	if draft == "" {
		draft = strings.TrimSpace(tk.Title)
	}
	if draft == "" || strings.TrimSpace(tk.ChildID) == "" {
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
			if c != nil {
				cp.Composer.InputHandle.Focus(c)
			}
		}
	}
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

func taskRowLook(st delivery.ChildTaskStatus, pal theme.Palette, tr sideMessages) (*ui.SVG, ui.Color, string) {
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

func (p *Plugin) resolveDispatchModelInfo(modelID string) (state.ComposerModel, bool) {
	if p.app == nil {
		return state.ComposerModel{}, false
	}
	if id := strings.TrimSpace(modelID); id != "" {
		for _, m := range p.app.Models {
			if m.Id == id || m.ModelID == id {
				return m, true
			}
		}
	}
	return p.app.ActiveModel()
}

func (p *Plugin) modelDisplayLabel(modelID, fallback string) string {
	id := strings.TrimSpace(modelID)
	if id == "" {
		return fallback
	}
	if p.app != nil {
		for _, m := range p.app.Models {
			if m.Id == id && strings.TrimSpace(m.Name) != "" {
				return m.Name
			}
		}
	}
	return id
}

func (p *Plugin) buildModelPickerPopover(
	c *ui.Context,
	pal theme.Palette,
	key string,
	anchor ui.Handle,
	selectedID, followLabel string,
	onPick func(modelID string),
	onClose func(),
) {
	var opts []modelpicker.Option
	if p.app != nil {
		opts = make([]modelpicker.Option, 0, len(p.app.Models))
		for _, mdl := range p.app.Models {
			id := strings.TrimSpace(mdl.Id)
			if id == "" {
				continue
			}
			opts = append(opts, modelpicker.Option{
				ID:       id,
				ModelID:  strings.TrimSpace(mdl.ModelID),
				Name:     strings.TrimSpace(mdl.Name),
				Provider: strings.TrimSpace(mdl.Provider),
				Window:   strings.TrimSpace(mdl.Window),
			})
		}
	}
	mp := ui.Local(c.Root(), "sidechat-mp-"+key, func() modelpicker.State { return modelpicker.State{} })
	if !mp.Open {
		mp.Toggle()
	}
	modelpicker.BuildPopover(c, pal, mp, modelpicker.Spec{
		Key:                key,
		Label:              followLabel,
		PlainRowLabel:      true,
		AnchorOverride:     &anchor,
		SelectedID:         selectedID,
		Options:            opts,
		FollowDefaultLabel: followLabel,
		Placement:          kit.PopoverBottom,
		Align:              kit.PopoverAlignEnd,
		Reduced:            pal.Reduced,
		OnSelect:           onPick,
		OnClose:            onClose,
	})
}
