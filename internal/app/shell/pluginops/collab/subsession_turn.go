// subsession_turn.go 负责协作子会话与顶层派生会话的严格模型解析与主线程发轮启动。
package collab

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"plume/internal/app/state"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/session"
	"plume/internal/plugin/runtime/capext/subsessions"
)

// StartSubsessionTurn 解析子会话归属与模型并在 UI 主线程启动首轮或续跑对话。
func (h *Host) StartSubsessionTurn(ctx context.Context, req subsessions.SubsessionTurnRequest) (string, error) {
	sid := strings.TrimSpace(req.SessionID)
	if h == nil || h.rt == nil || sid == "" {
		return "", errors.New("collab subsession start requires active host and sessionId")
	}
	if h.deps.StartTurn == nil {
		return "", errors.New("collab: turn starter unavailable")
	}
	parentID := strings.TrimSpace(req.ParentSessionID)
	parentHarness := ""
	pluginID := ""
	isTopLevelSpawn := false
	childHasHistory := false
	if h.rt.Data != nil && h.rt.Data.Store != nil {
		store := h.rt.Data.Store
		if childSum, err := store.Get(ctx, sid); err == nil {
			isTopLevelSpawn = !childSum.IsChild() && childSum.SessionKind() == session.SessionKindTop
			parentID = cmp.Or(parentID, strings.TrimSpace(childSum.ParentID()), strings.TrimSpace(childSum.SpawnOriginID()))
			pluginID = strings.TrimSpace(childSum.Owner)
			if pluginID == "" && childSum.SpawnedFromMeta != nil {
				pluginID = "plume.spawn-session"
			}
			childHasHistory = childSum.MessageCount > 0
		}
		if parentID != "" && !isTopLevelSpawn {
			if parentSum, err := store.Get(ctx, parentID); err == nil {
				parentHarness = strings.TrimSpace(parentSum.HarnessID)
			}
		}
	}
	launchCause := delivery.TurnCause{
		By:       delivery.CauseLaunch,
		SourceID: parentID,
		PluginID: pluginID,
	}
	if parentID != "" && h.rt.Collab != nil && h.rt.Collab.Causes() != nil {
		if cur, ok := h.rt.Collab.Causes().Current(parentID); ok {
			launchCause.Chain = cur.Chain
		}
	}
	if childHasHistory {
		if err := h.ensureHydratedSession(ctx, sid); err != nil {
			return "", err
		}
	}
	var (
		turnID string
		runErr error
	)
	if err := h.callUISync(ctx, func() {
		if h.app == nil {
			runErr = errors.New("collab: host app unavailable")
			return
		}
		mdl, err := h.ResolveTurnModelOnUI(req.Model, sid, parentID, parentHarness, isTopLevelSpawn)
		if err != nil {
			runErr = err
			return
		}
		view, created, viewErr := h.acquireSessionViewForTurnOnUI(sid)
		if viewErr != nil {
			runErr = viewErr
			return
		}
		// 因为这一轮的基础权限档位在下面发轮时从界面侧会话摘要读，所以启动方新给的档位（已落库）要先同步过来。
		if perm := req.PermissionMode; perm != "" {
			h.app.PatchSessionSummary(sid, func(s *session.Summary) { s.PermissionMode = perm })
		}
		isContinue := req.IsContinue && strings.TrimSpace(req.Prompt) == ""
		if !h.deps.StartTurn(view, req.Prompt, nil, isContinue, mdl, launchCause) {
			if created {
				h.app.DiscardNewSessionView(sid, view)
			}
			runErr = errors.New("collab: failed to start subsession turn")
			return
		}
		if h.turns != nil {
			turnID = h.turns.ActiveTurnID(sid)
		}
		turnID = cmp.Or(turnID, fmt.Sprintf("turn-%s-%d", sid, time.Now().UnixNano()))
	}); err != nil || runErr != nil {
		return "", cmp.Or(err, runErr)
	}
	return turnID, nil
}

