// records.go 负责会话消息记录的无锁只读查询、原子追加、原位更新、截断回滚与分叉复制。
package session

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/infra/storage/sqlitedb"
)

// storedRecordBody 将 llm.Message 与可选协作扩展元数据拍平写入 records.body，确保与既有 JSON 100% 兼容。
type storedRecordBody struct {
	llm.Message
	ClientID        string                 `json:"clientId,omitempty"`
	Origin          string                 `json:"origin,omitempty"`
	FromPlugin      string                 `json:"fromPlugin,omitempty"`
	AnsweredBy      string                 `json:"answeredBy,omitempty"`
	Delivery        *RecordDeliveryMeta    `json:"delivery,omitempty"`
	Peer            *RecordPeerMeta        `json:"peer,omitempty"`
	TurnContext     *RecordTurnContext     `json:"turnContext,omitempty"`
	InteractionCard *RecordInteractionCard `json:"interactionCard,omitempty"`
	OutcomeReply    *RecordOutcomeReply    `json:"outcomeReply,omitempty"`
}

func recordFromStoredBody(seq int, stored storedRecordBody) Record {
	return Record{
		Seq:             seq,
		ClientID:        stored.ClientID,
		Message:         stored.Message,
		Origin:          stored.Origin,
		FromPlugin:      stored.FromPlugin,
		AnsweredBy:      stored.AnsweredBy,
		Delivery:        stored.Delivery,
		Peer:            stored.Peer,
		TurnContext:     stored.TurnContext,
		InteractionCard: stored.InteractionCard,
		OutcomeReply:    stored.OutcomeReply,
	}
}

func marshalRecordBody(rec Record) ([]byte, error) {
	var tc *RecordTurnContext
	if !rec.TurnContext.IsEmpty() {
		cp := *rec.TurnContext
		tc = &cp
	}
	return json.Marshal(storedRecordBody{
		Message:         rec.Message,
		ClientID:        rec.ClientID,
		Origin:          rec.Origin,
		FromPlugin:      rec.FromPlugin,
		AnsweredBy:      rec.AnsweredBy,
		Delivery:        rec.Delivery,
		Peer:            rec.Peer,
		TurnContext:     tc,
		InteractionCard: rec.InteractionCard,
		OutcomeReply:    rec.OutcomeReply,
	})
}

// Records 经独立只读 WAL 句柄无锁读取会话全部消息记录并在锁外解码 JSON；单条损坏时降级为可读提示。
func (s *Store) Records(ctx context.Context, sessionID string) ([]Record, error) {
	rows, err := s.eng.QueryRowsRO(ctx, "SELECT seq, body FROM records WHERE session_id = ? ORDER BY seq", sessionID)
	if err != nil {
		return nil, locales.Wrap(locales.SessionErrReadMessages(sessionID, err.Error()), err)
	}
	return decodeRecordRows(rows.Values), nil
}

// RecordsTail 经独立只读 WAL 句柄无锁读取会话尾部最新 limit 条消息记录，并按 seq 升序返回。
func (s *Store) RecordsTail(ctx context.Context, sessionID string, limit int) ([]Record, error) {
	if limit <= 0 {
		return nil, nil
	}
	rows, err := s.eng.QueryRowsRO(
		ctx,
		"SELECT seq, body FROM records WHERE session_id = ? ORDER BY seq DESC LIMIT ?",
		sessionID,
		limit,
	)
	if err != nil {
		return nil, locales.Wrap(locales.SessionErrReadMessages(sessionID, err.Error()), err)
	}
	recs := decodeRecordRows(rows.Values)
	slices.Reverse(recs)
	return recs, nil
}

func recordsOn(ctx context.Context, db *sqlitedb.DB, sessionID string) ([]Record, error) {
	rows, err := db.Query(ctx, "SELECT seq, body FROM records WHERE session_id = ? ORDER BY seq", sessionID)
	if err != nil {
		return nil, locales.Wrap(locales.SessionErrReadMessages(sessionID, err.Error()), err)
	}
	return decodeRecordRows(rows.Values), nil
}

func decodeRecordRows(values [][]any) []Record {
	records := make([]Record, 0, len(values))
	for _, r := range values {
		row := sqlitedb.RowOf(r)
		records = append(records, decodeSingleRecordRow(row.Int(0), row.String(1)))
	}
	return records
}

