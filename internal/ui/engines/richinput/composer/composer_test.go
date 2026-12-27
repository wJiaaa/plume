package composer

import (
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func TestMentionQuery(t *testing.T) {
	cases := []struct {
		text  string
		caret int
		start int
		query string
		ok    bool
	}{
		{"hi @Al", 6, 3, "Al", true},
		{"@", 1, 0, "", true},
		{"＠狐狸", 3, 0, "狐狸", true},
		{"mail a@b", 8, 0, "", false},
		{"@ab cd", 6, 0, "", false},
		{"hi @Al", 2, 0, "", false},
		{"@" + strings.Repeat("x", maxMentionQuery+1), maxMentionQuery + 2, 0, "", false},
	}
	for _, c := range cases {
		start, query, ok := MentionQuery(c.text, c.caret)
		if ok != c.ok || (ok && (start != c.start || query != c.query)) {
			t.Fatalf("MentionQuery(%q,%d) = (%d,%q,%v), want (%d,%q,%v)", c.text, c.caret, start, query, ok, c.start, c.query, c.ok)
		}
	}
}

type composerEnv struct {
	tt      *ui.Tester
	value   *ui.Signal[string]
	running *ui.Signal[bool]
	dark    *ui.Signal[bool]
	handle  *Handle
	sent    []string
	stops   int
}

func newComposerEnv(t *testing.T) *composerEnv {
	t.Helper()
	e := &composerEnv{value: ui.NewSignal(""), running: ui.NewSignal(false), dark: ui.NewSignal(false)}
	people := []MentionItem{
		{Key: "a", Name: "Alice", Icon: icons.User},
		{Key: "b", Name: "Bob", Description: "reviewer", Icon: icons.User},
	}
	e.tt = ui.NewTester(func() {
		theme.Bind(theme.NewResolver(func() theme.Target {
			return theme.Target{Dark: e.dark.Get(), Accent: theme.AccentBlue, Contrast: 0.6, Reduced: true}
		}))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Justify(s.End), s.Padding(16)).Children(func() {
			e.handle = View(Spec{
				Key:         "cmp",
				Value:       e.value,
				Label:       func() string { return "Message" },
				Placeholder: func() string { return "Say something" },
				AutoFocus:   true,
				Mentions: func(q string) []MentionItem {
					var out []MentionItem
					for _, p := range people {
						if strings.HasPrefix(strings.ToLower(p.Name), strings.ToLower(q)) {
							out = append(out, p)
						}
					}
					return out
				},
				MentionsLabel: func() string { return "Members" },
				Running:       e.running.Get,
				OnSend: func() {
					e.sent = append(e.sent, e.value.Peek())
					e.value.Set("")
				},
				OnStop:    func() { e.stops++ },
				SendLabel: func() string { return "Send" },
				StopLabel: func() string { return "Stop" },
			})
		})
	}, 640, 480)
	t.Cleanup(e.tt.Close)
	e.settle()
	return e
}

func (e *composerEnv) settle() {
	for range 3 {
		e.tt.Frame()
	}
}

func (e *composerEnv) popOpen() bool { return e.handle.mentions.pop.Peek().open }

func assertClean(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("unexpected untracked reads: %v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("unexpected owned writes: %v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("unexpected static effects: %v", got)
	}
}

func TestViewMentionPickThenSend(t *testing.T) {
	e := newComposerEnv(t)
	if !e.tt.Focused("Message") {
		t.Fatal("AutoFocus should put the caret in the input")
	}
	e.tt.Key(0, ui.KeyEnter)
	e.settle()
	if len(e.sent) != 0 {
		t.Fatalf("empty draft must not send: %v", e.sent)
	}

	e.tt.Type("hi @")
	e.settle()
	if !e.popOpen() {
		t.Fatal("typing @ should open the mention list")
	}
	e.tt.Key(0, ui.KeyDown)
	e.tt.Key(0, ui.KeyEnter)
	e.settle()
	if e.popOpen() {
		t.Fatal("picking a mention should close the list")
	}
	if got := e.value.Peek(); got != "hi @Bob " {
		t.Fatalf("draft after pick = %q, want %q", got, "hi @Bob ")
	}
	if len(e.sent) != 0 {
		t.Fatal("Enter inside the mention list must pick, not send")
	}

	e.tt.Type("ok")
	e.tt.Key(0, ui.KeyEnter)
	e.settle()
	if len(e.sent) != 1 || e.sent[0] != "hi @Bob ok" {
		t.Fatalf("sent = %q, want [\"hi @Bob ok\"]", e.sent)
	}
	if e.handle.st.PlainText() != "" {
		t.Fatalf("clearing the draft should reset the editor, got %q", e.handle.st.PlainText())
	}
	assertClean(t, e.tt)
}

