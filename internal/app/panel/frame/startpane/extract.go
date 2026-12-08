// extract.go 提供纯标准库、零磁盘 I/O 的会话内容提取器：
// 抽取消息中的 URL、文档路径分类、相对目录拆解、工具 JSON 参数路径/技能名解析与 $skill 提及抽取。
package startpane

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

var (
	reHTTPURL       = regexp.MustCompile(`https?://[^\s<>()\[\]"'` + "`" + `\p{Han}，。；：！？、“”‘’（）【】《》]+`)
	reDollarSkill   = regexp.MustCompile(`(?:^|[\s(（\[【])\$([A-Za-z0-9][A-Za-z0-9_.:/-]{0,63})`)
	reTrailingPunc  = regexp.MustCompile(`[.,;:!?'"）)】》>]+$`)
	reLineRangeTail = regexp.MustCompile(`:\d+(?:-\d+)?$`)
	cachedHomeOnce  sync.Once
	cachedHomeDir   string
)

func userHomeDirCached() string {
	cachedHomeOnce.Do(func() {
		if h, err := os.UserHomeDir(); err == nil {
			cachedHomeDir = strings.TrimSpace(h)
		}
	})
	return cachedHomeDir
}

// ExtractURLs 从一段文本或 Markdown 中提取去重后的规范 http(s) URL。
func ExtractURLs(text string) []string {
	if !strings.Contains(text, "http://") && !strings.Contains(text, "https://") {
		return nil
	}
	matches := reHTTPURL.FindAllString(text, -1)
	if len(matches) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(matches))
	out := make([]string, 0, len(matches))
	for _, raw := range matches {
		clean := strings.TrimSpace(reTrailingPunc.ReplaceAllString(raw, ""))
		if clean == "" {
			continue
		}
		parsed, err := url.Parse(clean)
		if err != nil || parsed.Host == "" {
			continue
		}
		if _, dup := seen[clean]; dup {
			continue
		}
		seen[clean] = struct{}{}
		out = append(out, clean)
	}
	return out
}

// FormatLinkDisplay 将 URL 转为简洁的主标题（域名 + 精简路径）与副标题（主机名）。
func FormatLinkDisplay(title, rawURL string) (displayTitle, host string) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err == nil && parsed.Host != "" {
		host = parsed.Host
	}
	cleanTitle := strings.TrimSpace(title)
	if cleanTitle != "" && cleanTitle != rawURL {
		return cleanTitle, host
	}
	if err == nil && parsed.Host != "" {
		pathPart := strings.TrimRight(parsed.Path, "/")
		if pathPart == "" {
			return parsed.Host, ""
		}
		if len(pathPart) > 48 {
			pathPart = pathPart[:45] + "..."
		}
		return parsed.Host + pathPart, ""
	}
	return strings.TrimSpace(rawURL), ""
}

// SplitFileDisplay 将文件路径相对于 cwd 拆为「文件名」和「相对父目录」（对齐 Modified Files / Documents 展示）。
func SplitFileDisplay(filePath, cwd string) (name, dir string) {
	clean := strings.TrimSpace(filePath)
	if clean == "" {
		return "", ""
	}
	rel := clean
	if strings.TrimSpace(cwd) != "" && filepath.IsAbs(clean) {
		if r, err := filepath.Rel(cwd, clean); err == nil && !strings.HasPrefix(r, "..") {
			rel = r
		}
	}
	rel = filepath.ToSlash(filepath.Clean(rel))
	name = filepath.Base(rel)
	parent := filepath.Dir(rel)
	if parent == "." || parent == "/" || parent == name {
		return name, ""
	}
	return name, parent
}

// SplitFileDisplayWithScratch 优先识别会话 scratch 目录并展示简洁的 `scratch/...` 相对路径，否则回落到 cwd 相对展示。
func SplitFileDisplayWithScratch(filePath, cwd, scratchRoot string) (name, dir string) {
	clean := strings.TrimSpace(filePath)
	if clean == "" {
		return "", ""
	}
	if sr := strings.TrimSpace(scratchRoot); sr != "" && filepath.IsAbs(clean) {
		if r, err := filepath.Rel(sr, clean); err == nil && r != "." && !strings.HasPrefix(r, "..") {
			rel := filepath.ToSlash(filepath.Clean(r))
			name = filepath.Base(rel)
			parent := filepath.Dir(rel)
			if parent == "." || parent == "/" || parent == name {
				return name, "scratch"
			}
			return name, "scratch/" + parent
		}
	}
	if rel, ok := trimScratchScheme(clean); ok {
		rel = filepath.ToSlash(filepath.Clean(rel))
		name = filepath.Base(rel)
		parent := filepath.Dir(rel)
		if parent == "." || parent == "/" || parent == name {
			return name, "scratch"
		}
		return name, "scratch/" + parent
	}
	return SplitFileDisplay(clean, cwd)
}

func trimScratchScheme(raw string) (string, bool) {
	lower := strings.ToLower(raw)
	switch {
	case strings.HasPrefix(lower, "scratch://"):
		return strings.TrimLeft(raw[len("scratch://"):], "/\\"), true
	case strings.HasPrefix(lower, "scratch:/"):
		return strings.TrimLeft(raw[len("scratch:/"):], "/\\"), true
	default:
		return "", false
	}
}

