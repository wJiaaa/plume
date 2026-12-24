// prompt.go 构建 InterceptModelContext v2.13 命名空间贡献补丁：静态 ORIGIN 与零动态运行态、缓存安全的 ROSTER。
package sessions

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func clipContributionUTF8(s string, maxBytes int) string {
	trimmed := strings.TrimSpace(s)
	if maxBytes <= 0 || len(trimmed) <= maxBytes {
		return trimmed
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(trimmed[cut]) {
		cut--
	}
	return strings.TrimSpace(trimmed[:cut])
}

// BuildOriginContribution 为存在可见来源会话的顶层派生会话构造静态 ORIGIN 贡献（先读后问与 reportBack 收尾答复指引）。
func BuildOriginContribution(self pluginapi.PeerSelfContext) (pluginapi.ContextContribution, bool) {
	selfID := strings.TrimSpace(self.SessionID)
	originID := strings.TrimSpace(self.OriginID)
	if selfID == "" || originID == "" || originID == selfID {
		return pluginapi.ContextContribution{}, false
	}

	originAddr := strings.TrimSpace(self.OriginAddress)
	if originAddr == "" {
		originAddr = formatAddress(strings.TrimSpace(self.OriginTitle), originID)
	}

	var b strings.Builder
	b.WriteString("## Origin session\n")
	fmt.Fprintf(&b, "This session was spawned from %s.\n", originAddr)
	b.WriteString("- Before asking the origin session a question, use `read_session` first to check existing context, then send a concise question with `send_message` only if still needed.\n")
	if self.ReportBack {
		b.WriteString("- Automatic report-back is enabled: put your conclusions, answers, or blockers directly in your final reply so they are delivered back automatically; do not duplicate your answer with `send_message` when replying to the origin session.")
	}
	return pluginapi.ContextContribution{
		Key:      OriginSectionID,
		Lifetime: pluginapi.ContextLifetimeEpoch,
		Text:     clipContributionUTF8(b.String(), pluginapi.MaxContextContributionBytes),
	}, true
}

// BuildRosterContribution 为同源连通组构造静态名册 ROSTER 贡献（Linked sessions）。
// 刻意仅读取稳定标识字段（Name / Title / Address / ID），严禁写入 status、statusLabel、waitingReason、
// currentTodo 或 updatedAtUnix 等任何动态运行态，以保障大模型 KV Prompt Cache 前缀稳定。
func BuildRosterContribution(self pluginapi.PeerSelfContext, peers []pluginapi.PeerSessionInfo) (pluginapi.ContextContribution, bool) {
	selfID := strings.TrimSpace(self.SessionID)
	if selfID == "" || len(peers) == 0 {
		return pluginapi.ContextContribution{}, false
	}

	seen := map[string]struct{}{selfID: {}}
	lines := make([]string, 0, len(peers))
	for _, member := range peers {
		id := strings.TrimSpace(member.ID)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}

		name := strings.TrimSpace(member.Name)
		title := strings.TrimSpace(member.Title)
		switch {
		case name != "" && title != "" && !strings.EqualFold(name, title):
			lines = append(lines, fmt.Sprintf("- %s — %s [%s]", name, title, id))
		default:
			addr := strings.TrimSpace(member.Address)
			if addr == "" {
				addr = formatAddress(firstNonEmpty(name, title, id), id)
			}
			lines = append(lines, fmt.Sprintf("- %s", addr))
		}
	}
	if len(lines) == 0 {
		return pluginapi.ContextContribution{}, false
	}

	var b strings.Builder
	b.WriteString("## Linked sessions\n")
	b.WriteString("Use `list_sessions` to check live status or `read_session` / `send_message` to collaborate with linked sessions:\n")
	for i, line := range lines {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(line)
	}
	return pluginapi.ContextContribution{
		Key:      RosterSectionID,
		Lifetime: pluginapi.ContextLifetimeEpoch,
		Text:     clipContributionUTF8(b.String(), pluginapi.MaxContextContributionBytes),
	}, true
}

func buildModelContextPatch(resp pluginapi.PeerListResponse, own []pluginapi.ContextSectionView) (pluginapi.ModelContextPatch, bool) {
	var upsert []pluginapi.ContextContribution
	var remove []string
	if sec, ok := BuildOriginContribution(resp.Self); ok {
		upsert = append(upsert, sec)
	} else {
		remove = append(remove, OriginSectionID)
	}
	if sec, ok := BuildRosterContribution(resp.Self, resp.Items); ok {
		upsert = append(upsert, sec)
	} else {
		remove = append(remove, RosterSectionID)
	}

	hasManaged := false
	for _, sec := range own {
		if sec.Key == OriginSectionID || sec.Key == RosterSectionID {
			hasManaged = true
			break
		}
	}

	if len(upsert) == 0 {
		if !hasManaged {
			return pluginapi.ModelContextPatch{}, false
		}
		return pluginapi.ModelContextPatch{
			Remove: []string{OriginSectionID, RosterSectionID},
		}, true
	}

	return pluginapi.ModelContextPatch{
		Upsert: upsert,
		Remove: remove,
	}, true
}
