// router.go 实现 scheme:// 地址解析、多协议路由注册、ReadOnly 写权剥离、自动列举与行区间切片。
package resources

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

var (
	schemePattern      = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	urlPattern         = regexp.MustCompile(`(?i)^([a-z][a-z0-9-]*):\/\/(.*)$`)
	rangeSuffixPattern = regexp.MustCompile(`:(\d+)(?:-(\d+))?$`)
)

// Parse 解析 scheme://path[:from[-to]] 资源地址，自动修剪首尾空白并将 scheme 统一规范为小写。
// 不支持 #L 行号锚点，且不会误匹配 Windows 盘符路径（如 C:\Users）。
func Parse(raw string) (ParsedURL, error) {
	if strings.ContainsRune(raw, '\x00') {
		return ParsedURL{}, ErrInvalidURL
	}
	trimmedRaw := strings.TrimSpace(raw)
	if trimmedRaw == "" {
		return ParsedURL{}, ErrInvalidURL
	}
	m := urlPattern.FindStringSubmatch(trimmedRaw)
	if m == nil {
		return ParsedURL{}, ErrInvalidURL
	}
	scheme := strings.ToLower(m[1])
	rest := m[2]

	var lr *LineRange
	pathPart := rest
	if loc := rangeSuffixPattern.FindStringSubmatchIndex(rest); loc != nil {
		fromStr := rest[loc[2]:loc[3]]
		from, err := strconv.Atoi(fromStr)
		if err != nil || from < 1 {
			return ParsedURL{}, fmt.Errorf("%w: %s", ErrInvalidRange, rest[loc[0]:loc[1]])
		}
		to := from
		if loc[4] >= 0 && loc[5] >= 0 {
			toStr := rest[loc[4]:loc[5]]
			parsedTo, err := strconv.Atoi(toStr)
			if err != nil || parsedTo < from {
				return ParsedURL{}, fmt.Errorf("%w: %s", ErrInvalidRange, rest[loc[0]:loc[1]])
			}
			to = parsedTo
		}
		pathPart = rest[:loc[0]]
		if strings.Trim(pathPart, "/") == "" {
			return ParsedURL{}, fmt.Errorf("%w: range without resource path", ErrInvalidURL)
		}
		lr = &LineRange{From: from, To: to}
	}

	var segments []string
	trimmed := strings.Trim(pathPart, "/")
	if trimmed != "" {
		rawSegs := strings.Split(trimmed, "/")
		segments = make([]string, 0, len(rawSegs))
		for _, seg := range rawSegs {
			if seg != "" {
				segments = append(segments, seg)
			}
		}
	}

	return ParsedURL{
		Raw:      scheme + "://" + rest,
		Scheme:   scheme,
		Path:     pathPart,
		Segments: segments,
		Range:    lr,
	}, nil
}

// ReadOnly 包装任意 Handler 并强制剥离写入能力，确保外部/插件协议绝不可获得写权限。
func ReadOnly(h Handler) Handler {
	if h == nil {
		return nil
	}
	if _, ok := h.(readOnlyHandler); ok {
		return h
	}
	return readOnlyHandler{inner: h}
}

type readOnlyHandler struct {
	inner Handler
}

// Scheme 转发底层处理器所注册的协议名。
func (r readOnlyHandler) Scheme() string { return r.inner.Scheme() }

// Description 转发底层处理器的中文功能说明。
func (r readOnlyHandler) Description() string { return r.inner.Description() }

// Writable 始终返回 false，强制将只读包装器标记为不可写。
func (r readOnlyHandler) Writable() bool { return false }

// List 转发底层处理器的资源列举逻辑。
func (r readOnlyHandler) List(ctx context.Context, scope Scope) ([]Entry, error) {
	return r.inner.List(ctx, scope)
}

// Resolve 转发底层处理器的只读资源解析逻辑。
func (r readOnlyHandler) Resolve(ctx context.Context, parsed ParsedURL, scope Scope) (Resource, error) {
	return r.inner.Resolve(ctx, parsed, scope)
}

// Locate 转发底层处理器的宿主机本地路径定位逻辑。
func (r readOnlyHandler) Locate(ctx context.Context, parsed ParsedURL, scope Scope) (string, error) {
	return r.inner.Locate(ctx, parsed, scope)
}

// Write 拒绝一切写入并固定返回 ErrReadOnly。
func (r readOnlyHandler) Write(context.Context, ParsedURL, string, Scope) error {
	return ErrReadOnly
}

// FuncHandler 便于为 skill://、plugin://、mcp://、agent:// 等只读协议以函数回调方式快速接入路由。
type FuncHandler struct {
	SchemeName  string
	Desc        string
	ListFn      func(ctx context.Context, scope Scope) ([]Entry, error)
	ResolveFn   func(ctx context.Context, parsed ParsedURL, scope Scope) (Resource, error)
	LocateFn    func(ctx context.Context, parsed ParsedURL, scope Scope) (string, error)
	WriteFn     func(ctx context.Context, parsed ParsedURL, content string, scope Scope) error
	AllowWrites bool
}

