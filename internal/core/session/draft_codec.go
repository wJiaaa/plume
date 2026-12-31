// draft_codec.go 实现流式草稿增量合并/拼装与崩溃重启恢复。
package session

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"plume/internal/core/llm"
	"plume/internal/infra/storage/atomicfile"
	"plume/internal/infra/storage/sqlitedb"
)

// DraftHead 保存正在流式生成中的助手消息元信息（存入 drafts.head）。
type DraftHead struct {
	TurnID     string `json:"turnId,omitempty"`
	CWD        string `json:"cwd,omitempty"`
	Permission string `json:"permission,omitempty"`
	Model      string `json:"model,omitempty"`
	Provider   string `json:"provider,omitempty"`
	Timestamp  int64  `json:"timestamp,omitempty"`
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
// 遇到损坏的 summary、context 时保留原列不覆写；遇到损坏的 draft_chunks 时先落盘 0600 隔离取证文件，再清理活跃草稿表。
func (s *Store) recoverDrafts(ctx context.Context) error {
	return s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		rows, err := rw.Query(ctx, `
			SELECT d.session_id, d.head, d.updated_at, s.summary, s.context
			FROM drafts d
			JOIN sessions s ON s.id = d.session_id
		`)
		if err != nil {
			return err
		}
		for _, r := range rows.Values {
			row := sqlitedb.RowOf(r)
			sid := row.String(0)
			if sid == "" {
				continue
			}
			if err := recoverOneDraftOn(ctx, rw, s.path, draftRecoveryRow{
				sessionID:  sid,
				rawHead:    row.String(1),
				updatedAt:  row.Int64(2),
				rawSummary: row.String(3),
				rawContext: row.String(4),
			}); err != nil {
				return err
			}
		}
		return nil
	})
}

type draftRecoveryRow struct {
	sessionID  string
	rawHead    string
	updatedAt  int64
	rawSummary string
	rawContext string
}

type corruptDraftChunk struct {
	N    int    `json:"n"`
	Body string `json:"body"`
}

type corruptDraftBackup struct {
	SessionID string              `json:"sessionId"`
	UpdatedAt int64               `json:"updatedAt"`
	RawHead   string              `json:"rawHead"`
	Chunks    []corruptDraftChunk `json:"chunks"`
}

func decodeDraftChunks(rows [][]any) (chunks [][]DraftPiece, corrupt []corruptDraftChunk) {
	chunks = make([][]DraftPiece, 0, len(rows))
	for _, cr := range rows {
		row := sqlitedb.RowOf(cr)
		n := row.Int(0)
		body := row.String(1)
		var pcs []DraftPiece
		if err := json.Unmarshal([]byte(body), &pcs); err != nil {
			corrupt = append(corrupt, corruptDraftChunk{N: n, Body: body})
			continue
		}
		if len(pcs) > 0 {
			chunks = append(chunks, pcs)
		}
	}
	return chunks, corrupt
}

func sanitizeBackupToken(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
			if b.Len() >= 48 {
				break
			}
		}
	}
	if b.Len() == 0 {
		return "unknown"
	}
	return b.String()
}

func quarantineCorruptDraft(dbPath string, item draftRecoveryRow, corrupt []corruptDraftChunk) (string, error) {
	cleanDB := strings.TrimSpace(dbPath)
	if cleanDB == "" || strings.HasPrefix(cleanDB, ":") {
		return "", errors.New("session: no disk path for corrupt draft backup")
	}
	payload, err := json.MarshalIndent(corruptDraftBackup{
		SessionID: item.sessionID,
		UpdatedAt: item.updatedAt,
		RawHead:   item.rawHead,
		Chunks:    corrupt,
	}, "", "  ")
	if err != nil {
		return "", err
	}
	payload = append(payload, '\n')
	ts := time.Now().UnixMilli()
	token := sanitizeBackupToken(item.sessionID)
	dst := fmt.Sprintf("%s.corrupt-draft-%s-%d.bak", cleanDB, token, ts)
	if _, err := os.Stat(dst); err == nil {
		var suffix [4]byte
		if _, rerr := rand.Read(suffix[:]); rerr != nil {
			return "", rerr
		}
		dst = fmt.Sprintf("%s.corrupt-draft-%s-%d-%s.bak", cleanDB, token, ts, hex.EncodeToString(suffix[:]))
	}
	if err := atomicfile.WritePrivate(dst, payload); err != nil {
		return "", err
	}
	// 严禁在日志中输出草稿正文，仅记录损坏分片数量与 0600 隔离备份路径。
	log.Printf("plume: session recoverDrafts quarantined %d corrupt chunk(s) (%s) to %s", len(corrupt), item.sessionID, dst)
	return dst, nil
}

func buildRecoveredContextStmt(sid string, head DraftHead, rawContext string) (*sqlitedb.Statement, error) {
	contextRecord, err := parseContextRecordStrict(rawContext)
	if err != nil {
		// 因为 sessions.context 已损坏，不得以空结构体回写清空压缩摘要或隐私撤回清单，同时不阻断正文恢复。
		log.Printf("plume: session recoverDrafts skip corrupt context update (%s): %v", sid, err)
		return nil, nil
	}
	contextRecord.Stop = &TurnStop{Reason: StopReasonInterrupted}
	contextRecord.PendingStopFailure = &RecoveredStopFailure{
		SessionID:  sid,
		TurnID:     head.TurnID,
		CWD:        head.CWD,
		Permission: head.Permission,
	}
	contextJSON, err := json.Marshal(contextRecord)
	if err != nil {
		return nil, err
	}
	return &sqlitedb.Statement{
		SQL:  "UPDATE sessions SET context = ? WHERE id = ?",
		Args: []any{string(contextJSON), sid},
	}, nil
}

