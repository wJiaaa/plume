// export_sqlite.go 实现单会话/会话树脱敏/整库原子 SQLite 导出及可读 Markdown 文档导出。
package session

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/infra/redact"
	"plume/internal/infra/storage/atomicfile"
	"plume/internal/infra/storage/sqlitedb"
)

// TreeExportOptions 控制会话树导出时的脱敏与家目录匿名化策略。
type TreeExportOptions struct {
	Redact  bool
	HomeDir string
}

// RelatedSessionRef 描述与当前根会话通过派生或分叉关联的独立顶层会话索引信息。
type RelatedSessionRef struct {
	ID        string `json:"id"`
	Relation  string `json:"relation"`
	Title     string `json:"title,omitempty"`
	Owner     string `json:"owner,omitempty"`
	UpdatedAt int64  `json:"updatedAt,omitempty"`
}

// ExportedSessionSnapshot 汇总单条已导出会话（主会话、子智能体或侧边聊天）的统计与合并调用轨迹。
type ExportedSessionSnapshot struct {
	Summary       Summary       `json:"summary"`
	Context       ContextRecord `json:"context"`
	RecordsCount  int           `json:"recordsCount"`
	TraceCount    int           `json:"traceCount"`
	QueueCount    int           `json:"queueCount"`
	HasDraft      bool          `json:"hasDraft"`
	SpendCount    int           `json:"spendCount"`
	SpendTotalUSD float64       `json:"spendTotalUsd"`
	Timeline      []TraceEvent  `json:"-"`
}

// TreeExportResult 返回一次原子会话树导出产出的根会话、全量成员快照、关联顶层引用及媒体元数据计数。
type TreeExportResult struct {
	RequestedSessionID string
	RootSessionID      string
	Sessions           []ExportedSessionSnapshot
	RelatedSessions    []RelatedSessionRef
	MediaAssetsCount   int
	MediaLineageCount  int
}

// ExportSessionSQLite 将目标会话及其全部 parent_id 真子会话树（侧聊、子智能体等）连同各自的上下文、
// 消息、遥测轨迹、排队、活跃草稿、媒体元数据、原生界面块状态与 spend 账本原子导出到独立 SQLite 文件；
// 无父子归属的同级及独立派生会话严格隔离不导出。
func (s *Store) ExportSessionSQLite(ctx context.Context, sessionID, dstPath string) error {
	if err := s.eng.ProtectSourcePath(dstPath); err != nil {
		return err
	}
	var (
		payloads []sessionExportPayload
		assets   []rawMediaAssetRow
		lineage  []MediaLineageEdge
	)
	err := s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		treeIDs, rerr := listTreeSessionIDsOn(ctx, rw, sessionID)
		if rerr != nil {
			return rerr
		}
		if len(treeIDs) == 0 {
			return ErrSessionNotFound
		}
		payloads, assets, lineage, rerr = s.readExportPayloadsLocked(ctx, rw, treeIDs)
		return rerr
	})
	if err != nil {
		if errors.Is(err, sqlitedb.ErrClosed) {
			return errors.New("session: store is closed")
		}
		return err
	}
	return writeSessionPayloadsSQLite(ctx, dstPath, payloads, assets, lineage)
}

