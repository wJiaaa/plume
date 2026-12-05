// draft_codec.go 实现流式草稿增量计算（take/merge/assemble）与 WAL 16MiB 自动 TRUNCATE 检查点维护。
package session

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/plugins/sqlite"

	"plume/internal/core/llm"
)

// DraftHead 保存正在流式生成中的助手消息元信息（存入 drafts.head）。
type DraftHead struct {
	Model     string `json:"model,omitempty"`
	Provider  string `json:"provider,omitempty"`
	Timestamp int64  `json:"timestamp,omitempty"`
}

// DraftPiece 表示单个增量块片段（与旧版 {i, type, text, reset?} 语义一致）。
type DraftPiece struct {
	Index int    `json:"i"`
	Type  string `json:"type"`
	Text  string `json:"text"`
	Reset bool   `json:"reset,omitempty"`
}

// draftBlock 为内部规范化草稿块快照（统一承接 text.Text 与 thinking.Thinking，彻底杜绝字段混用）。
type draftBlock struct {
	Type string
	Text string
}

// CheckpointIfNeeded 在 WAL 文件达到阈值（默认 16MiB）时执行 PRAGMA wal_checkpoint(TRUNCATE)，返回是否触发。
func (s *Store) CheckpointIfNeeded(ctx context.Context) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false, nil
	}
	return s.checkpointIfNeededLocked(ctx)
}

func (s *Store) maybeCheckpointWALLocked(ctx context.Context) {
	_, _ = s.checkpointIfNeededLocked(ctx)
}

func (s *Store) checkpointIfNeededLocked(ctx context.Context) (bool, error) {
	if isInMemorySQLitePath(s.path) {
		return false, nil
	}
	threshold := s.walThresholdBytes
	if threshold <= 0 {
		threshold = WALCheckpointThresholdBytes
	}
	info, err := os.Stat(s.path + "-wal")
	if err != nil || info.Size() < threshold {
		return false, nil
	}
	if _, err := s.db.Query(ctx, "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		return false, err
	}
	return true, nil
}

func (s *Store) reclaimAfterDeleteLocked(ctx context.Context) {
	if isInMemorySQLitePath(s.path) {
		return
	}
	_, _ = s.db.Query(ctx, "PRAGMA incremental_vacuum")
	_, _ = s.db.Query(ctx, "PRAGMA wal_checkpoint(TRUNCATE)")
}

func filterDraftBlocks(content []llm.Content) []draftBlock {
	out := make([]draftBlock, 0, len(content))
	for _, c := range content {
		switch c.Type {
		case "text":
			out = append(out, draftBlock{Type: "text", Text: c.Text})
		case "thinking":
			// 思考块正文固定保存在 llm.Content.Thinking，兼容回退极少数旧构造写入 Text 的情况。
			txt := c.Thinking
			if txt == "" && c.Text != "" {
				txt = c.Text
			}
			out = append(out, draftBlock{Type: "thinking", Text: txt})
		}
	}
	return out
}

func cloneDraftBlocks(src []draftBlock) []draftBlock {
	if len(src) == 0 {
		return nil
	}
	out := make([]draftBlock, len(src))
	copy(out, src)
	return out
}

func takeDraftPieces(prev, cur []draftBlock) []DraftPiece {
	var out []DraftPiece
	for i, c := range cur {
		if i >= len(prev) {
			if c.Text != "" {
				out = append(out, DraftPiece{Index: i, Type: c.Type, Text: c.Text})
			}
			continue
		}
		p := prev[i]
		if p.Type != c.Type {
			out = append(out, DraftPiece{Index: i, Type: c.Type, Text: c.Text, Reset: true})
			continue
		}
		if c.Text == p.Text {
			continue
		}
		if len(c.Text) > len(p.Text) && matchesPrefixWithTailCheck(p.Text, c.Text) {
			out = append(out, DraftPiece{Index: i, Type: c.Type, Text: c.Text[len(p.Text):]})
		} else {
			out = append(out, DraftPiece{Index: i, Type: c.Type, Text: c.Text, Reset: true})
		}
	}
	// 当块数量缩减（如重试清屏或块被移除）时，显式清空尾部旧块，防止崩溃恢复残留幽灵块。
	for i := len(cur); i < len(prev); i++ {
		out = append(out, DraftPiece{Index: i, Type: prev[i].Type, Text: "", Reset: true})
	}
	return out
}

