// memory_prompted.go 单独记录各条记忆最后进入提示词的时间：平时只在内存里合并，限频写入 prompted.json，
// 发消息因此不再改写任何记忆正文文件。
package memory

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	promptedFileName      = "prompted.json"
	promptedFlushInterval = 30 * time.Second
	maxTrackedPromptReqs  = 512
	// maxPromptedEntries 是 prompted.json 保留的条目上限，超出时先丢最久没用过的；丢掉只影响时间展示。
	maxPromptedEntries = 4096
)

type promptedDoc struct {
	Entries map[string]int64 `json:"entries"`
}

// promptedTimes 是使用时间的内存态，由 Store.mu 保护。
type promptedTimes struct {
	at        map[string]int64 // 条目编号 -> 毫秒时间；nil 表示还没读过盘
	reqs      map[string]int64 // 已受理的逻辑请求，只在内存里去重，重启后最多多记一次
	dirty     bool
	flushedAt time.Time
}

// MarkPromptedOnAccept 仅在模型请求真实受理后调用，按 logicalReqID 幂等记下被引用条目的使用时间。
// 只更新内存，落盘由 FlushPromptedIfDue 与 FlushPrompted 负责；预览、试算编译与被拒绝的请求绝不调用。
func (s *Store) MarkPromptedOnAccept(entryIDs []string, logicalReqID string) {
	if s == nil || len(entryIDs) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clock().UnixMilli()
	if reqID := strings.TrimSpace(logicalReqID); reqID != "" {
		if _, dup := s.prompted.reqs[reqID]; dup {
			return
		}
		if s.prompted.reqs == nil {
			s.prompted.reqs = make(map[string]int64)
		}
		s.prompted.reqs[reqID] = now
		trimOldest(s.prompted.reqs, maxTrackedPromptReqs)
	}
	s.notePromptedLocked(entryIDs, now)
}

// FlushPromptedIfDue 在回合结束时落盘使用时间，距上次写入不足 30 秒则留到下一次或退出时再写。
func (s *Store) FlushPromptedIfDue() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if last := s.prompted.flushedAt; !last.IsZero() && s.clock().Sub(last) < promptedFlushInterval {
		return nil
	}
	return s.flushPromptedLocked()
}

// FlushPrompted 立即落盘尚未写入的使用时间，供应用退出时调用。
func (s *Store) FlushPrompted() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flushPromptedLocked()
}

func (s *Store) flushPromptedLocked() error {
	if !s.prompted.dirty {
		return nil
	}
	trimOldest(s.prompted.at, maxPromptedEntries)
	raw, err := json.MarshalIndent(promptedDoc{Entries: s.prompted.at}, "", "\t")
	if err != nil {
		return err
	}
	if err := s.writeAtomic(filepath.Join(s.rootDir, promptedFileName), append(raw, '\n'), 0o600); err != nil {
		return fmt.Errorf("write memory prompted times: %w", err)
	}
	s.prompted.dirty = false
	s.prompted.flushedAt = s.clock()
	return nil
}

// promptedTableLocked 返回使用时间表，首次调用时读盘。文件读不出来只会丢失时间展示，因此记日志后按空表继续。
func (s *Store) promptedTableLocked() map[string]int64 {
	if s.prompted.at != nil {
		return s.prompted.at
	}
	var doc promptedDoc
	raw, err := os.ReadFile(filepath.Join(s.rootDir, promptedFileName))
	if err == nil {
		err = json.Unmarshal(raw, &doc)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("plume: read memory prompted times: %v", err)
	}
	if doc.Entries == nil {
		doc.Entries = make(map[string]int64)
	}
	s.prompted.at = doc.Entries
	return s.prompted.at
}

func (s *Store) notePromptedLocked(ids []string, at int64) {
	times := s.promptedTableLocked()
	for _, raw := range ids {
		if id := strings.TrimSpace(raw); id != "" && times[id] < at {
			times[id] = at
			s.prompted.dirty = true
		}
	}
}

// adoptPromptedLocked 给条目填上使用时间；旧版本存在条目里的时间首次读到时搬进 prompted.json。
func (s *Store) adoptPromptedLocked(entries []Entry) {
	times := s.promptedTableLocked()
	moved := false
	for i := range entries {
		e := &entries[i]
		if e.LastPromptedAt > times[e.ID] && e.Status != StatusRevoked {
			times[e.ID] = e.LastPromptedAt
			moved = true
		}
		e.LastPromptedAt = max(e.LastPromptedAt, times[e.ID])
	}
	if !moved {
		return
	}
	s.prompted.dirty = true
	// 旧字段会在下次写条目时去掉，所以搬过来就立刻落盘；失败时仍留在内存，回合结束和退出时会再写。
	if err := s.flushPromptedLocked(); err != nil {
		log.Printf("plume: move memory prompted times: %v", err)
	}
}

// withoutPromptedAt 去掉条目里的使用时间，保证正文文件只在内容变化时才变化。
func withoutPromptedAt(entries []Entry) []Entry {
	out := slices.Clone(entries)
	for i := range out {
		out[i].LastPromptedAt = 0
	}
	return out
}

func trimOldest(m map[string]int64, limit int) {
	if len(m) <= limit {
		return
	}
	ids := make([]string, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b string) int {
		return cmp.Or(cmp.Compare(m[a], m[b]), strings.Compare(a, b))
	})
	for _, id := range ids[:len(ids)-limit] {
		delete(m, id)
	}
}