// ExportSessionTreeSQLite 自动归一到根会话，将主会话及全部直接子会话（含子智能体、侧边聊天等）
// 与其上下文、消息、遥测轨迹、排队、草稿、媒体元数据及 spend 账本原子导出到独立 SQLite 文件。
// 当 opts.Redact 为 true 时，所有导出文本与 JSON 字段均在落盘前执行密钥脱敏与家目录路径匿名化，
// 并返回已同步脱敏的快照与合并轨迹供诊断包复用。
func (s *Store) ExportSessionTreeSQLite(
	ctx context.Context,
	sessionID, dstPath string,
	opts TreeExportOptions,
) (TreeExportResult, error) {
	if err := s.eng.ProtectSourcePath(dstPath); err != nil {
		return TreeExportResult{}, err
	}
	var (
		rootID   string
		payloads []sessionExportPayload
		assets   []rawMediaAssetRow
		lineage  []MediaLineageEdge
		related  []RelatedSessionRef
	)
	err := s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		var rerr error
		rootID, rerr = readRootSessionIDOn(ctx, rw, sessionID)
		if rerr != nil {
			return rerr
		}
		treeIDs, rerr := listTreeSessionIDsOn(ctx, rw, rootID)
		if rerr != nil {
			return rerr
		}
		if len(treeIDs) == 0 {
			return ErrSessionNotFound
		}
		payloads, assets, lineage, rerr = s.readExportPayloadsLocked(ctx, rw, treeIDs)
		if rerr != nil {
			return rerr
		}
		related, rerr = listRelatedSessionRefsOn(ctx, rw, rootID)
		return rerr
	})
	if err != nil {
		if errors.Is(err, sqlitedb.ErrClosed) {
			return TreeExportResult{}, errors.New("session: store is closed")
		}
		return TreeExportResult{}, err
	}

	// 脱敏、轨迹投影与目标库写盘均在写锁外执行，避免导出阻塞在线轮次写库。
	if opts.Redact {
		for i := range payloads {
			if err := redactSessionPayload(&payloads[i], opts.HomeDir); err != nil {
				return TreeExportResult{}, err
			}
		}
		for i := range assets {
			assets[i] = redactMediaAssetRow(assets[i], opts.HomeDir)
		}
		for i := range related {
			related[i].Title = redact.TextWithHome(related[i].Title, opts.HomeDir)
		}
	}

	if err := writeSessionPayloadsSQLite(ctx, dstPath, payloads, assets, lineage); err != nil {
		return TreeExportResult{}, err
	}

	result := TreeExportResult{
		RequestedSessionID: sessionID,
		RootSessionID:      rootID,
		Sessions:           make([]ExportedSessionSnapshot, 0, len(payloads)),
		RelatedSessions:    related,
		MediaAssetsCount:   len(assets),
		MediaLineageCount:  len(lineage),
	}
	for _, p := range payloads {
		var ctxRec ContextRecord
		if strings.TrimSpace(p.rawContext) != "" {
			_ = json.Unmarshal([]byte(p.rawContext), &ctxRec)
		}
		var spendUSD float64
		for _, sp := range p.spends {
			spendUSD += sp.Cost
		}
		rawTrace := decodeRawTraceRows(p.summary.ID, p.traceRows)
		timeline, _ := projectRecordsAndTrace(
			p.summary.ID,
			strings.TrimSpace(p.summary.HarnessID),
			p.summary.UpdatedAt,
			p.records,
			rawTrace,
		)
		result.Sessions = append(result.Sessions, ExportedSessionSnapshot{
			Summary:       p.summary,
			Context:       ctxRec,
			RecordsCount:  len(p.records),
			TraceCount:    len(p.traceRows),
			QueueCount:    len(p.queue),
			HasDraft:      p.draft != nil,
			SpendCount:    len(p.spends),
			SpendTotalUSD: spendUSD,
			Timeline:      timeline,
		})
	}
	return result, nil
}

// ExportAllSQLite 将整个会话库（含 sessions/records/queue/media_refs/drafts/draft_chunks/spend 及已删会话账本）
// 原子导出为独立的单文件 SQLite 快照。
func (s *Store) ExportAllSQLite(ctx context.Context, dstPath string) error {
	if err := s.eng.ProtectSourcePath(dstPath); err != nil {
		return err
	}
	err := s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		if err := s.flushAllDraftsLocked(ctx, rw); err != nil {
			return fmt.Errorf("session: flush drafts before full export: %w", err)
		}
		return sqlitedb.VacuumIntoBackup(ctx, rw, dstPath)
	})
	if errors.Is(err, sqlitedb.ErrClosed) {
		return errors.New("session: store is closed")
	}
	return err
}

