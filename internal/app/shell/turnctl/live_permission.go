// live_permission.go 管理运行中轮次的原子实时权限快照、单会话/全局分流热切档与外部引擎双向/Fail-Closed 同步。
package turnctl

import (
	"cmp"
	"context"
	"strings"
	"sync/atomic"

	"github.com/egoist/mygo/ui"

	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/shell/turnhost/sessionops"
	sidebarproj "plume/internal/app/sidebar/projects"
	"plume/internal/app/state"
	"plume/internal/core/workspace/approval"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
	turnengine "plume/internal/plugin/engine"
)

// livePermission 持有一轮进行中会话此刻的原子权限求值输入与单调代际（rev 从 1 起步）：
// 仅主线程写，后台在每步、每个工具调用与审批重判时无锁读，并按 (rev, cwd) 缓存叠加项目上限后的结果。
type livePermission struct {
	state     atomic.Pointer[livePermBase]
	tightened atomic.Pointer[livePermCached]
}

type livePermBase struct {
	inputs approval.PermissionInputs
	rev    uint64
}

type livePermCached struct {
	cwd string
	res approval.PermissionResolution
	rev uint64
}

func newLivePermission(inputs approval.PermissionInputs) *livePermission {
	l := &livePermission{}
	l.state.Store(&livePermBase{inputs: inputs, rev: 1})
	return l
}

// update 在主线程以最新五层输入更新实时快照：仅当输入实际变化时推进单调代际，返回前后生效快照与最新代际。
func (l *livePermission) update(inputs approval.PermissionInputs) (prev approval.PermissionResolution, next approval.PermissionResolution, rev uint64) {
	if l == nil {
		res := approval.ResolvePermission(inputs)
		return res, res, 1
	}
	cur := l.state.Load()
	prev = approval.ResolvePermission(cur.inputs)
	next = approval.ResolvePermission(inputs)
	if inputs == cur.inputs {
		return prev, next, cur.rev
	}
	nextRev := cur.rev + 1
	l.state.Store(&livePermBase{inputs: inputs, rev: nextRev})
	return prev, next, nextRev
}

// currentInputs 返回当前已发布的五层输入快照（供主线程刷新时保留本轮 Attendance/PlanReadOnly/TurnOnly）。
func (l *livePermission) currentInputs() approval.PermissionInputs {
	if l == nil {
		return approval.PermissionInputs{}
	}
	if cur := l.state.Load(); cur != nil {
		return cur.inputs
	}
	return approval.PermissionInputs{}
}

// source 返回交给单轮 Agent / TurnEngine 的唯一实时权限源（按目标 cwd 叠加 .plume/config.json 上限，归口 approval.ResolvePermission）。
func (l *livePermission) source(globalSnap project.GlobalSnapshot) func(cwd string) (approval.PermissionResolution, uint64) {
	if l == nil {
		return nil
	}
	return func(cwd string) (approval.PermissionResolution, uint64) {
		cur := l.state.Load()
		cleanCWD := strings.TrimSpace(cwd)
		if c := l.tightened.Load(); c != nil && c.rev == cur.rev && c.cwd == cleanCWD {
			return c.res, c.rev
		}
		in := cur.inputs
		if cleanCWD != "" {
			probe := globalSnap
			probe.PermissionMode = string(approval.ResolvePermission(in).Mode)
			cfg := project.LoadProjectConfigWithGlobal(cleanCWD, probe)
			in.ProjectCap = approval.NormalizeCapMode(approval.PermissionMode(cfg.PermissionMode))
		}
		res := approval.ResolvePermission(in)
		l.tightened.Store(&livePermCached{cwd: cleanCWD, res: res, rev: cur.rev})
		return res, cur.rev
	}
}

// trackLivePermission 在主线程登记本轮实时权限源，并补齐开轮快照之后用户可能已完成的切档。
func (t *Controller) trackLivePermission(sessionID string, l *livePermission) {
	if t == nil || sessionID == "" || l == nil {
		return
	}
	if t.livePerms == nil {
		t.livePerms = map[string]*livePermission{}
	}
	t.livePerms[sessionID] = l
	nextIn := t.liveInputsForSession(sessionID, l.currentInputs())
	_, _, _ = l.update(nextIn)
}

// untrackLivePermission 在主线程注销本轮实时权限源；同一会话已切至新一轮时不动。
func (t *Controller) untrackLivePermission(sessionID string, l *livePermission) {
	if t != nil && t.livePerms[sessionID] == l {
		delete(t.livePerms, sessionID)
	}
}

