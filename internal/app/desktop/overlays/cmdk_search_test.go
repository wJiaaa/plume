package overlays

import (
	"context"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/prefs"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

type slowSearch struct {
	found  chan []session.SessionMessageHit
	finish chan bool // 是否搜完
}

func (f *slowSearch) run(
	_ context.Context, _ string, _ int, onHits func([]session.SessionMessageHit),
) (hits []session.SessionMessageHit, complete bool, err error) {
	for {
		select {
		case hits = <-f.found:
			onHits(hits)
		case complete = <-f.finish:
			return hits, complete, nil
		}
	}
}

func saveCmdKShot(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("PLUME_CMDK_VISUAL_DIR")
	if dir == "" {
		return
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

func TestCmdKTellsUnfinishedSearchFromNoMatch(t *testing.T) {
	a := &state.App{}
	a.Prefs.SetReduceMotion("on")
	win := a.MainWindow()
	win.CmdK.SetOpen(true)
	search := &slowSearch{found: make(chan []session.SessionMessageHit), finish: make(chan bool)}
	v := newView(a, &Host{
		Deps: Deps{SessionActionsHost: SessionActionsHost{
			ProjectNameForSession: func(session.Summary) string { return "" },
		}},
		searchMessages: search.run,
	})
	dark := os.Getenv("PLUME_CMDK_VISUAL_DARK") != ""
	p := theme.Compute(dark, prefs.AccentPresets[0].Color, 0.5)
	p.Reduced = true
	tt := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		v.buildCmdKOverlay(win)
	}, 760, 620)
	tt.SetDark(dark)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Advance(250 * time.Millisecond)

	m := locales.In("zh-Hans")
	waitText := func(text string) {
		t.Helper()
		deadline := time.After(5 * time.Second)
		tick := time.NewTicker(5 * time.Millisecond)
		defer tick.Stop()
		for tt.Frame(); !tt.HasText(text); tt.Frame() {
			select {
			case <-deadline:
				t.Fatalf("没等到 %q，画面=%q", text, tt.Texts())
			case <-tick.C:
			}
		}
	}

	// 搜索要等界面转起来才会开始，所以一边出帧一边交结果。
	pump := func(send func() bool) {
		t.Helper()
		deadline := time.After(5 * time.Second)
		tick := time.NewTicker(5 * time.Millisecond)
		defer tick.Stop()
		for !send() {
			select {
			case <-deadline:
				t.Fatal("搜索一直没有开始")
			case <-tick.C:
				tt.Frame()
			}
		}
	}
	found := func(hits ...session.SessionMessageHit) {
		t.Helper()
		pump(func() bool {
			select {
			case search.found <- hits:
				return true
			default:
				return false
			}
		})
	}
	finish := func(complete bool) {
		t.Helper()
		pump(func() bool {
			select {
			case search.finish <- complete:
				return true
			default:
				return false
			}
		})
	}

	// 还在搜时不能先说没有。
	tt.Type("甘特")
	waitText(m.CmdKSearching())
	if tt.HasText(m.CmdKEmpty()) {
		t.Fatalf("还没搜完就说没有匹配，画面=%q", tt.Texts())
	}

	// 先搜到的先显示；到时间没搜完，说明只搜了最近的。
	found(session.SessionMessageHit{SessionID: "s1", SessionTitle: "排期讨论", Snippet: "甘特图怎么画"})
	waitText("排期讨论")
	finish(false)
	waitText(m.CmdKGroupMessagesRecent())
	saveCmdKShot(t, tt, "partial")

	// 没搜完也没找到：说没搜完，不说没有。
	tt.Type("图")
	finish(false)
	waitText(m.CmdKSearchUnfinished())
	if tt.HasText(m.CmdKEmpty()) {
		t.Fatalf("没搜完不能当成没有匹配，画面=%q", tt.Texts())
	}
	saveCmdKShot(t, tt, "unfinished")

	// 搜完了确实没有，才说没有。
	tt.Type("表")
	finish(true)
	waitText(m.CmdKEmpty())
	assertReactiveClean(t, tt)
}