func (s *Store) readExportPayloadsLocked(
	ctx context.Context,
	rw *sqlitedb.DB,
	sessionIDs []string,
) ([]sessionExportPayload, []rawMediaAssetRow, []MediaLineageEdge, error) {
	payloads := make([]sessionExportPayload, 0, len(sessionIDs))
	objIDSet := make(map[string]bool)
	for _, sid := range sessionIDs {
		if s.drafts != nil {
			if ferr := s.flushDraftLocked(ctx, rw, sid); ferr != nil {
				return nil, nil, nil, fmt.Errorf("session: flush draft before export: %w", ferr)
			}
		}
		var p sessionExportPayload
		var err error
		if p.summary, _, err = readSummaryOn(ctx, rw, sid); err != nil {
			return nil, nil, nil, err
		}
		if p.rawContext, err = readRawContextOn(ctx, rw, sid); err != nil {
			return nil, nil, nil, err
		}
		if p.records, err = recordsOn(ctx, rw, sid); err != nil {
			return nil, nil, nil, err
		}
		if p.queue, err = listQueueOn(ctx, rw, sid); err != nil {
			return nil, nil, nil, err
		}
		if p.draft, err = readRawDraftOn(ctx, rw, sid); err != nil {
			return nil, nil, nil, err
		}
		if p.uiStates, err = readRawNativeUIStatesOn(ctx, rw, sid); err != nil {
			return nil, nil, nil, err
		}
		if p.spends, err = listSpendOn(ctx, rw, sid); err != nil {
			return nil, nil, nil, err
		}
		if p.traceRows, err = readRawTraceEventRowsOn(ctx, rw, sid); err != nil {
			return nil, nil, nil, err
		}
		if p.mediaRefs, err = readRawMediaRefsOn(ctx, rw, sid); err != nil {
			return nil, nil, nil, err
		}
		for _, ref := range p.mediaRefs {
			objIDSet[ref.ObjectID] = true
		}
		for _, rec := range p.records {
			for _, item := range extractMediaRefs(rec.Message) {
				objIDSet[item.objectID] = true
			}
		}
		payloads = append(payloads, p)
	}
	objIDs := make([]string, 0, len(objIDSet))
	for oid := range objIDSet {
		objIDs = append(objIDs, oid)
	}
	assets, err := readRawMediaAssetsForExportOn(ctx, rw, sessionIDs, objIDs)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, a := range assets {
		objIDSet[a.objectID] = true
	}
	allAssetIDs := make([]string, 0, len(objIDSet))
	for oid := range objIDSet {
		allAssetIDs = append(allAssetIDs, oid)
	}
	lineage, err := readRawMediaLineageForExportOn(ctx, rw, allAssetIDs)
	if err != nil {
		return nil, nil, nil, err
	}
	return payloads, assets, lineage, nil
}