// FindModelByIDOrModelID 须在 UI 主线程调用：按完整模型 ID 或 ModelID 查找可用模型。
func (h *Host) FindModelByIDOrModelID(id string) (state.ComposerModel, bool) {
	if h == nil || h.app == nil {
		return state.ComposerModel{}, false
	}
	if id = strings.TrimSpace(id); id != "" {
		if idx := h.app.ModelIndexByID(id); idx >= 0 {
			return h.app.Models[idx], true
		}
		if idx := slices.IndexFunc(h.app.Models, func(m state.ComposerModel) bool { return m.ModelID == id }); idx >= 0 {
			return h.app.Models[idx], true
		}
	}
	return state.ComposerModel{}, false
}

// ResolveTopLevelSpawnModel 须在 UI 主线程调用：按显式指定 → 会话自身 → 项目覆写 → 全局默认 → 活动模型链解析顶层派生模型。
func (h *Host) ResolveTopLevelSpawnModel(sessionID, pinnedID string) (state.ComposerModel, bool) {
	if h == nil || h.app == nil {
		return state.ComposerModel{}, false
	}
	if strings.TrimSpace(pinnedID) != "" {
		return h.FindModelByIDOrModelID(pinnedID)
	}
	own := ""
	cwd := strings.TrimSpace(h.app.SessionCWD(sessionID))
	proj := ""
	if sum, ok := h.app.FindSession(sessionID); ok {
		own = strings.TrimSpace(sum.Model)
		cwd = cmp.Or(strings.TrimSpace(sum.CWD), cwd)
	}
	if cwd != "" && h.app.ProjectModelOverrideFor != nil {
		proj = strings.TrimSpace(h.app.ProjectModelOverrideFor(cwd).DefaultModel)
	}
	for _, cand := range []string{own, proj, strings.TrimSpace(h.app.Prefs.Model)} {
		if idx := h.app.ModelIndexByID(cand); cand != "" && idx >= 0 {
			return h.app.Models[idx], true
		}
	}
	return h.app.ActiveModel()
}

// ResolveTurnModelOnUI 须在 UI 主线程调用：严格解析协作会话模型；显式绑定或父外部引擎缺失时拒绝静默回退。
func (h *Host) ResolveTurnModelOnUI(
	pinnedID, sessionID, parentID, parentHarness string,
	isTopLevelSpawn bool,
) (state.ComposerModel, error) {
	if h == nil || h.app == nil {
		return state.ComposerModel{}, errors.New("collab: no model configured to run subsession")
	}
	if id := strings.TrimSpace(pinnedID); id != "" {
		if m, ok := h.FindModelByIDOrModelID(id); ok {
			return m, nil
		}
		return state.ComposerModel{}, fmt.Errorf("collab: bound model/engine %q is unavailable; refusing silent fallback", id)
	}
	if sum, ok := h.app.FindSession(sessionID); ok && !sum.IsChild() && sum.SessionKind() == session.SessionKindTop {
		isTopLevelSpawn = true
	}
	if isTopLevelSpawn {
		if m, ok := h.ResolveTopLevelSpawnModel(sessionID, ""); ok {
			return m, nil
		}
		return state.ComposerModel{}, errors.New("collab: no model configured to run subsession")
	}
	wantHarness := strings.TrimSpace(parentHarness)
	parentModel := ""
	if parent, ok := h.app.FindSession(parentID); parentID != "" && ok {
		wantHarness = cmp.Or(wantHarness, strings.TrimSpace(parent.HarnessID))
		parentModel = strings.TrimSpace(parent.Model)
	}
	if wantHarness != "" {
		idx := slices.IndexFunc(h.app.Models, func(m state.ComposerModel) bool {
			return parentModel != "" && ModelHarnessID(m) == wantHarness && (m.Id == parentModel || m.ModelID == parentModel)
		})
		if idx < 0 {
			idx = slices.IndexFunc(h.app.Models, func(m state.ComposerModel) bool { return ModelHarnessID(m) == wantHarness })
		}
		if idx >= 0 {
			return h.app.Models[idx], nil
		}
		return state.ComposerModel{}, fmt.Errorf("collab: parent external engine %q is unavailable; refusing silent fallback", wantHarness)
	}
	for _, cand := range []string{sessionID, parentID} {
		if m, ok := h.app.ModelForSession(cand); cand != "" && ok {
			return m, nil
		}
	}
	if m, ok := h.app.ActiveModel(); ok {
		return m, nil
	}
	return state.ComposerModel{}, errors.New("collab: no model configured to run subsession")
}
