// chat_markdown_file_resolve.go 负责文件签绝对路径本机识别、git ls-files 模糊查找缓存与流式 300ms 停等。
package filelink

import (
	"context"
	"os"
	"path/filepath"
	"plume/internal/app/state/kit"
	"slices"
	"strings"
	"time"

	"plume/internal/app/state"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/gitutil"
)

const fileRefStreamingQuietWindow = 300 * time.Millisecond

// ensureGitFilesIndex 异步加载并按 cwd 缓存 git ls-files 受追踪文件列表，供文件名模糊匹配使用。
func (a *view) ensureGitFilesIndex(cwd string) []string {
	if cwd == "" {
		return nil
	}
	entry := a.WorkspaceCacheEntryFor(cwd)
	if entry == nil {
		return nil
	}
	if entry.GitFilesLoaded {
		return entry.GitFiles
	}
	if entry.GitFilesLoading {
		return nil
	}
	entry.GitFilesLoading = true
	dir := cwd
	rt := a.RT
	run := func(async bool) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		files, err := gitutil.ListTrackedFiles(ctx, dir)
		if err != nil {
			files = nil
		}
		apply := func() {
			e := a.WorkspaceCacheEntryFor(dir)
			if e == nil {
				return
			}
			e.GitFiles = files
			e.GitFilesLoaded = true
			e.GitFilesLoading = false
			a.host.NotifyPopoutWindows()
		}
		if async {
			rt.Dispatch(apply)
			return
		}
		apply()
	}
	if !rt.HasDispatch() {
		run(false)
		return entry.GitFiles
	}
	rt.Spawn(func() { run(true) })
	return nil
}

// isMessageQuietForFuzzyFileRef 流式输出期间若距上次新字符到达不足 300ms，则暂缓模糊文件索引查找，停稳 300ms 后自动放行。
func (a *view) isMessageQuietForFuzzyFileRef(msgID int, now time.Time) bool {
	return a.isMessageQuietForFuzzyFileRefFor(a.ActiveSessionID(), msgID, now)
}

func (a *view) isMessageQuietForFuzzyFileRefFor(sessionID string, msgID int, now time.Time) bool {
	ok, _ := a.fuzzyFileRefWindowFor(sessionID, msgID, now)
	return ok
}

// fuzzyFileRefWindow 返回是否允许立即模糊匹配，以及若暂缓还需等待的精确剩余时长。
func (a *view) fuzzyFileRefWindow(msgID int, now time.Time) (allow bool, wait time.Duration) {
	return a.fuzzyFileRefWindowFor(a.ActiveSessionID(), msgID, now)
}

func (a *view) fuzzyFileRefWindowFor(sessionID string, msgID int, now time.Time) (allow bool, wait time.Duration) {
	if msgID <= 0 {
		return true, 0
	}
	view := a.sessionViewFor(sessionID)
	if view == nil {
		return true, 0
	}
	for _, m := range view.Messages {
		if m.Id == msgID {
			if m.Done || m.ProgressAt.IsZero() {
				return true, 0
			}
			elapsed := now.Sub(m.ProgressAt)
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
func (a *view) externalPathKindOf(absPath string) state.WorkspacePathKind {
	if absPath == "" {
		return state.WorkspacePathMissing
	}
	clean := filepath.Clean(absPath)
	if a.Composer.ExtFileExistCache == nil {
		a.Composer.ExtFileExistCache = map[string]state.WorkspacePathKind{}
	}
	if kind, seen := a.Composer.ExtFileExistCache[clean]; seen {
		return kind
	}
	if len(a.Composer.ExtFileExistCache) > 256 {
		a.Composer.ExtFileExistCache = map[string]state.WorkspacePathKind{}
	}
	kind := state.WorkspacePathMissing
	if info, err := os.Stat(clean); err == nil {
		if info.IsDir() {
			kind = state.WorkspacePathDir
		} else {
			kind = state.WorkspacePathFile
		}
	}
	a.Composer.ExtFileExistCache[clean] = kind
	return kind
}

// resolveAbsoluteLocalFileRef 允许把回复中提及的本机绝对路径（含 ~/）识别为只读文件签，仍严格拦截密钥与设备路径。
func (a *view) resolveAbsoluteLocalFileRef(rawPath string, line, endLine int) state.WorkspaceFileRef {
	p := rawPath
	if strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			p = filepath.Join(home, p[2:])
		}
	}
	if !filepath.IsAbs(p) {
		return state.WorkspaceFileRef{}
	}
	abs := filepath.Clean(p)
	canonAbs := workspace.Canonical(abs)
	if workspace.IsSecretPath(canonAbs) || workspace.IsDataDirPath(a.DataDir, canonAbs) {
		return state.WorkspaceFileRef{}
	}
	if err := workspace.IsSafeLocalPreviewPath(abs, nil); err != nil {
		return state.WorkspaceFileRef{}
	}
	kind := a.externalPathKindOf(abs)
	if kind == state.WorkspacePathMissing || (kind == state.WorkspacePathDir && line > 0) {
		return state.WorkspaceFileRef{}
	}
	disp := kit.ShortenHomePath(abs)
	if kind == state.WorkspacePathDir {
		disp += string(filepath.Separator)
	}
	return state.WorkspaceFileRef{
		AbsPath:  abs,
		RelPath:  disp,
		Line:     line,
		EndLine:  endLine,
		IsDir:    kind == state.WorkspacePathDir,
		External: true,
		Ok:       true,
	}
}