// Scheme 返回 FuncHandler 配置的资源协议名。
func (f *FuncHandler) Scheme() string { return f.SchemeName }

// Description 返回 FuncHandler 配置的协议描述文案。
func (f *FuncHandler) Description() string { return f.Desc }

// Writable 报告当前是否允许写入且已提供非空 WriteFn 回调。
func (f *FuncHandler) Writable() bool { return f.AllowWrites && f.WriteFn != nil }

// List 调用 ListFn 枚举该协议下的资源条目，未提供回调时返回空切片。
func (f *FuncHandler) List(ctx context.Context, scope Scope) ([]Entry, error) {
	if f.ListFn == nil {
		return nil, nil
	}
	return f.ListFn(ctx, scope)
}

// Resolve 调用 ResolveFn 读取指定资源内容，未提供回调时返回 ErrNotFound。
func (f *FuncHandler) Resolve(ctx context.Context, parsed ParsedURL, scope Scope) (Resource, error) {
	if f.ResolveFn == nil {
		return Resource{}, ErrNotFound
	}
	return f.ResolveFn(ctx, parsed, scope)
}

// Locate 调用 LocateFn 解析资源对应的宿主机路径，未提供回调时返回空串。
func (f *FuncHandler) Locate(ctx context.Context, parsed ParsedURL, scope Scope) (string, error) {
	if f.LocateFn == nil {
		return "", nil
	}
	return f.LocateFn(ctx, parsed, scope)
}

// Write 在允许写入时调用 WriteFn 执行写操作，否则返回 ErrReadOnly。
func (f *FuncHandler) Write(ctx context.Context, parsed ParsedURL, content string, scope Scope) error {
	if !f.Writable() {
		return ErrReadOnly
	}
	return f.WriteFn(ctx, parsed, content, scope)
}

// Router 管理已注册的资源协议处理器并统一调度列举、解析、定位与写入。
type Router struct {
	mu           sync.RWMutex
	handlers     map[string]Handler
	authResolver SessionAuthResolver
}

// NewRouter 创建一个空的资源路由器实例。
func NewRouter() *Router {
	return &Router{
		handlers: make(map[string]Handler),
	}
}

// Register 注册内置协议处理器；除 scratch:// 外均强制剥离写权限。
func (r *Router) Register(h Handler) error {
	if h == nil {
		return ErrInvalidScheme
	}
	scheme := h.Scheme()
	if !schemePattern.MatchString(scheme) {
		return fmt.Errorf("%w: %q", ErrInvalidScheme, scheme)
	}
	if scheme != SchemeScratch {
		h = ReadOnly(h)
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.handlers[scheme]; exists {
		return fmt.Errorf("%w: %s", ErrDuplicateScheme, scheme)
	}
	r.handlers[scheme] = h
	return nil
}

// RegisterPlugin 注册第三方插件提供的资源处理器，强制经 ReadOnly 剥离写权且禁止抢注宿主保留协议。
func (r *Router) RegisterPlugin(h Handler) error {
	if h == nil {
		return ErrInvalidScheme
	}
	if isReservedBuiltinScheme(strings.ToLower(strings.TrimSpace(h.Scheme()))) {
		return fmt.Errorf("%w: plugin cannot register reserved scheme %q", ErrReadOnly, h.Scheme())
	}
	return r.Register(ReadOnly(h))
}

// Schemes 按协议名字母序返回全部已注册协议信息。
func (r *Router) Schemes() []SchemeInfo {
	r.mu.RLock()
	defer r.mu.RUnlock()

	names := make([]string, 0, len(r.handlers))
	for name := range r.handlers {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]SchemeInfo, 0, len(names))
	for _, name := range names {
		h := r.handlers[name]
		out = append(out, SchemeInfo{
			Scheme:      name,
			Description: h.Description(),
			Writable:    name == SchemeScratch && h.Writable(),
		})
	}
	return out
}

// ListScheme 列举指定已注册协议在当前作用域下的全部可发现条目，入口强制执行会话鉴权与隔离校验。
func (r *Router) ListScheme(ctx context.Context, scheme string, scope Scope) ([]Entry, error) {
	if r == nil {
		return nil, ErrUnknownScheme
	}
	norm := strings.ToLower(strings.TrimSpace(scheme))
	h, ok := r.lookup(norm)
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrUnknownScheme, norm)
	}
	effCtx, effScope, _, err := r.authorize(ctx, norm, scope)
	if err != nil {
		return nil, err
	}
	return h.List(effCtx, effScope)
}

// CanResolve 判断 raw 是否为合法的已注册资源地址（未注册的 http:// 或普通本地路径均返回 false）。
func (r *Router) CanResolve(raw string) bool {
	parsed, err := Parse(raw)
	if err != nil {
		return false
	}
	r.mu.RLock()
	_, ok := r.handlers[parsed.Scheme]
	r.mu.RUnlock()
	return ok
}

