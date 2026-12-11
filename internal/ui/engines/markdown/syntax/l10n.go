// l10n.go 提供 Markdown 渲染引擎内置控件（复制代码、复制为 Markdown、图片占位等）的多语言文案映射。
package syntax

import "strings"

// Strings 保存 Markdown 控件内置的本地化操作文案。
type Strings struct {
	copy           string
	copyCode       string
	copied         string
	copyAsMarkdown string
	image          string
}

func (m Strings) Copy() string           { return m.copy }
func (m Strings) CopyCode() string       { return m.copyCode }
func (m Strings) Copied() string         { return m.copied }
func (m Strings) CopyAsMarkdown() string { return m.copyAsMarkdown }
func (m Strings) Image() string          { return m.image }

// StringsForLocale 返回当前语言对应的 Markdown 控件内置文案，替代 mygo/internal/l10n。
func StringsForLocale(locale string) Strings {
	tag := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(locale), "_", "-"))
	if strings.HasPrefix(tag, "zh") {
		if strings.Contains(tag, "hant") || strings.Contains(tag, "-tw") || strings.Contains(tag, "-hk") || strings.Contains(tag, "-mo") {
			return Strings{
				copy:           "複製",
				copyCode:       "複製程式碼",
				copied:         "已複製",
				copyAsMarkdown: "複製為 Markdown",
				image:          "圖片",
			}
		}
		return Strings{
			copy:           "复制",
			copyCode:       "复制代码",
			copied:         "已复制",
			copyAsMarkdown: "复制为 Markdown",
			image:          "图片",
		}
	}
	return Strings{
		copy:           "Copy",
		copyCode:       "Copy code",
		copied:         "Copied",
		copyAsMarkdown: "Copy as Markdown",
		image:          "Image",
	}
}
