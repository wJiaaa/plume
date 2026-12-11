// collab_wire.go 将 L1 delivery.CollabHub 接入桌面端主线程调度与 Agent 步骤边界：
// 负责空闲目标会话自动唤醒、10 轮熔断提示、信件保信/结清重绘以及会话截断时的作废与重复检测清理。
package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	chatmodelmenu "plume/internal/app/chat/modelmenu"
	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/shell/turnhost"
	sidebarproj "plume/internal/app/sidebar/projects"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/infra/locales"
	"plume/internal/plugin/runtime/capext"
)

func (a *app) wireCollabHub() {
	if a == nil || a.RT == nil {
		return
	}
	hub := a.RT.Collab.Hub()
	if a.RT.Agent != nil && hub != nil {
		a.RT.Agent.SetCollabHub(hub)
	}
	if a.turns != nil {
		a.turns.WakeCollabSession = func(sid string) {
			a.wakeCollabSessionOnUI(sid)
		}
	}
	if a.sessions != nil {
		a.sessions.OnSessionLoaded = func(sid string) {
			if a.RT != nil && a.RT.Collab != nil && a.RT.Collab.Hub() != nil && a.RT.Collab.Hub().ReadyCount(sid) > 0 {
				a.wakeCollabSessionOnUI(sid)
			}
		}
	}
	if hub != nil {
		rt := a.RT
		hub.SetCallbacks(delivery.CollabHubCallbacks{
			OnWake: func(sessionID string, _ delivery.ReadyKind) {
				if strings.TrimSpace(sessionID) == "" {
					return
				}
				rt.Dispatch(func() {
					a.wakeCollabSessionOnUI(sessionID)
				})
			},
			OnAutoWakeLimitHit: func(sessionID string) {
				if strings.TrimSpace(sessionID) == "" {
					return
				}
				rt.Dispatch(func() {
					title := a.sessions.SessionTitleByID(sessionID)
					a.PushToast(ui.Toast{
						ID:       "collab-autowake-limit-" + sessionID,
						Title:    fmt.Sprintf("%s · %d", title, delivery.AutoWakeLimit),
						Type:     "warning",
						Action:   locales.AppToastJump(),
						OnAction: func() { a.sessions.OpenSession(sessionID) },
					})
				})
			},
			OnLetterHeld: func(_ string, _ []delivery.PeerLetter) {
				rt.Dispatch(func() { a.Signals.Notify(kit.DomainChat) })
			},
			OnLetterClosed: func(_ string, _ []delivery.PeerLetter) {
				rt.Dispatch(func() { a.Signals.Notify(kit.DomainChat) })
			},
		})
	}
	if a.RT.Data.Store != nil {
		rt := a.RT
		a.RT.Data.Store.OnTruncated(func(sessionID string, removedToolCallIDs []string) {
			if sessionID == "" {
				return
			}
			if rt.Agent != nil {
				rt.Agent.ResetRepetitionWatch(sessionID)
			}
			if rt.Collab.Hub() != nil {
				for _, callID := range removedToolCallIDs {
					if callID != "" {
						rt.Collab.Hub().InvalidateItem(sessionID, callID)
					}
				}
			}
		})
	}
}

// wakeCollabSessionOnUI 仅在主线程调用：若目标会话空闲且模型可用，则取出协作就绪批次并启动一轮后台跟进；
// 若会话正在运行则保留在 ready 队列，由 Agent.SendTurn 在下一个步骤边界消费。
func (a *app) wakeCollabSessionOnUI(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" || a == nil || a.RT == nil || a.RT.Collab == nil || a.RT.Collab.Hub() == nil || a.turns == nil {
		return
	}
	summary, found := a.FindSession(sid)
	if !found || summary.Archived {
		return
	}
	v := a.Views[sid]
	if v != nil && v.Cancel != nil {
		// 外部引擎运行中优先经 SteerEngineTurn 实时注入；原生引擎继续留待 Agent.SendTurn 步骤边界消费。
		a.turns.TrySteerActiveEngineCollab(v, a.RT.Collab.Hub())
		return
	}
	if v != nil && (v.Disposed || v.Loading || v.Truncating || v.Compacting) {
		return
	}
	if _, ok := chatmodelmenu.ModelForSession(&a.App, a.turns.ChatModelMenu, sid); !ok {
		return
	}
	if v == nil {
		if a.RT.Collab.Hub().ReadyCount(sid) == 0 {
			return
		}
		// 存在持久化存储时先走正式加载流程，防止空壳 SessionView 占坑后导致历史消息与队列在 UI 中隐身。
		if a.RT.Data.Store != nil && a.sessions != nil {
			a.sessions.ShowSession(sid)
			return
		}
		if a.Views == nil {
			a.Views = map[string]*state.SessionView{}
		}
		v = &state.SessionView{
			Id:            sid,
			GroupExpanded: map[string]bool{},
			QnavHovered:   -1,
		}
		a.Views[sid] = v
	}
	batch, ok := a.RT.Collab.Hub().ConsumeBoundary(sid, true, nil, true)
	if !ok || batch.Empty() {
		return
	}
	var meta *session.RecordDeliveryMeta
	if ds, hasMeta := batch.DeliverySummary(); hasMeta {
		meta = &session.RecordDeliveryMeta{Kind: ds.Kind, SourceSession: ds.SourceSession, Status: ds.Status, Summary: ds.Summary, Details: ds.Details}
	}
	a.turns.DeliverBackgroundBatchToView(v, batch.Text, meta)
	if v.Cancel == nil && len(v.Queue) == 0 {
		a.RT.Collab.Hub().RestoreHeld(sid, batch)
	}
}

