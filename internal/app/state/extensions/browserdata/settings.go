// settings.go 定义内置浏览器宿主级配置结构 BrowserSettings 及其默认值、归一化与搜索引擎拼址方法。
package browserdata

import "strings"

// BrowserSettings 是内置浏览器宿主级持久化配置结构（落盘至 browser.json）。
type BrowserSettings struct {
	DefaultOpenLinks    bool                 `json:"defaultOpenLinks"`
	DefaultZoom         float64              `json:"defaultZoom,omitempty"`
	SearchEngine        string               `json:"searchEngine"`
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
	var reserved []string
	for _, p := range BuiltinSearchEngines() {
		reserved = append(reserved, p.ID)
	}
	out.CustomSearchEngines = NormalizeCustomSearchEngines(out.CustomSearchEngines, reserved)
	out.SearchEngine = strings.TrimSpace(strings.ToLower(out.SearchEngine))
	validEngine := false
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
	return BuildSearchURL(norm.SearchEngine, norm.CustomSearchEngines, query)
}

// AllSearchEngines 返回「内置 + 自定义」单轨搜索引擎列表。
func (s BrowserSettings) AllSearchEngines() []SearchEnginePreset {
	norm := s.Normalize()
	return AllSearchEngines(norm.CustomSearchEngines)
}

// ActiveSearchEngine 返回当前生效的搜索引擎定义（命中内置或自定义列表，未命中时回退默认必应）。
func (s BrowserSettings) ActiveSearchEngine() SearchEnginePreset {
	norm := s.Normalize()
	if eng, ok := FindSearchEngine(norm.SearchEngine, norm.CustomSearchEngines); ok {
		return eng
	}
	return BuiltinSearchEngines()[0]
}

// SearchEngineName 按 ID 在内置与自定义引擎列表中解析展示名称。
func (s BrowserSettings) SearchEngineName(id string) string {
	if eng, ok := FindSearchEngine(id, s.CustomSearchEngines); ok {
		return eng.Name
	}
	return SearchEngineLabel(id)
}

// IsBookmarked 判断指定网址是否已存在于 browser.json 单轨收藏/起始页快捷入口中。
func (s BrowserSettings) IsBookmarked(rawURL string) bool {
	_, ok := FindStartPageAppByURL(s.StartPage.Apps, rawURL)
	return ok
}

// FindBookmark 按规范化网址在 browser.json 单轨收藏/起始页快捷入口中查找条目。
func (s BrowserSettings) FindBookmark(rawURL string) (StartPageApp, bool) {
	return FindStartPageAppByURL(s.StartPage.Apps, rawURL)
}

// SaveStartPageApp 新增或更新单轨起始页收藏/快捷入口条目。
func (s *BrowserSettings) SaveStartPageApp(app StartPageApp) (StartPageApp, error) {
	s.StartPage.AppsInitialized = true
	saved, next, err := UpsertStartPageApp(s.StartPage.Apps, app)
	if err != nil {
		return StartPageApp{}, err
	}
	s.StartPage.Apps = next
	return saved, nil
}

// ToggleBookmark 一键切换网址收藏状态并原地更新 StartPage.Apps。
func (s *BrowserSettings) ToggleBookmark(title, rawURL string) (bool, StartPageApp, error) {
	s.StartPage.AppsInitialized = true
	added, item, next, err := ToggleStartPageAppInSlice(s.StartPage.Apps, title, rawURL)
	if err != nil {
		return false, StartPageApp{}, err
	}
	s.StartPage.Apps = next
	return added, item, nil
}

// DeleteStartPageApp 按 ID 删除单轨起始页收藏/快捷入口条目。
func (s *BrowserSettings) DeleteStartPageApp(id string) {
	s.StartPage.AppsInitialized = true
	s.StartPage.Apps = DeleteStartPageAppFromSlice(s.StartPage.Apps, id)
}

// ReorderStartPageApps 将 fromID 对应的收藏/快捷入口移动到 toID 所在位置。
func (s *BrowserSettings) ReorderStartPageApps(fromID, toID string) {
	s.StartPage.Apps = ReorderStartPageAppsInSlice(s.StartPage.Apps, fromID, toID)
}

// AddCustomSearchEngine 校验并追加自定义搜索引擎，可选同步设为当前引擎。
func (s *BrowserSettings) AddCustomSearchEngine(name, template string, activate bool) (SearchEnginePreset, error) {
	created, next, err := AddCustomSearchEngineToSlice(s.CustomSearchEngines, name, template)
	if err != nil {
		return SearchEnginePreset{}, err
	}
	s.CustomSearchEngines = next
	if activate {
		s.SearchEngine = created.ID
	}
	return created, nil
}

// UpdateCustomSearchEngine 按 ID 更新已有自定义搜索引擎的名称与模板。
func (s *BrowserSettings) UpdateCustomSearchEngine(id, name, template string) (SearchEnginePreset, error) {
	updated, next, err := UpdateCustomSearchEngineInSlice(s.CustomSearchEngines, id, name, template)
	if err != nil {
		return SearchEnginePreset{}, err
	}
	s.CustomSearchEngines = next
	return updated, nil
}

// RemoveCustomSearchEngine 删除自定义搜索引擎；若恰好为当前引擎则自动回退默认搜索引擎。
func (s *BrowserSettings) RemoveCustomSearchEngine(id string) bool {
	target := strings.ToLower(strings.TrimSpace(id))
	next, deleted := DeleteCustomSearchEngineFromSlice(s.CustomSearchEngines, target)
	s.CustomSearchEngines = next
	if s.SearchEngine == target {
		s.SearchEngine = DefaultSearchEngineID
	}
	return deleted
}
