// lifecycle.go 处理 plume.spawn-session 的宿主 Hook、会话状态观测、清理归档及语言切换热刷新逻辑。
package spawnsession

import (
	"context"
	"slices"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
)

func (s *spawnService) handleHookEvent(ctx context.Context, ev pluginapi.HookEvent) error {
	if err := s.waitReady(ctx); err != nil {
		return err
	}
	host := s.resolveHost(nil)
	sid := strings.TrimSpace(ev.SessionID)
	if sid == "" {
		return nil
	}

	switch ev.Name {
	case pluginapi.EventTurnStarted:
		turnID := strings.TrimSpace(ev.TurnID)
		if p, err := pluginapi.DecodeTurnStartedPayload(ev); err == nil && p.TurnID != "" {
			turnID = p.TurnID
		}
		s.recordTurnStart(sid, turnID)
		s.markLinkRunningOnTurnStarted(ctx, host, sid)
		return nil
	case pluginapi.EventTurnFinished:
		return s.handleTurnFinished(ctx, host, ev)
	case pluginapi.EventSessionOpened:
		s.refreshSessionSurfaces(ctx, host, sid)
		return nil
	case pluginapi.EventSessionClosed:
		return s.handleSessionClosed(sid)
	case pluginapi.EventSessionDeleted:
		return s.handleSessionRemoved(ctx, host, sid)
	case pluginapi.EventSessionArchived:
		return s.handleSessionArchived(ctx, host, sid, ev)
	default:
		return nil
	}
}

// handleSessionLive 消费强类型 session.live 实时运行态头（状态字段与权威 turnId），
// 经单调 Seq 屏障防乱序覆盖，忽略正文增量；全部生命周期事件唯一归口 handleHookEvent。
func (s *spawnService) handleSessionLive(ctx context.Context, frame pluginapi.SessionLiveFrame) error {
	if err := s.waitReady(ctx); err != nil {
		return err
	}
	host := s.resolveHost(nil)
	sid := strings.TrimSpace(frame.SessionID)
	if sid == "" {
		return nil
	}

	tid := strings.TrimSpace(frame.TurnID)
	s.mu.Lock()
	if frame.Seq > 0 {
		if prev := s.lastLiveSeq[sid]; prev > 0 && frame.Seq <= prev {
			s.mu.Unlock()
			return nil
		}
		s.lastLiveSeq[sid] = frame.Seq
	}
	lastFin := s.lastFinishedTurnID[sid]
	// 跨通道乱序防护：turn.finished 先于在途 live 帧到达时，忽略同一已结束回合的迟到帧，
	// 防止重新写入 activeTurnID、将已终结状态复活为 running/waiting，或将 failed/archived 覆写回 done。
	if tid != "" && lastFin != "" && tid == lastFin {
		s.mu.Unlock()
		return nil
	}
	curTurn := s.activeTurnID[sid]
	// 迟到的旧回合非运行态帧不得覆写更新回合的活跃状态；
	// 仅在尚未记录活跃 turnId（如中途热启用补发）时采纳实时帧中的 turnId，绝不让旧帧回退已确立的权威 turnId。
	if tid != "" && curTurn != "" && curTurn != tid && !frame.Running && frame.WaitingCount == 0 {
		s.mu.Unlock()
		return nil
	}
	if tid != "" && (frame.Running || frame.WaitingCount > 0) {
		if lastFin != "" && tid != lastFin {
			delete(s.lastFinishedTurnID, sid)
		}
		if curTurn == "" {
			s.activeTurnID[sid] = tid
		}
	}
	s.mu.Unlock()

	switch {
	case frame.WaitingCount > 0:
		s.updateLinkStatusWaitingAndRefresh(ctx, host, sid, "waiting", true)
		s.refreshForkOriginOnLive(ctx, host, sid, "waiting")
	case frame.Running:
		s.updateLinkStatusWaitingAndRefresh(ctx, host, sid, "running", false)
		s.refreshForkOriginOnLive(ctx, host, sid, "running")
	case frame.Done:
		s.updateLinkStatusWaitingAndRefresh(ctx, host, sid, "done", false)
		s.refreshForkOriginOnLive(ctx, host, sid, "idle")
	default:
		// FinishSession 帧在激活窗格、失败或自动归档路径下可能携带 Running=false/Done=false，
		// 仅在链路仍滞留 running/waiting 时主动收敛为 done 并清除 WaitingApproval，不覆写已确立的终态。
		s.convergeStaleRunningLinkAndRefresh(ctx, host, sid)
		s.refreshForkOriginOnLive(ctx, host, sid, "idle")
	}
	return nil
}

// handleSessionClosed 仅在切换会话/关闭视图时释放本会话的已挂载视图态，
// 绝不取消在途 Offer，也绝不删除 s.links、pendingArchive 或提案状态。
func (s *spawnService) handleSessionClosed(sid string) error {
	s.mu.Lock()
	for surfID, mc := range s.mountedComposer {
		if mc.SessionID == sid {
			delete(s.mountedComposer, surfID)
			delete(s.slotBindings, surfID)
		}
	}
	for surfID, mc := range s.mountedCards {
		if mc.SessionID == sid {
			delete(s.mountedCards, surfID)
			delete(s.slotBindings, surfID)
		}
	}
	delete(s.mountedEnv, sid)
	delete(s.slotBindings, sessionScopedSurfaceID(sid, EnvSectionSlotID))
	s.mu.Unlock()
	return nil
}

