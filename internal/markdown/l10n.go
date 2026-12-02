package markdown

import "strings"

type markdownStrings struct {
	copy           string
	copyCode       string
	copied         string
	copyAsMarkdown string
	image          string
}

func (m markdownStrings) Copy() string           { return m.copy }
func (m markdownStrings) CopyCode() string       { return m.copyCode }
func (m markdownStrings) Copied() string         { return m.copied }
func (m markdownStrings) CopyAsMarkdown() string { return m.copyAsMarkdown }
func (m markdownStrings) Image() string          { return m.image }

// stringsForLocale 返回当前语言对应的 Markdown 控件内置文案，替代 mygo/internal/l10n。
func stringsForLocale(locale string) markdownStrings {
	tag := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(locale), "_", "-"))
	if strings.HasPrefix(tag, "zh") {
		if strings.Contains(tag, "hant") || strings.Contains(tag, "-tw") || strings.Contains(tag, "-hk") || strings.Contains(tag, "-mo") {
			return markdownStrings{
				copy:           "複製",
				copyCode:       "複製程式碼",
				copied:         "已複製",
				copyAsMarkdown: "複製為 Markdown",
				image:          "圖片",
			}
		}
		return markdownStrings{
			copy:           "复制",
			copyCode:       "复制代码",
			copied:         "已复制",
			copyAsMarkdown: "复制为 Markdown",
			image:          "图片",
		}
	}
	return markdownStrings{
		copy:           "Copy",
		copyCode:       "Copy code",
		copied:         "Copied",
		copyAsMarkdown: "Copy as Markdown",
		image:          "Image",
	}
}