func TestViewMentionAvatarFollowsRendererWithStableKey(t *testing.T) {
	e := newComposerEnv(t)
	mounts, cleanups := 0, 0
	e.handle.mentions.source = func(query string) []MentionItem {
		item := MentionItem{Key: "a", Name: "Alice", Icon: icons.User, AvatarKey: "alice"}
		if query != "" {
			item.RenderAvatar = func(size float32) {
				mounts++
				ui.Box().Style(s.Width(size), s.Height(size))
				ui.OnCleanup(func() { cleanups++ })
			}
		}
		return []MentionItem{item}
	}
	e.tt.Type("@")
	e.settle()
	if !e.popOpen() || mounts != 0 {
		t.Fatalf("空查询应只显示图标，头像挂载 %d 次", mounts)
	}
	e.tt.Type("a")
	e.settle()
	if mounts != 1 || cleanups != 0 {
		t.Fatalf("同键候选补齐头像后应只挂载一次，挂载 %d 次，卸载 %d 次", mounts, cleanups)
	}
	e.tt.Type("l")
	e.settle()
	e.tt.Key(0, ui.KeyBackspace)
	e.settle()
	e.tt.Key(0, ui.KeyBackspace)
	e.settle()
	if !e.popOpen() || mounts != 1 || cleanups != 1 {
		t.Fatalf("同键头像应复用，回到空查询时卸载一次，挂载 %d 次，卸载 %d 次", mounts, cleanups)
	}
	assertClean(t, e.tt)
}

func TestViewMentionEscapeAndEmailAreIgnored(t *testing.T) {
	e := newComposerEnv(t)
	e.tt.Type("mail a@")
	e.settle()
	if e.popOpen() {
		t.Fatal("@ right after a letter (email) must not open the list")
	}
	e.tt.Type(" @zz")
	e.settle()
	if e.popOpen() {
		t.Fatal("a query with no match must not open the list")
	}
	e.value.Set("")
	e.settle()
	e.tt.Type("@a")
	e.settle()
	if !e.popOpen() {
		t.Fatal("@a should match Alice")
	}
	e.tt.Key(0, ui.KeyEscape)
	e.settle()
	if e.popOpen() || e.value.Peek() != "@a" {
		t.Fatalf("Esc should only close the list: open=%v draft=%q", e.popOpen(), e.value.Peek())
	}
	assertClean(t, e.tt)
}

func TestViewStopWhenRunningAndInsertAtCaret(t *testing.T) {
	e := newComposerEnv(t)
	e.running.Set(true)
	e.settle()
	if err := e.tt.Click("Stop"); err != nil {
		t.Fatalf("running with an empty draft should show Stop: %v", err)
	}
	e.settle()
	if e.stops != 1 {
		t.Fatalf("stops = %d, want 1", e.stops)
	}

	e.handle.InsertAtCaret("@Alice ")
	e.settle()
	if got := e.value.Peek(); got != "@Alice " {
		t.Fatalf("draft after InsertAtCaret = %q", got)
	}
	if _, ok := e.tt.Find("Send"); !ok {
		t.Fatal("a non-empty draft should switch Stop back to Send")
	}
	e.dark.Set(true)
	e.settle()
	assertClean(t, e.tt)
}

