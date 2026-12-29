package transcript

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/prefs"
	"plume/internal/core/session"
	"plume/internal/ui/tokens/theme"
)

func TestContainsUIFence(t *testing.T) {
	cases := []struct {
		name string
		text string
		want bool
	}{
		{"plain", "普通回答\n```go\nfmt.Println(1)\n```", false},
		{"backtick_ui", "结论：\n```ui\n<Card><Text>hi</Text></Card>\n```", true},
		{"tilde_ui", "结论：\n~~~UI title\n<Card/>\n~~~", true},
		{"indented_ui", "  ```ui\n<Text>x</Text>\n  ```", true},
		{"prefix_ui_other", "```uikit\nfoo\n```", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := containsUIFence(tc.text); got != tc.want {
				t.Fatalf("containsUIFence()=%v want=%v text=%q", got, tc.want, tc.text)
			}
		})
	}
}

func TestReplyWithUIFenceDoesNotSetReplyRevealedOnce(t *testing.T) {
	var b strings.Builder
	b.WriteString("先给出简短结论，下面附带交互界面供调整。\n\n")
	b.WriteString("```ui\n<Card title=\"长回复卡片\">\n  <Text>说明</Text>\n")
	for b.Len() < statetranscript.ReplyChunkMinBytes+600 {
		b.WriteString("  <Text>这一行用于撑过长回复自动拆块阈值，保证含 ui 围栏时不拆块重挂。</Text>\n")
	}
	b.WriteString("</Card>\n```\n")
	text := b.String()

	msg := &statetranscript.ChatMessage{
		Id:       501,
		Seq:      1,
		Mine:     false,
		Text:     text,
		Done:     true,
		Streamed: true,
	}
	sv := &state.SessionView{Id: "sess-no-split", Messages: []*statetranscript.ChatMessage{msg}}
	app := &state.App{
		CurrentID: "sess-no-split",
		Sessions:  []session.Summary{{ID: "sess-no-split"}},
		Views:     map[string]*state.SessionView{"sess-no-split": sv},
	}
	cp := app.ActivePane()
	cp.SessionID = sv.Id
	pal := theme.Compute(false, prefs.AccentPresets[0].Color, 0.5)
	pal.Reduced = true
	v := newView(app, &Host{})

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		v.buildReplySegmentWithHandoffFor(sv, cp, nil, msg, func() bool { return true }, nil, nil, nil, false)
	}, 840, 720)
	defer tt.Close()
	tt.Frame()
	tt.Frame()

	if msg.ReplyRevealedOnce {
		t.Fatalf("含 ```ui 围栏的长回复（%d 字节）绝不应置 ReplyRevealedOnce 拆块重挂", len(text))
	}
}
