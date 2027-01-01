// Package pagekit 提供嵌入正文的网页所需的纯计算部件：跟随应用主题的基础样式，以及展示前的版面检查。
package pagekit

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// ThemeStyleID 是注入样式节点的 id，主题切换时按它整段替换。
const ThemeStyleID = "plume-theme"

const (
	paperStyleID   = "plume-paper"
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
	Dark          bool
	PointerCursor bool   // 跟随「使用指针光标」外观偏好，控制网页内按钮等交互控件默认光标
	Page          string // 正文底色，必须不透明
	Text          string
	Muted         string
	Line          string
	Surface       string
	Accent        string
	OnFill        string
	Good          string
	Bad           string
	Series        [4]string
}

// DefaultTheme 是界面尚未给出主题时使用的浅色取值。
func DefaultTheme() Theme {
	return Theme{
		Page: "#ffffff", Text: "#1f2328", Muted: "#656d76", Line: "#d8dee4", Surface: "#f6f8fa", Accent: "#2563eb",
		OnFill: "#ffffff", Good: "#1a7f5a", Bad: "#cf222e", Series: [4]string{"#2563eb", "#d9730d", "#1a7f5a", "#8250df"},
	}
}

// Look 决定网页怎样配合应用主题。
type Look uint8

const (
	// LookTheme 用主题变量，或没有写死颜色：完整注入主题与基础样式。
	LookTheme Look = iota
	// LookOwn 写死了自己的颜色：浅色主题下原样显示，深色主题下把浅色设计整体转成深色。
	LookOwn
	// LookFile 是显示在对话里的网页文件：同 LookOwn，但不改它的字体。
	LookFile
	// LookOriginal 是单独打开来看的网页文件：垫白纸，配色一律不动。
	LookOriginal
)

// LookOf 按网页源码判断它怎样配合主题；file 表示来自磁盘文件，inline 表示显示在对话正文里。
func LookOf(sources []string, file, inline bool) Look {
	usesVars, plain := false, true
	for _, src := range sources {
		usesVars = usesVars || strings.Contains(src, themeVarPrefix)
		plain = plain && !ownColor.MatchString(src)
	}
	switch {
	case usesVars || plain && !file:
		return LookTheme
	case !file:
		return LookOwn
	case inline:
		return LookFile
	default:
		return LookOriginal
	}
}

// CSS 生成网页的基础样式。它排在网页自己的样式之前，网页写明的样式始终优先。
func (t Theme) CSS(look Look) string {
	if look == LookOriginal {
		return "html{background:#ffffff}"
	}
	var b strings.Builder
	if look == LookFile {
		b.WriteString(":root{color-scheme:light}html{background:#ffffff}")
	} else {
		t.writeBase(&b, look)
	}
	if look != LookTheme && t.Dark {
		t.writeDarkened(&b)
	}
	return b.String()
}

func (t Theme) writeBase(b *strings.Builder, look Look) {
	pointerCursor := t.PointerCursor
	if look == LookOwn && t.Dark {
		t = DefaultTheme()
	}
	scheme := "light"
	if t.Dark {
		scheme = "dark"
	}
	cursor := "default"
	if pointerCursor {
		cursor = "pointer"
	}
	b.WriteString(":root{color-scheme:" + scheme)
	for _, v := range [][2]string{
		{"page", t.Page}, {"text", t.Text}, {"muted", t.Muted}, {"line", t.Line}, {"surface", t.Surface}, {"accent", t.Accent},
		{"on-fill", t.OnFill}, {"good", t.Good}, {"bad", t.Bad}, {"cursor", cursor},
		{"a", t.Series[0]}, {"b", t.Series[1]}, {"c", t.Series[2]}, {"d", t.Series[3]},
	} {
		b.WriteString(";" + themeVarPrefix + v[0] + ":" + cssValue(v[1]))
	}
	b.WriteString("}")
	b.WriteString("html{background:var(" + themeVarPrefix + "page)}")
	// 字体也写在 html 上：网页常写 body{font-family:inherit}，只写在 body 上会被它换成浏览器默认的衬线体。
	b.WriteString("html{font-family:" + pageFont + "}")
	b.WriteString("body{margin:0;color:var(--plume-text);font:14px/1.6 " + pageFont + ";-webkit-font-smoothing:antialiased}")
	// 用 :where 去掉优先级，下面 kit.css 里按钮自己的字号、主要按钮的反色字和网页自定义 cursor 都盖得过它。
	b.WriteString(":where(button,input,select,textarea){font:inherit;color:inherit}")
	b.WriteString(":where(button:not(:disabled),select:not(:disabled),summary,[role=button]:not([aria-disabled=true]),input:is([type=button],[type=submit],[type=reset],[type=checkbox],[type=radio]):not(:disabled)){cursor:var(--plume-cursor)}")
	if look == LookTheme {
		b.WriteString(kitCSS)
	}
}

// writeDarkened 把浅色设计整体转成深色：反相后转回原来的色相，绿还是绿、红还是红，只有明暗对调；
// 再压低对比度，让原来的白底正好等于应用的深色底。照片和内嵌网页先转一次，两次抵消后颜色不变，只略暗一点。
// 网页本来就是深色设计时，由 bridge.js 在 html 上标 data-plume-own-dark，不再转换。
func (t Theme) writeDarkened(b *strings.Builder) {
	keep := 1 - 2*grayOf(t.Page)
	scope := "html:not([data-plume-own-dark])"
	fmt.Fprintf(b, "%s{background:%s !important}", scope, cssValue(t.Page))
	fmt.Fprintf(b, "%s>body{filter:invert(1) hue-rotate(180deg) contrast(%.3f)}", scope, keep)
	b.WriteString(scope + " :is(img,video,iframe,image,[data-plume-photo]){filter:invert(1) hue-rotate(180deg)}")
}

// grayOf 返回 #rrggbb 颜色的平均亮度（0 到 1），收在深色底合理的范围内；读不出来时按常见的深色底算。
func grayOf(hex string) float64 {
	v, err := strconv.ParseUint(strings.TrimPrefix(strings.TrimSpace(hex), "#"), 16, 32)
	if err != nil || len(strings.TrimSpace(hex)) != 7 {
		return 0.11
	}
	return min(0.2, float64(v>>16&0xff+v>>8&0xff+v&0xff)/(3*255))
}

// StyleTag 返回写进网页头部的样式节点。
func (t Theme) StyleTag(look Look) string {
	return `<style id="` + look.styleID() + `">` + t.CSS(look) + `</style>`
}

// styleID 区分基础样式与只垫底色的样式；bridge.js 只替前一种网页调整按钮内边距。
func (l Look) styleID() string {
	if l == LookTheme || l == LookOwn {
		return ThemeStyleID
	}
	return paperStyleID
}

// ApplyScript 返回让已打开的网页换上新主题的脚本。
func (t Theme) ApplyScript(look Look) string {
	raw, err := json.Marshal(t.CSS(look))
	if err != nil {
		return ""
	}
	return `(()=>{const el=document.getElementById("` + look.styleID() + `");if(el)el.textContent=` + string(raw) + `})()`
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