func matchesPrefixWithTailCheck(prev, cur string) bool {
	if len(prev) == 0 {
		return true
	}
	start := len(prev) - DraftGrowthTail
	if start < 0 {
		start = 0
	}
	if cur[start:len(prev)] != prev[start:] {
		return false
	}
	return strings.HasPrefix(cur, prev)
}

func mergeDraftPieces(base, incoming []DraftPiece) []DraftPiece {
	if len(incoming) == 0 {
		return base
	}
	out := make([]DraftPiece, len(base), len(base)+len(incoming))
	copy(out, base)
	for _, p := range incoming {
		if p.Reset {
			// 重置该块时剔除内存中未落盘的同块旧碎片，并基于过滤后的 kept 切片追加，绝不污染其它块。
			kept := out[:0]
			for _, existing := range out {
				if existing.Index != p.Index {
					kept = append(kept, existing)
				}
			}
			out = append(kept, p)
			continue
		}
		if n := len(out); n > 0 && out[n-1].Index == p.Index && out[n-1].Type == p.Type {
			out[n-1].Text += p.Text
			continue
		}
		out = append(out, p)
	}
	return out
}

func pendingRuneCount(pieces []DraftPiece) int {
	total := 0
	for _, p := range pieces {
		total += utf8.RuneCountInString(p.Text)
	}
	return total
}

func assembleDraftContent(chunks [][]DraftPiece) []llm.Content {
	var blocks []draftBlock
	for _, chunk := range chunks {
		for _, p := range chunk {
			if p.Index < 0 {
				continue
			}
			for len(blocks) <= p.Index {
				blocks = append(blocks, draftBlock{})
			}
			if p.Reset || blocks[p.Index].Type == "" || blocks[p.Index].Type != p.Type {
				blocks[p.Index] = draftBlock{Type: p.Type, Text: p.Text}
			} else {
				blocks[p.Index].Text += p.Text
			}
		}
	}
	out := make([]llm.Content, 0, len(blocks))
	for _, b := range blocks {
		if strings.TrimSpace(b.Text) == "" {
			continue
		}
		switch b.Type {
		case "thinking":
			out = append(out, llm.Content{Type: "thinking", Thinking: b.Text})
		case "text":
			out = append(out, llm.Content{Type: "text", Text: b.Text})
		}
	}
	return out
}

