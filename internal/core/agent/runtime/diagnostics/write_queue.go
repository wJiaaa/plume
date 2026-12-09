// write_queue.go 实现 diagnostics.Store 的有界异步批量落盘队列、背压丢弃保护与强一致读屏障（Flush）。
package diagnostics

import (
	"context"

	"github.com/egoist/mygo/plugins/sqlite"
)

const (
	maxPendingWrites     = 512              // 异步写入通道最大待落盘条目数
	maxPendingWriteBytes = 16 * 1024 * 1024 // 异步写入队列内存估算硬上限（16MB）
	maxBatchItems        = 32               // 单次 SQLite 事务最多合并条目数
	maxBatchStmts        = 128              // 单次 SQLite 事务最多合并 SQL 语句数
)

type pendingPartMark struct {
	sessionID string
	rawKey    [32]byte
	cleanHash string
}

type writeItem struct {
	sessionID  string
	stmts      []sqlite.Statement
	partMarks  []pendingPartMark
	approxByte int64
}

// Flush 等待所有在调用前已入队的异步诊断写入完成落盘，保证后续查询与清理强一致。
func (s *Store) Flush() {
	if s == nil {
		return
	}
	s.writeMu.RLock()
	if s.closed || s.flushCh == nil {
		done := s.workerDone
		s.writeMu.RUnlock()
		if done != nil {
			<-done
		}
		return
	}
	done := make(chan struct{})
	select {
	case s.flushCh <- done:
		s.writeMu.RUnlock()
		select {
		case <-done:
		case <-s.workerDone:
		}
	case <-s.workerDone:
		s.writeMu.RUnlock()
	}
}

// CacheStats 返回 parts 两级 LRU 缓存与异步写入背压的累计指标快照。
func (s *Store) CacheStats() PartCacheStats {
	if s == nil || s.parts == nil {
		return PartCacheStats{}
	}
	return PartCacheStats{
		Lookups:        s.parts.lookups.Load(),
		SessionHits:    s.parts.sessionHits.Load(),
		CleanHits:      s.parts.cleanHits.Load(),
		Misses:         s.parts.misses.Load(),
		TruncatedParts: s.parts.truncatedCnt.Load(),
		DroppedWrites:  s.droppedWrites.Load(),
	}
}

func (s *Store) enqueueWrite(item writeItem) bool {
	if s == nil || len(item.stmts) == 0 {
		return false
	}
	if item.approxByte <= 0 {
		item.approxByte = 256
	}
	s.writeMu.RLock()
	if s.closed || s.writeCh == nil {
		s.writeMu.RUnlock()
		return false
	}
	if s.pendingBytes.Load()+item.approxByte > maxPendingWriteBytes {
		s.writeMu.RUnlock()
		s.droppedWrites.Add(1)
		return false
	}
	select {
	case s.writeCh <- item:
		s.pendingBytes.Add(item.approxByte)
		for _, mk := range item.partMarks {
			s.parts.putSessionHash(mk.sessionID, mk.rawKey, mk.cleanHash)
		}
		s.bumpSessionVersion(item.sessionID)
		s.writeMu.RUnlock()
		return true
	default:
		s.writeMu.RUnlock()
		s.droppedWrites.Add(1)
		return false
	}
}

func (s *Store) writeWorker() {
	defer close(s.workerDone)
	batch := make([]writeItem, 0, maxBatchItems)
	for {
		select {
		case item := <-s.writeCh:
			batch = append(batch[:0], item)
			s.drainMoreAndCommit(&batch)
		case done := <-s.flushCh:
			s.drainAllPending(&batch)
			close(done)
		case <-s.stopCh:
			s.drainAllPending(&batch)
			return
		}
	}
}

func (s *Store) drainMoreAndCommit(batch *[]writeItem) {
	stmtsCount := len((*batch)[0].stmts)
	for len(*batch) < maxBatchItems && stmtsCount < maxBatchStmts {
		select {
		case next := <-s.writeCh:
			*batch = append(*batch, next)
			stmtsCount += len(next.stmts)
		default:
			s.commitBatch(*batch)
			return
		}
	}
	s.commitBatch(*batch)
}

func (s *Store) drainAllPending(batch *[]writeItem) {
	for {
		*batch = (*batch)[:0]
		stmtsCount := 0
	collect:
		for len(*batch) < maxBatchItems && stmtsCount < maxBatchStmts {
			select {
			case next := <-s.writeCh:
				*batch = append(*batch, next)
				stmtsCount += len(next.stmts)
			default:
				break collect
			}
		}
		if len(*batch) == 0 {
			return
		}
		s.commitBatch(*batch)
	}
}

func (s *Store) commitBatch(batch []writeItem) {
	if len(batch) == 0 {
		return
	}
	totalStmts := 0
	var totalBytes int64
	for i := range batch {
		totalStmts += len(batch[i].stmts)
		totalBytes += batch[i].approxByte
	}
	defer func() {
		if cur := s.pendingBytes.Add(-totalBytes); cur < 0 {
			s.pendingBytes.Store(0)
		}
	}()

	stmts := make([]sqlite.Statement, 0, totalStmts)
	for i := range batch {
		stmts = append(stmts, batch[i].stmts...)
	}

	s.mu.Lock()
	var err error
	if !s.dbClosed && s.db != nil {
		_, err = s.db.Transaction(context.Background(), stmts)
	}
	s.mu.Unlock()

	if err != nil && s.parts != nil {
		for i := range batch {
			for _, mk := range batch[i].partMarks {
				s.parts.deleteSessionHash(mk.sessionID, mk.rawKey)
			}
		}
	}
}
