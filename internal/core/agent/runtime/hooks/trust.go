// trust.go 实现钩子确定性 SHA-256 内容指纹计算与按工作目录/工作树独立的 hook-trust.json 逐条信任存储。
package hooks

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
	"sort"
	"strings"
	"sync"
	"time"

	"plume/internal/core/workspace"
)

// ErrSymlinkRejected 表示 .plume 目录或 .plume/config.json 为符号链接或逃逸出工作区而被安全拦截。
var ErrSymlinkRejected = errors.New("hooks: symlinked project hook config rejected")

type fingerprintPayload struct {
	Event          Event    `json:"event"`
	Matcher        string   `json:"matcher"`
	Mode           ExecMode `json:"mode"`
	Command        string   `json:"command"`
	Args           []string `json:"args,omitempty"`
	Env            []string `json:"env,omitempty"`
	TimeoutSeconds int      `json:"timeoutSeconds"`
	Async          bool     `json:"async"`
}

// Fingerprint 计算单条钩子定义的确定性 SHA-256 内容指纹（64 位小写十六进制）。
// 仅覆盖安全与执行语义相关字段（event/matcher/mode/command/args/env/timeout/async），
// 刻意排除 enabled 开关与展示文案（id/name/description/statusMessage），开关切换无需重新信任。
func Fingerprint(ev Event, matcher string, h HookDefinition) string {
	envPairs := make([]string, 0, len(h.Env))
	for k, v := range h.Env {
		envPairs = append(envPairs, k+"="+v)
	}
	sort.Strings(envPairs)

	secs := h.TimeoutSeconds
	if secs <= 0 {
		secs = h.Timeout
	}
	if secs <= 0 {
		secs = int(DefaultTimeout / time.Second)
	}

	p := fingerprintPayload{
		Event:          ev,
		Matcher:        strings.TrimSpace(matcher),
		Mode:           h.EffectiveMode(),
		Command:        strings.TrimSpace(h.Command),
		Args:           h.Args,
		Env:            envPairs,
		TimeoutSeconds: secs,
		Async:          h.IsAsync(),
	}
	raw, _ := json.Marshal(p)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

type trustFile struct {
	Workspaces map[string]map[string]TrustStatus `json:"workspaces"`
}

// Store 统一管理用户钩子文件（hooks.json）、项目钩子安全读取（.plume/config.json）与工作树独立信任存储（hook-trust.json）。
type Store struct {
	userHooksPath string
	trustPath     string
	mu            sync.Mutex
}

// NewStore 在指定数据目录下创建钩子配置与信任存储。
func NewStore(dataDir string) *Store {
	clean := filepath.Clean(strings.TrimSpace(dataDir))
	return &Store{
		userHooksPath: filepath.Join(clean, "hooks.json"),
		trustPath:     filepath.Join(clean, "hook-trust.json"),
	}
}

// UserHooksPath 返回用户全局钩子配置文件路径。
func (s *Store) UserHooksPath() string { return s.userHooksPath }

// TrustPath 返回项目钩子工作树独立信任记录文件路径。
func (s *Store) TrustPath() string { return s.trustPath }

// Approve 将指定内容指纹标记为该工作目录/工作树（独立路径键）的已信任项目钩子。
func (s *Store) Approve(workspaceDir, fingerprint string) error {
	return s.setTrust(workspaceDir, fingerprint, TrustApproved)
}

// Reject 将指定内容指纹标记为该工作目录/工作树的已拒绝状态（不执行）。
func (s *Store) Reject(workspaceDir, fingerprint string) error {
	return s.setTrust(workspaceDir, fingerprint, TrustRejected)
}

// Revoke 撤回指定指纹的信任或拒绝记录，使其回到待审核（Pending）状态。
func (s *Store) Revoke(workspaceDir, fingerprint string) error {
	return s.setTrust(workspaceDir, fingerprint, TrustPending)
}

// TrustStatusOf 查询某条项目钩子指纹在指定工作目录/工作树下的信任状态（绝不跨 worktree 共享）。
func (s *Store) TrustStatusOf(workspaceDir, fingerprint string) (TrustStatus, error) {
	key := canonicalWorkspaceKey(workspaceDir)
	if key == "" || strings.TrimSpace(fingerprint) == "" {
		return TrustPending, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tf, err := s.readTrustLocked()
	if err != nil {
		return TrustPending, err
	}
	if wsMap, ok := tf.Workspaces[key]; ok {
		if st, exists := wsMap[fingerprint]; exists {
			return st, nil
		}
	}
	return TrustPending, nil
}

// InspectWorkspace 读取并按当前工作目录/工作树的独立信任记录，将全部项目钩子分类为 Trusted / Pending / Rejected。
func (s *Store) InspectWorkspace(workspaceDir string) WorkspaceInspection {
	insp := WorkspaceInspection{WorkspaceDir: canonicalWorkspaceKey(workspaceDir)}
	set, cfgPath, err := LoadProjectHooks(workspaceDir)
	insp.ConfigPath = cfgPath
	if err != nil {
		insp.LoadError = err.Error()
		return insp
	}

	s.mu.Lock()
	tf, terr := s.readTrustLocked()
	s.mu.Unlock()
	if terr != nil {
		insp.LoadError = terr.Error()
		return insp
	}
	wsMap := tf.Workspaces[insp.WorkspaceDir]

	for _, ev := range AllEvents {
		for _, grp := range set.Events[ev] {
			for _, def := range grp.Hooks {
				fp := Fingerprint(ev, grp.Matcher, def)
				st := TrustPending
				if wsMap != nil {
					if saved, ok := wsMap[fp]; ok {
						st = saved
					}
				}
				item := ResolvedHook{
					Scope:       ScopeProject,
					Event:       ev,
					Matcher:     grp.Matcher,
					Fingerprint: fp,
					Trust:       st,
					Definition:  def,
				}
				switch st {
				case TrustApproved:
					insp.Trusted = append(insp.Trusted, item)
				case TrustRejected:
					insp.Rejected = append(insp.Rejected, item)
				default:
					insp.Pending = append(insp.Pending, item)
				}
			}
		}
	}
	return insp
}

func (s *Store) setTrust(workspaceDir, fingerprint string, status TrustStatus) error {
	key := canonicalWorkspaceKey(workspaceDir)
	fp := strings.TrimSpace(fingerprint)
	if key == "" || fp == "" {
		return errors.New("hooks: workspaceDir and fingerprint are required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	tf, err := s.readTrustLocked()
	if err != nil {
		return err
	}
	if tf.Workspaces == nil {
		tf.Workspaces = map[string]map[string]TrustStatus{}
	}
	if status == TrustPending {
		if wsMap, ok := tf.Workspaces[key]; ok {
			delete(wsMap, fp)
			if len(wsMap) == 0 {
				delete(tf.Workspaces, key)
			}
		}
	} else {
		wsMap := tf.Workspaces[key]
		if wsMap == nil {
			wsMap = map[string]TrustStatus{}
			tf.Workspaces[key] = wsMap
		}
		wsMap[fp] = status
	}
	return writeJSONAtomic(s.trustPath, tf, 0o600)
}

func (s *Store) readTrustLocked() (trustFile, error) {
	raw, err := os.ReadFile(s.trustPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return trustFile{Workspaces: map[string]map[string]TrustStatus{}}, nil
		}
		return trustFile{}, fmt.Errorf("hooks: read trust file: %w", err)
	}
	var tf trustFile
	if err := json.Unmarshal(raw, &tf); err != nil {
		return trustFile{}, fmt.Errorf("hooks: parse trust file: %w", err)
	}
	if tf.Workspaces == nil {
		tf.Workspaces = map[string]map[string]TrustStatus{}
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		tf.Workspaces = normalizeTrustWorkspaceKeys(tf.Workspaces, runtime.GOOS)
	}
	return tf, nil
}

// normalizeTrustWorkspaceKeys 在大小写不敏感平台上折叠历史键名，冲突时以更严状态优先（Rejected > Pending > Approved）。
func normalizeTrustWorkspaceKeys(raw map[string]map[string]TrustStatus, goos string) map[string]map[string]TrustStatus {
	out := make(map[string]map[string]TrustStatus, len(raw))
	for k, fps := range raw {
		folded := foldWorkspaceKeyForOS(k, goos)
		dst := out[folded]
		if dst == nil {
			dst = make(map[string]TrustStatus, len(fps))
			out[folded] = dst
		}
		for fp, st := range fps {
			if cur, exists := dst[fp]; exists {
				dst[fp] = stricterTrustStatus(cur, st)
			} else {
				dst[fp] = st
			}
		}
	}
	return out
}

func stricterTrustStatus(a, b TrustStatus) TrustStatus {
	if a == TrustRejected || b == TrustRejected {
		return TrustRejected
	}
	if a == TrustPending || b == TrustPending {
		return TrustPending
	}
	return a
}

// canonicalWorkspaceKey 规范化单个工作目录/工作树路径（保留各 worktree 独立路径，绝不折叠到主仓库）。
// 在 darwin/windows 大小写不敏感文件系统上折叠为小写，防止路径大小写变体绕过 Rejected 拒绝状态。
func canonicalWorkspaceKey(workspaceDir string) string {
	trimmed := strings.TrimSpace(workspaceDir)
	if trimmed == "" {
		return ""
	}
	return foldWorkspaceKeyForOS(workspace.Canonical(trimmed), runtime.GOOS)
}

func foldWorkspaceKeyForOS(canon, goos string) string {
	if goos == "darwin" || goos == "windows" {
		return strings.ToLower(canon)
	}
	return canon
}

func writeJSONAtomic(path string, v any, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	payload, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	payload = append(payload, '\n')
	var randBuf [6]byte
	if _, err := rand.Read(randBuf[:]); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%d.%s.tmp", path, os.Getpid(), hex.EncodeToString(randBuf[:]))
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	closed := false
	defer func() {
		if !closed {
			_ = f.Close()
		}
		_ = os.Remove(tmp)
	}()
	if err := f.Chmod(mode); err != nil && runtime.GOOS != "windows" {
		return err
	}
	if _, err := f.Write(payload); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	closed = true
	return renameFileWithRetry(tmp, path)
}

func renameFileWithRetry(src, dst string) error {
	attempts := 1
	if runtime.GOOS == "windows" {
		attempts = 8
	}
	var lastErr error
	for i := range attempts {
		if err := os.Rename(src, dst); err == nil {
			return nil
		} else {
			lastErr = err
		}
		if i+1 < attempts {
			time.Sleep(time.Duration(i+1) * 20 * time.Millisecond)
		}
	}
	return lastErr
}
