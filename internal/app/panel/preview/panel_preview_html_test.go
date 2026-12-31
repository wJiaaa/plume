// panel_preview_html_test.go 验证本地 HTML 预览模式、顶栏分段切换、WebView 沙箱安全策略、大文件分片与生命周期清理。
package preview

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestPreviewHTMLModeTogglePersistenceAndFallback(t *testing.T) {
	ws := t.TempDir()
	htmlPath := filepath.Join(ws, "report.html")
	htmlBody := "<!DOCTYPE html>\n<html lang=\"zh-CN\">\n<body>\n<h1>调研报告</h1>\n" +
		strings.Repeat("<p>示例段落内容用于验证滚动持久化与源码切换。</p>\n", 50) +
		"</body>\n</html>\n"
	if err := os.WriteFile(htmlPath, []byte(htmlBody), 0o600); err != nil {
		t.Fatal(err)
	}
	htmPath := filepath.Join(ws, "legacy.htm")
	if err := os.WriteFile(htmPath, []byte("<html><body>hello</body></html>"), 0o600); err != nil {
		t.Fatal(err)
	}

	uiQueue := make(chan func(), 32)
	a := &state.App{
		RT:        &state.Runtime{},
		CurrentID: "sess-html",
		Sessions:  []session.Summary{{ID: "sess-html", CWD: ws}},
	}
	a.RT.BindDispatch(func(fn func()) { uiQueue <- fn })
	persistedTabs := 0
	h := bindPreviewTestOpeners(a, &Host{
		Deps: Deps{
			PlumeEditorTheme: func(p theme.Palette, bg s.Color) *editor.Theme { return &editor.Theme{} },
			OnPersistNeeded:  func(int) { persistedTabs++ },
		},
	})

	// 1. .html 与 .htm 默认打开为 ModeHTML 预览态（ShowSource=false）。
	OpenFilePreview(a, h, htmlPath)
	ids := h.sortedTabIDs()
	if len(ids) != 1 {
		t.Fatalf("期望打开 1 个预览标签，got=%d", len(ids))
	}
	tabID := ids[0]
	st := h.tabState(tabID)
	drainPreviewQueueUntil(t, uiQueue, func() bool { return !st.Loading })
	if st.Mode != ModeHTML || st.ShowSource || st.Buf == nil {
		t.Fatalf(".html 应默认加载为 ModeHTML 预览态且备好源码缓冲区：mode=%v showSource=%v buf=%v", st.Mode, st.ShowSource, st.Buf != nil)
	}
	if _, modeName, ok := InspectContext(h, tabID); !ok || modeName != "html" {
		t.Fatalf("InspectContext 应返回 mode=html，got=(%q, %v)", modeName, ok)
	}

	OpenFilePreview(a, h, htmPath)
	htmID := h.sortedTabIDs()[1]
	htmSt := h.tabState(htmID)
	drainPreviewQueueUntil(t, uiQueue, func() bool { return !htmSt.Loading })
	if htmSt.Mode != ModeHTML || htmSt.ShowSource {
		t.Fatalf(".htm 应同样加载为 ModeHTML 预览态：mode=%v showSource=%v", htmSt.Mode, htmSt.ShowSource)
	}

	// 2. 无头环境无原生 WebView 工厂时，渲染顶栏「预览 | 源码」分段切换与降级占位卡。
	ref := statewf.PanelTabRef{ID: tabID, Kind: string(statewf.PanelPreview), Owner: st.Owner}
	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	tt := ui.NewTester(func() {
		palSig := ui.NewSignal(pal)
		theme.Bind(palSig)
		ui.Current().Root().Style(s.Background(theme.ColorOf(palSig, func(cur theme.Palette) s.Color { return cur.Shell })))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildPreviewPane(a, h, ref)
		})
	}, 640, 420)
	defer tt.Close()
	defer tt.SetLocale("")
	tt.SetLocale("zh-Hans")
	tt.Frame()

	zh := locales.In("zh-Hans")
	if !st.HTMLWebViewFailed {
		t.Fatal("无头缺少 WebView 工厂时应置位 HTMLWebViewFailed 并展示降级提示")
	}
	for _, want := range []string{zh.PreviewHtmlRendered(), zh.PreviewHtmlSource(), zh.PreviewHtmlViewSource()} {
		if !tt.HasText(want) {
			t.Fatalf("HTML 预览界面缺少 %q，texts=%q", want, tt.Texts())
		}
	}
	if _, ok := tt.Find(zh.PreviewWrapLabel()); ok {
		t.Fatal("HTML 预览模式下不应展示源码自动换行按钮")
	}

	// 切换为英文应零重建刷新为 Preview / Raw。
	tt.SetLocale("en")
	tt.Frame()
	en := locales.In("en")
	if !tt.HasText(en.PreviewHtmlRendered()) || !tt.HasText(en.PreviewHtmlSource()) {
		t.Fatalf("切英文后应展示 Preview/Raw，texts=%q", tt.Texts())
	}

	// 3. 点击分段开关切至源码态：显示自动换行按钮并渲染只读编辑器。
	tt.SetLocale("zh-Hans")
	tt.Frame()
	beforePersist := persistedTabs
	if err := tt.Click(zh.PreviewHtmlSource()); err != nil {
		t.Fatalf("点击切换 HTML 源码失败：%v", err)
	}
	tt.Frame()
	if !st.ShowSource || persistedTabs <= beforePersist {
		t.Fatalf("点击源码后应置位 ShowSource 并触发持久化：showSource=%v persist=%d", st.ShowSource, persistedTabs)
	}
	if _, ok := tt.Find(zh.PreviewWrapLabel()); !ok {
		t.Fatal("切到 HTML 源码模式后应展示自动换行按钮")
	}

	// 4. Snapshot 与 Restore 往返保留 showSource 与源码滚动偏移。
	activeEd := st.activeEditor()
	if activeEd == nil {
		t.Fatal("切到 HTML 源码模式后应挂载活跃窗格编辑器")
	}
	activeEd.SetScrollY(196)
	tt.Frame()
	leaf := NewLeaf(a, h)
	snap, ok := leaf.Snapshot(tabID)
	if !ok {
		t.Fatal("HTML 预览标签 Snapshot 应返回 true")
	}
	var blob previewRestoreBlobV1
	if err := json.Unmarshal(snap.RestoreBlob, &blob); err != nil {
		t.Fatalf("解析 Snapshot RestoreBlob 失败：%v", err)
	}
	if blob.FilePath != htmlPath || !blob.ShowSource || blob.ScrollY < 190 {
		t.Fatalf("Snapshot 应保留 filePath/showSource/scrollY，got=%+v", blob)
	}

	restoreRef := statewf.PanelTabRef{ID: 88, Kind: string(statewf.PanelPreview), Owner: st.Owner}
	if err := leaf.Restore(restoreRef, statewf.PanelRestoreVersionV1, snap.RestoreBlob); err != nil {
		t.Fatalf("Restore HTML 标签失败：%v", err)
	}
	restored := h.tabState(88)
	drainPreviewQueueUntil(t, uiQueue, func() bool { return !restored.Loading })
	if restored.Mode != ModeHTML || !restored.ShowSource {
		t.Fatalf("恢复后应保持 ModeHTML 与 ShowSource=true，got mode=%v showSource=%v", restored.Mode, restored.ShowSource)
	}

	// 5. 切回预览态后，点击降级卡的「查看源码」按钮可一键切回源码。
	if err := tt.Click(zh.PreviewHtmlRendered()); err != nil {
		t.Fatalf("点击切回 HTML 预览失败：%v", err)
	}
	tt.Frame()
	if st.ShowSource {
		t.Fatal("点击「预览」后 ShowSource 应复位为 false")
	}
	if err := tt.Click(zh.PreviewHtmlViewSource()); err != nil {
		t.Fatalf("点击降级卡「查看源码」按钮失败：%v", err)
	}
	tt.Frame()
	if !st.ShowSource {
		t.Fatal("点击降级卡「查看源码」后应切换至源码模式")
	}
	assertPreviewSignalHygiene(t, tt)
}

