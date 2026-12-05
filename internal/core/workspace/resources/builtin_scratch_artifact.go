// builtin_scratch_artifact.go 实现内置 scratch://（全局唯一可写）与 artifact://（单会话溢出产物只读）处理器。
package resources

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"plume/internal/core/workspace"
	"plume/internal/core/workspace/scratch"
)

type scratchHandler struct {
	mgr *scratch.Manager
}

// NewScratchHandler 创建内置 scratch:// 处理器（全局唯一可写协议，写前严格完成字面+软链双检再建目录）。
func NewScratchHandler(mgr *scratch.Manager) Handler {
	return &scratchHandler{mgr: mgr}
}

func (h *scratchHandler) Scheme() string      { return SchemeScratch }
func (h *scratchHandler) Description() string { return "当前会话的临时工作区（可读写）" }
func (h *scratchHandler) Writable() bool      { return h.mgr != nil }

func (h *scratchHandler) List(_ context.Context, scope Scope) ([]Entry, error) {
	if h.mgr == nil || scope.SessionID == "" {
		return nil, nil
	}
	dir, err := h.mgr.SessionDir(scope.SessionID)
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
		return nil, scratch.ErrPathEscape
	}
	items, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(items))
	for _, item := range items {
		// 仅列会话根下的普通文件，跳过子目录（如 spill/、plans/）与符号链接。
		if item.IsDir() || item.Type()&os.ModeSymlink != 0 {
			continue
		}
		if !item.Type().IsRegular() {
			continue
		}
		names = append(names, item.Name())
	}
	sort.Strings(names)
	out := make([]Entry, 0, len(names))
	for _, name := range names {
		out = append(out, Entry{Value: SchemeScratch + "://" + name})
	}
	return out, nil
}

func (h *scratchHandler) Locate(_ context.Context, parsed ParsedURL, scope Scope) (string, error) {
	if h.mgr == nil {
		return "", ErrNotFound
	}
	return h.mgr.ResolveSafePath(scope.SessionID, parsed.Path)
}

// LocateRoot 返回当前会话 scratch:// 根目录的真实磁盘路径，供 glob/grep 检索整个临时目录树。
func (h *scratchHandler) LocateRoot(scope Scope) (string, error) {
	if h.mgr != nil && strings.TrimSpace(scope.SessionID) != "" {
		return h.mgr.SessionDir(scope.SessionID)
	}
	if dir := strings.TrimSpace(scope.ScratchDir); dir != "" {
		return dir, nil
	}
	return "", ErrNotFound
}

func (h *scratchHandler) Resolve(_ context.Context, parsed ParsedURL, scope Scope) (Resource, error) {
	if h.mgr == nil {
		return Resource{}, ErrNotFound
	}
	target, err := h.mgr.ResolveSafePath(scope.SessionID, parsed.Path)
	if err != nil {
		return Resource{}, err
	}
	info, err := os.Lstat(target)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Resource{}, fmt.Errorf("%w: %s", ErrNotFound, parsed.Raw)
		}
		return Resource{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return Resource{}, scratch.ErrPathEscape
	}
	if info.IsDir() || !info.Mode().IsRegular() {
		return Resource{}, fmt.Errorf("%w: target is not a regular file", ErrInvalidURL)
	}
	data, err := os.ReadFile(target)
	if err != nil {
		return Resource{}, err
	}
	return Resource{
		URL:         SchemeScratch + "://" + parsed.Path,
		Content:     string(data),
		ContentType: "text/plain",
		Label:       parsed.Path,
	}, nil
}

func (h *scratchHandler) Write(_ context.Context, parsed ParsedURL, content string, scope Scope) error {
	if h.mgr == nil {
		return ErrReadOnly
	}
	// 严守先验后建原则：在创建任何目录之前，先通过字面+软链（含悬空软链）双重边界校验。
	target, err := h.mgr.ResolveSafePath(scope.SessionID, parsed.Path)
	if err != nil {
		return err
	}
	sessionDir, err := h.mgr.EnsureSessionDir(scope.SessionID)
	if err != nil {
		return err
	}
	parent := filepath.Dir(target)
	if !workspace.WithinOrIs(sessionDir, parent) {
		return scratch.ErrPathEscape
	}
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return fmt.Errorf("resources: create scratch parent dir: %w", err)
	}
	// 建目录后再复核目标节点并非软链且依然落在会话目录内。
	if info, serr := os.Lstat(target); serr == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return scratch.ErrPathEscape
		}
		if info.IsDir() {
			return fmt.Errorf("%w: cannot overwrite directory", ErrInvalidURL)
		}
	} else if !errors.Is(serr, os.ErrNotExist) {
		return serr
	}
	if !workspace.WithinOrIs(sessionDir, target) {
		return scratch.ErrPathEscape
	}
	return writeScratchAtomic(target, []byte(content))
}

