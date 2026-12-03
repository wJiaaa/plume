// artifacts.go 实现会话溢出产物（spill/<id>.txt + <id>.json）的内容寻址落盘、去重刷新与 30 份淘汰机制。
package scratch

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

var artifactIDPattern = regexp.MustCompile(`^a[0-9a-f]{12}$`)

// ArtifactMeta 描述单个溢出产物的元数据，与旧版 spill/<id>.json 字段保持一致。
type ArtifactMeta struct {
	ID         string `json:"-"`
	Tool       string `json:"tool"`
	Characters int    `json:"characters"`
	At         int64  `json:"at"`
}

// Artifact 表示从 spill/ 读取出的完整溢出产物（含正文与路径）。
type Artifact struct {
	ArtifactMeta
	Content string
	Path    string
}

// ArtifactStore 管理各会话 spill/ 下的超长工具输出溢出产物。
type ArtifactStore struct {
	mgr          *Manager
	maxArtifacts int
	mu           sync.Mutex
}

// NewArtifactStore 创建绑定到 mgr 的溢出产物存储，默认每会话上限 MaxArtifacts（30）。
func NewArtifactStore(mgr *Manager) *ArtifactStore {
	return &ArtifactStore{
		mgr:          mgr,
		maxArtifacts: MaxArtifacts,
	}
}

// ArtifactID 按旧版确定性规则生成产物 ID：a + sha256(tool + "\x00" + content) 前 12 位小写十六进制。
func ArtifactID(tool, content string) string {
	h := sha256.New()
	_, _ = h.Write([]byte(tool))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(content))
	return "a" + hex.EncodeToString(h.Sum(nil))[:12]
}

// IsValidArtifactID 校验产物 ID 是否严格符合 ^a[0-9a-f]{12}$ 规范。
func IsValidArtifactID(id string) bool {
	return artifactIDPattern.MatchString(id)
}

// Keep 将超长工具输出按内容寻址写入当前会话 spill/ 目录。
// 相同 tool+content 重复落盘仅刷新时间戳，不重写正文；超出每会话上限时按 .txt mtime 淘汰最旧条目。
func (s *ArtifactStore) Keep(sessionID, tool, content string) (ArtifactMeta, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	dir, err := s.mgr.EnsureSubdir(sessionID, SubdirSpill)
	if err != nil {
		return ArtifactMeta{}, err
	}
	id := ArtifactID(tool, content)
	txtPath := filepath.Join(dir, id+".txt")
	metaPath := filepath.Join(dir, id+".json")
	if err := ensureNotEscapingSymlink(txtPath); err != nil {
		return ArtifactMeta{}, err
	}
	if err := ensureNotEscapingSymlink(metaPath); err != nil {
		return ArtifactMeta{}, err
	}

	now := time.Now()
	meta := ArtifactMeta{
		ID:         id,
		Tool:       tool,
		Characters: utf8.RuneCountInString(content),
		At:         now.UnixMilli(),
	}

	info, statErr := os.Lstat(txtPath)
	switch {
	case statErr == nil:
		if !info.Mode().IsRegular() {
			return ArtifactMeta{}, fmt.Errorf("%w: artifact body is not a regular file", ErrInvalidPath)
		}
		if err := os.Chtimes(txtPath, now, now); err != nil {
			return ArtifactMeta{}, fmt.Errorf("scratch: refresh artifact mtime: %w", err)
		}
	case errors.Is(statErr, os.ErrNotExist):
		if err := writeFileAtomic(txtPath, []byte(content), 0o600); err != nil {
			return ArtifactMeta{}, fmt.Errorf("scratch: write artifact body: %w", err)
		}
	default:
		return ArtifactMeta{}, fmt.Errorf("scratch: stat artifact body: %w", statErr)
	}

	rawMeta, err := json.Marshal(meta)
	if err != nil {
		return ArtifactMeta{}, fmt.Errorf("scratch: marshal artifact meta: %w", err)
	}
	if err := writeFileAtomic(metaPath, rawMeta, 0o600); err != nil {
		return ArtifactMeta{}, fmt.Errorf("scratch: write artifact meta: %w", err)
	}

	if err := s.trimLocked(dir, id); err != nil {
		return ArtifactMeta{}, err
	}
	return meta, nil
}

