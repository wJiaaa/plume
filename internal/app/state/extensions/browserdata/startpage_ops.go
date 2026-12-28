// startpage_ops.go 提供 2bA 单轨模型的统一网址收藏/快捷入口增删查与切换、
// 多自定义搜索引擎增删改查询，以及起始页图片资产孤儿文件安全清理逻辑（零互斥锁）。
package browserdata

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

var (
	// ErrStartPageAppsFull 表示起始页统一收藏/快捷入口数量已达上限。
	ErrStartPageAppsFull = errors.New("browser: start page apps limit reached")
	// ErrCustomSearchEnginesFull 表示自定义搜索引擎数量已达上限。
	ErrCustomSearchEnginesFull = errors.New("browser: custom search engines limit reached")
	// ErrSearchEngineNotFound 表示目标自定义搜索引擎不存在。
	ErrSearchEngineNotFound = errors.New("browser: search engine not found")
	// ErrInvalidSearchEngine 表示自定义搜索引擎名称或模板不合法。
	ErrInvalidSearchEngine = errors.New("browser: invalid custom search engine")
)

// CanonicalBookmarkURL 将 http/https 网址规范化为收藏比对键（小写 scheme/host、去默认端口、根路径去尾斜杠）；
// 非 http/https 或无效网址返回空串。
func CanonicalBookmarkURL(rawURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return ""
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	if scheme != "http" && scheme != "https" {
		return ""
	}
	host := strings.ToLower(strings.TrimSpace(u.Host))
	if host == "" {
		return ""
	}
	if (scheme == "http" && strings.HasSuffix(host, ":80")) ||
		(scheme == "https" && strings.HasSuffix(host, ":443")) {
		host = host[:strings.LastIndex(host, ":")]
	}
	u.Scheme = scheme
	u.Host = host
	if u.Path == "/" {
		u.Path = ""
	}
	return u.String()
}

// FindStartPageAppByID 按唯一 ID 在收藏/快捷入口切片中查找条目。
func FindStartPageAppByID(apps []StartPageApp, id string) (StartPageApp, bool) {
	target := strings.TrimSpace(id)
	if target == "" {
		return StartPageApp{}, false
	}
	for _, app := range apps {
		if app.ID == target {
			return app, true
		}
	}
	return StartPageApp{}, false
}

// FindStartPageAppByURL 按规范化 URL 在收藏/快捷入口切片中查找已收藏条目。
func FindStartPageAppByURL(apps []StartPageApp, rawURL string) (StartPageApp, bool) {
	targetKey := CanonicalBookmarkURL(rawURL)
	if targetKey == "" {
		return StartPageApp{}, false
	}
	for _, app := range apps {
		if CanonicalBookmarkURL(app.URL) == targetKey {
			return app, true
		}
	}
	return StartPageApp{}, false
}

// HasStartPageAppURL 判断指定网址是否已存在于统一收藏/快捷入口列表中。
func HasStartPageAppURL(apps []StartPageApp, rawURL string) bool {
	_, ok := FindStartPageAppByURL(apps, rawURL)
	return ok
}

// HasBookmarkURL 判断起始页统一收藏列表中是否已包含指定网址。
func (c StartPageConfig) HasBookmarkURL(rawURL string) bool {
	return HasStartPageAppURL(c.Apps, rawURL)
}

// FindBookmarkByURL 按规范化网址从起始页统一收藏列表中查找匹配条目。
func (c StartPageConfig) FindBookmarkByURL(rawURL string) (StartPageApp, bool) {
	return FindStartPageAppByURL(c.Apps, rawURL)
}

// MatchStartPageApps 按名称或网址不区分大小写检索匹配的收藏条目，供地址栏建议列表使用。
func MatchStartPageApps(apps []StartPageApp, query string, limit int) []StartPageApp {
	if len(apps) == 0 {
		return nil
	}
	if limit <= 0 {
		limit = 6
	}
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]StartPageApp, 0, min(limit, len(apps)))
	for _, app := range apps {
		if q == "" ||
			strings.Contains(strings.ToLower(app.Name), q) ||
			strings.Contains(strings.ToLower(app.URL), q) {
			out = append(out, app)
			if len(out) >= limit {
				break
			}
		}
	}
	return out
}