var (
	historicalBuiltinLocalToCanonical = map[string]string{
		"task":                "plume.subagents/task",
		"stop_subagent":       "plume.subagents/stop_subagent",
		"yield":               "plume.subagents/yield",
		"spawn_session":       "plume.spawn-session/spawn_session",
		"hand_off_to_session": "plume.spawn-session/hand_off_to_session",
		"dispatch_task":       "plume.side-chat/dispatch_task",
		"read_main_chat":      "plume.side-chat/read_main_chat",
		"control_main":        "plume.side-chat/control_main",
		"send_to_session":     "plume.side-chat/send_to_session",
		"send_message":        "plume.sessions/send_message",
		"generate_image":      "plume.image/generate_image",
		"preview":             "plume.preview/preview",
	}
	historicalBuiltinWireToCanonical = buildHistoricalBuiltinWireMap()
)

func buildHistoricalBuiltinWireMap() map[string]string {
	canonicals := make([]string, 0, len(historicalBuiltinLocalToCanonical))
	for _, c := range historicalBuiltinLocalToCanonical {
		canonicals = append(canonicals, c)
	}
	codec := llm.NewToolNameCodecFromNames(canonicals)
	out := make(map[string]string, len(canonicals))
	for _, c := range canonicals {
		if wire := codec.Encode(c); wire != "" && wire != c {
			out[wire] = c
		}
	}
	return out
}

// normalizeHistoricalRecordToolNames 在 SQLite 历史读入唯一边界将早期版本落盘的 Plume MCP 传输名
// （mcp__plume__* / mcp_plume_* 与未解码的官方内置插件哈希 wire 名）归一为规范工具名，
// 确保上层业务与 UI 永远只消费规范名而不残留跨包传输前缀补丁。
func normalizeHistoricalRecordToolNames(msg *llm.Message) {
	if msg == nil {
		return
	}
	for i := range msg.Content {
		blk := &msg.Content[i]
		if (blk.Type == "tool_use" || blk.Type == "tool_result") && blk.Name != "" {
			blk.Name = normalizeHistoricalPlumeToolName(blk.Name)
		}
	}
}

func normalizeHistoricalPlumeToolName(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return raw
	}
	if canonical, ok := historicalBuiltinWireToCanonical[trimmed]; ok {
		return canonical
	}
	for _, prefix := range []string{
		"mcp__plume_direct__",
		"mcp__plume-direct__",
		"mcp__plume__",
		"mcp_plume_direct_",
		"mcp_plume-direct_",
		"mcp_plume_",
	} {
		if !strings.HasPrefix(trimmed, prefix) {
			continue
		}
		rest := strings.TrimSpace(strings.TrimPrefix(trimmed, prefix))
		if rest == "" {
			return trimmed
		}
		if canonical, ok := historicalBuiltinWireToCanonical[rest]; ok {
			return canonical
		}
		if canonical, ok := historicalBuiltinLocalToCanonical[rest]; ok {
			return canonical
		}
		return rest
	}
	return trimmed
}

