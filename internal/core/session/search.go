// search.go 实现基于 SQLite FTS5 trigram 虚表 records_fts 的消息索引同步、单会话召回检索与跨会话全文搜索。
package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/infra/storage/sqlitedb"
)

const (
	// maxSearchableToolPartRunes 限制单条工具入参/结果写入 records_fts 的最大字符数，防巨型日志撑爆 trigram 索引。
	maxSearchableToolPartRunes = 4096
	// searchScanBatch 是短词逐段扫描时每段的消息条数，约几十毫秒一段，搜到的能尽快先显示。
	searchScanBatch = 2000
	// indexSearchTimeLimit 是全文索引最多用的时间：几万条都命中的词会很慢，到点就改成从最近的往回扫。
	indexSearchTimeLimit = 600 * time.Millisecond
)

// RecordSearchHit 描述单会话消息全文检索的命中记录（按 seq 降序返回）。
type RecordSearchHit struct {
	Seq    int
	Role   string
	Text   string
	Record Record
}

// SessionMessageHit 描述跨会话消息全文检索命中的单条代表记录（按会话去重并按最近活跃排序）。
type SessionMessageHit struct {
	SessionID    string
	SessionTitle string
	ProjectID    string
	Seq          int
	Role         string
	Snippet      string
	UpdatedAt    int64
}

// extractSearchableRecordText 提取单条消息可供全文检索的纯文本，
// 统一跳过合成控制消息、图片二进制及 recall 自身调用与结果，防自回声污染。
func extractSearchableRecordText(msg llm.Message, skipToolUseIDs map[string]bool) string {
	if msg.Synthetic {
		return ""
	}
	var parts []string
	for _, c := range msg.Content {
		switch c.Type {
		case "text":
			if t := strings.TrimSpace(c.Text); t != "" {
				parts = append(parts, t)
			}
		case "tool_use":
			if normalizeHistoricalPlumeToolName(c.Name) == "recall" {
				continue
			}
			if len(c.Input) > 0 {
				parts = append(parts, fmt.Sprintf("[tool:%s] %s", c.Name, clipSearchRunes(string(c.Input), maxSearchableToolPartRunes)))
			}
		case "tool_result":
			if normalizeHistoricalPlumeToolName(c.Name) == "recall" || (c.ToolUseID != "" && skipToolUseIDs[c.ToolUseID]) {
				continue
			}
			if t := strings.TrimSpace(c.Result); t != "" {
				parts = append(parts, fmt.Sprintf("[result:%s] %s", c.Name, clipSearchRunes(t, maxSearchableToolPartRunes)))
			}
		}
	}
	return ensureValidUTF8(strings.Join(parts, "\n"))
}

// ensureValidUTF8 保证写入 SQLite 非 JSON TEXT 列的文本严格满足 UTF-8 契约，
// 与 encoding/json 一致将残留非法字节替换为 U+FFFD，防止辅助索引或元数据列拖垮整笔事务。
func ensureValidUTF8(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	return strings.ToValidUTF8(s, "\uFFFD")
}

func clipSearchRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || len(s) <= maxRunes {
		return s
	}
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes])
}

func collectRecallToolUseIDs(msg llm.Message, dst map[string]bool) map[string]bool {
	for _, c := range msg.Content {
		if c.Type != "tool_use" || c.ID == "" || normalizeHistoricalPlumeToolName(c.Name) != "recall" {
			continue
		}
		if dst == nil {
			dst = make(map[string]bool)
		}
		dst[c.ID] = true
	}
	return dst
}

