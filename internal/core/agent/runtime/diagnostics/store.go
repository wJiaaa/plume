// store.go 实现基于 L0 sqlitedb 双句柄 WAL 引擎（0o600 + 独立只读句柄）的脱敏诊断库 diagnostics.db：
// 负责建表初始化、两级 LRU 内容哈希去重异步落盘、按会话版本号隔离与按需回读完整请求体。
package diagnostics

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"plume/internal/infra/storage/sqlitedb"
)

const (
	diagnosticsSchemaVersion = 1
	partHashChars            = 22
	maxObsFieldBytes         = 64 * 1024
)

var diagnosticsSchemaSpec = sqlitedb.SchemaSpec{
	CurrentVersion: diagnosticsSchemaVersion,
	BaselineDDL: []string{
		`CREATE TABLE IF NOT EXISTS observations (
			seq INTEGER PRIMARY KEY,
			session TEXT NOT NULL,
			at INTEGER NOT NULL,
			payload TEXT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS by_session ON observations(session, seq)`,
		`CREATE TABLE IF NOT EXISTS parts (
			session TEXT NOT NULL,
			hash TEXT NOT NULL,
			body TEXT NOT NULL,
			PRIMARY KEY (session, hash)
		) WITHOUT ROWID`,
	},
}

// Store 封装 diagnostics.db 的线程安全读写、两级 parts LRU 缓存、异步批量落盘队列与独立只读 WAL 查询句柄。
type Store struct {
	eng      *sqlitedb.Engine
	path     string
	bootID   string
	verCount atomic.Uint64
	sessVer  sync.Map // sessionID -> *atomic.Uint64

	parts         *partCache
	writeMu       sync.RWMutex
	closed        bool
	writeCh       chan writeItem
	flushCh       chan chan struct{}
	stopCh        chan struct{}
	workerDone    chan struct{}
	pendingBytes  atomic.Int64
	droppedWrites atomic.Uint64
}

// Open 打开或初始化指定路径的 diagnostics.db（权限 0o600，WAL 模式 + 独立只读句柄），并启动后台批量落盘协程。
func Open(dbPath string) (*Store, error) {
	eng, err := sqlitedb.Open(context.Background(), sqlitedb.Config{
		Path:   dbPath,
		Schema: diagnosticsSchemaSpec,
	})
	if err != nil {
		return nil, fmt.Errorf("open diagnostics.db: %w", err)
	}
	var raw [8]byte
	_, _ = rand.Read(raw[:])
	st := &Store{
		eng:        eng,
		path:       eng.Path(),
		bootID:     hex.EncodeToString(raw[:]),
		parts:      newPartCache(),
		writeCh:    make(chan writeItem, maxPendingWrites),
		flushCh:    make(chan chan struct{}, 8),
		stopCh:     make(chan struct{}),
		workerDone: make(chan struct{}),
	}
	go st.writeWorker()
	return st, nil
}

// Close 排空异步落盘队列、回收后台协程并安全关闭底层 SQLite 读写句柄。
func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	s.writeMu.Lock()
	if s.closed {
		done := s.workerDone
		s.writeMu.Unlock()
		if done != nil {
			<-done
		}
		return nil
	}
	s.closed = true
	stopCh, done := s.stopCh, s.workerDone
	s.writeMu.Unlock()

	if stopCh != nil {
		close(stopCh)
	}
	if done != nil {
		<-done
	}
	if s.eng == nil {
		return nil
	}
	return s.eng.Close()
}

// Version 返回用于面板轻量轮询短路的版本戳（<bootID>:<count>）。
func (s *Store) Version() string {
	if s == nil {
		return ""
	}
	return fmt.Sprintf("%s:%d", s.bootID, s.verCount.Load())
}

// RecordObservation 脱敏并异步入队持久化一条普通诊断事件（实现 Observer）。
func (s *Store) RecordObservation(obs Observation) {
	if s == nil || strings.TrimSpace(obs.SessionID) == "" {
		return
	}
	obs = sanitizeObservation(obs)
	if obs.At <= 0 {
		obs.At = time.Now().UnixMilli()
	}
	raw, err := json.Marshal(obs)
	if err != nil {
		return
	}
	payload := string(raw)
	s.enqueueWrite(writeItem{
		sessionID: obs.SessionID,
		stmts: []sqlitedb.Statement{{
			SQL:  `INSERT INTO observations(session, at, payload) VALUES (?, ?, ?)`,
			Args: []any{obs.SessionID, obs.At, payload},
		}},
		approxByte: int64(len(payload) + len(obs.SessionID) + 64),
	})
}

