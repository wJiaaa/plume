// panel_files_search.go 实现工作区文件名检索（rg --files + 嵌套 ignore 兜底 + 模糊/精确打分排序）与
// 全文内容流式检索（rg --json 优先 + 纯 Go 兜底），统一复用防抖、代次与 context 取消异步管道。
package files

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"plume/internal/app/state/kit"
	"plume/internal/core/workspace"
)

const (
	filesSearchDebounce        = 80 * time.Millisecond
	maxFilenameSearchHits      = 200
	maxFilenameScanCandidates  = 5000
	maxFilenameScannedFiles    = 50000
	maxContentSearchMatches    = 300
	maxContentMatchesPerFile   = 20
	maxContentSearchFiles      = 100
	maxContentFallbackFileSize = 2 * 1024 * 1024
	maxContentSnippetRunes     = 160
)

func (a *view) setFilesSearchMode(st *TabState, mode FileSearchMode) {
	if st == nil || st.SearchMode == mode {
		return
	}
	st.SearchMode = mode
	st.setSearchActiveIdx(0)
	if strings.TrimSpace(st.Query) != "" {
		a.runFilesSearch(st)
	}
	a.notifyForState(st)
}

func (a *view) runFilesSearch(st *TabState) {
	if st == nil {
		return
	}
	rawQuery := strings.TrimSpace(st.Query)
	// 因为 StopSearch 内部会递增 SearchGen 并中止旧任务，所以先停旧任务再捕获本次搜索的世代号 gen。
	st.StopSearch()
	gen := st.SearchGen
	if rawQuery == "" {
		st.Searching = false
		st.SearchHits = nil
		st.ContentGroups = nil
		st.SearchTruncated = false
		st.setSearchActiveIdx(0)
		a.notifyForState(st)
		return
	}
	// 无 SearchScope 时默认仅搜索工作区显式根目录（AllRoots），绝不混入隐藏同脉 scratch 目录或主线程扫 SQLite。
	allRoots := st.AllRoots()
	roots := allRoots
	if st.SearchScope != "" && workspace.IsWithinRoots(allRoots, st.SearchScope) {
		roots = []string{filepath.Clean(st.SearchScope)}
	}
	if len(roots) == 0 || a.app.RT == nil {
		st.Searching = false
		st.SearchHits = nil
		st.ContentGroups = nil
		st.SearchTruncated = false
		a.notifyForState(st)
		return
	}
	update := a.app.RT.DispatchFn()
	if update == nil {
		st.Searching = false
		st.SearchHits = nil
		st.ContentGroups = nil
		st.SearchTruncated = false
		a.notifyForState(st)
		return
	}
	mode := st.SearchMode
	if st.isPreviewTree {
		mode = FileSearchModeName
	}
	st.Searching = true
	st.SearchTruncated = false
	a.notifyForState(st)
	ctx, cancel := context.WithCancel(kit.EnsureLifeCtx(&st.lifeCtx, &st.lifeCancel, a.app.RT.LifeContext()))
	st.searchCtx = ctx
	st.SearchCancel = cancel
	// 80ms 防抖 + context 取消旧搜索，大仓库快速打字不堆积并发检索。
	st.SearchTimer = time.AfterFunc(filesSearchDebounce, func() {
		if ctx.Err() != nil {
			return
		}
		if mode == FileSearchModeContent {
			groups, truncated := searchFilesContentAcrossRoots(ctx, roots, allRoots, rawQuery)
			if ctx.Err() != nil {
				return
			}
			update(func() {
				if st.SearchGen != gen {
					return
				}
				st.Searching = false
				st.SearchHits = nil
				st.ContentGroups = groups
				st.SearchTruncated = truncated
				st.setSearchActiveIdx(0)
				a.notifyForState(st)
				a.notifyPopoutWindows()
			})
			return
		}
		hits, truncated := searchFilesByNameAcrossRoots(ctx, roots, allRoots, strings.ToLower(rawQuery))
		if ctx.Err() != nil {
			return
		}
		update(func() {
			if st.SearchGen != gen {
				return
			}
			st.Searching = false
			st.SearchHits = hits
			st.ContentGroups = nil
			st.SearchTruncated = truncated
			st.setSearchActiveIdx(0)
			a.notifyForState(st)
			a.notifyPopoutWindows()
		})
	})
}

