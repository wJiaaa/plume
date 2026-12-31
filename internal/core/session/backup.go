// backup.go 导出源库覆写保护哨兵错误，并封装会话导出/诊断树快照的原始表读取、关联检索、批量停机原因查询与递归脱敏辅助。
package session

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"plume/internal/infra/locales"
	"plume/internal/infra/redact"
	"plume/internal/infra/storage/sqlitedb"
)

// ErrExportOverwriteSource 表示导出目标路径命中正在使用的源数据库或其 WAL/SHM/Journal 文件。
var ErrExportOverwriteSource = sqlitedb.ErrBackupOverwriteSource

type rawNativeUIStateRow struct {
	blockKey  string
	stateJSON string
	updatedAt int64
}

type rawTraceEventRow struct {
	seq       int64
	turn      int
	recordSeq int
	at        int64
	engineID  string
	source    string
	status    string
	callID    string
	requestID string
	body      string
}

type rawMediaAssetRow struct {
	objectID    string
	scope       string
	kind        string
	source      string
	mime        string
	width       int
	height      int
	size        int64
	sessionID   string
	callID      string
	title       string
	prompt      string
	model       string
	aspectRatio string
	batchIndex  int
	extraJSON   string
	createdAt   int64
	updatedAt   int64
}

type sessionExportPayload struct {
	summary     Summary
	rawContext  string
	records     []Record
	recordJSONs []string
	queue       []QueueItem
	queueJSONs  []string
	draft       *rawDraftRow
	spends      []SpendRecord
	uiStates    []rawNativeUIStateRow
	traceRows   []rawTraceEventRow
	mediaRefs   []MediaRefEntry
}

func readRawNativeUIStatesOn(ctx context.Context, db *sqlitedb.DB, sessionID string) ([]rawNativeUIStateRow, error) {
	rows, err := db.Query(
		ctx,
		"SELECT block_key, state_json, updated_at FROM native_ui_states WHERE session_id = ? ORDER BY updated_at DESC, rowid DESC",
		sessionID,
	)
	if err != nil {
		return nil, err
	}
	return scanRawNativeUIStateRows(rows.Values), nil
}

func scanRawNativeUIStateRows(values [][]any) []rawNativeUIStateRow {
	out := make([]rawNativeUIStateRow, 0, len(values))
	for _, r := range values {
		row := sqlitedb.RowOf(r)
		if row.Len() < 3 {
			continue
		}
		key := row.String(0)
		if key == "" {
			continue
		}
		out = append(out, rawNativeUIStateRow{
			blockKey:  key,
			stateJSON: row.String(1),
			updatedAt: row.Int64(2),
		})
	}
	return out
}

func readRawContextOn(ctx context.Context, db *sqlitedb.DB, sessionID string) (string, error) {
	rows, err := db.Query(ctx, "SELECT COALESCE(context, '') FROM sessions WHERE id = ?", sessionID)
	if err != nil {
		return "", locales.Wrap(locales.SessionErrRead(sessionID, err.Error()), err)
	}
	if len(rows.Values) == 0 {
		return "", nil
	}
	return sqlitedb.RowOf(rows.Values[0]).String(0), nil
}

func readRawTraceEventRowsOn(ctx context.Context, db *sqlitedb.DB, sessionID string) ([]rawTraceEventRow, error) {
	rows, err := db.Query(
		ctx,
		`SELECT seq, turn, record_seq, at, engine_id, source, status, call_id, request_id, body
		 FROM trace_events WHERE session_id = ? ORDER BY seq ASC`,
		sessionID,
	)
	if err != nil {
		return nil, err
	}
	out := make([]rawTraceEventRow, 0, len(rows.Values))
	for _, r := range rows.Values {
		row := sqlitedb.RowOf(r)
		if row.Len() < 10 {
			continue
		}
		out = append(out, rawTraceEventRow{
			seq:       row.Int64(0),
			turn:      row.Int(1),
			recordSeq: row.Int(2),
			at:        row.Int64(3),
			engineID:  row.String(4),
			source:    row.String(5),
			status:    row.String(6),
			callID:    row.String(7),
			requestID: row.String(8),
			body:      row.String(9),
		})
	}
	return out, nil
}