// resolveRecordFTSSkipIDsOn 在单条与批量写入 FTS5 前收集本条与前序已落盘 recall 的 tool_use.ID，
// 防止携带空 Name 的 recall tool_result 实时写入 records_fts 造成自回声污染。
func resolveRecordFTSSkipIDsOn(
	ctx context.Context, rw *sqlitedb.DB, sessionID string, beforeSeq int, msg llm.Message, skip map[string]bool,
) map[string]bool {
	skip = collectRecallToolUseIDs(msg, skip)
	var need map[string]bool
	for _, c := range msg.Content {
		if c.Type == "tool_result" && strings.TrimSpace(c.Name) == "" && c.ToolUseID != "" && !skip[c.ToolUseID] {
			if need == nil {
				need = make(map[string]bool)
			}
			need[c.ToolUseID] = true
		}
	}
	if len(need) == 0 || rw == nil || beforeSeq <= 0 {
		return skip
	}
	rows, err := rw.Query(
		ctx,
		"SELECT body FROM records WHERE session_id = ? AND seq < ? AND INSTR(body, 'recall') > 0 ORDER BY seq DESC",
		sessionID, beforeSeq,
	)
	if err != nil || len(rows.Values) == 0 {
		return skip
	}
	matched := 0
	for _, r := range rows.Values {
		var stored storedRecordBody
		if json.Unmarshal([]byte(sqlitedb.RowOf(r).String(0)), &stored) != nil {
			continue
		}
		for _, c := range stored.Message.Content {
			if c.Type != "tool_use" || !need[c.ID] || normalizeHistoricalPlumeToolName(c.Name) != "recall" {
				continue
			}
			if skip == nil {
				skip = make(map[string]bool, len(need))
			}
			if !skip[c.ID] {
				skip[c.ID] = true
				matched++
			}
		}
		if matched >= len(need) {
			break
		}
	}
	return skip
}

func appendRecordFTSInsert(stmts []sqlitedb.Statement, sessionID string, seq int, msg llm.Message, skipToolUseIDs map[string]bool) []sqlitedb.Statement {
	text := extractSearchableRecordText(msg, skipToolUseIDs)
	if text == "" {
		return stmts
	}
	return append(stmts, sqlitedb.Statement{
		SQL:  "INSERT OR REPLACE INTO records_fts (rowid, text) SELECT id, ? FROM records WHERE session_id = ? AND seq = ?",
		Args: []any{text, sessionID, seq},
	})
}

func appendRecordFTSUpdate(stmts []sqlitedb.Statement, sessionID string, seq int, msg llm.Message, skipToolUseIDs map[string]bool) []sqlitedb.Statement {
	stmts = append(stmts, sqlitedb.Statement{
		SQL:  "DELETE FROM records_fts WHERE rowid = (SELECT id FROM records WHERE session_id = ? AND seq = ?)",
		Args: []any{sessionID, seq},
	})
	return appendRecordFTSInsert(stmts, sessionID, seq, msg, skipToolUseIDs)
}

func deleteRecordFTSFromStmt(sessionID string, fromSeq int) sqlitedb.Statement {
	return sqlitedb.Statement{
		SQL:  "DELETE FROM records_fts WHERE rowid IN (SELECT id FROM records WHERE session_id = ? AND seq >= ?)",
		Args: []any{sessionID, fromSeq},
	}
}

func deleteRecordFTSSessionStmt(sessionID string) sqlitedb.Statement {
	return sqlitedb.Statement{
		SQL:  "DELETE FROM records_fts WHERE rowid IN (SELECT id FROM records WHERE session_id = ?)",
		Args: []any{sessionID},
	}
}

// SearchSessionRecordsBefore 在单个会话内检索 seq 严格小于 beforeSeq 的匹配消息（按 seq 降序返回），供调用方分页续扫。
func (s *Store) SearchSessionRecordsBefore(ctx context.Context, sessionID, query string, beforeSeq, limit int) ([]RecordSearchHit, error) {
	if s == nil || s.eng == nil || strings.TrimSpace(sessionID) == "" || limit <= 0 || beforeSeq <= 0 {
		return nil, nil
	}
	terms := SplitSearchTerms(query)
	if len(terms) == 0 {
		return nil, nil
	}
	ftsExpr, hasFTS := buildFTS5TrigramQuery(terms)
	if hasFTS {
		return s.searchSessionRecordsFTS(ctx, sessionID, ftsExpr, terms, beforeSeq, limit)
	}
	return s.searchSessionRecordsShort(ctx, sessionID, terms, beforeSeq, limit)
}

