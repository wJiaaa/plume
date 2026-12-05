// task_strip.go 实现侧边聊天输入框上方的 ChildTasks 实时回执条（TaskStrip）以及交办卡/设置页共用的模型下拉弹层。
package sidechat

import (
	"context"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/agent/delivery"
	"plume/internal/core/session"
	sidechatdomain "plume/internal/plugin/builtin/collab/sidechat"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// buildTaskStrip 在子会话输入框上方渲染 ChildTasks 实时回执状态条（排队/运行/完成/失败/取消）。
func (p *Plugin) buildTaskStrip(c *ui.Context, pal theme.Palette, tr sideMessages, parentID, childID string) {
	if p.app == nil || p.app.AgentRuntime.ChildTasks == nil || childID == "" {
		return
	}
	tasks := p.app.AgentRuntime.ChildTasks.ListForChild(childID)
	if len(tasks) == 0 {
		return
	}

	p.mu.RLock()
	collapsed := p.taskStripCollapsed[childID]
	p.mu.RUnlock()

	ui.Column(c.Key("sidechat-taskstrip-"+childID)).FillWidth().Margin(0, theme.Space8, theme.Space6, theme.Space8).
		Radius(pal.RCard).Background(pal.Card).Border(1, pal.LineSoft).Clip().Children(func() {
		hdr := ui.ButtonBase(c.Key("sidechat-taskstrip-hdr-"+childID)).FillWidth().Height(26).
			Padding(0, theme.Space8).AlignItems(ui.Center).Cursor(ui.CursorPointer).
			Label(tr.TaskStripHeader(len(tasks)))
		if hdr.Hovered() {
			pal.Hover(hdr.Background(pal.CardHover))
		} else {
			pal.Hover(hdr.Background(ui.Transparent))
		}
		hdr.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
				ui.Icon(c, icons.ListChecks).Size(12.5, 12.5).TextColor(pal.InkMuted).Shrink(0)
				ui.Text(c, tr.TaskStripHeader(len(tasks))).FontSize(theme.FontLabel).FontWeight(theme.WeightMedium).
					TextColor(pal.Ink).SingleLine().Grow(1).MinWidth(0)
				chevIcon := icons.ChevronDown
				if collapsed {
					chevIcon = icons.Chevron
				}
				ui.Icon(c, chevIcon).Size(11, 11).TextColor(pal.InkFaint).Shrink(0)
			})
		})
		hdr.OnClick(func() {
			p.mu.Lock()
			p.taskStripCollapsed[childID] = !p.taskStripCollapsed[childID]
			p.mu.Unlock()
		})

		if collapsed {
			return
		}
		for _, task := range tasks {
			tk := task
			tone, statusLabel := taskStatusBadge(tk.Status, tr)
			ui.Row(c.Key("sidechat-task-row-"+tk.ID)).FillWidth().MinHeight(26).
				Padding(theme.Space4, theme.Space8).Gap(theme.Space6).AlignItems(ui.Center).
				BorderWidth(1, 0, 0, 0).BorderColor(pal.LineSoft).Children(func() {
				display.Badge(c, pal, display.BadgeSpec{
					Key:      "sidechat-task-badge-" + tk.ID,
					Text:     statusLabel,
					Tone:     tone,
					Dot:      true,
					FontSize: theme.FontMicro,
				})
				title := strings.TrimSpace(tk.Title)
				if title == "" {
					title = tk.Instruction
				}
				ui.Text(c, title).FontSize(theme.FontLabel).TextColor(pal.InkMuted).SingleLine().Grow(1).MinWidth(0)
				if tk.Status == delivery.ChildTaskQueued {
					action.IconButton(c, pal, action.IconSpec{
						Key:        "sidechat-task-cancel-" + tk.ID,
						Icon:       icons.Close,
						Label:      tr.CancelTaskTooltip(),
						Tooltip:    tr.CancelTaskTooltip(),
						Size:       18,
						IconSize:   10.5,
						Radius:     pal.RSM,
						ShrinkZero: true,
						OnClick: func() {
							p.cancelDispatchedTask(parentID, tk.ID)
						},
					})
				}
			})
		}
	})
}

func (p *Plugin) cancelDispatchedTask(parentID, taskID string) {
	if p.app == nil {
		return
	}
	if p.app.AgentRuntime.ChildTasks != nil {
		p.app.AgentRuntime.ChildTasks.Cancel(taskID, "user")
	}
	if p.app.Bus.RemoveQueueItem != nil {
		if v := p.app.Views[parentID]; v != nil {
			p.app.Bus.RemoveQueueItem(v, taskID)
		}
	}
}

func taskStatusBadge(st delivery.ChildTaskStatus, tr sideMessages) (display.BadgeTone, string) {
	switch st {
	case delivery.ChildTaskQueued:
		return display.BadgeInfo, tr.TaskStatusQueued()
	case delivery.ChildTaskRunning:
		return display.BadgeWarning, tr.TaskStatusRunning()
	case delivery.ChildTaskDone:
		return display.BadgeSuccess, tr.TaskStatusDone()
	case delivery.ChildTaskFailed:
		return display.BadgeDanger, tr.TaskStatusFailed()
	case delivery.ChildTaskCancelled:
		return display.BadgeNeutral, tr.TaskStatusCancelled()
	default:
		return display.BadgeNeutral, string(st)
	}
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
	overlay.Popover(c, pal, overlay.PopoverSpec{
		Key:          key,
		AnchorHandle: anchor,
		Placement:    overlay.PlacementBottom,
		Width:        overlay.PopoverWidthDefault,
		MaxHeight:    240,
		OnClose:      onClose,
		Body: func(_ ui.Element) {
			overlay.MenuItem(c, pal, overlay.MenuItemSpec{
				Key:      key + "-follow",
				Title:    followLabel,
				Selected: strings.TrimSpace(selectedID) == "",
				OnClick:  func() { onPick("") },
			})
			if p.app == nil {
				return
			}
			for _, m := range p.app.Models {
				mdl := m
				title := strings.TrimSpace(mdl.Name)
				if title == "" {
					title = mdl.Id
				}
				overlay.MenuItem(c, pal, overlay.MenuItemSpec{
					Key:      key + "-m-" + mdl.Id,
					Title:    title,
					Selected: selectedID == mdl.Id,
					OnClick:  func() { onPick(mdl.Id) },
				})
			}
		},
	})
}