func (s *spawnService) handleSessionRemoved(ctx context.Context, host *pluginsdk.Host, sid string) error {
	s.cancelOffersForSession(sid)

	var originID string
	var composerTargets []mountedComposerSurface
	s.mu.Lock()
	delete(s.pendingArchive, sid)
	delete(s.turnProposals, sid)
	delete(s.activeTurnID, sid)
	delete(s.lastFinishedTurnID, sid)
	delete(s.lastLiveSeq, sid)
	delete(s.worktreeSupport, sid)
	delete(s.sessionElig, sid)
	for surfID, mc := range s.mountedComposer {
		if mc.SessionID == sid {
			composerTargets = append(composerTargets, mc)
			delete(s.mountedComposer, surfID)
		}
	}
	delete(s.mountedEnv, sid)
	delete(s.envPublished, sid)
	delete(s.publishedWorktre, sid)
	if link, ok := s.links[sid]; ok {
		originID = link.OriginSessionID
		delete(s.links, sid)
	}
	if forkOrigin, ok := s.forkOriginByChild[sid]; ok {
		if originID == "" {
			originID = forkOrigin
		}
		delete(s.forkOriginByChild, sid)
	}
	delete(s.forkCoarseStatus, sid)
	for cid, parent := range s.forkOriginByChild {
		if parent == sid {
			delete(s.forkOriginByChild, cid)
			delete(s.forkCoarseStatus, cid)
		}
	}
	s.mu.Unlock()

	slices.SortFunc(composerTargets, func(a, b mountedComposerSurface) int {
		return strings.Compare(a.SurfaceID, b.SurfaceID)
	})
	_ = s.persistState(ctx, host)
	_ = s.clearSessionNativeSlots(ctx, host, sid, composerTargets)
	if originID != "" {
		s.refreshSessionSurfaces(ctx, host, originID)
	}
	_ = s.publishNativeSettings(ctx, host)
	return nil
}

func (s *spawnService) handleSessionArchived(ctx context.Context, host *pluginsdk.Host, sid string, ev pluginapi.HookEvent) error {
	p, err := pluginapi.DecodeSessionArchivedPayload(ev)
	if err != nil {
		return err
	}
	if !p.Archived {
		s.mu.Lock()
		delete(s.sessionElig, sid)
		_, inLinks := s.links[sid]
		forkOrigin := s.forkOriginByChild[sid]
		s.mu.Unlock()
		if inLinks {
			s.updateLinkStatusAndRefresh(ctx, host, sid, "started")
		} else if forkOrigin != "" {
			_ = s.publishEnvironmentSection(ctx, host, forkOrigin)
		}
		return nil
	}
	s.cancelOffersForSession(sid)

	var originID string
	s.mu.Lock()
	delete(s.sessionElig, sid)
	delete(s.pendingArchive, sid)
	delete(s.turnProposals, sid)
	delete(s.activeTurnID, sid)
	delete(s.lastLiveSeq, sid)
	if link, ok := s.links[sid]; ok {
		link.Status = "archived"
		link.WaitingApproval = false
		s.links[sid] = link
		originID = link.OriginSessionID
	} else if forkOrigin := s.forkOriginByChild[sid]; forkOrigin != "" {
		originID = forkOrigin
		s.forkCoarseStatus[sid] = "idle"
	}
	s.mu.Unlock()

	_ = s.persistState(ctx, host)
	if originID != "" {
		s.refreshSessionSurfaces(ctx, host, originID)
	}
	s.refreshSessionSurfaces(ctx, host, sid)
	s.refreshLinkMountedCards(ctx, host, sid)
	return nil
}

// markLinkRunningOnTurnStarted 将关联会话切换为 running，但不覆盖已先到达的 waiting 审批态：
// 因为 turn.started（hook.event）与实时状态快照（session.live）经由不同通道并发派发，
// 迟到的 turn.started 不得将已进入待审批态的会话误回退为 running。
func (s *spawnService) markLinkRunningOnTurnStarted(ctx context.Context, host *pluginsdk.Host, sid string) {
	var originID string
	var forkOrigin string
	changed := false
	s.mu.Lock()
	if link, ok := s.links[sid]; ok {
		if !(link.Status == "waiting" && link.WaitingApproval) && (link.Status != "running" || link.WaitingApproval) {
			link.Status = "running"
			link.WaitingApproval = false
			s.links[sid] = link
			originID = link.OriginSessionID
			changed = true
		}
	} else if fo := s.forkOriginByChild[sid]; fo != "" && s.forkCoarseStatus[sid] != "waiting" {
		s.forkCoarseStatus[sid] = "running"
		forkOrigin = fo
	}
	s.mu.Unlock()

	if changed {
		if originID != "" {
			s.refreshSessionSurfaces(ctx, host, originID)
		}
		s.refreshLinkMountedCards(ctx, host, sid)
		return
	}
	if forkOrigin != "" {
		_ = s.publishEnvironmentSection(ctx, host, forkOrigin)
	}
}