func TestViewStaticSurfaceAndOnCancel(t *testing.T) {
	newEnv := func(static bool, onCancel func()) *composerEnv {
		e := &composerEnv{value: ui.NewSignal(""), running: ui.NewSignal(false), dark: ui.NewSignal(false)}
		people := []MentionItem{
			{Key: "a", Name: "Alice", Icon: icons.User},
		}
		e.tt = ui.NewTester(func() {
			theme.Bind(theme.NewResolver(func() theme.Target {
				return theme.Target{Dark: e.dark.Get(), Accent: theme.AccentBlue, Contrast: 0.6, Reduced: true}
			}))
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Justify(s.End), s.Padding(16)).Children(func() {
				e.handle = View(Spec{
					Key:           "cmp",
					Value:         e.value,
					Label:         func() string { return "Message" },
					Placeholder:   func() string { return "Say something" },
					AutoFocus:     true,
					StaticSurface: static,
					Mentions: func(q string) []MentionItem {
						if strings.HasPrefix("alice", strings.ToLower(q)) {
							return people
						}
						return nil
					},
					MentionsLabel: func() string { return "Members" },
					OnCancel:      onCancel,
					SendLabel:     func() string { return "Send" },
					SendTooltip:   func() string { return "Send (Enter)" },
				})
			})
		}, 640, 480)
		t.Cleanup(e.tt.Close)
		e.settle()
		return e
	}

	// 1. StaticSurface 下聚焦与非聚焦的边框/阴影像素应完全一致，且不会跟随聚焦加深；普通模式聚焦应更深。
	pixelSum := func(e *composerEnv) int {
		card := e.handle.Card().Bounds()
		img := e.tt.Image()
		absInt := func(v int) int {
			if v < 0 {
				return -v
			}
			return v
		}
		sum := 0
		y := int(card.Y)
		for x := int(card.X + 24); x < int(card.X+card.W-24); x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			sum += absInt(255-int(r>>8)) + absInt(255-int(g>>8)) + absInt(255-int(b>>8))
		}
		return sum
	}
	normal := newEnv(false, nil)
	staticCancels := 0
	static := newEnv(true, func() { staticCancels++ })
	if static.tt.Focused("Message") != true || normal.tt.Focused("Message") != true {
		t.Fatal("AutoFocus should focus both inputs")
	}
	if got, want := pixelSum(static), pixelSum(normal); got >= want {
		t.Fatalf("StaticSurface focused border darkness = %d, normal focused = %d, want StaticSurface lighter", got, want)
	}
	focusedBorder := pixelSum(normal)
	normal.tt.Type("hello")
	normal.settle()
	if err := normal.tt.Focus("Send"); err != nil {
		t.Fatal(err)
	}
	normal.settle()
	if !normal.tt.Focused("Send") || pixelSum(normal) != focusedBorder || !static.tt.Focused("Message") {
		t.Fatal("焦点转到卡片内发送键后应保持聚焦边框，不影响另一窗口的输入焦点")
	}
	assertClean(t, static.tt)
	assertClean(t, normal.tt)

	// 2. @ 候选打开时 Esc 先关闭候选菜单，再按一次 Esc 才触发 OnCancel。
	static.tt.Type("@a")
	static.settle()
	if !static.popOpen() {
		t.Fatal("@a should open mention menu")
	}
	static.tt.Key(0, ui.KeyEscape)
	static.settle()
	if static.popOpen() {
		t.Fatal("first Esc should close mention menu")
	}
	if staticCancels != 0 {
		t.Fatalf("first Esc must not trigger OnCancel, got %d", staticCancels)
	}
	static.tt.Key(0, ui.KeyEscape)
	static.settle()
	if staticCancels != 1 {
		t.Fatalf("second Esc should trigger OnCancel once, got %d", staticCancels)
	}

	// 3. 焦点落在发送键上时按 Esc 也能触发 OnCancel。
	static.value.Set("hello")
	static.settle()
	if sendInfo, ok := static.tt.AccessByRole(ui.RoleButton, "Send"); !ok {
		t.Fatal("cannot find Send button")
	} else {
		static.tt.Key(0, ui.KeyTab)
		static.settle()
		_ = sendInfo
	}
	static.tt.Key(0, ui.KeyEscape)
	static.settle()
	if staticCancels != 2 {
		t.Fatalf("Esc with focus on card button should trigger OnCancel, got %d", staticCancels)
	}
	assertClean(t, static.tt)
}
