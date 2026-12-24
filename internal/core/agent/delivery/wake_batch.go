// wake_batch.go 定义协作唤醒的三档优先级（ReadyKind）、取消模式、批次拼装、唯一持久化记录构造器（Batch.Record）
// 与唤醒触发来源推导（Batch.WakeCause）。
// 核心入口：ReadyKind、CancelMode、Timer、ReadyItem、Batch（RebuildText、Record、WakeCause、LetterIDs、ChildIDs、PeerLetters）。
package delivery

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"plume/internal/core/llm"
	"plume/internal/core/session"
)

// ReadyKind 表示协作投递来源的三档优先级：ReadyOther > ReadyLetter > ReadySpawned。
type ReadyKind int

const (
	// ReadyOther 表示本会话派出的后台子任务或子智能体回报（最高优先级，不受自动唤醒上限约束）。
	ReadyOther ReadyKind = iota
	// ReadyLetter 表示同级会话发来的互通来信。
	ReadyLetter
	// ReadySpawned 表示派生顶层会话回传的阶段或完结报告。
	ReadySpawned
)

// String 返回 ReadyKind 的可读名称。
func (k ReadyKind) String() string {
	switch k {
	case ReadyOther:
		return "other"
	case ReadyLetter:
		return "letter"
	case ReadySpawned:
		return "spawned"
	default:
		return "unknown"
	}
}

// AutoWakeLimit 限制无人类介入时连续被 ReadyLetter/ReadySpawned 自动唤醒的最大轮次，第 11 轮起转入 held。
const AutoWakeLimit = 10

// CancelMode 描述取消会话在途投递队列的语义模式。
type CancelMode string

const (
	// CancelStopped 在停止会话时取消 ReadyOther 子任务通道，但保留 ReadyLetter/ReadySpawned 到 held 队列不丢信。
	CancelStopped CancelMode = "stopped"
	// CancelClosed 在归档或删除会话时清空全部在途与暂存项，并将未读信结清为 LetterClosed。
	CancelClosed CancelMode = "closed"
)

// Timer 抽象单次延迟定时器，*time.Timer 原生满足该契约，便于单测注入确定性假时钟。
type Timer interface {
	Stop() bool
}

// ReportItem 表示本会话派出的后台子任务/子智能体回报（ReadyOther）。
type ReportItem struct {
	ID        string
	SessionID string
	ChildID   string
	Title     string
	Summary   string
	Kind      string
	Agent     string
	Status    string
	Details   json.RawMessage
	QueuedAt  time.Time
}

// SpawnedReportItem 表示派生顶层会话向来源会话回传的报告（ReadySpawned）。
type SpawnedReportItem struct {
	ID            string
	OriginID      string
	SpawnedID     string
	Name          string
	Title         string
	Status        string
	Incomplete    bool
	Body          string
	Wake          bool
	Chain         string
	WaitingLabels []string
	QueuedAt      time.Time
}

// ReadyItem 封装三类协作投递来源中的单条待投递项。
type ReadyItem struct {
	Kind    ReadyKind
	Report  *ReportItem
	Letter  *PeerLetter
	Spawned *SpawnedReportItem
}

func (it ReadyItem) itemID() string {
	switch it.Kind {
	case ReadyOther:
		if it.Report != nil {
			if it.Report.ID != "" {
				return it.Report.ID
			}
			return it.Report.ChildID
		}
	case ReadyLetter:
		if it.Letter != nil {
			return it.Letter.ID
		}
	case ReadySpawned:
		if it.Spawned != nil {
			if it.Spawned.ID != "" {
				return it.Spawned.ID
			}
			return it.Spawned.SpawnedID
		}
	}
	return ""
}

func (it ReadyItem) childID() string {
	switch it.Kind {
	case ReadyOther:
		if it.Report != nil {
			return it.Report.ChildID
		}
	case ReadySpawned:
		if it.Spawned != nil {
			return it.Spawned.SpawnedID
		}
	}
	return ""
}

// Batch 描述在轮首、步间、轮末或空闲唤醒时机领取并合并生成的单批合成投递载荷。
type Batch struct {
	SessionID   string
	Items       []ReadyItem
	Text        string
	Primary     ReadyKind
	HasOther    bool
	HasLetter   bool
	HasSpawned  bool
	wakeCounted bool
	wakeChain   string
}

// Empty 报告批次中是否不含任何有效项。
func (b Batch) Empty() bool { return len(b.Items) == 0 }