// Messages 按顺序返回会话的全部消息。
func (s *Store) Messages(ctx context.Context, sessionID string) ([]llm.Message, error) {
	records, err := s.Records(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	messages := make([]llm.Message, len(records))
	for i, r := range records {
		messages[i] = r.Message
	}
	return messages, nil
}

// Append 把一条消息接在会话末尾，同一个事务里更新摘要：第一条人发的消息拿来当标题。
func (s *Store) Append(ctx context.Context, sessionID string, message llm.Message) error {
	_, err := s.AppendReturningSeq(ctx, sessionID, message)
	return err
}

// AppendReturningSeq 追加消息并返回分配的 seq 序号，供流式增量落盘与编辑截断定位。
func (s *Store) AppendReturningSeq(ctx context.Context, sessionID string, message llm.Message) (int, error) {
	return s.AppendRecord(ctx, sessionID, Record{Message: message})
}

// AppendRecord 追加携带可选协作元数据（Origin/FromPlugin/AnsweredBy/Delivery/Peer）的完整消息记录并返回 seq。
func (s *Store) AppendRecord(ctx context.Context, sessionID string, rec Record) (int, error) {
	return s.AppendRecords(ctx, sessionID, []Record{rec})
}

type initialTitleHook struct {
	fn func(sessionID, title string)
}

// OnInitialTitle 注册首条用户消息推导出初始标题并落盘成功时的回调，返回幂等取消函数。已开始执行的回调可继续完成。
func (s *Store) OnInitialTitle(fn func(sessionID, title string)) func() {
	if s == nil || fn == nil {
		return func() {}
	}
	hook := &initialTitleHook{fn: fn}
	s.hookMu.Lock()
	s.onInitialTitle = append(s.onInitialTitle, hook)
	s.hookMu.Unlock()
	return func() {
		s.hookMu.Lock()
		hook.fn = nil
		s.onInitialTitle = slices.DeleteFunc(s.onInitialTitle, func(item *initialTitleHook) bool { return item == hook })
		s.hookMu.Unlock()
	}
}

func (s *Store) fireInitialTitle(sessionID, title string) {
	s.hookMu.RLock()
	hooks := slices.Clone(s.onInitialTitle)
	s.hookMu.RUnlock()
	for _, hook := range hooks {
		s.hookMu.RLock()
		fn := hook.fn
		s.hookMu.RUnlock()
		if fn != nil {
			fn(sessionID, title)
		}
	}
}

// AppendRecords 在单个 SQLite 事务内原子追加多条消息记录并同步更新会话摘要、投影列、媒体引用与草稿清理，返回首条记录的 seq。
// 若 recs 为空则直接返回 (-1, nil)；任一条写入失败时整批回滚，绝不残留半成品配对记录。
func (s *Store) AppendRecords(ctx context.Context, sessionID string, recs []Record) (int, error) {
	if len(recs) == 0 {
		return -1, nil
	}
	firstSeq := 0
	var derivedTitle string
	err := s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		summary, count, err := readSummaryOn(ctx, rw, sessionID)
		if err != nil {
			return err
		}
		seqRows, err := rw.Query(ctx, "SELECT COALESCE(MAX(seq), -1) + 1 FROM records WHERE session_id = ?", sessionID)
		if err != nil {
			return locales.Wrap(locales.SessionErrReadSeq(sessionID, err.Error()), err)
		}
		if len(seqRows.Values) > 0 {
			firstSeq = sqlitedb.RowOf(seqRows.Values[0]).Int(0)
		}

		nowMs := time.Now().UnixMilli()
		stmts := make([]sqlitedb.Statement, 0, len(recs)+2)
		hasAssistant := false
		var skipToolUseIDs map[string]bool
		for i, rec := range recs {
			msg := rec.Message
			if !summary.TitleEdited && summary.Title == "" && msg.Role == llm.RoleUser && !msg.Synthetic && !msg.IsToolResultOnly() {
				if title := deriveInitialTitle(msg); title != "" {
					summary.Title = title
					derivedTitle = title
				}
			}
			if msg.Role == llm.RoleAssistant {
				hasAssistant = true
			}
			messageBody, err := marshalRecordBody(rec)
			if err != nil {
				return err
			}
			seq := firstSeq + i
			skipToolUseIDs = resolveRecordFTSSkipIDsOn(ctx, rw, sessionID, seq, msg, skipToolUseIDs)
			stmts = append(stmts, sqlitedb.Statement{
				SQL:  "INSERT INTO records (session_id, seq, body) VALUES (?, ?, ?)",
				Args: []any{sessionID, seq, string(messageBody)},
			})
			stmts = appendRecordFTSInsert(stmts, sessionID, seq, msg, skipToolUseIDs)
			stmts = appendMediaRefInserts(stmts, sessionID, msg, nowMs)
		}
		summary.UpdatedAt = nowMs
		summary.MessageCount = count + len(recs)
		update, err := updateSummaryStatement(sessionID, summary)
		if err != nil {
			return err
		}
		stmts = append(stmts, update)
		if hasAssistant {
			stmts = append(stmts, sqlitedb.Statement{SQL: "DELETE FROM drafts WHERE session_id = ?", Args: []any{sessionID}})
		}
		if _, err = rw.Transaction(ctx, stmts); err != nil {
			return locales.Wrap(locales.SessionErrAppendMessage(sessionID, err.Error()), err)
		}
		if hasAssistant && s.drafts != nil {
			s.drafts.dropMem(sessionID)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	// 因为回调可能重入查询 Store 或触发上层派发，所以必须在 ExecWrite 写锁释放且事务提交后再广播初始标题。
	if derivedTitle != "" {
		s.fireInitialTitle(sessionID, derivedTitle)
	}
	return firstSeq, nil
}

// UpdateRecord 原地更新指定 seq 的消息体（用于流式回复增量落盘与收尾写入），保留已有协作扩展元数据。
func (s *Store) UpdateRecord(ctx context.Context, sessionID string, seq int, message llm.Message) error {
	return s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		rows, err := rw.Query(ctx, "SELECT body FROM records WHERE session_id = ? AND seq = ?", sessionID, seq)
		if err != nil {
			return locales.Wrap(locales.SessionErrReadMessages(sessionID, err.Error()), err)
		}
		rec := Record{Seq: seq, Message: message}
		if len(rows.Values) > 0 {
			if raw := sqlitedb.RowOf(rows.Values[0]).String(0); strings.TrimSpace(raw) != "" {
				var prev storedRecordBody
				// 拒绝在旧记录 JSON 损坏时静默覆盖，防止无声抹除既有协作与交互元数据。
				if err := json.Unmarshal([]byte(raw), &prev); err != nil {
					return locales.Wrap(locales.SessionErrUpdateMessage(sessionID, seq, err.Error()), err)
				}
				rec.ClientID = prev.ClientID
				rec.Origin = prev.Origin
				rec.FromPlugin = prev.FromPlugin
				rec.AnsweredBy = prev.AnsweredBy
				rec.Delivery = prev.Delivery
				rec.Peer = prev.Peer
				rec.TurnContext = prev.TurnContext
				rec.InteractionCard = prev.InteractionCard
				rec.OutcomeReply = prev.OutcomeReply
			}
		}
		return updateRecordEntryOn(ctx, rw, sessionID, rec)
	})
}

