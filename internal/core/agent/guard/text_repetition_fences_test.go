package guard

import (
	"fmt"
	"strings"
	"testing"
)

const fenceLeakPrefix = "登录服务不在同一路径。我先找到它，再按三个服务各自的写法接入。"

// leakedBlock 复现模型把工具参数写进正文的形态：每个值单独一个没写语言的代码块，块间只有空白行。
func leakedBlock(value string) string {
	return "\n  \n  \n\n```\n" + value + "\n```"
}

func leakedSearchCalls(calls int) string {
	var b strings.Builder
	b.WriteString(fenceLeakPrefix)
	// 命令类参数会占多行，不能因此把前后的残片隔开。
	b.WriteString(leakedBlock("command") + leakedBlock("rg -n 'class' \\\n  sample-service \\\n  -g '*.java' \\\n  -C 3 |\nhead"))
	for i := 0; i < calls; i++ {
		for _, v := range []string{fmt.Sprintf("class Handler%d", i), "sample-service", "**/*.java", "3"} {
			b.WriteString(leakedBlock(v))
		}
	}
	b.WriteByte('\n')
	return b.String()
}

func leakedReadCalls(calls int) string {
	var b strings.Builder
	b.WriteString(fenceLeakPrefix)
	for i := 0; i < calls; i++ {
		path := fmt.Sprintf("sample-service/admin/src/main/java/org/sample/web/controller/Entry%dController.java", i)
		for _, v := range []string{path, "offset", fmt.Sprint(i * 7), "limit", "40"} {
			b.WriteString(leakedBlock(v))
		}
	}
	b.WriteByte('\n')
	return b.String()
}

func TestTextRepeatDetectorLeakedToolArguments(t *testing.T) {
	for _, tc := range []struct{ name, text string }{
		{"search_with_changing_patterns", leakedSearchCalls(400)},
		{"read_with_long_paths", leakedReadCalls(400)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			whole := NewTextRepeatDetector()
			want, ok := whole.Feed(tc.text)
			if !ok {
				t.Fatal("成片的工具参数代码块应命中")
			}
			if want.Rule != TextRepeatRuleFences {
				t.Fatalf("应命中代码块规则，实际 %+v", want)
			}
			// 参数残片留在历史里会引着模型继续这样写，所以一段都不保留。
			if got := whole.Truncate(tc.text); got != fenceLeakPrefix {
				t.Fatalf("截断后只应剩正常正文，got=%q", got)
			}
			for _, size := range []int{1, 7} {
				d := NewTextRepeatDetector()
				fed := 0
				for off := 0; off < len(tc.text); off += size {
					fed = min(off+size, len(tc.text))
					if _, hit := d.Feed(tc.text[off:fed]); hit {
						break
					}
				}
				if got, hit := d.Hit(); !hit || got != want {
					t.Fatalf("按 %d 字节喂入与整块不一致: got=%+v hit=%v want=%+v", size, got, hit, want)
				}
				if fed > 4000 {
					t.Fatalf("应在数千字节内截停，实际喂到 %d 字节", fed)
				}
			}
		})
	}

	t.Run("no_text_before_leak", func(t *testing.T) {
		text := strings.TrimPrefix(leakedSearchCalls(40), fenceLeakPrefix)
		d := NewTextRepeatDetector()
		if _, ok := d.Feed(text); !ok {
			t.Fatal("开头就是参数残片时也应命中")
		}
		if got := d.Truncate(text); got != "" {
			t.Fatalf("没有正常正文时应截成空，got=%q", got)
		}
	})
}

func TestTextRepeatDetectorNormalCodeBlocksDoNotTrigger(t *testing.T) {
	var distinct, explained, tagged, mixed strings.Builder
	for i := 0; i < 60; i++ {
		// 用户要求「每条文案单独一个代码块方便复制」：块块相连，但内容各不相同。
		fmt.Fprintf(&distinct, "```\n第 %d 条文案\n```\n\n", i)
		// 同一条命令反复出现，但每块之间都有说明文字。
		fmt.Fprintf(&explained, "第 %d 步，重新执行：\n\n```\nmake test\n```\n\n", i)
		tagged.WriteString("```bash\nmake test\n```\n\n")
		// 带语言的代码块收尾行也是裸围栏，不能被当成新块的开头。
		mixed.WriteString("```go\nx := 1\n```\n```\nok\n```\n\n")
	}
	for name, text := range map[string]string{
		"distinct_snippets":     distinct.String(),
		"blocks_with_prose":     explained.String(),
		"tagged_blocks":         tagged.String(),
		"tagged_and_bare_mixed": mixed.String(),
	} {
		t.Run(name, func(t *testing.T) {
			d := NewTextRepeatDetector()
			if hit, ok := d.Feed(text); ok {
				t.Fatalf("正常代码块不应命中: %+v", hit)
			}
		})
	}
}
