// user_bubble_seq_actions_test.go 回归验证新发乐观用户消息落盘回填 Seq 后，撤销/编辑/分支按钮立即响应式挂载。
package transcript

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestUserBubbleActionsAppearAfterSeqBackfill(t *testing.T) {
	msg := &statetranscript.ChatMessage{
		Id:   1,
		Mine: true,
		Text: "你好呀",
		Seq:  -1,
		Done: true,
	}
	sv := &state.SessionView{
		Id:       "sess-seq-backfill",
		Messages: []*statetranscript.ChatMessage{msg},
	}
	a := &state.App{
		DataDir:   t.TempDir(),
		CurrentID: sv.Id,
		Views:     map[string]*state.SessionView{sv.Id: sv},
		RT:        &state.Runtime{},
	}
	a.Prefs.SetReduceMotion("on")
	a.EnsurePanes()
	a.Composer.Panes.Primary.SessionID = sv.Id

	var outerBuilds int
	v := newView(a, &Host{})
	tt := ui.NewTester(func() {
		p := theme.Compute(false, theme.AccentBlue, 0.5)
		p.Reduced = true
		theme.Bind(theme.StaticReader(p))
		outerBuilds++
		row := ui.Column().Key("seq-row").Style(s.Width(s.Fill), s.Background(p.Shell), s.Padding(12))
		row.Children(func() {
			v.buildUserMessageActionsFor(
				sv,
				a.Composer.Panes.Primary,
				msg,
				row,
				func() bool { return true },
				func() bool { return true },
				func() bool { return false },
			)
		})
	}, 640, 200)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	msgs := locales.In("zh-Hans")
	hasLabel := func(want string) bool {
		for _, acc := range tt.AccessAll() {
			if acc.Name == want {
				return true
			}
		}
		return false
	}

	wantLabels := []string{
		msgs.ChatRevertEditLabel(),
		msgs.ChatEditResendLabel(),
		msgs.ChatForkHere(),
	}
	for _, lbl := range wantLabels {
		if hasLabel(lbl) {
			t.Fatalf("Seq=-1 乐观态不应提前渲染操作按钮 %q", lbl)
		}
	}
	dumpSeqPNG := func(name string) {
		dir := os.Getenv("PLUME_DUMP_QA_DIR")
		if dir == "" {
			return
		}
		_ = os.MkdirAll(dir, 0o755)
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		_ = png.Encode(f, tt.Image())
	}
	dumpSeqPNG("13_user_actions_before_seq.png")

	// 模拟 turn_runner 落盘后写回 res.UserSeq 并通知会话消息信号。
	msg.Seq = 0
	a.ViewSignal(sv.Id, sv).BumpMessages()
	tt.Frame()
	tt.Frame()
	dumpSeqPNG("14_user_actions_after_seq.png")

	for _, lbl := range wantLabels {
		if !hasLabel(lbl) {
			t.Fatalf("回填 Seq=0 并通知会话消息信号后缺少操作按钮 %q", lbl)
		}
	}
	if outerBuilds != 1 {
		t.Fatalf("回填 Seq 不应触发外层操作行重建：outerBuilds=%d", outerBuilds)
	}
}

func TestReplyActionFooterConvertsZeroBasedSeqToOneBasedTarget(t *testing.T) {
	asst1 := &statetranscript.ChatMessage{Id: 11, Mine: false, Text: "第一条智能体回复", Seq: 1, Done: true}
	asst2 := &statetranscript.ChatMessage{Id: 12, Mine: false, Text: "第二条智能体回复", Seq: 3, Done: true}
	asstZero := &statetranscript.ChatMessage{Id: 13, Mine: false, Text: "首条就是智能体消息", Seq: 0, Done: true}
	sv := &state.SessionView{
		Id:       "sess-reply-seq",
		Messages: []*statetranscript.ChatMessage{asstZero, asst1, asst2},
	}
	a := &state.App{
		DataDir:   t.TempDir(),
		CurrentID: sv.Id,
		Views:     map[string]*state.SessionView{sv.Id: sv},
		RT:        &state.Runtime{},
	}
	a.Prefs.SetReduceMotion("on")
	a.EnsurePanes()
	a.Composer.Panes.Primary.SessionID = sv.Id

	var gotTargets []string
	var gotSessions []string
	v := newView(a, &Host{
		BuildReplyActionsForTarget: func(sessionID, targetID string) bool {
			gotSessions = append(gotSessions, sessionID)
			gotTargets = append(gotTargets, targetID)
			return true
		},
	})
	tt := ui.NewTester(func() {
		p := theme.Compute(false, theme.AccentBlue, 0.5)
		p.Reduced = true
		theme.Bind(theme.StaticReader(p))
		box := ui.Column().Key("reply-seq-box").Style(s.Width(s.Fill), s.Background(p.Shell), s.Padding(12))
		box.Children(func() {
			for _, m := range []*statetranscript.ChatMessage{asstZero, asst1, asst2} {
				v.buildReplyActionsFor(sv, a.Composer.Panes.Primary, m, box, func() bool { return true }, false, func() bool { return true }, nil, false)
			}
		})
	}, 480, 220)
	defer tt.Close()
	tt.Frame()

	want := []string{"seq:1", "seq:2", "seq:4"}
	if len(gotTargets) != len(want) {
		t.Fatalf("期望透传 3 个 1-based 目标，got=%v", gotTargets)
	}
	for i := range want {
		if gotTargets[i] != want[i] || gotSessions[i] != sv.Id {
			t.Fatalf("第 %d 条智能体回复目标不符: got=(%q,%q) want=(%q,%q)", i, gotSessions[i], gotTargets[i], sv.Id, want[i])
		}
	}
}
