// resolve_search.go 提供内置路由工厂与供 grep/glob 复用的全协议 scheme:// 检索目标解析及内存虚拟匹配辅助。
package resources

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"plume/internal/core/workspace/scratch"
)

const (
	maxVirtualSearchFiles = 200
	maxVirtualSearchBytes = 16 * 1024 * 1024
)

// BuiltinOptions 汇总 NewDefaultRouter 注册全部内置资源协议所需依赖。
type BuiltinOptions struct {
	Scratch   *scratch.Manager
	Artifacts *scratch.ArtifactStore
	Sessions  SessionProvider
}

// NewDefaultRouter 构造并注册所有已提供依赖的内置协议（scratch://、artifact://、session://）。
func NewDefaultRouter(opts BuiltinOptions) (*Router, error) {
	r := NewRouter()
	if opts.Scratch != nil {
		if err := r.Register(NewScratchHandler(opts.Scratch)); err != nil {
			return nil, err
		}
	}
	artStore := opts.Artifacts
	if artStore == nil && opts.Scratch != nil {
		artStore = opts.Scratch.Artifacts()
	}
	if artStore != nil {
		if err := r.Register(NewArtifactHandler(artStore)); err != nil {
			return nil, err
		}
	}
	if opts.Sessions != nil {
		if err := r.Register(NewSessionHandler(opts.Sessions)); err != nil {
			return nil, err
		}
	}
	return r, nil
}

// SearchFile 描述可供 grep/glob 在内存中检索的单个虚拟资源文档。
type SearchFile struct {
	URL         string
	RelPath     string
	Description string
	Content     string
}

// SearchTarget 描述已注册 scheme:// 资源经解析后的检索目标：
// 要么映射为本机磁盘目录/文件（LocalPath 非空），要么展开为内存虚拟文档集合（Virtual 为 true）。
type SearchTarget struct {
	Scheme    string
	URLBase   string
	LocalPath string
	Virtual   bool
	Files     []SearchFile
}

type rootLocator interface {
	LocateRoot(scope Scope) (string, error)
}

func unwrapRootLocator(h Handler) (rootLocator, bool) {
	if ro, ok := h.(readOnlyHandler); ok {
		h = ro.inner
	}
	rl, ok := h.(rootLocator)
	return rl, ok
}

// ResolveSearchTarget 将任意已注册 scheme:// 地址解析为可被 glob/grep 搜索的磁盘目标或内存虚拟文档列表。
// 若 raw 非已注册协议（含普通磁盘路径或未注册的 http://），返回 handled=false 且 err=nil。
func (r *Router) ResolveSearchTarget(ctx context.Context, raw string, scope Scope, includeContent bool) (SearchTarget, bool, error) {
	if r == nil || !r.CanResolve(raw) {
		return SearchTarget{}, false, nil
	}
	parsed, err := Parse(raw)
	if err != nil {
		return SearchTarget{}, true, err
	}
	h, ok := r.lookup(parsed.Scheme)
	if !ok {
		return SearchTarget{}, false, nil
	}
	effCtx, effScope, _, err := r.authorize(ctx, parsed.Scheme, scope)
	if err != nil {
		return SearchTarget{}, true, err
	}
	if parsed.Range != nil {
		res, err := r.Resolve(effCtx, raw, effScope)
		if err != nil {
			return SearchTarget{}, true, err
		}
		return SearchTarget{
			Scheme:  parsed.Scheme,
			URLBase: res.URL,
			Virtual: true,
			Files: []SearchFile{{
				URL:     res.URL,
				RelPath: strings.Trim(parsed.Path, "/"),
				Content: res.Content,
			}},
		}, true, nil
	}

	if len(parsed.Segments) == 0 {
		if rl, ok := unwrapRootLocator(h); ok {
			dir, err := rl.LocateRoot(effScope)
			if err != nil {
				return SearchTarget{}, true, err
			}
			info, serr := os.Stat(dir)
			if serr == nil && info.IsDir() {
				return SearchTarget{
					Scheme:    parsed.Scheme,
					URLBase:   parsed.Scheme + "://",
					LocalPath: dir,
				}, true, nil
			}
			if errors.Is(serr, os.ErrNotExist) {
				return SearchTarget{
					Scheme:  parsed.Scheme,
					URLBase: parsed.Scheme + "://",
					Virtual: true,
				}, true, nil
			}
			if serr != nil {
				return SearchTarget{}, true, serr
			}
		}
		entries, err := h.List(effCtx, effScope)
		if err != nil {
			return SearchTarget{}, true, err
		}
		files := r.collectVirtualFiles(effCtx, parsed.Scheme, parsed.Scheme+"://", entries, effScope, includeContent)
		return SearchTarget{
			Scheme:  parsed.Scheme,
			URLBase: parsed.Scheme + "://",
			Virtual: true,
			Files:   files,
		}, true, nil
	}

	// 有路径段：优先尝试 Locate 映射真实磁盘目录（如 scratch://sub、skill://<name>）。
	loc, locErr := h.Locate(effCtx, parsed, effScope)
	if locErr != nil {
		return SearchTarget{}, true, locErr
	}
	cleanPath := strings.Trim(parsed.Path, "/")
	baseURL := parsed.Scheme + "://" + cleanPath
	if loc != "" {
		info, serr := os.Stat(loc)
		if serr == nil {
			if info.IsDir() || parsed.Scheme == SchemeScratch {
				urlBase := baseURL
				if info.IsDir() {
					urlBase += "/"
				}
				return SearchTarget{
					Scheme:    parsed.Scheme,
					URLBase:   urlBase,
					LocalPath: loc,
				}, true, nil
			}
			// 非 scratch 单文件（如 artifact://<id>、skill://<name>/ref.md）：保留规范 URI 以供模型直接回传 read。
			file := SearchFile{URL: baseURL, RelPath: cleanPath}
			if includeContent {
				res, rerr := r.Resolve(effCtx, raw, effScope)
				if rerr != nil {
					return SearchTarget{}, true, rerr
				}
				if res.URL != "" {
					file.URL = res.URL
				}
				file.Content = res.Content
			}
			return SearchTarget{
				Scheme:  parsed.Scheme,
				URLBase: file.URL,
				Virtual: true,
				Files:   []SearchFile{file},
			}, true, nil
		}
		if parsed.Scheme == SchemeScratch {
			return SearchTarget{}, true, serr
		}
	}

	// 虚拟协议带前缀（如 mcp://github）：优先检查 List 中是否存在该前缀下的子资源。
	if entries, lerr := h.List(effCtx, effScope); lerr == nil && len(entries) > 0 {
		prefix := baseURL + "/"
		var matched []Entry
		for _, e := range entries {
			if strings.HasPrefix(e.Value, prefix) {
				matched = append(matched, e)
			}
		}
		if len(matched) > 0 {
			files := r.collectVirtualFiles(effCtx, parsed.Scheme, prefix, matched, effScope, includeContent)
			return SearchTarget{
				Scheme:  parsed.Scheme,
				URLBase: prefix,
				Virtual: true,
				Files:   files,
			}, true, nil
		}
	}

	// 单虚拟资源直解（如 session://<id>、mcp://<server>/<uri>）。
	res, err := r.Resolve(effCtx, raw, effScope)
	if err != nil {
		return SearchTarget{}, true, err
	}
	url := res.URL
	if url == "" {
		url = baseURL
	}
	return SearchTarget{
		Scheme:  parsed.Scheme,
		URLBase: url,
		Virtual: true,
		Files: []SearchFile{{
			URL:     url,
			RelPath: cleanPath,
			Content: res.Content,
		}},
	}, true, nil
}

