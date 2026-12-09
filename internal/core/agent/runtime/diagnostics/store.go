// store.go 实现基于纯 Go mygo/plugins/sqlite（0o600 + WAL + 独立只读句柄）的脱敏诊断库 diagnostics.db：
// 负责建表初始化、两级 LRU 内容哈希去重异步落盘、按会话版本号隔离与按需回读完整请求体。
package diagnostics

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"
)

const (
	diagnosticsSchemaVersion = 1
	partHashChars            = 22
	maxObsFieldBytes         = 64 * 1024
)

// Store 封装 diagnostics.db 的线程安全读写、两级 parts LRU 缓存、异步批量落盘队列与独立只读 WAL 查询句柄。
type Store struct {
	lifeMu   sync.RWMutex
	mu       sync.Mutex
	db       *sqlite.DB
	rdb      *sqlite.DB
	dbClosed bool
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
	clean := filepath.Clean(dbPath)
	if err := os.MkdirAll(filepath.Dir(clean), 0o700); err != nil {
		return nil, fmt.Errorf("create diagnostics dir: %w", err)
	}
	ctx := context.Background()
	db, err := sqlite.Open(ctx, clean, sqlite.OpenOptions{})
	if err != nil {
		return nil, fmt.Errorf("open diagnostics.db: %w", err)
	}
	// 确保库文件为 0600 仅当前用户可读。
	_ = os.Chmod(clean, 0o600)

	if err := initSchema(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}
	rdb := db
	if clean != ":memory:" && !strings.HasPrefix(clean, "file::memory:") {
		if ro, roErr := sqlite.Open(ctx, clean, sqlite.OpenOptions{ReadOnly: true, BusyTimeout: 5 * time.Second}); roErr == nil {
			rdb = ro
		}
	}
	var raw [8]byte
	_, _ = rand.Read(raw[:])
	st := &Store{
		db:         db,
		rdb:        rdb,
		path:       clean,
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

func initSchema(ctx context.Context, db *sqlite.DB) error {
	stmts := []string{
		"PRAGMA journal_mode = WAL",
		"PRAGMA synchronous = NORMAL",
		"PRAGMA busy_timeout = 5000",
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
		fmt.Sprintf("PRAGMA user_version = %d", diagnosticsSchemaVersion),
	}
	for _, s := range stmts {
		if _, err := db.Query(ctx, s); err != nil {
			return fmt.Errorf("init diagnostics schema: %w", err)
		}
	}
	return nil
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

	s.lifeMu.Lock()
	defer s.lifeMu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dbClosed {
		return nil
	}
	s.dbClosed = true
	var firstErr error
	if s.rdb != nil && s.rdb != s.db {
		if err := s.rdb.Close(); err != nil {
			firstErr = err
		}
	}
	s.rdb = nil
	if s.db != nil {
		if err := s.db.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
		s.db = nil
	}
	return firstErr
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
		stmts: []sqlite.Statement{{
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
		stmts      []sqlite.Statement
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
				stmts = append(stmts, sqlite.Statement{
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
	stmts = append(stmts, sqlite.Statement{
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
	if s == nil || strings.TrimSpace(sessionID) == "" {
		return nil, nil
	}
	s.Flush()
	s.lifeMu.RLock()
	if s.dbClosed || s.rdb == nil {
		s.lifeMu.RUnlock()
		return nil, nil
	}
	rows, err := s.rdb.Query(
		context.Background(),
		`SELECT seq, at, payload FROM observations WHERE session = ? ORDER BY seq ASC`,
		sessionID,
	)
	s.lifeMu.RUnlock()
	if err != nil {
		return nil, err
	}
	out := make([]Observation, 0, len(rows.Values))
	for _, r := range rows.Values {
		if len(r) < 3 {
			continue
		}
		seq := asInt64(r[0])
		at := asInt64(r[1])
		payload := asString(r[2])
		var obs Observation
		if err := json.Unmarshal([]byte(payload), &obs); err != nil {
			continue
		}
		obs.Seq = seq
		obs.At = at
		out = append(out, obs)
	}
	return out, nil
}

// ReadRequest 在用户点开单条 request 详情时按需从 parts 表拼回完整请求体。
func (s *Store) ReadRequest(sessionID, requestID string) (*RequestPayload, error) {
	if s == nil || strings.TrimSpace(sessionID) == "" || strings.TrimSpace(requestID) == "" {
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

	s.lifeMu.RLock()
	defer s.lifeMu.RUnlock()
	if s.dbClosed || s.rdb == nil {
		return nil, nil
	}
	ctx := context.Background()
	loadPart := func(hash string) json.RawMessage {
		if hash == "" {
			return nil
		}
		rows, err := s.rdb.Query(ctx, `SELECT body FROM parts WHERE session = ? AND hash = ?`, sessionID, hash)
		if err != nil || len(rows.Values) == 0 || len(rows.Values[0]) == 0 {
			return nil
		}
		return json.RawMessage(asString(rows.Values[0][0]))
	}
	ref := target.RequestRef
	req := &RequestPayload{
		RequestID:    requestID,
		Provider:     target.Provider,
		Model:        target.Model,
		SystemPrompt: loadPart(ref.SystemPromptHash),
		Tools:        loadPart(ref.ToolsHash),
	}
	for _, h := range ref.MessageHashes {
		if body := loadPart(h); len(body) > 0 {
			req.Messages = append(req.Messages, body)
		}
	}
	return req, nil
}
