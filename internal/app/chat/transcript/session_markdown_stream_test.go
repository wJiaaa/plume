package transcript

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// 插件正文流式时照主对话回复的节拍放字：一次来一大段也按流式设置的速度逐字放出；正文短一截（交接记录收走）、
// 切走再挂回来都接着原来的时间线放，不从头重放；流结束时还没放完的字，由回复落定那行接着放完，不整段蹦出来。
func TestSessionMarkdownStreamPacedLikeMainChat(t *testing.T) {
	env := newMediaEnv(t)
	text, done, settled := ui.NewSignal(""), ui.NewSignal(false), ui.NewSignal(false)
	// row：0 是没挂，1 是流式那行，2 是回复落定那行（同一会话、同一段正文）。
	row := ui.NewSignal(1)
	tt := ui.NewTester(func() {
		ui.Column().Children(func() {
			ui.DynamicOn(row.Get, func(r int) {
				switch r {
				case 1:
					BuildSessionMarkdown(env.app, env.host, "live-md", env.sid, env.dir, "", text.Get, done.Get, settled, false)
				case 2:
					BuildSessionMarkdown(env.app, env.host, "reply-md", env.sid, env.dir, ui.Untrack(text.Get), nil, nil, settled, false)
				}
			})
		})
	}, 900, 900)
	defer tt.Close()
	tt.Frame()
	shown := func() int { return strings.Count(strings.Join(tt.Texts(), ""), "拍") }

	const total = 600
	body := strings.Repeat("拍", total)
	text.Set(body)
	tt.Frame()
	first := shown()
	if first >= 40 {
		t.Fatalf("一次来 %d 字应按节拍逐字放出，下一帧却已显示 %d 字", total, first)
	}
	tt.Advance(500 * time.Millisecond)
	mid := shown()
	if mid <= first || mid >= total {
		t.Fatalf("半秒后应放出一部分、还没放完：先前 %d 字，现在 %d 字", first, mid)
	}

	text.Set(body + "\n\n")
	tt.Frame()
	before := shown()
	text.Set(body)
	tt.Frame()
	if got := shown(); got < before {
		t.Fatalf("正文短一截后应接着放：变短前 %d 字，变短后 %d 字", before, got)
	}

	row.Set(0)
	tt.Frame()
	row.Set(1)
	tt.Frame()
	if got := shown(); got < before || got >= total {
		t.Fatalf("挂回来应接着原来的时间线放，不从头重放、也不一下子全出来：挂走前 %d 字，挂回来 %d 字", before, got)
	}

	done.Set(true)
	tt.Frame()
	if settled.Peek() {
		t.Fatalf("流已结束但积压未放完时 settled 应为 false")
	}
	handed := shown()
	row.Set(2)
	tt.Frame()
	if got := shown(); got < handed || got >= total {
		t.Fatalf("回复落定那行应接着放完，不整段蹦出来：交接前 %d 字，落定那帧 %d 字", handed, got)
	}
	tt.Advance(4 * time.Second)
	if got := shown(); got != total {
		t.Fatalf("流结束后应把剩下的字放完：显示 %d 字", got)
	}
	if !settled.Peek() {
		t.Fatalf("全部放完后 settled 应为 true")
	}
	row.Set(0)
	tt.Frame()
	row.Set(2)
	tt.Frame()
	if got := shown(); got != total {
		t.Fatalf("放完后再挂上就是整段静态正文：显示 %d 字", got)
	}
}
