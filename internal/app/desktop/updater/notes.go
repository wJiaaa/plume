// notes.go 按当前界面语言（zh-Hans / en）截选多语发布说明对应章节，无分段时平滑回退全文。
package updater

import "strings"

// SelectLocalizedNotes 从 Markdown 更新日志中按目标语言（如 zh-Hans / zh / en）截选对应语种段落；
// 支持 `## 中文` / `## 简体中文` / `## zh-Hans` / `## English` / `## en` 与 `<!-- lang:zh -->` 标记；
// 若日志未拆多语段落，直接返回修剪后的全文。
func SelectLocalizedNotes(raw, locale string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	wantZH := isChineseLocale(locale)
	sections := splitLanguageSections(trimmed)
	if len(sections) == 0 {
		return trimmed
	}
	if wantZH {
		if body := strings.TrimSpace(sections["zh"]); body != "" {
			return body
		}
		if body := strings.TrimSpace(sections["en"]); body != "" {
			return body
		}
		return trimmed
	}
	if body := strings.TrimSpace(sections["en"]); body != "" {
		return body
	}
	if body := strings.TrimSpace(sections["zh"]); body != "" {
		return body
	}
	return trimmed
}

func isChineseLocale(locale string) bool {
	low := strings.ToLower(strings.TrimSpace(locale))
	return low == "" || strings.HasPrefix(low, "zh")
}

func splitLanguageSections(raw string) map[string]string {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	sections := map[string][]string{}
	curLang := ""
	explicitTag := false
	inFence := false
	fenceChar := byte(0)
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			ch := trimmed[0]
			if !inFence {
				inFence = true
				fenceChar = ch
			} else if ch == fenceChar {
				inFence = false
				fenceChar = 0
			}
			if curLang != "" {
				sections[curLang] = append(sections[curLang], line)
			}
			continue
		}
		if !inFence {
			if lang, isComment := detectLangHeading(line); lang != "" {
				curLang = lang
				if isComment {
					explicitTag = true
				}
				continue
			}
		}
		if curLang != "" {
			sections[curLang] = append(sections[curLang], line)
		}
	}
	// 仅在同时识别出 ≥2 种语种分段或存在显式 <!-- lang:... --> 标记时截选，避免误伤单语日志顶部引言。
	if len(sections) < 2 && !explicitTag {
		return nil
	}
	out := make(map[string]string, len(sections))
	for k, ls := range sections {
		out[k] = strings.TrimSpace(strings.Join(ls, "\n"))
	}
	return out
}

func detectLangHeading(line string) (lang string, explicit bool) {
	s := strings.TrimSpace(line)
	low := strings.ToLower(s)
	if strings.HasPrefix(low, "<!--") && strings.HasSuffix(low, "-->") {
		inner := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(low, "<!--"), "-->"))
		switch inner {
		case "lang:zh", "lang:zh-hans", "lang:zh-cn":
			return "zh", true
		case "lang:en", "lang:en-us":
			return "en", true
		}
	}
	if !strings.HasPrefix(s, "#") {
		return "", false
	}
	title := strings.ToLower(strings.TrimSpace(strings.TrimLeft(s, "#")))
	switch title {
	case "中文", "简体中文", "中文更新", "更新内容", "zh", "zh-cn", "zh-hans":
		return "zh", false
	case "english", "en", "en-us", "what's changed (en)", "release notes (en)":
		return "en", false
	default:
		return "", false
	}
}
