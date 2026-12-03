// chat_markdown_file_resolve.go 负责文件签绝对路径本机识别、git ls-files 模糊查找缓存与流式 300ms 停等。
package app

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"plume/internal/gitutil"
	"plume/internal/workspace"
)

const fileRefStreamingQuietWindow = 300 * time.Millisecond

// ensureGitFilesIndex 异步加载并按 cwd 缓存 git ls-files 受追踪文件列表，供文件名模糊匹配使用。
func (a *app) ensureGitFilesIndex(cwd string) []string {
	if cwd == "" {
		return nil
	}
	entry := a.workspaceCacheEntryFor(cwd)
	if entry == nil {
		return nil
	}
	if entry.gitFilesLoaded {
		return entry.gitFiles
	}
	if entry.gitFilesLoading {
		return nil
	}
	entry.gitFilesLoading = true
	dir := cwd
	update := a.update
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		files, err := gitutil.ListTrackedFiles(ctx, dir)
		if err != nil {
			files = nil
		}
		apply := func() {
			e := a.workspaceCacheEntryFor(dir)
			if e == nil {
				return
			}
			e.gitFiles = files
			e.gitFilesLoaded = true
			e.gitFilesLoading = false
			a.notifyPopoutWindows()
		}
		if update != nil {
			update(apply)
		} else {
			apply()
		}
	}()
	return nil
}

// isMessageQuietForFuzzyFileRef 流式输出期间若距上次新字符到达不足 300ms，则暂缓模糊文件索引查找，停稳 300ms 后自动放行。
func (a *app) isMessageQuietForFuzzyFileRef(msgID int, now time.Time) bool {
	ok, _ := a.fuzzyFileRefWindow(msgID, now)
	return ok
}

// fuzzyFileRefWindow 返回是否允许立即模糊匹配，以及若暂缓还需等待的精确剩余时长。
func (a *app) fuzzyFileRefWindow(msgID int, now time.Time) (allow bool, wait time.Duration) {
	if msgID <= 0 {
		return true, 0
	}
	view := a.currentView()
	if view == nil {
		return true, 0
	}
	for _, m := range view.messages {
		if m.id == msgID {
			if m.done || m.progressAt.IsZero() {
				return true, 0
			}
			elapsed := now.Sub(m.progressAt)
			if elapsed >= fileRefStreamingQuietWindow {
				return true, 0
			}
			return false, fileRefStreamingQuietWindow - elapsed
		}
	}
	return true, 0
}

// matchGitFilesFuzzy 在 git ls-files 列表中按完整后缀或文件名精确匹配（大小写敏感优先，唯一或同名候选列表）。
func matchGitFilesFuzzy(cwd string, gitFiles []string, query string) []string {
	q := strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(query)), "./")
	if q == "" || strings.HasPrefix(q, "/") || strings.Contains(q, "..") || len(gitFiles) == 0 {
		return nil
	}
	wantSuffix := "/" + q
	var matches []string
	for _, f := range gitFiles {
		if f == q || strings.HasSuffix(f, wantSuffix) {
			matches = append(matches, filepath.Join(cwd, filepath.FromSlash(f)))
			if len(matches) >= 12 {
				break
			}
		}
	}
	slices.Sort(matches)
	return matches
}

// externalPathKindOf 缓存工作区外只读本机路径的文件/目录类型，避免渲染热路径重复 stat。
func (a *app) externalPathKindOf(absPath string) workspacePathKind {
	if absPath == "" {
		return workspacePathMissing
	}
	clean := filepath.Clean(absPath)
	if a.extFileExistCache == nil {
		a.extFileExistCache = map[string]workspacePathKind{}
	}
	if kind, seen := a.extFileExistCache[clean]; seen {
		return kind
	}
	if len(a.extFileExistCache) > 256 {
		a.extFileExistCache = map[string]workspacePathKind{}
	}
	kind := workspacePathMissing
	if info, err := os.Stat(clean); err == nil {
		if info.IsDir() {
			kind = workspacePathDir
		} else {
			kind = workspacePathFile
		}
	}
	a.extFileExistCache[clean] = kind
	return kind
}

// resolveAbsoluteLocalFileRef 允许把回复中提及的本机绝对路径（含 ~/）识别为只读文件签，仍严格拦截密钥与设备路径。
func (a *app) resolveAbsoluteLocalFileRef(rawPath string, line, endLine int) workspaceFileRef {
	p := rawPath
	if strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			p = filepath.Join(home, p[2:])
		}
	}
	if !filepath.IsAbs(p) {
		return workspaceFileRef{}
	}
	abs := filepath.Clean(p)
	canonAbs := workspace.Canonical(abs)
	if workspace.IsSecretPath(canonAbs) || workspace.IsDataDirPath(a.dataDir, canonAbs) {
		return workspaceFileRef{}
	}
	if err := workspace.IsSafeLocalPreviewPath(abs, nil); err != nil {
		return workspaceFileRef{}
	}
	kind := a.externalPathKindOf(abs)
	if kind == workspacePathMissing || (kind == workspacePathDir && line > 0) {
		return workspaceFileRef{}
	}
	disp := shortenHomePath(abs)
	if kind == workspacePathDir {
		disp += string(filepath.Separator)
	}
	return workspaceFileRef{
		absPath:  abs,
		relPath:  disp,
		line:     line,
		endLine:  endLine,
		isDir:    kind == workspacePathDir,
		external: true,
		ok:       true,
	}
}
