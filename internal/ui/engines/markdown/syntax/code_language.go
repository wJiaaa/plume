// code_language.go 将 Markdown 代码围栏语言名称映射为 MyGo editor 词法器，未知语言保持纯文本避免误高亮。
package syntax

import (
	"strings"

	"github.com/egoist/mygo/ui/editor"
)

// CodeLanguage 仅在 MyGo 提供该围栏语言或其正式别名的词法器时返回语言；
// 不支持的语言保持纯文本，避免套用无关语法造成误导性高亮。
func CodeLanguage(lang string) *editor.Language {
	return editor.LanguageNamed(strings.TrimSpace(lang))
}
