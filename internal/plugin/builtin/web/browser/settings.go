// settings.go 负责内置浏览器配置（默认打开链接、搜索引擎、书签列表、macOS Chrome Cookie 同步开关）
// 在 <dataDir>/plugins-data/plume.browser/browser.json 的并发安全读写与 0600 原子落盘。
package browser

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const (
	settingsFileName  = "browser.json"
	maxBookmarkCount  = 200
	defaultEngineID   = "bing"
	customEngineID    = "custom"
	defaultCustomTmpl = "https://www.bing.com/search?q=%s"
)

// SearchEnginePreset 描述内置搜索引擎选项。
type SearchEnginePreset struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Template string `json:"template"`
}

// BuiltinSearchEngines 返回所有预置搜索引擎（默认必应，兼容国内直连与代理环境）。
func BuiltinSearchEngines() []SearchEnginePreset {
	return []SearchEnginePreset{
		{ID: "bing", Name: "Bing", Template: "https://www.bing.com/search?q=%s"},
		{ID: "google", Name: "Google", Template: "https://www.google.com/search?q=%s"},
		{ID: "duckduckgo", Name: "DuckDuckGo", Template: "https://duckduckgo.com/?q=%s"},
		{ID: "baidu", Name: "Baidu", Template: "https://www.baidu.com/s?wd=%s"},
	}
}

// Bookmark 描述一条用户收藏的书签条目。
type Bookmark struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	URL   string `json:"url"`
}

// Settings 是 plume.browser 持久化配置结构。
type Settings struct {
	// DefaultOpenLinks 为 true 时应用内 http/https 链接优先在内置浏览器打开（Shift 点击始终走系统浏览器）。
	DefaultOpenLinks bool `json:"defaultOpenLinks"`
	// SearchEngine 为预置搜索引擎 ID（google|bing|duckduckgo|baidu|custom）。
	SearchEngine string `json:"searchEngine"`
	// CustomSearchURL 仅在 SearchEngine == "custom" 时生效，包含 %s 或 {query} 占位符。
	CustomSearchURL string `json:"customSearchUrl,omitempty"`
	// Bookmarks 保存用户收藏的网址书签。
	Bookmarks []Bookmark `json:"bookmarks,omitempty"`
	// ChromeCookieSync 控制 macOS 下是否启用单向 Chrome Cookie 同步（默认关闭）。
	ChromeCookieSync bool `json:"chromeCookieSync"`
	// ChromeProfile 指定 macOS Chrome 配置目录名（默认 "Default"）。
	ChromeProfile string `json:"chromeProfile,omitempty"`
}

// DefaultSettings 返回初始默认浏览器设置。
func DefaultSettings() Settings {
	return Settings{
		DefaultOpenLinks: true,
		SearchEngine:     defaultEngineID,
		ChromeCookieSync: false,
		ChromeProfile:    "Default",
	}
}

// Normalize 清洗并补齐缺失字段，确保配置始终合法。
func (s Settings) Normalize() Settings {
	out := s
	out.SearchEngine = strings.TrimSpace(strings.ToLower(out.SearchEngine))
	validEngine := out.SearchEngine == customEngineID
	for _, p := range BuiltinSearchEngines() {
		if p.ID == out.SearchEngine {
			validEngine = true
			break
		}
	}
	if !validEngine {
		out.SearchEngine = defaultEngineID
	}
	out.CustomSearchURL = strings.TrimSpace(out.CustomSearchURL)
	if out.SearchEngine == customEngineID && out.CustomSearchURL == "" {
		out.CustomSearchURL = defaultCustomTmpl
	}
	out.ChromeProfile = strings.TrimSpace(out.ChromeProfile)
	if out.ChromeProfile == "" {
		out.ChromeProfile = "Default"
	}
	if len(out.Bookmarks) > 0 {
		seen := make(map[string]struct{}, len(out.Bookmarks))
		cleaned := make([]Bookmark, 0, min(len(out.Bookmarks), maxBookmarkCount))
		for i, bm := range out.Bookmarks {
			u := strings.TrimSpace(bm.URL)
			if u == "" {
				continue
			}
			key := strings.ToLower(u)
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			id := strings.TrimSpace(bm.ID)
			if id == "" {
				id = fmt.Sprintf("bm-%d", i+1)
			}
			title := strings.TrimSpace(bm.Title)
			if title == "" {
				title = u
			}
			cleaned = append(cleaned, Bookmark{ID: id, Title: title, URL: u})
			if len(cleaned) >= maxBookmarkCount {
				break
			}
		}
		out.Bookmarks = cleaned
	}
	return out
}

// SearchURL 根据当前搜索引擎设置把关键词拼成合法搜索 URL。
func (s Settings) SearchURL(query string) string {
	norm := s.Normalize()
	q := url.QueryEscape(strings.TrimSpace(query))
	tmpl := defaultCustomTmpl
	if norm.SearchEngine == customEngineID && norm.CustomSearchURL != "" {
		tmpl = norm.CustomSearchURL
	} else {
		for _, p := range BuiltinSearchEngines() {
			if p.ID == norm.SearchEngine {
				tmpl = p.Template
				break
			}
		}
	}
	switch {
	case strings.Contains(tmpl, "{query}"):
		return strings.ReplaceAll(tmpl, "{query}", q)
	case strings.Contains(tmpl, "%s"):
		return strings.ReplaceAll(tmpl, "%s", q)
	default:
		sep := "?"
		if strings.Contains(tmpl, "?") {
			sep = "&"
		}
		return tmpl + sep + "q=" + q
	}
}

