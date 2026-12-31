// session_permission.go 在主线程解析会话自己的权限选择与来源链上的收紧，并在分叉、派生和来源被删时把收紧留给新会话；
// 核心入口为 SessionOwnPermission、InheritedPermissionLock 与 KeepPermissionLocksOnDelete。
package sessionops

import (
	"context"
	"log"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/session"
	"plume/internal/core/workspace/approval"
	"plume/internal/infra/locales"
)

// maxPermissionLineage 是沿来源链求权限的最大层数。正常链路远短于它，超过时只可能是数据成环，按请求批准处理。
const maxPermissionLineage = 64

func sessionStore(a *state.App) *session.Store {
	if a == nil || a.RT == nil || a.RT.Data == nil {
		return nil
	}
	return a.RT.Data.Store
}

// SessionOwnPermission 须在主线程调用：返回会话自己设过的权限档位，空串表示没单独设过、跟随来源或全局。
// 先看打开会话时读到的内存投影，再看随列表一起载入的摘要。两处都没有而又有会话库时 known 为 false：
// 库里可能锁过、只是还没读到，调用方不得当成“没设过”。
func SessionOwnPermission(a *state.App, sessionID string) (choice approval.PermissionMode, known bool) {
	if a == nil {
		return "", false
	}
	if entry, ok := a.AgentRuntime.Workflow.SessionPerm(sessionID); ok && entry.Hydrated {
		return entry.Choice, true
	}
	if sum, ok := a.FindSession(sessionID); ok {
		if stored, ok := sum.OwnPermissionChoice(); ok {
			if stored == "" {
				return "", true
			}
			return approval.NormalizeMode(approval.PermissionMode(stored)), true
		}
	}
	return "", sessionStore(a) == nil
}

// sessionPermissionCeilings 返回会话的角色上限与插件启动时给的上限，两者都只收紧、不放宽。
func sessionPermissionCeilings(a *state.App, sum session.Summary, sessionID string) (role, spawn approval.PermissionMode) {
	spawn = approval.NormalizeCapMode(approval.PermissionMode(sum.PermissionMode))
	if a.RT == nil || a.RT.Agent == nil {
		return "", spawn
	}
	if resolve := a.RT.Agent.RoleResolver(); resolve != nil {
		if binding := resolve(sessionID); binding != nil {
			role = binding.PermissionCeiling
		}
	}
	return role, spawn
}

// InheritedPermissionLock 须在主线程调用：算出从 sourceID 分叉或派生的新会话该带走的收紧，来源不比全局更严时返回空串。
// 只看会话层面的限制（自己的选择、角色与启动上限），不含项目配置，因为新会话会在自己的目录里重新套用项目上限，
// 写成它自己的选择反而会在项目放开后还锁着。
// known 为 false 表示链上有会话还没读到，此时返回请求批准；要长期保存的调用方应跳过，让新会话继续实时跟随来源。
func InheritedPermissionLock(a *state.App, sourceID string) (lock approval.PermissionMode, known bool) {
	if a == nil {
		return "", false
	}
	global := a.Prefs.ResolvedPermissionMode()
	mode, limit := global, approval.PermissionMode("")
	sid := strings.TrimSpace(sourceID)
	for range maxPermissionLineage {
		sum, listed := a.FindSession(sid)
		if !listed {
			break
		}
		choice, ok := SessionOwnPermission(a, sid)
		if !ok {
			return approval.PermissionAsk, false
		}
		role, spawn := sessionPermissionCeilings(a, sum, sid)
		limit = approval.Tighter(limit, approval.Tighter(role, spawn))
		if choice != "" {
			mode = choice
			break
		}
		sid = strings.TrimSpace(sum.ParentID())
	}
	if mode = approval.Tighter(mode, limit); approval.Rank(mode) < approval.Rank(global) {
		return mode, true
	}
	return "", true
}

