// nativeui_fence_test.go 校验漏写围栏的界面块会被补上，且不论文字怎样分段到达结果都一样。
package agent

import (
	"strings"
	"testing"
)

func runFencer(text string, size int) string {
	f := newUIFencer()
	var out strings.Builder
	for len(text) > 0 {
		n := min(size, len(text))
		out.WriteString(f.Feed(text[:n]))
		text = text[n:]
	}
	out.WriteString(f.Close())
	return out.String()
}

func TestUIFencerAddsMissingFences(t *testing.T) {
	weather := "<Weather place=\"上海\" tip=\"3 > 2\">\n<Day label=\"明天\" hours={[[8,5]]}/>\n\n</Weather>"
	cases := []struct{ name, in, want string }{
		{"前后都有文字", "明天有雨。\n\n" + weather + "\n\n:followup[周末呢]", "明天有雨。\n\n```ui\n" + weather + "\n```\n\n:followup[周末呢]"},
		{"写完就结束", "看图：\n" + weather, "看图：\n```ui\n" + weather + "\n```"},
		{"几个标签连着", "<State a={1} />\n<Slider name=\"a\" />\n\n<Text>{a<3 ? \"小\" : \"大\"}</Text>\n拖动看看。", "```ui\n<State a={1} />\n<Slider name=\"a\" />\n\n<Text>{a<3 ? \"小\" : \"大\"}</Text>\n```\n拖动看看。"},
		{"只漏了开头", "如下\n<Quiz>\n<Question prompt=\"?\" />\n</Quiz>\n```\n完", "如下\n```ui\n<Quiz>\n<Question prompt=\"?\" />\n</Quiz>\n```\n完"},
		{"后面接代码", "<Stat label=\"a\" value={1} />\n```go\nx\n```\n", "```ui\n<Stat label=\"a\" value={1} />\n```\n```go\nx\n```\n"},
		{"本来就有围栏", "看\n```ui\n<Weather place=\"x\" />\n```\n好", "看\n```ui\n<Weather place=\"x\" />\n```\n好"},
		{"代码里的组件", "```jsx\n<Card>\n</Card>\n```\n", "```jsx\n<Card>\n</Card>\n```\n"},
		{"普通标签与行内", "<div>x</div>\n用 <Card> 包起来\na < b\n<Weatherman>\n", "<div>x</div>\n用 <Card> 包起来\na < b\n<Weatherman>\n"},
		{"多包一层标签", "看图。\n\n<ui>\n<Stat label=\"a\" value={1} />\n<Divider/>\n</ui>\n\n说明", "看图。\n\n```ui\n<Stat label=\"a\" value={1} />\n<Divider/>\n```\n\n说明"},
		{"围栏外包一层", "<ui>\n```ui\n<Divider/>\n```\n</ui>\n好", "```ui\n<Divider/>\n```\n好"},
		{"写在同一行", "<UI><Divider/>\n</UI>", "```ui\n<Divider/>\n```"},
		{"代码与正文里的 ui", "```html\n<ui>\n</ui>\n```\n<ui> 不是标准标签\n<ul>\n", "```html\n<ui>\n</ui>\n```\n<ui> 不是标准标签\n<ul>\n"},
		{"纯文字", "一\n\n  二\n", "一\n\n  二\n"},
	}
	for _, c := range cases {
		for _, size := range []int{1, 3, 7, len(c.in)} {
			if got := runFencer(c.in, size); got != c.want {
				t.Errorf("%s（每次 %d 字节）：\n得到 %q\n期望 %q", c.name, size, got, c.want)
			}
		}
	}
}

func TestUIFencerDoesNotHoldPlainText(t *testing.T) {
	f := newUIFencer()
	if got := f.Feed("正在写"); got != "正在写" {
		t.Errorf("普通文字应立即放行：%q", got)
	}
}
