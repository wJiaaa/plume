// records.go 实现每会话 500 条内存环形运行记录、脱敏摘要与 diagnostics.HookTraceEntry 回调上报。
package hooks

import (
	"fmt"
	"sync"
	"sync/atomic"

	"plume/internal/core/agent/runtime/diagnostics"
	"plume/internal/infra/redact"
)

// TraceCallback 接收每次钩子管线执行生成的零敏感内容 HookTraceEntry（与 diagnostics.Observer.RecordHookTrace 签名一致）。
type TraceCallback func(sessionID, callID, requestID string, trace diagnostics.HookTraceEntry)

// RecordBuffer 维护按会话与全局各最多 MaxRunRecordsPerSession（500）条的线程安全环形记录。
type RecordBuffer struct {
	limit int
	seq   atomic.Uint64

	mu        sync.RWMutex
	bySession map[string][]RunRecord
	all       []RunRecord
}

// NewRecordBuffer 创建内存运行记录缓冲区（limit<=0 时采用默认 500）。
func NewRecordBuffer(limit int) *RecordBuffer {
	if limit <= 0 {
		limit = MaxRunRecordsPerSession
	}
	return &RecordBuffer{
		limit:     limit,
		bySession: map[string][]RunRecord{},
	}
}

// Append 脱敏并追加一条钩子运行记录；超出上限时裁剪最旧记录。
func (b *RecordBuffer) Append(rec RunRecord) RunRecord {
	if rec.ID == "" {
		rec.ID = fmt.Sprintf("hk-%d", b.seq.Add(1))
	}
	rec.Command = redact.Text(rec.Command)
	rec.Summary = redact.Text(rec.Summary)
	rec.Error = redact.Text(rec.Error)

	b.mu.Lock()
	defer b.mu.Unlock()

	b.all = appendRing(b.all, rec, b.limit)
	if rec.SessionID != "" {
		b.bySession[rec.SessionID] = appendRing(b.bySession[rec.SessionID], rec, b.limit)
	}
	return rec
}

// RecentBySession 返回指定会话按时间升序排列的最近运行记录拷贝（最多 500 条）。
func (b *RecordBuffer) RecentBySession(sessionID string) []RunRecord {
	b.mu.RLock()
	defer b.mu.RUnlock()
	src := b.bySession[sessionID]
	if len(src) == 0 {
		return nil
	}
	out := make([]RunRecord, len(src))
	copy(out, src)
	return out
}

// RecentAll 返回全局按时间升序排列的最近运行记录拷贝（最多 500 条）。
func (b *RecordBuffer) RecentAll() []RunRecord {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if len(b.all) == 0 {
		return nil
	}
	out := make([]RunRecord, len(b.all))
	copy(out, b.all)
	return out
}

// HasIssuesInTurn 检查指定会话某轮是否存在被拦下、未信任阻止、失败或超时的钩子记录（供界面展示「钩子」按钮）。
func (b *RecordBuffer) HasIssuesInTurn(sessionID, turnID string) bool {
	b.mu.RLock()
	defer b.mu.RUnlock()
	for _, rec := range b.bySession[sessionID] {
		if turnID != "" && rec.TurnID != turnID {
			continue
		}
		switch rec.Status {
		case RunStatusBlocked, RunStatusUntrusted, RunStatusFailed, RunStatusTimeout:
			return true
		}
	}
	return false
}

// ClearSession 清理指定会话在内存中的全部运行记录。
func (b *RecordBuffer) ClearSession(sessionID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.bySession, sessionID)
}

func appendRing(dst []RunRecord, item RunRecord, limit int) []RunRecord {
	if limit <= 0 {
		limit = MaxRunRecordsPerSession
	}
	dst = append(dst, item)
	if len(dst) > limit {
		drop := len(dst) - limit
		// 复制到新切片前端，避免底层数组无限增长或旧元素引用残留。
		trimmed := make([]RunRecord, limit)
		copy(trimmed, dst[drop:])
		return trimmed
	}
	return dst
}

// BuildDiagnosticTrace 将一次事件管线的全部执行层映射为 diagnostics.HookTraceEntry（零敏感内容泄漏）。
func BuildDiagnosticTrace(ev Event, layers []diagnostics.HookPass, stopped bool) diagnostics.HookTraceEntry {
	inner := "ran"
	if stopped {
		inner = "stopped"
	}
	return diagnostics.HookTraceEntry{
		Hook:   DiagnosticHookName(ev),
		Layers: layers,
		Inner:  inner,
	}
}
