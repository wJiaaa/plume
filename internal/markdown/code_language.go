package markdown

import (
	"strings"

	"github.com/egoist/mygo/ui/editor"
)

// codeLanguage 仅在 MyGo 提供该围栏语言或其正式别名的词法器时返回语言；
// 不支持的语言保持纯文本，避免套用无关语法造成误导性高亮。
func codeLanguage(lang string) *editor.Language {
	return editor.LanguageNamed(strings.TrimSpace(lang))
}
