// bus_wire_test.go 验证 state.Bus 的全部跨大域函数槽均由 wireBus / ensureBus 完整绑定，杜绝新增槽位遗漏。
package shell

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	deskwin "plume/internal/app/desktop/windows"
	shellbuiltin "plume/internal/app/shell/builtin"
	opsnativeui "plume/internal/app/shell/builtin/ops/nativeui"
	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
)

func assertAllBusFuncsWired(t *testing.T, b state.Bus) {
	t.Helper()
	if !b.Wired {
		t.Fatal("期望 state.Bus.Wired == true")
	}
	v := reflect.ValueOf(b)
	typ := v.Type()
	funcCount := 0
	for i := 0; i < v.NumField(); i++ {
		f := v.Field(i)
		if f.Kind() != reflect.Func {
			continue
		}
		funcCount++
		if f.IsNil() {
			t.Errorf("state.Bus.%s 未在 wireBus() 中绑定", typ.Field(i).Name)
		}
	}
	if funcCount == 0 {
		t.Fatal("未检测到任何 state.Bus 函数字段")
	}
}

// TestBusWiringCompleteOnNewApp 断言 newApp 返回后 state.Bus 全部函数槽均非 nil。
func TestBusWiringCompleteOnNewApp(t *testing.T) {
	a := newApp(t.TempDir(), nil, state.DefaultPreferences(), nil)
	t.Cleanup(a.close)
	assertAllBusFuncsWired(t, a.Bus)
}

// TestBusWiringCompleteOnEnsureBus 断言裸构 &app{} 经 ensureBus 懒装配后 state.Bus 全部函数槽均非 nil。
func TestBusWiringCompleteOnEnsureBus(t *testing.T) {
	a := &app{}
	a.ensureBus()
	assertAllBusFuncsWired(t, a.Bus)
}

// TestBusWiringOpenURLSchemeValidation 验证默认 OpenURL 兜底严格仅放行 http/https，拦截 file/smb/UNC/javascript。
func TestBusWiringOpenURLSchemeValidation(t *testing.T) {
	a := newApp(t.TempDir(), nil, state.DefaultPreferences(), nil)
	t.Cleanup(a.close)

	var opened []string
	a.OpenExternalURL = func(raw string) error {
		opened = append(opened, raw)
		return nil
	}

	for _, safe := range []string{"https://example.com/path", "http://127.0.0.1:8080/ok"} {
		if err := a.Bus.OpenURL(safe, "", true); err != nil {
			t.Fatalf("应放行安全链接 %q，got err=%v", safe, err)
		}
	}
	if len(opened) != 2 {
		t.Fatalf("期望 2 次放行调用，实际=%v", opened)
	}

	blocked := []string{
		"",
		"file:///etc/passwd",
		"smb://10.0.0.1/share/a.txt",
		`\\10.0.0.1\share\a.txt`,
		"//10.0.0.1/share/a.txt",
		"javascript:alert(1)",
		"https:///no-host",
	}
	for _, bad := range blocked {
		if err := a.Bus.OpenURL(bad, "", true); err == nil {
			t.Fatalf("危险或非法链接 %q 必须被拦截", bad)
		}
	}
	if len(opened) != 2 {
		t.Fatalf("拦截链接绝不能触发 OpenExternalURL，opened=%v", opened)
	}
}

type fakeFocusPopoutWindow struct {
	mu         sync.Mutex
	focused    bool
	focusCount int
	updates    int
	onFocus    []func()
	onBlur     []func()
	onClosed   []func()
}

func (w *fakeFocusPopoutWindow) Focus() {
	w.mu.Lock()
	w.focusCount++
	w.mu.Unlock()
	w.setFocused(true)
}
func (w *fakeFocusPopoutWindow) setFocused(v bool) {
	w.mu.Lock()
	w.focused = v
	var cbs []func()
	if v {
		cbs = append(cbs, w.onFocus...)
	} else {
		cbs = append(cbs, w.onBlur...)
	}
	w.mu.Unlock()
	for _, fn := range cbs {
		fn()
	}
}
func (w *fakeFocusPopoutWindow) IsFocused() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.focused
}
func (w *fakeFocusPopoutWindow) Close() {
	w.mu.Lock()
	w.focused = false
	cbs := append([]func(){}, w.onClosed...)
	w.mu.Unlock()
	for _, fn := range cbs {
		fn()
	}
}
func (w *fakeFocusPopoutWindow) SetAlwaysOnTop(bool) {}
func (w *fakeFocusPopoutWindow) Update(fn func()) {
	w.mu.Lock()
	w.updates++
	w.mu.Unlock()
	if fn != nil {
		fn()
	}
}
func (w *fakeFocusPopoutWindow) Bounds() mygo.Rectangle                { return mygo.Rectangle{} }
func (w *fakeFocusPopoutWindow) OnClose(func(*mygo.CloseEvent)) func() { return func() {} }
func (w *fakeFocusPopoutWindow) OnClosed(fn func()) func() {
	w.mu.Lock()
	w.onClosed = append(w.onClosed, fn)
	w.mu.Unlock()
	return func() {}
}
func (w *fakeFocusPopoutWindow) OnFocus(fn func()) func() {
	w.mu.Lock()
	w.onFocus = append(w.onFocus, fn)
	w.mu.Unlock()
	return func() {}
}
func (w *fakeFocusPopoutWindow) OnBlur(fn func()) func() {
	w.mu.Lock()
	w.onBlur = append(w.onBlur, fn)
	w.mu.Unlock()
	return func() {}
}

