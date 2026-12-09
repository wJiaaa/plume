// editor_mount_isolation_regression_test.go 覆盖 ISS-14：editor.View 与 DiffView 重挂期隔离内部 ed 杜绝 onScroll SIGSEGV。
package kit

import (
	"fmt"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func TestAcquireEditorAndDiffStateSurviveRemountScroll(t *testing.T) {
	var lines strings.Builder
	for i := 1; i <= 120; i++ {
		fmt.Fprintf(&lines, "line %03d: Plume editor scroll crash regression guard\n", i)
	}
	srcEd := &editor.State{
		Buffer:   editor.NewBuffer(lines.String()),
		ReadOnly: true,
	}
	srcDiff := &editor.DiffState{
		Old: editor.NewBuffer(lines.String()),
		New: editor.NewBuffer(lines.String() + "added tail line\n"),
	}

	gen := ui.NewSignal(0)
	tester := ui.NewTester(func() {
		ui.DynamicOn(gen.Get, func(g int) {
			ui.Column().Key(fmt.Sprintf("wrap-%d", g)).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				editor.View(AcquireEditorState("remount-pane", srcEd)).Key(fmt.Sprintf("ed-%d", g)).Style(s.Width(s.Fill), s.Height(220))
				editor.DiffView(AcquireDiffState("remount-pane", srcDiff)).Key(fmt.Sprintf("diff-%d", g)).Style(s.Width(s.Fill), s.Height(220))
			})
		})
	}, 640, 480)
	tester.Frame()

	// 连续 5 次触发销毁旧子树 + 挂载新子树，每次均向编辑器与 DiffView 派发真实滚轮事件，验证 0 SIGSEGV 且外部 srcEd 指针不变。
	origPtr := srcEd
	for i := 1; i <= 5; i++ {
		gen.Set(i)
		tester.Frame()
		tester.Scroll(ui.Point{X: 200, Y: 100}, 0, 120)
		tester.Frame()
		tester.Scroll(ui.Point{X: 200, Y: 320}, 0, 120)
		tester.Frame()
		if srcEd != origPtr {
			t.Fatalf("第 %d 次重挂后外部 srcEd 指针不应被替换", i)
		}
	}
	if srcEd.ScrollY() <= 0 {
		t.Fatalf("重挂卸载时应将用户滚动位置同步回外部 srcEd，got scrollY=%v", srcEd.ScrollY())
	}
}
