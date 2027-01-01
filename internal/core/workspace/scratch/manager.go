// manager.go 实现会话临时区目录管理、四类子目录写入、双重软链边界校验与孤儿目录回收。
package scratch

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"plume/internal/core/workspace"
	"plume/internal/infra/storage/atomicfile"
)

var validExtPattern = regexp.MustCompile(`^[a-z0-9]{1,10}$`)

// Manager 负责管理 <dataDir>/scratch/ 下的全会话临时区目录与生命周期。
type Manager struct {
	root      string
	artifacts *ArtifactStore
}

// NewManager 以应用数据根目录 dataDir 创建临时区管理器（根目录为 <dataDir>/scratch）。
func NewManager(dataDir string) *Manager {
	root := ""
	if strings.TrimSpace(dataDir) != "" {
		root = filepath.Join(dataDir, "scratch")
	}
	m := &Manager{root: root}
	m.artifacts = NewArtifactStore(m)
	return m
}

// Root 返回所有会话临时区的根目录路径（<dataDir>/scratch）。
func (m *Manager) Root() string {
	return m.root
}

// Artifacts 返回绑定到当前管理器的溢出产物存储实例。
func (m *Manager) Artifacts() *ArtifactStore {
	return m.artifacts
}

// SessionDir 返回指定会话的临时区根目录路径（惰性计算，不创建磁盘目录）。
func (m *Manager) SessionDir(sessionID string) (string, error) {
	if m.root == "" {
		return "", ErrInvalidPath
	}
	if err := validateSessionID(sessionID); err != nil {
		return "", err
	}
	if err := ensureNotEscapingSymlink(m.root); err != nil {
		return "", err
	}
	dir := filepath.Join(m.root, sessionID)
	if err := ensureNotEscapingSymlink(dir); err != nil {
		return "", err
	}
	if !workspace.WithinOrIs(m.root, dir) {
		return "", ErrPathEscape
	}
	return dir, nil
}

// EnsureSessionDir 校验会话 ID 并在磁盘上惰性创建 <dataDir>/scratch/<sessionID>（权限 0700）。
func (m *Manager) EnsureSessionDir(sessionID string) (string, error) {
	dir, err := m.SessionDir(sessionID)
	if err != nil {
		return "", err
	}
	if err := ensureRootDir(m.root); err != nil {
		return "", err
	}
	if err := ensureNotEscapingSymlink(dir); err != nil {
		return "", err
	}
	if !workspace.WithinOrIs(m.root, dir) {
		return "", ErrPathEscape
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("scratch: create session dir: %w", err)
	}
	return dir, nil
}

// EnsureSubdir 创建并返回会话临时区内的标准子目录（仅允许 spill、tool-output、plans、mcp-images）。
func (m *Manager) EnsureSubdir(sessionID, sub string) (string, error) {
	if !isAllowedSubdir(sub) {
		return "", fmt.Errorf("%w: %q", ErrInvalidPath, sub)
	}
	target, err := m.ResolveSafePath(sessionID, sub)
	if err != nil {
		return "", err
	}
	if err := ensureRootDir(m.root); err != nil {
		return "", err
	}
	if err := os.MkdirAll(target, 0o700); err != nil {
		return "", fmt.Errorf("scratch: create subdir %s: %w", sub, err)
	}
	return target, nil
}

// ResolveSafePath 对会话临时区内的相对路径执行字面边界与符号链接（含悬空软链）双重校验。
// 调用方在落盘或 MkdirAll 前必须先调用本方法，防止通过相对穿越或软链逃逸会话边界。
func (m *Manager) ResolveSafePath(sessionID, rel string) (string, error) {
	sessionDir, err := m.SessionDir(sessionID)
	if err != nil {
		return "", err
	}
	cleanRel, err := sanitizeRelativePath(rel)
	if err != nil {
		return "", err
	}

	// 第一层：字面边界校验（不依赖文件系统状态，提前拦截 .. 穿越与指向根目录自身）。
	literal := filepath.Join(sessionDir, filepath.FromSlash(cleanRel))
	relBack, err := filepath.Rel(sessionDir, literal)
	if err != nil || relBack == "." || relBack == ".." ||
		strings.HasPrefix(relBack, ".."+string(filepath.Separator)) || filepath.IsAbs(relBack) {
		return "", ErrPathEscape
	}

	// 第二层：保留原始路径段顺序进行软链与悬空软链解析，防 symlink/../escape 绕过。
	rawJoined := joinRaw(sessionDir, filepath.FromSlash(strings.ReplaceAll(rel, "\\", "/")))
	if !workspace.WithinOrIs(sessionDir, rawJoined) {
		return "", ErrPathEscape
	}
	canonSession := workspace.Canonical(sessionDir)
	canonTarget := workspace.Canonical(rawJoined)
	if samePathCaseAware(canonSession, canonTarget) {
		return "", ErrInvalidPath
	}
	if !workspace.WithinOrIs(m.root, canonTarget) {
		return "", ErrPathEscape
	}
	return canonTarget, nil
}