func (h *capextHost) ScanUsage(ctx context.Context, req capext.UsageScanRequest) (json.RawMessage, error) {
	if h.store == nil {
		return nil, errors.New("session store unavailable")
	}
	parseMs := func(raw string) int64 {
		if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
			return t.UnixMilli()
		}
		return 0
	}
	recs, err := h.store.QuerySpend(ctx, parseMs(req.SinceRFC), parseMs(req.UntilRFC))
	if err != nil {
		return nil, err
	}
	var n, in, out, cr, cw int
	var cost float64
	for _, r := range recs {
		if req.SessionID == "" || r.SessionID == req.SessionID {
			n++
			in += r.Input
			out += r.Output
			cr += r.CacheRead
			cw += r.CacheWrite
			cost += r.Cost
		}
	}
	return marshalHostActionJSON(map[string]any{"entries": n, "totalCost": cost, "inputTokens": in, "outputTokens": out, "cacheReadTokens": cr, "cacheWriteTokens": cw})
}

func (h *capextHost) collectChanges(ctx context.Context, sid string) (session.Summary, filechanges.Summary, error) {
	if h.rt.Data.FileChanges == nil || h.store == nil {
		return session.Summary{}, filechanges.Summary{}, errors.New("file changes unavailable")
	}
	sum, err := h.store.Get(ctx, sid)
	if err != nil {
		return sum, filechanges.Summary{}, err
	}
	msgs, err := h.store.Messages(ctx, sid)
	if err != nil {
		return sum, filechanges.Summary{}, err
	}
	var refs []*llm.FileChangeRef
	for _, m := range msgs {
		for _, res := range m.ToolResults() {
			if res.Changes != nil {
				refs = append(refs, res.Changes)
			}
		}
	}
	return sum, h.rt.Data.FileChanges.CollectTurnSummary(sid, sum.CWD, refs), nil
}

func (h *capextHost) List(ctx context.Context, sid string) (any, error) {
	_, summary, err := h.collectChanges(ctx, sid)
	return summary.Files, err
}

func (h *capextHost) Include(_ context.Context, sid, path string) error {
	if h.rt.Data.FileChanges == nil || h.rt.Data.FileChanges.Store == nil {
		return errors.New("file changes unavailable")
	}
	release, cur, stat, warn, err := h.rt.Data.FileChanges.CaptureBeforeToolWrite(path, h.dataDir)
	if err != nil {
		return err
	}
	defer release()
	if warn != "" {
		return errors.New(warn)
	}
	if cur == nil {
		return os.ErrNotExist
	}
	_, err = h.rt.Data.FileChanges.Store.Record(sid, path, nil, cur, filechanges.SourceCommand, nil, stat)
	return err
}

func (h *capextHost) Revert(ctx context.Context, sid, path string) error {
	sum, summary, err := h.collectChanges(ctx, sid)
	if err != nil {
		return err
	}
	want, ids := workspace.Canonical(path), []string(nil)
	for _, f := range summary.Files {
		if workspace.Canonical(f.Path) == want || f.Path == path {
			ids = append(ids, f.ChangeIDs...)
		}
	}
	if len(ids) == 0 {
		return fmt.Errorf("no recorded file changes for %q", path)
	}
	var running []string
	if err = h.runUI(ctx, func() { running = turnhost.RunningCWDs(&h.app.App, sid) }); err != nil {
		return err
	}
	_, err = h.rt.Data.FileChanges.UndoFiles(sid, sum.CWD, ids, running)
	return err
}