func decodeRawTraceRows(sessionID string, rows []rawTraceEventRow) []TraceEvent {
	if len(rows) == 0 {
		return nil
	}
	out := make([]TraceEvent, 0, len(rows))
	for _, r := range rows {
		var body storedTraceBody
		_ = json.Unmarshal([]byte(r.body), &body)
		recSeq := r.recordSeq
		out = append(out, TraceEvent{
			Seq:         r.seq,
			SessionID:   sessionID,
			Turn:        r.turn,
			RecordSeq:   &recSeq,
			At:          r.at,
			EngineID:    r.engineID,
			Source:      r.source,
			Status:      r.status,
			CallID:      r.callID,
			RequestID:   r.requestID,
			Summary:     body.Summary,
			Detail:      body.Detail,
			Input:       body.Input,
			ToolName:    body.ToolName,
			Provider:    body.Provider,
			Model:       body.Model,
			StartedAt:   body.StartedAt,
			FinishedAt:  body.FinishedAt,
			DurationMs:  body.DurationMs,
			Usage:       body.Usage,
			HookTrace:   body.HookTrace,
			Request:     body.Request,
			Attribution: body.Attribution,
		})
	}
	return out
}

func readRawMediaRefsOn(ctx context.Context, db *sqlitedb.DB, sessionID string) ([]MediaRefEntry, error) {
	rows, err := db.Query(
		ctx,
		"SELECT object_id, mime, created_at FROM media_refs WHERE scope = ? ORDER BY created_at DESC, object_id ASC",
		sessionID,
	)
	if err != nil {
		return nil, err
	}
	out := make([]MediaRefEntry, 0, len(rows.Values))
	for _, r := range rows.Values {
		row := sqlitedb.RowOf(r)
		if row.Len() < 3 {
			continue
		}
		id := strings.TrimSpace(row.String(0))
		if id == "" {
			continue
		}
		out = append(out, MediaRefEntry{
			ObjectID:  id,
			MIME:      row.String(1),
			CreatedAt: row.Int64(2),
		})
	}
	return out, nil
}

func readRawMediaAssetsForExportOn(
	ctx context.Context,
	db *sqlitedb.DB,
	sessionIDs []string,
	objectIDs []string,
) ([]rawMediaAssetRow, error) {
	seen := make(map[string]bool)
	var out []rawMediaAssetRow
	appendRows := func(rows [][]any) {
		for _, r := range rows {
			row := sqlitedb.RowOf(r)
			if row.Len() < 18 {
				continue
			}
			oid := row.String(0)
			if oid == "" || seen[oid] {
				continue
			}
			seen[oid] = true
			out = append(out, rawMediaAssetRow{
				objectID:    oid,
				scope:       row.String(1),
				kind:        row.String(2),
				source:      row.String(3),
				mime:        row.String(4),
				width:       row.Int(5),
				height:      row.Int(6),
				size:        row.Int64(7),
				sessionID:   row.String(8),
				callID:      row.String(9),
				title:       row.String(10),
				prompt:      row.String(11),
				model:       row.String(12),
				aspectRatio: row.String(13),
				batchIndex:  row.Int(14),
				extraJSON:   row.String(15),
				createdAt:   row.Int64(16),
				updatedAt:   row.Int64(17),
			})
		}
	}
	const assetSelectCols = `object_id, scope, kind, source, mime, width, height, size,
		session_id, call_id, title, prompt, model, aspect_ratio, batch_index, extra_json, created_at, updated_at`
	if len(sessionIDs) > 0 {
		ph, args := inClauseArgs(sessionIDs)
		rows, err := db.Query(ctx, "SELECT "+assetSelectCols+" FROM media_assets WHERE session_id IN ("+ph+") ORDER BY created_at ASC, object_id ASC", args...)
		if err != nil {
			return nil, err
		}
		appendRows(rows.Values)
	}
	for start := 0; start < len(objectIDs); start += mediaQueryBatchSize {
		end := min(start+mediaQueryBatchSize, len(objectIDs))
		ph, args := inClauseArgs(objectIDs[start:end])
		rows, err := db.Query(ctx, "SELECT "+assetSelectCols+" FROM media_assets WHERE object_id IN ("+ph+") ORDER BY created_at ASC, object_id ASC", args...)
		if err != nil {
			return nil, err
		}
		appendRows(rows.Values)
	}
	return out, nil
}