type scoredFileHit struct {
	hit   FileSearchHit
	score int
}

func searchFilesByNameAcrossRoots(ctx context.Context, roots, allRoots []string, queryLower string) ([]FileSearchHit, bool) {
	multiRoot := len(roots) > 1
	var scored []scoredFileHit
	totalMatched := 0
	scanCapped := false
	scannedFiles := 0

	rgBin := workspace.FindRipgrepBinary(workspace.Scope{CWD: roots[0], ExtraRoots: allRoots})
	for _, root := range roots {
		if ctx.Err() != nil || scanCapped {
			break
		}
		wsRoot := resolveOwningWorkspaceRoot(allRoots, root)
		wsMatcher := workspace.NewIgnoreMatcher(wsRoot)
		base := filepath.Base(root)

		accept := func(absPath string) bool {
			if ctx.Err() != nil {
				return false
			}
			scannedFiles++
			if scannedFiles > maxFilenameScannedFiles {
				scanCapped = true
				return false
			}
			if wsMatcher.ShouldIgnoreAbs(absPath, false) {
				return true
			}
			rel, err := filepath.Rel(root, absPath)
			if err != nil {
				rel = filepath.Base(absPath)
			}
			display := filepath.ToSlash(rel)
			if multiRoot {
				display = base + "/" + display
			}
			sc, ok := scoreFilenameMatch(display, queryLower)
			if !ok {
				return true
			}
			totalMatched++
			if len(scored) < maxFilenameScanCandidates {
				scored = append(scored, scoredFileHit{
					hit:   FileSearchHit{Rel: display, Path: absPath},
					score: sc,
				})
			} else {
				scanCapped = true
			}
			return true
		}

		if rgBin == "" || !listFilesWithRipgrep(ctx, rgBin, root, wsMatcher.DefaultIgnoredDirs(), accept) {
			walkFilesWithMatcher(ctx, root, wsMatcher, accept)
		}
	}

	sort.Slice(scored, func(i, j int) bool {
		if scored[i].score != scored[j].score {
			return scored[i].score > scored[j].score
		}
		if len(scored[i].hit.Rel) != len(scored[j].hit.Rel) {
			return len(scored[i].hit.Rel) < len(scored[j].hit.Rel)
		}
		return scored[i].hit.Rel < scored[j].hit.Rel
	})

	truncated := scanCapped || totalMatched > maxFilenameSearchHits
	limit := min(len(scored), maxFilenameSearchHits)
	hits := make([]FileSearchHit, limit)
	for i := 0; i < limit; i++ {
		hits[i] = scored[i].hit
	}
	return hits, truncated
}

func listFilesWithRipgrep(ctx context.Context, rgBin, root string, excludeDirs []string, onFile func(absPath string) bool) bool {
	rctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := workspace.BuildRipgrepCommand(rctx, rgBin, workspace.BuildRipgrepFilesArgs(root, excludeDirs))
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return false
	}
	if err := cmd.Start(); err != nil {
		return false
	}
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 32*1024), 1024*1024)
	stoppedEarly := false
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		abs := line
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(root, abs)
		}
		if !onFile(filepath.Clean(abs)) {
			stoppedEarly = true
			cancel()
			break
		}
	}
	waitErr := cmd.Wait()
	if stoppedEarly || ctx.Err() != nil {
		return true
	}
	if scanner.Err() != nil {
		return false
	}
	if waitErr != nil {
		// rg 在空目录或无任何可列举文件时返回退出码 1，视为合法空结果而非故障。
		return isRipgrepNoMatchExit(waitErr)
	}
	return true
}

func isRipgrepNoMatchExit(err error) bool {
	var exitErr *exec.ExitError
	return errors.As(err, &exitErr) && exitErr.ExitCode() == 1
}

func walkFilesWithMatcher(ctx context.Context, root string, wsMatcher *workspace.IgnoreMatcher, onFile func(absPath string) bool) {
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return fs.SkipAll
		}
		if err != nil || p == root {
			return nil
		}
		if wsMatcher.ShouldIgnoreAbs(p, d.IsDir()) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !onFile(p) {
			return fs.SkipAll
		}
		return nil
	})
}

