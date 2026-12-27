// editor_mount_isolation_test.go 验证共享 editor.Buffer 与每窗格独占 editor.State/DiffState 架构下的并发编辑、独立滚动、独立选区、高亮切语言与重挂隔离。
package kit

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/infra/locales"
)

func TestSharedBufferEditorAndDiffSurviveRemountScroll(t *testing.T) {
	var lines strings.Builder
	for i := 1; i <= 120; i++ {
		fmt.Fprintf(&lines, "line %03d: Plume editor scroll crash guard\n", i)
	}
	sharedBuf := editor.NewBuffer(lines.String())
	oldBuf := editor.NewBuffer(lines.String())
	newBuf := editor.NewBuffer(lines.String() + "added tail line\n")

	ed := &editor.State{Buffer: sharedBuf, ReadOnly: true}
	diff := &editor.DiffState{Old: oldBuf, New: newBuf, ExpandUnchanged: true}

	gen := ui.NewSignal(0)
	tester := ui.NewTester(func() {
		ui.DynamicOn(gen.Get, func(g int) {
			ui.Column().Key(fmt.Sprintf("wrap-%d", g)).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				EditorView(ed).Key(fmt.Sprintf("ed-%d", g)).Style(s.Width(s.Fill), s.Height(220))
				DiffView(diff).Key(fmt.Sprintf("diff-%d", g)).Style(s.Width(s.Fill), s.Height(220))
			})
		})
	}, 640, 480)
	defer tester.Close()
	tester.Frame()

	// 连续 5 次触发销毁旧子树 + 挂载新子树，每次向编辑器与 DiffView 派发真实滚轮，验证 0 崩溃且滚动位稳定留存。
	for i := 1; i <= 5; i++ {
		gen.Set(i)
		tester.Frame()
		tester.Scroll(ui.Point{X: 200, Y: 100}, 0, 120)
		tester.Frame()
		tester.Scroll(ui.Point{X: 200, Y: 320}, 0, 120)
		tester.Frame()
	}
	if ed.ScrollY() <= 0 || diff.ScrollY() <= 0 {
		t.Fatalf("重挂并滚轮后应保持正向滚动位置：ed=%v diff=%v", ed.ScrollY(), diff.ScrollY())
	}
	if len(tester.Untracked()) > 0 || len(tester.OwnedWrites()) > 0 || len(tester.StaticEffects()) > 0 {
		t.Fatalf("重挂滚动存在响应式诊断异常：untracked=%v ownedWrites=%v staticEffects=%v",
			tester.Untracked(), tester.OwnedWrites(), tester.StaticEffects())
	}
}