func (s *Store) searchSessionRecordsFTS(
	ctx context.Context, sessionID, ftsExpr string, terms []string, beforeSeq, limit int,
) ([]RecordSearchHit, error) {
	pageSize := max(limit*4, 64)
	shortSQL, shortArgs := buildSQLTermFilters(terms, true)
	cursor := beforeSeq
	hits := make([]RecordSearchHit, 0, limit)
	for len(hits) < limit && cursor > 0 {
		args := []any{sessionID, cursor, ftsExpr}
		args = append(args, shortArgs...)
		args = append(args, pageSize)
		rows, err := s.eng.QueryRowsRO(ctx, `
			SELECT r.seq, r.body, f.text
			FROM records_fts f
			JOIN records r ON r.id = f.rowid
			WHERE r.session_id = ? AND r.seq < ? AND f.text MATCH ?`+shortSQL+`
			ORDER BY r.seq DESC
			LIMIT ?
		`, args...)
		if err != nil {
			return nil, locales.Wrap(locales.SessionErrReadMessages(sessionID, err.Error()), err)
		}
		if len(rows.Values) == 0 {
			break
		}
		nextCursor := cursor
		for _, r := range rows.Values {
			row := sqlitedb.RowOf(r)
			seq := row.Int(0)
			if seq < nextCursor {
				nextCursor = seq
			}
			text := row.String(2)
			if _, ok := MatchAllSearchTerms(text, terms); !ok {
				continue
			}
			rec := decodeSingleRecordRow(seq, row.String(1))
			hits = append(hits, RecordSearchHit{Seq: rec.Seq, Role: rec.Message.Role, Text: text, Record: rec})
			if len(hits) >= limit {
				break
			}
		}
		if len(rows.Values) < pageSize || nextCursor >= cursor {
			break
		}
		cursor = nextCursor
	}
	return hits, nil
}

func (s *Store) searchSessionRecordsShort(
	ctx context.Context, sessionID string, terms []string, beforeSeq, limit int,
) ([]RecordSearchHit, error) {
	const pageSize = 200
	termSQL, termArgs := buildSQLTermFilters(terms, false)
	cursor := beforeSeq
	type shortMatch struct {
		seq  int
		text string
	}
	var matched []shortMatch
	var seqs []int
	for len(matched) < limit && cursor > 0 {
		args := []any{sessionID, cursor}
		args = append(args, termArgs...)
		args = append(args, pageSize)
		rows, err := s.eng.QueryRowsRO(ctx, `
			SELECT r.seq, f.text
			FROM records_fts f
			JOIN records r ON r.id = f.rowid
			WHERE r.session_id = ? AND r.seq < ?`+termSQL+`
			ORDER BY r.seq DESC
			LIMIT ?
		`, args...)
		if err != nil {
			return nil, locales.Wrap(locales.SessionErrReadMessages(sessionID, err.Error()), err)
		}
		if len(rows.Values) == 0 {
			break
		}
		nextCursor := cursor
		for _, r := range rows.Values {
			row := sqlitedb.RowOf(r)
			seq := row.Int(0)
			if seq < nextCursor {
				nextCursor = seq
			}
			text := row.String(1)
			if _, ok := MatchAllSearchTerms(text, terms); !ok {
				continue
			}
			matched, seqs = append(matched, shortMatch{seq: seq, text: text}), append(seqs, seq)
			if len(matched) >= limit {
				break
			}
		}
		if len(rows.Values) < pageSize || nextCursor >= cursor {
			break
		}
		cursor = nextCursor
	}
	if len(matched) == 0 {
		return nil, nil
	}
	bodies, err := s.loadRecordBodiesBySeqs(ctx, sessionID, seqs)
	if err != nil {
		return nil, err
	}
	hits := make([]RecordSearchHit, 0, len(matched))
	for _, m := range matched {
		body, ok := bodies[m.seq]
		if !ok {
			continue
		}
		rec := decodeSingleRecordRow(m.seq, body)
		hits = append(hits, RecordSearchHit{Seq: rec.Seq, Role: rec.Message.Role, Text: m.text, Record: rec})
	}
	return hits, nil
}

