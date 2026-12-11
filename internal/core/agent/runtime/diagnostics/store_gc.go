// store_gc.go 实现 diagnostics.db 的撤回截断孤儿 parts 清理、删会话清理与启动 KeepOnly 兜底 GC。
package diagnostics

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"

	"plume/internal/infra/redact"
	"plume/internal/infra/storage/sqlitedb"
)

// TruncateAfter 撤回会话记录时按时间戳截断诊断事件并单事务清除孤儿 parts。
func (s *Store) TruncateAfter(sessionID string, cutoffUnixMs int64) error {
	if s == nil || s.eng == nil || strings.TrimSpace(sessionID) == "" {
		return nil
	}
	s.Flush()
	ctx := context.Background()
	err := s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		if _, err := rw.Execute(ctx, `DELETE FROM observations WHERE session = ? AND at >= ?`, sessionID, cutoffUnixMs); err != nil {
			return err
		}
		return pruneOrphanPartsLocked(ctx, rw, sessionID)
	})
	if err != nil {
		if errors.Is(err, sqlitedb.ErrClosed) {
			return nil
		}
		return err
	}
	if s.parts != nil {
		s.parts.deleteSession(sessionID)
	}
	s.bumpSessionVersion(sessionID)
	return nil
}

// DeleteSession 在删会话时同步清空该会话在 diagnostics.db 的全部 observations 与 parts。
func (s *Store) DeleteSession(sessionID string) error {
	if s == nil || s.eng == nil || strings.TrimSpace(sessionID) == "" {
		return nil
	}
	s.Flush()
	_, err := s.eng.Tx(context.Background(), []sqlitedb.Statement{
		{SQL: `DELETE FROM observations WHERE session = ?`, Args: []any{sessionID}},
		{SQL: `DELETE FROM parts WHERE session = ?`, Args: []any{sessionID}},
	})
	if err != nil {
		if errors.Is(err, sqlitedb.ErrClosed) {
			return nil
		}
		return err
	}
	if s.parts != nil {
		s.parts.deleteSession(sessionID)
	}
	s.bumpSessionVersion(sessionID)
	return nil
}

// KeepOnly 启动兜底 GC：删除不在 liveSessionIDs 中的孤儿会话诊断数据。
func (s *Store) KeepOnly(liveSessionIDs map[string]bool) error {
	if s == nil || s.eng == nil {
		return nil
	}
	s.Flush()
	ctx := context.Background()
	var removedSessions []string
	err := s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		rows, err := rw.Query(ctx, `SELECT DISTINCT session FROM observations UNION SELECT DISTINCT session FROM parts`)
		if err != nil {
			return err
		}
		var stmts []sqlitedb.Statement
		for _, r := range rows.Values {
			sid := sqlitedb.RowOf(r).String(0)
			if sid != "" && !liveSessionIDs[sid] {
				removedSessions = append(removedSessions, sid)
				stmts = append(stmts,
					sqlitedb.Statement{SQL: `DELETE FROM observations WHERE session = ?`, Args: []any{sid}},
					sqlitedb.Statement{SQL: `DELETE FROM parts WHERE session = ?`, Args: []any{sid}},
				)
			}
		}
		if len(stmts) == 0 {
			return nil
		}
		_, err = rw.Transaction(ctx, stmts)
		return err
	})
	if err != nil {
		if errors.Is(err, sqlitedb.ErrClosed) {
			return nil
		}
		return err
	}
	if len(removedSessions) == 0 {
		return nil
	}
	if s.parts != nil {
		s.parts.keepOnlySessions(liveSessionIDs)
	}
	s.verCount.Add(1)
	for _, sid := range removedSessions {
		s.sessionVerCounter(sid).Add(1)
	}
	return nil
}

// CountParts 返回指定会话当前去重存储的 parts 数量（便于测试与存储诊断）。
func (s *Store) CountParts(sessionID string) int {
	if s == nil || s.eng == nil || strings.TrimSpace(sessionID) == "" {
		return 0
	}
	s.Flush()
	row, ok, err := s.eng.QueryRowRO(context.Background(), `SELECT COUNT(*) FROM parts WHERE session = ?`, sessionID)
	if err != nil || !ok {
		return 0
	}
	return row.Int(0)
}

func pruneOrphanPartsLocked(ctx context.Context, rw *sqlitedb.DB, sessionID string) error {
	rows, err := rw.Query(ctx, `SELECT payload FROM observations WHERE session = ?`, sessionID)
	if err != nil {
		return err
	}
	keep := map[string]bool{}
	for _, r := range rows.Values {
		var obs Observation
		if json.Unmarshal([]byte(sqlitedb.RowOf(r).String(0)), &obs) == nil && obs.RequestRef != nil {
			if obs.RequestRef.SystemPromptHash != "" {
				keep[obs.RequestRef.SystemPromptHash] = true
			}
			if obs.RequestRef.ToolsHash != "" {
				keep[obs.RequestRef.ToolsHash] = true
			}
			for _, h := range obs.RequestRef.MessageHashes {
				if h != "" {
					keep[h] = true
				}
			}
		}
	}
	pRows, err := rw.Query(ctx, `SELECT hash FROM parts WHERE session = ?`, sessionID)
	if err != nil {
		return err
	}
	var stmts []sqlitedb.Statement
	for _, r := range pRows.Values {
		h := sqlitedb.RowOf(r).String(0)
		if h != "" && !keep[h] {
			stmts = append(stmts, sqlitedb.Statement{
				SQL:  `DELETE FROM parts WHERE session = ? AND hash = ?`,
				Args: []any{sessionID, h},
			})
		}
	}
	if len(stmts) == 0 {
		return nil
	}
	_, err = rw.Transaction(ctx, stmts)
	return err
}

func sanitizeField(v string) string {
	if len(v) > maxObsFieldBytes {
		v, _ = redact.ClipUTF8Bytes(v, maxObsFieldBytes)
	}
	return redact.Text(v)
}

func sanitizeObservation(obs Observation) Observation {
	obs.Summary = sanitizeField(obs.Summary)
	obs.Detail = sanitizeField(obs.Detail)
	obs.Input = sanitizeField(obs.Input)
	obs.Output = sanitizeField(obs.Output)
	return obs
}

func shortHash(body string) string {
	sum := sha256.Sum256([]byte(body))
	enc := base64.RawURLEncoding.EncodeToString(sum[:])
	if len(enc) > partHashChars {
		return enc[:partHashChars]
	}
	return enc
}
