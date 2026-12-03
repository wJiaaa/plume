// chat_markdown_files.go 负责识别与渲染 Markdown 中的工作区文件路径芯片、存在性缓存与文本摘要提取。
package app

import (
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/markdown"
	"plume/internal/workspace"
)

// --- Markdown 文件链接芯片、内嵌图片与表格扩展（对齐旧 Plume MarkdownLink / MarkdownImage / MarkdownTable）---

type workspaceFileRef struct {
	absPath    string
	relPath    string
	written    string
	cwd        string
	line       int
	endLine    int
	isDir      bool
	external   bool
	candidates []string
	choices    []workspacePathMatch
	ok         bool
}

func (ref workspaceFileRef) withChoice(choice workspacePathMatch) workspaceFileRef {
	ref.absPath = choice.absPath
	ref.relPath = choice.relPath
	ref.isDir = choice.kind == workspacePathDir
	ref.choices = nil
	return ref
}

// workspacePathKind 是磁盘上一个路径的样子，文件签按它决定画文件还是文件夹。
type workspacePathKind int

const (
	workspacePathMissing workspacePathKind = iota
	workspacePathFile
	workspacePathDir
)

const workspaceFileQueryScheme = "plume-file:"

func encodeWorkspaceFileQuery(raw string) string {
	return workspaceFileQueryScheme + url.QueryEscape(strings.TrimSpace(raw))
}

func decodeWorkspaceFileQuery(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, workspaceFileQueryScheme) {
		decoded, err := url.QueryUnescape(strings.TrimPrefix(s, workspaceFileQueryScheme))
		return decoded, err == nil
	}
	if !strings.HasPrefix(strings.ToLower(s), "file://") {
		return s, true
	}
	u, err := url.Parse(s)
	if err != nil || u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
		return "", false
	}
	path, err := url.PathUnescape(u.EscapedPath())
	if err != nil {
		return "", false
	}
	if u.Fragment != "" {
		path += "#" + u.Fragment
	}
	return path, true
}

func (a *app) touchedWorkspacePaths(cwd, written string) []workspacePathMatch {
	view := a.currentView()
	query, ok := workspaceRelativePath(cwd, written)
	if !ok || view == nil || len(view.touchedFiles) == 0 {
		return nil
	}
	matches := make([]workspacePathMatch, 0, 1)
	for path := range view.touchedFiles {
		clean := filepath.Clean(path)
		rel, safe := workspaceRelativePath(cwd, clean)
		if !safe {
			continue
		}
		if rel == query || strings.HasSuffix(rel, "/"+query) {
			matches = append(matches, workspacePathMatch{absPath: clean, relPath: rel, kind: workspacePathFile})
		}
	}
	sort.Slice(matches, func(i, j int) bool { return matches[i].relPath < matches[j].relPath })
	return matches
}

// parseWorkspaceFileRef 供同步逻辑与单元测试解析可达路径；界面渲染热路径使用后台索引版本 resolveWorkspaceFileRef。
func (a *app) parseWorkspaceFileRef(cwd, raw string) workspaceFileRef {
	return a.parseWorkspaceFileRefFor(cwd, raw, true)
}