// ResolveSessionPath 将原始路径（含 `scratch://`、`scratch:/`、`~/` 与 `:from-to` 行区间后缀）统一规范化为物理绝对路径，
// 确保同一会话内虚拟 scratch URI 与物理绝对路径映射至完全一致的路径键。
func ResolveSessionPath(path, cwd, scratchRoot string) string {
	clean := strings.TrimSpace(path)
	if clean == "" {
		return ""
	}
	if loc := reLineRangeTail.FindStringIndex(clean); loc != nil && loc[0] > 1 {
		base := clean[:loc[0]]
		if filepath.Ext(base) != "" || strings.ContainsAny(base, "/\\") {
			clean = base
		}
	}
	if rel, ok := trimScratchScheme(clean); ok {
		relClean := filepath.Clean(filepath.FromSlash(rel))
		if relClean == "" || relClean == "." || relClean == ".." || strings.HasPrefix(relClean, ".."+string(filepath.Separator)) || filepath.IsAbs(relClean) {
			return ""
		}
		if sr := strings.TrimSpace(scratchRoot); sr != "" {
			return filepath.Clean(filepath.Join(sr, relClean))
		}
		return "scratch://" + filepath.ToSlash(relClean)
	}
	if strings.HasPrefix(clean, "~/") || clean == "~" {
		if home := userHomeDirCached(); home != "" {
			if clean == "~" {
				return filepath.Clean(home)
			}
			return filepath.Clean(filepath.Join(home, clean[2:]))
		}
	}
	abs := ResolveAbsPath(clean, cwd)
	// 跨数据目录迁移或隔离环境加载历史会话时，将旧数据目录下的 .../scratch/<sid>/... 归一至当前 scratchRoot，彻底防重。
	if sr := strings.TrimSpace(scratchRoot); sr != "" && filepath.IsAbs(abs) {
		if sid := filepath.Base(sr); sid != "" && sid != "." && sid != string(filepath.Separator) {
			marker := "/scratch/" + sid + "/"
			if idx := strings.Index(filepath.ToSlash(abs), marker); idx >= 0 {
				if rel := strings.TrimLeft(filepath.ToSlash(abs)[idx+len(marker):], "/"); rel != "" {
					relClean := filepath.Clean(filepath.FromSlash(rel))
					if relClean != "." && relClean != ".." && !strings.HasPrefix(relClean, ".."+string(filepath.Separator)) && !filepath.IsAbs(relClean) {
						return filepath.Clean(filepath.Join(sr, relClean))
					}
				}
			}
		}
	}
	return abs
}

// ResolveAbsPath 若 path 为相对路径且 cwd 非空，拼接为规范绝对路径。
func ResolveAbsPath(path, cwd string) string {
	clean := strings.TrimSpace(path)
	if clean == "" {
		return ""
	}
	if filepath.IsAbs(clean) || strings.TrimSpace(cwd) == "" {
		return filepath.Clean(clean)
	}
	return filepath.Clean(filepath.Join(cwd, clean))
}

// IsDocumentPath 判断路径是否属于文档/说明/数据类文件（用于 Documents 分区筛选）。
func IsDocumentPath(path string) bool {
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(path)))
	switch ext {
	case ".md", ".mdx", ".markdown", ".txt", ".pdf", ".rst", ".adoc", ".org",
		".doc", ".docx", ".rtf", ".csv", ".tsv", ".html", ".htm":
		return true
	default:
		return false
	}
}

// IsImagePath 判断路径是否为常见静态图片文件。
func IsImagePath(path string) bool {
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(path)))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".bmp", ".svg", ".avif":
		return true
	default:
		return false
	}
}

// IsFileEditTool 判断工具名称是否属于写/改文件类工具。
func IsFileEditTool(toolName string) bool {
	switch strings.ToLower(strings.TrimSpace(toolName)) {
	case "edit", "write", "write_file", "edit_file", "multi_edit", "apply_patch", "replace_file_content", "notebook_edit":
		return true
	default:
		return false
	}
}

// IsFileReadTool 判断工具名称是否属于读文件类工具。
func IsFileReadTool(toolName string) bool {
	switch strings.ToLower(strings.TrimSpace(toolName)) {
	case "read", "read_file", "view_file":
		return true
	default:
		return false
	}
}

// ExtractJSONStringFields 从工具调用 JSON 入参中提取指定候选键对应的非空字符串。
func ExtractJSONStringFields(raw json.RawMessage, keys ...string) []string {
	if len(raw) == 0 || len(keys) == 0 {
		return nil
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil || len(obj) == 0 {
		return nil
	}
	var out []string
	for _, k := range keys {
		v, ok := obj[k]
		if !ok {
			continue
		}
		if s, ok := v.(string); ok {
			if trimmed := strings.TrimSpace(s); trimmed != "" {
				out = append(out, trimmed)
			}
		}
	}
	return out
}

// ExtractDollarSkills 从用户输入文本中提取 `$skill-name` 形式的显式技能提及。
func ExtractDollarSkills(text string) []string {
	if !strings.Contains(text, "$") {
		return nil
	}
	matches := reDollarSkill.FindAllStringSubmatch(text, -1)
	if len(matches) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(matches))
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		name := strings.TrimSpace(m[1])
		if name == "" || isLikelyEnvVar(name) {
			continue
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	return out
}

// SkillNameFromSkillMDPath 从 `.../<skill-name>/SKILL.md` 路径中提取技能目录名。
func SkillNameFromSkillMDPath(path string) string {
	clean := filepath.ToSlash(strings.TrimSpace(path))
	if !strings.EqualFold(filepath.Base(clean), "SKILL.md") {
		return ""
	}
	parent := filepath.Base(filepath.Dir(clean))
	if parent == "" || parent == "." || parent == "/" {
		return ""
	}
	return parent
}

func isLikelyEnvVar(name string) bool {
	hasUpper := false
	for _, r := range name {
		if r >= 'a' && r <= 'z' {
			return false
		}
		if r >= 'A' && r <= 'Z' {
			hasUpper = true
		}
	}
	return hasUpper
}