// LetterIDs 提取本批次中所有互通来信的 ID。
func (b Batch) LetterIDs() []string {
	var ids []string
	for _, it := range b.Items {
		if it.Kind == ReadyLetter && it.Letter != nil && it.Letter.ID != "" {
			ids = append(ids, it.Letter.ID)
		}
	}
	return ids
}

// PeerLetters 提取本批次中全部互通来信的最小溯源条目（保序、不含跨区路径）。
func (b Batch) PeerLetters() []session.RecordPeerLetter {
	var out []session.RecordPeerLetter
	for _, it := range b.Items {
		if it.Kind != ReadyLetter || it.Letter == nil {
			continue
		}
		out = append(out, session.RecordPeerLetter{
			LetterID:      strings.TrimSpace(it.Letter.ID),
			FromSessionID: strings.TrimSpace(it.Letter.FromSessionID),
			FromLabel:     strings.TrimSpace(it.Letter.FromLabel),
		})
	}
	return out
}

// ChildIDs 提取本批次中关联的子会话/子任务 ID。
func (b Batch) ChildIDs() []string {
	var ids []string
	for _, it := range b.Items {
		if cid := it.childID(); cid != "" {
			ids = append(ids, cid)
		}
	}
	return ids
}

// Record 作为全仓唯一权威的批次记录构造器，将批次打包为可落盘与回流 UI 的 session.Record，
// 按实际内容同时填充 Synthetic、Delivery（子任务或派生汇报）与 Peer.Letters（跨会话来信列表）。
func (b Batch) Record(midTurn bool, now time.Time) session.Record {
	if b.Text == "" && len(b.Items) > 0 {
		b.RebuildText()
	}
	if now.IsZero() {
		now = time.Now()
	}

	deliveryMeta := batchDeliveryMeta(b.Items)
	var peerMeta *session.RecordPeerMeta
	if letters := b.PeerLetters(); len(letters) > 0 {
		peerMeta = &session.RecordPeerMeta{Letters: letters}
	}

	origin := ""
	switch {
	case deliveryMeta != nil && strings.Contains(strings.ToLower(deliveryMeta.Kind), "subagent"):
		origin = "subagent"
	case deliveryMeta != nil || b.HasOther || b.HasSpawned:
		origin = "background"
	case peerMeta != nil:
		origin = "peer"
	}

	return session.Record{
		Message: llm.Message{
			Role:      llm.RoleUser,
			Content:   []llm.Content{{Type: "text", Text: b.Text}},
			Synthetic: true,
			MidTurn:   midTurn,
			Timestamp: now.UnixMilli(),
		},
		Origin:   origin,
		Delivery: deliveryMeta,
		Peer:     peerMeta,
	}
}

// WakeCause 按 ReadyOther > ReadyLetter > ReadySpawned 优先级推导由本批次唤醒新一轮时的权威 TurnCause。
func (b Batch) WakeCause() TurnCause {
	for _, it := range b.Items {
		if it.Kind == ReadyOther && it.Report != nil {
			return TurnCause{
				By:       CauseReport,
				SourceID: strings.TrimSpace(it.Report.ChildID),
			}
		}
	}
	for _, it := range b.Items {
		if it.Kind == ReadyLetter && it.Letter != nil {
			return TurnCause{
				By:       CausePeer,
				SourceID: strings.TrimSpace(it.Letter.FromSessionID),
				Chain:    strings.TrimSpace(it.Letter.Chain),
			}
		}
	}
	for _, it := range b.Items {
		if it.Kind == ReadySpawned && it.Spawned != nil {
			return TurnCause{
				By:       CauseReport,
				SourceID: strings.TrimSpace(it.Spawned.SpawnedID),
				Chain:    strings.TrimSpace(it.Spawned.Chain),
			}
		}
	}
	return TurnCause{By: CauseRuntime}
}

