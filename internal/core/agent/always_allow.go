// always_allow.go 负责本机「以后不再问」永久授权列表的并发安全读写与 0600 原子落盘。
package agent

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const (
	alwaysAllowFileName = "always_allow.json"
	prefsFileName       = "preferences.json"
)

// AlwaysAllowGrant 表示一条由用户在审批卡确认保存的本机永久授权。
// Plugin 为空表示 Plume 核心工具授权，非空表示对应插件授权。
type AlwaysAllowGrant struct {
	Subject string `json:"subject"`
	Plugin  string `json:"plugin,omitempty"`
}

func normalizeGrant(g AlwaysAllowGrant) (AlwaysAllowGrant, bool) {
	subj := strings.TrimSpace(g.Subject)
	if subj == "" {
		return AlwaysAllowGrant{}, false
	}
	return AlwaysAllowGrant{
		Subject: subj,
		Plugin:  strings.TrimSpace(g.Plugin),
	}, true
}

func sameGrant(a, b AlwaysAllowGrant) bool {
	return a.Subject == b.Subject && a.Plugin == b.Plugin
}

// AlwaysAllowStore 管理本机永久授权名单，落盘于 dataDir/always_allow.json（0600 原子替换）。
// 项目级 .plume/config.json 严禁写入或覆盖本存储。
type AlwaysAllowStore struct {
	dataDir  string
	mu       sync.RWMutex
	grants   []AlwaysAllowGrant
	onChange func()
}

// NewAlwaysAllowStore 创建并加载本机永久授权存储；文件不存在时初始化为空列表。
func NewAlwaysAllowStore(dataDir string) *AlwaysAllowStore {
	s := &AlwaysAllowStore{dataDir: strings.TrimSpace(dataDir)}
	if s.dataDir != "" {
		_ = s.load()
	}
	return s
}

// SetOnChange 注册列表变更回调（例如通知桌面 UI 刷新常规页授权列表）。
func (s *AlwaysAllowStore) SetOnChange(fn func()) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.onChange = fn
	s.mu.Unlock()
}

func (s *AlwaysAllowStore) path() string {
	return filepath.Join(s.dataDir, alwaysAllowFileName)
}

func (s *AlwaysAllowStore) load() error {
	var loaded []AlwaysAllowGrant
	raw, err := os.ReadFile(s.path())
	if err == nil {
		if uerr := json.Unmarshal(raw, &loaded); uerr != nil {
			return uerr
		}
	} else if errors.Is(err, os.ErrNotExist) {
		// 仅在独立 always_allow.json 尚未建立时，从旧版 preferences.json 一次性兼容迁移（避免撤销后复活）。
		if prefRaw, perr := os.ReadFile(filepath.Join(s.dataDir, prefsFileName)); perr == nil {
			var wrapper struct {
				AlwaysAllow []AlwaysAllowGrant `json:"alwaysAllow"`
			}
			if json.Unmarshal(prefRaw, &wrapper) == nil {
				loaded = append(loaded, wrapper.AlwaysAllow...)
			}
		}
	} else {
		return err
	}
	dedup := make([]AlwaysAllowGrant, 0, len(loaded))
	for _, rawItem := range loaded {
		norm, ok := normalizeGrant(rawItem)
		if !ok {
			continue
		}
		exists := false
		for _, prev := range dedup {
			if sameGrant(prev, norm) {
				exists = true
				break
			}
		}
		if !exists {
			dedup = append(dedup, norm)
		}
	}
	s.mu.Lock()
	s.grants = dedup
	s.mu.Unlock()
	return nil
}

// List 返回当前全部永久授权的副本切片，供设置页展示。
func (s *AlwaysAllowStore) List() []AlwaysAllowGrant {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.grants) == 0 {
		return nil
	}
	out := make([]AlwaysAllowGrant, len(s.grants))
	copy(out, s.grants)
	return out
}

// Has 判断指定授权是否已记录在本机名单中。
func (s *AlwaysAllowStore) Has(g AlwaysAllowGrant) bool {
	if s == nil {
		return false
	}
	norm, ok := normalizeGrant(g)
	if !ok {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, item := range s.grants {
		if sameGrant(item, norm) {
			return true
		}
	}
	return false
}

// Grant 添加一条永久授权并原子落盘。
func (s *AlwaysAllowStore) Grant(g AlwaysAllowGrant) error {
	if s == nil {
		return nil
	}
	norm, ok := normalizeGrant(g)
	if !ok {
		return nil
	}
	s.mu.Lock()
	for _, item := range s.grants {
		if sameGrant(item, norm) {
			s.mu.Unlock()
			return nil
		}
	}
	s.grants = append(s.grants, norm)
	snapshot := append([]AlwaysAllowGrant(nil), s.grants...)
	cb := s.onChange
	err := s.writeAtomic(snapshot)
	s.mu.Unlock()
	if cb != nil {
		cb()
	}
	return err
}

// Revoke 撤销单条永久授权并原子落盘。
func (s *AlwaysAllowStore) Revoke(g AlwaysAllowGrant) error {
	if s == nil {
		return nil
	}
	norm, ok := normalizeGrant(g)
	if !ok {
		return nil
	}
	s.mu.Lock()
	idx := -1
	for i, item := range s.grants {
		if sameGrant(item, norm) {
			idx = i
			break
		}
	}
	if idx < 0 {
		s.mu.Unlock()
		return nil
	}
	s.grants = append(s.grants[:idx], s.grants[idx+1:]...)
	snapshot := append([]AlwaysAllowGrant(nil), s.grants...)
	cb := s.onChange
	err := s.writeAtomic(snapshot)
	s.mu.Unlock()
	if cb != nil {
		cb()
	}
	return err
}

// Clear 清空本机全部永久授权并原子落盘。
func (s *AlwaysAllowStore) Clear() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	if len(s.grants) == 0 {
		s.mu.Unlock()
		return nil
	}
	s.grants = nil
	cb := s.onChange
	err := s.writeAtomic([]AlwaysAllowGrant{})
	s.mu.Unlock()
	if cb != nil {
		cb()
	}
	return err
}

func (s *AlwaysAllowStore) writeAtomic(grants []AlwaysAllowGrant) error {
	if s.dataDir == "" {
		return nil
	}
	if grants == nil {
		grants = []AlwaysAllowGrant{}
	}
	body, err := json.MarshalIndent(grants, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dataDir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.dataDir, ".always-allow-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(body); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, s.path()); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}
