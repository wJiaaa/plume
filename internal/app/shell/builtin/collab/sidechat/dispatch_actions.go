// dispatch_actions.go 实现侧边聊天交办卡的去处执行（含派发会话追踪、触发 send_to_session、思考档位透传与运行/失败态检查）与截断在途任务取消。
package sidechat

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	sidechatdomain "plume/internal/plugin/builtin/collab/sidechat"
	"plume/internal/ui/molecules/overlay"
)

type dispatchCardUIState struct {
	Destination     string // "" | "main" | "existing" | "new" | "here"
	BusyDest        string // "" | "main" | "existing:<id>" | "new" | "here"
	TargetSessionID string
	TargetTitle     string
	ReportBack      bool
	ModelID         string
	mp              modelpicker.State
	ThinkingEffort  string
	EffortMenuOpen  bool
	effortAnchor    ui.Element
	LaunchError     string
	DispatchedTask  string
	rev             *ui.Signal[uint64]
}

func (st *dispatchCardUIState) ensureRev() *ui.Signal[uint64] {
	if st.rev == nil {
		st.rev = ui.NewSignal[uint64](0)
	}
	return st.rev
}

func (st *dispatchCardUIState) bump() {
	if st != nil && st.rev != nil {
		st.rev.Update(func(v uint64) uint64 { return v + 1 })
	}
}

func (p *Plugin) effortDisplayLabel(effort string, tr sideMessages, m locales.Messages) string {
	norm := strings.TrimSpace(effort)
	if norm == "" {
		return tr.DispatchEffortInherit()
	}
	return kit.ThinkingEffortOption(llm.ThinkingEffort(norm)).Label(m)
}

func (p *Plugin) buildEffortPickerPopover(
	readM func() locales.Messages,
	key string,
	anchor ui.Element,
	selectedEffort, inheritLabel string,
	onPick func(effort string),
	onClose func(),
) {
	m := ui.Untrack(readM)
	overlay.Popover(overlay.PopoverSpec{
		Key:       key,
		Anchor:    anchor,
		Placement: overlay.PlacementBottom,
		Width:     176,
		MaxHeight: 220,
		OnClose:   onClose,
		Body: func(_ ui.Element) {
			overlay.MenuItem(overlay.MenuItemSpec{
				Key:      key + "-inherit",
				Title:    inheritLabel,
				Selected: func() bool { return strings.TrimSpace(selectedEffort) == "" },
				OnClick:  func() { onPick("") },
			})
			for _, opt := range kit.ThinkingOptions {
				val := string(opt.Value)
				overlay.MenuItem(overlay.MenuItemSpec{
					Key:      key + "-eff-" + val,
					Title:    opt.Label(m),
					Selected: func() bool { return strings.EqualFold(strings.TrimSpace(selectedEffort), val) },
					OnClick:  func() { onPick(val) },
				})
			}
		},
	})
}

func (p *Plugin) recordSideSpawnedSession(sideID, spawnedID string) {
	sid := strings.TrimSpace(sideID)
	cid := strings.TrimSpace(spawnedID)
	if sid == "" || cid == "" {
		return
	}
	for _, existing := range p.spawnedBySide[sid] {
		if existing == cid {
			return
		}
	}
	p.spawnedBySide[sid] = append(p.spawnedBySide[sid], cid)
}

// listSideChatSpawnedSessions 仅列出由当前这段侧边聊天打开且尚未归档的顶层会话。
func (p *Plugin) listSideChatSpawnedSessions(ctx context.Context, sideID string) []session.Summary {
	sid := strings.TrimSpace(sideID)
	if sid == "" {
		return nil
	}
	all := p.allSessions(ctx)
	byID := make(map[string]session.Summary, len(all))
	for _, s := range all {
		byID[s.ID] = s
	}

	seen := map[string]bool{}
	var out []session.Summary
	appendIfEligible := func(s session.Summary) {
		if s.ID == "" || seen[s.ID] || s.Archived || s.IsChild() {
			return
		}
		seen[s.ID] = true
		out = append(out, s)
	}

	tracked := append([]string(nil), p.spawnedBySide[sid]...)
	for _, id := range tracked {
		if sum, ok := byID[id]; ok {
			appendIfEligible(sum)
		} else if sum, ok := p.lookupSessionUI(id); ok {
			appendIfEligible(sum)
		}
	}
	for _, s := range all {
		if s.SpawnedFromMeta != nil && strings.TrimSpace(s.SpawnedFromMeta.CallIn) == sid {
			appendIfEligible(s)
		}
	}
	return out
}