// Resolve 解析资源地址：入口强制执行会话鉴权、隔离边界与读取体积硬上限；光写 scheme:// 自动列举；带 :from[-to] 时按 1-based 闭区间切行。
func (r *Router) Resolve(ctx context.Context, raw string, scope Scope) (Resource, error) {
	parsed, err := Parse(raw)
	if err != nil {
		return Resource{}, err
	}
	h, ok := r.lookup(parsed.Scheme)
	if !ok {
		return Resource{}, fmt.Errorf("%w: %s", ErrUnknownScheme, parsed.Scheme)
	}
	effCtx, effScope, maxBytes, err := r.authorize(ctx, parsed.Scheme, scope)
	if err != nil {
		return Resource{}, err
	}

	if len(parsed.Segments) == 0 && parsed.Range == nil {
		entries, err := h.List(effCtx, effScope)
		if err != nil {
			return Resource{}, err
		}
		listing := formatListing(parsed.Scheme, entries)
		if len(listing) > maxBytes {
			return Resource{}, fmt.Errorf("%w: %s:// listing (%d > %d bytes)", ErrSizeLimitExceeded, parsed.Scheme, len(listing), maxBytes)
		}
		return Resource{
			URL:         parsed.Scheme + "://",
			Content:     listing,
			ContentType: "text/plain",
			Label:       h.Description(),
		}, nil
	}

	res, err := h.Resolve(effCtx, parsed, effScope)
	if err != nil {
		return Resource{}, err
	}
	if len(res.Content) > maxBytes {
		return Resource{}, fmt.Errorf("%w: %s (%d > %d bytes)", ErrSizeLimitExceeded, parsed.Raw, len(res.Content), maxBytes)
	}
	if parsed.Range != nil {
		sliced, err := sliceContentLines(res.Content, *parsed.Range)
		if err != nil {
			return Resource{}, err
		}
		res.Content = sliced
		res.URL = parsed.Raw
	} else if res.URL == "" {
		res.URL = parsed.Raw
	}
	return res, nil
}

// Locate 将资源地址映射为底层磁盘绝对路径；带行号区间或虚拟资源时返回空字符串。
func (r *Router) Locate(ctx context.Context, raw string, scope Scope) (string, error) {
	parsed, err := Parse(raw)
	if err != nil {
		return "", err
	}
	h, ok := r.lookup(parsed.Scheme)
	if !ok {
		return "", fmt.Errorf("%w: %s", ErrUnknownScheme, parsed.Scheme)
	}
	effCtx, effScope, _, err := r.authorize(ctx, parsed.Scheme, scope)
	if err != nil {
		return "", err
	}
	if len(parsed.Segments) == 0 || parsed.Range != nil {
		return "", nil
	}
	return h.Locate(effCtx, parsed, effScope)
}

// Write 向可写资源协议（全局仅限 scratch://）写入内容。
func (r *Router) Write(ctx context.Context, raw, content string, scope Scope) error {
	parsed, err := Parse(raw)
	if err != nil {
		return err
	}
	if len(parsed.Segments) == 0 || parsed.Range != nil {
		return ErrInvalidURL
	}
	h, ok := r.lookup(parsed.Scheme)
	if !ok {
		return fmt.Errorf("%w: %s", ErrUnknownScheme, parsed.Scheme)
	}
	if parsed.Scheme != SchemeScratch || !h.Writable() {
		return fmt.Errorf("%w: %s://", ErrReadOnly, parsed.Scheme)
	}
	effCtx, effScope, _, err := r.authorize(ctx, parsed.Scheme, scope)
	if err != nil {
		return err
	}
	return h.Write(effCtx, parsed, content, effScope)
}

func (r *Router) lookup(scheme string) (Handler, bool) {
	r.mu.RLock()
	h, ok := r.handlers[scheme]
	r.mu.RUnlock()
	return h, ok
}

func formatListing(scheme string, entries []Entry) string {
	if len(entries) == 0 {
		return fmt.Sprintf("（%s:// 下面暂时没有东西）", scheme)
	}
	var b strings.Builder
	for i, e := range entries {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString("- ")
		b.WriteString(e.Value)
		if desc := strings.TrimSpace(e.Description); desc != "" {
			b.WriteString(": ")
			b.WriteString(desc)
		}
	}
	return b.String()
}

func sliceContentLines(content string, lr LineRange) (string, error) {
	lines := splitLines(content)
	if len(lines) == 0 || lr.From > len(lines) {
		return "", fmt.Errorf("%w: line %d exceeds total %d", ErrOffsetOutOfRange, lr.From, len(lines))
	}
	end := lr.To
	if end > len(lines) {
		end = len(lines)
	}
	return strings.Join(lines[lr.From-1:end], "\n"), nil
}