// SetRecordTurnContext 原位绑定或清空指定消息记录的宿主轮次上下文快照，不改动用户消息正文与协作元数据。
func (s *Store) SetRecordTurnContext(ctx context.Context, sessionID string, seq int, tc *RecordTurnContext) error {
	if s == nil || s.eng == nil || strings.TrimSpace(sessionID) == "" || seq < 0 {
		return nil
	}
	return s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		rows, err := rw.Query(ctx, "SELECT body FROM records WHERE session_id = ? AND seq = ?", sessionID, seq)
		if err != nil {
			return locales.Wrap(locales.SessionErrReadMessages(sessionID, err.Error()), err)
		}
		if len(rows.Values) == 0 {
			return nil
		}
		raw := sqlitedb.RowOf(rows.Values[0]).String(0)
		var prev storedRecordBody
		if err := json.Unmarshal([]byte(raw), &prev); err != nil {
			return err
		}
		if tc.IsEmpty() {
			prev.TurnContext = nil
		} else {
			cp := *tc
			prev.TurnContext = &cp
		}
		body, err := json.Marshal(prev)
		if err != nil {
			return err
		}
		if _, err := rw.Execute(ctx, "UPDATE records SET body = ? WHERE session_id = ? AND seq = ?", string(body), sessionID, seq); err != nil {
			return locales.Wrap(locales.SessionErrUpdateMessage(sessionID, seq, err.Error()), err)
		}
		return nil
	})
}

func updateRecordEntryOn(ctx context.Context, rw *sqlitedb.DB, sessionID string, rec Record) error {
	summary, count, err := readSummaryOn(ctx, rw, sessionID)
	if err != nil {
		return err
	}
	summary.UpdatedAt = time.Now().UnixMilli()
	summary.MessageCount = count
	update, err := updateSummaryStatement(sessionID, summary)
	if err != nil {
		return err
	}
	messageBody, err := marshalRecordBody(rec)
	if err != nil {
		return err
	}
	stmts := []sqlitedb.Statement{
		{SQL: "UPDATE records SET body = ? WHERE session_id = ? AND seq = ?", Args: []any{string(messageBody), sessionID, rec.Seq}},
		update,
	}
	skipToolUseIDs := resolveRecordFTSSkipIDsOn(ctx, rw, sessionID, rec.Seq, rec.Message, nil)
	stmts = appendRecordFTSUpdate(stmts, sessionID, rec.Seq, rec.Message, skipToolUseIDs)
	stmts = appendMediaRefInserts(stmts, sessionID, rec.Message, summary.UpdatedAt)
	_, err = rw.Transaction(ctx, stmts)
	if err != nil {
		return locales.Wrap(locales.SessionErrUpdateMessage(sessionID, rec.Seq, err.Error()), err)
	}
	return nil
}