// CreateToolOutputLog 在 tool-output/ 下以 O_CREATE|O_EXCL 和 0600 权限独占创建 <uuid>.log。
func (m *Manager) CreateToolOutputLog(sessionID string) (string, *os.File, error) {
	dir, err := m.EnsureSubdir(sessionID, SubdirToolOutput)
	if err != nil {
		return "", nil, err
	}
	for i := 0; i < 4; i++ {
		id, err := workspace.NewUUIDv4()
		if err != nil {
			return "", nil, fmt.Errorf("scratch: generate log uuid: %w", err)
		}
		target := filepath.Join(dir, id+".log")
		f, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			return target, f, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return "", nil, fmt.Errorf("scratch: create tool output log: %w", err)
		}
	}
	return "", nil, errors.New("scratch: failed to allocate unique tool output log")
}

// PlanPath 计算会话计划文档的规范落盘路径（plans/plan-YYYYMMDD-HHMMSS.md），不主动创建目录。
func (m *Manager) PlanPath(sessionID string, now time.Time) (string, error) {
	if now.IsZero() {
		now = time.Now()
	}
	name := "plan-" + now.Format("20060102-150405") + ".md"
	return m.ResolveSafePath(sessionID, filepath.ToSlash(filepath.Join(SubdirPlans, name)))
}

// SaveMCPImage 将 MCP 图片二进制按内容 SHA-1 落盘至 mcp-images/<sha1>.<ext>（权限 0600，原子写入）。
func (m *Manager) SaveMCPImage(sessionID, ext string, data []byte) (string, error) {
	cleanExt := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ext), "."))
	if cleanExt == "" {
		cleanExt = "bin"
	}
	if !validExtPattern.MatchString(cleanExt) {
		return "", fmt.Errorf("%w: invalid image ext %q", ErrInvalidPath, ext)
	}
	dir, err := m.EnsureSubdir(sessionID, SubdirMCPImages)
	if err != nil {
		return "", err
	}
	sum := sha1.Sum(data)
	target := filepath.Join(dir, hex.EncodeToString(sum[:])+"."+cleanExt)
	if err := ensureNotEscapingSymlink(target); err != nil {
		return "", err
	}
	if err := atomicfile.WriteFile(target, data, 0o600); err != nil {
		return "", fmt.Errorf("scratch: save mcp image: %w", err)
	}
	return target, nil
}

// ForgetSession 同步清空指定会话的溢出产物并删除整个会话临时区目录。
// 若根目录或会话目录本身为符号链接，绝不跟随删除外部 spill/ 或外部目录。
func (m *Manager) ForgetSession(sessionID string) error {
	if err := validateSessionID(sessionID); err != nil {
		return err
	}
	if m.root == "" {
		return ErrInvalidPath
	}
	if err := ensureNotEscapingSymlink(m.root); err != nil {
		return err
	}
	dir := filepath.Join(m.root, sessionID)
	info, err := os.Lstat(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		// 仅移除符号链接自身，严禁进入 m.artifacts.Forget 穿透删除外部 spill/。
		return os.Remove(dir)
	}
	if !workspace.WithinOrIs(m.root, dir) || samePathCaseAware(workspace.Canonical(m.root), workspace.Canonical(dir)) {
		return ErrPathEscape
	}
	var errs []error
	if err := m.artifacts.Forget(sessionID); err != nil {
		errs = append(errs, err)
	}
	if err := os.RemoveAll(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// PruneOrphans 先防根软链并快照 <dataDir>/scratch/ 下的既有目录名，再通过 filterAlive 查询其中仍存活的会话 ID，
// 仅清理快照内非存活项并走 removeSafeChild，避免先查库后扫盘的 TOCTOU 误删窗口；空目录时零回调直接返回。
func (m *Manager) PruneOrphans(filterAlive func(ids []string) (map[string]struct{}, error)) ([]string, error) {
	if m == nil || m.root == "" {
		return nil, nil
	}
	if filterAlive == nil {
		return nil, fmt.Errorf("%w: filterAlive callback is required", ErrInvalidPath)
	}
	info, err := os.Lstat(m.root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("scratch: stat root: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, ErrPathEscape
	}
	entries, err := os.ReadDir(m.root)
	if err != nil {
		return nil, fmt.Errorf("scratch: read root: %w", err)
	}
	if len(entries) == 0 {
		return nil, nil
	}
	snapshot := make([]string, 0, len(entries))
	for _, entry := range entries {
		if name := entry.Name(); name != "" {
			snapshot = append(snapshot, name)
		}
	}
	if len(snapshot) == 0 {
		return nil, nil
	}
	alive, err := filterAlive(snapshot)
	if err != nil {
		return nil, fmt.Errorf("scratch: query alive sessions: %w", err)
	}
	var removed []string
	var errs []error
	for _, name := range snapshot {
		if _, ok := alive[name]; ok {
			continue
		}
		child := filepath.Join(m.root, name)
		if err := removeSafeChild(m.root, child); err != nil {
			errs = append(errs, fmt.Errorf("prune %s: %w", name, err))
			continue
		}
		removed = append(removed, name)
	}
	sort.Strings(removed)
	return removed, errors.Join(errs...)
}
