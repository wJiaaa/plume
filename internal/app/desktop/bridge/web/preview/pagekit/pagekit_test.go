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

func TestThemeCSSFollowsApp(t *testing.T) {
	dark := darkTheme()
	dark.Page = "#1c1c1c"
	follows := dark.CSS(LookTheme)
	if !strings.Contains(follows, "color-scheme:dark") || !strings.Contains(follows, "--plume-text:#eeeeee") ||
		!strings.Contains(follows, "html{background:var(--plume-page)}") || strings.Contains(follows, "filter:") {
		t.Fatalf("使用主题变量的网页应直接用深色取值：%s", follows)
	}
	if !strings.Contains(follows, "button.primary") {
		t.Fatal("跟随主题的网页应有统一的控件样式")
	}
	for name, look := range map[string]Look{"自带配色": LookOwn, "对话里的网页文件": LookFile} {
		css := dark.CSS(look)
		// 1-2*28/255=0.780：白底反相再压对比度后正好是 #1c1c1c。
		if !strings.Contains(css, "background:#1c1c1c !important") || !strings.Contains(css, "contrast(0.780)") ||
			!strings.Contains(css, ":is(img,video,iframe,image,[data-plume-photo])") || strings.Contains(css, "#eeeeee") {
			t.Errorf("%s：深色下应按浅色排好再整体转深：%s", name, css)
		}
		if strings.Contains(css, "button.primary") {
			t.Errorf("%s：不应改动网页自己的控件样式", name)
		}
		if light := DefaultTheme().CSS(look); strings.Contains(light, "filter:") {
			t.Errorf("%s：浅色下应原样显示：%s", name, light)
		}
	}
	if css := dark.CSS(LookFile); strings.Contains(css, "font") {
		t.Fatalf("网页文件的字体不应改动：%s", css)
	}
	if css := dark.CSS(LookOriginal); css != "html{background:#ffffff}" {
		t.Fatalf("单独打开来看的网页文件只垫白纸：%s", css)
	}
}

// 按钮的反色字、小按钮的居中和正文字体都靠样式优先级：基础样式一旦写得比网页自己的更“重”，就会出现看不清或歪掉的按钮。
func TestKitStylesNeverOutweighThePage(t *testing.T) {
	css := DefaultTheme().CSS(LookTheme)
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
	if tag := th.StyleTag(LookTheme); strings.Count(tag, "</style>") != 1 || strings.Contains(tag, "<script") {
		t.Fatalf("颜色取值不得提前结束样式节点：%s", tag)
	}
}

func TestLookOf(t *testing.T) {
	const own, vars, plain = "<p style='color:#333'>a</p>", "<p style='color:var(--plume-text);fill:#9c3'>a</p>", "<div class='options'><button>甲</button></div>"
	for _, tc := range []struct {
		name         string
		sources      []string
		file, inline bool
		want         Look
	}{
		{"写死颜色", []string{own}, false, true, LookOwn},
		{"写死 rgb", []string{"<p style='background:rgb(1 2 3)'>a</p>"}, false, true, LookOwn},
		{"用主题变量", []string{vars}, false, true, LookTheme},
		{"没写颜色", []string{plain}, false, true, LookTheme},
		{"颜色写在另一个文件里", []string{plain, "body{background:#fff}"}, false, true, LookOwn},
		{"模型写成文件再放进对话", []string{own}, true, true, LookFile},
		{"文件里用了主题变量", []string{vars}, true, true, LookTheme},
		{"没写颜色的文件不套基础样式", []string{plain}, true, true, LookFile},
		{"单独打开的文件", []string{own}, true, false, LookOriginal},
	} {
		if got := LookOf(tc.sources, tc.file, tc.inline); got != tc.want {
			t.Errorf("%s：得到 %d，应为 %d", tc.name, got, tc.want)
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

func TestThemeCSSPointerCursorFollowsPreference(t *testing.T) {
	off := darkTheme()
	on := darkTheme()
	on.PointerCursor = true

	for name, look := range map[string]Look{"跟随主题": LookTheme, "自带配色深色": LookOwn} {
		cssOff := off.CSS(look)
		cssOn := on.CSS(look)
		if !strings.Contains(cssOff, "--plume-cursor:default") || !strings.Contains(cssOff, ":where(button:not(:disabled),") {
			t.Errorf("%s 关闭手型光标偏好时应输出 default 变量：%s", name, cssOff)
		}
		if !strings.Contains(cssOn, "--plume-cursor:pointer") || !strings.Contains(cssOn, "cursor:var(--plume-cursor)") {
			t.Errorf("%s 开启手型光标偏好时应输出 pointer 变量与零优先级规则：%s", name, cssOn)
		}
	}
	for name, look := range map[string]Look{"对话网页文件": LookFile, "侧栏原样文件": LookOriginal} {
		if css := on.CSS(look); strings.Contains(css, "--plume-cursor") {
			t.Errorf("%s 不应改写用户本地文件的光标样式：%s", name, css)
		}
	}
}
