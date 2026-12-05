// Package dailyquote 提供 plume.daily-quote「每日一句」内置插件的纯领域语录库与可选异步刷新服务。
// 本包零 GUI 依赖，属于 DOMAIN_OR_BASE 领域层。
package dailyquote

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	// PluginID 是每日一句内置插件的保留插件 ID。
	PluginID = "plume.daily-quote"
	// DefaultRefreshTimeout 限制远端语录拉取的最大等待时间，超时立即回退不拖慢欢迎页。
	DefaultRefreshTimeout = 2500 * time.Millisecond
)

var zhQuotes = []string{
	"把复杂的问题拆小，答案往往就在第一步里。",
	"清晰的代码，是写给未来的自己和同伴的信。",
	"少即是多，安静的工具更能陪你走得远。",
	"先把事情做对，再把事情做快。",
	"好设计不是没有东西可加，而是没有东西可减。",
	"每一次复盘，都在为下一次从容留出余地。",
	"稳健的系统来自对边界条件的温柔尊重。",
	"把重复交给机器，把思考留给自己。",
	"慢一点没关系，方向对了每一步都算数。",
	"好的命名能省下十行注释。",
	"先验证假设，再投入重写。",
	"细节处见克制，克制处见质感。",
	"一行精准的测试，胜过一页口头保证。",
	"让信息安静呈现，让焦点回到创作本身。",
	"每一次微小的整理，都在降低明天的摩擦力。",
	"今天也从一件最重要的小事开始。",
}

var enQuotes = []string{
	"Break the hard problem down; the answer often hides in step one.",
	"Clear code is a kind letter written to your future self.",
	"Quiet tools stay out of the way and carry you further.",
	"Make it right first, then make it fast.",
	"Good design is finished when nothing else can be removed.",
	"Respect the edge cases and the whole system stays calm.",
	"Hand repetition to the machine; keep judgment for yourself.",
	"A clear name saves ten lines of explanation.",
	"Verify the assumption before rewriting the world.",
	"Restraint in the details is where craft lives.",
	"One honest regression test outlives a page of promises.",
	"Start today with one small thing that truly matters.",
	"Steady iteration beats heroic midnight rewrites.",
	"Simplicity is reliability in disguise.",
	"Leave every file slightly clearer than you found it.",
	"Keep the surface calm so the work can speak.",
}

// PickBuiltin 按语言与日期确定性地挑选一条精选双语语录。
func PickBuiltin(locale string, now time.Time) string {
	list := enQuotes
	if isChineseLocale(locale) {
		list = zhQuotes
	}
	if len(list) == 0 {
		return ""
	}
	dayIndex := now.Year()*366 + now.YearDay()
	if dayIndex < 0 {
		dayIndex = -dayIndex
	}
	return list[dayIndex%len(list)]
}

func isChineseLocale(locale string) bool {
	low := strings.ToLower(strings.TrimSpace(locale))
	return strings.HasPrefix(low, "zh")
}

// Fetcher 定义可选的异步远端语录抓取函数。
type Fetcher func(ctx context.Context, locale string) (string, error)

// Options 控制每日一句服务的刷新策略与测试注入点。
type Options struct {
	RemoteURL         string
	Timeout           time.Duration
	Fetcher           Fetcher
	FallbackToBuiltin *bool // nil 默认 true（远端失败或超时回退内置语录）；false 时失败返回空值由欢迎页回退默认副标题
	Clock             func() time.Time
}

// Service 管理每日一句的内存缓存、按语言与本地日期隔离的单飞异步刷新与超时回退。
type Service struct {
	mu                sync.Mutex
	opts              Options
	gen               uint64 // Reset 世代守卫，防止在途 Refresh 在 Reset 后回写脏缓存
	ready             map[string]bool
	quotes            map[string]string
	inflight          map[string]bool
	fallbackToBuiltin bool
}

// NewService 构造线程安全的每日一句服务。
func NewService(opts Options) *Service {
	if opts.Timeout <= 0 {
		opts.Timeout = DefaultRefreshTimeout
	}
	if opts.Clock == nil {
		opts.Clock = time.Now
	}
	fb := true
	if opts.FallbackToBuiltin != nil {
		fb = *opts.FallbackToBuiltin
	}
	return &Service{
		opts:              opts,
		ready:             map[string]bool{},
		quotes:            map[string]string{},
		inflight:          map[string]bool{},
		fallbackToBuiltin: fb,
	}
}

