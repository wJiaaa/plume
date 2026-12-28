// settings.go 定义内置浏览器宿主级配置结构 BrowserSettings 及其默认值、归一化、搜索引擎拼址与插件投影方法。
package browserdata

import "strings"

// BrowserSettings 是内置浏览器宿主级持久化配置结构（落盘至 browser.json）。
type BrowserSettings struct {
	DefaultOpenLinks    bool                 `json:"defaultOpenLinks"`
	DefaultZoom         float64              `json:"defaultZoom,omitempty"`
	SearchEngine        string               `json:"searchEngine"`
	CustomSearchURL     string               `json:"customSearchUrl,omitempty"`
	CustomSearchEngines []SearchEnginePreset `json:"customSearchEngines,omitempty"`
	StartPage           StartPageConfig      `json:"startPage,omitempty"`
	ChromeCookieSync    bool                 `json:"chromeCookieSync"`
	ChromeSyncConfirmed bool                 `json:"chromeSyncConfirmed,omitempty"`
	ChromeProfile       string               `json:"chromeProfile,omitempty"`
}

// DefaultBrowserSettings 返回初始默认浏览器设置。
func DefaultBrowserSettings() BrowserSettings {
	return BrowserSettings{
		DefaultOpenLinks: true,
		DefaultZoom:      1.0,
		SearchEngine:     DefaultSearchEngineID,
		StartPage:        DefaultStartPageConfig(),
		ChromeCookieSync: false,
	}
}

// Clone 深拷贝浏览器设置中的切片与起始页配置，防止跨线程共享底层数组。
func (s BrowserSettings) Clone() BrowserSettings {
	cp := s
	if len(s.CustomSearchEngines) > 0 {
		cp.CustomSearchEngines = append([]SearchEnginePreset(nil), s.CustomSearchEngines...)
	}
	cp.StartPage = s.StartPage.Clone()
	return cp
}

// Normalize 清洗并补齐缺失字段，确保配置始终合法。
func (s BrowserSettings) Normalize() BrowserSettings {
	out := s
	if out.DefaultZoom <= 0 {
		out.DefaultZoom = 1.0
	} else if out.DefaultZoom < 0.5 {
		out.DefaultZoom = 0.5
	} else if out.DefaultZoom > 2.0 {
		out.DefaultZoom = 2.0
	}
	reserved := []string{CustomSearchEngineID}
	for _, p := range BuiltinSearchEngines() {
		reserved = append(reserved, p.ID)
	}
	out.CustomSearchEngines = NormalizeCustomSearchEngines(out.CustomSearchEngines, reserved)
	out.SearchEngine = strings.TrimSpace(strings.ToLower(out.SearchEngine))
	validEngine := out.SearchEngine == CustomSearchEngineID
	for _, p := range BuiltinSearchEngines() {
		if p.ID == out.SearchEngine {
			validEngine = true
			break
		}
	}
	if !validEngine {
		for _, c := range out.CustomSearchEngines {
			if c.ID == out.SearchEngine {
				validEngine = true
				break
			}
		}
	}
	if !validEngine {
		out.SearchEngine = DefaultSearchEngineID
	}
	out.CustomSearchURL = strings.TrimSpace(out.CustomSearchURL)
	if out.SearchEngine == CustomSearchEngineID && out.CustomSearchURL == "" {
		out.CustomSearchURL = DefaultCustomSearchTmpl
	}
	out.ChromeProfile = strings.TrimSpace(out.ChromeProfile)
	if out.ChromeProfile != "" && !IsSafeChromeProfileDir(out.ChromeProfile) {
		out.ChromeProfile = ""
	}
	out.StartPage = out.StartPage.Normalize()
	return out
}

// SearchURL 根据当前搜索引擎设置把关键词拼成合法搜索 URL。
func (s BrowserSettings) SearchURL(query string) string {
	norm := s.Normalize()
	return BuildSearchURL(norm.SearchEngine, norm.CustomSearchURL, norm.CustomSearchEngines, query)
}

// PluginSearchEngine 将起始页选中的具名引擎投影成插件已有的单模板设置，保留本地引擎列表和原自定义 URL。
func (s BrowserSettings) PluginSearchEngine() (id, template string) {
	for _, engine := range s.CustomSearchEngines {
		if engine.ID == s.SearchEngine {
			return CustomSearchEngineID, engine.Template
		}
	}
	return s.SearchEngine, s.CustomSearchURL
}
