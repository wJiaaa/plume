// peer_sessions_read.go 提供同伴会话互通的纯内存谱系可见性计算、双向 BFS、目标解析、防双份判定及分页只读格式化辅助。
package capext

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/plugin/runtime/capext/subsessions"
)

const botsPeerOwnerID = "plume.bots"

func peerIsTopLevelSession(s session.Summary) bool {
	if strings.TrimSpace(s.ID) == "" {
		return false
	}
	if s.Archived || s.IsChild() {
		return false
	}
	return s.SessionKind() == session.SessionKindTop
}

// peerIsDiscoverable 报告会话是否允许参与跨会话互通：
// 放行全部未归档顶层会话，以及显式开启入网（PeerInbound 为 mode_parity 或 hold）的 plume.bots Standalone 拍档会话；
// 子会话、归档会话、未显式开启入网或策略为 refuse 的拍档会话一律不可发现。
func peerIsDiscoverable(s session.Summary) bool {
	if strings.TrimSpace(s.ID) == "" || s.Archived || s.IsChild() {
		return false
	}
	switch s.SessionKind() {
	case session.SessionKindTop:
		return true
	case session.SessionKindStandalone:
		if strings.TrimSpace(s.Owner) != botsPeerOwnerID {
			return false
		}
		switch delivery.InboundPolicy(strings.ToLower(strings.TrimSpace(s.PeerInbound))) {
		case delivery.InboundPolicyModeParity, delivery.InboundPolicyHold:
			return true
		default:
			return false
		}
	default:
		return false
	}
}

func peerSpawnName(s session.Summary) string {
	if s.SpawnedFromMeta == nil {
		return ""
	}
	return strings.TrimSpace(s.SpawnedFromMeta.Name)
}

func peerSessionLabel(s session.Summary) string {
	return subsessions.SessionLabel(s)
}

func peerSessionAddress(s session.Summary) string {
	label := peerSessionLabel(s)
	id := strings.TrimSpace(s.ID)
	if id == "" {
		return label
	}
	if label == "" || label == id {
		return fmt.Sprintf("[%s]", id)
	}
	return fmt.Sprintf("%s [%s]", label, id)
}

func buildPeerSelfContext(self session.Summary, all []session.Summary, live PeerLiveInfo) pluginapi.PeerSelfContext {
	out := pluginapi.PeerSelfContext{
		SessionID:      self.ID,
		Address:        peerSessionAddress(self),
		Name:           peerSpawnName(self),
		Title:          strings.TrimSpace(self.Title),
		WorktreeBranch: strings.TrimSpace(live.WorktreeBranch),
	}
	if self.SpawnedFromMeta != nil {
		out.ReportBack = self.SpawnedFromMeta.ReportBack
		out.CallIn = strings.TrimSpace(self.SpawnedFromMeta.CallIn)
	}
	if originID := self.SpawnOriginID(); originID != "" && originID != self.ID {
		for _, s := range all {
			if s.ID == originID && peerIsTopLevelSession(s) {
				out.OriginID = s.ID
				out.OriginAddress = peerSessionAddress(s)
				out.OriginTitle = strings.TrimSpace(s.Title)
				break
			}
		}
	}
	return out
}