// Get 读取指定会话下的单个溢出产物，跨会话严格隔离且严格校验产物 ID。
func (s *ArtifactStore) Get(sessionID, id string) (Artifact, error) {
	if !IsValidArtifactID(id) {
		return Artifact{}, fmt.Errorf("%w: %q", ErrInvalidArtifactID, id)
	}
	if err := validateSessionID(sessionID); err != nil {
		return Artifact{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	txtPath, err := s.mgr.ResolveSafePath(sessionID, filepath.ToSlash(filepath.Join(SubdirSpill, id+".txt")))
	if err != nil {
		return Artifact{}, err
	}
	if err := ensureNotEscapingSymlink(txtPath); err != nil {
		return Artifact{}, err
	}
	body, err := os.ReadFile(txtPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Artifact{}, fmt.Errorf("%w: %s", ErrArtifactNotFound, id)
		}
		return Artifact{}, fmt.Errorf("scratch: read artifact body: %w", err)
	}

	content := string(body)
	meta := s.readMetaOrFallback(filepath.Dir(txtPath), id, txtPath, utf8.RuneCountInString(content))
	return Artifact{
		ArtifactMeta: meta,
		Content:      content,
		Path:         txtPath,
	}, nil
}

// List 列举当前会话 spill/ 下全部有效溢出产物，按时间戳 At 降序返回。
func (s *ArtifactStore) List(sessionID string) ([]ArtifactMeta, error) {
	if err := validateSessionID(sessionID); err != nil {
		return nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	dir, err := s.mgr.ResolveSafePath(sessionID, SubdirSpill)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, ErrPathEscape
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("scratch: list artifacts: %w", err)
	}

	out := make([]ArtifactMeta, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".txt") {
			continue
		}
		id := strings.TrimSuffix(name, ".txt")
		if !IsValidArtifactID(id) {
			continue
		}
		txtPath := filepath.Join(dir, name)
		if err := ensureNotEscapingSymlink(txtPath); err != nil {
			continue
		}
		out = append(out, s.readMetaOrFallback(dir, id, txtPath, -1))
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].At != out[j].At {
			return out[i].At > out[j].At
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// Forget 同步清空指定会话的 spill/ 目录；若根目录或会话目录本身为符号链接则直接拒绝，绝不穿透删除外部文件。
func (s *ArtifactStore) Forget(sessionID string) error {
	if err := validateSessionID(sessionID); err != nil {
		return err
	}
	if s.mgr == nil || s.mgr.root == "" {
		return ErrInvalidPath
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if err := ensureNotEscapingSymlink(s.mgr.root); err != nil {
		return err
	}
	sessionDir := filepath.Join(s.mgr.root, sessionID)
	sInfo, err := os.Lstat(sessionDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if sInfo.Mode()&os.ModeSymlink != 0 {
		return ErrPathEscape
	}
	spillDir := filepath.Join(sessionDir, SubdirSpill)
	if err := removeSafeChild(sessionDir, spillDir); err != nil {
		return err
	}
	return nil
}

func (s *ArtifactStore) readMetaOrFallback(dir, id, txtPath string, knownChars int) ArtifactMeta {
	metaPath := filepath.Join(dir, id+".json")
	if err := ensureNotEscapingSymlink(metaPath); err == nil {
		if raw, rerr := os.ReadFile(metaPath); rerr == nil {
			var parsed ArtifactMeta
			if json.Unmarshal(raw, &parsed) == nil {
				parsed.ID = id
				if parsed.Characters <= 0 && knownChars >= 0 {
					parsed.Characters = knownChars
				}
				if parsed.At == 0 {
					if info, serr := os.Stat(txtPath); serr == nil {
						parsed.At = info.ModTime().UnixMilli()
					}
				}
				return parsed
			}
		}
	}
	meta := ArtifactMeta{ID: id, Tool: "tool"}
	if knownChars >= 0 {
		meta.Characters = knownChars
	} else if raw, rerr := os.ReadFile(txtPath); rerr == nil {
		meta.Characters = utf8.RuneCount(raw)
	}
	if info, serr := os.Stat(txtPath); serr == nil {
		meta.At = info.ModTime().UnixMilli()
	}
	return meta
}

type spillEntry struct {
	id      string
	mtimeNs int64
}

func (s *ArtifactStore) trimLocked(dir, keepID string) error {
	limit := s.maxArtifacts
	if limit <= 0 {
		limit = MaxArtifacts
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("scratch: scan spill for trim: %w", err)
	}
	items := make([]spillEntry, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".txt") {
			continue
		}
		id := strings.TrimSuffix(name, ".txt")
		if !IsValidArtifactID(id) {
			continue
		}
		info, ierr := entry.Info()
		if ierr != nil {
			continue
		}
		items = append(items, spillEntry{
			id:      id,
			mtimeNs: info.ModTime().UnixNano(),
		})
	}
	if len(items) <= limit {
		return nil
	}
	sort.Slice(items, func(i, j int) bool {
		// 低精度时间戳文件系统下保证刚写入的 keepID 恒定排在最前，绝不被当场淘汰。
		if items[i].id == keepID && items[j].id != keepID {
			return true
		}
		if items[j].id == keepID && items[i].id != keepID {
			return false
		}
		if items[i].mtimeNs != items[j].mtimeNs {
			return items[i].mtimeNs > items[j].mtimeNs
		}
		return items[i].id > items[j].id
	})
	var errs []error
	for _, old := range items[limit:] {
		for _, ext := range []string{".txt", ".json"} {
			p := filepath.Join(dir, old.id+ext)
			if rerr := os.Remove(p); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
				errs = append(errs, rerr)
			}
		}
	}
	return errors.Join(errs...)
}

func writeFileAtomic(target string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(target)
	var suffix [6]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return err
	}
	tmpPath := filepath.Join(dir, fmt.Sprintf(".%s.%s.tmp", filepath.Base(target), hex.EncodeToString(suffix[:])))
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := renameWithRetry(tmpPath, target); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func renameWithRetry(src, dst string) error {
	attempts := 1
	if runtime.GOOS == "windows" {
		attempts = 8
	}
	var lastErr error
	for i := 0; i < attempts; i++ {
		if err := os.Rename(src, dst); err == nil {
			return nil
		} else {
			lastErr = err
		}
		if i+1 < attempts {
			time.Sleep(time.Duration(10*(i+1)) * time.Millisecond)
		}
	}
	return lastErr
}
