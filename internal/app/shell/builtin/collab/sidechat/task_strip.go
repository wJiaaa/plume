// task_strip.go 实现对齐 Electron TaskStrip 的轻量化无边框回执行，以及交办卡/设置页共用的模型下拉弹层。
package sidechat

import (
	"context"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/session"
	sidechatdomain "plume/internal/plugin/builtin/collab/sidechat"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const recentCompletedTasksKept = 3

// buildTaskStrip 在侧边聊天转录与输入框之间渲染无边框、无底色的极简回执行（对齐 Electron TaskStrip.tsx）：
// 仅保留最近 3 条已收场（完成/失败/随主会话中断）+ 全部排队/运行中任务，操作按钮仅在悬停时显露。
func (p *Plugin) buildTaskStrip(c *ui.Context, pal theme.Palette, tr sideMessages, parentID, childID string) {
	if p.app == nil || p.app.AgentRuntime.ChildTasks == nil || childID == "" {
		return
	}
	all := p.app.AgentRuntime.ChildTasks.ListForChild(childID)
	if len(all) == 0 {
		return
	}

	var recentDone []delivery.ChildTask
	var active []delivery.ChildTask
	for _, tk := range all {
		switch tk.Status {
		case delivery.ChildTaskQueued, delivery.ChildTaskRunning:
			active = append(active, tk)
		case delivery.ChildTaskDone, delivery.ChildTaskFailed:
			recentDone = append(recentDone, tk)
		case delivery.ChildTaskCancelled:
			if tk.CancelledBy == "stop" {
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

	ui.Column(c.Key("sidechat-taskstrip-"+childID)).FillWidth().Shrink(0).
		Padding(0, theme.Space8, theme.Space4, theme.Space8).Gap(1).Children(func() {
		for _, task := range shown {
			p.buildTaskStripRow(c, pal, tr, parentID, task)
		}
	})
}

func (p *Plugin) buildTaskStripRow(c *ui.Context, pal theme.Palette, tr sideMessages, parentID string, tk delivery.ChildTask) {
	title := strings.TrimSpace(tk.Title)
	if title == "" {
		title = strings.TrimSpace(tk.Instruction)
	}
	ic, icCol, statusText := taskRowLook(tk.Status, pal, tr)
	tip := title + "\n\n" + statusText

	row := ui.Row(c.Key("sidechat-task-row-"+tk.ID)).FillWidth().AlignItems(ui.Center).
		Padding(theme.Space4, theme.Space6).Gap(theme.Space8).Radius(pal.RSM).Tooltip(tip)
	hovered := row.Hovered()
	bg := ui.Transparent
	if hovered {
		bg = pal.CardHover
	}
	pal.Hover(row.Background(bg))

	row.Children(func() {
		ui.Icon(c, ic).Size(12, 12).TextColor(icCol).Shrink(0)
		ui.Text(c, title).FontSize(theme.FontLabel).TextColor(pal.InkMuted).SingleLine().Grow(1).MinWidth(0)

		if tk.Status == delivery.ChildTaskQueued {
			btn := ui.ButtonBase(c.Key("sidechat-task-cancel-"+tk.ID)).Size(18, 18).Radius(pal.RXS).
				Center().Cursor(ui.CursorPointer).Shrink(0).Label(tr.CancelTaskTooltip()).Tooltip(tr.CancelTaskTooltip())
			btnHovered := btn.Hovered()
			op := float32(0)
			if hovered || btnHovered {
				op = 1
			}
			btnBg := ui.Transparent
			if btnHovered {
				btnBg = pal.Elevated
			}
			pal.Hover(btn.Background(btnBg).Opacity(op))
			btn.Children(func() {
				ui.Icon(c, icons.Close).Size(11, 11).TextColor(pal.InkMuted)
			})
			btn.OnClick(func() {
				p.cancelDispatchedTask(parentID, tk.ID)
				c.Invalidate()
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
	st.ModelMenuOpen = false
	st.TargetSessionID = created.ID
	st.TargetTitle = created.Title
}

func (p *Plugin) dispatchDoHere(payload sidechatdomain.DispatchCardPayload, st *dispatchCardUIState) {
	if payload.ChildID != "" {
		p.sendToSessionView(payload.ChildID, payload.Instruction, nil, nil)
	}
	st.Destination = "here"
}