func TestPreviewHTMLHeaderSkipsDuplicateToggleWhenPluginDocViewerMatches(t *testing.T) {
	ws := t.TempDir()
	htmlPath := filepath.Join(ws, "custom.html")
	if err := os.WriteFile(htmlPath, []byte("<h1>hi</h1>"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := &state.App{}
	h := &Host{
		Deps: Deps{
			MatchDocumentViewer: func(req stateplugins.DocumentViewerReq) bool {
				return strings.HasSuffix(req.FilePath, ".html")
			},
			BuildDocumentViewer: func(req stateplugins.DocumentViewerReq) bool {
				ui.Text("plugin-html-viewer")
				return true
			},
		},
	}
	st := &TabState{Path: htmlPath, RelPath: "custom.html", Mode: ModeHTML, SizeBytes: 11}
	h.setTabState(5, st)
	ref := statewf.PanelTabRef{ID: 5, Kind: string(statewf.PanelPreview)}

	tt := ui.NewTester(func() {
		palSig := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))
		theme.Bind(palSig)
		BuildPreviewPane(a, h, ref)
	}, 640, 320)
	defer tt.Close()
	defer tt.SetLocale("")
	tt.SetLocale("zh-Hans")
	tt.Frame()

	if !tt.HasText("plugin-html-viewer") {
		t.Fatalf("插件接管 document_viewer 时应渲染插件视图，texts=%q", tt.Texts())
	}
	zh := locales.In("zh-Hans")
	if _, ok := tt.Find(zh.PreviewHtmlModeGroupLabel()); ok {
		t.Fatal("插件接管 document_viewer 时不应重复渲染内置 HTML 分段切换器")
	}
	assertPreviewSignalHygiene(t, tt)
}

