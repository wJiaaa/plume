// commands_sync.go 实现 plume.sessions 的 Cmd+K 状态检查命令、脱敏聚合统计查询与关联名册完整翻页汇聚。
package sessions

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
)

const (
	linkedRosterPageLimit = 200
	linkedRosterMaxPages  = 50
)

func (s *sessionsService) handleCommandList(ctx context.Context, host *pluginsdk.Host) ([]pluginapi.CommandDecl, error) {
	if err := s.waitReady(ctx); err != nil {
		return nil, err
	}
	return buildCommandDecls(s.currentLocale(host)), nil
}

func (s *sessionsService) handleInspectStatusCommand(
	ctx context.Context,
	req pluginapi.CommandExecRequest,
	host *pluginsdk.Host,
) (pluginapi.CommandExecResponse, error) {
	if err := s.waitReady(ctx); err != nil {
		return pluginapi.CommandExecResponse{}, err
	}
	targetHost := s.currentHost(host)
	locale := s.currentLocale(targetHost)
	english := strings.HasPrefix(strings.ToLower(strings.TrimSpace(locale)), "en")

	qCtx, cancel := detachedGlobalQueryContext(ctx, settingsQueryTimeout)
	defer cancel()

	stats := fetchPeerStats(qCtx, targetHost)

	visibleTotal := 0
	linkedTotal := 0
	if targetHost != nil && strings.TrimSpace(req.SessionID) != "" {
		if listResp, err := targetHost.PeerSessions().List(ctx, pluginapi.PeerListRequest{Limit: linkedRosterPageLimit}); err == nil {
			visibleTotal = max(listResp.Total, len(listResp.Items))
		}
		if linkedResp, err := fetchAllLinkedPeers(ctx, targetHost); err == nil {
			linkedTotal = len(linkedResp.Items)
		}
	}

	var output string
	if english {
		output = fmt.Sprintf(
			"Session Messaging: %d visible peers (%d linked) · receipts %d/%d (queued %d, awaiting %d, held %d, delivered %d, replied %d, refused %d, failed %d) · rate-limit pairs %d/%d",
			visibleTotal, linkedTotal, stats.Total, FatesKept,
			stats.Queued, stats.Awaiting, stats.Held, stats.Delivered, stats.Replied, stats.Refused, stats.Undelivered,
			stats.ActivePairs, stats.MaxPairs,
		)
	} else {
		output = fmt.Sprintf(
			"会话互通：可见同伴 %d 个（同组关联 %d 个）· 回执 %d/%d（排队 %d / 待批 %d / 暂存 %d / 送达 %d / 已回复 %d / 已拒收 %d / 未送达 %d）· 限流对 %d/%d",
			visibleTotal, linkedTotal, stats.Total, FatesKept,
			stats.Queued, stats.Awaiting, stats.Held, stats.Delivered, stats.Replied, stats.Refused, stats.Undelivered,
			stats.ActivePairs, stats.MaxPairs,
		)
	}
	raw, _ := json.Marshal(map[string]any{
		"visiblePeers": visibleTotal,
		"linkedPeers":  linkedTotal,
		"stats":        stats,
	})
	return pluginapi.CommandExecResponse{
		Handled: true,
		Output:  output,
		Data:    raw,
	}, nil
}

func fetchPeerStats(ctx context.Context, host *pluginsdk.Host) ReceiptStats {
	stats := ReceiptStats{MaxPairs: PeerPairLRULimit}
	if host == nil {
		return stats
	}
	out, err := host.PeerSessions().Stats(ctx)
	if err != nil {
		return stats
	}
	stats = ReceiptStats{
		Total:       max(0, out.Total),
		Queued:      max(0, out.Queued),
		Awaiting:    max(0, out.Awaiting),
		Held:        max(0, out.Held),
		Delivered:   max(0, out.Delivered),
		Replied:     max(0, out.Replied),
		Refused:     max(0, out.Refused),
		Undelivered: max(0, out.Undelivered),
		ActivePairs: max(0, out.ActivePairs),
		MaxPairs:    out.MaxPairs,
	}
	if stats.MaxPairs <= 0 {
		stats.MaxPairs = PeerPairLRULimit
	}
	return stats
}

func fetchAllLinkedPeers(ctx context.Context, host *pluginsdk.Host) (pluginapi.PeerListResponse, error) {
	var combined pluginapi.PeerListResponse
	seen := make(map[string]struct{})
	offset := 0
	for page := 0; page < linkedRosterMaxPages; page++ {
		resp, err := host.PeerSessions().List(ctx, pluginapi.PeerListRequest{
			Linked: true,
			Offset: offset,
			Limit:  linkedRosterPageLimit,
		})
		if err != nil {
			return pluginapi.PeerListResponse{}, err
		}
		if page == 0 {
			combined.Self = resp.Self
			combined.Total = resp.Total
		} else if resp.Total > combined.Total {
			combined.Total = resp.Total
		}
		added := 0
		for _, item := range resp.Items {
			id := strings.TrimSpace(item.ID)
			if id != "" {
				if _, dup := seen[id]; dup {
					continue
				}
				seen[id] = struct{}{}
			}
			combined.Items = append(combined.Items, item)
			added++
		}
		if !resp.HasMore || len(resp.Items) == 0 || added == 0 {
			break
		}
		offset += len(resp.Items)
	}
	combined.Total = max(combined.Total, len(combined.Items))
	return combined, nil
}