func writeSessionPayloadsSQLite(
	ctx context.Context,
	dstPath string,
	payloads []sessionExportPayload,
	assets []rawMediaAssetRow,
	lineage []MediaLineageEdge,
) error {
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o700); err != nil {
		return err
	}
	tmpPath := dstPath + ".export-" + newID()[:8] + ".tmp"
	cleanup := func() {
		for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
			_ = os.Remove(tmpPath + suffix)
		}
	}
	out, err := openStore(ctx, tmpPath, false)
	if err != nil {
		cleanup()
		return err
	}
	failOut := func(e error) error {
		_ = out.Close()
		cleanup()
		return e
	}

	var stmts []sqlitedb.Statement
	for _, p := range payloads {
		var ctxArg any
		if strings.TrimSpace(p.rawContext) != "" {
			ctxArg = p.rawContext
		}
		insert, ierr := insertSummaryStatement(p.summary, ctxArg)
		if ierr != nil {
			return failOut(ierr)
		}
		stmts = append(stmts, insert)
		for i, r := range p.records {
			var bodyStr string
			if i < len(p.recordJSONs) && p.recordJSONs[i] != "" {
				bodyStr = p.recordJSONs[i]
			} else {
				msgBody, merr := marshalRecordBody(r)
				if merr != nil {
					return failOut(merr)
				}
				bodyStr = string(msgBody)
			}
			stmts = append(stmts, sqlitedb.Statement{
				SQL:  "INSERT INTO records (session_id, seq, body) VALUES (?, ?, ?)",
				Args: []any{p.summary.ID, r.Seq, bodyStr},
			})
			stmts = appendRecordFTSInsert(stmts, p.summary.ID, r.Seq, r.Message)
			stmts = appendMediaRefInserts(stmts, p.summary.ID, r.Message, p.summary.UpdatedAt)
		}
		for _, ref := range p.mediaRefs {
			stmts = append(stmts, sqlitedb.Statement{
				SQL: `INSERT INTO media_refs (scope, object_id, mime, created_at) VALUES (?, ?, ?, ?)
					ON CONFLICT(scope, object_id) DO UPDATE SET
						mime = CASE WHEN excluded.mime != '' THEN excluded.mime ELSE media_refs.mime END`,
				Args: []any{p.summary.ID, ref.ObjectID, ref.MIME, ref.CreatedAt},
			})
		}
		for i, q := range p.queue {
			var qStr string
			if i < len(p.queueJSONs) && p.queueJSONs[i] != "" {
				qStr = p.queueJSONs[i]
			} else {
				qBody, qerr := json.Marshal(q)
				if qerr != nil {
					return failOut(qerr)
				}
				qStr = string(qBody)
			}
			stmts = append(stmts, sqlitedb.Statement{
				SQL:  "INSERT INTO queue (id, session_id, seq, body, created_at) VALUES (?, ?, ?, ?, ?)",
				Args: []any{q.ID, p.summary.ID, i, qStr, q.CreatedAt},
			})
		}
		if p.draft != nil {
			stmts = append(stmts, sqlitedb.Statement{
				SQL:  "INSERT INTO drafts (session_id, head, updated_at) VALUES (?, ?, ?)",
				Args: []any{p.summary.ID, p.draft.head, p.draft.updatedAt},
			})
			for _, c := range p.draft.chunks {
				stmts = append(stmts, sqlitedb.Statement{
					SQL:  "INSERT INTO draft_chunks (session_id, n, body) VALUES (?, ?, ?)",
					Args: []any{p.summary.ID, c.n, c.body},
				})
			}
		}
		for _, sp := range p.spends {
			stmts = append(stmts, sqlitedb.Statement{
				SQL:  insertSpendSQL,
				Args: spendArgs(sp),
			})
		}
		for _, st := range p.uiStates {
			stmts = append(stmts, sqlitedb.Statement{
				SQL:  "INSERT INTO native_ui_states (session_id, block_key, state_json, updated_at) VALUES (?, ?, ?, ?)",
				Args: []any{p.summary.ID, st.blockKey, st.stateJSON, st.updatedAt},
			})
		}
		for _, tr := range p.traceRows {
			stmts = append(stmts, sqlitedb.Statement{
				SQL: `INSERT INTO trace_events
					(session_id, seq, turn, record_seq, at, engine_id, source, status, call_id, request_id, body)
					VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				Args: []any{
					p.summary.ID, tr.seq, tr.turn, tr.recordSeq, tr.at,
					tr.engineID, tr.source, tr.status, tr.callID, tr.requestID, tr.body,
				},
			})
		}
	}
	for _, a := range assets {
		stmts = append(stmts, sqlitedb.Statement{
			SQL: `INSERT OR REPLACE INTO media_assets
				(object_id, scope, kind, source, mime, width, height, size,
				 session_id, call_id, title, prompt, model, aspect_ratio, batch_index, extra_json, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			Args: []any{
				a.objectID, a.scope, a.kind, a.source, a.mime, a.width, a.height, a.size,
				a.sessionID, a.callID, a.title, a.prompt, a.model, a.aspectRatio, a.batchIndex, a.extraJSON,
				a.createdAt, a.updatedAt,
			},
		})
	}
	for _, edge := range lineage {
		stmts = append(stmts, sqlitedb.Statement{
			SQL:  "INSERT OR IGNORE INTO media_lineage (parent_id, child_id, relation, created_at) VALUES (?, ?, ?, ?)",
			Args: []any{edge.ParentID, edge.ChildID, edge.Relation, edge.CreatedAt},
		})
	}

	if _, err := out.eng.Tx(ctx, stmts); err != nil {
		return failOut(locales.Wrap(locales.SessionErrWriteExportDB(err.Error()), err))
	}
	if err := out.eng.CloseAsSingleFile(ctx); err != nil {
		cleanup()
		return locales.Wrap(locales.SessionErrWriteExportDB(err.Error()), err)
	}
	if err := os.Chmod(tmpPath, 0o600); err != nil {
		cleanup()
		return err
	}
	if err := atomicfile.RenameWithRetry(tmpPath, dstPath); err != nil {
		cleanup()
		return err
	}
	return nil
}

// ExportMarkdown 经无锁只读 WAL 句柄读取单个会话并在锁外解码格式化为可读 Markdown 文档
// （不含思考块，保留正文、附件名称及后台送达/会话来信/子智能体回报）。
func (s *Store) ExportMarkdown(ctx context.Context, sessionID string) (string, error) {
	return s.ExportMarkdownWithTransform(ctx, sessionID, ExportRewrite{})
}

// ExportRewrite 改写导出内容：Reply 按记录序号转换助手正文，ToolContent 给出工具结果里要保留的正文，返回空时只写摘要。
type ExportRewrite struct {
	Reply       func(seq int, text string) string
	ToolContent func(details json.RawMessage) string
}

// ExportMarkdownWithTransform 与 ExportMarkdown 相同，并按 rw 改写助手正文与工具结果。
func (s *Store) ExportMarkdownWithTransform(ctx context.Context, sessionID string, rw ExportRewrite) (string, error) {
	var rawSummary string
	var recRows sqlitedb.Rows
	err := s.eng.QueryRO(ctx, func(ro *sqlitedb.DB) error {
		var rerr error
		rawSummary, _, rerr = readSummaryRawOn(ctx, ro, sessionID)
		if rerr != nil {
			return rerr
		}
		recRows, rerr = ro.Query(ctx, "SELECT seq, body FROM records WHERE session_id = ? ORDER BY seq", sessionID)
		if rerr != nil {
			return locales.Wrap(locales.SessionErrReadMessages(sessionID, rerr.Error()), rerr)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	summary, err := decodeSummary(sessionID, rawSummary)
	if err != nil {
		return "", err
	}
	records := decodeRecordRows(recRows.Values)
	title := cmp.Or(strings.TrimSpace(summary.Title), locales.SessionExportUntitled())
	var b strings.Builder
	b.WriteString("# " + title + "\n\n")
	if summary.CreatedAt > 0 {
		b.WriteString("- " + locales.SessionExportCreatedAt(time.UnixMilli(summary.CreatedAt).Format("2006-01-02 15:04:05")) + "\n")
	}
	if summary.UpdatedAt > 0 {
		b.WriteString("- " + locales.SessionExportUpdatedAt(time.UnixMilli(summary.UpdatedAt).Format("2006-01-02 15:04:05")) + "\n")
	}
	b.WriteString("- " + locales.SessionExportSessionID(summary.ID) + "\n\n---\n\n")

	// 收集全部 tool_result 的摘要（按 toolUseID 索引），导出助手消息中的工具调用摘要。
	toolSummaries, toolContent := map[string]string{}, map[string]string{}
	for _, rec := range records {
		for _, part := range rec.Message.Content {
			if part.Type != "tool_result" || part.ToolUseID == "" {
				continue
			}
			toolSummaries[part.ToolUseID] = strings.TrimSpace(part.Summary)
			if rw.ToolContent != nil && len(part.Details) > 0 {
				toolContent[part.ToolUseID] = rw.ToolContent(part.Details)
			}
		}
	}
	for _, rec := range records {
		msg := rec.Message
		if msg.IsToolResultOnly() {
			continue
		}
		if isExportableDeliveryRecord(rec) {
			writeExportDeliveryBlock(&b, rec)
			continue
		}
		if msg.Synthetic {
			continue
		}
		text := strings.TrimSpace(msg.Text())
		imgs := msg.Images()
		nonImgAtts := extractExportNonImageAttachments(msg, text)
		toolUses := msg.ToolUses()
		if text == "" && len(imgs) == 0 && len(nonImgAtts) == 0 && len(toolUses) == 0 {
			continue
		}
		if msg.Role == llm.RoleUser {
			b.WriteString("## " + locales.SessionExportRoleUser() + "\n\n")
		} else {
			header := "## " + locales.SessionExportRoleAssistant()
			if msg.Model != "" {
				header += "（" + msg.Model + "）"
			}
			b.WriteString(header + "\n\n")
		}
		for _, img := range imgs {
			b.WriteString("> " + locales.SessionExportAttachment(cmp.Or(img.Name, img.Path, locales.ChatImageAttachmentFallback())) + "\n\n")
		}
		for _, attName := range nonImgAtts {
			b.WriteString("> " + locales.SessionExportAttachment(attName) + "\n\n")
		}
		for _, tu := range toolUses {
			name := strings.TrimSpace(tu.Name)
			if name == "" {
				continue
			}
			if body := toolContent[tu.ID]; body != "" {
				b.WriteString(body + "\n\n")
			} else if sum := toolSummaries[tu.ID]; sum != "" {
				b.WriteString("> " + locales.SessionExportToolSummaryWithDetail(name, sum) + "\n\n")
			} else {
				b.WriteString("> " + locales.SessionExportToolSummary(name) + "\n\n")
			}
		}
		if text != "" {
			if msg.Role != llm.RoleUser && rw.Reply != nil {
				text = rw.Reply(rec.Seq, text)
			}
			b.WriteString(text + "\n\n")
		}
		if msg.StopReason == llm.StopAborted {
			b.WriteString("_" + locales.SessionExportStopped() + "_\n\n")
		} else if msg.ErrorMessage != "" {
			b.WriteString("_" + locales.SessionExportError(msg.ErrorMessage) + "_\n\n")
		}
	}
	return b.String(), nil
}

func extractExportNonImageAttachments(msg llm.Message, text string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(name string) {
		if n := strings.TrimSpace(name); n != "" && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	for _, part := range msg.Content {
		if part.Type != "image" && part.Type != "tool_use" && part.Type != "tool_result" && part.Name != "" {
			add(part.Name)
		}
	}
	for _, line := range strings.Split(text, "\n") {
		if name, ok := strings.CutPrefix(strings.TrimSpace(line), "// 附件："); ok {
			add(name)
		}
	}
	return out
}

func isExportableDeliveryRecord(rec Record) bool {
	if rec.Delivery != nil || rec.Peer != nil {
		return true
	}
	origin := strings.ToLower(strings.TrimSpace(rec.Origin))
	return origin == "background" || origin == "subagent"
}

func writeExportDeliveryBlock(b *strings.Builder, rec Record) {
	body := cmp.Or(strings.TrimSpace(rec.Message.Text()), strings.TrimSpace(rec.Message.DisplayText))
	if body == "" && rec.Delivery != nil {
		body = strings.TrimSpace(rec.Delivery.Summary)
	}
	if body == "" {
		return
	}
	b.WriteString("### " + formatDeliveryExportHeading(rec) + "\n\n")
	for _, line := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		if line == "" {
			b.WriteString(">\n")
			continue
		}
		b.WriteString("> " + line + "\n")
	}
	b.WriteByte('\n')
}

func formatDeliveryExportHeading(rec Record) string {
	if rec.Peer != nil {
		var senders []string
		seen := make(map[string]bool, len(rec.Peer.Letters))
		for _, l := range rec.Peer.Letters {
			from := cmp.Or(strings.TrimSpace(l.FromLabel), strings.TrimSpace(l.FromSessionID))
			if from != "" && !seen[from] {
				seen[from] = true
				senders = append(senders, from)
			}
		}
		if len(senders) > 0 {
			return "后台送达 · 来自 " + strings.Join(senders, "、")
		}
		return "后台送达 · 会话来信"
	}
	if rec.Delivery != nil {
		prefix := "后台送达"
		if strings.Contains(strings.ToLower(rec.Delivery.Kind), "subagent") || strings.EqualFold(strings.TrimSpace(rec.Origin), "subagent") {
			prefix = "子智能体回报"
		}
		if sum := strings.TrimSpace(rec.Delivery.Summary); sum != "" {
			prefix += " · " + sum
		} else if kind := strings.TrimSpace(rec.Delivery.Kind); kind != "" {
			prefix += "（" + kind + "）"
		}
		if st := strings.TrimSpace(rec.Delivery.Status); st != "" {
			prefix += " [" + st + "]"
		}
		return prefix
	}
	if strings.EqualFold(strings.TrimSpace(rec.Origin), "subagent") {
		return "子智能体回报"
	}
	return "后台送达"
}