// scoreFilenameMatch 对候选相对路径执行精确、前缀、子串与顺序子序列模糊打分，分值越高越靠前。
func scoreFilenameMatch(displayRel, queryLower string) (int, bool) {
	relLower := strings.ToLower(displayRel)
	baseLower := relLower
	if idx := strings.LastIndexByte(relLower, '/'); idx >= 0 {
		baseLower = relLower[idx+1:]
	}
	if baseLower == queryLower {
		return 10000 - len(displayRel), true
	}
	if strings.HasPrefix(baseLower, queryLower) {
		return 8000 - len(baseLower)*4 - len(displayRel), true
	}
	if idx := strings.Index(baseLower, queryLower); idx >= 0 {
		return 6000 - idx*10 - len(baseLower)*2 - len(displayRel), true
	}
	if idx := strings.Index(relLower, queryLower); idx >= 0 {
		return 4000 - idx*4 - len(displayRel), true
	}
	if sc, ok := scoreFuzzySubsequence(baseLower, queryLower); ok {
		return 2000 + sc - len(displayRel), true
	}
	if sc, ok := scoreFuzzySubsequence(relLower, queryLower); ok {
		return 1000 + sc - len(displayRel), true
	}
	return 0, false
}

func scoreFuzzySubsequence(target, query string) (int, bool) {
	qRunes := []rune(query)
	tRunes := []rune(target)
	if len(qRunes) == 0 || len(qRunes) > len(tRunes) {
		return 0, false
	}
	qi := 0
	score := 0
	prevMatch := -2
	for ti, ch := range tRunes {
		if ch != qRunes[qi] {
			continue
		}
		if ti == 0 || isPathWordBoundary(tRunes[ti-1]) {
			score += 24
		}
		if ti == prevMatch+1 {
			score += 18
		} else if prevMatch >= 0 {
			score -= min(12, ti-prevMatch-1)
		}
		prevMatch = ti
		qi++
		if qi == len(qRunes) {
			return score, true
		}
	}
	return 0, false
}

func isPathWordBoundary(r rune) bool {
	return r == '/' || r == '\\' || r == '_' || r == '-' || r == '.' || unicode.IsSpace(r)
}

func searchFilesContentAcrossRoots(ctx context.Context, roots, allRoots []string, query string) ([]FileContentFileGroup, bool) {
	multiRoot := len(roots) > 1
	groupsByPath := map[string]*FileContentFileGroup{}
	var order []string
	totalMatches := 0
	truncated := false

	rgBin := workspace.FindRipgrepBinary(workspace.Scope{CWD: roots[0], ExtraRoots: allRoots})
	for _, root := range roots {
		if ctx.Err() != nil || truncated {
			break
		}
		wsRoot := resolveOwningWorkspaceRoot(allRoots, root)
		wsMatcher := workspace.NewIgnoreMatcher(wsRoot)
		base := filepath.Base(root)

		addMatch := func(absPath string, lineNo int, lineText string, colFrom, colTo int) bool {
			clean := filepath.Clean(absPath)
			if wsMatcher.ShouldIgnoreAbs(clean, false) {
				return true
			}
			g := groupsByPath[clean]
			if g == nil {
				if len(order) >= maxContentSearchFiles {
					truncated = true
					return false
				}
				rel, err := filepath.Rel(root, clean)
				if err != nil {
					rel = filepath.Base(clean)
				}
				display := filepath.ToSlash(rel)
				if multiRoot {
					display = base + "/" + display
				}
				g = &FileContentFileGroup{Path: clean, Rel: display}
				groupsByPath[clean] = g
				order = append(order, clean)
			}
			if len(g.Matches) >= maxContentMatchesPerFile {
				return true
			}
			if totalMatches >= maxContentSearchMatches {
				truncated = true
				return false
			}
			g.Matches = append(g.Matches, FileContentMatch{
				Path:    clean,
				Rel:     g.Rel,
				Line:    lineNo,
				Text:    trimContentSnippet(lineText),
				ColFrom: colFrom,
				ColTo:   colTo,
			})
			totalMatches++
			return totalMatches < maxContentSearchMatches
		}

		if rgBin == "" || !searchContentWithRipgrep(ctx, rgBin, root, query, wsMatcher.DefaultIgnoredDirs(), addMatch) {
			searchContentWithGoFallback(ctx, root, query, wsMatcher, addMatch)
		}
		if totalMatches >= maxContentSearchMatches {
			truncated = true
		}
	}

	out := make([]FileContentFileGroup, 0, len(order))
	for _, p := range order {
		if g := groupsByPath[p]; g != nil && len(g.Matches) > 0 {
			out = append(out, *g)
		}
	}
	return out, truncated
}

