// collab_child_panes.go 提供侧边聊天与子智能体面板共享的子会话归属校验与会话时间戳提取辅助函数。
package turnhost

import (
	"context"
	"strings"
	"time"

	"plume/internal/app/state"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/session"
	"plume/internal/ui/engines/pluginsurface"
)

const (
	collabSideChatPluginID  = "plume.side-chat"
	collabSubagentsPluginID = "plume.subagents"
)

func collabChildOwnerMatches(pluginID, resolvedOwner string, hasTask bool, taskRec delivery.TaskRecord, gotParent string) bool {
	pid := strings.TrimSpace(pluginID)
	owner := strings.TrimSpace(resolvedOwner)
	taskOwner := strings.TrimSpace(taskRec.Owner)
	validTaskForParent := hasTask && strings.TrimSpace(taskRec.ParentSessionID) == gotParent

	switch {
	case strings.EqualFold(pid, collabSideChatPluginID):
		return strings.EqualFold(owner, collabSideChatPluginID)
	case strings.EqualFold(pid, collabSubagentsPluginID):
		if owner != "" {
			return strings.EqualFold(owner, collabSubagentsPluginID)
		}
		if !validTaskForParent {
			return false
		}
		if taskOwner != "" && !strings.EqualFold(taskOwner, collabSubagentsPluginID) {
			return false
		}
		return taskRec.Origin == "" || taskRec.Origin == delivery.TaskOriginLocal
	case pid == "":
		if owner != "" && !strings.EqualFold(owner, collabSideChatPluginID) && !strings.EqualFold(owner, collabSubagentsPluginID) {
			return false
		}
		if owner != "" && validTaskForParent && taskOwner != "" && !strings.EqualFold(owner, taskOwner) {
			return false
		}
		if owner == "" && validTaskForParent && taskOwner != "" &&
			!strings.EqualFold(taskOwner, collabSideChatPluginID) && !strings.EqualFold(taskOwner, collabSubagentsPluginID) {
			return false
		}
		return true
	default:
		return owner != "" && strings.EqualFold(owner, pid)
	}
}

// VerifyChildSessionOwnership 在主线程先验证 childID 的真实父会话与来源模块归属，全部通过后才按存储结果补齐摘要。
// 若 OnSessionCreated 尚未把新建子会话写入内存，则同步回查 SQLite Store 并在校验通过后经 InsertSessionSummary 补齐，
// 绝不在此处用 EnsureSessionView 预占未水合空壳视图，交由 ChildPane 挂载后统一经 ShowSession 加载历史；
// 也绝不在校验失败时写入状态或仅凭 TaskLedger 伪造数据库摘要。
func VerifyChildSessionOwnership(a *state.App, pluginID, ownerSessionID, sessionID, childID string, allowRebind bool) bool {
	cid := strings.TrimSpace(childID)
	if a == nil || cid == "" {
		return false
	}
	if existing := a.Views[cid]; existing != nil && existing.Disposed {
		return false
	}
	sum, found, fromStore := lookupChildSessionForOwnership(a, cid)
	gotParent, resolvedOwner := "", ""
	if found {
		gotParent = strings.TrimSpace(sum.ParentID())
		resolvedOwner = strings.TrimSpace(sum.Owner)
	}
	var (
		taskRec delivery.TaskRecord
		hasTask bool
	)
	if a.RT != nil && a.RT.Collab != nil && a.RT.Collab.Tasks() != nil {
		taskRec, hasTask = a.RT.Collab.Tasks().FindBySession(cid)
		if gotParent == "" && hasTask {
			gotParent = strings.TrimSpace(taskRec.ParentSessionID)
		}
	}
	if gotParent == "" || !childParentMatches(gotParent, strings.TrimSpace(a.ActiveSessionID()), ownerSessionID, sessionID, allowRebind) {
		return false
	}
	if !collabChildOwnerMatches(pluginID, resolvedOwner, hasTask, taskRec, gotParent) {
		return false
	}
	if fromStore {
		// 待删会话拒绝补齐摘要，且不预占未水合空壳视图，避免后续 ShowSession 跳过 SQLite 历史加载。
		if a.SessionList.PendingDeletes[sum.ID] {
			return false
		}
		if a.RT != nil && a.RT.HasDispatch() {
			a.RT.PostUI(func() { a.InsertSessionSummary(sum, 0) })
		} else {
			a.InsertSessionSummary(sum, 0)
		}
	}
	return true
}

func lookupChildSessionForOwnership(a *state.App, cid string) (session.Summary, bool, bool) {
	if found, ok := a.FindSession(cid); ok {
		return found, true, false
	}
	if a.RT != nil && a.RT.Data != nil && a.RT.Data.Store != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
		got, err := a.RT.Data.Store.Get(ctx, cid)
		cancel()
		if err == nil {
			return got, true, true
		}
	}
	return session.Summary{}, false, false
}

func childParentMatches(gotParent, active, ownerSessionID, sessionID string, allowRebind bool) bool {
	ownerSess, sess := strings.TrimSpace(ownerSessionID), strings.TrimSpace(sessionID)
	if allowRebind {
		return gotParent == active || gotParent == ownerSess || gotParent == sess
	}
	if ownerSess != "" || sess != "" {
		return gotParent == ownerSess || gotParent == sess
	}
	return gotParent == active
}

// CollabVerifyChildOwnership 将 pluginsurface.View 视角下的子会话归属校验委派给 VerifyChildSessionOwnership。
func CollabVerifyChildOwnership(a *state.App, v pluginsurface.View, childID string, allowRebind bool) bool {
	return VerifyChildSessionOwnership(a, v.PluginID, v.OwnerSessionID, v.SessionID, childID, allowRebind)
}

// SessionViewTimestamps 从会话视图中提取最近轮次的开始与结束毫秒时间戳，供插件会话状态广播复用。
func SessionViewTimestamps(v *state.SessionView, running bool) (startedAtMs, finishedAtMs int64) {
	if v == nil {
		return 0, 0
	}
	if !v.TurnRun.StartedAt.IsZero() {
		startedAtMs = v.TurnRun.StartedAt.UnixMilli()
	}
	for i := len(v.Messages) - 1; i >= 0; i-- {
		msg := v.Messages[i]
		if msg == nil || (msg.Done && running) {
			continue
		}
		if startedAtMs == 0 {
			if !msg.RunStartedAt.IsZero() {
				startedAtMs = msg.RunStartedAt.UnixMilli()
			} else if !msg.StartedAt.IsZero() {
				startedAtMs = msg.StartedAt.UnixMilli()
			}
		}
		if msg.Done && !msg.FinishedAt.IsZero() {
			finishedAtMs = msg.FinishedAt.UnixMilli()
			break
		}
	}
	return startedAtMs, finishedAtMs
}
