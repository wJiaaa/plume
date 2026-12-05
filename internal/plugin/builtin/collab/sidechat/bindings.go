// Package sidechat 实现 plume.side-chat 侧边聊天内置插件的 L1 纯领域逻辑（零 GUI 依赖）。
// bindings.go 提供线程安全且原子落盘的标签绑定存储（bindings.json）与防迟到复活守卫。
package sidechat

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

const (
	// PluginID 是侧边聊天内置插件的保留唯一标识。
	PluginID = "plume.side-chat"
	// PanelKind 是侧边聊天在右侧多标签面板注册的面板类型标识。
	PanelKind = "side-chat"
	// OwnerID 标识归属侧边聊天插件创建的真子会话 Owner 字段。
	OwnerID = PluginID
)

// ErrTabClosed 表示目标标签已被关闭，拒绝迟到请求复活该标签绑定。
var ErrTabClosed = errors.New("sidechat: tab already closed")

// Binding 记录单个侧边聊天标签与主会话、侧边子会话的绑定关系。
// 空标签（Side == nil）同样显式落盘，防止其他窗口或恢复逻辑误认领已有侧边会话。
type Binding struct {
	Side   *string `json:"side"`
	Parent string  `json:"parent"`
}

// SideID 返回已绑定的侧边子会话 ID，未绑定时返回空串。
func (b Binding) SideID() string {
	if b.Side == nil {
		return ""
	}
	return *b.Side
}

// TabEntry 按序呈现单个标签 ID 与其绑定快照。
type TabEntry struct {
	TabID   string
	Binding Binding
}

// BindingStore 串行保护 <dataDir>/plugins/plume.side-chat/bindings.json 的读写与原子落盘，
// 并以内存 closed 集合阻断旧窗口迟到请求复活已关闭标签。
type BindingStore struct {
	mu       sync.Mutex
	filePath string
	items    map[string]Binding
	order    []string
	closed   map[string]bool
}

