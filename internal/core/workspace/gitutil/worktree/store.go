// store.go 实现 Worktree 配置（worktree.json）与会话映射（sessions.json）的持久化读写与路径解析。
package worktree

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const (
	// DefaultKeepLimit 为自动清理保留的干净工作树默认上限。
	DefaultKeepLimit = 15
	// MinKeepLimit 为保留上限下界。
	MinKeepLimit = 1
	// MaxKeepLimit 为保留上限上界。
	MaxKeepLimit = 100
	// BranchPrefix 为 Plume 自动创建会话工作树分支的统一前缀。
	BranchPrefix = "plume/session-"
)

// Config 对应 <dataDir>/worktrees/worktree.json 的持久化配置。
type Config struct {
	RootDir    string `json:"rootDir"`
	FetchFirst bool   `json:"fetchFirst"`
	AutoClean  bool   `json:"autoClean"`
	KeepLimit  int    `json:"keepLimit"`
}

// DefaultConfig 返回默认配置（fetchFirst=false、autoClean=false、keepLimit=15）。
func DefaultConfig() Config {
	return Config{
		RootDir:    "",
		FetchFirst: false,
		AutoClean:  false,
		KeepLimit:  DefaultKeepLimit,
	}
}

// Normalize 规范化配置并把 KeepLimit 钳制在 [1, 100]。
func (c Config) Normalize() Config {
	c.RootDir = strings.TrimSpace(c.RootDir)
	if c.KeepLimit <= 0 {
		c.KeepLimit = DefaultKeepLimit
	}
	if c.KeepLimit < MinKeepLimit {
		c.KeepLimit = MinKeepLimit
	}
	if c.KeepLimit > MaxKeepLimit {
		c.KeepLimit = MaxKeepLimit
	}
	return c
}

