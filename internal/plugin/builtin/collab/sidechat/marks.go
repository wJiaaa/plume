// marks.go 维护侧边聊天每问读取主会话的水位标记（marks.json），支持原子落盘与主会话撤回/编辑截断回退。
package sidechat

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"plume/internal/core/session"
)

// ReadMark 记录单个侧边聊天子会话上次已读取到的主会话水位与前缀校验摘要。
type ReadMark struct {
	ParentID   string `json:"parentId"`
	LastSeq    int    `json:"lastSeq"`
	LastCount  int    `json:"lastCount"`
	LastDigest string `json:"lastDigest,omitempty"`
}

// MarkStore 串行保护 <dataDir>/plugins/plume.side-chat/marks.json 的读写与主会话截断回退。
type MarkStore struct {
	mu       sync.Mutex
	filePath string
	marks    map[string]ReadMark
}

// NewMarkStore 打开或初始化主会话阅读水位存储；dataDir 为空时纯内存运行。
func NewMarkStore(dataDir string) (*MarkStore, error) {
	m := &MarkStore{marks: map[string]ReadMark{}}
	if dir := strings.TrimSpace(dataDir); dir != "" {
		m.filePath = filepath.Join(dir, "plugins", PluginID, "marks.json")
		if err := m.load(); err != nil {
			return nil, err
		}
	}
	return m, nil
}

func (m *MarkStore) load() error {
	raw, err := os.ReadFile(m.filePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("sidechat: read marks: %w", err)
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil
	}
	var disk map[string]ReadMark
	if err := json.Unmarshal(raw, &disk); err != nil {
		return fmt.Errorf("sidechat: parse marks: %w", err)
	}
	for k, v := range disk {
		if strings.TrimSpace(k) != "" && strings.TrimSpace(v.ParentID) != "" {
			m.marks[k] = v
		}
	}
	return nil
}

func (m *MarkStore) persistLocked() error {
	if m.filePath == "" {
		return nil
	}
	return writeJSONAtomic(m.filePath, m.marks)
}

// Get 查询指定侧边子会话当前记录的主会话水位标记。
func (m *MarkStore) Get(sideID string) (ReadMark, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	mark, ok := m.marks[strings.TrimSpace(sideID)]
	return mark, ok
}

// Set 更新并原子落盘指定侧边子会话的主会话水位标记。
func (m *MarkStore) Set(sideID string, mark ReadMark) error {
	sid := strings.TrimSpace(sideID)
	if sid == "" || strings.TrimSpace(mark.ParentID) == "" {
		return errors.New("sidechat: sideID and mark.ParentID are required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	prev, existed := m.marks[sid]
	m.marks[sid] = mark
	if err := m.persistLocked(); err != nil {
		if existed {
			m.marks[sid] = prev
		} else {
			delete(m.marks, sid)
		}
		return err
	}
	return nil
}

// OnParentTruncated 在主会话发生撤回或编辑截断后，将该主会话下所有受影响侧边会话的水位回退至合法位置。
func (m *MarkStore) OnParentTruncated(parentID string, remaining []session.Record) error {
	pid := strings.TrimSpace(parentID)
	if pid == "" {
		return nil
	}
	maxSeq := -1
	for _, r := range remaining {
		if r.Seq > maxSeq {
			maxSeq = r.Seq
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	changed := false
	for sideID, mark := range m.marks {
		if mark.ParentID != pid || mark.LastSeq < 0 {
			continue
		}
		curDigest := ComputeRecordsDigest(remaining, mark.LastSeq)
		if maxSeq < mark.LastSeq || (mark.LastDigest != "" && curDigest != mark.LastDigest) {
			nextSeq := min(mark.LastSeq, maxSeq)
			if maxSeq < 0 {
				nextSeq = -1
			}
			// 若更早位置被原位编辑导致哈希变更，回退到 -1 以便下轮从最新窗口重新对齐。
			if nextSeq >= 0 && mark.LastDigest != "" && ComputeRecordsDigest(remaining, nextSeq) != mark.LastDigest && maxSeq >= mark.LastSeq {
				nextSeq = -1
			}
			nextDigest := ""
			nextCount := 0
			if nextSeq >= 0 {
				nextDigest = ComputeRecordsDigest(remaining, nextSeq)
				for _, r := range remaining {
					if r.Seq <= nextSeq {
						nextCount++
					}
				}
			}
			m.marks[sideID] = ReadMark{
				ParentID:   pid,
				LastSeq:    nextSeq,
				LastCount:  nextCount,
				LastDigest: nextDigest,
			}
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return m.persistLocked()
}

// ForgetSession 清理指定侧边子会话或主会话关联的全部阅读水位。
func (m *MarkStore) ForgetSession(sessionID string) error {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	changed := false
	for sideID, mark := range m.marks {
		if sideID == sid || mark.ParentID == sid {
			delete(m.marks, sideID)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return m.persistLocked()
}

// KeepOnly 清理主会话或侧边子会话已不存在的孤儿水位标记。
func (m *MarkStore) KeepOnly(liveIDs map[string]bool) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	pruned := 0
	for sideID, mark := range m.marks {
		if !liveIDs[sideID] || !liveIDs[mark.ParentID] {
			delete(m.marks, sideID)
			pruned++
		}
	}
	if pruned == 0 {
		return 0, nil
	}
	if err := m.persistLocked(); err != nil {
		return pruned, err
	}
	return pruned, nil
}
