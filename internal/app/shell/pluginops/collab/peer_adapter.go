// peer_adapter.go 将 capext.PeerSessionOps 外部插件协议以极薄 DTO 转换直连至唯一的 L3 原生协作服务。
package collab

import (
	"context"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	turncollab "plume/internal/app/shell/turnctl/collab"
	"plume/internal/infra/locales"
	collabsidechat "plume/internal/plugin/builtin/collab/sidechat"
	"plume/internal/plugin/runtime/capext"
)

type capextPeerAdapter struct {
	svc *turncollab.Service
}

var _ capext.PeerSessionOps = (*capextPeerAdapter)(nil)

func (a *capextPeerAdapter) List(ctx context.Context, callerSessionID string, req pluginapi.PeerListRequest) (pluginapi.PeerListResponse, error) {
	res, err := a.svc.PeerList(ctx, callerSessionID, turncollab.PeerListRequest{
		Query: req.Query, Linked: req.Linked, Offset: req.Offset, Limit: req.Limit,
	})
	if err != nil {
		return pluginapi.PeerListResponse{}, mapCollabErr(ctx, err)
	}
	items := make([]pluginapi.PeerSessionInfo, len(res.Items))
	for i, it := range res.Items {
		items[i] = pluginapi.PeerSessionInfo{
			ID: it.ID, Address: it.Address, Name: it.Name, Title: it.Title, Linked: it.Linked,
			Status: it.Status, StatusLabel: it.StatusLabel, WaitingReason: it.WaitingReason,
			CurrentTodo: it.CurrentTodo, ProjectID: it.ProjectID, CWD: it.CWD, UpdatedAtUnix: it.UpdatedAtUnix,
		}
	}
	self := pluginapi.PeerSelfContext{
		SessionID: res.Self.SessionID, Address: res.Self.Address, Name: res.Self.Name, Title: res.Self.Title,
		OriginID: res.Self.OriginID, OriginAddress: res.Self.OriginAddress, OriginTitle: res.Self.OriginTitle,
		ReportBack: res.Self.ReportBack, CallIn: res.Self.CallIn, WorktreeBranch: res.Self.WorktreeBranch,
	}
	return pluginapi.PeerListResponse{
		Self: self, Items: items, Total: res.Total, Offset: res.Offset, Limit: res.Limit, HasMore: res.HasMore,
	}, nil
}

func (a *capextPeerAdapter) Read(ctx context.Context, callerSessionID string, req pluginapi.PeerReadRequest) (pluginapi.PeerReadResponse, error) {
	page, err := a.svc.PeerRead(ctx, callerSessionID, turncollab.PeerReadRequest{
		To: req.To, Start: req.Start, Offset: req.Offset, Limit: req.Limit, MaxChars: req.MaxChars, Query: req.Query,
	})
	if err != nil {
		return pluginapi.PeerReadResponse{}, mapCollabErr(ctx, err)
	}
	msgs := make([]pluginapi.PeerReadMessage, len(page.Messages))
	for i, m := range page.Messages {
		msgs[i] = pluginapi.PeerReadMessage{
			Seq: m.Seq, Role: m.Role, Text: m.Text, CreatedAtUnix: m.CreatedAtUnix, Truncated: m.Truncated,
		}
	}
	return pluginapi.PeerReadResponse{
		SessionID: page.SessionID, Address: page.Address, Label: page.Label, Title: page.Title,
		Start: page.Start, Offset: page.Offset, Returned: page.Returned,
		TotalMatched: page.TotalMatched, TotalMessages: page.TotalMessages,
		HasMore: page.HasMore, NextOffset: page.NextOffset, Messages: msgs, Formatted: page.Formatted,
	}, nil
}

func (a *capextPeerAdapter) Send(ctx context.Context, callerSessionID, callerPluginID string, req pluginapi.PeerSendRequest) (pluginapi.PeerSendResponse, error) {
	var suffix string
	if strings.EqualFold(strings.TrimSpace(callerPluginID), collabsidechat.PluginID) {
		suffix = locales.ChatFromSideChat()
	}
	res, err := a.svc.PeerSend(ctx, callerSessionID, callerPluginID, turncollab.PeerSendRequest{
		To: req.To, Message: req.Message, FromLabelSuffix: suffix,
	})
	if err != nil {
		return pluginapi.PeerSendResponse{}, mapCollabErr(ctx, err)
	}
	return pluginapi.PeerSendResponse{
		LetterID: res.LetterID, FromSession: res.FromSession, ToSession: res.ToSession,
		ToAddress: res.ToAddress, ToLabel: res.ToLabel, ToName: res.ToName, Preview: res.Preview,
		Fate: string(res.Fate), Reason: res.Reason, SentAtUnix: res.SentAtUnix,
	}, nil
}