func normalizeLocaleKey(locale string) string {
	if isChineseLocale(locale) {
		return "zh-Hans"
	}
	return "en"
}

func (s *Service) cacheKeyLocked(locale string) (localeKey, dayKey string, now time.Time) {
	localeKey = normalizeLocaleKey(locale)
	now = s.opts.Clock()
	dayKey = localeKey + "|" + now.Format("2006-01-02")
	return localeKey, dayKey, now
}

// Current 查询给定语言在当前本地日期下是否已完成准备并返回对应语录。
// 尚未刷新完成或已跨零点进入新日期时返回 ("", false)，让欢迎页触发刷新并保留占位防抖。
func (s *Service) Current(locale string) (text string, ready bool) {
	if s == nil {
		return "", true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, key, _ := s.cacheKeyLocked(locale)
	if !s.ready[key] {
		return "", false
	}
	return s.quotes[key], true
}

// Refresh 同步或异步刷新目标语言当日的语录（带世代守卫、单飞去重与超时兜底）；onDone 在有效状态就绪后调用。
func (s *Service) Refresh(ctx context.Context, locale string, onDone func()) {
	if s == nil {
		return
	}
	s.mu.Lock()
	localeKey, key, now := s.cacheKeyLocked(locale)
	if s.ready[key] || s.inflight[key] {
		s.mu.Unlock()
		return
	}
	s.inflight[key] = true
	myGen := s.gen
	opts := s.opts
	fb := s.fallbackToBuiltin
	s.mu.Unlock()

	if ctx == nil {
		ctx = context.Background()
	}
	go func() {
		rctx, cancel := context.WithTimeout(ctx, opts.Timeout)
		defer cancel()

		var text string
		fetcher := opts.Fetcher
		if fetcher == nil && strings.TrimSpace(opts.RemoteURL) != "" {
			fetcher = defaultHTTPFetcher(opts.RemoteURL)
		}
		if fetcher != nil {
			if got, err := fetcher(rctx, localeKey); err == nil {
				text = sanitizeQuote(got)
			}
			if text == "" && fb {
				text = PickBuiltin(localeKey, now)
			}
		} else {
			text = PickBuiltin(localeKey, now)
		}

		s.mu.Lock()
		if s.gen != myGen {
			s.mu.Unlock()
			return
		}
		delete(s.inflight, key)
		// 清理同语言历史日期条目，避免常驻进程随跨日累计增长。
		prefix := localeKey + "|"
		for k := range s.ready {
			if k != key && strings.HasPrefix(k, prefix) {
				delete(s.ready, k)
				delete(s.quotes, k)
			}
		}
		s.quotes[key] = text
		s.ready[key] = true
		s.mu.Unlock()

		if onDone != nil {
			onDone()
		}
	}()
}

// Reset 清空已缓存语录并递增世代号（阻止 Reset 前的在途 Refresh 回写污染新状态）。
func (s *Service) Reset() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.gen++
	clear(s.ready)
	clear(s.quotes)
	clear(s.inflight)
	s.mu.Unlock()
}

func sanitizeQuote(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	runes := []rune(s)
	if len(runes) > 120 {
		s = strings.TrimSpace(string(runes[:120])) + "…"
	}
	return s
}

func defaultHTTPFetcher(endpoint string) Fetcher {
	return func(ctx context.Context, _ string) (string, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return "", err
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return "", err
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return "", io.EOF
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 16*1024))
		if err != nil {
			return "", err
		}
		var payload struct {
			Text     string `json:"text"`
			Quote    string `json:"quote"`
			Content  string `json:"content"`
			Hitokoto string `json:"hitokoto"`
		}
		if err := json.Unmarshal(body, &payload); err == nil {
			for _, cand := range []string{payload.Text, payload.Quote, payload.Content, payload.Hitokoto} {
				if clean := strings.TrimSpace(cand); clean != "" {
					return clean, nil
				}
			}
		}
		return strings.TrimSpace(string(body)), nil
	}
}
