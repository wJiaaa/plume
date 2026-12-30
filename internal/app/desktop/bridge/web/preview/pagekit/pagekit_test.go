// pagekit_test.go 核对网页基础样式跟随主题、自带配色的网页保持可读，以及版面检查只报确定的毛病。
package pagekit

import (
	"strings"
	"testing"
)

func darkTheme() Theme {
	t := DefaultTheme()
	t.Dark, t.Text = true, "#eeeeee"
	return t
}

func TestThemeCSSFollowsAppAndKeepsOwnColorsReadable(t *testing.T) {
	follows := darkTheme().CSS(true)
	if !strings.Contains(follows, "color-scheme:dark") || !strings.Contains(follows, "--plume-text:#eeeeee") ||
		!strings.Contains(follows, "html{background:var(--plume-page)}") {
		t.Fatalf("使用主题变量的网页应跟随深色并铺上正文底色：%s", follows)
	}
	own := darkTheme().CSS(false)
	if !strings.Contains(own, "html{background:#ffffff}") || strings.Contains(own, "#eeeeee") {
		t.Fatalf("自带配色的网页在深色主题下应有白底和深色文字：%s", own)
	}
	if !strings.Contains(follows, "button.primary") || strings.Contains(own, "button.primary") {
		t.Fatal("统一的控件样式只给跟随主题的网页，不改动自带设计的网页")
	}
	if light := DefaultTheme().CSS(false); !strings.Contains(light, "html{background:var(--plume-page)}") {
		t.Fatalf("浅色主题下应与正文同底色，不另铺白底：%s", light)
	}
}

// 按钮的反色字、小按钮的居中和正文字体都靠样式优先级：基础样式一旦写得比网页自己的更“重”，就会出现看不清或歪掉的按钮。
func TestKitStylesNeverOutweighThePage(t *testing.T) {
	css := DefaultTheme().CSS(true)
	if !strings.Contains(css, "html{font-family:") {
		t.Error("字体要写在 html 上，否则网页写 body{font-family:inherit} 会落到浏览器默认的衬线体")
	}
	if !strings.Contains(css, ":where(button,input,select,textarea){font:inherit;color:inherit}") {
		t.Error("控件继承字体与颜色的规则应写在 :where 里，否则主要按钮的反色字会被盖掉")
	}
	for _, rule := range strings.Split(css, "}") {
		if names, body, ok := strings.Cut(rule, "{"); ok && strings.Contains(names, "button") && strings.Contains(body, "min-height") {
			t.Errorf("按钮不应有最小高度，网页定的小按钮会被撑高：%s", rule)
		}
	}
}

func TestThemeCSSRejectsBreakingValues(t *testing.T) {
	th := DefaultTheme()
	th.Accent = `red}</style><script>x`
	if tag := th.StyleTag(true); strings.Count(tag, "</style>") != 1 || strings.Contains(tag, "<script") {
		t.Fatalf("颜色取值不得提前结束样式节点：%s", tag)
	}
}

func TestFollowsTheme(t *testing.T) {
	for html, want := range map[string]bool{
		"<p style='color:#333'>a</p>":                   false,
		"<p style='background:rgb(1 2 3)'>a</p>":        false,
		"<p style='color:var(--plume-text)'>a</p>":      true,
		"<div class='options'><button>甲</button></div>": true,
	} {
		if got := FollowsTheme(html); got != want {
			t.Fatalf("FollowsTheme(%s)=%v，期望 %v", html, got, want)
		}
	}
}

func TestLayoutIssuesOnlyReportCertainProblems(t *testing.T) {
	good, ok := ParseMeasure(`{"width":760,"height":900,"viewportWidth":760,"contentHeight":300}`)
	if !ok || len(good.LayoutIssues()) != 0 {
		t.Fatalf("正常网页不应报问题：%v %v", ok, good.LayoutIssues())
	}
	wide := Measure{Width: 900, ViewportWidth: 760, Widest: "table.big"}
	if got := wide.LayoutIssues(); len(got) != 1 || !strings.Contains(got[0], "140px wider") || !strings.Contains(got[0], "table.big") {
		t.Fatalf("横向超出应说明多少和是谁：%v", got)
	}
	if got := (Measure{ViewportWidth: 760, Blank: true, Width: 900}).LayoutIssues(); len(got) != 1 || !strings.Contains(got[0], "nothing visible") {
		t.Fatalf("空白页只报空白：%v", got)
	}
	if got := (Measure{ViewportWidth: 760, Width: 760, Overlaps: []string{"a", "b", "c", "d"}}).LayoutIssues(); len(got) != maxOverlapIssues {
		t.Fatalf("重叠最多列 %d 处：%v", maxOverlapIssues, got)
	}
	if got := (Measure{Width: 9999, Blank: true}).LayoutIssues(); got != nil {
		t.Fatalf("没有真实宽度时无法判断，不应报问题：%v", got)
	}
	if _, ok := ParseMeasure(""); ok {
		t.Fatal("空结果应视为没有测到")
	}
}

func TestInlineHeight(t *testing.T) {
	for in, want := range map[int]int{0: 0, -5: 0, 3: 24, 412: 412, 99999: MaxInlineHeight} {
		if got := InlineHeight(in); got != want {
			t.Fatalf("InlineHeight(%d)=%d，期望 %d", in, got, want)
		}
	}
}
