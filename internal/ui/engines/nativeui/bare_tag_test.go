package nativeui

import (
	"strings"
	"testing"
)

const bareIfSource = `<Slider name="a" label="开口" min={-3} max={3} step={1} value={2}/>
<Text>If when={a > 0} tone="accent">a &gt; 0，开口向上</Text>
<Text>If when={a < 0} tone="danger">a &lt; 0，开口向下</Text>
<Text>If when={a == 0} tone="muted">a = 0，退化成直线</Text>
<Stat label="系数" value={a}/>`

func shownText(t *testing.T, src string) string {
	t.Helper()
	tt, _ := mountDragSource(t, src)
	return strings.Join(tt.Texts(), "\n")
}

func TestTagMissingAngleBracketStillWorks(t *testing.T) {
	got := shownText(t, bareIfSource)
	if !strings.Contains(got, "开口向上") {
		t.Errorf("成立的那条应当显示：%q", got)
	}
	for _, leak := range []string{"If", "when=", "tone=", "开口向下", "退化成直线"} {
		if strings.Contains(got, leak) {
			t.Errorf("不该出现 %q：%q", leak, got)
		}
	}
	if !strings.Contains(got, "系数") {
		t.Errorf("后面的内容不能丢：%q", got)
	}
}

func TestPlainSentenceStartingWithTagNameKept(t *testing.T) {
	for _, line := range []string{"If you double x, y grows four times.", "Text size = 14 looks fine", "Row 3 > Row 2"} {
		if got := shownText(t, "<Text>"+line+"</Text>"); !strings.Contains(got, line) {
			t.Errorf("普通句子被改动了：想要 %q，得到 %q", line, got)
		}
	}
}

func TestHalfWrittenBareTagNeverFlashes(t *testing.T) {
	runes := []rune(bareIfSource)
	for n := 1; n <= len(runes); n++ {
		nodes, _, _, err := ResolveLenient(string(runes[:n]), nil, true)
		if err != nil {
			t.Fatalf("写到第 %d 个字时出错：%v", n, err)
		}
		walkResolved(nodes, func(node *ResolvedNode) {
			for _, leak := range []string{"If", "when", "tone=", "{a"} {
				if strings.Contains(node.Text, leak) {
					t.Fatalf("写到第 %d 个字时露出了 %q：%q", n, leak, node.Text)
				}
			}
		})
	}
}