// NewBindingStore 打开或初始化绑定存储；dataDir 为空时以纯内存模式运行。
func NewBindingStore(dataDir string) (*BindingStore, error) {
	s := &BindingStore{
		items:  map[string]Binding{},
		closed: map[string]bool{},
	}
	if dir := strings.TrimSpace(dataDir); dir != "" {
		s.filePath = filepath.Join(dir, "plugins", PluginID, "bindings.json")
		if err := s.load(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func (s *BindingStore) load() error {
	raw, err := os.ReadFile(s.filePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("sidechat: read bindings: %w", err)
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil
	}
	var disk map[string]Binding
	if err := json.Unmarshal(raw, &disk); err != nil {
		return fmt.Errorf("sidechat: parse bindings: %w", err)
	}
	keys := make([]string, 0, len(disk))
	for k := range disk {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		b := disk[k]
		b.Parent = strings.TrimSpace(b.Parent)
		if b.Parent == "" {
			continue
		}
		if b.Side != nil {
			trimmed := strings.TrimSpace(*b.Side)
			if trimmed == "" {
				b.Side = nil
			} else {
				cp := trimmed
				b.Side = &cp
			}
		}
		s.items[k] = b
		s.order = append(s.order, k)
	}
	return nil
}

func (s *BindingStore) persistLocked() error {
	if s.filePath == "" {
		return nil
	}
	return writeJSONAtomic(s.filePath, s.items)
}

func (s *BindingStore) appendOrderLocked(tabID string) {
	for _, id := range s.order {
		if id == tabID {
			return
		}
	}
	s.order = append(s.order, tabID)
}

func (s *BindingStore) removeOrderLocked(tabID string) {
	for i, id := range s.order {
		if id == tabID {
			s.order = append(s.order[:i], s.order[i+1:]...)
			return
		}
	}
}

// Open 为 tabID 建立空标签绑定（Side == nil 亦落盘）；若已存在则返回现有绑定，若已关闭则返回 ErrTabClosed。
func (s *BindingStore) Open(tabID, parentID string) (Binding, error) {
	tid := strings.TrimSpace(tabID)
	pid := strings.TrimSpace(parentID)
	if tid == "" || pid == "" {
		return Binding{}, errors.New("sidechat: tabID and parentID are required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed[tid] {
		return Binding{}, ErrTabClosed
	}
	if cur, ok := s.items[tid]; ok {
		return cloneBinding(cur), nil
	}
	b := Binding{Side: nil, Parent: pid}
	s.items[tid] = b
	s.appendOrderLocked(tid)
	if err := s.persistLocked(); err != nil {
		delete(s.items, tid)
		s.removeOrderLocked(tid)
		return Binding{}, err
	}
	return cloneBinding(b), nil
}

// Bind 写入或更新标签与侧边子会话的绑定（sideID 为空时显式落盘为 nil）；若标签已关闭则拒绝复活。
func (s *BindingStore) Bind(tabID, parentID, sideID string) (Binding, error) {
	tid := strings.TrimSpace(tabID)
	pid := strings.TrimSpace(parentID)
	sid := strings.TrimSpace(sideID)
	if tid == "" || pid == "" {
		return Binding{}, errors.New("sidechat: tabID and parentID are required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed[tid] {
		return Binding{}, ErrTabClosed
	}
	prev, hadPrev := s.items[tid]
	var sidePtr *string
	if sid != "" {
		cp := sid
		sidePtr = &cp
	}
	next := Binding{Side: sidePtr, Parent: pid}
	s.items[tid] = next
	if !hadPrev {
		s.appendOrderLocked(tid)
	}
	if err := s.persistLocked(); err != nil {
		if hadPrev {
			s.items[tid] = prev
		} else {
			delete(s.items, tid)
			s.removeOrderLocked(tid)
		}
		return Binding{}, err
	}
	return cloneBinding(next), nil
}

// Get 查询指定标签当前的绑定快照。
func (s *BindingStore) Get(tabID string) (Binding, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.items[strings.TrimSpace(tabID)]
	if !ok {
		return Binding{}, false
	}
	return cloneBinding(b), true
}

// TabForSide 反查指定侧边子会话当前归属的标签 ID。
func (s *BindingStore) TabForSide(sideID string) (string, bool) {
	sid := strings.TrimSpace(sideID)
	if sid == "" {
		return "", false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, tid := range s.order {
		if b, ok := s.items[tid]; ok && b.SideID() == sid {
			return tid, true
		}
	}
	return "", false
}

// TabsForParent 按打开顺序返回归属指定父会话的全部侧边聊天标签。
func (s *BindingStore) TabsForParent(parentID string) []TabEntry {
	pid := strings.TrimSpace(parentID)
	if pid == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []TabEntry
	for _, tid := range s.order {
		if b, ok := s.items[tid]; ok && b.Parent == pid {
			out = append(out, TabEntry{TabID: tid, Binding: cloneBinding(b)})
		}
	}
	return out
}

// FirstTab 返回指定父会话最早打开的侧边聊天标签。
func (s *BindingStore) FirstTab(parentID string) (TabEntry, bool) {
	tabs := s.TabsForParent(parentID)
	if len(tabs) == 0 {
		return TabEntry{}, false
	}
	return tabs[0], true
}

// Close 关闭指定标签并记入内存 closed 集合，防止旧渲染进程或迟到异步回调重新复活该标签。
func (s *BindingStore) Close(tabID string) (Binding, bool, error) {
	tid := strings.TrimSpace(tabID)
	if tid == "" {
		return Binding{}, false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed[tid] = true
	prev, existed := s.items[tid]
	if !existed {
		return Binding{}, false, nil
	}
	delete(s.items, tid)
	s.removeOrderLocked(tid)
	if err := s.persistLocked(); err != nil {
		return cloneBinding(prev), true, err
	}
	return cloneBinding(prev), true, nil
}

// ForgetSession 清理与指定父会话或侧边子会话相关的全部标签绑定并原子落盘。
func (s *BindingStore) ForgetSession(sessionID string) ([]string, error) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var removed []string
	kept := s.order[:0]
	for _, tid := range s.order {
		b, ok := s.items[tid]
		if !ok {
			continue
		}
		if b.Parent == sid || b.SideID() == sid {
			delete(s.items, tid)
			removed = append(removed, tid)
			continue
		}
		kept = append(kept, tid)
	}
	s.order = kept
	if len(removed) == 0 {
		return nil, nil
	}
	if err := s.persistLocked(); err != nil {
		return removed, err
	}
	return removed, nil
}

// KeepOnly 在启动恢复阶段对照存活会话集合清理孤儿绑定：
// 父会话不存在的标签直接删除；绑定的非空侧边子会话已不存在的孤儿条目一并清理；仅父会话存活的空标签（Side == nil）保留。
func (s *BindingStore) KeepOnly(liveIDs map[string]bool) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pruned := 0
	kept := s.order[:0]
	for _, tid := range s.order {
		b, ok := s.items[tid]
		if !ok {
			continue
		}
		parentAlive := liveIDs[b.Parent]
		sideDead := b.Side != nil && !liveIDs[*b.Side]
		if !parentAlive || sideDead {
			delete(s.items, tid)
			pruned++
			continue
		}
		kept = append(kept, tid)
	}
	s.order = kept
	if pruned == 0 {
		return 0, nil
	}
	if err := s.persistLocked(); err != nil {
		return pruned, err
	}
	return pruned, nil
}

func cloneBinding(b Binding) Binding {
	if b.Side == nil {
		return Binding{Parent: b.Parent}
	}
	cp := *b.Side
	return Binding{Side: &cp, Parent: b.Parent}
}

func writeJSONAtomic(path string, v any) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("sidechat: mkdir %s: %w", dir, err)
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("sidechat: marshal %s: %w", filepath.Base(path), err)
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return fmt.Errorf("sidechat: create temp: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	if err := tmp.Chmod(0o600); err != nil {
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}
