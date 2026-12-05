// dispatch_actions.go 实现侧边聊天交办卡的去处执行（含派发会话追踪、触发 send_to_session、思考档位透传与运行/失败态检查）与截断在途任务取消。
package sidechat

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	sidechatdomain "plume/internal/plugin/builtin/collab/sidechat"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

func (p *Plugin) effortDisplayLabel(effort string, tr sideMessages, m locales.Messages) string {
	norm := strings.TrimSpace(effort)
	if norm == "" {
		return tr.DispatchEffortInherit()
	}
	return kit.ThinkingEffortOption(llm.ThinkingEffort(norm)).Label(m)
}

func (p *Plugin) buildEffortPickerPopover(
	c *ui.Context,
	pal theme.Palette,
	m locales.Messages,
	key string,
	anchor ui.Handle,
	selectedEffort, inheritLabel string,
	onPick func(effort string),
	onClose func(),
) {
	overlay.Popover(c, pal, overlay.PopoverSpec{
		Key:          key,
		AnchorHandle: anchor,
		Placement:    overlay.PlacementBottom,
		Width:        176,
		MaxHeight:    220,
		OnClose:      onClose,
		Body: func(_ ui.Element) {
			overlay.MenuItem(c, pal, overlay.MenuItemSpec{
				Key:      key + "-inherit",
				Title:    inheritLabel,
				Selected: strings.TrimSpace(selectedEffort) == "",
				OnClick:  func() { onPick("") },
			})
			for _, opt := range kit.ThinkingOptions {
				val := string(opt.Value)
				overlay.MenuItem(c, pal, overlay.MenuItemSpec{
					Key:      key + "-eff-" + val,
					Title:    opt.Label(m),
					Selected: strings.EqualFold(strings.TrimSpace(selectedEffort), val),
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
	p.mu.Lock()
	defer p.mu.Unlock()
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

	p.mu.RLock()
	tracked := append([]string(nil), p.spawnedBySide[sid]...)
	p.mu.RUnlock()
	for _, id := range tracked {
		if sum, ok := byID[id]; ok {
			appendIfEligible(sum)
		} else if sum, ok := p.lookupSessionSync(id); ok {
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
	st.DispatchedTask = item.ID
	st.TargetSessionID = payload.ParentID
	if sum, ok := p.lookupSessionSync(payload.ParentID); ok {
		st.TargetTitle = sum.Title
	}
}

// dispatchToExistingPeer 替用户向当前侧边聊天发送一条消息，触发其调用 send_to_session 工具（不再绕过侧边聊天直发 PeerLetter）。
func (p *Plugin) dispatchToExistingPeer(target session.Summary, payload sidechatdomain.DispatchCardPayload, st *dispatchCardUIState, tr sideMessages) {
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
}

func (p *Plugin) dispatchToNewSession(payload sidechatdomain.DispatchCardPayload, st *dispatchCardUIState) {
	parent, _ := p.lookupSessionSync(payload.ParentID)
	chosenModel := strings.TrimSpace(st.ModelID)
	if chosenModel == "" {
		chosenModel = p.resolvedDefaultModelFor(parent)
	}
	chosenEffort := strings.TrimSpace(st.ThinkingEffort)
	if chosenEffort == "" {
		chosenEffort = parent.ThinkingEffort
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
			ThinkingEffort:             chosenEffort,
			AllowReportWithoutToolCall: payload.CallID == "",
		})
		if err != nil {
			st.Destination = "new"
			st.ModelMenuOpen = false
			st.EffortMenuOpen = false
			st.LaunchError = err.Error()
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
	st.ModelMenuOpen = false
	st.EffortMenuOpen = false
	st.LaunchError = ""
	st.TargetSessionID = created.ID
	st.TargetTitle = created.Title
}

func (p *Plugin) dispatchDoHere(payload sidechatdomain.DispatchCardPayload, st *dispatchCardUIState) {
	if payload.ChildID != "" {
		p.sendToSessionView(payload.ChildID, payload.Instruction, nil, nil)
	}
	st.Destination = "here"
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
	if sum, ok := p.lookupSessionSync(sid); ok && sum.Stop != nil {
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

// buildRunningShimmerOverlay 在「开新会话」收束单行运行中时叠加柔和扫光条（遵守减弱动效与主题红线）。
func buildRunningShimmerOverlay(c *ui.Context, pal theme.Palette, key string, reduced bool) {
	box := ui.Box(c.Key(key)).Absolute().Top(0).Left(0).Right(0).Bottom(0).Radius(pal.RSM).Clip()
	box.Draw(func(painter *ui.Painter, r ui.Rect) {
		if r.W <= 0 || r.H <= 0 {
			return
		}
		if reduced {
			painter.Fill(r, pal.Accent.Alpha(0.08), pal.RSM)
			return
		}
		painter.AnimationFrameRate(30)
		phase := float32(math.Mod(float64(painter.Now().UnixMilli()), 1800.0) / 1800.0)
		pulse := float32(0.5 + 0.5*math.Sin(float64(phase)*2*math.Pi))
		painter.Fill(r, pal.Accent.Alpha(0.04+0.05*pulse), pal.RSM)
		bandW := max(float32(36), r.W*0.28)
		bandX := r.X - bandW + (r.W+bandW*2)*phase
		painter.Fill(ui.Rect{X: bandX, Y: r.Y, W: bandW, H: r.H}, pal.Accent.Alpha(0.11), pal.RSM)
	})
}

func (p *Plugin) dispatchCardState(cardKey string, payload sidechatdomain.DispatchCardPayload) *dispatchCardUIState {
	p.mu.Lock()
	defer p.mu.Unlock()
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