func (p *Plugin) dispatchToMain(payload sidechatdomain.DispatchCardPayload, st *dispatchCardUIState) {
	if st == nil || st.BusyDest != "" || st.Destination != "" {
		return
	}
	st.BusyDest = "main"
	defer func() { st.BusyDest = "" }()
	ctrl := &appParentController{plugin: p}
	item, err := ctrl.EnqueueFromChild(context.Background(), payload.ParentID, payload.ChildID, payload.Title, payload.Instruction)
	if err != nil {
		return
	}
	if p.app != nil {
		p.app.RT.ChildTasks.Enqueue(delivery.ChildTask{
			ID:          item.ID,
			ParentID:    payload.ParentID,
			ChildID:     payload.ChildID,
			Title:       payload.Title,
			Instruction: payload.Instruction,
			Status:      delivery.ChildTaskQueued,
		})
	}
	st.Destination = "main"
	st.DispatchedTask = item.ID
	st.TargetSessionID = payload.ParentID
	if sum, ok := p.lookupSessionUI(payload.ParentID); ok {
		st.TargetTitle = sum.Title
	}
	st.bump()
	p.notifyDomains(kit.DomainChat, kit.DomainPanel)
}

// dispatchToExistingPeer 替用户向当前侧边聊天发送一条消息，触发其调用 send_to_session 工具（不再绕过侧边聊天直发 PeerLetter）。
func (p *Plugin) dispatchToExistingPeer(target session.Summary, payload sidechatdomain.DispatchCardPayload, st *dispatchCardUIState, tr sideMessages) {
	if st == nil || st.BusyDest != "" || st.Destination != "" {
		return
	}
	st.BusyDest = "existing:" + target.ID
	defer func() { st.BusyDest = "" }()
	targetTitle := strings.TrimSpace(target.Title)
	if targetTitle == "" {
		targetTitle = target.ID
	}
	if strings.TrimSpace(payload.ChildID) != "" {
		promptText := tr.DispatchSendToSessionPrompt(targetTitle, target.ID, payload.Instruction)
		p.sendToSessionView(payload.ChildID, promptText, nil, nil)
	}
	st.Destination = "existing"
	st.TargetSessionID = target.ID
	st.TargetTitle = targetTitle
	st.bump()
	p.notifyDomains(kit.DomainChat, kit.DomainPanel)
}

func (p *Plugin) dispatchToNewSession(payload sidechatdomain.DispatchCardPayload, st *dispatchCardUIState) {
	if st == nil || st.BusyDest != "" || st.Destination != "" {
		return
	}
	st.BusyDest = "new"
	defer func() { st.BusyDest = "" }()
	parent, _ := p.lookupSessionUI(payload.ParentID)
	chosenModel, chosenHarness, modelErr := p.resolveModelForDispatch(st.ModelID, parent)
	if modelErr != nil {
		st.Destination = "new"
		st.mp.Close()
		st.EffortMenuOpen = false
		st.LaunchError = modelErr.Error()
		st.bump()
		p.notifyErrorToast(modelErr.Error())
		p.notifyDomains(kit.DomainChat, kit.DomainPanel)
		return
	}
	chosenEffort := strings.TrimSpace(st.ThinkingEffort)
	if chosenEffort == "" {
		chosenEffort = parent.ThinkingEffort
	}

	var created session.Summary
	if p.app != nil && p.app.RT.Store != nil {
		var spawn *session.SpawnedFromInfo
		if strings.TrimSpace(payload.ParentID) != "" {
			spawn = &session.SpawnedFromInfo{
				SessionID:  payload.ParentID,
				ToolCallID: payload.CallID,
				CallIn:     payload.ChildID,
				ReportBack: st.ReportBack,
			}
		}
		sum, err := p.app.RT.Store.CreateWithOptions(context.Background(), session.CreateOptions{
			ProjectID:                  parent.ProjectID,
			CWD:                        parent.CWD,
			SpawnedFrom:                spawn,
			Title:                      payload.Title,
			Model:                      chosenModel,
			HarnessID:                  chosenHarness,
			ThinkingEffort:             chosenEffort,
			AllowReportWithoutToolCall: payload.CallID == "",
		})
		if err != nil {
			st.Destination = "new"
			st.mp.Close()
			st.EffortMenuOpen = false
			st.LaunchError = err.Error()
			st.bump()
			p.notifyDomains(kit.DomainChat, kit.DomainPanel)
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
			Model:          chosenModel,
			HarnessID:      chosenHarness,
			ThinkingEffort: chosenEffort,
			CreatedAt:      now,
			UpdatedAt:      now,
		}
	}
	if p.app != nil {
		p.app.Sessions = append(p.app.Sessions, created)
		p.ensureSessionView(created.ID)
	}
	p.recordSideSpawnedSession(payload.ChildID, created.ID)
	p.sendToSessionView(created.ID, payload.Instruction, nil, nil)
	st.Destination = "new"
	st.mp.Close()
	st.EffortMenuOpen = false
	st.LaunchError = ""
	st.TargetSessionID = created.ID
	st.TargetTitle = created.Title
	st.bump()
	p.notifyDomains(kit.DomainChat, kit.DomainPanel)
}