// TruncateFrom 删除会话里 seq >= fromSeq 的全部消息（用于撤回与编辑重发），与摘要计数在同一事务内提交。
// 事务成功后在锁外触发 OnTruncated，传递被截断轮次中所有 tool_use 的 CallID 列表供上层精准清理后台任务与唤醒。
func (s *Store) TruncateFrom(ctx context.Context, sessionID string, fromSeq int) (Summary, error) {
	var (
		updated        Summary
		removedCallIDs []string
	)
	err := s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		summary, _, err := readSummaryOn(ctx, rw, sessionID)
		if err != nil {
			return err
		}
		removedCallIDs, err = collectRemovedToolCallIDsOn(ctx, rw, sessionID, fromSeq)
		if err != nil {
			return locales.Wrap(locales.SessionErrTruncate(sessionID, err.Error()), err)
		}
		remainRows, err := rw.Query(ctx, "SELECT seq, body FROM records WHERE session_id = ? AND seq < ? ORDER BY seq", sessionID, fromSeq)
		if err != nil {
			return locales.Wrap(locales.SessionErrTruncate(sessionID, err.Error()), err)
		}
		kept := decodeRecordRows(remainRows.Values)
		summary.UpdatedAt = time.Now().UnixMilli()
		summary.MessageCount = len(kept)
		summary.Stop = nil
		update, err := updateSummaryStatement(sessionID, summary)
		if err != nil {
			return err
		}
		ctxArg, err := keptContextArgOn(ctx, rw, sessionID, kept)
		if err != nil {
			return locales.Wrap(locales.SessionErrTruncate(sessionID, err.Error()), err)
		}
		traceDeleteStmt := sqlitedb.Statement{
			SQL:  "DELETE FROM trace_events WHERE session_id = ? AND record_seq >= ?",
			Args: []any{sessionID, fromSeq},
		}
		if fromSeq <= 0 {
			traceDeleteStmt = sqlitedb.Statement{
				SQL:  "DELETE FROM trace_events WHERE session_id = ?",
				Args: []any{sessionID},
			}
		}
		nativeUIDeleteStmts, err := deleteNativeUIStatesFromSeqStmts(ctx, rw, sessionID, fromSeq)
		if err != nil {
			return locales.Wrap(locales.SessionErrTruncate(sessionID, err.Error()), err)
		}
		statements := []sqlitedb.Statement{
			deleteRecordFTSFromStmt(sessionID, fromSeq),
			{SQL: "DELETE FROM records WHERE session_id = ? AND seq >= ?", Args: []any{sessionID, fromSeq}},
			traceDeleteStmt,
			{SQL: "DELETE FROM drafts WHERE session_id = ?", Args: []any{sessionID}},
			update,
			{SQL: "UPDATE sessions SET context = ? WHERE id = ?", Args: []any{ctxArg, sessionID}},
		}
		statements = append(statements, nativeUIDeleteStmts...)
		statements = appendMediaRefRebuild(statements, sessionID, kept)
		if _, err := rw.Transaction(ctx, statements); err != nil {
			return locales.Wrap(locales.SessionErrUpdateTruncated(sessionID, err.Error()), err)
		}
		if s.drafts != nil {
			s.drafts.dropMem(sessionID)
		}
		updated = summary
		return nil
	})
	if err != nil {
		return Summary{}, err
	}
	s.fireTruncated(sessionID, removedCallIDs)
	return updated, nil
}

func keptContextArgOn(ctx context.Context, rw *sqlitedb.DB, sessionID string, kept []Record) (any, error) {
	rawCtx, err := readContextRawOn(ctx, rw, sessionID)
	if err != nil || strings.TrimSpace(rawCtx) == "" {
		return nil, err
	}
	rec, err := parseContextRecordStrict(rawCtx)
	if err != nil {
		return nil, locales.Wrap(locales.SessionErrUpdate(sessionID, err.Error()), err)
	}
	return contextArg(KeptContextRecordForRecords(rec, kept, false))
}