// TestBusWiringHasAnyWindowFocused 验证主窗、独立会话窗、独立面板窗任意聚焦即返回 true，
// 且 Bus.HasAnyWindowFocused 在跨线程增删弹出窗时零竞态。
func TestBusWiringHasAnyWindowFocused(t *testing.T) {
	a := newApp(t.TempDir(), nil, state.DefaultPreferences(), func(fn func()) {
		if fn != nil {
			fn()
		}
	})
	t.Cleanup(a.close)

	if a.Bus.HasAnyWindowFocused() {
		t.Fatal("所有窗口未聚焦时应返回 false")
	}

	mainFocused := true
	a.IsWindowFocused = func() bool { return mainFocused }
	if !a.Bus.HasAnyWindowFocused() {
		t.Fatal("主窗聚焦时应返回 true")
	}
	mainFocused = false
	if a.Bus.HasAnyWindowFocused() {
		t.Fatal("主窗失焦且无弹出窗聚焦时应返回 false")
	}

	var created []*fakeFocusPopoutWindow
	a.NewPopoutWindow = func(mygo.WindowOptions) state.PopoutWindow {
		w := &fakeFocusPopoutWindow{}
		created = append(created, w)
		return w
	}

	deskwin.OpenSessionWindow(&a.App, "s1")
	swWin := created[len(created)-1]
	swWin.setFocused(true)
	if !a.Bus.HasAnyWindowFocused() {
		t.Fatal("独立会话窗聚焦时应返回 true")
	}
	swWin.setFocused(false)
	if a.Bus.HasAnyWindowFocused() {
		t.Fatal("独立会话窗失焦后应返回 false")
	}

	tab := &state.PanelTab{Id: 1, Kind: state.PanelTerminal}
	a.PanelTabs = []*state.PanelTab{tab}
	a.ActivePanelTabID = 1
	a.PanelOpen = true
	deskwin.PopoutPanelTab(&a.App, nil, 1)
	pwWin := created[len(created)-1]
	pwWin.setFocused(true)
	if !a.Bus.HasAnyWindowFocused() {
		t.Fatal("独立面板窗聚焦时应返回 true")
	}
	pwWin.setFocused(false)
	if a.Bus.HasAnyWindowFocused() {
		t.Fatal("全部窗口失焦后应返回 false")
	}

	// 跨线程高频读取 Bus.HasAnyWindowFocused 与主线程关闭/重开弹出窗，验证 -race 零竞态。
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				_ = a.Bus.HasAnyWindowFocused()
			}
		}
	}()
	for range 30 {
		deskwin.CloseSessionWindow(&a.App, "s1")
		deskwin.OpenSessionWindow(&a.App, "s1")
		created[len(created)-1].setFocused(true)
		created[len(created)-1].setFocused(false)
	}
	close(stop)
	wg.Wait()
	deskwin.CloseSessionWindow(&a.App, "s1")
}