// RecordRequest 将单次模型请求的 systemPrompt/tools/messages 经两级 LRU 去重缓存与硬体积上限净化后入队落盘，
// 命中缓存的历史消息 100% 跳过深拷贝、全量正则扫描与重复 SQLite 写入（实现 Observer）。
func (s *Store) RecordRequest(obs Observation, systemPrompt any, tools any, messages []any) {
	if s == nil || strings.TrimSpace(obs.SessionID) == "" {
		return
	}
	obs.Source = SourceRequest
	obs = sanitizeObservation(obs)
	if obs.At <= 0 {
		obs.At = time.Now().UnixMilli()
	}

	ref := &StoredRequestRef{
		RequestID:    obs.RequestID,
		MessageCount: len(messages),
	}
	var (
		stmts      []sqlitedb.Statement
		marks      []pendingPartMark
		approxByte int64
		batchSeen  map[[32]byte]string
	)
	addPart := func(v any) string {
		if v == nil {
			return ""
		}
		h, rawKey, body, needInsert, ok := s.parts.preparePart(obs.SessionID, v)
		if !ok {
			return ""
		}
		if needInsert {
			if batchSeen == nil {
				batchSeen = make(map[[32]byte]string, 4)
			}
			if _, dup := batchSeen[rawKey]; !dup {
				batchSeen[rawKey] = h
				stmts = append(stmts, sqlitedb.Statement{
					SQL:  `INSERT OR IGNORE INTO parts(session, hash, body) VALUES (?, ?, ?)`,
					Args: []any{obs.SessionID, h, body},
				})
				marks = append(marks, pendingPartMark{
					sessionID: obs.SessionID,
					rawKey:    rawKey,
					cleanHash: h,
				})
				approxByte += int64(len(body) + len(obs.SessionID) + len(h) + 64)
			}
		}
		return h
	}
	ref.SystemPromptHash = addPart(systemPrompt)
	ref.ToolsHash = addPart(tools)
	if len(messages) > 0 {
		ref.MessageHashes = make([]string, 0, len(messages))
		for _, m := range messages {
			if h := addPart(m); h != "" {
				ref.MessageHashes = append(ref.MessageHashes, h)
			}
		}
	}
	obs.RequestRef = ref
	rawObs, err := json.Marshal(obs)
	if err != nil {
		return
	}
	obsPayload := string(rawObs)
	stmts = append(stmts, sqlitedb.Statement{
		SQL:  `INSERT INTO observations(session, at, payload) VALUES (?, ?, ?)`,
		Args: []any{obs.SessionID, obs.At, obsPayload},
	})
	approxByte += int64(len(obsPayload) + len(obs.SessionID) + 64)

	s.enqueueWrite(writeItem{
		sessionID:  obs.SessionID,
		stmts:      stmts,
		partMarks:  marks,
		approxByte: approxByte,
	})
}

// RecordHookTrace 记录一条零内容泄漏的钩子执行轨迹（实现 Observer；无挂层时跳过）。
func (s *Store) RecordHookTrace(sessionID, callID, requestID string, trace HookTraceEntry) {
	if s == nil || strings.TrimSpace(sessionID) == "" || len(trace.Layers) == 0 {
		return
	}
	if trace.Hook == "step.end" || trace.Hook == "context.compact" {
		return
	}
	tCopy := trace
	tCopy.Layers = append([]HookPass(nil), trace.Layers...)
	s.RecordObservation(Observation{
		SessionID: sessionID,
		Source:    SourceHook,
		Status:    StatusDone,
		Summary:   fmt.Sprintf("hook %s (%d layer(s))", trace.Hook, len(trace.Layers)),
		CallID:    callID,
		RequestID: requestID,
		HookTrace: &tCopy,
	})
}

// List 读取指定会话的全部轻量诊断事件（按 seq 升序，排空异步队列后经 WAL 只读句柄查询并在锁外解码 JSON）。
func (s *Store) List(sessionID string) ([]Observation, error) {
	if s == nil || s.eng == nil || strings.TrimSpace(sessionID) == "" {
		return nil, nil
	}
	s.Flush()
	rows, err := s.eng.QueryRowsRO(
		context.Background(),
		`SELECT seq, at, payload FROM observations WHERE session = ? ORDER BY seq ASC`,
		sessionID,
	)
	if err != nil {
		if errors.Is(err, sqlitedb.ErrClosed) {
			return nil, nil
		}
		return nil, err
	}
	out := make([]Observation, 0, len(rows.Values))
	for _, r := range rows.Values {
		row := sqlitedb.RowOf(r)
		if row.Len() < 3 {
			continue
		}
		var obs Observation
		if err := json.Unmarshal([]byte(row.String(2)), &obs); err != nil {
			continue
		}
		obs.Seq = row.Int64(0)
		obs.At = row.Int64(1)
		out = append(out, obs)
	}
	return out, nil
}

// ReadRequest 在用户点开单条 request 详情时按需从 parts 表拼回完整请求体。
func (s *Store) ReadRequest(sessionID, requestID string) (*RequestPayload, error) {
	if s == nil || s.eng == nil || strings.TrimSpace(sessionID) == "" || strings.TrimSpace(requestID) == "" {
		return nil, nil
	}
	obsList, err := s.List(sessionID)
	if err != nil {
		return nil, err
	}
	var target *Observation
	for i := len(obsList) - 1; i >= 0; i-- {
		if obsList[i].RequestRef != nil && obsList[i].RequestRef.RequestID == requestID {
			target = &obsList[i]
			break
		}
	}
	if target == nil || target.RequestRef == nil {
		return nil, nil
	}

	ref := target.RequestRef
	req := &RequestPayload{
		RequestID: requestID,
		Provider:  target.Provider,
		Model:     target.Model,
	}
	ctx := context.Background()
	err = s.eng.QueryRO(ctx, func(ro *sqlitedb.DB) error {
		loadPart := func(hash string) json.RawMessage {
			if hash == "" {
				return nil
			}
			rows, qerr := ro.Query(ctx, `SELECT body FROM parts WHERE session = ? AND hash = ?`, sessionID, hash)
			if qerr != nil || len(rows.Values) == 0 {
				return nil
			}
			return json.RawMessage(sqlitedb.RowOf(rows.Values[0]).String(0))
		}
		req.SystemPrompt = loadPart(ref.SystemPromptHash)
		req.Tools = loadPart(ref.ToolsHash)
		for _, h := range ref.MessageHashes {
			if body := loadPart(h); len(body) > 0 {
				req.Messages = append(req.Messages, body)
			}
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, sqlitedb.ErrClosed) {
			return nil, nil
		}
		return nil, err
	}
	return req, nil
}
