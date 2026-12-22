// editor_mount_isolation_test.go 验证 editor.View 与 DiffView 重挂期所有权隔离、单窗格零克隆与双窗格并发同步。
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
		fmt.Fprintf(&lines, "line %03d: Plume editor scroll crash guard\n", i)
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

func TestAcquireEditorAndDiffStateSinglePaneZeroCloneAndDualPaneIsolated(t *testing.T) {
	var lines strings.Builder
	for i := 1; i <= 100; i++ {
		fmt.Fprintf(&lines, "line %03d: ownership isolation test\n", i)
	}
	srcEd := &editor.State{Buffer: editor.NewBuffer(lines.String()), ReadOnly: true}
	srcDiff := &editor.DiffState{
		Old: editor.NewBuffer(lines.String()),
		New: editor.NewBuffer(lines.String() + "added tail\n"),
	}

	remountGen := ui.NewSignal(0)
	showSecond := ui.NewSignal(false)
	var mainEd, secondEd *editor.State
	var mainDiff, secondDiff *editor.DiffState

	tester := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.DynamicOn(remountGen.Get, func(g int) {
				ui.Column().Key(fmt.Sprintf("pane-a-%d", g)).Style(s.Width(320), s.Height(s.Fill)).Children(func() {
					mainEd = AcquireEditorState("pane-a", srcEd)
					editor.View(mainEd).Key(fmt.Sprintf("a-ed-%d", g)).Style(s.Width(s.Fill), s.Height(200))
					mainDiff = AcquireDiffState("pane-a", srcDiff)
					editor.DiffView(mainDiff).Key(fmt.Sprintf("a-diff-%d", g)).Style(s.Width(s.Fill), s.Height(200))
				})
			})
			ui.Show(showSecond, func() {
				ui.Column().Key("pane-b").Style(s.Width(320), s.Height(s.Fill)).Children(func() {
					secondEd = AcquireEditorState("pane-b", srcEd)
					editor.View(secondEd).Key("b-ed").Style(s.Width(s.Fill), s.Height(200))
					secondDiff = AcquireDiffState("pane-b", srcDiff)
					editor.DiffView(secondDiff).Key("b-diff").Style(s.Width(s.Fill), s.Height(200))
				})
			})
		})
	}, 680, 460)
	tester.Frame()

	// 单窗格首次挂载与顺序重挂均零克隆，直接返回原实例。
	if mainEd != srcEd || mainDiff != srcDiff {
		t.Fatalf("单窗格首次挂载应零克隆复用原实例: mainEd==srcEd(%v) mainDiff==srcDiff(%v)", mainEd == srcEd, mainDiff == srcDiff)
	}
	for i := 1; i <= 4; i++ {
		remountGen.Set(i)
		tester.Frame()
		if mainEd != srcEd || mainDiff != srcDiff {
			t.Fatalf("第 %d 次同窗格顺序重挂应继续复用原实例而非克隆", i)
		}
		tester.Scroll(ui.Point{X: 120, Y: 100}, 0, 80)
		tester.Frame()
	}
	if srcEd.ScrollY() <= 0 {
		t.Fatalf("主窗格直接操作 srcEd，滚动偏移应实时反映在 srcEd 上，got=%v", srcEd.ScrollY())
	}

	// 打开并发第二窗格：第二窗格自动分配隔离副本，且 Sync*Clones 同步属性并安全滚轮。
	showSecond.Set(true)
	tester.Frame()
	if secondEd == nil || secondEd == srcEd {
		t.Fatalf("并发第二窗格应分配隔离 *editor.State 副本")
	}
	if secondDiff == nil || secondDiff == srcDiff {
		t.Fatalf("并发第二窗格应分配隔离 *editor.DiffState 副本")
	}

	srcEd.LineBackgrounds = []editor.LineBackground{{First: 2, Last: 2, Color: s.RGB(255, 240, 200)}}
	SyncEditorClones(srcEd)
	if len(secondEd.LineBackgrounds) != 1 || secondEd.LineBackgrounds[0].First != 2 {
		t.Fatalf("SyncEditorClones 应将 LineBackgrounds 同步到并发副窗格")
	}
	srcDiff.Wrap = true
	SyncDiffClones(srcDiff)
	if !secondDiff.Wrap {
		t.Fatalf("SyncDiffClones 应将 Wrap 等配置同步到并发副窗格")
	}

	tester.Scroll(ui.Point{X: 460, Y: 100}, 0, 80)
	tester.Scroll(ui.Point{X: 460, Y: 300}, 0, 80)
	tester.Frame()

	// 卸载并发副窗格后主窗格依然完好可滚。
	showSecond.Set(false)
	tester.Frame()
	tester.Scroll(ui.Point{X: 120, Y: 100}, 0, 40)
	tester.Frame()
}