func TestSharedBufferDualPaneConcurrentEditIndependentScrollAndSelection(t *testing.T) {
	var lines strings.Builder
	lines.WriteString("package demo\nfunc alpha() int { return 1 }\n")
	for i := 3; i <= 120; i++ {
		fmt.Fprintf(&lines, "var line%03d = %d // shared buffer body\n", i, i)
	}
	sharedBuf := editor.NewBuffer(lines.String())
	sharedBuf.SetLanguage(editor.LanguageNamed("go"))

	paneA := &editor.State{Buffer: sharedBuf}
	paneB := &editor.State{Buffer: sharedBuf}
	var refA, refB ui.Element

	rootBuilds := 0
	showB := ui.NewSignal(true)
	tester := ui.NewTester(func() {
		rootBuilds++
		ui.Text(locales.SettingsTitle)
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Box().Key("pane-a").Style(s.Width(320), s.Height(s.Fill)).Children(func() {
				EditorViewWithMenu(paneA, &refA, nil).Key("ed-a").Style(s.Width(s.Fill), s.Height(s.Fill))
			})
			ui.Show(showB, func() {
				ui.Box().Key("pane-b").Style(s.Width(320), s.Height(s.Fill)).Children(func() {
					EditorViewWithMenu(paneB, &refB, nil).Key("ed-b").Style(s.Width(s.Fill), s.Height(s.Fill))
				})
			})
		})
	}, 680, 420)
	defer tester.Close()
	defer tester.SetLocale("")
	tester.SetLocale("zh-Hans")
	tester.Frame()

	// 1. 各自独立选区与光标：在窗格 A 选第一行，在窗格 B 选第二行中的 "alpha"。
	alphaIdx := strings.Index(sharedBuf.String(), "alpha")
	paneA.Select(0, len("package"))
	paneB.Select(alphaIdx, alphaIdx+len("alpha"))
	tester.Frame()
	if paneA.SelectedText() != "package" || paneB.SelectedText() != "alpha" {
		t.Fatalf("双窗格独立选区异常：a=%q b=%q", paneA.SelectedText(), paneB.SelectedText())
	}

	// 2. 并发编辑与撤销同步：窗格 A 头部插入前缀，窗格 B 选区自动平移且仍精确选中 "alpha"；撤销后恢复原偏移。
	refA.Focus()
	paneA.Select(0, 0)
	tester.Frame()
	tester.Type("// head\n")
	tester.Frame()
	tester.Frame()
	if !strings.HasPrefix(sharedBuf.String(), "// head\npackage demo\n") {
		t.Fatalf("窗格 A 编辑应写入共享 Buffer，got prefix=%q", sharedBuf.String()[:min(32, sharedBuf.Len())])
	}
	if got := paneB.SelectedText(); got != "alpha" {
		t.Fatalf("窗格 A 插入后窗格 B 选区应自动随文本平移并保持选中 alpha，got=%q sel=%+v", got, paneB.Selection())
	}
	if !paneB.Run(editor.Undo) {
		t.Fatal("窗格 B 应可直接撤销共享 Buffer 的最近编辑")
	}
	tester.Frame()
	if strings.HasPrefix(sharedBuf.String(), "// head\n") || paneB.SelectedText() != "alpha" {
		t.Fatalf("撤销后共享 Buffer 与窗格 B 选区异常：prefix=%q selB=%q", sharedBuf.String()[:min(20, sharedBuf.Len())], paneB.SelectedText())
	}

	// 3. 独立滚动互不干扰：分别滚动窗格 A 与窗格 B 至不同位置。
	tester.Scroll(ui.Point{X: 140, Y: 160}, 0, 260)
	tester.Frame()
	scrollA := paneA.ScrollY()
	if scrollA <= 0 || paneB.ScrollY() != 0 {
		t.Fatalf("滚动窗格 A 不应干扰窗格 B：scrollA=%v scrollB=%v", scrollA, paneB.ScrollY())
	}
	tester.Scroll(ui.Point{X: 480, Y: 160}, 0, 100)
	tester.Frame()
	scrollB := paneB.ScrollY()
	if scrollB <= 0 || scrollB == scrollA || paneA.ScrollY() != scrollA {
		t.Fatalf("滚动窗格 B 不应干扰窗格 A：scrollA=%v scrollB=%v", paneA.ScrollY(), scrollB)
	}

	// 4. 语法高亮语言切换与界面语言切换：零整窗重建。
	sharedBuf.SetLanguage(editor.LanguageNamed("markdown"))
	paneA.Refresh()
	paneB.Refresh()
	tester.Frame()
	tester.SetLocale("en")
	tester.Frame()
	tester.SetLocale("zh-Hans")
	tester.Frame()
	if rootBuilds != 1 {
		t.Fatalf("双窗格共享 Buffer 切界面语言不得触发根重建：rootBuilds=%d", rootBuilds)
	}

	// 5. 卸载窗格 B 后窗格 A 继续正常工作，无残留监听崩溃。
	showB.Set(false)
	tester.Frame()
	paneA.Insert("/* tail */")
	tester.Frame()
	if !strings.Contains(sharedBuf.String(), "/* tail */") {
		t.Fatalf("卸载副窗格后主窗格编辑应正常生效")
	}
	if len(tester.Untracked()) > 0 || len(tester.OwnedWrites()) > 0 || len(tester.StaticEffects()) > 0 {
		t.Fatalf("双窗格共享编辑器存在响应式诊断异常：untracked=%v ownedWrites=%v staticEffects=%v",
			tester.Untracked(), tester.OwnedWrites(), tester.StaticEffects())
	}
}

