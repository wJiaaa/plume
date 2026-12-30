// Package pagekit 提供嵌入正文的网页所需的纯计算部件：跟随应用主题的基础样式，以及展示前的版面检查。
package pagekit

import (
	_ "embed"
	"encoding/json"
	"regexp"
	"strings"
)

// ThemeStyleID 是注入样式节点的 id，主题切换时按它整段替换。
const ThemeStyleID = "plume-theme"

const (
	themeVarPrefix = "--plume-"
	pageFont       = `system-ui,-apple-system,"PingFang SC","Microsoft YaHei",sans-serif`
)

// kitCSS 是标题、按钮、输入框、表格和代码的默认样子，与原生界面一致；全部写在 :where 里，网页自己的样式总能覆盖。
//
//go:embed kit.css
var kitCSS string

// ownColor 匹配写死的颜色取值。
var ownColor = regexp.MustCompile(`(?i)#[0-9a-f]{3,8}\b|\b(?:rgb|hsl|hwb|lab|lch|oklab|oklch)a?\(`)

// Theme 是注入网页的主题取值；颜色一律是可直接写进 CSS 的文本。
type Theme struct {
	Dark    bool
	Page    string // 正文底色，必须不透明
	Text    string
	Muted   string
	Line    string
	Surface string
	Accent  string
	OnFill  string
	Good    string
	Bad     string
	Series  [4]string
}

// DefaultTheme 是界面尚未给出主题时使用的浅色取值。
func DefaultTheme() Theme {
	return Theme{
		Page: "#ffffff", Text: "#1f2328", Muted: "#656d76", Line: "#d8dee4", Surface: "#f6f8fa", Accent: "#2563eb",
		OnFill: "#ffffff", Good: "#1a7f5a", Bad: "#cf222e", Series: [4]string{"#2563eb", "#d9730d", "#1a7f5a", "#8250df"},
	}
}

// FollowsTheme 报告网页是否跟随主题：用了主题变量，或者没有写死任何颜色。自带配色的网页在深色主题下要垫白底才看得清。
func FollowsTheme(html string) bool {
	return strings.Contains(html, themeVarPrefix) || !ownColor.MatchString(html)
}

// CSS 生成网页的基础样式。它排在网页自己的样式之前，网页写明的样式始终优先。
func (t Theme) CSS(follows bool) string {
	paper := "var(" + themeVarPrefix + "page)"
	if !follows && t.Dark {
		t, paper = DefaultTheme(), "#ffffff"
	}
	scheme := "light"
	if t.Dark {
		scheme = "dark"
	}
	var b strings.Builder
	b.WriteString(":root{color-scheme:" + scheme)
	for _, v := range [][2]string{
		{"page", t.Page}, {"text", t.Text}, {"muted", t.Muted}, {"line", t.Line}, {"surface", t.Surface}, {"accent", t.Accent},
		{"on-fill", t.OnFill}, {"good", t.Good}, {"bad", t.Bad},
		{"a", t.Series[0]}, {"b", t.Series[1]}, {"c", t.Series[2]}, {"d", t.Series[3]},
	} {
		b.WriteString(";" + themeVarPrefix + v[0] + ":" + cssValue(v[1]))
	}
	b.WriteString("}")
	b.WriteString("html{background:" + paper + "}")
	// 字体也写在 html 上：网页常写 body{font-family:inherit}，只写在 body 上会被它换成浏览器默认的衬线体。
	b.WriteString("html{font-family:" + pageFont + "}")
	b.WriteString("body{margin:0;color:var(--plume-text);font:14px/1.6 " + pageFont + ";-webkit-font-smoothing:antialiased}")
	// 用 :where 去掉优先级，下面 kit.css 里按钮自己的字号和主要按钮的反色字才盖得过它。
	b.WriteString(":where(button,input,select,textarea){font:inherit;color:inherit}")
	if follows {
		b.WriteString(kitCSS)
	}
	return b.String()
}

// PaperStyleTag 返回用户自己的网页文件所用的样式：只垫一张白纸，不改它的字体和配色。
func PaperStyleTag() string { return "<style>html{background:#ffffff}</style>" }

// StyleTag 返回写进网页头部的样式节点。
func (t Theme) StyleTag(follows bool) string {
	return `<style id="` + ThemeStyleID + `">` + t.CSS(follows) + `</style>`
}

// ApplyScript 返回让已打开的网页换上新主题的脚本。
func (t Theme) ApplyScript(follows bool) string {
	raw, err := json.Marshal(t.CSS(follows))
	if err != nil {
		return ""
	}
	return `(()=>{const el=document.getElementById("` + ThemeStyleID + `");if(el)el.textContent=` + string(raw) + `})()`
}

// cssValue 去掉会提前结束声明或节点的字符，颜色取值里本来就不会出现它们。
func cssValue(v string) string {
	return strings.Map(func(r rune) rune {
		if strings.ContainsRune("<>{};\"'\\", r) {
			return -1
		}
		return r
	}, v)
}
