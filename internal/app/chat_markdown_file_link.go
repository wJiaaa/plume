// chat_markdown_file_link.go 定义文件链接的安全路径边界与行内标题计算。
package app

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/markdown"
)

const fileRefCacheLimit = 512

// workspaceFileRefCache 在 UI 线程按 (cwd, 索引版本, 当前会话触达文件数) 缓存 Markdown 文件签解析结果，
// 避免每帧渲染链接与行内代码时反复加索引锁、调 filepath.Abs 与重复解码路径。
type workspaceFileRefCache struct {
	cwd       string
	rev       uint64
	sessionID string
	touched   int
	entries   map[string]workspaceFileRef
}

func (c *workspaceFileRefCache) reset() {
	c.cwd = ""
	c.rev = 0
	c.sessionID = ""
	c.touched = 0
	c.entries = nil
}

func (c *workspaceFileRefCache) lookup(cwd string, rev uint64, sessionID string, touched int, raw string) (workspaceFileRef, bool) {
	if c.entries == nil || c.cwd != cwd || c.rev != rev || c.sessionID != sessionID || c.touched != touched {
		return workspaceFileRef{}, false
	}
	ref, ok := c.entries[raw]
	return ref, ok
}

func (c *workspaceFileRefCache) store(cwd string, rev uint64, sessionID string, touched int, raw string, ref workspaceFileRef) {
	if c.entries == nil || c.cwd != cwd || c.rev != rev || c.sessionID != sessionID || c.touched != touched {
		c.cwd = cwd
		c.rev = rev
		c.sessionID = sessionID
		c.touched = touched
		c.entries = make(map[string]workspaceFileRef, 32)
	}
	if len(c.entries) >= fileRefCacheLimit {
		clear(c.entries)
	}
	c.entries[raw] = ref
}

func (a *app) workspaceResolveRevision() uint64 {
	rev := markdownWorkspaceIndexes.revision.Load()
	touched := 0
	if view := a.currentView(); view != nil {
		touched = len(view.touchedFiles)
	}
	// 最低位保留为 1，确保即便初始 rev=0 && touched=0 也能让 markdown.Options 启用修订跟踪。
	return ((rev + 1) << 20) ^ uint64(touched)
}

func (a *app) resolveWorkspaceFileRef(cwd, raw string, services ui.Services) workspaceFileRef {
	if raw == "" || (cwd == "" && !strings.HasPrefix(raw, localLinkScheme)) {
		return workspaceFileRef{}
	}
	rev := markdownWorkspaceIndexes.revision.Load()
	touched := 0
	if view := a.currentView(); view != nil {
		touched = len(view.touchedFiles)
	}
	if cached, ok := a.fileRefCache.lookup(cwd, rev, a.currentID, touched, raw); ok {
		return cached
	}
	ref, ready := a.resolveWorkspaceFileRefUncached(cwd, raw, services)
	if ready {
		a.fileRefCache.store(cwd, rev, a.currentID, touched, raw, ref)
	}
	return ref
}

func workspaceRelativePath(cwd, path string) (string, bool) {
	if strings.HasPrefix(path, "//") || strings.HasPrefix(path, "\\\\") || strings.HasPrefix(path, "\\\\.\\") || strings.HasPrefix(path, "\\\\?\\") {
		return "", false
	}
	pathFS := filepath.FromSlash(path)
	if !filepath.IsAbs(pathFS) {
		return cleanWorkspaceQuery(path)
	}
	if strings.TrimSpace(cwd) == "" {
		return "", false
	}
	root, rootErr := filepath.Abs(cwd)
	target, targetErr := filepath.Abs(pathFS)
	if rootErr != nil || targetErr != nil {
		return "", false
	}
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(target))
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return cleanWorkspaceQuery(filepath.ToSlash(rel))
}

func workspacePathAllowed(cwd, path string) bool {
	_, ok := workspaceRelativePath(cwd, path)
	return ok
}

// isLexicalSubpath 以纯词法方式判断 target 是否落在 dir 之下，供渲染热路径免 I/O 拦截数据目录。
func isLexicalSubpath(dir, target string) bool {
	if dir == "" || target == "" {
		return false
	}
	rel, err := filepath.Rel(filepath.Clean(dir), filepath.Clean(target))
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func workspacePathHasSymlink(root, rel string) bool {
	clean, ok := cleanWorkspaceQuery(rel)
	if !ok {
		return true
	}
	current := filepath.Clean(root)
	for _, part := range strings.Split(clean, "/") {
		current = filepath.Join(current, filepath.FromSlash(part))
		info, err := os.Lstat(current)
		if err != nil {
			return false
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return true
		}
	}
	return false
}

func markdownFileLinkCaption(ref workspaceFileRef, label string) (string, string) {
	pathPart := ref.written
	if pathPart == "" {
		pathPart = ref.relPath
	}
	pathPart = strings.TrimRight(pathPart, "/\\")
	labelPath, _, _ := markdown.SplitFilePathAndLine(label)
	labelPath = filepath.ToSlash(strings.TrimPrefix(strings.TrimSpace(labelPath), "./"))
	relPath := filepath.ToSlash(strings.TrimRight(ref.relPath, "/\\"))
	pathPath := filepath.ToSlash(strings.TrimPrefix(strings.TrimSpace(pathPart), "./"))
	if labelPath == "" || labelPath != pathPath && labelPath != relPath {
		return "", ""
	}
	return filepath.Base(filepath.FromSlash(pathPart)), markdown.FormatPathWithLine("", ref.line, ref.endLine)
}