func (s *Store) loadRecordBodiesBySeqs(ctx context.Context, sessionID string, seqs []int) (map[int]string, error) {
	if len(seqs) == 0 {
		return nil, nil
	}
	placeholders := make([]string, len(seqs))
	args := make([]any, 0, len(seqs)+1)
	args = append(args, sessionID)
	for i, seq := range seqs {
		placeholders[i] = "?"
		args = append(args, seq)
	}
	rows, err := s.eng.QueryRowsRO(ctx,
		"SELECT seq, body FROM records WHERE session_id = ? AND seq IN ("+strings.Join(placeholders, ",")+")",
		args...,
	)
	if err != nil {
		return nil, locales.Wrap(locales.SessionErrReadMessages(sessionID, err.Error()), err)
	}
	out := make(map[int]string, len(rows.Values))
	for _, r := range rows.Values {
		row := sqlitedb.RowOf(r)
		out[row.Int(0)] = row.String(1)
	}
	return out, nil
}

// SearchAllSessions 在全部未归档顶层会话中搜索消息，每个会话取最新一条命中，按最近活跃排序。
//
// 三个字以上的词先走全文索引。更短的词用不上索引，极常见的词索引反而慢，都改成从最近的会话往回逐段扫，
// 每扫到新的命中就把已有结果交给 onHits（可为 nil）。
// ctx 到期时不报错：返回已经找到的，complete 为 false 表示没搜完，此时没有命中不等于不存在。
func (s *Store) SearchAllSessions(
	ctx context.Context, query string, limit int, onHits func([]SessionMessageHit),
) (hits []SessionMessageHit, complete bool, err error) {
	terms := SplitSearchTerms(query)
	if s == nil || s.eng == nil || limit <= 0 || len(terms) == 0 {
		return nil, true, nil
	}
	if ftsExpr, hasFTS := buildFTS5TrigramQuery(terms); hasFTS {
		shortSQL, shortArgs := buildSQLTermFilters(terms, true)
		ftsCtx, cancel := context.WithTimeout(ctx, indexSearchTimeLimit)
		defer cancel()
		rows, ferr := s.queryMatchedSessions(
			ftsCtx, " AND f.text MATCH ?"+shortSQL, append([]any{ftsExpr}, shortArgs...), candidatesPerSession(terms, true, 64), limit,
		)
		if ferr == nil || ftsCtx.Err() == nil {
			return collectSessionMessageHits(rows.Values, terms, limit), ferr == nil, ferr
		}
	}
	hits, err = s.scanSessionsRecentFirst(ctx, terms, limit, onHits)
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return hits, false, nil
	}
	return hits, err == nil, err
}

// queryMatchedSessions 取出满足 filter 的消息，先按会话去重再限制条数，免得命中多的会话挤掉别的会话。
func (s *Store) queryMatchedSessions(ctx context.Context, filter string, args []any, perSession, limit int) (sqlitedb.Rows, error) {
	return s.eng.QueryRowsRO(ctx, `
		WITH matched AS (
			SELECT r.session_id, r.seq, f.text,
			       COALESCE(json_extract(r.body, '$.role'), '') AS role,
			       s.summary, s.updated_at,
			       ROW_NUMBER() OVER (PARTITION BY r.session_id ORDER BY r.seq DESC) AS rn
			FROM records_fts f
			JOIN records r ON r.id = f.rowid
			JOIN sessions s ON s.id = r.session_id
			WHERE s.archived = 0 AND s.parent_id = '' AND s.owner = ''`+filter+`
		)
		SELECT session_id, seq, text, role, summary, updated_at
		FROM matched
		WHERE rn <= ?
		ORDER BY updated_at DESC, seq DESC
		LIMIT ?
	`, append(args, perSession, max(limit*2, 16)*perSession)...)
}

// sessionScanSpan 是一段扫描范围：若干消息不多的会话，或一个长会话里的一截。
type sessionScanSpan struct {
	sessionIDs     []string
	fromSeq, toSeq int
}