func readRawMediaLineageForExportOn(ctx context.Context, db *sqlitedb.DB, objectIDs []string) ([]MediaLineageEdge, error) {
	if len(objectIDs) == 0 {
		return nil, nil
	}
	allowed := make(map[string]bool, len(objectIDs))
	for _, id := range objectIDs {
		allowed[id] = true
	}
	seen := make(map[lineageEdgeKey]bool)
	var out []MediaLineageEdge
	for start := 0; start < len(objectIDs); start += mediaQueryBatchSize {
		end := min(start+mediaQueryBatchSize, len(objectIDs))
		ph, args := inClauseArgs(objectIDs[start:end])
		bothArgs := make([]any, 0, len(args)*2)
		bothArgs = append(bothArgs, args...)
		bothArgs = append(bothArgs, args...)
		rows, err := db.Query(
			ctx,
			"SELECT parent_id, child_id, relation, created_at FROM media_lineage WHERE parent_id IN ("+ph+") OR child_id IN ("+ph+")",
			bothArgs...,
		)
		if err != nil {
			return nil, err
		}
		for _, r := range rows.Values {
			row := sqlitedb.RowOf(r)
			if row.Len() < 4 {
				continue
			}
			pid, cid, rel := row.String(0), row.String(1), row.String(2)
			if !allowed[pid] || !allowed[cid] {
				continue
			}
			k := lineageEdgeKey{parentID: pid, childID: cid, relation: rel}
			if seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, MediaLineageEdge{
				ParentID:  pid,
				ChildID:   cid,
				Relation:  rel,
				CreatedAt: row.Int64(3),
			})
		}
	}
	return out, nil
}

func readRootSessionIDOn(ctx context.Context, db *sqlitedb.DB, sessionID string) (string, error) {
	cur := strings.TrimSpace(sessionID)
	if cur == "" {
		return "", ErrSessionNotFound
	}
	visited := map[string]bool{cur: true}
	for depth := 0; depth < 16; depth++ {
		rows, err := db.Query(ctx, "SELECT parent_id FROM sessions WHERE id = ?", cur)
		if err != nil {
			return "", locales.Wrap(locales.SessionErrRead(cur, err.Error()), err)
		}
		if len(rows.Values) == 0 {
			if depth == 0 {
				return "", ErrSessionNotFound
			}
			return cur, nil
		}
		parent := strings.TrimSpace(sqlitedb.RowOf(rows.Values[0]).String(0))
		if parent == "" || visited[parent] {
			return cur, nil
		}
		visited[parent] = true
		cur = parent
	}
	return cur, nil
}

// listTreeSessionIDsOn 从 rootID 广度优先递归收集其自身与全部 parent_id 后代子会话，
// 保持父会话在子会话之前并以 seen 集合防环；若 rootID 不存在则返回空切片。
func listTreeSessionIDsOn(ctx context.Context, db *sqlitedb.DB, rootID string) ([]string, error) {
	root := strings.TrimSpace(rootID)
	if root == "" {
		return nil, nil
	}
	checkRows, err := db.Query(ctx, "SELECT id FROM sessions WHERE id = ?", root)
	if err != nil {
		return nil, locales.Wrap(locales.SessionErrList(err.Error()), err)
	}
	if len(checkRows.Values) == 0 {
		return nil, nil
	}
	queue := []string{root}
	seen := map[string]bool{root: true}
	ordered := make([]string, 0, 4)
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		ordered = append(ordered, cur)
		rows, qerr := db.Query(ctx, "SELECT id FROM sessions WHERE parent_id = ? ORDER BY rowid ASC", cur)
		if qerr != nil {
			return nil, locales.Wrap(locales.SessionErrList(qerr.Error()), qerr)
		}
		for _, cid := range scanSessionIDs(rows.Values) {
			if cid != "" && !seen[cid] {
				seen[cid] = true
				queue = append(queue, cid)
			}
		}
	}
	return ordered, nil
}