// resolvePluginUIRequest 统一处理隔离 HTML 视图经 window.plume.resolveRequest 提交的人工审批、问答与计划决议。
func (a *app) resolvePluginUIRequest(ctx context.Context, _, _, requestID, decision string, payload json.RawMessage) (json.RawMessage, error) {
	if a == nil || a.RT == nil {
		return nil, errors.New("host runtime unavailable")
	}
	reqID := strings.TrimSpace(requestID)
	if reqID == "" {
		return nil, errors.New("requestId is required")
	}
	var opErr error
	if !a.RT.CallUI(ctx, func() {
		pa := findPendingApproval(a.Overlays.Approvals, "", reqID)
		if pa == nil {
			opErr = fmt.Errorf("request %q not found: %w", reqID, os.ErrNotExist)
			return
		}
		dec := strings.ToLower(strings.TrimSpace(decision))
		switch pa.Kind {
		case "", statewf.RequestKindApproval:
			resolved, err := a.resolvePluginApprovalDecision(pa, dec, payload)
			if err != nil {
				opErr = err
				return
			}
			chattools.ResolveApproval(&a.App, reqID, resolved)
		case statewf.RequestKindQuestion:
			var r statewf.AskUserReply
			if dec == "decline" {
				r.Declined = true
			} else if len(bytes.TrimSpace(payload)) > 0 {
				if err := json.Unmarshal(payload, &r); err != nil || (r.Answer == nil && !r.Skipped && !r.Declined) {
					if err = json.Unmarshal(payload, &r.Answer); err != nil {
						opErr = err
						return
					}
				}
			}
			turnhost.ResolveAskUser(&a.App, reqID, r)
		case statewf.RequestKindPlan:
			var r statewf.PlanReply
			if dec == "decline" {
				r.Declined = true
			} else {
				if len(bytes.TrimSpace(payload)) > 0 {
					if err := json.Unmarshal(payload, &r); err != nil {
						opErr = err
						return
					}
				}
				if dec == "allowauto" {
					r.Accept, r.EnableAuto = true, true
				} else if !r.Declined && !r.Accept && strings.TrimSpace(r.Feedback) == "" {
					r.Accept = true
				}
				if r.EnableAuto && a.IsStewardActiveNow() {
					opErr = fmt.Errorf("steward active: allowAuto is forbidden: %w", os.ErrPermission)
					return
				}
			}
			turnhost.ResolvePlanApproval(&a.App, reqID, r)
		default:
			opErr = fmt.Errorf("unsupported request kind %q", pa.Kind)
		}
	}) {
		return nil, uiDispatchErr(ctx)
	}
	if opErr != nil {
		return nil, opErr
	}
	return marshalHostActionJSON(map[string]any{"ok": true, "requestId": reqID, "decision": decision})
}

func (a *app) resolvePluginApprovalDecision(pa *state.PendingApproval, dec string, payload json.RawMessage) (agent.ApprovalDecision, error) {
	if len(bytes.TrimSpace(payload)) > 0 {
		var body struct {
			Decision string `json:"decision"`
		}
		if json.Unmarshal(payload, &body) == nil && strings.TrimSpace(body.Decision) != "" && (dec == "" || dec == "answer") {
			dec = strings.ToLower(strings.TrimSpace(body.Decision))
		}
	}
	switch dec {
	case "decline", "deny", "reject":
		return agent.DecisionDeny, nil
	case "answer", "allow_once", "once", "":
		if a.isProtectedPluginApproval(pa) {
			return agent.DecisionDeny, fmt.Errorf("protected approval cannot be approved by plugin: %w", os.ErrPermission)
		}
		return agent.DecisionAllowOnce, nil
	case "allowauto", "always_allow", "always":
		if a.IsStewardActiveNow() {
			return agent.DecisionDeny, fmt.Errorf("steward active: always_allow is forbidden: %w", os.ErrPermission)
		}
		if a.isProtectedPluginApproval(pa) || !pa.Req.AllowAlways {
			return agent.DecisionDeny, fmt.Errorf("protected or non-repeatable approval cannot use always_allow: %w", os.ErrPermission)
		}
		return agent.DecisionAlwaysAllow, nil
	default:
		return agent.DecisionDeny, fmt.Errorf("unsupported approval decision %q", dec)
	}
}

func (a *app) isProtectedPluginApproval(pa *state.PendingApproval) bool {
	if pa == nil || pa.Req.IsEscalation {
		return true
	}
	scope := sidebarproj.ScopeForSession(&a.App, pa.Req.SessionID)
	if strings.TrimSpace(scope.DataDir) == "" {
		scope.DataDir = a.DataDir
	}
	isEsc, isDataDir := agent.IsProtectedApproval(scope, pa.Req)
	return isEsc || isDataDir
}

func parseHostBadgeCount(payload map[string]any) int {
	for _, k := range []string{"count", "badge", "value"} {
		switch x := payload[k].(type) {
		case float64:
			if !math.IsNaN(x) && !math.IsInf(x, 0) {
				return max(0, int(x))
			}
		case int:
			return max(0, x)
		case int64:
			return max(0, int(x))
		case string:
			if n, err := strconv.Atoi(strings.TrimSpace(x)); err == nil {
				return max(0, n)
			}
		}
	}
	return 0
}

func parseHostBool(payload map[string]any, keys ...string) bool {
	for _, k := range keys {
		if v, ok := payload[k].(bool); ok {
			return v
		}
	}
	return false
}