func TestPreviewHTMLWebViewSecurityAndNavigatePolicy(t *testing.T) {
	dir := t.TempDir()
	htmlPath := filepath.Join(dir, "调研报告：接口 文档.html")
	if err := os.WriteFile(htmlPath, []byte("<!doctype html><h1>Report</h1>"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. 验证 ensureHTMLWebView 必须强制配置零落盘临时会话、Untrusted、禁用 DevTools 与高刷。
	var gotOpts mygo.WebViewOptions
	factoryCalled := false
	a := &state.App{CurrentID: "sess-html"}
	st := &TabState{
		Path: htmlPath,
		NewWebView: func(opts mygo.WebViewOptions) (*mygo.WebView, error) {
			factoryCalled = true
			gotOpts = opts
			return nil, errors.New("headless stub")
		},
	}
	newView(a, nil).ensureHTMLWebView(st)
	if !factoryCalled || !gotOpts.Page.Untrusted || gotOpts.Page.Session == nil || !gotOpts.Page.Session.IsEphemeral() {
		t.Fatalf("ensureHTMLWebView 必须启用 Untrusted 与零落盘临时会话：called=%v opts=%+v", factoryCalled, gotOpts)
	}
	if gotOpts.Page.DevTools != mygo.DevToolsDisabled || !gotOpts.Page.HighRefreshRate {
		t.Fatalf("ensureHTMLWebView 应禁用 DevTools 并开启高刷：opts=%+v", gotOpts.Page)
	}
	if !st.HTMLWebViewFailed {
		t.Fatal("工厂返回错误后应标记 HTMLWebViewFailed")
	}

	// 2. 验证 handleHTMLWebViewNavigate 导航白名单（支持中文/空格文件名与页内 #anchor，阻断跨文件与自动外跳）。
	var opened []string
	openFn := func(raw string) error {
		opened = append(opened, raw)
		return nil
	}

	evBlank := &mygo.NavigateEvent{URL: "about:blank", UserInitiated: false}
	handleHTMLWebViewNavigate(evBlank, htmlPath, openFn)
	if evBlank.DefaultPrevented() || len(opened) != 0 {
		t.Fatalf("about:blank 应放行：prevented=%v opened=%v", evBlank.DefaultPrevented(), opened)
	}

	selfAnchor := (&url.URL{Scheme: "file", Path: filepath.ToSlash(htmlPath), Fragment: "sec-1"}).String()
	evSelf := &mygo.NavigateEvent{URL: selfAnchor, UserInitiated: true}
	handleHTMLWebViewNavigate(evSelf, htmlPath, openFn)
	if evSelf.DefaultPrevented() || len(opened) != 0 {
		t.Fatalf("含中文与空格的本地 HTML 自身及 #anchor 跳转应放行：url=%q prevented=%v", selfAnchor, evSelf.DefaultPrevented())
	}

	localhostSelf := (&url.URL{Scheme: "file", Host: "localhost", Path: filepath.ToSlash(htmlPath), Fragment: "top"}).String()
	evLocalhost := &mygo.NavigateEvent{URL: localhostSelf, UserInitiated: false}
	handleHTMLWebViewNavigate(evLocalhost, htmlPath, openFn)
	if evLocalhost.DefaultPrevented() || len(opened) != 0 {
		t.Fatalf("file://localhost 同文件路径应放行：prevented=%v", evLocalhost.DefaultPrevented())
	}

	remoteSMB := (&url.URL{Scheme: "file", Host: "attacker-smb.example", Path: filepath.ToSlash(htmlPath)}).String()
	evSMB := &mygo.NavigateEvent{URL: remoteSMB, UserInitiated: true}
	handleHTMLWebViewNavigate(evSMB, htmlPath, openFn)
	if !evSMB.DefaultPrevented() || len(opened) != 0 {
		t.Fatalf("带远端 Host 的 file:// 必须拦截且绝不外开：prevented=%v opened=%v", evSMB.DefaultPrevented(), opened)
	}

	evOtherFile := &mygo.NavigateEvent{URL: "file:///etc/passwd", UserInitiated: true}
	handleHTMLWebViewNavigate(evOtherFile, htmlPath, openFn)
	if !evOtherFile.DefaultPrevented() || len(opened) != 0 {
		t.Fatalf("其他本地 file:// 路径必须拦截：prevented=%v opened=%v", evOtherFile.DefaultPrevented(), opened)
	}

	evAutoExt := &mygo.NavigateEvent{URL: "https://attacker.example/redirect", UserInitiated: false}
	handleHTMLWebViewNavigate(evAutoExt, htmlPath, openFn)
	if !evAutoExt.DefaultPrevented() || len(opened) != 0 {
		t.Fatalf("非用户点击的外链跳转必须拦截且不打开：prevented=%v opened=%v", evAutoExt.DefaultPrevented(), opened)
	}

	evJS := &mygo.NavigateEvent{URL: "javascript:alert(1)", UserInitiated: true}
	handleHTMLWebViewNavigate(evJS, htmlPath, openFn)
	if !evJS.DefaultPrevented() || len(opened) != 0 {
		t.Fatalf("javascript: 协议必须拦截且不外开：prevented=%v opened=%v", evJS.DefaultPrevented(), opened)
	}

	evUserExt := &mygo.NavigateEvent{URL: "https://plume.dev/docs", UserInitiated: true}
	handleHTMLWebViewNavigate(evUserExt, htmlPath, openFn)
	if !evUserExt.DefaultPrevented() || len(opened) != 1 || opened[0] != "https://plume.dev/docs" {
		t.Fatalf("用户主动点击 https 应阻止内跳并交由 OpenURL：prevented=%v opened=%v", evUserExt.DefaultPrevented(), opened)
	}

	// 3. 验证 target="_blank" / window.open：永不返回新窗配置，仅放行用户主动点击的 http/https 外链。
	if w := handleHTMLWebViewWindowOpen(mygo.WindowOpenRequest{URL: "https://popup.example", UserInitiated: false}, openFn); w != nil || len(opened) != 1 {
		t.Fatalf("脚本自动弹窗必须忽略：w=%v opened=%v", w, opened)
	}
	if w := handleHTMLWebViewWindowOpen(mygo.WindowOpenRequest{URL: "file:///etc/passwd", UserInitiated: true}, openFn); w != nil || len(opened) != 1 {
		t.Fatalf("target=_blank 指向 file:// 必须拦截：w=%v opened=%v", w, opened)
	}
	if w := handleHTMLWebViewWindowOpen(mygo.WindowOpenRequest{URL: "https://plume.dev/guide", UserInitiated: true}, openFn); w != nil || len(opened) != 2 || opened[1] != "https://plume.dev/guide" {
		t.Fatalf("用户点击 target=_blank https 外链应路由给 OpenURL 且不新建 WebView 窗：w=%v opened=%v", w, opened)
	}
}

func TestPreviewHTMLLargeFileJumpToLineAndExternalOpen(t *testing.T) {
	ws := t.TempDir()
	// 1. 超过 4 MiB 的 HTML 文件仍应保持 ModeHTML（WebView 直读文件不受文本窗口上限限制），源码走流式首尾分片。
	largeHTML := filepath.Join(ws, "large-report.html")
	pad := strings.Repeat("<p>0123456789abcdef</p>\n", (MaxPreviewFileBytes/24)+2000)
	if err := os.WriteFile(largeHTML, []byte("<!doctype html>\n<html><body>\n"+pad+"</body></html>\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	smallHTML := filepath.Join(ws, "page.html")
	smallBody := "<!doctype html>\n<html>\n<body><h1>Line3</h1></body>\n</html>\n"
	if err := os.WriteFile(smallHTML, []byte(smallBody), 0o600); err != nil {
		t.Fatal(err)
	}

	uiQueue := make(chan func(), 32)
	a := &state.App{
		RT:        &state.Runtime{},
		CurrentID: "sess-html-large",
		Sessions:  []session.Summary{{ID: "sess-html-large", CWD: ws}},
	}
	a.RT.BindDispatch(func(fn func()) { uiQueue <- fn })
	h := bindPreviewTestOpeners(a, &Host{})

	OpenFilePreview(a, h, largeHTML)
	largeID := h.sortedTabIDs()[0]
	largeSt := h.tabState(largeID)
	drainPreviewQueueUntil(t, uiQueue, func() bool { return !largeSt.Loading })
	if largeSt.Mode != ModeHTML || largeSt.ShowSource || !largeSt.TextTruncated || largeSt.TextSlice != SliceHead {
		t.Fatalf("超大 HTML 应保持 ModeHTML 预览且源码走首窗切片：mode=%v showSource=%v trunc=%v slice=%v",
			largeSt.Mode, largeSt.ShowSource, largeSt.TextTruncated, largeSt.TextSlice)
	}

	// 2. OpenFilePreviewAtLine 首次打开及复开已处于预览态的 HTML 均应自动切至源码并定位目标行。
	OpenFilePreview(a, h, smallHTML)
	smallID := h.sortedTabIDs()[1]
	smallSt := h.tabState(smallID)
	drainPreviewQueueUntil(t, uiQueue, func() bool { return !smallSt.Loading })
	if smallSt.Mode != ModeHTML || smallSt.ShowSource {
		t.Fatalf("普通打开 small.html 应停留在预览态：mode=%v showSource=%v", smallSt.Mode, smallSt.ShowSource)
	}

	OpenFilePreviewAtLine(a, h, smallHTML, 3)
	if !smallSt.ShowSource || smallSt.RevealLine != 3 || smallSt.TargetLine != 3 {
		t.Fatalf("对已打开的 HTML 跳行应自动切到源码并记录 RevealLine/TargetLine=3：showSource=%v reveal=%d target=%d",
			smallSt.ShowSource, smallSt.RevealLine, smallSt.TargetLine)
	}
	smallRef := statewf.PanelTabRef{ID: smallID, Kind: string(statewf.PanelPreview), Owner: smallSt.Owner}
	smallTT := ui.NewTester(func() {
		BuildPreviewPane(a, h, smallRef)
	}, 640, 320)
	defer smallTT.Close()
	smallTT.Frame()
	if ed := smallSt.activeEditor(); ed == nil || ed.SelectedText() != "<body><h1>Line3</h1></body>" {
		t.Fatalf("跳行挂载后应选中第 3 行内容，ed=%v", ed)
	}

	// 3. HTML 预览态默认应用打开（浏览器），源码态优先代码编辑器。
	if previewShouldUseCodeEditor(ModeHTML) {
		t.Fatal("ModeHTML 默认外部打开不应走代码编辑器")
	}
	if previewShouldUseCodeEditorFor(ModeHTML, false) {
		t.Fatal("ModeHTML 预览态外部打开应使用默认应用")
	}
	if !previewShouldUseCodeEditorFor(ModeHTML, true) {
		t.Fatal("ModeHTML 源码态外部打开应优先首选代码编辑器")
	}
}

func TestPreviewHTMLHotReloadPopoutResetAndRepath(t *testing.T) {
	ws := t.TempDir()
	htmlPath := filepath.Join(ws, "live.html")
	if err := os.WriteFile(htmlPath, []byte("<h1>v1</h1>"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-5 * time.Second)
	if err := os.Chtimes(htmlPath, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}

	uiQueue := make(chan func(), 32)
	a := &state.App{
		RT:        &state.Runtime{},
		CurrentID: "sess-reload",
		Sessions:  []session.Summary{{ID: "sess-reload", CWD: ws}},
	}
	a.RT.BindDispatch(func(fn func()) { uiQueue <- fn })
	h := bindPreviewTestOpeners(a, &Host{})

	OpenFilePreview(a, h, htmlPath)
	tabID := h.sortedTabIDs()[0]
	st := h.tabState(tabID)
	drainPreviewQueueUntil(t, uiQueue, func() bool { return !st.Loading })
	st.HTMLWebViewFailed = true
	prevGen := st.ContentGen

	// 1. 磁盘文件更新后触发 refreshPreviewIfChangedAt 应热刷新内容、递增 ContentGen 并清零 HTMLWebViewFailed。
	if err := os.WriteFile(htmlPath, []byte("<h1>v2 updated</h1>"), 0o600); err != nil {
		t.Fatal(err)
	}
	RefreshTabIfChanged(a, h, tabID)
	drainPreviewQueueUntil(t, uiQueue, func() bool { return st.ContentGen > prevGen && !st.Loading })
	if st.Mode != ModeHTML || st.HTMLWebViewFailed || !strings.Contains(st.Text, "v2 updated") {
		t.Fatalf("外部更新 HTML 后应热刷新并复位失败标志：mode=%v failed=%v text=%q", st.Mode, st.HTMLWebViewFailed, st.Text)
	}

	// 2. ResetPopoutState 应重置 HTMLWebViewFailed 并写入新窗口 WebView 工厂。
	st.HTMLWebViewFailed = true
	popCalled := false
	ResetPopoutState(h, tabID, func(mygo.WebViewOptions) (*mygo.WebView, error) {
		popCalled = true
		return nil, errors.New("popout stub")
	})
	if st.HTMLWebViewFailed || st.NewWebView == nil {
		t.Fatalf("ResetPopoutState 应复位 HTMLWebViewFailed 并绑定新工厂：%+v", st)
	}
	_, _ = st.NewWebView(mygo.WebViewOptions{})
	if !popCalled {
		t.Fatal("ResetPopoutState 绑定的弹出窗 WebView 工厂未生效")
	}

	// 3. 文件重命名后 RepathTabs 应同步路径与相对展示路径。
	renamed := filepath.Join(ws, "renamed.html")
	if err := os.Rename(htmlPath, renamed); err != nil {
		t.Fatal(err)
	}
	RepathTabs(a, h, htmlPath, renamed)
	if st.Path != renamed || st.RelPath != "renamed.html" {
		t.Fatalf("RepathTabs 未同步 HTML 重命名路径：path=%q rel=%q", st.Path, st.RelPath)
	}
}

func TestPreviewWebViewSlotModalBackdropPlacementGate(t *testing.T) {
	a := &state.App{}
	anyOverlaySig := ui.NewSignal(false)
	modalBackdropSig := ui.NewSignal(false)
	h := &Host{
		Deps: Deps{
			OverlayState: stubOverlayState{
				watchAny:   anyOverlaySig.Get,
				watchModal: modalBackdropSig.Get,
			},
		},
	}
	v := newView(a, h)

	mainSt := &TabState{Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "s1"}}
	popSt := &TabState{Owner: statewf.PanelOwnerKey{WindowID: "panel-pop-9", SessionID: "s1"}}
	mainWV := &ui.TestWebView{}
	popWV := &ui.TestWebView{}

	tt := ui.NewTester(func() {
		palSig := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))
		theme.Bind(palSig)
		ui.Row().Style(s.Width(400), s.Height(200)).Children(func() {
			ui.Column().Style(s.Width(200), s.Height(200), s.Overflow(s.Clip)).Children(func() {
				v.buildPreviewWebViewSlot(mainSt, mainWV, "prev-main-wv")
			})
			ui.Column().Style(s.Width(200), s.Height(200), s.Overflow(s.Clip)).Children(func() {
				v.buildPreviewWebViewSlot(popSt, popWV, "prev-pop-wv")
			})
		})
	}, 400, 200)
	defer tt.Close()
	tt.Frame()

	ptMain := ui.Point{X: 100, Y: 100}
	ptPop := ui.Point{X: 300, Y: 100}

	// 1. 初始无模态：主窗与弹出窗预览 WebView 均正常进入 placement。
	if tt.WebViewAt(ptMain) != mainWV || tt.WebViewAt(ptPop) != popWV {
		t.Fatalf("初始无模态时主窗与弹出窗预览 WebView 均应进入 placement：main=%v pop=%v", tt.WebViewAt(ptMain), tt.WebViewAt(ptPop))
	}

	// 2. 非模态浮层（侧栏右键菜单/自动补全：HasAnyOverlayOpen=true、HasModalBackdropOpen=false）绝不得令预览 WebView 退出 placement。
	anyOverlaySig.Set(true)
	tt.Frame()
	if tt.WebViewAt(ptMain) != mainWV || tt.WebViewAt(ptPop) != popWV {
		t.Fatalf("非模态浮层打开时预览 WebView 必须保持原实例在 placement：main=%v pop=%v", tt.WebViewAt(ptMain), tt.WebViewAt(ptPop))
	}

	// 3. 主窗键盘阻塞模态（HasModalBackdropOpen=true）：仅主窗退出 placement 回收焦点，弹出窗不受影响。
	modalBackdropSig.Set(true)
	tt.Frame()
	if tt.WebViewAt(ptMain) != nil || tt.WebViewAt(ptPop) != popWV {
		t.Fatalf("主窗模态暗幕打开时仅主窗预览 WebView 应退出 placement：main=%v pop=%v", tt.WebViewAt(ptMain), tt.WebViewAt(ptPop))
	}

	// 4. 模态暗幕关闭后（即使非模态浮层仍为 true），主窗预览 WebView 应原地恢复同一实例。
	modalBackdropSig.Set(false)
	tt.Frame()
	if tt.WebViewAt(ptMain) != mainWV || tt.WebViewAt(ptPop) != popWV {
		t.Fatalf("模态暗幕关闭后主窗预览 WebView 应原地恢复同一实例：main=%v pop=%v", tt.WebViewAt(ptMain), tt.WebViewAt(ptPop))
	}

	anyOverlaySig.Set(false)
	tt.Frame()
	if tt.WebViewAt(ptMain) != mainWV {
		t.Fatalf("清空全部浮层后主窗预览 WebView 应保持挂载，got=%v", tt.WebViewAt(ptMain))
	}
	assertPreviewSignalHygiene(t, tt)
}
