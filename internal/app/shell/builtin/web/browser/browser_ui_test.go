// browser_ui_test.go 覆盖 P9-01 内置浏览器 L3 适配层的核心与无头 UI 回归验证：
// plume-local 协议现读盘与隔离、OpenURL Shift 强走系统浏览器、空页与有页无头渲染、
// 检查元素回填草稿+截图附件、设置页与子浮层、弹出/收回重载及删会话清页。
package browser

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/web/browser"
	"plume/internal/ui/tokens/theme"
)

func newTestAppAndPlugin(t *testing.T) (*state.App, *Plugin, *[]string) {
	t.Helper()
	dir := t.TempDir()
	var externalOpened []string
	a := &state.App{
		DataDir:   dir,
		RT:        state.NewRuntime(state.RuntimeOptions{DataDir: dir}),
		CurrentID: "sess-ui-1",
		Prefs:     state.DefaultPreferences(),
		Views:     map[string]*state.SessionView{"sess-ui-1": {Id: "sess-ui-1"}},
		OpenExternalURL: func(u string) error {
			externalOpened = append(externalOpened, u)
			return nil
		},
	}
	t.Cleanup(func() { a.RT.Close(0, nil, nil) })
	a.Prefs.ReduceMotion = "on"
	a.EnsurePanes()

	p := New(a, nil)
	if err := p.Activate(nil); err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	t.Cleanup(func() { _ = p.Deactivate(context.Background()) })
	return a, p, &externalOpened
}

func TestLocalHTMLProtocolLiveDiskReloadAndIsolation(t *testing.T) {
	dir := t.TempDir()
	htmlPath := filepath.Join(dir, "live.html")
	if err := os.WriteFile(htmlPath, []byte("<h1>v1</h1>"), 0o600); err != nil {
		t.Fatal(err)
	}
	boundPage := new(mygo.Page)
	otherPage := new(mygo.Page)
	tok, u := RegisterLocalHTMLForPage(htmlPath, "sess-local", "tab-1", boundPage, domain.PolicyOptions{CWD: dir})
	t.Cleanup(func() { RevokeLocalHTMLToken(tok) })
	if !strings.HasPrefix(u, domain.LocalScheme+"://") {
		t.Fatalf("unexpected local url: %q", u)
	}
	origCallerFn := callerPageFn
	t.Cleanup(func() { callerPageFn = origCallerFn })

	var currentCaller *mygo.Page
	callerPageFn = func(context.Context) *mygo.Page { return currentCaller }
	h := LocalHTMLHandler()

	// 0. 未绑定/无 CallerPage 或其他页面访问必须返回 403 Forbidden（L2-04）。
	currentCaller = nil
	recAnon := httptest.NewRecorder()
	h.ServeHTTP(recAnon, httptest.NewRequest(http.MethodGet, u, nil))
	if recAnon.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for nil caller page, got %d", recAnon.Code)
	}
	currentCaller = otherPage
	recOther := httptest.NewRecorder()
	h.ServeHTTP(recOther, httptest.NewRequest(http.MethodGet, u, nil))
	if recOther.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-page caller, got %d", recOther.Code)
	}

	// 1. 绑定页面首次读取 v1。
	currentCaller = boundPage
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, u, nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "v1") {
		t.Fatalf("expected v1 body, code=%d body=%q", rec.Code, rec.Body.String())
	}

	// 2. 磁盘更新为 v2，刷新请求直接现读盘。
	if err := os.WriteFile(htmlPath, []byte("<h1>v2-reloaded</h1>"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, u, nil))
	if rec2.Code != http.StatusOK || !strings.Contains(rec2.Body.String(), "v2-reloaded") {
		t.Fatalf("expected live disk reload v2, code=%d body=%q", rec2.Code, rec2.Body.String())
	}

	// 3. 禁止访问目录中其他文件或未知 token。
	rec3 := httptest.NewRecorder()
	h.ServeHTTP(rec3, httptest.NewRequest(http.MethodGet, strings.Replace(u, "index.html", "secret.txt", 1), nil))
	if rec3.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for sibling file, got %d", rec3.Code)
	}

	// 4. 软链 TOCTOU：将已注册路径替换为指向其他文件的符号链接，读盘前必须拒绝（L2-04）。
	secretFile := filepath.Join(t.TempDir(), "secret.html")
	if err := os.WriteFile(secretFile, []byte("<h1>stolen</h1>"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(htmlPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secretFile, htmlPath); err == nil {
		recSym := httptest.NewRecorder()
		h.ServeHTTP(recSym, httptest.NewRequest(http.MethodGet, u, nil))
		if recSym.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for symlink TOCTOU replacement, got %d", recSym.Code)
		}
	}

	// 5. 按标签吊销后立即返回 404。
	RevokeLocalHTMLByTab("sess-local", "tab-1")
	recRevoked := httptest.NewRecorder()
	h.ServeHTTP(recRevoked, httptest.NewRequest(http.MethodGet, u, nil))
	if recRevoked.Code != http.StatusNotFound {
		t.Fatalf("expected 404 after tab token revocation, got %d", recRevoked.Code)
	}
}