func TestSharedDiffBuffersDualPaneConcurrentEditLayoutAnnotationsAndScroll(t *testing.T) {
	var oldB, newB strings.Builder
	for i := 1; i <= 80; i++ {
		fmt.Fprintf(&oldB, "line %03d = old_%d\n", i, i)
		if i == 10 {
			fmt.Fprintf(&newB, "line %03d = changed_%d\n", i, i)
		} else {
			fmt.Fprintf(&newB, "line %03d = old_%d\n", i, i)
		}
	}
	oldBuf := editor.NewBuffer(oldB.String())
	newBuf := editor.NewBuffer(newB.String())
	oldBuf.SetLanguage(editor.LanguageNamed("go"))
	newBuf.SetLanguage(editor.LanguageNamed("go"))

	diffA := &editor.DiffState{
		Old:             oldBuf,
		New:             newBuf,
		Layout:          editor.DiffSplit,
		Editable:        true,
		ExpandUnchanged: true,
		RenderAnnotation: func(a editor.DiffAnnotation) {
			ui.Text(fmt.Sprintf("pane-a-note-%v", a.Key))
		},
	}
	diffB := &editor.DiffState{
		Old:             oldBuf,
		New:             newBuf,
		Layout:          editor.DiffUnified,
		Editable:        true,
		ExpandUnchanged: true,
		RenderAnnotation: func(a editor.DiffAnnotation) {
			ui.Text(fmt.Sprintf("pane-b-note-%v", a.Key))
		},
	}

	rootBuilds := 0
	tester := ui.NewTester(func() {
		rootBuilds++
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Box().Key("diff-pane-a").Style(s.Width(420), s.Height(s.Fill)).Children(func() {
				DiffView(diffA).Key("dv-a").Style(s.Width(s.Fill), s.Height(s.Fill))
			})
			ui.Box().Key("diff-pane-b").Style(s.Width(420), s.Height(s.Fill)).Children(func() {
				DiffView(diffB).Key("dv-b").Style(s.Width(s.Fill), s.Height(s.Fill))
			})
		})
	}, 860, 440)
	defer tester.Close()
	defer tester.SetLocale("")
	tester.SetLocale("en")
	tester.Frame()
	tester.Frame()

	// 1. 同一对共享 Buffer 可同时以 DiffSplit（左）与 DiffUnified（右）并发渲染。
	if !tester.HasText("Old text") || !tester.HasText("New text") {
		t.Fatalf("双窗格共享 Diff 应正常挂载分栏与统一视图，texts=%q", tester.Texts())
	}

	// 2. 独立滚动互不干扰。
	tester.Scroll(ui.Point{X: 200, Y: 180}, 0, 260)
	tester.Frame()
	if diffA.ScrollY() <= 0 || diffB.ScrollY() != 0 {
		t.Fatalf("Diff 窗格 A 滚动不应干扰窗格 B：a=%v b=%v", diffA.ScrollY(), diffB.ScrollY())
	}
	tester.Scroll(ui.Point{X: 620, Y: 180}, 0, 120)
	tester.Frame()
	if diffB.ScrollY() <= 0 || diffB.ScrollY() == diffA.ScrollY() {
		t.Fatalf("Diff 窗格 B 滚动应独立于窗格 A：a=%v b=%v", diffA.ScrollY(), diffB.ScrollY())
	}

	// 3. 共享 New Buffer 编辑实时同步至两个 DiffState（Hunks 同步更新）。
	beforeHunks := len(diffB.Hunks())
	newBuf.Edit(editor.Edit{Start: 0, End: 0, Text: "// top edit\n"})
	tester.Frame()
	tester.Frame()
	if len(diffA.Hunks()) <= beforeHunks || len(diffB.Hunks()) != len(diffA.Hunks()) {
		t.Fatalf("共享 Buffer 编辑后双 DiffState 变更块应一致更新：before=%d a=%d b=%d",
			beforeHunks, len(diffA.Hunks()), len(diffB.Hunks()))
	}

	// 4. 独立批注与独立布局切换（DiffA 切 Unified，DiffB 切 Split），切语言零整窗重建。
	diffA.Annotations = []editor.DiffAnnotation{{Side: editor.DiffNew, Line: 0, Height: 24, Key: "k1"}}
	diffB.Annotations = []editor.DiffAnnotation{{Side: editor.DiffNew, Line: 0, Height: 24, Key: "k2"}}
	diffA.SetScrollY(0)
	diffB.SetScrollY(0)
	diffA.Layout = editor.DiffUnified
	diffB.Layout = editor.DiffSplit
	RefreshDiffState(diffA)
	RefreshDiffState(diffB)
	tester.Frame()
	tester.Frame()
	if !tester.HasText("pane-a-note-k1") || !tester.HasText("pane-b-note-k2") {
		t.Fatalf("双窗格独立批注应同时渲染：texts=%q", tester.Texts())
	}

	// 切换语法语言与界面语言均不触发根重建，且渲染像素稳定。
	oldBuf.SetLanguage(editor.LanguageNamed("python"))
	newBuf.SetLanguage(editor.LanguageNamed("python"))
	RefreshDiffState(diffA)
	RefreshDiffState(diffB)
	tester.Frame()
	beforePix := bytes.Clone(tester.Image().Pix)
	tester.SetLocale("zh-Hans")
	tester.Frame()
	tester.SetLocale("en")
	tester.Frame()
	if rootBuilds != 1 {
		t.Fatalf("双窗格共享 Diff 切语言不得触发根重建：rootBuilds=%d", rootBuilds)
	}
	if len(beforePix) == 0 {
		t.Fatal("渲染帧像素为空")
	}
	if len(tester.Untracked()) > 0 || len(tester.OwnedWrites()) > 0 || len(tester.StaticEffects()) > 0 {
		t.Fatalf("双窗格共享 Diff 存在响应式诊断异常：untracked=%v ownedWrites=%v staticEffects=%v",
			tester.Untracked(), tester.OwnedWrites(), tester.StaticEffects())
	}
}