// ToggleStartPageAppInSlice 一键切换网址收藏状态：已收藏则取消并返回被移除项，未收藏则新增并返回新建项。
func ToggleStartPageAppInSlice(
	apps []StartPageApp,
	title, rawURL string,
) (added bool, changed StartPageApp, next []StartPageApp, err error) {
	normURL, err := NormalizeStartPageURL(rawURL)
	if err != nil {
		return false, StartPageApp{}, apps, err
	}
	targetKey := CanonicalBookmarkURL(normURL)
	for i, app := range apps {
		if CanonicalBookmarkURL(app.URL) == targetKey {
			out := make([]StartPageApp, 0, len(apps)-1)
			out = append(out, apps[:i]...)
			out = append(out, apps[i+1:]...)
			return false, app, out, nil
		}
	}
	if len(apps) >= MaxStartPageApps {
		return false, StartPageApp{}, apps, ErrStartPageAppsFull
	}
	entry := StartPageApp{
		Name:     strings.TrimSpace(title),
		URL:      normURL,
		IconMode: StartPageIconModeAuto,
	}
	saved, out, err := UpsertStartPageApp(apps, entry)
	if err != nil {
		return false, StartPageApp{}, apps, err
	}
	return true, saved, out, nil
}

// DeleteStartPageAppByKey 按 ID 或规范化 URL 删除收藏/快捷入口条目，返回被删条目与剩余切片。
func DeleteStartPageAppByKey(apps []StartPageApp, idOrURL string) (removed []StartPageApp, next []StartPageApp) {
	key := strings.TrimSpace(idOrURL)
	if key == "" {
		return nil, apps
	}
	urlKey := CanonicalBookmarkURL(key)
	out := make([]StartPageApp, 0, len(apps))
	for _, app := range apps {
		if app.ID == key || (urlKey != "" && CanonicalBookmarkURL(app.URL) == urlKey) {
			removed = append(removed, app)
			continue
		}
		out = append(out, app)
	}
	return removed, out
}

// IsBuiltinSearchEngine 判断引擎 ID 是否为内置预置搜索引擎。
func IsBuiltinSearchEngine(id string) bool {
	target := strings.ToLower(strings.TrimSpace(id))
	for _, eng := range BuiltinSearchEngines() {
		if eng.ID == target {
			return true
		}
	}
	return false
}

// AllSearchEngines 返回「内置搜索引擎 + 自定义搜索引擎」的单一合并列表。
func AllSearchEngines(custom []SearchEnginePreset) []SearchEnginePreset {
	builtins := BuiltinSearchEngines()
	out := make([]SearchEnginePreset, 0, len(builtins)+len(custom))
	out = append(out, builtins...)
	out = append(out, custom...)
	return out
}

// FindSearchEngine 在内置与自定义搜索引擎合并列表中按 ID 查找引擎定义。
func FindSearchEngine(id string, custom []SearchEnginePreset) (SearchEnginePreset, bool) {
	target := strings.ToLower(strings.TrimSpace(id))
	if target == "" {
		return SearchEnginePreset{}, false
	}
	for _, eng := range BuiltinSearchEngines() {
		if eng.ID == target {
			return eng, true
		}
	}
	for _, eng := range custom {
		if eng.ID == target {
			return eng, true
		}
	}
	return SearchEnginePreset{}, false
}

// AddCustomSearchEngineToSlice 校验并追加一条新的自定义搜索引擎。
func AddCustomSearchEngineToSlice(
	engines []SearchEnginePreset,
	name, template string,
) (SearchEnginePreset, []SearchEnginePreset, error) {
	cleanName := ClampRunes(strings.TrimSpace(name), 32)
	cleanTmpl, err := NormalizeSearchTemplate(template)
	if cleanName == "" || err != nil {
		return SearchEnginePreset{}, engines, ErrInvalidSearchEngine
	}
	if len(engines) >= MaxCustomSearchEngines {
		return SearchEnginePreset{}, engines, ErrCustomSearchEnginesFull
	}
	created := SearchEnginePreset{
		ID:       "eng-" + RandomHex(5),
		Name:     cleanName,
		Template: cleanTmpl,
	}
	out := append([]SearchEnginePreset(nil), engines...)
	out = append(out, created)
	return created, out, nil
}