func forkContextArgOn(ctx context.Context, rw *sqlitedb.DB, sessionID string, copiedRecs []Record, permissionChoice string) (any, error) {
	rawCtx, err := readContextRawOn(ctx, rw, sessionID)
	if err != nil {
		return nil, err
	}
	rec, err := parseContextRecordStrict(rawCtx)
	if err != nil {
		return nil, locales.Wrap(locales.SessionErrFork(sessionID, err.Error()), err)
	}
	keptRec := KeptContextRecordForRecords(rec, copiedRecs, true)
	// 分叉后的新会话拥有独立 scratch/spill 命名空间，不可沿用指向原会话 artifact:// 的剪枝视图。
	keptRec.Views = nil
	keptRec.ViewsAt = 0
	keptRec.PermissionMode = permissionChoice
	return contextArg(keptRec)
}

// Fork 复制会话截至 throughSeq（含）的全部消息到一个新会话，新会话没有自己的权限选择、跟随来源会话。
func (s *Store) Fork(ctx context.Context, sessionID string, throughSeq int) (Summary, error) {
	return s.ForkWithPermission(ctx, sessionID, throughSeq, "")
}

// ForkWithPermission 在 Fork 的基础上，把 permissionChoice 和新会话在同一个事务里写成它自己的权限选择；空串等同 Fork。
func (s *Store) ForkWithPermission(ctx context.Context, sessionID string, throughSeq int, permissionChoice string) (Summary, error) {
	permissionChoice = normalizePermissionChoice(permissionChoice)
	var forked Summary
	err := s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		srcSummary, _, err := readSummaryOn(ctx, rw, sessionID)
		if err != nil {
			return err
		}
		records, err := recordsOn(ctx, rw, sessionID)
		if err != nil {
			return err
		}
		copied := make([]llm.Message, 0, len(records))
		copiedRecs := make([]Record, 0, len(records))
		for _, r := range records {
			if r.Seq <= throughSeq {
				copied = append(copied, r.Message)
				copiedRecs = append(copiedRecs, r)
			}
		}

		now := time.Now().UnixMilli()
		title := strings.TrimSpace(srcSummary.Title)
		if title == "" {
			title = locales.TrayNewSessionFallback()
		}
		suffix := locales.SessionForkSuffix()
		if !strings.HasSuffix(title, suffix) {
			title += suffix
		}
		forkSummary := Summary{
			ID:             newID(),
			Title:          title,
			TitleEdited:    srcSummary.TitleEdited,
			ProjectID:      srcSummary.ProjectID,
			CWD:            srcSummary.CWD,
			Model:          srcSummary.Model,
			ThinkingEffort: srcSummary.ThinkingEffort,
			ServiceTier:    srcSummary.ServiceTier,
			HarnessID:      srcSummary.HarnessID,
			ForkedFrom:     sessionID,
			MessageCount:   len(copied),
			CreatedAt:      now,
			UpdatedAt:      now,

			PermissionChoice: summaryPermissionChoice(permissionChoice),
		}
		forkCtxArg, err := forkContextArgOn(ctx, rw, sessionID, copiedRecs, permissionChoice)
		if err != nil {
			return err
		}
		insert, err := insertSummaryStatement(forkSummary, forkCtxArg)
		if err != nil {
			return err
		}
		stmts := make([]sqlitedb.Statement, 0, len(copied)+1)
		stmts = append(stmts, insert)
		seqMap := make(map[int]int, len(copiedRecs))
		var skipToolUseIDs map[string]bool
		for i, rec := range copiedRecs {
			seqMap[rec.Seq] = i
			msgBody, err := marshalRecordBody(rec)
			if err != nil {
				return err
			}
			skipToolUseIDs = collectRecallToolUseIDs(rec.Message, skipToolUseIDs)
			stmts = append(stmts, sqlitedb.Statement{
				SQL:  "INSERT INTO records (session_id, seq, body) VALUES (?, ?, ?)",
				Args: []any{forkSummary.ID, i, string(msgBody)},
			})
			stmts = appendRecordFTSInsert(stmts, forkSummary.ID, i, rec.Message, skipToolUseIDs)
			stmts = appendMediaRefInserts(stmts, forkSummary.ID, rec.Message, now)
		}
		if traceStmts, tErr := buildForkTraceEventStatementsOn(ctx, rw, sessionID, forkSummary.ID, throughSeq, seqMap); tErr == nil {
			stmts = append(stmts, traceStmts...)
		}
		if _, err := rw.Transaction(ctx, stmts); err != nil {
			return locales.Wrap(locales.SessionErrFork(sessionID, err.Error()), err)
		}
		forked = forkSummary
		return nil
	})
	if err != nil {
		return Summary{}, err
	}
	return forked, nil
}