func batchDeliveryMeta(items []ReadyItem) *session.RecordDeliveryMeta {
	var reports []ReportItem
	for _, it := range items {
		if it.Kind == ReadyOther && it.Report != nil && strings.TrimSpace(it.Report.Kind) != "" {
			reports = append(reports, *it.Report)
		}
	}
	if len(reports) > 0 {
		first := reports[0]
		status := strings.TrimSpace(first.Status)
		entries := make([]json.RawMessage, 0, len(reports))
		for _, r := range reports {
			if strings.EqualFold(strings.TrimSpace(r.Status), "failed") {
				status = "failed"
			}
			if len(r.Details) > 0 {
				entries = append(entries, append(json.RawMessage(nil), r.Details...))
				continue
			}
			raw, err := json.Marshal(map[string]any{
				"taskId":      r.ID,
				"sessionId":   r.ChildID,
				"agent":       r.Agent,
				"description": r.Title,
				"status":      r.Status,
			})
			if err == nil {
				entries = append(entries, raw)
			}
		}
		details, _ := json.Marshal(map[string]any{"reports": entries})
		return &session.RecordDeliveryMeta{
			Kind:          strings.TrimSpace(first.Kind),
			SourceSession: first.ChildID,
			Status:        status,
			Summary:       first.Title,
			Details:       details,
		}
	}
	return spawnedDeliveryMeta(items)
}

// RebuildText 按 ReadyOther > ReadyLetter > ReadySpawned 稳定重排并重建带安全边界头的合成文本。
func (b *Batch) RebuildText() {
	b.HasOther, b.HasLetter, b.HasSpawned = false, false, false
	b.Text = ""
	if len(b.Items) == 0 {
		return
	}
	sort.SliceStable(b.Items, func(i, j int) bool { return b.Items[i].Kind < b.Items[j].Kind })
	b.Primary = b.Items[0].Kind

	var bgLines, letterBlocks, spawnedBlocks, waitingLabels []string
	for _, it := range b.Items {
		switch it.Kind {
		case ReadyOther:
			if it.Report == nil {
				continue
			}
			b.HasOther = true
			if line := formatReportLine(*it.Report); line != "" {
				bgLines = append(bgLines, line)
			}
		case ReadyLetter:
			if it.Letter == nil {
				continue
			}
			b.HasLetter = true
			letterBlocks = append(letterBlocks, FormatPeerLetter(*it.Letter))
		case ReadySpawned:
			if it.Spawned == nil {
				continue
			}
			b.HasSpawned = true
			spawnedBlocks = append(spawnedBlocks, FormatSpawnedReport(*it.Spawned))
			if len(it.Spawned.WaitingLabels) > 0 {
				waitingLabels = append(waitingLabels, it.Spawned.WaitingLabels...)
			}
		}
	}
	if sec := formatSpawnedBatchSection(spawnedBlocks, waitingLabels); sec != "" {
		bgLines = append(bgLines, sec)
	}
	var sections []string
	if len(bgLines) > 0 {
		sections = append(sections, DeliveredHeader+"\n"+strings.Join(bgLines, "\n"))
	}
	if len(letterBlocks) > 0 {
		sections = append(sections, PeerLetterLead+"\n"+strings.Join(letterBlocks, "\n\n"))
	}
	b.Text = strings.Join(sections, "\n\n")
}

func formatReportLine(r ReportItem) string {
	title := strings.TrimSpace(r.Title)
	summary := strings.TrimSpace(r.Summary)
	switch {
	case title != "" && summary != "":
		return fmt.Sprintf("- %s: %s", title, summary)
	case summary != "":
		return "- " + summary
	case title != "":
		return "- " + title
	default:
		return ""
	}
}

func collectLetters(items []ReadyItem) []PeerLetter {
	var out []PeerLetter
	for _, it := range items {
		if it.Kind == ReadyLetter && it.Letter != nil {
			out = append(out, *it.Letter)
		}
	}
	return out
}

func hasWakeableAuto(items []ReadyItem) bool {
	for _, it := range items {
		if it.Kind == ReadyLetter || (it.Kind == ReadySpawned && it.Spawned != nil && it.Spawned.Wake) {
			return true
		}
	}
	return false
}

func filterOutItemID(items []ReadyItem, itemID string) []ReadyItem {
	out := items[:0]
	for _, it := range items {
		if it.itemID() != itemID {
			out = append(out, it)
		}
	}
	return out
}

func filterOutChildID(items []ReadyItem, childID string) []ReadyItem {
	out := items[:0]
	for _, it := range items {
		if it.childID() != childID {
			out = append(out, it)
		}
	}
	return out
}

func moveNonOtherToHeld(s *hubSlot) []ReadyItem {
	var moved []ReadyItem
	for _, it := range s.ready {
		if it.Kind != ReadyOther {
			moved = append(moved, it)
		}
	}
	for _, it := range s.coalesce {
		if it.Kind != ReadyOther {
			moved = append(moved, it)
		}
	}
	s.ready = nil
	s.coalesce = nil
	if len(moved) > 0 {
		s.held = append(s.held, moved...)
	}
	return moved
}