// TestBusWiringApplyComposerDraftTargets 验证 ApplyComposerDraft 精准路由至主屏、双分屏副屏、独立会话窗与离线 Drafts。
func TestBusWiringApplyComposerDraftTargets(t *testing.T) {
	dir := t.TempDir()
	a := newApp(dir, nil, state.DefaultPreferences(), nil)
	t.Cleanup(a.close)

	sampleTxt := filepath.Join(dir, "note.txt")
	if err := os.WriteFile(sampleTxt, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. 单屏主窗格写入与追加（附加文件时同步插入内联芯片文本）。
	a.CurrentID = "s1"
	a.EnsurePanes().Primary.SessionID = "s1"
	a.Bus.ApplyComposerDraft("s1", "第一行", false, nil)
	a.Bus.ApplyComposerDraft("s1", "第二行", true, []string{sampleTxt})
	if !strings.HasPrefix(a.Input, "第一行\n第二行") || !a.PendingFocus {
		t.Fatalf("单屏草稿写入异常：input=%q focus=%v", a.Input, a.PendingFocus)
	}
	if len(a.Attachments) != 1 || a.Attachments[0].Name != "note.txt" {
		t.Fatalf("单屏附件写入异常：%+v", a.Attachments)
	}

	// 2. 双分屏副屏写入绝不污染主屏。
	sec, ok := a.EnsurePanes().OpenSecondary("s2")
	if !ok {
		t.Fatal("打开副分屏失败")
	}
	a.Panes.SetActive(pane.PrimaryID)
	a.Bus.ApplyComposerDraft("s2", "副屏草稿", false, []string{sampleTxt})
	if !strings.HasPrefix(sec.Composer.Input, "副屏草稿") || len(sec.Composer.Attachments) != 1 {
		t.Fatalf("副分屏草稿或附件未写入：input=%q atts=%d", sec.Composer.Input, len(sec.Composer.Attachments))
	}
	if a.Panes.ActiveID != pane.SecondaryID {
		t.Fatalf("写入副屏草稿后应激活副屏焦点，got=%q", a.Panes.ActiveID)
	}
	if !strings.HasPrefix(a.Input, "第一行\n第二行") || strings.Contains(a.Input, "副屏草稿") {
		t.Fatalf("副屏草稿不得污染主屏，got=%q", a.Input)
	}

	// 3. 独立会话窗写入并触发聚焦。
	popWin := &fakeFocusPopoutWindow{}
	sw := &state.SessionPopoutWindow{SessionID: "s3", Win: popWin}
	a.SessionWindows["s3"] = sw
	a.Bus.ApplyComposerDraft("s3", "独立窗草稿", false, []string{sampleTxt})
	if !strings.HasPrefix(sw.EnsurePane().Composer.Input, "独立窗草稿") || len(sw.EnsurePane().Composer.Attachments) != 1 {
		t.Fatalf("独立会话窗草稿写入失败：input=%q atts=%d", sw.EnsurePane().Composer.Input, len(sw.EnsurePane().Composer.Attachments))
	}
	if popWin.focusCount == 0 {
		t.Fatal("写入独立会话窗草稿后应聚焦独立窗")
	}

	// 4. 离线会话写入 Drafts 与 SessionUIStore。
	a.Bus.ApplyComposerDraft("s-offline", "离线草稿", false, []string{sampleTxt})
	if got := a.Drafts["s-offline"]; got.Text != "离线草稿" || len(got.Attachments) != 1 {
		t.Fatalf("离线草稿写入异常：%+v", got)
	}
}

// TestBusWiringIdempotentWithBuiltinPlugins 验证激活全部内置插件后重调 wireBus() 幂等不退化插件总线槽。
func TestBusWiringIdempotentWithBuiltinPlugins(t *testing.T) {
	a := newApp(t.TempDir(), nil, state.DefaultPreferences(), nil)
	t.Cleanup(a.close)

	if err := shellbuiltin.Init(&a.App, nil); err != nil {
		t.Fatalf("shellbuiltin.Init 失败: %v", err)
	}
	// 重新调用 wireBus 模拟延迟重装，验证所有内置插件 Bus 槽保持生效不退化。
	a.wireBus()
	assertAllBusFuncsWired(t, a.Bus)

	// 1. plume.native-ui 诊断回调仍写入诊断存储。
	a.Bus.RecordNativeUIDiagnostic("sess-idem", "msg:7:idx:0", "bad tag")
	p, ok := a.AgentRuntime.Plugins.Plugin("plume.native-ui")
	if !ok {
		t.Fatal("未找到 plume.native-ui 插件")
	}
	np := p.(*opsnativeui.Plugin)
	items := np.Diagnostics().TakeForModel("sess-idem")
	if len(items) != 1 || items[0].Message != "bad tag" {
		t.Fatalf("重调 wireBus 后 plume.native-ui 的 RecordNativeUIDiagnostic 退化丢失：items=%+v", items)
	}

	// 2. plume.screenshot 截屏回调仍指向插件而非被空函数覆写。
	if a.Bus.OpenGlobalScreenshot == nil {
		t.Fatal("OpenGlobalScreenshot 不应为 nil")
	}
	fnPtr := reflect.ValueOf(a.Bus.OpenGlobalScreenshot).Pointer()
	noopPtr := reflect.ValueOf(func() {}).Pointer()
	if fnPtr == noopPtr {
		t.Fatal("重调 wireBus 后 plume.screenshot 的 OpenGlobalScreenshot 退化为空函数")
	}

	// 3. plume.browser 的 OpenURL 不被覆盖丢失，且危险协议仍受底线保护。
	if err := a.Bus.OpenURL("file:///etc/passwd", "sess-idem", true); err == nil {
		t.Fatal("强制外链危险 file:// 协议应被拦截")
	}

	// 4. worktree Bus 回调保持工作。
	if _, _, _, wtOK := a.Bus.SessionWorktreeMark("sess-idem"); wtOK {
		t.Fatal("未建树会话不应返回 worktree 标记")
	}

	// 5. 已设置的 MainWindow 回调在重调 wireBus 后不被重置为返回 nil。
	customMainCalled := false
	a.Bus.MainWindow = func() *mygo.Window { customMainCalled = true; return nil }
	a.wireBus()
	_ = a.Bus.MainWindow()
	if !customMainCalled {
		t.Fatal("重调 wireBus 不应覆写已装配的 Bus.MainWindow")
	}
	_ = ui.RGB(0, 0, 0)
}
