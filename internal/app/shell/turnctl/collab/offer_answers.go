// offer_answers.go 把「要不要另开会话」这类询问的答复交给统一投递中心，让提问的会话接着往下做。
package collab

import (
	"cmp"
	"context"
	"errors"
	"strings"

	"plume/internal/app/state"
	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/session"
)

// OfferAnswer 描述一次询问的结果。ByPerson 表示用户本人点了卡片；Quiet 表示不唤醒会话，等它下次开轮时一并带上。
type OfferAnswer struct {
	SessionID  string
	OfferID    string
	ToolCallID string
	Title      string
	Status     collabdata.ProposalStatus
	Text       string
	ByPerson   bool
	Quiet      bool
}

// DeliverOfferAnswer 投递询问答复：会话空闲时唤醒它，正在跑时在下一个步骤边界读到。
func (s *Service) DeliverOfferAnswer(ans OfferAnswer) {
	hub := s.collabHub()
	sid := strings.TrimSpace(ans.SessionID)
	if hub == nil || sid == "" {
		return
	}
	if st := s.store(); st != nil {
		// 会话已经删除或归档时没有人在等这条答复。
		sum, err := st.Get(cmp.Or(s.rt.LifeCtx, context.Background()), sid)
		if errors.Is(err, session.ErrSessionNotFound) || (err == nil && sum.Archived) {
			return
		}
	}
	item := delivery.ReportItem{
		ID:         delivery.OfferAnswerReportID(ans.OfferID),
		ToolCallID: ans.ToolCallID,
		SessionID:  sid,
		Title:      ans.Title,
		Summary:    ans.Text,
		Kind:       delivery.OfferAnswerKind,
		Status:     string(ans.Status),
		Durable:    true,
		ByPerson:   ans.ByPerson,
	}
	if ans.Quiet {
		hub.HoldReports([]delivery.ReportItem{item})
		return
	}
	if ans.ByPerson {
		// 点卡片和发消息一样是用户本人的操作：解除停止、重置自动开轮次数；会话正在跑时，这一轮改按用户发起处理。
		s.rt.Collab.PromoteHumanSteer(sid)
	}
	hub.EnqueueReport(item)
}

// OfferAnswerUndelivered 报告某次询问的答复是否还没写进会话。
func (s *Service) OfferAnswerUndelivered(sessionID, offerID string) bool {
	return s.collabHub().HoldsReport(strings.TrimSpace(sessionID), delivery.OfferAnswerReportID(offerID))
}

// pumpQueueForPersonOnUI 须在 UI 主线程调用：用户点了卡片，而会话停在一串没发出去的消息前时，
// 先发排在最前的那条，答复随那一轮一起送达；否则点了卡片会毫无反应。
func (s *Service) pumpQueueForPersonOnUI(sessionID string, v *state.SessionView, hub *delivery.CollabHub) bool {
	if v == nil || v.Cancel != nil || len(v.Queue) == 0 || !hub.HasReadyFromPerson(sessionID) {
		return false
	}
	s.turns.PumpIdleQueueHead(v)
	return true
}
