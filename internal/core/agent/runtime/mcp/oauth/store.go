// store.go 实现基于 Plume Vault（plume-sealed:v1:）的 MCP OAuth 凭据加密持久化与按服务串行化原子落盘。
package oauth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"plume/internal/infra/storage/vault"
)

// Store 管理 <dataDir>/oauth/<sha256(id)[:16]>.json 中的加密 OAuth 凭据。
type Store struct {
	dir     string
	secrets *vault.PluginVault

	lockMu sync.Mutex
	locks  map[string]*sync.Mutex
}

// NewStore 创建绑定到数据目录与 Plume Vault 的 OAuth 凭据存储。
func NewStore(dataDir string, v *vault.Vault) *Store {
	var pv *vault.PluginVault
	if v != nil {
		pv = v.PluginSecrets(VaultNamespace)
	}
	dir := ""
	if strings.TrimSpace(dataDir) != "" {
		dir = filepath.Join(dataDir, "oauth")
	}
	return &Store{
		dir:     dir,
		secrets: pv,
		locks:   make(map[string]*sync.Mutex),
	}
}

func (s *Store) fileName(serverID string) string {
	sum := sha256.Sum256([]byte(serverID))
	return hex.EncodeToString(sum[:])[:16] + ".json"
}

func (s *Store) filePath(serverID string) string {
	return filepath.Join(s.dir, s.fileName(serverID))
}

func (s *Store) lockFor(path string) *sync.Mutex {
	s.lockMu.Lock()
	defer s.lockMu.Unlock()
	m, ok := s.locks[path]
	if !ok {
		m = &sync.Mutex{}
		s.locks[path] = m
	}
	return m
}

// Read 读取并解密指定服务的 OAuth 记录。
// 文件不存在、密文损坏或服务 URL 变更时返回空记录；Vault 钥匙文件不可读时返回错误以防覆盖盘上密文。
func (s *Store) Read(server ServerTarget) (Record, error) {
	if s == nil || s.dir == "" {
		return Record{ServerURL: server.URL}, nil
	}
	path := s.filePath(server.ID)
	mu := s.lockFor(path)
	mu.Lock()
	defer mu.Unlock()
	return s.readLocked(path, server.URL)
}

func (s *Store) readLocked(path, serverURL string) (Record, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Record{ServerURL: serverURL}, nil
		}
		return Record{}, fmt.Errorf("mcp oauth: read store: %w", err)
	}
	sealed := strings.TrimSpace(string(raw))
	if sealed == "" {
		return Record{ServerURL: serverURL}, nil
	}
	if s.secrets == nil {
		return Record{}, errors.New("mcp oauth: vault is required to decrypt credentials")
	}
	plain, ok, uerr := s.secrets.Unseal(sealed)
	if uerr != nil {
		return Record{}, fmt.Errorf("mcp oauth: unseal store: %w", uerr)
	}
	if !ok {
		return Record{ServerURL: serverURL}, nil
	}
	var rec Record
	if err := json.Unmarshal([]byte(plain), &rec); err != nil {
		return Record{ServerURL: serverURL}, nil
	}
	if rec.ServerURL != serverURL {
		return Record{ServerURL: serverURL}, nil
	}
	return rec, nil
}

// Update 串行化读取-修改-加密落盘指定服务的 OAuth 记录；change 返回 nil 时删除该服务的凭据文件。
func (s *Store) Update(server ServerTarget, change func(Record) *Record) error {
	if s == nil || s.dir == "" {
		return nil
	}
	if s.secrets == nil {
		return errors.New("mcp oauth: vault is required to seal credentials")
	}
	path := s.filePath(server.ID)
	mu := s.lockFor(path)
	mu.Lock()
	defer mu.Unlock()

	cur, err := s.readLocked(path, server.URL)
	if err != nil {
		return err
	}
	next := change(cur)
	if next == nil {
		if rerr := os.Remove(path); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
			return fmt.Errorf("mcp oauth: remove store: %w", rerr)
		}
		return nil
	}
	if next.ServerURL == "" {
		next.ServerURL = server.URL
	}
	payload, err := json.Marshal(next)
	if err != nil {
		return fmt.Errorf("mcp oauth: marshal record: %w", err)
	}
	sealed, err := s.secrets.Seal(string(payload))
	if err != nil {
		return fmt.Errorf("mcp oauth: seal record: %w", err)
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return fmt.Errorf("mcp oauth: mkdir store: %w", err)
	}
	return writePrivateAtomic(path, []byte(sealed+"\n"))
}

// Forget 退出登录：清除令牌与 stepUpScope，保留已注册客户端以便下次免重复 DCR。
func (s *Store) Forget(server ServerTarget) error {
	return s.Update(server, func(rec Record) *Record {
		if rec.Client == nil {
			return nil
		}
		return &Record{
			ServerURL: rec.ServerURL,
			Client:    rec.Client,
		}
	})
}

// Drop 彻底删除指定服务的全部 OAuth 状态（含动态注册客户端）。
func (s *Store) Drop(server ServerTarget) error {
	return s.Update(server, func(Record) *Record { return nil })
}

// KeepOnly 清理不在 liveServerIDs 集合中的孤儿 OAuth 凭据文件。
func (s *Store) KeepOnly(liveServerIDs []string) error {
	if s == nil || s.dir == "" {
		return nil
	}
	keep := make(map[string]bool, len(liveServerIDs))
	for _, id := range liveServerIDs {
		keep[s.fileName(id)] = true
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("mcp oauth: scan dir: %w", err)
	}
	var errs []error
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".json") || keep[name] {
			continue
		}
		p := filepath.Join(s.dir, name)
		mu := s.lockFor(p)
		mu.Lock()
		if rerr := os.Remove(p); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
			errs = append(errs, rerr)
		}
		mu.Unlock()
	}
	return errors.Join(errs...)
}

// SignedIn 判断指定 OAuth 服务是否持有有效令牌且不处于待提权（stepUpScope）状态。
func (s *Store) SignedIn(server ServerTarget) (bool, error) {
	if !UsesOAuth(server.Transport, server.Headers) {
		return false, nil
	}
	rec, err := s.Read(server)
	if err != nil {
		return false, err
	}
	return rec.Tokens != nil && rec.Tokens.AccessToken != "" && rec.StepUpScope == "", nil
}

func writePrivateAtomic(path string, data []byte) error {
	var randBuf [6]byte
	if _, err := rand.Read(randBuf[:]); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%s.tmp", path, hex.EncodeToString(randBuf[:]))
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	closed := false
	defer func() {
		if !closed {
			_ = f.Close() // 异常提前退出时关闭临时文件描述符
		}
		_ = os.Remove(tmp) // 清理残留临时文件，成功 rename 后忽略 ErrNotExist
	}()
	if _, err := f.Write(data); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	closed = true
	if err := os.Chmod(tmp, 0o600); err != nil {
		return err
	}
	attempts := 1
	if runtime.GOOS == "windows" {
		attempts = 8
	}
	var lastErr error
	for i := 0; i < attempts; i++ {
		if err := os.Rename(tmp, path); err == nil {
			return nil
		} else {
			lastErr = err
		}
		if i+1 < attempts {
			time.Sleep(time.Duration(i+1) * 15 * time.Millisecond)
		}
	}
	return lastErr
}