func (a *capextPeerAdapter) Receipts(ctx context.Context, callerSessionID string, req pluginapi.PeerReceiptsRequest) (pluginapi.PeerReceiptsResponse, error) {
	items, err := a.svc.PeerReceipts(ctx, callerSessionID, turncollab.PeerReceiptsRequest{
		SessionID: req.SessionID, LetterIDs: req.LetterIDs, Limit: req.Limit,
	})
	if err != nil {
		return pluginapi.PeerReceiptsResponse{}, mapCollabErr(ctx, err)
	}
	out := make([]pluginapi.PeerReceipt, len(items))
	for i, it := range items {
		out[i] = pluginapi.PeerReceipt{
			LetterID: it.LetterID, FromSession: it.FromSession, ToSession: it.ToSession,
			ToLabel: it.ToLabel, ToName: it.ToName, Preview: it.Preview,
			Fate: string(it.Fate), Reason: it.Reason, UpdatedAtUnix: it.UpdatedAtUnix,
		}
	}
	return pluginapi.PeerReceiptsResponse{Receipts: out}, nil
}

func (a *capextPeerAdapter) Stats(_ context.Context) (pluginapi.PeerStatsResponse, error) {
	st := a.svc.PeerStats()
	return pluginapi.PeerStatsResponse{
		Total: st.Total, Queued: st.Queued, Awaiting: st.Awaiting, Held: st.Held,
		Delivered: st.Delivered, Replied: st.Replied, Refused: st.Refused,
		Undelivered: st.Undelivered, ActivePairs: st.ActivePairs, MaxPairs: st.MaxPairs,
	}, nil
}

func (a *capextPeerAdapter) Search(ctx context.Context, callerSessionID string, req pluginapi.PeerSearchRequest) (pluginapi.PeerSearchResponse, error) {
	res, err := a.svc.PeerSearch(ctx, callerSessionID, turncollab.PeerSearchRequest{
		Query: req.Query, Linked: req.Linked, Limit: req.Limit,
	})
	if err != nil {
		return pluginapi.PeerSearchResponse{}, mapCollabErr(ctx, err)
	}
	hits := make([]pluginapi.PeerSearchHit, len(res.Hits))
	for i, h := range res.Hits {
		hits[i] = pluginapi.PeerSearchHit{
			SessionID: h.SessionID, Address: h.Address, Title: h.Title, Seq: h.Seq,
			Role: h.Role, Snippet: h.Snippet, CreatedAtUnix: h.CreatedAtUnix, Linked: h.Linked,
		}
	}
	return pluginapi.PeerSearchResponse{
		Query: res.Query, ScannedSessions: res.ScannedSessions, Hits: hits, Truncated: res.Truncated,
	}, nil
}

func (a *capextPeerAdapter) Stop(ctx context.Context, callerSessionID string, req pluginapi.PeerStopRequest) (pluginapi.PeerStopResponse, error) {
	res, err := a.svc.PeerStop(ctx, callerSessionID, turncollab.PeerStopRequest{
		To: req.To, TurnID: req.TurnID, Reason: req.Reason,
	})
	if err != nil {
		return pluginapi.PeerStopResponse{}, mapCollabErr(ctx, err)
	}
	return pluginapi.PeerStopResponse{
		OK: true, SessionID: res.SessionID, Address: res.Address, Stopped: res.Stopped,
		AlreadyIdle: res.AlreadyIdle, TurnID: res.TurnID, Reason: res.Reason,
	}, nil
}

func (a *capextPeerAdapter) Detach(ctx context.Context, callerSessionID string, req pluginapi.PeerDetachRequest) (pluginapi.PeerDetachResponse, error) {
	res, err := a.svc.PeerDetach(ctx, callerSessionID, turncollab.PeerDetachRequest{To: req.To})
	if err != nil {
		return pluginapi.PeerDetachResponse{}, mapCollabErr(ctx, err)
	}
	return pluginapi.PeerDetachResponse{
		OK: true, SessionID: res.SessionID, Address: res.Address,
		DetachedFrom: res.DetachedFrom, ForkedFromPreserved: res.ForkedFromPreserved,
	}, nil
}