// UpdateCustomSearchEngineInSlice 按 ID 原地更新已有自定义搜索引擎的名称与模板。
func UpdateCustomSearchEngineInSlice(
	engines []SearchEnginePreset,
	id, name, template string,
) (SearchEnginePreset, []SearchEnginePreset, error) {
	target := strings.ToLower(strings.TrimSpace(id))
	if target == "" || IsBuiltinSearchEngine(target) {
		return SearchEnginePreset{}, engines, ErrSearchEngineNotFound
	}
	cleanName := ClampRunes(strings.TrimSpace(name), 32)
	cleanTmpl, err := NormalizeSearchTemplate(template)
	if cleanName == "" || err != nil {
		return SearchEnginePreset{}, engines, ErrInvalidSearchEngine
	}
	out := append([]SearchEnginePreset(nil), engines...)
	for i := range out {
		if out[i].ID == target {
			out[i].Name = cleanName
			out[i].Template = cleanTmpl
			return out[i], out, nil
		}
	}
	return SearchEnginePreset{}, engines, ErrSearchEngineNotFound
}

// DeleteCustomSearchEngineFromSlice 按 ID 删除自定义搜索引擎，返回更新后切片与是否实际删除。
func DeleteCustomSearchEngineFromSlice(engines []SearchEnginePreset, id string) ([]SearchEnginePreset, bool) {
	target := strings.ToLower(strings.TrimSpace(id))
	if target == "" {
		return engines, false
	}
	out := make([]SearchEnginePreset, 0, len(engines))
	deleted := false
	for _, eng := range engines {
		if eng.ID == target {
			deleted = true
			continue
		}
		out = append(out, eng)
	}
	return out, deleted
}

// DeleteStartPageAssetFromDir 安全删除起始页资产目录中的单个普通文件（拒绝路径穿越与软链，缺失文件幂等返回 nil）。
func DeleteStartPageAssetFromDir(dir, fileName string) error {
	cleanDir := filepath.Clean(strings.TrimSpace(dir))
	if cleanDir == "" || cleanDir == "." {
		return nil
	}
	clean := CleanSafeAssetName(fileName)
	if clean == "" {
		return errors.New("browser: invalid asset file name")
	}
	full := filepath.Join(cleanDir, clean)
	if filepath.Dir(full) != cleanDir {
		return errors.New("browser: invalid asset path")
	}
	info, err := os.Lstat(full)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || info.IsDir() {
		return fmt.Errorf("browser: refuse to delete non-regular asset %q", clean)
	}
	if err := os.Remove(full); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// OrphanStartPageAssets 计算配置从 prev 变更到 next 后不再被任何条目引用的旧背景图与旧自定义图标文件名列表。
func OrphanStartPageAssets(prev, next StartPageConfig) (bgFiles, iconFiles []string) {
	prevBg := CleanSafeAssetName(prev.Background.CustomFile)
	nextBg := CleanSafeAssetName(next.Background.CustomFile)
	if prevBg != "" && prevBg != nextBg {
		bgFiles = append(bgFiles, prevBg)
	}

	nextIcons := make(map[string]struct{}, len(next.Apps))
	for _, app := range next.Apps {
		if name := CleanSafeAssetName(app.IconFile); name != "" {
			nextIcons[name] = struct{}{}
		}
	}
	seenOrphan := make(map[string]struct{})
	for _, app := range prev.Apps {
		name := CleanSafeAssetName(app.IconFile)
		if name == "" {
			continue
		}
		if _, stillUsed := nextIcons[name]; stillUsed {
			continue
		}
		if _, dup := seenOrphan[name]; dup {
			continue
		}
		seenOrphan[name] = struct{}{}
		iconFiles = append(iconFiles, name)
	}
	return bgFiles, iconFiles
}

// CleanupOrphanStartPageAssets 在配置落盘成功后清理 prev -> next 变更产生的旧背景图与旧图标孤儿文件。
func CleanupOrphanStartPageAssets(bgDir, iconsDir string, prev, next StartPageConfig) error {
	bgFiles, iconFiles := OrphanStartPageAssets(prev, next)
	var errs []error
	for _, name := range bgFiles {
		if err := DeleteStartPageAssetFromDir(bgDir, name); err != nil {
			errs = append(errs, err)
		}
	}
	for _, name := range iconFiles {
		if err := DeleteStartPageAssetFromDir(iconsDir, name); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