func writeScratchAtomic(target string, data []byte) error {
	dir := filepath.Dir(target)
	var suffix [6]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return err
	}
	tmp := filepath.Join(dir, fmt.Sprintf(".%s.%s.tmp", filepath.Base(target), hex.EncodeToString(suffix[:])))
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	attempts := 1
	if runtime.GOOS == "windows" {
		attempts = 8
	}
	var lastErr error
	for i := 0; i < attempts; i++ {
		if err := os.Rename(tmp, target); err == nil {
			return nil
		} else {
			lastErr = err
		}
		if i+1 < attempts {
			time.Sleep(time.Duration(10*(i+1)) * time.Millisecond)
		}
	}
	_ = os.Remove(tmp)
	return lastErr
}

type artifactHandler struct {
	store *scratch.ArtifactStore
}

// NewArtifactHandler 创建内置 artifact:// 只读处理器，按当前会话严格隔离溢出产物。
func NewArtifactHandler(store *scratch.ArtifactStore) Handler {
	return &artifactHandler{store: store}
}

func (h *artifactHandler) Scheme() string      { return SchemeArtifact }
func (h *artifactHandler) Description() string { return "当前会话的溢出工具输出产物" }
func (h *artifactHandler) Writable() bool      { return false }

func (h *artifactHandler) Write(context.Context, ParsedURL, string, Scope) error {
	return ErrReadOnly
}

func (h *artifactHandler) List(_ context.Context, scope Scope) ([]Entry, error) {
	if h.store == nil || scope.SessionID == "" {
		return nil, nil
	}
	metas, err := h.store.List(scope.SessionID)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(metas))
	for _, m := range metas {
		tool := m.Tool
		if tool == "" {
			tool = "tool"
		}
		out = append(out, Entry{
			Value:       SchemeArtifact + "://" + m.ID,
			Description: fmt.Sprintf("%s (%d 字符)", tool, m.Characters),
		})
	}
	return out, nil
}

func (h *artifactHandler) Locate(_ context.Context, parsed ParsedURL, scope Scope) (string, error) {
	if h.store == nil || scope.SessionID == "" {
		return "", ErrNotFound
	}
	if len(parsed.Segments) != 1 || parsed.Path != parsed.Segments[0] || !scratch.IsValidArtifactID(parsed.Path) {
		return "", fmt.Errorf("%w: %s", ErrInvalidURL, parsed.Path)
	}
	art, err := h.store.Get(scope.SessionID, parsed.Path)
	if err != nil {
		if errors.Is(err, scratch.ErrArtifactNotFound) {
			return "", fmt.Errorf("%w: %s", ErrNotFound, parsed.Raw)
		}
		return "", err
	}
	return art.Path, nil
}

func (h *artifactHandler) Resolve(_ context.Context, parsed ParsedURL, scope Scope) (Resource, error) {
	if h.store == nil || scope.SessionID == "" {
		return Resource{}, ErrNotFound
	}
	if len(parsed.Segments) != 1 || parsed.Path != parsed.Segments[0] || !scratch.IsValidArtifactID(parsed.Path) {
		return Resource{}, fmt.Errorf("%w: %s", ErrInvalidURL, parsed.Path)
	}
	art, err := h.store.Get(scope.SessionID, parsed.Path)
	if err != nil {
		if errors.Is(err, scratch.ErrArtifactNotFound) {
			return Resource{}, fmt.Errorf("%w: %s", ErrNotFound, parsed.Raw)
		}
		return Resource{}, err
	}
	return Resource{
		URL:         SchemeArtifact + "://" + art.ID,
		Content:     art.Content,
		ContentType: "text/plain",
		Origin:      OriginArtifact(art.Tool),
	}, nil
}
