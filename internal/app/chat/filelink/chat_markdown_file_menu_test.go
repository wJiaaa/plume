// chat_markdown_file_menu_test.go 回归验证独立会话窗中点击同名文件候选浮层预览项时会通知并聚焦主窗口。
package filelink

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
)

func TestFileCandidatesPopoverFromPopoutFocusesMainWindow(t *testing.T) {
	var openedPath string
	var openedLine int
	var focusedMain int
	var dispatched int

	rt := state.NewRuntime(state.RuntimeOptions{
		Dispatch: func(fn func()) {
			dispatched++
			fn()
		},
	})
	sw := &state.SessionPopoutWindow{SessionID: "s-pop"}
	cp := sw.EnsurePane()

	a := &state.App{
		RT: rt,
		Host: state.HostBridgeState{
			FocusMainWindow: func() { focusedMain++ },
		},
		Overlays: state.OverlayUIState{
			Popovers: state.PopoversUIState{
				FileCandidates: &state.FileCandidatesMenuState{
					PaneID:     cp.ID,
					Raw:        "main.go",
					Line:       42,
					Candidates: []string{"/tmp/repo/a/main.go", "/tmp/repo/b/main.go"},
				},
			},
		},
	}
	h := &Host{
		PreviewRelPath: func(p string) string { return p },
		OpenFilePreviewAtLine: func(p string, line int) {
			openedPath = p
			openedLine = line
		},
	}

	p := kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5)
	p.Reduced = true
	tester := ui.NewTester(func() {
		a.BindWindowPopout(sw)
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildFileCandidatesPopover(a, h)
		})
	}, 640, 480)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	if err := tester.Click("/tmp/repo/b/main.go"); err != nil {
		t.Fatalf("点击文件候选项失败：%v", err)
	}
	tester.Frame()
	if openedPath != "/tmp/repo/b/main.go" || openedLine != 42 {
		t.Fatalf("点击候选项应打开目标文件并定位行号：path=%q line=%d", openedPath, openedLine)
	}
	if a.Overlays.Popovers.FileCandidates != nil {
		t.Fatal("点击候选项后应关闭候选浮层")
	}
	if focusedMain != 1 || dispatched == 0 {
		t.Fatalf("独立会话窗点击候选预览项后必须通知并聚焦主窗口：focusedMain=%d dispatched=%d", focusedMain, dispatched)
	}
	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if ow := tester.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned writes: %v", ow)
	}
	if se := tester.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
}