func (t *Controller) liveInputsForSession(sessionID string, prev approval.PermissionInputs) approval.PermissionInputs {
	a := t.App
	cwd := strings.TrimSpace(a.SessionCWD(sessionID))
	var projectCap approval.PermissionMode
	if cwd != "" {
		cfg := sidebarproj.EffectiveProjectConfigFor(a, cwd)
		projectCap = approval.NormalizeCapMode(approval.PermissionMode(cfg.PermissionMode))
	}
	return sessionops.ResolveSessionPermissionInputs(
		a,
		sessionID,
		cwd,
		projectCap,
		prev.Attendance,
		prev.PlanReadOnly && turnhost.IsSessionEffectivePlanMode(a, sessionID),
		prev.TurnOnly,
	)
}

// refreshLivePermissionSnapshot 在计划模式退出等仅改变只读约束的节点原地刷新实时权限快照，
// 避免后续单对话/全局切档读取到过期 PlanReadOnly=true 而向外部引擎回推只读触发误收紧取消。
func (t *Controller) refreshLivePermissionSnapshot(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if t == nil || t.App == nil || sid == "" {
		return
	}
	if l := t.livePerms[sid]; l != nil {
		_, _, _ = l.update(t.liveInputsForSession(sid, l.currentInputs()))
	}
}

// ApplySessionPermissionChange 在单对话权限切换生效后由主线程调用：
//   - 仅更新目标会话（及其未设独立覆盖的运行中子会话）的实时权限快照；
//   - 仅当 Rank(after) > Rank(before)（放宽权限）时才重判该会话待审卡，收紧时保留已在屏审批卡不闪烁；
//   - 若目标会话正运行外部插件引擎，推送 OpEngineTurnPermission（放宽不支持时轻提示下轮生效，收紧失败时 Fail-Closed 取消在途回合）。
func (t *Controller) ApplySessionPermissionChange(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if t == nil || t.App == nil || sid == "" {
		return
	}
	t.applyLivePermissionForSession(sid)
	// 若存在未设独立覆盖且继承自该父会话的运行中子会话，同步级联刷新。
	for childSID := range t.livePerms {
		if childSID == sid {
			continue
		}
		if entry, ok := t.App.AgentRuntime.Workflow.SessionPerm(childSID); ok && entry.Choice != "" {
			continue
		}
		if sum, ok := t.App.FindSession(childSID); ok && strings.TrimSpace(sum.ParentID()) == sid {
			t.applyLivePermissionForSession(childSID)
		}
	}
}

// ApplyDefaultPermissionChange 在全局默认权限档位落盘后由主线程调用：
// 仅更新跟随默认（Choice == ""）的进行中会话，不干扰已显式单对话覆盖的会话。
func (t *Controller) ApplyDefaultPermissionChange() {
	if t == nil || t.App == nil {
		return
	}
	for sid := range t.livePerms {
		if entry, ok := t.App.AgentRuntime.Workflow.SessionPerm(sid); ok && entry.Choice != "" {
			continue
		}
		t.applyLivePermissionForSession(sid)
	}
}

func (t *Controller) applyLivePermissionForSession(sessionID string) {
	l := t.livePerms[sessionID]
	if l == nil {
		return
	}
	nextIn := t.liveInputsForSession(sessionID, l.currentInputs())
	prevRes, nextRes, nextGen := l.update(nextIn)
	relaxed := approval.Rank(nextRes.Mode) > approval.Rank(prevRes.Mode)
	changed := nextRes.Mode != prevRes.Mode || nextRes.ReadOnly != prevRes.ReadOnly

	if relaxed {
		chattools.RejudgeApprovals(t.App, func(pa *state.PendingApproval) bool {
			return pa != nil && pa.Req.SessionID == sessionID
		})
	}
	if changed {
		if run, ok := t.lookupActiveEngine(sessionID); ok {
			t.syncExternalPermissionAsync(run, nextRes, nextGen)
		}
	}
}

func (t *Controller) syncExternalPermissionAsync(run turnengine.ActiveRun, nextRes approval.PermissionResolution, nextGen uint64) {
	if t == nil || t.App == nil || t.EngineRunner == nil {
		return
	}
	a, rt, runner := t.App, t.App.RT, t.EngineRunner
	parentCtx := context.Background()
	if rt != nil {
		parentCtx = cmp.Or(rt.LifeCtx, parentCtx)
	}
	doSync := func() {
		syncRes := turnengine.SyncExternalTurnPermission(parentCtx, runner, run, nextRes, nextGen)
		switch {
		case syncRes.TurnCancelled:
			if rt != nil {
				rt.PostUI(func() {
					a.PushToast(ui.Toast{Title: locales.PermExternalTightenCancelledToast(), Type: "warning"})
				})
			}
		case syncRes.DeferredNotice:
			if rt != nil {
				rt.PostUI(func() {
					a.PushToast(ui.Toast{Title: locales.PermExternalDeferredToast(), Type: "info"})
				})
			}
		}
	}
	if rt != nil && rt.HasDispatch() {
		rt.Spawn(doSync)
		return
	}
	doSync()
}