func (s *spawnService) convergeStaleRunningLinkAndRefresh(ctx context.Context, host *pluginsdk.Host, sid string) {
	var originID string
	changed := false
	s.mu.Lock()
	if link, ok := s.links[sid]; ok && (link.Status == "running" || link.Status == "waiting" || link.WaitingApproval) {
		link.Status = "done"
		link.WaitingApproval = false
		s.links[sid] = link
		originID = link.OriginSessionID
		changed = true
	}
	s.mu.Unlock()

	if changed {
		if originID != "" {
			s.refreshSessionSurfaces(ctx, host, originID)
		}
		s.refreshLinkMountedCards(ctx, host, sid)
	}
}

func (s *spawnService) updateLinkStatusAndRefresh(ctx context.Context, host *pluginsdk.Host, sid, status string) {
	s.updateLinkStatusWaitingAndRefresh(ctx, host, sid, status, status == "waiting")
}

func (s *spawnService) updateLinkStatusWaitingAndRefresh(ctx context.Context, host *pluginsdk.Host, sid, status string, waiting bool) {
	var originID string
	changed := false
	s.mu.Lock()
	if link, ok := s.links[sid]; ok && (link.Status != status || link.WaitingApproval != waiting) {
		link.Status = status
		link.WaitingApproval = waiting
		s.links[sid] = link
		originID = link.OriginSessionID
		changed = true
	}
	s.mu.Unlock()

	if changed {
		if originID != "" {
			s.refreshSessionSurfaces(ctx, host, originID)
		}
		s.refreshLinkMountedCards(ctx, host, sid)
	}
}

func (s *spawnService) handleLocaleChanged(ctx context.Context, locale string, host *pluginsdk.Host) error {
	if err := s.waitReady(ctx); err != nil {
		return err
	}
	targetHost := s.resolveHost(host)

	s.mu.Lock()
	s.locale = pluginapi.NormalizeLocale(locale)
	activeSettings := s.settingsActive
	composerSIDSet := make(map[string]bool, len(s.mountedComposer))
	for _, mc := range s.mountedComposer {
		if mc.SessionID != "" {
			composerSIDSet[mc.SessionID] = true
		}
	}
	composerSIDs := mapSortedKeys(composerSIDSet)
	envSIDs := mapSortedKeys(s.mountedEnv)
	cardIDs := make([]string, 0, len(s.mountedCards))
	for k := range s.mountedCards {
		cardIDs = append(cardIDs, k)
	}
	s.mu.Unlock()

	slices.Sort(cardIDs)
	if activeSettings {
		if err := s.publishSettings(ctx, targetHost); err != nil {
			return err
		}
	}
	for _, sid := range composerSIDs {
		_ = s.publishComposerAbove(ctx, targetHost, sid)
	}
	for _, sid := range envSIDs {
		_ = s.publishEnvironmentSection(ctx, targetHost, sid)
	}
	for _, surfaceID := range cardIDs {
		_ = s.republishMountedCard(ctx, targetHost, surfaceID)
	}
	return nil
}

func (s *spawnService) recordTurnStart(sid, turnID string) {
	turnID = strings.TrimSpace(turnID)
	s.mu.Lock()
	if turnID != "" {
		if s.lastFinishedTurnID[sid] != "" && s.lastFinishedTurnID[sid] != turnID {
			delete(s.lastFinishedTurnID, sid)
		}
		if s.activeTurnID[sid] != turnID {
			s.activeTurnID[sid] = turnID
			delete(s.turnProposals, sid)
		}
	}
	s.mu.Unlock()
}

func (s *spawnService) refreshForkOriginOnLive(ctx context.Context, host *pluginsdk.Host, sid, coarse string) {
	var forkOrigin string
	s.mu.Lock()
	if _, inLinks := s.links[sid]; !inLinks {
		if fo := s.forkOriginByChild[sid]; fo != "" && s.forkCoarseStatus[sid] != coarse {
			s.forkCoarseStatus[sid] = coarse
			forkOrigin = fo
		}
	}
	s.mu.Unlock()
	if forkOrigin != "" {
		_ = s.publishEnvironmentSection(ctx, host, forkOrigin)
	}
}

func (s *spawnService) refreshForkOriginOnTurnFinished(ctx context.Context, host *pluginsdk.Host, sid string) {
	var forkOrigin string
	s.mu.Lock()
	if fo := s.forkOriginByChild[sid]; fo != "" {
		s.forkCoarseStatus[sid] = "idle"
		forkOrigin = fo
	}
	s.mu.Unlock()
	if forkOrigin != "" {
		_ = s.publishEnvironmentSection(ctx, host, forkOrigin)
	}
}

func parseCanonicalStatus(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "running", "waiting", "done", "stopped", "failed", "archived", "started":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return ""
	}
}

func listedEntryStatus(entry listedSessionEntry) string {
	if entry.Archived {
		return "archived"
	}
	return parseCanonicalStatus(entry.Status)
}