// recoverDrafts 在启动打开数据库时把未收尾的流式草稿拼装为 StopAborted 助手消息并原子写回 records。
func (s *Store) recoverDrafts(ctx context.Context) error {
	rows, err := s.db.Query(ctx, `
		SELECT d.session_id, d.head, d.updated_at, s.summary
		FROM drafts d
		JOIN sessions s ON s.id = d.session_id
	`)
	if err != nil {
		return err
	}
	for _, row := range rows.Values {
		sid, _ := row[0].(string)
		rawHead, _ := row[1].(string)
		draftUpdated := asInt64(row[2])
		rawSummary, _ := row[3].(string)
		if sid == "" {
			continue
		}
		chunkRows, err := s.db.Query(ctx, "SELECT body FROM draft_chunks WHERE session_id = ? ORDER BY n ASC", sid)
		if err != nil {
			return err
		}
		chunks := make([][]DraftPiece, 0, len(chunkRows.Values))
		for _, cr := range chunkRows.Values {
			rawBody, _ := cr[0].(string)
			var pcs []DraftPiece
			if json.Unmarshal([]byte(rawBody), &pcs) == nil && len(pcs) > 0 {
				chunks = append(chunks, pcs)
			}
		}
		content := assembleDraftContent(chunks)
		if len(content) == 0 {
			if _, err := s.db.Execute(ctx, "DELETE FROM drafts WHERE session_id = ?", sid); err != nil {
				return err
			}
			continue
		}

		var head DraftHead
		_ = json.Unmarshal([]byte(rawHead), &head)
		if head.Timestamp == 0 {
			head.Timestamp = draftUpdated
		}
		msg := llm.Message{
			Role:       llm.RoleAssistant,
			Content:    content,
			Model:      head.Model,
			Provider:   head.Provider,
			Timestamp:  head.Timestamp,
			StopReason: llm.StopAborted,
		}
		msgJSON, err := json.Marshal(msg)
		if err != nil {
			return err
		}

		seqRows, err := s.db.Query(ctx, "SELECT COALESCE(MAX(seq), -1) + 1, COUNT(*) FROM records WHERE session_id = ?", sid)
		if err != nil {
			return err
		}
		nextSeq, count := 0, 0
		if len(seqRows.Values) > 0 {
			nextSeq = asInt(seqRows.Values[0][0])
			count = asInt(seqRows.Values[0][1])
		}
		var summary Summary
		if json.Unmarshal([]byte(rawSummary), &summary) != nil {
			summary = Summary{ID: sid, CreatedAt: draftUpdated, UpdatedAt: draftUpdated}
		}
		if summary.ID == "" {
			summary.ID = sid
		}
		if draftUpdated > summary.UpdatedAt {
			summary.UpdatedAt = draftUpdated
		}
		summary.MessageCount = count + 1
		summaryJSON, err := json.Marshal(summary)
		if err != nil {
			return err
		}
		stmts := []sqlite.Statement{
			{
				SQL:  "INSERT INTO records (session_id, seq, body) VALUES (?, ?, ?)",
				Args: []any{sid, nextSeq, string(msgJSON)},
			},
			{
				SQL:  "UPDATE sessions SET updated_at = ?, summary = ?, parent_id = ? WHERE id = ?",
				Args: []any{summary.UpdatedAt, string(summaryJSON), storedParentID(summary), sid},
			},
			{
				SQL:  "DELETE FROM drafts WHERE session_id = ?",
				Args: []any{sid},
			},
		}
		if _, err := s.db.Transaction(ctx, stmts); err != nil {
			return err
		}
	}
	return nil
}

func asInt(v any) int {
	switch n := v.(type) {
	case int64:
		return int(n)
	case int:
		return n
	case float64:
		return int(n)
	default:
		return 0
	}
}

func asInt64(v any) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case int:
		return int64(n)
	case float64:
		return int64(n)
	default:
		return 0
	}
}

func asFloat64(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int64:
		return float64(n)
	case int:
		return float64(n)
	default:
		return 0
	}
}

type rawDraftRow struct {
	head      string
	updatedAt int64
	chunks    []rawDraftChunk
}

type rawDraftChunk struct {
	n    int
	body string
}

func (s *Store) readRawDraftLocked(ctx context.Context, sessionID string) (*rawDraftRow, error) {
	rows, err := s.db.Query(ctx, "SELECT head, updated_at FROM drafts WHERE session_id = ?", sessionID)
	if err != nil {
		return nil, err
	}
	if len(rows.Values) == 0 {
		return nil, nil
	}
	head, _ := rows.Values[0][0].(string)
	updatedAt := asInt64(rows.Values[0][1])
	cRows, err := s.db.Query(ctx, "SELECT n, body FROM draft_chunks WHERE session_id = ? ORDER BY n ASC", sessionID)
	if err != nil {
		return nil, err
	}
	chunks := make([]rawDraftChunk, 0, len(cRows.Values))
	for _, r := range cRows.Values {
		body, _ := r[1].(string)
		chunks = append(chunks, rawDraftChunk{n: asInt(r[0]), body: body})
	}
	return &rawDraftRow{head: head, updatedAt: updatedAt, chunks: chunks}, nil
}

func isForeignKeyErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "foreign key") || strings.Contains(msg, "constraint failed")
}