func peerLinkedGroup(self session.Summary, all []session.Summary) []session.Summary {
	if !peerIsTopLevelSession(self) {
		return nil
	}
	byID := make(map[string]session.Summary, len(all)+1)
	for _, s := range all {
		if peerIsTopLevelSession(s) {
			byID[s.ID] = s
		}
	}
	byID[self.ID] = self

	adj := make(map[string][]string, len(byID))
	for id, s := range byID {
		origin := s.SpawnOriginID()
		if origin == "" || origin == id {
			continue
		}
		if _, ok := byID[origin]; !ok {
			continue
		}
		adj[id] = append(adj[id], origin)
		adj[origin] = append(adj[origin], id)
	}

	visited := map[string]bool{self.ID: true}
	queue := []string{self.ID}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, nxt := range adj[cur] {
			if !visited[nxt] {
				visited[nxt] = true
				queue = append(queue, nxt)
			}
		}
	}

	group := make([]session.Summary, 0, len(visited))
	for id := range visited {
		group = append(group, byID[id])
	}
	slices.SortStableFunc(group, func(a, b session.Summary) int {
		return cmp.Or(cmp.Compare(a.CreatedAt, b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	return group
}

func peerVisiblePeers(
	ctx context.Context,
	self session.Summary,
	all []session.Summary,
	linkedSet map[string]bool,
	commonDirFn func(ctx context.Context, cwd string) (string, error),
) []session.Summary {
	if !peerIsDiscoverable(self) {
		return nil
	}
	// 单跳 PeerGrants 仅开放 self -> target 点对点可见，绝不并入 linkedSet 或 BFS 图扩展。
	var grantSet map[string]bool
	if len(self.PeerGrants) > 0 {
		grantSet = make(map[string]bool, len(self.PeerGrants))
		for _, gid := range self.PeerGrants {
			if id := strings.TrimSpace(gid); id != "" && id != self.ID {
				grantSet[id] = true
			}
		}
	}
	selfProject := strings.TrimSpace(self.ProjectID)
	dirCache := map[string]string{}
	resolveCommon := func(rawCWD string) string {
		cwd := strings.TrimSpace(rawCWD)
		if cwd == "" || commonDirFn == nil {
			return ""
		}
		key := filepath.Clean(cwd)
		if cached, ok := dirCache[key]; ok {
			return cached
		}
		common, err := commonDirFn(ctx, cwd)
		if err != nil {
			dirCache[key] = ""
			return ""
		}
		norm := ""
		if trimmed := strings.TrimSpace(common); trimmed != "" {
			norm = filepath.Clean(trimmed)
		}
		dirCache[key] = norm
		return norm
	}

	// 因为同项目会话已可直接 O(1) 命中，所以延迟到真正需要比较 Git CommonDir 时再解析 self.CWD，
	// 避免同项目千条会话分页触发无谓 git subprocess。
	selfCommonLoaded := false
	selfCommon := ""
	ensureSelfCommon := func() string {
		if !selfCommonLoaded {
			selfCommonLoaded = true
			selfCommon = resolveCommon(self.CWD)
		}
		return selfCommon
	}

	seen := make(map[string]bool, len(all))
	out := make([]session.Summary, 0, len(all))
	for _, cand := range all {
		if cand.ID == self.ID || seen[cand.ID] || !peerIsDiscoverable(cand) {
			continue
		}
		seen[cand.ID] = true

		visible := linkedSet[cand.ID] || grantSet[cand.ID]
		if !visible && selfProject != "" && strings.TrimSpace(cand.ProjectID) == selfProject {
			visible = true
		}
		if !visible && strings.TrimSpace(self.CWD) != "" && strings.TrimSpace(cand.CWD) != "" {
			if sc := ensureSelfCommon(); sc != "" {
				if pc := resolveCommon(cand.CWD); pc != "" && peerSameCommonDir(sc, pc) {
					visible = true
				}
			}
		}
		if visible {
			out = append(out, cand)
		}
	}

	slices.SortStableFunc(out, func(a, b session.Summary) int {
		al, bl := linkedSet[a.ID], linkedSet[b.ID]
		if al != bl {
			if al {
				return -1
			}
			return 1
		}
		if al {
			return cmp.Or(cmp.Compare(a.CreatedAt, b.CreatedAt), cmp.Compare(a.ID, b.ID))
		}
		return cmp.Or(cmp.Compare(b.UpdatedAt, a.UpdatedAt), cmp.Compare(a.CreatedAt, b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	return out
}

func peerResolveTarget(to string, visible []session.Summary) (session.Summary, error) {
	query := strings.TrimSpace(to)
	if query == "" {
		return session.Summary{}, errPeerEmptyTarget
	}
	bracketID := extractPeerBracketRef(query)
	for _, s := range visible {
		if s.ID == query || (bracketID != "" && s.ID == bracketID) {
			return s, nil
		}
	}
	matchUnique := func(match func(session.Summary) bool) (session.Summary, bool, error) {
		var hits []session.Summary
		for _, s := range visible {
			if match(s) {
				hits = append(hits, s)
			}
		}
		if len(hits) == 1 {
			return hits[0], true, nil
		}
		if len(hits) > 1 {
			labels := make([]string, 0, len(hits))
			for _, c := range hits {
				labels = append(labels, peerSessionAddress(c))
			}
			return session.Summary{}, true, fmt.Errorf("%w: %q matched %d sessions (%s); specify exact session id", errPeerAmbiguousTarget, query, len(hits), strings.Join(labels, ", "))
		}
		return session.Summary{}, false, nil
	}
	if hit, done, err := matchUnique(func(s session.Summary) bool {
		name := peerSpawnName(s)
		return name != "" && strings.EqualFold(name, query)
	}); done {
		return hit, err
	}
	if hit, done, err := matchUnique(func(s session.Summary) bool {
		title := strings.TrimSpace(s.Title)
		return title != "" && strings.EqualFold(title, query)
	}); done {
		return hit, err
	}
	lowerQ := strings.ToLower(query)
	if hit, done, err := matchUnique(func(s session.Summary) bool {
		title := strings.ToLower(strings.TrimSpace(s.Title))
		name := strings.ToLower(peerSpawnName(s))
		return (title != "" && strings.HasPrefix(title, lowerQ)) || (name != "" && strings.HasPrefix(name, lowerQ))
	}); done {
		return hit, err
	}
	if len(query) >= 4 {
		if hit, done, err := matchUnique(func(s session.Summary) bool {
			return strings.HasPrefix(s.ID, query)
		}); done {
			return hit, err
		}
	}
	return session.Summary{}, fmt.Errorf("%w: %q (visible peers: %d)", errPeerTargetNotFound, query, len(visible))
}

func peerShouldBlockReportBackReply(self session.Summary, targetID string, snap delivery.TurnSnapshot) bool {
	if self.SpawnedFromMeta == nil || !self.SpawnedFromMeta.ReportBack || strings.TrimSpace(self.SpawnedFromMeta.CallIn) != "" {
		return false
	}
	origin := self.SpawnOriginID()
	if origin == "" || origin != strings.TrimSpace(targetID) {
		return false
	}
	if snap.Cause.By == delivery.CausePeer {
		src := strings.TrimSpace(snap.Cause.SourceID)
		if src == "" || src == origin {
			return true
		}
	}
	// 本轮中途（轮首/步间）经 Ack 实际读入过 origin 来信时，宿主轮末直判也会唤醒 origin，须阻断重复回寄。
	return snap.HasReadFrom(origin)
}

func peerStatusAndLabel(info PeerLiveInfo) (string, string) {
	if info.WaitingApproval {
		return "waiting", "等人"
	}
	if info.Running {
		return "working", "干活"
	}
	return "idle", "闲着"
}

func peerCurrentTodoFromRecords(records []session.Record) string {
	msgs := make([]llm.Message, 0, len(records))
	for _, r := range records {
		msgs = append(msgs, r.Message)
	}
	items := workflow.LatestTodoList(msgs)
	if len(items) == 0 {
		return ""
	}
	done := 0
	var active string
	for _, it := range items {
		if it.Status == workflow.TodoCompleted {
			done++
		}
		if active == "" && it.Status == workflow.TodoInProgress {
			active = strings.TrimSpace(it.Content)
		}
	}
	if active != "" {
		return fmt.Sprintf("%s (%d/%d)", active, done, len(items))
	}
	if done == len(items) {
		return fmt.Sprintf("all done (%d/%d)", done, len(items))
	}
	for _, it := range items {
		if it.Status == workflow.TodoPending {
			return fmt.Sprintf("%s (%d/%d)", strings.TrimSpace(it.Content), done, len(items))
		}
	}
	return ""
}

func peerReadSessionRecords(
	target session.Summary,
	records []session.Record,
	req pluginapi.PeerReadRequest,
	sanitizeText func(string) string,
) pluginapi.PeerReadResponse {
	start := "head"
	switch strings.ToLower(strings.TrimSpace(req.Start)) {
	case "tail", "end", "latest":
		start = "tail"
	}
	offset := max(0, req.Offset)
	limit := req.Limit
	maxChars := req.MaxChars
	if maxChars <= 0 {
		maxChars = peerDefaultReadChars
	}
	if maxChars > peerMaxReadChars {
		maxChars = peerMaxReadChars
	}
	query := strings.TrimSpace(req.Query)
	terms := peerSplitQueryTerms(query)

	readable := make([]pluginapi.PeerReadMessage, 0, len(records))
	for _, rec := range records {
		if ent, ok := formatPeerRecordForRead(rec); ok {
			if sanitizeText != nil {
				ent.Text = strings.TrimSpace(sanitizeText(ent.Text))
			}
			if ent.Text != "" {
				readable = append(readable, ent)
			}
		}
	}
	matched := readable
	if len(terms) > 0 {
		matched = make([]pluginapi.PeerReadMessage, 0, len(readable))
		for _, ent := range readable {
			if peerTextMatchesAllTerms(ent.Text, terms) {
				matched = append(matched, ent)
			}
		}
	}

	selected := []pluginapi.PeerReadMessage{}
	charsUsed := 0
	if offset < len(matched) {
		if start == "tail" {
			for i := len(matched) - offset - 1; i >= 0; i-- {
				if limit > 0 && len(selected) >= limit {
					break
				}
				ent, used, ok := fitPeerMessageBudget(matched[i], charsUsed, maxChars, len(selected) == 0)
				if !ok {
					break
				}
				selected = append(selected, ent)
				charsUsed += used
			}
			slices.Reverse(selected)
		} else {
			for i := offset; i < len(matched); i++ {
				if limit > 0 && len(selected) >= limit {
					break
				}
				ent, used, ok := fitPeerMessageBudget(matched[i], charsUsed, maxChars, len(selected) == 0)
				if !ok {
					break
				}
				selected = append(selected, ent)
				charsUsed += used
			}
		}
	}

	resp := pluginapi.PeerReadResponse{
		SessionID:     target.ID,
		Address:       peerSessionAddress(target),
		Label:         peerSessionLabel(target),
		Title:         strings.TrimSpace(target.Title),
		Start:         start,
		Offset:        offset,
		Returned:      len(selected),
		TotalMatched:  len(matched),
		TotalMessages: len(readable),
		Messages:      selected,
	}
	if offset+len(selected) < len(matched) {
		resp.HasMore = true
		resp.NextOffset = offset + len(selected)
	}
	resp.Formatted = formatPeerReadResponse(resp, charsUsed, maxChars, query)
	return resp
}

func formatPeerRecordForRead(rec session.Record) (pluginapi.PeerReadMessage, bool) {
	msg := rec.Message
	if msg.Synthetic && rec.Peer == nil && rec.Delivery == nil {
		return pluginapi.PeerReadMessage{}, false
	}
	role := cmp.Or(strings.TrimSpace(msg.Role), llm.RoleAssistant)
	var parts []string
	if rec.Peer != nil {
		var senders []string
		for _, lt := range rec.Peer.Letters {
			if from := cmp.Or(strings.TrimSpace(lt.FromLabel), strings.TrimSpace(lt.FromSessionID)); from != "" {
				if !slices.Contains(senders, from) {
					senders = append(senders, from)
				}
			}
		}
		if len(senders) > 0 {
			role = "peer:" + strings.Join(senders, ", ")
		} else {
			role = "peer"
		}
	} else if rec.Delivery != nil {
		role = "delivery"
		if sum := strings.TrimSpace(rec.Delivery.Summary); sum != "" {
			parts = append(parts, fmt.Sprintf("[delivery: %s]", sum))
		}
	}
	if msg.Role == llm.RoleUser && strings.TrimSpace(msg.DisplayText) != "" {
		parts = append(parts, strings.TrimSpace(msg.DisplayText))
	} else {
		for _, c := range msg.Content {
			switch c.Type {
			case "text":
				if t := strings.TrimSpace(c.Text); t != "" {
					parts = append(parts, t)
				}
			case "image":
				if lbl := cmp.Or(strings.TrimSpace(c.Label), strings.TrimSpace(c.Name)); lbl != "" {
					parts = append(parts, fmt.Sprintf("[image: %s]", lbl))
				} else {
					parts = append(parts, "[image]")
				}
			case "tool_use":
				if c.Name != "" {
					if len(c.Input) > 0 {
						parts = append(parts, fmt.Sprintf("[tool:%s] %s", c.Name, truncatePeerRunes(string(c.Input), peerToolInputMaxRunes)))
					} else {
						parts = append(parts, fmt.Sprintf("[tool:%s]", c.Name))
					}
				}
			case "tool_result":
				if body := cmp.Or(strings.TrimSpace(c.Result), strings.TrimSpace(c.Summary)); body != "" {
					parts = append(parts, fmt.Sprintf("[result:%s] %s", cmp.Or(c.Name, "tool"), body))
				}
			}
		}
	}
	text := strings.TrimSpace(strings.Join(parts, "\n"))
	if text == "" {
		return pluginapi.PeerReadMessage{}, false
	}
	ts := msg.Timestamp
	if ts > 1_000_000_000_000 {
		ts = ts / 1000
	}
	return pluginapi.PeerReadMessage{Seq: rec.Seq, Role: role, Text: text, CreatedAtUnix: ts}, true
}

func formatPeerReadResponse(resp pluginapi.PeerReadResponse, charsUsed, maxChars int, query string) string {
	var b strings.Builder
	label := cmp.Or(strings.TrimSpace(resp.Title), resp.SessionID)
	fmt.Fprintf(&b, "Session: %s [%s]\n", label, resp.SessionID)
	fmt.Fprintf(&b, "Page: start=%s offset=%d returned=%d/%d chars=%d/%d",
		resp.Start, resp.Offset, resp.Returned, resp.TotalMatched, charsUsed, maxChars)
	if query != "" {
		fmt.Fprintf(&b, " query=%q", query)
	}
	if resp.HasMore {
		fmt.Fprintf(&b, " hasMore=true nextOffset=%d\n", resp.NextOffset)
	} else {
		b.WriteString(" hasMore=false\n")
	}
	if len(resp.Messages) == 0 {
		if query != "" {
			b.WriteString("\n(no matching messages)")
		} else {
			b.WriteString("\n(no messages in this page)")
		}
		return b.String()
	}
	for _, ent := range resp.Messages {
		fmt.Fprintf(&b, "\n--- #%d [%s]", ent.Seq, ent.Role)
		if ent.Truncated {
			b.WriteString(" (truncated)")
		}
		b.WriteString(" ---\n")
		b.WriteString(ent.Text)
		b.WriteByte('\n')
	}
	return strings.TrimSpace(b.String())
}

func fitPeerMessageBudget(ent pluginapi.PeerReadMessage, used, budget int, isFirst bool) (pluginapi.PeerReadMessage, int, bool) {
	n := utf8.RuneCountInString(ent.Text)
	if used+n <= budget {
		return ent, n, true
	}
	if !isFirst {
		return pluginapi.PeerReadMessage{}, 0, false
	}
	ent.Text = truncatePeerRunes(ent.Text, budget)
	ent.Truncated = true
	return ent, utf8.RuneCountInString(ent.Text), true
}

func peerMatchesFilter(s session.Summary, terms []string) bool {
	haystack := strings.ToLower(peerSessionAddress(s) + " " + s.Title + " " + peerSpawnName(s) + " " + s.ID)
	for _, term := range terms {
		if !strings.Contains(haystack, term) {
			return false
		}
	}
	return true
}

func peerSplitQueryTerms(q string) []string {
	if q == "" {
		return nil
	}
	return strings.Fields(strings.ToLower(q))
}

func peerTextMatchesAllTerms(text string, terms []string) bool {
	lower := strings.ToLower(text)
	for _, term := range terms {
		if !strings.Contains(lower, term) {
			return false
		}
	}
	return true
}

func extractPeerBracketRef(raw string) string {
	if !strings.HasSuffix(raw, "]") {
		return ""
	}
	idx := strings.LastIndexByte(raw, '[')
	if idx < 0 || idx+1 >= len(raw)-1 {
		return ""
	}
	return strings.TrimSpace(raw[idx+1 : len(raw)-1])
}