func (s *Store) scanSessionsRecentFirst(
	ctx context.Context, terms []string, limit int, onHits func([]SessionMessageHit),
) ([]SessionMessageHit, error) {
	spans, err := s.recentScanSpans(ctx)
	if err != nil {
		return nil, err
	}
	termSQL, termArgs := buildSQLTermFilters(terms, false)
	candidates := candidatesPerSession(terms, false, searchScanBatch)
	var hits []SessionMessageHit
	for _, span := range spans {
		if len(hits) > 0 && len(span.sessionIDs) == 1 && hits[len(hits)-1].SessionID == span.sessionIDs[0] {
			continue // 这个长会话较新的一截里已经有命中
		}
		args := make([]any, 0, len(span.sessionIDs)+len(termArgs)+4)
		for _, id := range span.sessionIDs {
			args = append(args, id)
		}
		args = append(append(args, span.fromSeq, span.toSeq), termArgs...)
		in := strings.TrimPrefix(strings.Repeat(",?", len(span.sessionIDs)), ",")
		rows, err := s.queryMatchedSessions(ctx, " AND r.session_id IN ("+in+") AND r.seq >= ? AND r.seq < ?"+termSQL, args, candidates, limit)
		if err != nil {
			return hits, err
		}
		fresh := collectSessionMessageHits(rows.Values, terms, limit-len(hits))
		if len(fresh) == 0 {
			continue
		}
		hits = append(hits, fresh...)
		if onHits != nil {
			onHits(slices.Clone(hits))
		}
		if len(hits) >= limit {
			break
		}
	}
	return hits, nil
}