func (r *Router) collectVirtualFiles(ctx context.Context, scheme, stripPrefix string, entries []Entry, scope Scope, includeContent bool) []SearchFile {
	files := make([]SearchFile, 0, min(len(entries), maxVirtualSearchFiles))
	totalBytes := 0
	for _, e := range entries {
		if ctx.Err() != nil || len(files) >= maxVirtualSearchFiles {
			break
		}
		val := strings.TrimSpace(e.Value)
		if val == "" {
			continue
		}
		rel := strings.TrimPrefix(val, stripPrefix)
		if rel == val {
			rel = strings.TrimLeft(strings.TrimPrefix(val, scheme+"://"), "/")
		}
		rel = strings.TrimLeft(rel, "/")
		sf := SearchFile{
			URL:         val,
			RelPath:     rel,
			Description: e.Description,
		}
		if includeContent {
			if totalBytes >= maxVirtualSearchBytes {
				break
			}
			res, err := r.Resolve(ctx, val, scope)
			if err != nil {
				continue
			}
			if res.URL != "" {
				sf.URL = res.URL
			}
			sf.Content = res.Content
			totalBytes += len(res.Content)
		}
		files = append(files, sf)
	}
	return files
}

// SplitGlobURI 在 path 为空且 pattern 以已注册 scheme:// 开头时拆分出搜索根 URI 与相对通配模式。
func SplitGlobURI(r *Router, rawPath, rawPat string) (pathOut, patOut string, split bool) {
	if r == nil || strings.TrimSpace(rawPath) != "" {
		return rawPath, rawPat, false
	}
	trimmed := strings.TrimSpace(rawPat)
	if !r.CanResolve(trimmed) {
		return rawPath, rawPat, false
	}
	parsed, err := Parse(trimmed)
	if err != nil {
		return rawPath, rawPat, false
	}
	rest := strings.TrimLeft(parsed.Path, "/")
	if rest == "" {
		return parsed.Scheme + "://", "*", true
	}
	parts := strings.Split(rest, "/")
	splitIdx := len(parts)
	for i, seg := range parts {
		if strings.ContainsAny(seg, "*?[{") {
			splitIdx = i
			break
		}
	}
	if splitIdx == 0 {
		return parsed.Scheme + "://", rest, true
	}
	if splitIdx < len(parts) {
		prefix := parsed.Scheme + "://" + strings.Join(parts[:splitIdx], "/")
		return prefix, strings.Join(parts[splitIdx:], "/"), true
	}
	return parsed.Scheme + "://", rest, true
}

// FormatLocalURI 将位于 LocalPath 下的真实磁盘文件路径还原为规范 scheme:// URI。
func (t SearchTarget) FormatLocalURI(absPath string) string {
	if t.LocalPath == "" || t.URLBase == "" {
		return absPath
	}
	rel, err := filepath.Rel(t.LocalPath, absPath)
	if err != nil || rel == "." || rel == "" {
		return strings.TrimRight(t.URLBase, "/")
	}
	slash := filepath.ToSlash(rel)
	base := t.URLBase
	if !strings.HasSuffix(base, "://") && !strings.HasSuffix(base, "/") {
		base += "/"
	}
	return base + strings.TrimLeft(slash, "/")
}