// InheritsSessionPermission 须在主线程调用：报告 sessionID 的权限此刻是否经来源链实时跟随 ancestorID；
// 链上有会话单独设过权限时，更上层的变化到不了它。
func InheritsSessionPermission(a *state.App, sessionID, ancestorID string) bool {
	sid := strings.TrimSpace(sessionID)
	for range maxPermissionLineage {
		if own, known := SessionOwnPermission(a, sid); known && own != "" {
			return false
		}
		sum, ok := a.FindSession(sid)
		if !ok {
			return false
		}
		sid = strings.TrimSpace(sum.ParentID())
		if sid == "" || sid == ancestorID {
			return sid != ""
		}
	}
	return false
}

// KeepPermissionLocksOnDelete 须在主线程、来源会话的摘要和内存投影被清掉之前调用：
// 把仍靠被删会话保持收紧的存活会话改成自己锁着，来源没了也不会退回更宽的全局档位。
func KeepPermissionLocksOnDelete(a *state.App, removed map[string]bool) {
	if a == nil || len(removed) == 0 {
		return
	}
	kept := map[string]approval.PermissionMode{}
	for _, sum := range a.Sessions {
		source := strings.TrimSpace(sum.ParentID())
		if removed[sum.ID] || !removed[source] {
			continue
		}
		if own, known := SessionOwnPermission(a, sum.ID); !known || own != "" {
			continue
		}
		if lock, _ := InheritedPermissionLock(a, source); lock != "" {
			kept[sum.ID] = lock
		}
	}
	store := sessionStore(a)
	for sid, lock := range kept {
		entry := a.AgentRuntime.Workflow.BeginSessionPermChange(sid, lock, store != nil)
		patchSummaryPermission(a, sid, lock)
		if store != nil {
			persistTightenedPermission(a, store, sid, lock, entry.Rev, true)
		}
	}
}

// ApplySyncedPermissionChoices 须在主线程调用：把后台核对出的权限投影写回会话列表。
// 本次运行里已经读到或改过的会话以内存投影为准，不被核对时的旧值盖掉。
func ApplySyncedPermissionChoices(a *state.App, changed map[string]string) {
	if a == nil {
		return
	}
	for sid, stored := range changed {
		if entry, ok := a.AgentRuntime.Workflow.SessionPerm(sid); ok && entry.Hydrated {
			patchSummaryPermission(a, sid, entry.Choice)
			continue
		}
		if sum, ok := a.FindSession(sid); ok && sum.PermissionChoice != stored {
			a.PatchSessionSummary(sid, func(row *session.Summary) { row.PermissionChoice = stored })
		}
	}
}

// patchSummaryPermission 让列表里的摘要跟上会话自己的最新选择，内存投影随视图释放后仍能读到同一个值。
func patchSummaryPermission(a *state.App, sessionID string, choice approval.PermissionMode) {
	sum, ok := a.FindSession(sessionID)
	if !ok {
		return
	}
	next := sum
	next.SetOwnPermissionChoice(string(choice))
	if next.PermissionChoice != sum.PermissionChoice {
		a.PatchSessionSummary(sessionID, func(row *session.Summary) { row.PermissionChoice = next.PermissionChoice })
	}
}

// persistTightenedPermission 把已经在内存里收紧的选择异步写库，写完经 SubmitSessionWrite 切回主线程收尾。
// 写盘失败时绝不把权限悄悄升回旧档位，保留已收紧的内存态并向用户弹错提示。
func persistTightenedPermission(
	a *state.App,
	store *session.Store,
	sessionID string,
	choice approval.PermissionMode,
	rev uint64,
	tightened bool,
) {
	if !state.SubmitSessionWrite(a.RT, func() (struct{}, error) {
		err := store.SetSessionPermissionMode(context.Background(), sessionID, string(choice), tightened)
		return struct{}{}, err
	}, func(_ struct{}, err error) {
		_, _ = a.AgentRuntime.Workflow.CompleteSessionPermSave(sessionID, rev)
		if err != nil {
			log.Printf("plume: persist tightened permission for session %q failed: %v", sessionID, err)
			a.PushToast(ui.Toast{Title: locales.PermSessionSaveFailedToast(err.Error()), Type: "error"})
		}
	}) {
		_, _ = a.AgentRuntime.Workflow.CompleteSessionPermSave(sessionID, rev)
	}
}
