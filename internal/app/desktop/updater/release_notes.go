// release_notes.go 提供当前版本更新日志的嵌入式双语读取与按界面语言（zh-Hans / en）切分能力。
package updater

import (
	"regexp"
	"strings"
	"unicode"
)

const (
	LocaleZhHans = "zh-Hans"
	LocaleEn     = "en"
)

// embeddedReleaseNotes 按版本号（不含前导 v）保存应用内置双语更新说明，供关于页与更新弹窗常驻展示。
var embeddedReleaseNotes = map[string]string{
	"0.1.0": `<!-- lang:zh-Hans -->
- 原生 Go/MyGo 桌面界面，支持浅色与深色主题独立配色、自定义强调色与代码外观调节。
- 接入多模型供应商与 Magpie 双向网关管理，支持本地加密凭据存储与实时连接测速。
- 新增扩展中心（技能、MCP 连接器、OAuth 登录与取消、插件 .mcp.json 变量配置）与长期记忆自动整理。
- 内置应用内增量检查更新、下载进度反馈与独立更新对话窗口。

<!-- lang:en -->
- Native Go/MyGo desktop UI with independent light and dark theme presets, custom accents, and code typography controls.
- Multi-provider model management and bidirectional Magpie gateway editing with encrypted local credentials and connection tests.
- Extensions hub featuring skills, MCP connectors (including OAuth cancel and plugin .mcp.json variable slots), and automatic memory summarization.
- Built-in update checker with live download progress and a standalone update dialog.`,
}

const defaultEmbeddedVersion = "0.1.0"

var (
	langCommentRe = regexp.MustCompile(`(?i)^\s*<!--\s*(?:lang\s*:\s*)?(zh(?:-hans|-cn|-sg)?|en(?:-[a-z]+)?)\s*-->\s*$`)
	langHeadingRe = regexp.MustCompile(`(?i)^\s*#{1,3}\s*(中文|简体中文|更新日志|更新说明|zh-hans|zh|english|changelog|what's changed|release notes|en)\s*$`)
)

// NormalizeReleaseLocale 将任意界面 locale 字符串归一化为 zh-Hans 或 en。
func NormalizeReleaseLocale(locale string) string {
	low := strings.ToLower(strings.TrimSpace(locale))
	if low == "" || strings.HasPrefix(low, "zh") {
		return LocaleZhHans
	}
	return LocaleEn
}

// CurrentVersionReleaseNotes 读取当前运行版本对应界面语言（zh-Hans / en）的更新说明。
func CurrentVersionReleaseNotes(version, locale string) string {
	cleanVer := strings.TrimPrefix(strings.TrimSpace(version), "v")
	raw := embeddedReleaseNotes[cleanVer]
	if raw == "" {
		raw = embeddedReleaseNotes[defaultEmbeddedVersion]
	}
	return SelectReleaseNotesForLocale(raw, locale)
}

// SelectReleaseNotesForLocale 按当前界面语言（zh-Hans / en）从双语更新日志中提取对应段落；
// 若输入为单语或未包含语言分段标记，则原样返回去空白后的文本。
func SelectReleaseNotesForLocale(raw, locale string) string {
	text := strings.TrimSpace(strings.ReplaceAll(raw, "\r\n", "\n"))
	if text == "" {
		return ""
	}
	want := NormalizeReleaseLocale(locale)

	if sec, ok := splitByLangMarkers(text, langCommentRe, want); ok {
		return sec
	}
	if sec, ok := splitByLangMarkers(text, langHeadingRe, want); ok {
		return sec
	}
	if sec, ok := splitByHorizontalRule(text, want); ok {
		return sec
	}
	return text
}

func splitByLangMarkers(text string, re *regexp.Regexp, want string) (string, bool) {
	lines := strings.Split(text, "\n")
	sections := map[string][]string{}
	curLang := ""
	found := 0

	for _, line := range lines {
		if m := re.FindStringSubmatch(line); len(m) >= 2 {
			curLang = classifyLangTag(m[1])
			found++
			continue
		}
		if curLang != "" {
			sections[curLang] = append(sections[curLang], line)
		}
	}
	if found < 2 {
		return "", false
	}
	if picked := strings.TrimSpace(strings.Join(sections[want], "\n")); picked != "" {
		return picked, true
	}
	other := LocaleEn
	if want == LocaleEn {
		other = LocaleZhHans
	}
	if fallback := strings.TrimSpace(strings.Join(sections[other], "\n")); fallback != "" {
		return fallback, true
	}
	return "", false
}

func splitByHorizontalRule(text, want string) (string, bool) {
	lines := strings.Split(text, "\n")
	sepIdx := -1
	for i, line := range lines {
		t := strings.TrimSpace(line)
		if t == "---" || t == "***" {
			sepIdx = i
			break
		}
	}
	if sepIdx <= 0 || sepIdx >= len(lines)-1 {
		return "", false
	}
	left := strings.TrimSpace(strings.Join(lines[:sepIdx], "\n"))
	right := strings.TrimSpace(strings.Join(lines[sepIdx+1:], "\n"))
	if left == "" || right == "" {
		return "", false
	}
	leftCJK := containsCJK(left)
	rightCJK := containsCJK(right)
	if leftCJK == rightCJK {
		return "", false
	}
	if want == LocaleZhHans {
		if leftCJK {
			return left, true
		}
		return right, true
	}
	if !leftCJK {
		return left, true
	}
	return right, true
}

func classifyLangTag(tag string) string {
	low := strings.ToLower(strings.TrimSpace(tag))
	switch {
	case strings.HasPrefix(low, "zh"), low == "中文", low == "简体中文", low == "更新日志", low == "更新说明":
		return LocaleZhHans
	default:
		return LocaleEn
	}
}

func containsCJK(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}