// SettingsStore 提供线程安全的 browser.json 读写与变更通知。
type SettingsStore struct {
	mu       sync.RWMutex
	path     string
	cur      Settings
	onChange func(Settings)
}

// SettingsFilePath 返回指定 dataDir 下的 browser.json 完整路径。
func SettingsFilePath(dataDir string) string {
	base := strings.TrimSpace(dataDir)
	if base == "" {
		return ""
	}
	return filepath.Join(base, "plugins-data", PluginID, settingsFileName)
}

// NewSettingsStore 创建配置存储并尝试从磁盘加载既有配置；文件不存在时采用默认值。
func NewSettingsStore(dataDir string) *SettingsStore {
	s := &SettingsStore{
		path: SettingsFilePath(dataDir),
		cur:  DefaultSettings(),
	}
	if s.path != "" {
		_ = s.Reload()
	}
	return s
}

// SetOnChange 注册配置变更回调。
func (s *SettingsStore) SetOnChange(fn func(Settings)) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.onChange = fn
	s.mu.Unlock()
}

// Path 返回配置文件落盘路径。
func (s *SettingsStore) Path() string {
	if s == nil {
		return ""
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.path
}

// Get 返回当前设置的深拷贝快照。
func (s *SettingsStore) Get() Settings {
	if s == nil {
		return DefaultSettings()
	}
	s.mu.RLock()
	cp := s.cur
	if len(s.cur.Bookmarks) > 0 {
		cp.Bookmarks = append([]Bookmark(nil), s.cur.Bookmarks...)
	}
	s.mu.RUnlock()
	return cp
}

// Reload 从磁盘重新读取配置。
func (s *SettingsStore) Reload() error {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	p := s.path
	s.mu.RUnlock()
	if p == "" {
		return nil
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	var loaded Settings
	if err := json.Unmarshal(raw, &loaded); err != nil {
		return err
	}
	s.mu.Lock()
	s.cur = loaded.Normalize()
	s.mu.Unlock()
	return nil
}

// Update 原子修改配置并写盘，随后触发变更回调。
func (s *SettingsStore) Update(fn func(*Settings)) (Settings, error) {
	if s == nil {
		st := DefaultSettings()
		if fn != nil {
			fn(&st)
		}
		return st.Normalize(), nil
	}
	s.mu.Lock()
	next := s.cur
	if len(s.cur.Bookmarks) > 0 {
		next.Bookmarks = append([]Bookmark(nil), s.cur.Bookmarks...)
	}
	if fn != nil {
		fn(&next)
	}
	next = next.Normalize()
	s.cur = next
	p := s.path
	cb := s.onChange
	err := writeSettingsAtomic(p, next)
	s.mu.Unlock()
	if cb != nil {
		cb(next)
	}
	return next, err
}

// AddBookmark 新增或更新一条书签（按 URL 忽略大小写去重）。
func (s *SettingsStore) AddBookmark(title, rawURL string) (Settings, error) {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		return s.Get(), errors.New("browser: empty bookmark url")
	}
	return s.Update(func(st *Settings) {
		key := strings.ToLower(u)
		for i := range st.Bookmarks {
			if strings.ToLower(st.Bookmarks[i].URL) == key {
				if t := strings.TrimSpace(title); t != "" {
					st.Bookmarks[i].Title = t
				}
				return
			}
		}
		t := strings.TrimSpace(title)
		if t == "" {
			t = u
		}
		st.Bookmarks = append(st.Bookmarks, Bookmark{
			ID:    fmt.Sprintf("bm-%d", len(st.Bookmarks)+1),
			Title: t,
			URL:   u,
		})
	})
}

// RemoveBookmark 按 ID 或 URL 删除书签。
func (s *SettingsStore) RemoveBookmark(idOrURL string) (Settings, error) {
	key := strings.TrimSpace(idOrURL)
	return s.Update(func(st *Settings) {
		kept := st.Bookmarks[:0]
		for _, bm := range st.Bookmarks {
			if bm.ID == key || strings.EqualFold(bm.URL, key) {
				continue
			}
			kept = append(kept, bm)
		}
		st.Bookmarks = kept
	})
}

// HasBookmark 报告给定 URL 是否已收藏。
func (s *SettingsStore) HasBookmark(rawURL string) bool {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		return false
	}
	for _, bm := range s.Get().Bookmarks {
		if strings.EqualFold(bm.URL, u) {
			return true
		}
	}
	return false
}

// MatchBookmarks 按标题或 URL 子串检索书签（供地址栏联想使用）。
func (s *SettingsStore) MatchBookmarks(query string, limit int) []Bookmark {
	if limit <= 0 {
		limit = 6
	}
	q := strings.ToLower(strings.TrimSpace(query))
	all := s.Get().Bookmarks
	out := make([]Bookmark, 0, min(limit, len(all)))
	for _, bm := range all {
		if q == "" ||
			strings.Contains(strings.ToLower(bm.Title), q) ||
			strings.Contains(strings.ToLower(bm.URL), q) {
			out = append(out, bm)
			if len(out) >= limit {
				break
			}
		}
	}
	return out
}

func writeSettingsAtomic(path string, st Settings) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	body, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".browser-settings-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(body); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}