// recentScanSpans 把会话按最近活跃排好并切成小段；长会话单独切，从最新的消息往回。
func (s *Store) recentScanSpans(ctx context.Context) ([]sessionScanSpan, error) {
	rows, err := s.eng.QueryRowsRO(ctx, `
		SELECT id, COALESCE((SELECT MAX(seq) + 1 FROM records WHERE session_id = sessions.id), 0)
		FROM sessions WHERE archived = 0 AND parent_id = '' AND owner = ''
		ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	var spans []sessionScanSpan
	grouped := searchScanBatch // 当前这段已有的条数；放满时下一个会话另起一段
	for _, r := range rows.Values {
		id, count := sqlitedb.RowOf(r).String(0), sqlitedb.RowOf(r).Int(1)
		if count == 0 {
			continue
		}
		if count > searchScanBatch {
			for to := count; to > 0; to -= searchScanBatch {
				spans = append(spans, sessionScanSpan{sessionIDs: []string{id}, fromSeq: max(0, to-searchScanBatch), toSeq: to})
			}
			grouped = searchScanBatch
			continue
		}
		if grouped+count > searchScanBatch {
			spans = append(spans, sessionScanSpan{toSeq: searchScanBatch})
			grouped = 0
		}
		last := &spans[len(spans)-1]
		last.sessionIDs, grouped = append(last.sessionIDs, id), grouped+count
	}
	return spans, nil
}

func collectSessionMessageHits(values [][]any, terms []string, limit int) []SessionMessageHit {
	seenSession := make(map[string]bool, limit)
	hits := make([]SessionMessageHit, 0, limit)
	for _, r := range values {
		row := sqlitedb.RowOf(r)
		sid := row.String(0)
		if sid == "" || seenSession[sid] {
			continue
		}
		text := row.String(2)
		matchPos, ok := MatchAllSearchTerms(text, terms)
		if !ok {
			continue
		}
		sum, decErr := decodeSummary(sid, row.String(4))
		if decErr != nil || sum.SessionKind() != SessionKindTop {
			continue
		}
		seenSession[sid] = true
		hits = append(hits, SessionMessageHit{
			SessionID:    sid,
			SessionTitle: sum.Title,
			ProjectID:    sum.ProjectID,
			Seq:          row.Int(1),
			Role:         row.String(3),
			Snippet:      buildSingleLineSearchSnippet(text, matchPos, 72),
			UpdatedAt:    row.Int64(5),
		})
		if len(hits) >= limit {
			break
		}
	}
	return hits
}

// buildSQLTermFilters 将可安全在 SQLite 下推过滤的词项转为 AND 子句；
// 纯 ASCII 词走 lower() 大小写不敏感匹配，无大小写区分的非 ASCII 词（如中文）走原样 instr 匹配，
// 含大小写差异的非 ASCII 词（如德语/西里尔字母）保留给 Go 侧全 Unicode strings.ToLower 过滤避免误杀。
func buildSQLTermFilters(terms []string, shortOnly bool) (string, []any) {
	var where strings.Builder
	var args []any
	for _, term := range terms {
		if shortOnly && len([]rune(term)) >= 3 {
			continue
		}
		switch {
		case isASCIIString(term):
			where.WriteString(" AND instr(lower(f.text), ?) > 0")
			args = append(args, term)
		case !hasNonASCIICaseFolding(term):
			where.WriteString(" AND instr(f.text, ?) > 0")
			args = append(args, term)
		}
	}
	return where.String(), args
}

// candidatesPerSession 返回每个会话要取几条候选。一般一条就够；含大小写的非 ASCII 词（如 "Über"）
// SQLite 折叠不了，要多取 many 条交给 Go 精确匹配。indexed 表示三个字以上的词已由全文索引匹配过。
func candidatesPerSession(terms []string, indexed bool, many int) int {
	for _, term := range terms {
		if hasNonASCIICaseFolding(term) && (!indexed || len([]rune(term)) < 3) {
			return many
		}
	}
	return 1
}

func isASCIIString(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func hasNonASCIICaseFolding(s string) bool {
	for _, r := range s {
		if r >= 0x80 && unicode.ToLower(r) != unicode.ToUpper(r) {
			return true
		}
	}
	return false
}

func decodeSingleRecordRow(seq int, rawBody string) Record {
	var stored storedRecordBody
	if err := json.Unmarshal([]byte(rawBody), &stored); err != nil {
		stored.Message = llm.Message{
			Role:    llm.RoleAssistant,
			Content: []llm.Content{{Type: "text", Text: locales.SessionRecordCorrupted()}},
		}
	} else {
		normalizeHistoricalRecordToolNames(&stored.Message)
	}
	return recordFromStoredBody(seq, stored)
}

// SplitSearchTerms 规范化并按空白拆分搜索查询词项（强制清洗非法 UTF-8 与 NUL 字节），供会话全文检索与 recall 复用。
func SplitSearchTerms(q string) []string {
	clean := strings.ReplaceAll(ensureValidUTF8(q), "\x00", " ")
	raw := strings.Fields(strings.ToLower(strings.TrimSpace(clean)))
	out := make([]string, 0, len(raw))
	for _, t := range raw {
		if t != "" {
			out = append(out, t)
		}
	}
	return out
}

func buildFTS5TrigramQuery(terms []string) (expr string, hasFTS bool) {
	quoted := make([]string, 0, len(terms))
	for _, t := range terms {
		t = strings.ReplaceAll(t, "\x00", "")
		if len([]rune(t)) < 3 {
			continue
		}
		escaped := strings.ReplaceAll(t, `"`, `""`)
		quoted = append(quoted, `"`+escaped+`"`)
	}
	return strings.Join(quoted, " "), len(quoted) > 0
}

// MatchAllSearchTerms 执行全词项大小写不敏感 AND 匹配，返回首个命中位置的 rune 偏移供 UTF-8 安全开窗。
func MatchAllSearchTerms(text string, terms []string) (int, bool) {
	if len(terms) == 0 {
		return -1, false
	}
	lower := strings.ToLower(text)
	firstBytePos := -1
	for _, term := range terms {
		idx := strings.Index(lower, term)
		if idx < 0 {
			return -1, false
		}
		if firstBytePos < 0 || idx < firstBytePos {
			firstBytePos = idx
		}
	}
	return len([]rune(lower[:firstBytePos])), true
}

func buildSingleLineSearchSnippet(text string, centerRune, window int) string {
	r := []rune(text)
	if len(r) == 0 {
		return ""
	}
	start := max(0, centerRune-window/3)
	end := min(len(r), start+window)
	if end-start < window {
		start = max(0, end-window)
	}
	snippet := strings.Join(strings.Fields(string(r[start:end])), " ")
	if start > 0 {
		snippet = "…" + snippet
	}
	if end < len(r) {
		snippet += "…"
	}
	return snippet
}