func recoverOneDraftOn(ctx context.Context, rw *sqlitedb.DB, dbPath string, item draftRecoveryRow) error {
	chunkRows, err := rw.Query(ctx, "SELECT n, body FROM draft_chunks WHERE session_id = ? ORDER BY n ASC", item.sessionID)
	if err != nil {
		return err
	}
	chunks, corruptChunks := decodeDraftChunks(chunkRows.Values)
	if len(corruptChunks) > 0 {
		// 因为活跃 drafts/draft_chunks 表在后续对话会被 INSERT OR REPLACE 或 DELETE 级联清空，
		// 所以必须先把坏分片落盘至库外 0600 隔离取证文件；取证失败时放弃删除该草稿，不阻塞其余会话启动。
		if _, qerr := quarantineCorruptDraft(dbPath, item, corruptChunks); qerr != nil {
			log.Printf("plume: session recoverDrafts skip draft cleanup after quarantine failure (%s): %v", item.sessionID, qerr)
			return nil
		}
	}

	var head DraftHead
	if err := json.Unmarshal([]byte(item.rawHead), &head); err != nil {
		// 保留旧草稿头损坏时仍恢复正文的行为，缺少的通知标识由会话与时间戳补齐。
		head = DraftHead{}
	}
	if head.Timestamp == 0 {
		head.Timestamp = item.updatedAt
	}
	summary, sumErr := decodeSummary(item.sessionID, item.rawSummary)
	summaryOK := sumErr == nil
	if !summaryOK {
		log.Printf("plume: session recoverDrafts preserve corrupt summary (%s): %v", item.sessionID, sumErr)
	}
	if head.TurnID == "" {
		head.TurnID = fmt.Sprintf("recovered-%s-%d", item.sessionID, head.Timestamp)
	}
	if head.CWD == "" && summaryOK {
		head.CWD = summary.CWD
	}

	ctxStmt, err := buildRecoveredContextStmt(item.sessionID, head, item.rawContext)
	if err != nil {
		return err
	}
	deleteDraftStmt := sqlitedb.Statement{
		SQL:  "DELETE FROM drafts WHERE session_id = ?",
		Args: []any{item.sessionID},
	}
	content := assembleDraftContent(chunks)
	if len(content) == 0 {
		stmts := make([]sqlitedb.Statement, 0, 2)
		if ctxStmt != nil {
			stmts = append(stmts, *ctxStmt)
		}
		stmts = append(stmts, deleteDraftStmt)
		_, err := rw.Transaction(ctx, stmts)
		return err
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

	seqRows, err := rw.Query(ctx, "SELECT COALESCE(MAX(seq), -1) + 1, COUNT(*) FROM records WHERE session_id = ?", item.sessionID)
	if err != nil {
		return err
	}
	nextSeq, count := 0, 0
	if len(seqRows.Values) > 0 {
		sr := sqlitedb.RowOf(seqRows.Values[0])
		nextSeq = sr.Int(0)
		count = sr.Int(1)
	}

	var sessionUpdate sqlitedb.Statement
	if summaryOK {
		if summary.ID == "" {
			summary.ID = item.sessionID
		}
		if item.updatedAt > summary.UpdatedAt {
			summary.UpdatedAt = item.updatedAt
		}
		summary.MessageCount = count + 1
		sessionUpdate, err = updateSummaryStatement(item.sessionID, summary)
		if err != nil {
			return err
		}
	} else {
		// 因为 summary JSON 损坏，绝不伪造摘要覆盖 summary 与 parent_id/project_id/owner/archived/pinned 列。
		sessionUpdate = sqlitedb.Statement{
			SQL:  "UPDATE sessions SET updated_at = MAX(updated_at, ?) WHERE id = ?",
			Args: []any{item.updatedAt, item.sessionID},
		}
	}

	stmts := make([]sqlitedb.Statement, 0, 4)
	if ctxStmt != nil {
		stmts = append(stmts, *ctxStmt)
	}
	stmts = append(stmts, sqlitedb.Statement{
		SQL:  "INSERT INTO records (session_id, seq, body) VALUES (?, ?, ?)",
		Args: []any{item.sessionID, nextSeq, string(msgJSON)},
	})
	skipToolUseIDs := resolveRecordFTSSkipIDsOn(ctx, rw, item.sessionID, nextSeq, msg, nil)
	stmts = appendRecordFTSInsert(stmts, item.sessionID, nextSeq, msg, skipToolUseIDs)
	stmts = append(stmts, sessionUpdate, deleteDraftStmt)
	_, err = rw.Transaction(ctx, stmts)
	return err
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

func readRawDraftOn(ctx context.Context, db *sqlitedb.DB, sessionID string) (*rawDraftRow, error) {
	rows, err := db.Query(ctx, "SELECT head, updated_at FROM drafts WHERE session_id = ?", sessionID)
	if err != nil {
		return nil, err
	}
	if len(rows.Values) == 0 {
		return nil, nil
	}
	row := sqlitedb.RowOf(rows.Values[0])
	head := row.String(0)
	updatedAt := row.Int64(1)
	cRows, err := db.Query(ctx, "SELECT n, body FROM draft_chunks WHERE session_id = ? ORDER BY n ASC", sessionID)
	if err != nil {
		return nil, err
	}
	chunks := make([]rawDraftChunk, 0, len(cRows.Values))
	for _, r := range cRows.Values {
		cr := sqlitedb.RowOf(r)
		chunks = append(chunks, rawDraftChunk{n: cr.Int(0), body: cr.String(1)})
	}
	return &rawDraftRow{head: head, updatedAt: updatedAt, chunks: chunks}, nil
}
