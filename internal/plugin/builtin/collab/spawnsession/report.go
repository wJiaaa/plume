// report.go 实现 turn.finished 回合完成后的关联会话状态刷新、未启动两步 Offer 兜底回收与自动归档闭环。
package spawnsession

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
)

func (s *spawnService) handleTurnFinished(ctx context.Context, host *pluginsdk.Host, ev pluginapi.HookEvent) error {
	sid := strings.TrimSpace(ev.SessionID)
	if sid == "" {
		return nil
	}

	_, _ = pluginapi.DecodeTurnFinishedPayload(ev)

	evTurnID := strings.TrimSpace(ev.TurnID)
	s.mu.Lock()
	// 迟到的旧回合 turn.finished 绝不清空已启动新回合的提案配额、活跃 turnId、归档标记或运行状态。
	if evTurnID != "" && s.activeTurnID[sid] != "" && s.activeTurnID[sid] != evTurnID {
		s.mu.Unlock()
		return nil
	}
	if evTurnID != "" {
		s.lastFinishedTurnID[sid] = evTurnID
	}
	delete(s.turnProposals, sid)
	delete(s.activeTurnID, sid)
	wantArchive := s.pendingArchive[sid]
	delete(s.pendingArchive, sid)
	link, hasLink := s.links[sid]
	s.mu.Unlock()

	if !hasLink && host != nil {
		if recovered, ok := s.recoverSpawnLink(ctx, host, sid); ok {
			link = recovered
			hasLink = true
			s.mu.Lock()
			s.links[sid] = link
			s.mu.Unlock()
		}
	}

	if hasLink && link.AutoArchive {
		wantArchive = true
	}

	nextStatus := "done"
	switch ev.Outcome {
	case pluginapi.OutcomeFailed:
		nextStatus = "failed"
	case pluginapi.OutcomeCancelled:
		nextStatus = "stopped"
	}

	archived := false
	if wantArchive && ev.Outcome == pluginapi.OutcomeCompleted && host != nil {
		if err := s.archiveSession(ctx, host, sid); err == nil {
			archived = true
			nextStatus = "archived"
		}
	}

	if hasLink {
		s.mu.Lock()
		cur := s.links[sid]
		cur.Status = nextStatus
		cur.WaitingApproval = false
		s.links[sid] = cur
		originID := cur.OriginSessionID
		s.mu.Unlock()

		_ = s.persistState(ctx, host)
		if originID != "" {
			s.refreshSessionSurfaces(ctx, host, originID)
		}
		if !archived {
			s.refreshSessionSurfaces(ctx, host, sid)
		}
		s.refreshLinkMountedCards(ctx, host, sid)
	}
	s.recoverUnstartedAcceptedOffers(ctx, host, sid)
	return nil
}

// recoverUnstartedAcceptedOffers 在源会话回合结束时兜底回收未完成第二步拉起的两步式 offer，
// 将其转为可一键重试的 pending 提案卡并附带明确提示，避免卡死在无入口的 offer_accepted 假完成态。
func (s *spawnService) recoverUnstartedAcceptedOffers(ctx context.Context, host *pluginsdk.Host, sid string) {
	txt := textsForLocale(s.currentLocale(host))
	var updated []Proposal

	s.mu.Lock()
	seen := make(map[string]struct{})
	for _, prop := range s.proposals {
		if prop.OriginSessionID != sid || prop.Status != ProposalOfferAccepted {
			continue
		}
		if prop.LaunchedByCallID != "" || prop.StartedSessionID != "" {
			continue
		}
		if s.startedByProposal[prop.ID] != "" || (prop.ToolCallID != "" && s.startedByProposal[prop.ToolCallID] != "") {
			continue
		}
		if _, dup := seen[prop.ID]; dup {
			continue
		}
		seen[prop.ID] = struct{}{}
		prop.Status = ProposalPending
		// 第二步未产出独立简报时回落 fork 上下文，确保用户点「重试」即可携带完整上下文开启。
		if strings.TrimSpace(prop.Prompt) == "" && strings.TrimSpace(prop.Background) == "" {
			prop.Context = ContextFork
		}
		prop.LastError = txt.offerStep2IncompleteErr
		s.proposals[prop.ID] = prop
		if prop.ToolCallID != "" && prop.ToolCallID != prop.ID {
			s.proposals[prop.ToolCallID] = prop
		}
		updated = append(updated, prop)
	}
	s.mu.Unlock()

	if len(updated) == 0 {
		return
	}
	_ = s.persistState(ctx, host)
	for _, prop := range updated {
		s.refreshProposalMountedCards(ctx, host, prop.ID, prop.ToolCallID)
	}
}

func (s *spawnService) recoverSpawnLink(ctx context.Context, host *pluginsdk.Host, sid string) (SpawnLink, bool) {
	if meta, err := s.fetchSessionMeta(ctx, host, sid); err == nil && meta.OriginID != "" && meta.ReportBack {
		return SpawnLink{
			ChildSessionID:  sid,
			OriginSessionID: meta.OriginID,
			CallIn:          meta.CallIn,
			Name:            firstNonEmpty(meta.SpawnName, DeriveSpawnName("", meta.Title)),
			Title:           firstNonEmpty(meta.Title, sid),
			ReportBack:      meta.ReportBack,
			AutoArchive:     meta.AutoArchive,
			CreatedAt:       meta.CreatedAt,
			Status:          "running",
		}, true
	}
	if resp, err := scopedRun(host, sid).PeerSessions().List(ctx, pluginapi.PeerListRequest{Linked: true}); err == nil {
		self := resp.Self
		if strings.TrimSpace(self.OriginID) != "" && self.ReportBack {
			return SpawnLink{
				ChildSessionID:  sid,
				OriginSessionID: strings.TrimSpace(self.OriginID),
				CallIn:          strings.TrimSpace(self.CallIn),
				Name:            strings.TrimSpace(self.Name),
				Title:           firstNonEmpty(self.Title, self.Name, sid),
				ReportBack:      self.ReportBack,
				WorktreeBranch:  strings.TrimSpace(self.WorktreeBranch),
				Status:          "running",
			}, true
		}
	}
	return SpawnLink{}, false
}

func (s *spawnService) archiveSession(ctx context.Context, host *pluginsdk.Host, sid string) error {
	rawReq, err := json.Marshal(map[string]any{
		"sessionId": sid,
		"archived":  true,
	})
	if err != nil {
		return err
	}
	_, err = host.Capability(ctx, pluginapi.CapSessionsWrite, "archive", "", sid, rawReq)
	return err
}