// ResolveRootDir 解析工作树存放根目录：空则落到 <dataDir>/worktrees，相对路径按家目录解析。
func ResolveRootDir(rootDir, dataDir, homeDir string) string {
	raw := strings.TrimSpace(rootDir)
	if raw == "" {
		if strings.TrimSpace(dataDir) != "" {
			return filepath.Join(filepath.Clean(dataDir), "worktrees")
		}
		if strings.TrimSpace(homeDir) != "" {
			return filepath.Join(filepath.Clean(homeDir), ".plume-mygo", "worktrees")
		}
		return "worktrees"
	}
	if raw == "~" || strings.HasPrefix(raw, "~/") || strings.HasPrefix(raw, `~\`) {
		rel := strings.TrimLeft(raw[1:], `/\`)
		if strings.TrimSpace(homeDir) != "" {
			if rel == "" {
				return filepath.Clean(homeDir)
			}
			return filepath.Join(filepath.Clean(homeDir), filepath.FromSlash(strings.ReplaceAll(rel, `\`, "/")))
		}
	}
	if filepath.IsAbs(raw) {
		return filepath.Clean(raw)
	}
	if strings.TrimSpace(homeDir) != "" {
		return filepath.Join(filepath.Clean(homeDir), filepath.FromSlash(strings.ReplaceAll(raw, `\`, "/")))
	}
	return filepath.Clean(raw)
}

// SessionRecord 对应 <dataDir>/worktrees/sessions.json 中单个会话的 Worktree 映射记录。
type SessionRecord struct {
	Project   string `json:"project"`
	Root      string `json:"root"`
	CWD       string `json:"cwd"`
	Branch    string `json:"branch"`
	Base      string `json:"base"`
	Error     string `json:"error,omitempty"`
	RepoRoot  string `json:"repoRoot,omitempty"`
	SubDir    string `json:"subDir,omitempty"`
	Detached  bool   `json:"detached,omitempty"`
	CreatedAt int64  `json:"createdAt,omitempty"`
	UpdatedAt int64  `json:"updatedAt,omitempty"`
}

// HasActiveWorktree 判断记录是否指向一个已成功创建（无建树错误）的工作树。
func (r SessionRecord) HasActiveWorktree() bool {
	return r.Error == "" && strings.TrimSpace(r.Root) != "" && strings.TrimSpace(r.Branch) != ""
}

// Store 并发安全地管理 worktree.json 与 sessions.json 读写。
type Store struct {
	mu      sync.RWMutex
	dir     string
	cfgFile string
	sesFile string
}

// NewStore 在 <dataDir>/worktrees 下初始化持久化存储。
func NewStore(dataDir string) *Store {
	base := filepath.Join(filepath.Clean(strings.TrimSpace(dataDir)), "worktrees")
	return &Store{
		dir:     base,
		cfgFile: filepath.Join(base, "worktree.json"),
		sesFile: filepath.Join(base, "sessions.json"),
	}
}

// ConfigPath 返回 worktree.json 完整路径。
func (s *Store) ConfigPath() string { return s.cfgFile }

// SessionsPath 返回 sessions.json 完整路径。
func (s *Store) SessionsPath() string { return s.sesFile }

// LoadConfig 读取配置；文件不存在时返回默认配置。
func (s *Store) LoadConfig() (Config, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	raw, err := os.ReadFile(s.cfgFile)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return DefaultConfig(), nil
		}
		return DefaultConfig(), err
	}
	cfg := DefaultConfig()
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return DefaultConfig(), err
	}
	return cfg.Normalize(), nil
}

// SaveConfig 规范化并原子写入 worktree.json。
func (s *Store) SaveConfig(cfg Config) error {
	norm := cfg.Normalize()
	s.mu.Lock()
	defer s.mu.Unlock()
	return writeJSONAtomic(s.cfgFile, norm)
}

// LoadSessions 读取全部会话工作树映射；文件不存在时返回空映射。
func (s *Store) LoadSessions() (map[string]SessionRecord, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.loadSessionsUnlocked()
}

func (s *Store) loadSessionsUnlocked() (map[string]SessionRecord, error) {
	out := map[string]SessionRecord{}
	raw, err := os.ReadFile(s.sesFile)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return out, nil
		}
		return out, err
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return out, nil
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return map[string]SessionRecord{}, err
	}
	return out, nil
}

// GetSession 查询单个会话的 Worktree 映射记录。
func (s *Store) GetSession(sessionID string) (SessionRecord, bool, error) {
	id := strings.TrimSpace(sessionID)
	if id == "" {
		return SessionRecord{}, false, nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	all, err := s.loadSessionsUnlocked()
	if err != nil {
		return SessionRecord{}, false, err
	}
	rec, ok := all[id]
	return rec, ok, nil
}

// PutSession 写入或更新单个会话的 Worktree 映射并原子落盘。
func (s *Store) PutSession(sessionID string, rec SessionRecord) error {
	id := strings.TrimSpace(sessionID)
	if id == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.loadSessionsUnlocked()
	if err != nil {
		return err
	}
	all[id] = rec
	return writeJSONAtomic(s.sesFile, all)
}

// DeleteSession 移除单个会话的 Worktree 映射并原子落盘。
func (s *Store) DeleteSession(sessionID string) error {
	id := strings.TrimSpace(sessionID)
	if id == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.loadSessionsUnlocked()
	if err != nil {
		return err
	}
	if _, ok := all[id]; !ok {
		return nil
	}
	delete(all, id)
	return writeJSONAtomic(s.sesFile, all)
}

// UpdateSessions 在写锁内加载最新 sessions.json 并执行差量修改回调；回调返回 true 时原子落盘，避免并发覆写新建会话。
func (s *Store) UpdateSessions(fn func(all map[string]SessionRecord) bool) error {
	if fn == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.loadSessionsUnlocked()
	if err != nil {
		return err
	}
	if !fn(all) {
		return nil
	}
	return writeJSONAtomic(s.sesFile, all)
}

// ReplaceSessions 用新映射全量覆盖 sessions.json。
func (s *Store) ReplaceSessions(all map[string]SessionRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if all == nil {
		all = map[string]SessionRecord{}
	}
	return writeJSONAtomic(s.sesFile, all)
}

func writeJSONAtomic(target string, v any) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(filepath.Dir(target), ".wt-tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpPath) } // 原子替换失败时回收临时文件
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close() // 写入失败时关闭句柄以便删除
		cleanup()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close() // 改权限失败时关闭句柄以便删除
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpPath, target); err != nil {
		cleanup()
		return err
	}
	return nil
}