func listRelatedSessionRefsOn(ctx context.Context, db *sqlitedb.DB, rootID string) ([]RelatedSessionRef, error) {
	rows, err := db.Query(
		ctx,
		`SELECT id, updated_at, summary FROM sessions
		 WHERE id != ? AND parent_id = ''
		   AND (json_extract(summary, '$.spawnedFromMeta.sessionId') = ? OR json_extract(summary, '$.forkedFrom') = ?)
		 ORDER BY updated_at DESC, rowid DESC`,
		rootID, rootID, rootID,
	)
	if err != nil {
		return nil, err
	}
	out := make([]RelatedSessionRef, 0, len(rows.Values))
	for _, r := range rows.Values {
		row := sqlitedb.RowOf(r)
		sid := row.String(0)
		sum, err := decodeSummary(sid, row.String(2))
		if err != nil {
			continue
		}
		rel := "forked"
		if sum.SpawnOriginID() == rootID {
			rel = "spawned"
		}
		out = append(out, RelatedSessionRef{
			ID:        sum.ID,
			Relation:  rel,
			Title:     sum.Title,
			Owner:     sum.Owner,
			UpdatedAt: sum.UpdatedAt,
		})
	}
	return out, nil
}

func inClauseArgs(items []string) (string, []any) {
	ph := make([]string, len(items))
	args := make([]any, len(items))
	for i, item := range items {
		ph[i] = "?"
		args[i] = item
	}
	return strings.Join(ph, ","), args
}

// TurnStopReasons 经独立只读 WAL 句柄批量查询指定会话持久化的最近一轮停机原因（仅提取 context.stop.reason）。
func (s *Store) TurnStopReasons(ctx context.Context, sessionIDs []string) (map[string]TurnStopReason, error) {
	if s == nil || s.eng == nil || len(sessionIDs) == 0 {
		return nil, nil
	}
	unique := make([]string, 0, len(sessionIDs))
	seen := make(map[string]struct{}, len(sessionIDs))
	for _, raw := range sessionIDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		unique = append(unique, id)
	}
	if len(unique) == 0 {
		return nil, nil
	}
	out := make(map[string]TurnStopReason, len(unique))
	const batchSize = 400
	for start := 0; start < len(unique); start += batchSize {
		end := min(start+batchSize, len(unique))
		ph, args := inClauseArgs(unique[start:end])
		rows, err := s.eng.QueryRowsRO(
			ctx,
			`SELECT id, COALESCE(json_extract(context, '$.stop.reason'), '')
			 FROM sessions
			 WHERE id IN (`+ph+`)
			   AND context IS NOT NULL
			   AND context != ''
			   AND INSTR(context, '"stop"') > 0
			   AND json_valid(context)`,
			args...,
		)
		if err != nil {
			return nil, err
		}
		for _, raw := range rows.Values {
			row := sqlitedb.RowOf(raw)
			if reason := TurnStopReason(strings.TrimSpace(row.String(1))); reason != "" {
				out[row.String(0)] = reason
			}
		}
	}
	return out, nil
}

func redactSummary(sum Summary, homeDir string) Summary {
	sum.Title = redact.TextWithHome(sum.Title, homeDir)
	sum.CWD = redact.TextWithHome(sum.CWD, homeDir)
	if sum.Stop != nil {
		cp := *sum.Stop
		cp.Error = redact.TextWithHome(cp.Error, homeDir)
		sum.Stop = &cp
	}
	return sum
}

func redactSessionPayload(p *sessionExportPayload, homeDir string) error {
	p.summary = redactSummary(p.summary, homeDir)
	if strings.TrimSpace(p.rawContext) != "" {
		p.rawContext = redactJSONString(p.rawContext, homeDir)
	}
	p.recordJSONs = make([]string, len(p.records))
	for i, r := range p.records {
		raw, err := marshalRecordBody(r)
		if err != nil {
			return err
		}
		redacted := redactJSONString(string(raw), homeDir)
		p.recordJSONs[i] = redacted
		var stored storedRecordBody
		if err := json.Unmarshal([]byte(redacted), &stored); err != nil {
			return fmt.Errorf("redact session %s record #%d: %w", p.summary.ID, r.Seq, err)
		}
		p.records[i] = recordFromStoredBody(r.Seq, stored)
	}
	p.queueJSONs = make([]string, len(p.queue))
	for i, q := range p.queue {
		raw, err := json.Marshal(q)
		if err != nil {
			return err
		}
		p.queueJSONs[i] = redactJSONString(string(raw), homeDir)
	}
	if p.draft != nil {
		cp := *p.draft
		cp.head = redactJSONString(cp.head, homeDir)
		if len(p.draft.chunks) > 0 {
			cp.chunks = make([]rawDraftChunk, len(p.draft.chunks))
			for i, ch := range p.draft.chunks {
				cp.chunks[i] = rawDraftChunk{
					n:    ch.n,
					body: redactJSONString(ch.body, homeDir),
				}
			}
		}
		p.draft = &cp
	}
	for i := range p.uiStates {
		p.uiStates[i].stateJSON = redactJSONString(p.uiStates[i].stateJSON, homeDir)
	}
	for i := range p.traceRows {
		p.traceRows[i].body = redactJSONString(p.traceRows[i].body, homeDir)
	}
	return nil
}