func (a *app) parseWorkspaceFileRefFor(cwd, raw string, allowFuzzy bool) workspaceFileRef {
	trimmed := strings.TrimSpace(raw)
	// 内部已鉴权工作区外文件签：仅接受本进程 CodeLink 用随机 Nonce 签发的令牌，彻底阻止恶意 Markdown 伪造。
	if strings.HasPrefix(trimmed, localLinkScheme) {
		ref, ok := decodeLocalFileLinkDest(trimmed)
		if !ok {
			return workspaceFileRef{}
		}
		canonAbs := workspace.Canonical(ref.absPath)
		if workspace.IsSecretPath(canonAbs) || workspace.IsDataDirPath(a.dataDir, canonAbs) {
			return workspaceFileRef{}
		}
		if err := workspace.IsSafeLocalPreviewPath(ref.absPath, nil); err != nil {
			return workspaceFileRef{}
		}
		return ref
	}
	isFileURL := strings.HasPrefix(strings.ToLower(trimmed), "file://")
	s, decoded := decodeWorkspaceFileQuery(trimmed)
	if !decoded || s == "" || strings.HasPrefix(s, "#") || strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "mailto:") {
		return workspaceFileRef{}
	}
	pathPart, line, endLine := markdown.SplitFilePathAndLine(s)
	if pathPart == "" || strings.ContainsAny(pathPart, "\x00\r\n") {
		return workspaceFileRef{}
	}
	// 1. 本机绝对路径（含 ~/）：仅允许行内代码纯路径只读查看工作区外非敏感文件；
	//    显式 file:// 链接严格限制在当前工作区（及额外源目录）内，阻止越界穿越。
	if filepath.IsAbs(pathPart) || strings.HasPrefix(pathPart, "~/") || strings.HasPrefix(pathPart, `~\`) {
		ref := a.resolveAbsoluteLocalFileRef(pathPart, line, endLine)
		if !ref.ok {
			return workspaceFileRef{}
		}
		if cwd != "" {
			canonCWD := workspace.Canonical(cwd)
			canonAbs := workspace.Canonical(ref.absPath)
			inWorkspace := workspace.WithinOrIs(canonCWD, canonAbs)
			if !inWorkspace {
				if p := a.currentProject(); p != nil {
					for _, extra := range p.ExtraFolders() {
						if workspace.WithinOrIs(extra, canonAbs) {
							inWorkspace = true
							break
						}
					}
				}
			}
			if inWorkspace {
				if rel, rErr := filepath.Rel(cwd, ref.absPath); rErr == nil && !strings.HasPrefix(rel, "..") && workspacePathHasSymlink(cwd, filepath.ToSlash(rel)) {
					return workspaceFileRef{}
				}
				ref.external = false
				ref.cwd = cwd
				ref.written = pathPart
				ref.relPath = relativeDisplayPath(canonCWD, canonAbs)
				if ref.isDir {
					ref.relPath = strings.TrimRight(ref.relPath, `/\`) + string(filepath.Separator)
				}
				return ref
			}
		}
		if isFileURL {
			return workspaceFileRef{}
		}
		return ref
	}
	if cwd == "" || !workspacePathAllowed(cwd, pathPart) {
		return workspaceFileRef{}
	}
	absPath := filepath.Join(cwd, filepath.FromSlash(pathPart))
	rel, relErr := filepath.Rel(cwd, absPath)
	if relErr != nil || workspacePathHasSymlink(cwd, filepath.ToSlash(rel)) {
		return workspaceFileRef{}
	}
	canonAbs := workspace.Canonical(absPath)
	if workspace.IsSecretPath(canonAbs) || workspace.IsDataDirPath(a.dataDir, canonAbs) {
		return workspaceFileRef{}
	}
	if info, err := os.Lstat(absPath); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || (!info.IsDir() && !info.Mode().IsRegular()) || (info.IsDir() && line > 0) {
			return workspaceFileRef{}
		}
		kind := workspacePathFile
		if info.IsDir() {
			kind = workspacePathDir
		}
		relDisp := relativeDisplayPath(cwd, absPath)
		if kind == workspacePathDir {
			relDisp = strings.TrimRight(relDisp, `/\`) + string(filepath.Separator)
		}
		match := workspacePathMatch{absPath: filepath.Clean(absPath), relPath: relDisp, kind: kind}
		ref := workspaceFileRef{written: pathPart, cwd: cwd, line: line, endLine: endLine, ok: true}
		return ref.withChoice(match)
	}
	// 2. git ls-files 模糊查找：直接路径不存在且允许模糊查找时，按基名/末尾路径段匹配唯一或同名候选。
	if !allowFuzzy || strings.HasPrefix(pathPart, "../") || strings.HasPrefix(pathPart, `..\`) {
		return workspaceFileRef{}
	}
	canonCWD := workspace.Canonical(cwd)
	rawMatches := matchGitFilesFuzzy(cwd, a.ensureGitFilesIndex(cwd), pathPart)
	matches := make([]string, 0, len(rawMatches))
	for _, mAbs := range rawMatches {
		canonM := workspace.Canonical(mAbs)
		if workspace.IsSecretPath(canonM) || workspace.IsDataDirPath(a.dataDir, canonM) {
			continue
		}
		matches = append(matches, mAbs)
	}
	if len(matches) == 0 {
		return workspaceFileRef{}
	}
	if len(matches) == 1 {
		mAbs := matches[0]
		return workspaceFileRef{
			absPath: mAbs,
			relPath: relativeDisplayPath(canonCWD, workspace.Canonical(mAbs)),
			written: pathPart,
			cwd:     cwd,
			line:    line,
			endLine: endLine,
			ok:      true,
		}
	}
	choices := make([]workspacePathMatch, 0, len(matches))
	for _, mAbs := range matches {
		choices = append(choices, workspacePathMatch{
			absPath: mAbs,
			relPath: relativeDisplayPath(canonCWD, workspace.Canonical(mAbs)),
			kind:    workspacePathFile,
		})
	}
	return workspaceFileRef{
		absPath:    matches[0],
		relPath:    pathPart,
		written:    pathPart,
		cwd:        cwd,
		line:       line,
		endLine:    endLine,
		candidates: matches,
		choices:    choices,
		ok:         true,
	}
}

func (a *app) resolveWorkspaceFileRefUncached(cwd, raw string, services ui.Services) (workspaceFileRef, bool) {
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, localLinkScheme) {
		ref, ok := decodeLocalFileLinkDest(trimmed)
		if !ok {
			return workspaceFileRef{}, true
		}
		canonAbs := workspace.Canonical(ref.absPath)
		if workspace.IsSecretPath(canonAbs) || workspace.IsDataDirPath(a.dataDir, canonAbs) {
			return workspaceFileRef{}, true
		}
		if err := workspace.IsSafeLocalPreviewPath(ref.absPath, nil); err != nil {
			return workspaceFileRef{}, true
		}
		return ref, true
	}
	s, decoded := decodeWorkspaceFileQuery(trimmed)
	if !decoded || cwd == "" || s == "" || strings.HasPrefix(s, "#") || strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "mailto:") {
		return workspaceFileRef{}, true
	}
	pathPart, line, endLine := markdown.SplitFilePathAndLine(s)
	if pathPart == "" || strings.ContainsAny(pathPart, "\x00\r\n") {
		return workspaceFileRef{}, true
	}
	matches, query, ready := markdownWorkspaceIndexes.locateWritten(cwd, pathPart, services)
	if !ready {
		return workspaceFileRef{}, false
	}
	if len(matches) == 0 {
		if safe, indexed := markdownWorkspaceIndexes.pathSafe(cwd, query); indexed && safe {
			matches = a.touchedWorkspacePaths(cwd, query)
		}
	}
	if len(matches) > 0 {
		filtered := make([]workspacePathMatch, 0, len(matches))
		for _, match := range matches {
			if a.dataDir != "" && isLexicalSubpath(a.dataDir, match.absPath) {
				continue
			}
			if workspace.IsSecretPath(match.absPath) {
				continue
			}
			filtered = append(filtered, match)
		}
		matches = filtered
	}
	if len(matches) == 0 {
		return workspaceFileRef{}, true
	}
	for _, match := range matches {
		if match.kind == workspacePathDir && line > 0 {
			return workspaceFileRef{}, true
		}
	}
	ref := workspaceFileRef{written: pathPart, cwd: cwd, line: line, endLine: endLine, choices: matches, ok: true}
	ref.isDir = matches[0].kind == workspacePathDir
	if len(matches) == 1 {
		ref = ref.withChoice(matches[0])
		if ref.relPath == "" {
			ref.relPath = relativeDisplayPath(cwd, ref.absPath)
		}
		if ref.isDir {
			ref.relPath = strings.TrimRight(ref.relPath, `/\`) + string(filepath.Separator)
		}
	}
	return ref, true
}