func (p *Plugin) dispatchDoHere(payload sidechatdomain.DispatchCardPayload, st *dispatchCardUIState) {
	if st == nil || st.BusyDest != "" || st.Destination != "" {
		return
	}
	st.BusyDest = "here"
	defer func() { st.BusyDest = "" }()
	if payload.ChildID != "" {
		if err := p.validateSessionModelForSend(payload.ChildID); err != nil {
			st.LaunchError = err.Error()
			st.bump()
			p.notifyErrorToast(err.Error())
			p.notifyDomains(kit.DomainChat, kit.DomainPanel)
			return
		}
		p.sendToSessionView(payload.ChildID, payload.Instruction, nil, nil)
	}
	st.Destination = "here"
	st.bump()
	p.notifyDomains(kit.DomainChat, kit.DomainPanel)
}

func (p *Plugin) inspectDispatchedNewSession(st *dispatchCardUIState) (running, failed bool, errText string) {
	if st == nil {
		return false, false, ""
	}
	if msg := strings.TrimSpace(st.LaunchError); msg != "" {
		return false, true, msg
	}
	sid := strings.TrimSpace(st.TargetSessionID)
	if sid == "" || p.app == nil {
		return false, false, ""
	}
	if v := p.app.Views[sid]; v != nil {
		if v.Cancel != nil {
			return true, false, ""
		}
		if len(v.Messages) > 0 {
			if last := v.Messages[len(v.Messages)-1]; last != nil && strings.TrimSpace(last.Failed) != "" {
				return false, true, strings.TrimSpace(last.Failed)
			}
		}
	}
	if sum, ok := p.lookupSessionUI(sid); ok && sum.Stop != nil {
		reason := strings.ToLower(strings.TrimSpace(string(sum.Stop.Reason)))
		switch reason {
		case "error", "interrupted", "aborted", "cancelled":
			msg := strings.TrimSpace(sum.Stop.Error)
			if msg == "" {
				msg = reason
			}
			return false, true, msg
		}
	}
	return false, false, ""
}

func (p *Plugin) dispatchCardState(cardKey string, payload sidechatdomain.DispatchCardPayload) *dispatchCardUIState {
	if st, ok := p.dispatchCards[cardKey]; ok && st != nil {
		return st
	}
	st := &dispatchCardUIState{ReportBack: true}
	if payload.Mode == "direct" {
		st.Destination = "main"
		st.TargetSessionID = payload.ParentID
	}
	p.dispatchCards[cardKey] = st
	return st
}

func parseDispatchPayload(req stateplugins.ToolCardReq) sidechatdomain.DispatchCardPayload {
	var out sidechatdomain.DispatchCardPayload
	if len(req.Details) > 0 {
		_ = json.Unmarshal(req.Details, &out)
	}
	if out.Title == "" || out.Instruction == "" {
		var in struct {
			Title       string `json:"title"`
			Instruction string `json:"instruction"`
			Direct      bool   `json:"direct"`
		}
		if len(req.Input) > 0 && json.Unmarshal(req.Input, &in) == nil {
			if out.Title == "" {
				out.Title = strings.TrimSpace(in.Title)
			}
			if out.Instruction == "" {
				out.Instruction = strings.TrimSpace(in.Instruction)
			}
			if out.Mode == "" {
				if in.Direct {
					out.Mode = "direct"
				} else {
					out.Mode = "card"
				}
			}
		}
	}
	if out.CallID == "" {
		out.CallID = req.CallID
	}
	if out.ChildID == "" {
		out.ChildID = req.SessionID
	}
	return out
}
