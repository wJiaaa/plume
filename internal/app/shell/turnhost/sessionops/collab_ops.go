// collab_ops.go 承载 M2 多会话协作运行时接线辅助：同脉临时区计算、人类触发/插话来源记账与树级清理辅助。
package sessionops

import (
	"context"
	"path/filepath"
	"strings"

	"plume/internal/app/state"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/session"
	"plume/internal/core/workspace/scratch"
)

// SessionLinksFromSummaries 将存活会话摘要切片转换为 scratch.LineageDirs 所需的血缘连接列表。
func SessionLinksFromSummaries(sessions []session.Summary) []scratch.SessionLink {
	if len(sessions) == 0 {
		return nil
	}
	links := make([]scratch.SessionLink, 0, len(sessions))
	for _, s := range sessions {
		if strings.TrimSpace(s.ID) == "" {
			continue
		}
		links = append(links, scratch.SessionLink{
			ID:                s.ID,
			ParentSessionID:   s.ParentSessionID,
			ParentID:          s.ParentID(),
			ForkedFrom:        s.ForkedFrom,
			SpawnedFrom:       s.SpawnedFrom,
			SpawnedFromMetaID: s.SpawnOriginID(),
		})
	}
	return links
}

// ResolveLineageScratchDirs 结合当前存活会话集合与会话库计算 sessionID 同脉的全部临时区目录；
// 返回结果始终将 sessionID 自身临时区置于首位，保证写工具默认落点不变且断链后自动失效。
func ResolveLineageScratchDirs(mgr *scratch.Manager, store *session.Store, cached []session.Summary, sessionID string) []string {
	sid := strings.TrimSpace(sessionID)
	if mgr == nil || sid == "" {
		return nil
	}
	live := cached
	if store != nil {
		if listed, err := store.List(context.Background()); err == nil && len(listed) > 0 {
			live = listed
			found := false
			for _, s := range live {
				if s.ID == sid {
					found = true
					break
				}
			}
			if !found {
				for _, s := range cached {
					if s.ID == sid {
						live = append(live, s)
						break
					}
				}
			}
		}
	}
	dirs, err := scratch.LineageDirs(mgr, SessionLinksFromSummaries(live), sid)
	if err != nil {
		if own, ownErr := mgr.SessionDir(sid); ownErr == nil && own != "" {
			return []string{own}
		}
		return nil
	}
	return dirs
}

// PopulateLineageScratchDirs 将同脉临时区目录去重后写入 scope.ScratchDirs，并保持本会话临时区位于索引 0。
func PopulateLineageScratchDirs(mgr *scratch.Manager, store *session.Store, cached []session.Summary, scope *state.WorkspaceScope, sessionID string, extraDirs ...string) {
	if scope == nil {
		return
	}
	lineage := ResolveLineageScratchDirs(mgr, store, cached, sessionID)
	seen := make(map[string]bool, len(lineage)+len(scope.ScratchDirs)+len(extraDirs))
	merged := make([]string, 0, len(lineage)+len(scope.ScratchDirs)+len(extraDirs))
	appendUnique := func(raw string) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return
		}
		clean := filepath.Clean(raw)
		if clean == "" || clean == "." || seen[clean] {
			return
		}
		seen[clean] = true
		merged = append(merged, clean)
	}
	for _, d := range lineage {
		appendUnique(d)
	}
	for _, d := range scope.ScratchDirs {
		appendUnique(d)
	}
	for _, d := range extraDirs {
		appendUnique(d)
	}
	scope.ScratchDirs = merged
}

// MarkHumanTurnStart 记录人类直接触发新一轮对话，解除会话停止态并清零连续自动唤醒计数。
func MarkHumanTurnStart(a *state.App, sessionID string) {
	if a == nil {
		return
	}
	a.AgentRuntime.EnsureCollabRuntime()
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return
	}
	a.AgentRuntime.TurnCauses.SetCause(sid, delivery.TurnCause{By: delivery.CauseHuman})
	a.AgentRuntime.CollabHub.SetStopped(sid, false)
	a.AgentRuntime.CollabHub.RecordHumanTurn(sid)
}

// MarkHumanSteer 在人类发出运行中插话或提升排队项为 Steer 时，将当前轮次升格为 CauseHuman 并复位自动唤醒计数。
func MarkHumanSteer(a *state.App, sessionID string) {
	if a == nil {
		return
	}
	a.AgentRuntime.EnsureCollabRuntime()
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return
	}
	a.AgentRuntime.TurnCauses.PromoteHuman(sid)
	a.AgentRuntime.CollabHub.SetStopped(sid, false)
	a.AgentRuntime.CollabHub.RecordHumanTurn(sid)
}

// EnsureTurnCauseForStart 在启动单轮前确保协作运行时就绪：若调用方尚未预设非人类触发源，则按人类轮次记账。
func EnsureTurnCauseForStart(a *state.App, sessionID string) {
	if a == nil {
		return
	}
	a.AgentRuntime.EnsureCollabRuntime()
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return
	}
	if cur, ok := a.AgentRuntime.TurnCauses.Current(sid); ok && !cur.IsHuman() {
		return
	}
	MarkHumanTurnStart(a, sid)
}

// MarkBackgroundWakeCause 在后台任务或定时唤醒触发会话续跑时解析触发来源（沿用自有等待态或落为 CauseReport，绝不提权为 human）。
func MarkBackgroundWakeCause(a *state.App, sessionID string) {
	if a == nil {
		return
	}
	a.AgentRuntime.EnsureCollabRuntime()
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return
	}
	a.AgentRuntime.TurnCauses.ConsumeForWake(sid, delivery.TurnCause{By: delivery.CauseReport})
}

// MarkTurnFinishedCause 在单轮结束时清退当前触发来源，保留等待自有后台子任务返回时的继承快照。
func MarkTurnFinishedCause(a *state.App, sessionID string) {
	if a == nil || a.AgentRuntime.TurnCauses == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	a.AgentRuntime.TurnCauses.FinishTurn(strings.TrimSpace(sessionID))
}
