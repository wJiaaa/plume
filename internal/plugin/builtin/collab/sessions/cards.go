// cards.go 定义 send_message 业务详情（SendMessageDetails）构建与工具输出纯文本格式化辅助函数。
package sessions

import (
	"fmt"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

// SendMessageDetails 序列化写入 send_message 的 ToolResult.Details，
// 供零 IPC 工具行摘要（UISlotToolLine）与结构化日志消费者读取。
type SendMessageDetails struct {
	LetterID    string `json:"letterId"`
	FromSession string `json:"fromSession"`
	ToSession   string `json:"toSession"`
	ToLabel     string `json:"toLabel"`
	ToName      string `json:"toName,omitempty"`
	Preview     string `json:"preview,omitempty"`
	Body        string `json:"body,omitempty"`
	Fate        string `json:"fate"`
	Reason      string `json:"reason,omitempty"`
	StatusLabel string `json:"statusLabel,omitempty"`
	IsError     bool   `json:"isError,omitempty"`
	ErrorText   string `json:"errorText,omitempty"`
}

type sendDetailsInput struct {
	Locale      string
	LetterID    string
	FromSession string
	ToSession   string
	ToLabel     string
	ToName      string
	InputTo     string
	Preview     string
	Body        string
	Fate        string
	Reason      string
	IsError     bool
	ErrorText   string
}

func buildSendDetails(in sendDetailsInput) SendMessageDetails {
	var status SentStatus
	switch {
	case strings.TrimSpace(in.Fate) != "":
		status = MapFateToSentStatus(in.Fate)
	case in.IsError:
		status = SentUndelivered
	default:
		status = SentQueued
	}

	toSession := strings.TrimSpace(in.ToSession)
	toLabel := firstNonEmpty(in.ToLabel, in.ToName, in.InputTo, toSession)
	body := strings.TrimSpace(in.Body)
	preview := strings.TrimSpace(in.Preview)
	if preview == "" {
		preview = truncateByRunes(firstLine(body), 120)
	}
	if body == "" {
		body = preview
	}

	rawReason := strings.TrimSpace(in.Reason)
	errText := strings.TrimSpace(in.ErrorText)
	if rawReason == "" && in.IsError {
		rawReason = errText
	}
	if errText == "" && in.IsError {
		errText = rawReason
	}

	fate := strings.TrimSpace(in.Fate)
	if fate == "" {
		fate = string(status)
	}

	return SendMessageDetails{
		LetterID:    strings.TrimSpace(in.LetterID),
		FromSession: strings.TrimSpace(in.FromSession),
		ToSession:   toSession,
		ToLabel:     toLabel,
		ToName:      strings.TrimSpace(in.ToName),
		Preview:     preview,
		Body:        body,
		Fate:        fate,
		Reason:      rawReason,
		StatusLabel: abnormalStatusLabel(in.Locale, status),
		IsError:     in.IsError,
		ErrorText:   errText,
	}
}

// abnormalStatusLabel 仅对非正常终态返回精简尾注，正常排队/送达保持工具行零冗余后缀。
func abnormalStatusLabel(locale string, status SentStatus) string {
	txt := textsForLocale(locale)
	switch status {
	case SentAwaiting:
		return txt.stateAwaiting
	case SentHeld:
		return txt.stateHeld
	case SentRefused:
		return txt.stateRefused
	case SentUndelivered:
		return txt.stateUndelivered
	default:
		return ""
	}
}

func formatPeerListOutput(req pluginapi.PeerListRequest, resp pluginapi.PeerListResponse) (content, summary string, items []ListedSession) {
	items = make([]ListedSession, 0, len(resp.Items))
	total := resp.Total
	if total < len(resp.Items) {
		total = len(resp.Items)
	}

	var b strings.Builder
	if len(resp.Items) == 0 {
		switch {
		case req.Linked:
			b.WriteString("No linked peer sessions visible.")
		case strings.TrimSpace(req.Query) != "":
			fmt.Fprintf(&b, "No visible peer sessions matching %q.", strings.TrimSpace(req.Query))
		default:
			b.WriteString("No visible peer sessions.")
		}
	} else {
		fmt.Fprintf(&b, "Visible peer sessions (%d/%d)", len(resp.Items), total)
		if resp.Offset > 0 || resp.HasMore {
			fmt.Fprintf(&b, " [offset=%d", resp.Offset)
			if resp.HasMore {
				fmt.Fprintf(&b, " hasMore=true nextOffset=%d", resp.Offset+len(resp.Items))
			} else {
				b.WriteString(" hasMore=false")
			}
			b.WriteByte(']')
		}
		b.WriteString(":\n")

		for _, peer := range resp.Items {
			st := NormalizeSessionStatus(peer.Status)
			label := strings.TrimSpace(peer.StatusLabel)
			if label == "" {
				label = st.LabelCN()
			}
			item := ListedSession{
				Address:       peerAddress(peer),
				ID:            strings.TrimSpace(peer.ID),
				Name:          strings.TrimSpace(peer.Name),
				Title:         strings.TrimSpace(peer.Title),
				Linked:        peer.Linked,
				Status:        st,
				StatusLabel:   label,
				WaitingReason: strings.TrimSpace(peer.WaitingReason),
				CurrentTodo:   strings.TrimSpace(peer.CurrentTodo),
			}
			items = append(items, item)

			fmt.Fprintf(&b, "- %s | status: %s (%s)", item.Address, item.StatusLabel, item.Status)
			if item.Linked {
				b.WriteString(" | linked")
			}
			if item.WaitingReason != "" {
				fmt.Fprintf(&b, " | waiting: %s", item.WaitingReason)
			}
			if item.CurrentTodo != "" {
				fmt.Fprintf(&b, " | todo: %s", item.CurrentTodo)
			}
			b.WriteByte('\n')
		}
	}

	if resp.HasMore || resp.Offset > 0 || total != len(items) {
		summary = fmt.Sprintf("list_sessions (%d/%d)", len(items), total)
	} else {
		summary = fmt.Sprintf("list_sessions (%d)", len(items))
	}
	return strings.TrimSpace(b.String()), summary, items
}

func formatPeerReadOutput(to, query string, resp pluginapi.PeerReadResponse) (content, summary string) {
	label := firstNonEmpty(resp.Label, resp.Title, resp.SessionID, to)
	summary = fmt.Sprintf("read_session %s (%d/%d)", label, resp.Returned, resp.TotalMatched)

	if formatted := strings.TrimSpace(resp.Formatted); formatted != "" {
		return formatted, summary
	}

	var b strings.Builder
	sid := strings.TrimSpace(resp.SessionID)
	if sid == "" {
		sid = strings.TrimSpace(to)
	}
	fmt.Fprintf(&b, "Session: %s [%s]\n", label, sid)

	start := strings.TrimSpace(resp.Start)
	if start == "" {
		start = "head"
	}
	fmt.Fprintf(&b, "Page: start=%s offset=%d returned=%d/%d", start, resp.Offset, resp.Returned, resp.TotalMatched)
	if q := strings.TrimSpace(query); q != "" {
		fmt.Fprintf(&b, " query=%q", q)
	}
	if resp.HasMore {
		fmt.Fprintf(&b, " hasMore=true nextOffset=%d", resp.NextOffset)
	} else {
		b.WriteString(" hasMore=false")
	}
	b.WriteByte('\n')

	if len(resp.Messages) == 0 {
		if strings.TrimSpace(query) != "" {
			b.WriteString("\n(no matching messages)")
		} else {
			b.WriteString("\n(no messages in this page)")
		}
		return strings.TrimSpace(b.String()), summary
	}

	for _, msg := range resp.Messages {
		role := strings.TrimSpace(msg.Role)
		if role == "" {
			role = "assistant"
		}
		fmt.Fprintf(&b, "\n--- #%d [%s]", msg.Seq, role)
		if msg.Truncated {
			b.WriteString(" (truncated)")
		}
		b.WriteString(" ---\n")
		b.WriteString(msg.Text)
		b.WriteByte('\n')
	}
	return strings.TrimSpace(b.String()), summary
}

func peerAddress(p pluginapi.PeerSessionInfo) string {
	if addr := strings.TrimSpace(p.Address); addr != "" {
		return addr
	}
	return formatAddress(firstNonEmpty(p.Name, p.Title, p.ID), p.ID)
}

func formatAddress(label, id string) string {
	label = strings.TrimSpace(label)
	id = strings.TrimSpace(id)
	if id == "" {
		return label
	}
	if label == "" || label == id {
		return fmt.Sprintf("[%s]", id)
	}
	return fmt.Sprintf("%s [%s]", label, id)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

func firstLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return t
		}
	}
	return ""
}

func truncateByRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || s == "" {
		return ""
	}
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	if maxRunes == 1 {
		return "…"
	}
	return string(r[:maxRunes-1]) + "…"
}