func (p *Plugin) dispatchToMain(payload sidechatdomain.DispatchCardPayload, st *dispatchCardUIState) {
	ctrl := &appParentController{plugin: p}
	item, err := ctrl.EnqueueFromChild(context.Background(), payload.ParentID, payload.ChildID, payload.Title, payload.Instruction)
	if err != nil {
		return
	}
	if p.app != nil {
		p.app.AgentRuntime.EnsureCollabRuntime()
		p.app.AgentRuntime.ChildTasks.Enqueue(delivery.ChildTask{
			ID:          item.ID,
			ParentID:    payload.ParentID,
			ChildID:     payload.ChildID,
			Title:       payload.Title,
			Instruction: payload.Instruction,
			Status:      delivery.ChildTaskQueued,
		})
	}
	st.Destination = "main"
	st.TargetSessionID = payload.ParentID
	if sum, ok := p.lookupSessionSync(payload.ParentID); ok {
		st.TargetTitle = sum.Title
	}
}

func (p *Plugin) dispatchToExistingPeer(parent, target session.Summary, payload sidechatdomain.DispatchCardPayload, st *dispatchCardUIState) {
	if p.app != nil {
		p.app.AgentRuntime.EnsureCollabRuntime()
		if p.app.AgentRuntime.PeerPacer != nil {
			if err := p.app.AgentRuntime.PeerPacer.Check(parent.ID, target.ID, payload.Instruction); err != nil {
				return
			}
		}
		letter := delivery.PeerLetter{
			ID:            newUIID("ltr"),
			FromSessionID: parent.ID,
			FromLabel:     sidechatdomain.FormatSideChatSenderLabel(parent.Title, parent.ID),
			ToSessionID:   target.ID,
			Text:          payload.Instruction,
			CWD:           parent.CWD,
			SentAt:        time.Now(),
		}
		p.app.AgentRuntime.LetterLedger.Record(letter, delivery.LetterQueued)
		p.app.AgentRuntime.CollabHub.EnqueueLetter(letter)
		if p.app.AgentRuntime.PeerPacer != nil {
			p.app.AgentRuntime.PeerPacer.Commit(parent.ID, target.ID, payload.Instruction)
		}
	}
	st.Destination = "existing"
	st.PickingExisting = false
	st.TargetSessionID = target.ID
	st.TargetTitle = target.Title
}

func (p *Plugin) dispatchToNewSession(payload sidechatdomain.DispatchCardPayload, st *dispatchCardUIState) {
	parent, _ := p.lookupSessionSync(payload.ParentID)
	chosenModel := strings.TrimSpace(st.ModelID)
	if chosenModel == "" {
		chosenModel = p.resolvedDefaultModelFor(parent)
	}
	var created session.Summary
	if p.app != nil && p.app.Store != nil {
		var spawn *session.SpawnedFromInfo
		if strings.TrimSpace(payload.ParentID) != "" {
			spawn = &session.SpawnedFromInfo{
				SessionID:  payload.ParentID,
				ToolCallID: payload.CallID,
				CallIn:     payload.ChildID,
				ReportBack: st.ReportBack,
			}
		}
		sum, err := p.app.Store.CreateWithOptions(context.Background(), session.CreateOptions{
			ProjectID:                  parent.ProjectID,
			CWD:                        parent.CWD,
			SpawnedFrom:                spawn,
			Title:                      payload.Title,
			Model:                      chosenModel,
			ThinkingEffort:             parent.ThinkingEffort,
			AllowReportWithoutToolCall: payload.CallID == "",
		})
		if err != nil {
			return
		}
		created = sum
	} else {
		now := time.Now().UnixMilli()
		created = session.Summary{
			ID:          newUIID("spawn"),
			Title:       payload.Title,
			ProjectID:   parent.ProjectID,
			CWD:         parent.CWD,
			SpawnedFrom: payload.ParentID,
			SpawnedFromMeta: &session.SpawnedFromInfo{
				SessionID:  payload.ParentID,
				ToolCallID: payload.CallID,
				CallIn:     payload.ChildID,
				ReportBack: st.ReportBack,
			},
			Model:     chosenModel,
			CreatedAt: now,
			UpdatedAt: now,
		}
	}
	if p.app != nil {
		p.app.Sessions = append(p.app.Sessions, created)
		p.ensureSessionView(created.ID)
	}
	p.sendToSessionView(created.ID, payload.Instruction, nil, nil)
	st.Destination = "new"
	st.NewSessionOpen = false
	st.TargetSessionID = created.ID
	st.TargetTitle = created.Title
}

func (p *Plugin) dispatchDoHere(payload sidechatdomain.DispatchCardPayload, st *dispatchCardUIState) {
	if payload.ChildID != "" {
		p.sendToSessionView(payload.ChildID, payload.Instruction, nil, nil)
	}
	st.Destination = "here"
}
