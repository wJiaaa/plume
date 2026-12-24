// builtin_scratch_artifact.go 实现内置 scratch://（全局唯一可写）与 artifact://（单会话溢出产物只读）处理器。
package resources

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"plume/internal/core/workspace"
	"plume/internal/core/workspace/scratch"
	"plume/internal/infra/storage/atomicfile"
)

type scratchHandler struct {
	mgr *scratch.Manager
}

// NewScratchHandler 创建内置 scratch:// 处理器（全局唯一可写协议，写前严格完成字面+软链双检再建目录）。
func NewScratchHandler(mgr *scratch.Manager) Handler {
	return &scratchHandler{mgr: mgr}
}

// Scheme 返回 scratch:// 协议名。
func (h *scratchHandler) Scheme() string { return SchemeScratch }

// Description 返回临时工作区协议的中文功能说明。
func (h *scratchHandler) Description() string { return "当前会话的临时工作区（可读写）" }

// Writable 报告当前是否已绑定可用临时区管理器并允许写入。
func (h *scratchHandler) Writable() bool { return h.mgr != nil }

// List 枚举当前会话临时工作区下的全部可见文件条目。
func (h *scratchHandler) List(ctx context.Context, scope Scope) ([]Entry, error) {
	scope, err := authorizeHandlerSessionScope(ctx, SchemeScratch, scope)
	if err != nil {
		return nil, err
	}
	if h.mgr == nil {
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

// Locate 将 scratch:// 路径经安全边界校验后映射为宿主机绝对路径。
func (h *scratchHandler) Locate(ctx context.Context, parsed ParsedURL, scope Scope) (string, error) {
	scope, err := authorizeHandlerSessionScope(ctx, SchemeScratch, scope)
	if err != nil {
		return "", err
	}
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

// Resolve 读取指定 scratch:// 资源的文本内容与元信息，并在读盘前强制施加单次读取体积硬上限。
func (h *scratchHandler) Resolve(ctx context.Context, parsed ParsedURL, scope Scope) (Resource, error) {
	scope, err := authorizeHandlerSessionScope(ctx, SchemeScratch, scope)
	if err != nil {
		return Resource{}, err
	}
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
	maxBytes := effectiveMaxReadBytes(ctx)
	if info.Size() > int64(maxBytes) {
		return Resource{}, fmt.Errorf("%w: %s (%d > %d bytes)", ErrSizeLimitExceeded, parsed.Raw, info.Size(), maxBytes)
	}
	f, err := os.Open(target)
	if err != nil {
		return Resource{}, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, int64(maxBytes)+1))
	if err != nil {
		return Resource{}, err
	}
	if len(data) > maxBytes {
		return Resource{}, fmt.Errorf("%w: %s (> %d bytes)", ErrSizeLimitExceeded, parsed.Raw, maxBytes)
	}
	return Resource{
		URL:         SchemeScratch + "://" + parsed.Path,
		Content:     string(data),
		ContentType: "text/plain",
		Label:       parsed.Path,
	}, nil
}

// Write 先校验会话身份、路径与软链边界再将内容原子写入当前会话临时工作区。
func (h *scratchHandler) Write(ctx context.Context, parsed ParsedURL, content string, scope Scope) error {
	scope, err := authorizeHandlerSessionScope(ctx, SchemeScratch, scope)
	if err != nil {
		return err
	}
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
	return atomicfile.WritePrivate(target, []byte(content))
}

type artifactHandler struct {
	store *scratch.ArtifactStore
}

// NewArtifactHandler 创建内置 artifact:// 只读处理器，按当前会话严格隔离溢出产物。
func NewArtifactHandler(store *scratch.ArtifactStore) Handler {
	return &artifactHandler{store: store}
}

// Scheme 返回 artifact:// 协议名。
func (h *artifactHandler) Scheme() string { return SchemeArtifact }

// Description 返回工具溢出产物协议的中文功能说明。
func (h *artifactHandler) Description() string { return "当前会话的溢出工具输出产物" }

// Writable 返回 false，artifact:// 产物区严格只读。
func (h *artifactHandler) Writable() bool { return false }

// Write 拒绝写入并固定返回 ErrReadOnly。
func (h *artifactHandler) Write(context.Context, ParsedURL, string, Scope) error {
	return ErrReadOnly
}

// List 枚举当前会话已落盘的全部溢出产物元数据条目。
func (h *artifactHandler) List(ctx context.Context, scope Scope) ([]Entry, error) {
	scope, err := authorizeHandlerSessionScope(ctx, SchemeArtifact, scope)
	if err != nil {
		return nil, err
	}
	if h.store == nil {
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

// Locate 校验合法 artifact ID 并返回对应溢出产物在宿主机上的绝对路径。
func (h *artifactHandler) Locate(ctx context.Context, parsed ParsedURL, scope Scope) (string, error) {
	scope, err := authorizeHandlerSessionScope(ctx, SchemeArtifact, scope)
	if err != nil {
		return "", err
	}
	if h.store == nil {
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

// Resolve 校验 artifact ID 并读取溢出产物的正文内容与元数据。
func (h *artifactHandler) Resolve(ctx context.Context, parsed ParsedURL, scope Scope) (Resource, error) {
	scope, err := authorizeHandlerSessionScope(ctx, SchemeArtifact, scope)
	if err != nil {
		return Resource{}, err
	}
	if h.store == nil {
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