func searchContentWithRipgrep(
	ctx context.Context,
	rgBin, root, query string,
	excludeDirs []string,
	onMatch func(absPath string, lineNo int, lineText string, colFrom, colTo int) bool,
) bool {
	rctx, cancel := context.WithCancel(ctx)
	defer cancel()
	extraGlobs := make([]string, 0, len(excludeDirs))
	for _, d := range excludeDirs {
		extraGlobs = append(extraGlobs, "!"+d)
	}
	args := workspace.BuildRipgrepArgs(workspace.RipgrepArgsSpec{
		Pattern:         query,
		Root:            root,
		OutputMode:      "content",
		CaseInsensitive: true,
		FixedStrings:    true,
		Hidden:          true,
		NoRequireGit:    true,
		Limit:           maxContentMatchesPerFile,
		ExtraGlobs:      extraGlobs,
	})
	cmd := workspace.BuildRipgrepCommand(rctx, rgBin, args)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return false
	}
	if err := cmd.Start(); err != nil {
		return false
	}
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	stoppedEarly := false
	for scanner.Scan() {
		abs, lineNo, text, spans, ok := workspace.ParseRipgrepJSONMatch(scanner.Text(), root)
		if !ok {
			continue
		}
		colFrom, colTo := 0, 0
		if len(spans) > 0 {
			colFrom, colTo = spans[0][0], spans[0][1]
		}
		if !onMatch(abs, lineNo, text, colFrom, colTo) {
			stoppedEarly = true
			cancel()
			break
		}
	}
	waitErr := cmd.Wait()
	if stoppedEarly || ctx.Err() != nil {
		return true
	}
	if scanner.Err() != nil {
		return false
	}
	if waitErr != nil {
		return isRipgrepNoMatchExit(waitErr)
	}
	return true
}

func searchContentWithGoFallback(
	ctx context.Context,
	root, query string,
	wsMatcher *workspace.IgnoreMatcher,
	onMatch func(absPath string, lineNo int, lineText string, colFrom, colTo int) bool,
) {
	qLower := strings.ToLower(query)
	walkFilesWithMatcher(ctx, root, wsMatcher, func(absPath string) bool {
		info, err := os.Stat(absPath)
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > maxContentFallbackFileSize {
			return true
		}
		raw, err := os.ReadFile(absPath)
		if err != nil || bytes.IndexByte(raw[:min(len(raw), 8192)], 0) >= 0 {
			return true
		}
		text := string(raw)
		if !utf8.ValidString(text) {
			text = strings.ToValidUTF8(text, "\uFFFD")
		}
		lines := strings.Split(text, "\n")
		for idx, line := range lines {
			if ctx.Err() != nil {
				return false
			}
			trimmedLine := strings.TrimSuffix(line, "\r")
			pos := strings.Index(strings.ToLower(trimmedLine), qLower)
			if pos < 0 {
				continue
			}
			if !onMatch(absPath, idx+1, trimmedLine, pos, pos+len(query)) {
				return false
			}
		}
		return true
	})
}

func trimContentSnippet(line string) string {
	trimmed := strings.TrimSpace(line)
	runes := []rune(trimmed)
	if len(runes) <= maxContentSnippetRunes {
		return trimmed
	}
	return string(runes[:maxContentSnippetRunes]) + "…"
}

func resolveOwningWorkspaceRoot(allowedRoots []string, scope string) string {
	cleanScope := filepath.Clean(scope)
	best := cleanScope
	bestLen := -1
	for _, root := range allowedRoots {
		cleanRoot := filepath.Clean(root)
		if !workspace.IsWithinRoots([]string{cleanRoot}, cleanScope) {
			continue
		}
		if len(cleanRoot) > bestLen {
			best = cleanRoot
			bestLen = len(cleanRoot)
		}
	}
	return best
}

func (a *view) selectedFilesBaseDir(st *TabState) string {
	if st == nil {
		return ""
	}
	if sel := st.selectedPath(); sel != "" {
		if n := st.nodeForPath(sel); n != nil {
			if n.IsDir {
				return n.Path
			}
			return filepath.Dir(n.Path)
		}
	}
	if roots := st.AllRoots(); len(roots) > 0 {
		return roots[0]
	}
	return ""
}
