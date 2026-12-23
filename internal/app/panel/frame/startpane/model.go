// model.go 实现开始页的 URL/本地 HTML 判定、实时搜索筛选、回车首条命中解析与分区目录聚合等纯逻辑。
package startpane

import (
	"strings"

	"plume/internal/app/state/extensions/browserdata"
)

// LooksLikeDirectURL 判断用户输入是否属于明确的网页地址、本地回环地址或本地 HTML 文件路径。
// 命中时回车直接用内置浏览器打开目标地址，不优先落入本地搜索匹配。
func LooksLikeDirectURL(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" || strings.ContainsAny(s, " \t\r\n") {
		return false
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "file://") {
		return true
	}
	if strings.HasSuffix(lower, ".html") || strings.HasSuffix(lower, ".htm") {
		return true
	}
	return looksLikeHostOrLoopback(s)
}

func looksLikeHostOrLoopback(s string) bool {
	res, ok := browserdata.ParseBareURLHost(s)
	if !ok {
		return false
	}
	// 带有效顶级域但无路径的裸域名需排除常见源码/文档扩展名（如 main.go、README.md），避免误抢本地文件搜索。
	if res.IsDomainTLD && !res.HasPathOrQuery {
		return !isCommonCodeOrDocExt(res.TLD)
	}
	return true
}

func isCommonCodeOrDocExt(ext string) bool {
	switch ext {
	case "go", "ts", "tsx", "js", "jsx", "mjs", "cjs", "py", "rs", "rb", "java", "kt", "swift",
		"c", "cc", "cpp", "h", "hpp", "cs", "php", "sh", "zsh", "bash", "sql",
		"md", "mdx", "txt", "json", "yaml", "yml", "toml", "xml", "csv", "svg", "png", "jpg", "jpeg", "webp", "pdf", "css", "scss", "vue", "svelte":
		return true
	default:
		return false
	}
}

// MatchQuery 判断搜索词（支持空格分词 AND 匹配、不区分大小写）是否命中任一候选字段。
func MatchQuery(query string, fields ...string) bool {
	tokens := strings.Fields(strings.ToLower(strings.TrimSpace(query)))
	if len(tokens) == 0 {
		return true
	}
	for _, tok := range tokens {
		hit := false
		for _, f := range fields {
			if f != "" && strings.Contains(strings.ToLower(f), tok) {
				hit = true
				break
			}
		}
		if !hit {
			return false
		}
	}
	return true
}

// FilterQuickEntries 返回匹配当前搜索词的快捷入口；搜索时同时穿透收纳在「插件 >」内的条目避免漏搜。
func FilterQuickEntries(quick []QuickEntry, plugins []PluginMenuItem, query string) []QuickEntry {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return quick
	}
	out := make([]QuickEntry, 0, len(quick)+len(plugins))
	for _, entry := range quick {
		if MatchQuery(trimmed, entry.Title, entry.Description, entry.ShortcutHint, entry.Key) {
			out = append(out, entry)
		}
	}
	for _, plug := range plugins {
		if MatchQuery(trimmed, plug.Title, plug.Description, plug.ShortcutHint, plug.Key) {
			out = append(out, QuickEntry{
				Key:          "plugin-" + plug.Key,
				Title:        plug.Title,
				Description:  plug.Description,
				Icon:         plug.Icon,
				ShortcutHint: plug.ShortcutHint,
				OnClick:      plug.OnClick,
			})
		}
	}
	return out
}

// FilteredResult 汇总本帧经过排序、显隐过滤与搜索筛选后的动态分区渲染集合。
type FilteredResult struct {
	Sections        []SectionSnapshot
	CountsByID      map[SectionID]int
	HasAnyNonEmpty  bool
	HiddenNonEmpty  int
	TotalMatchedRow int
}

// BuildFilteredSections 按权威 SectionCatalog 顺序归并数据、统计条目数并应用显隐偏好与实时搜索筛选。
func BuildFilteredSections(raw []SectionSnapshot, hiddenFn func(SectionID) bool, query string, lbl Labels) FilteredResult {
	byID := make(map[SectionID]SectionSnapshot, len(raw))
	for _, sec := range raw {
		if sec.ID == "" {
			continue
		}
		byID[sec.ID] = sec
	}
	trimmed := strings.TrimSpace(query)
	searching := trimmed != ""
	res := FilteredResult{
		CountsByID: make(map[SectionID]int, len(SectionCatalog)),
	}

	for _, spec := range SectionCatalog {
		sec, ok := byID[spec.ID]
		if !ok || len(sec.Items) == 0 {
			continue
		}
		count := sec.Count()
		res.CountsByID[spec.ID] = count
		res.HasAnyNonEmpty = true
		if hiddenFn != nil && hiddenFn(spec.ID) {
			res.HiddenNonEmpty++
			continue
		}
		if !searching {
			res.Sections = append(res.Sections, sec)
			res.TotalMatchedRow += len(sec.Items)
			continue
		}
		secTitle := lbl.SectionTitle(spec.ID)
		matched := make([]SectionItem, 0, len(sec.Items))
		for _, it := range sec.Items {
			if MatchQuery(trimmed, it.Title, it.Subtitle, it.Trailing, it.SearchText, it.Tooltip, secTitle) {
				matched = append(matched, it)
			}
		}
		if len(matched) == 0 {
			continue
		}
		filtered := sec
		filtered.Items = matched
		filtered.TotalCount = len(matched)
		res.Sections = append(res.Sections, filtered)
		res.TotalMatchedRow += len(matched)
	}
	return res
}

// FirstMatchAction 返回当前筛选结果中的第一条可执行动作（快捷入口优先，其次首个命中分区首条）。
func FirstMatchAction(quick []QuickEntry, sections []SectionSnapshot) func() {
	for _, q := range quick {
		if q.OnClick != nil {
			return q.OnClick
		}
	}
	for _, sec := range sections {
		for _, it := range sec.Items {
			if it.OnClick != nil {
				return it.OnClick
			}
		}
	}
	return nil
}

// HandleOmniboxSubmit 按既定规则处理搜索/网址栏回车提交：
// 1. 明确网址或本地 HTML 直接在内置浏览器打开；
// 2. 普通关键词优先触发首条本地匹配项；
// 3. 无本地匹配项时用内置浏览器发起网页搜索。
func HandleOmniboxSubmit(raw string, quick []QuickEntry, sections []SectionSnapshot, host Host) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false
	}
	if LooksLikeDirectURL(trimmed) {
		if host.OpenBrowserOmnibox != nil {
			host.OpenBrowserOmnibox(trimmed)
			return true
		}
		return false
	}
	if act := FirstMatchAction(quick, sections); act != nil {
		act()
		return true
	}
	if host.OpenBrowserOmnibox != nil {
		host.OpenBrowserOmnibox(trimmed)
		return true
	}
	return false
}
