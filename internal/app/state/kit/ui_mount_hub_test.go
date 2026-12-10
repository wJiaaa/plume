package kit

import (
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/infra/locales"
)

func TestReadLocalesForUIReactiveSwitchAndFallback(t *testing.T) {
	// 1. nil 上下文安全退回 fallback。
	zh := locales.In("zh-Hans")
	en := locales.In("en")
	if got := ReadLocalesForUI(nil, en)().SettingsTitle(); got != en.SettingsTitle() {
		t.Fatalf("nil context 应退回 fallback，got=%q want=%q", got, en.SettingsTitle())
	}

	// 2. 活动窗口内响应中→英→中语言往返，且不触发根视图重建。
	rootBuilds := 0
	var tt *ui.Tester
	tt = ui.NewTester(func() {
		rootBuilds++
		c := ui.Current()
		readM := ReadLocalesForUI(c, zh)
		ui.Text(func() string {
			return readM().SettingsTitle()
		})
	}, 400, 200)
	defer tt.Close()
	defer tt.SetLocale("")

	tt.SetLocale("zh-Hans")
	tt.Frame()
	if !tt.HasText(zh.SettingsTitle()) {
		t.Fatalf("初始中文词条未渲染：got=%v want=%q", tt.Texts(), zh.SettingsTitle())
	}

	tt.SetLocale("en")
	tt.Frame()
	if !tt.HasText(en.SettingsTitle()) {
		t.Fatalf("切换英文后词条未原位更新：got=%v want=%q", tt.Texts(), en.SettingsTitle())
	}

	tt.SetLocale("zh-Hans")
	tt.Frame()
	if !tt.HasText(zh.SettingsTitle()) {
		t.Fatalf("切回中文后词条未原位恢复：got=%v want=%q", tt.Texts(), zh.SettingsTitle())
	}
	if rootBuilds != 1 {
		t.Fatalf("语言往返不应重建根视图：rootBuilds=%d", rootBuilds)
	}
	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("不应存在未追踪信号读取：%v", got)
	}
}

func TestUIMountHubNilAndOutsideContextSafety(t *testing.T) {
	var nilHub *UIMountHub
	if sig := nilHub.Mount(); sig == nil || sig.Peek() != 0 {
		t.Fatalf("nil hub Mount 应返回独立零值信号")
	}
	if ctx := nilHub.Notify(); ctx != nil {
		t.Fatalf("nil hub Notify 应返回 nil，got=%v", ctx)
	}

	var hub UIMountHub
	if sig := hub.Mount(); sig == nil || sig.Peek() != 0 {
		t.Fatalf("窗口外 Mount 应返回独立零值信号而不 panic")
	}
	if ctx := hub.Notify(); ctx != nil {
		t.Fatalf("无挂载时 Notify 应返回 nil，got=%v", ctx)
	}
}

func TestUIMountHubMultiWindowNotifyAndCleanup(t *testing.T) {
	var hub UIMountHub
	showSub := ui.NewSignal(true)

	var revA, revB *ui.Signal[uint64]
	ttA := ui.NewTester(func() {
		ui.Show(showSub.Get, func() {
			revA = hub.Mount()
			ui.Textf("A:%d", revA)
		})
	}, 300, 120)
	defer ttA.Close()

	ttB := ui.NewTester(func() {
		revB = hub.Mount()
		ui.Textf("B:%d", revB)
	}, 300, 120)
	defer ttB.Close()

	ttA.Frame()
	ttB.Frame()
	if !ttA.HasText("A:0") || !ttB.HasText("B:0") {
		t.Fatalf("初始挂载信号应为 0：A=%v B=%v", ttA.Texts(), ttB.Texts())
	}

	// 双窗同时接收一次广播。
	if first := hub.Notify(); first == nil {
		t.Fatalf("有活跃挂载时 Notify 应返回首个有效上下文")
	}
	ttA.Frame()
	ttB.Frame()
	if !ttA.HasText("A:1") || !ttB.HasText("B:1") {
		t.Fatalf("双窗均应递增到 1：A=%v B=%v", ttA.Texts(), ttB.Texts())
	}

	// 卸载窗口 A 的子树后，Notify 仅唤醒窗口 B，已卸载信号不再递增。
	showSub.Set(false)
	ttA.Frame()
	if first := hub.Notify(); first == nil {
		t.Fatalf("窗口 B 仍挂载时 Notify 应返回非 nil 上下文")
	}
	ttA.Frame()
	ttB.Frame()
	if revA.Peek() != 1 {
		t.Fatalf("窗口 A 子树已卸载，修订号不应继续递增：got=%d want=1", revA.Peek())
	}
	if !ttB.HasText("B:2") {
		t.Fatalf("窗口 B 应继续递增到 2：got=%v", ttB.Texts())
	}

	// 并发多协程 Notify 下 -race 零数据竞争。
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 10 {
				_ = hub.Notify()
			}
		}()
	}
	wg.Wait()
	ttB.Advance(16 * time.Millisecond)
	if revB.Peek() != 82 {
		t.Fatalf("80 次并发广播后窗口 B 修订号应为 82：got=%d", revB.Peek())
	}
	if revA.Peek() != 1 {
		t.Fatalf("并发广播后已卸载的窗口 A 信号仍应保持 1：got=%d", revA.Peek())
	}
}

func TestEditorAndDiffViewPreserveRootAcrossLocaleSwitch(t *testing.T) {
	ed := &editor.State{Buffer: editor.NewBuffer("package demo\nfunc Hi() {}\n"), ReadOnly: true}
	ds := &editor.DiffState{
		Old: editor.NewBuffer("old\n"), New: editor.NewBuffer("new\n"),
		Layout: editor.DiffUnified, FitContent: true,
	}
	rootBuilds := 0
	tt := ui.NewTester(func() {
		rootBuilds++
		ui.Text(locales.SettingsTitle)
		EditorView(ed).Key("kit-ed-locale")
		DiffView(ds).Key("kit-diff-locale")
	}, 480, 320)
	defer tt.Close()
	defer tt.SetLocale("")

	tt.SetLocale("zh-Hans")
	tt.Frame()
	if rootBuilds != 1 || !tt.HasText(locales.In("zh-Hans").SettingsTitle()) {
		t.Fatalf("初始中文挂载异常：rootBuilds=%d texts=%q", rootBuilds, tt.Texts())
	}
	tt.SetLocale("en")
	tt.Frame()
	if rootBuilds != 1 || !tt.HasText(locales.In("en").SettingsTitle()) || !tt.HasText("New text") {
		t.Fatalf("挂载 EditorView/DiffView 后切英文不得触发根重建且 DiffView 应更新语言：rootBuilds=%d texts=%q", rootBuilds, tt.Texts())
	}
	tt.SetLocale("zh-Hans")
	tt.Frame()
	if rootBuilds != 1 || !tt.HasText(locales.In("zh-Hans").SettingsTitle()) || !tt.HasText("新文本") {
		t.Fatalf("挂载 EditorView/DiffView 后切回中文不得触发根重建且 DiffView 应切回中文：rootBuilds=%d texts=%q", rootBuilds, tt.Texts())
	}
	if len(tt.Untracked()) > 0 || len(tt.OwnedWrites()) > 0 || len(tt.StaticEffects()) > 0 {
		t.Fatalf("EditorView/DiffView 语言往返不应产生响应式诊断异常：untracked=%v ownedWrites=%v staticEffects=%v",
			tt.Untracked(), tt.OwnedWrites(), tt.StaticEffects())
	}
}