func TestOpenURLRoutingShiftExternalAndDeleteSessionCleanup(t *testing.T) {
	a, p, external := newTestAppAndPlugin(t)

	// 1. DefaultOpenLinks=true 且 forceExternal=false -> 走内置浏览器并展开面板。
	if err := p.OpenURL("https://docs.example.com/guide", "sess-ui-1", false); err != nil {
		t.Fatalf("OpenURL in-app failed: %v", err)
	}
	if len(*external) != 0 {
		t.Fatalf("expected in-app open, not external: %v", *external)
	}
	if !a.Panels.PanelOpen || len(p.Manager().ListTabs("sess-ui-1")) != 1 {
		t.Fatalf("expected panel open with 1 tab, panelOpen=%v tabs=%d", a.Panels.PanelOpen, len(p.Manager().ListTabs("sess-ui-1")))
	}

	// 2. forceExternal=true（Shift 点击）始终走系统浏览器。
	if err := p.OpenURL("https://docs.example.com/shift", "sess-ui-1", true); err != nil {
		t.Fatalf("OpenURL shift failed: %v", err)
	}
	if len(*external) != 1 || (*external)[0] != "https://docs.example.com/shift" {
		t.Fatalf("Shift click must always route to system browser, got %v", *external)
	}

	// 3. 删会话事件关闭该会话全部标签页。
	p.OnSessionEvent(stateplugins.SessionEvent{Kind: stateplugins.EventSessionDeleted, SessionID: "sess-ui-1"})
	if got := len(p.Manager().ListTabs("sess-ui-1")); got != 0 {
		t.Fatalf("expected all session tabs closed on delete, got %d", got)
	}
}

type fakeScreenshotHandle struct {
	domain.PageHandle
}

func (f fakeScreenshotHandle) Screenshot(_ context.Context) (domain.ScreenshotResult, error) {
	return domain.ScreenshotResult{
		PNG:    []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 1},
		Width:  320,
		Height: 200,
		URL:    "https://example.com",
	}, nil
}

func assertCleanBrowserSignals(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("存在未追踪信号读取 Untracked=%v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("存在反应体内写信号 OwnedWrites=%v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("存在静态无依赖 Effect StaticEffects=%v", se)
	}
}

func TestBrowserHeadlessPanelInspectDraftAndSettingsRender(t *testing.T) {
	a, p, _ := newTestAppAndPlugin(t)
	_, _ = p.SettingsStore().AddBookmark("Example", "https://example.com")

	mZH := locales.In("zh-Hans")
	palLight := theme.Compute(false, theme.AccentBlue, 0.6)
	palLight.Reduced = true
	palDark := theme.Compute(true, theme.AccentBlue, 0.6)
	palDark.Reduced = true

	// 1. 空页无头渲染（含书签快捷入口），零 panic。
	tester := ui.NewTester(func() {
		theme.With(palLight, func() {
			p.BuildPanelBody(mZH, stateplugins.PanelBodyReq{
				TabID: 1, Kind: domain.PanelKind, SessionID: "sess-ui-1", PanelW: 640, PanelH: 720, Shown: true,
			})
		})
	}, 640, 720)
	tester.SetLocale("zh-Hans")
	tester.Frame()
	if !strings.Contains(strings.Join(tester.Texts(), " "), "Example") {
		t.Fatalf("expected bookmark chip rendered on empty tab, texts=%v", tester.Texts())
	}
	assertCleanBrowserSignals(t, tester)

	// 2. 打开网页并测试元素检查卡片与「交给 Agent」回填草稿 + PNG 截图附件。
	if err := p.OpenURLInPanel("sess-ui-1", "https://example.com/app", true); err != nil {
		t.Fatal(err)
	}
	capItem := &InspectCapture{
		URL:       "https://example.com/app",
		Selector:  "main > button.submit",
		Tag:       "button",
		OuterHTML: `<button class="submit">Save</button>`,
		Styles:    map[string]string{"color": "rgb(0, 0, 0)", "fontSize": "14px"},
	}
	p.SetInspectCapture("sess-ui-1", capItem)

	tester2 := ui.NewTester(func() {
		theme.With(palDark, func() {
			p.BuildPanelBody(mZH, stateplugins.PanelBodyReq{
				TabID: 1, Kind: domain.PanelKind, SessionID: "sess-ui-1", PanelW: 640, PanelH: 720, Shown: true, Popout: true,
			})
		})
	}, 640, 720)
	tester2.SetLocale("zh-Hans")
	tester2.Frame()
	if !strings.Contains(strings.Join(tester2.Texts(), " "), "main > button.submit") {
		t.Fatalf("expected inspect capture selector rendered, texts=%v", tester2.Texts())
	}
	assertCleanBrowserSignals(t, tester2)

	p.SendInspectToDraft("sess-ui-1", capItem, fakeScreenshotHandle{}, "ok")
	draft := a.SavedSessionDraft("sess-ui-1")
	if !strings.Contains(draft.Text, "main > button.submit") || !strings.Contains(draft.Text, "https://example.com/app") {
		t.Fatalf("expected element context written to draft, got %q", draft.Text)
	}
	if len(draft.Attachments) != 1 || !draft.Attachments[0].IsImage {
		t.Fatalf("expected screenshot attachment in draft, got %+v", draft.Attachments)
	}
	if len(a.Composer.Attachments) != 1 || a.Composer.Attachments[0].Id != draft.Attachments[0].Id {
		t.Fatal("截图应只插入一次，主输入框与已保存草稿必须一致")
	}

	// 3. 设置页 + Overlay 无头渲染零 panic。
	settingsTester := ui.NewTester(func() {
		theme.With(palLight, func() {
			p.BuildSettingsBody(mZH)
			p.BuildSettingsOverlays(mZH)
		})
	}, 720, 800)
	settingsTester.SetLocale("zh-Hans")
	settingsTester.Frame()
	if !strings.Contains(strings.Join(settingsTester.Texts(), " "), mZH.BrowserSettingsDefaultOpenTitle()) {
		t.Fatalf("expected browser settings rendered, texts=%v", settingsTester.Texts())
	}
	assertCleanBrowserSignals(t, settingsTester)
}
