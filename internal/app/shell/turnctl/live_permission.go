// live_permission.go 让进行中的轮次跟上用户中途切的档位：开轮时给这一轮一个实时档位来源，
// 用户切档时由主线程更新它，并把新档位下不用再问的审批卡撤下、交回去按新档位重判。
package turnctl

import (
	"strings"
	"sync/atomic"

	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/shell/turnhost/sessionops"
	"plume/internal/core/agent"
	"plume/internal/core/workspace/project"
)

// livePermission 记着一轮进行中的会话此刻的基础档位（全局档、会话覆写与拍档自己的设置合起来）。
// 只有主线程在用户切档时写，后台在每一步、每个工具调用开始前和审批卡被重判时读，所以存成不可变快照整份替换。
type livePermission struct {
	state atomic.Pointer[liveBase]
	// 按目录叠上项目收紧后的结果：同一次切档、同一目录只读一次项目配置。
	tightened atomic.Pointer[liveTightened]
}

type liveBase struct {
	mode agent.PermissionMode
	rev  uint64
}

type liveTightened struct {
	cwd  string
	mode agent.PermissionMode
	rev  uint64
}

func newLivePermission(base agent.PermissionMode) *livePermission {
	l := &livePermission{}
	l.state.Store(&liveBase{mode: base})
	return l
}

// set 在主线程写入会话此刻的基础档位，变了才记一次切档。
func (l *livePermission) set(base agent.PermissionMode) {
	if cur := l.state.Load(); base != "" && base != cur.mode {
		l.state.Store(&liveBase{mode: base, rev: cur.rev + 1})
	}
}

// source 返回交给这一轮的实时来源：没切过档回 0；切过就按目录叠上项目配置的收紧。
func (l *livePermission) source(globalSnap project.GlobalSnapshot) func(cwd string) (agent.PermissionMode, uint64) {
	if l == nil {
		return nil
	}
	return func(cwd string) (agent.PermissionMode, uint64) {
		cur := l.state.Load()
		if cur.rev == 0 {
			return "", 0
		}
		if c := l.tightened.Load(); c != nil && c.rev == cur.rev && c.cwd == cwd {
			return c.mode, c.rev
		}
		mode := projectTightenedPermission(cwd, cur.mode, globalSnap)
		l.tightened.Store(&liveTightened{cwd: cwd, mode: mode, rev: cur.rev})
		return mode, cur.rev
	}
}

// projectTightenedPermission 和开轮时一样，用目录里的项目配置收紧基础档位（项目只能收紧，不能放宽）。
func projectTightenedPermission(cwd string, base agent.PermissionMode, globalSnap project.GlobalSnapshot) agent.PermissionMode {
	if cwd = strings.TrimSpace(cwd); cwd == "" {
		return base
	}
	globalSnap.PermissionMode = string(base)
	eff, _ := project.EffectivePermission(string(base), project.LoadProjectConfigWithGlobal(cwd, globalSnap).PermissionMode)
	return agent.NormalizePermissionMode(agent.PermissionMode(eff))
}

// trackLivePermission 在主线程登记这一轮的实时档位，并补上开轮快照之后用户可能已经切过的档。
func (t *Controller) trackLivePermission(sessionID string, l *livePermission) {
	if sessionID == "" || l == nil {
		return
	}
	if t.livePerms == nil {
		t.livePerms = map[string]*livePermission{}
	}
	t.livePerms[sessionID] = l
	l.set(sessionops.ResolveSessionBasePermission(t.App, sessionID))
}

// untrackLivePermission 在主线程注销这一轮的实时档位；同一会话已经换成新一轮的不动。
func (t *Controller) untrackLivePermission(sessionID string, l *livePermission) {
	if t.livePerms[sessionID] == l {
		delete(t.livePerms, sessionID)
	}
}

// ApplyPermissionChange 在用户切档后由主线程调用，让进行中的轮次立刻按新档位走：后面的工具调用按新档位判；
// 已弹出还没处理的审批卡，新档位下不用再问的撤掉，交回去重判（完全访问直接做，帮我批准日常的做、风险的拦下）。
// 群里各拍档按自己实际生效的档位算，拍档自己设了「请求批准」的卡照旧留着。
func (t *Controller) ApplyPermissionChange() {
	for sid, l := range t.livePerms {
		l.set(sessionops.ResolveSessionBasePermission(t.App, sid))
	}
	chattools.RejudgeApprovals(t.App, func(sessionID string) bool {
		if _, running := t.livePerms[sessionID]; !running {
			return false
		}
		mode, _, _ := t.EffectivePermissionForSession(sessionID)
		return mode != agent.PermissionAsk
	})
}