func redactMediaAssetRow(a rawMediaAssetRow, homeDir string) rawMediaAssetRow {
	a.title = redact.TextWithHome(a.title, homeDir)
	a.prompt = redact.TextWithHome(a.prompt, homeDir)
	if strings.TrimSpace(a.extraJSON) != "" {
		a.extraJSON = redactJSONString(a.extraJSON, homeDir)
	}
	return a
}

func redactJSONString(raw, homeDir string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return raw
	}
	dec := json.NewDecoder(strings.NewReader(trimmed))
	dec.UseNumber()
	var val any
	if err := dec.Decode(&val); err != nil {
		return redact.TextWithHome(raw, homeDir)
	}
	cleaned := redactJSONValue(val, "", homeDir)
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(cleaned); err != nil {
		return redact.TextWithHome(raw, homeDir)
	}
	return strings.TrimSuffix(buf.String(), "\n")
}

func redactJSONValue(v any, key, homeDir string) any {
	switch cur := v.(type) {
	case string:
		if isProtectedDiagnosticJSONKey(key, cur) {
			return cur
		}
		return redact.TextWithHome(cur, homeDir)
	case map[string]any:
		for k, elem := range cur {
			cur[k] = redactJSONValue(elem, k, homeDir)
		}
		return cur
	case []any:
		for i, elem := range cur {
			cur[i] = redactJSONValue(elem, "", homeDir)
		}
		return cur
	default:
		return v
	}
}

// isProtectedDiagnosticJSONKey 跳过结构化标识、协议枚举与大段内联 base64 二进制，防止误破坏外键与媒体块。
func isProtectedDiagnosticJSONKey(key, val string) bool {
	switch key {
	case "id", "sessionId", "parentId", "projectId", "groupId",
		"toolUseId", "callId", "requestId", "objectId", "clientId",
		"owner", "harnessId", "provider", "model", "mime", "mediaType",
		"type", "role", "status", "source", "reason", "stopReason",
		"via", "code", "blockKey", "relation", "kind", "forkedFrom",
		"encryptedContent":
		return true
	case "data":
		return len(val) > 256 && !strings.ContainsAny(val, " \t\r\n")
	default:
		return false
	}
}

func appendExportRecordStmts(stmts []sqlitedb.Statement, p sessionExportPayload) ([]sqlitedb.Statement, error) {
	var skipToolUseIDs map[string]bool
	for i, r := range p.records {
		var bodyStr string
		if i < len(p.recordJSONs) && p.recordJSONs[i] != "" {
			bodyStr = p.recordJSONs[i]
		} else {
			msgBody, err := marshalRecordBody(r)
			if err != nil {
				return nil, err
			}
			bodyStr = string(msgBody)
		}
		skipToolUseIDs = collectRecallToolUseIDs(r.Message, skipToolUseIDs)
		stmts = append(stmts, sqlitedb.Statement{
			SQL:  "INSERT INTO records (session_id, seq, body) VALUES (?, ?, ?)",
			Args: []any{p.summary.ID, r.Seq, bodyStr},
		})
		stmts = appendRecordFTSInsert(stmts, p.summary.ID, r.Seq, r.Message, skipToolUseIDs)
		stmts = appendMediaRefInserts(stmts, p.summary.ID, r.Message, p.summary.UpdatedAt)
	}
	return stmts, nil
}
