// bridge_test.go 验证原生 Web 宿主桥服务构造的默认主窗 WebView 工厂装配与空主窗安全降级。
package webbridge

import (
	"errors"
	"testing"

	"github.com/egoist/mygo"

	webpage "plume/internal/app/desktop/bridge/web/page"
	"plume/internal/app/state"
	"plume/internal/app/state/prefs"
)

func newTestBridgeApp(t *testing.T) *state.App {
	t.Helper()
	dir := t.TempDir()
	return &state.App{
		DataDir: dir,
		RT:      state.NewRuntime(state.RuntimeOptions{DataDir: dir}),
		Prefs:   prefs.NewStore(prefs.DefaultPreferences()),
	}
}

func TestEnsureServiceWiresDefaultMainWindowWebViewFactory(t *testing.T) {
	var mainWin *mygo.Window

	b := New(Deps{
		App:        newTestBridgeApp(t),
		MainWindow: func() *mygo.Window { return mainWin },
	})
	b.WireRuntime()
	defer b.Close()

	svc := b.EnsureService()
	if svc == nil {
		t.Fatal("EnsureService returned nil")
	}

	// 冷启动未经历 SyncSurfaceMount 时，通用槽位表面必须能回落到主窗默认工厂而非 nil。
	factory, _ := svc.ResolveSurfaceFactory(b.PanelCtrl().BrowserLease(), webpage.BrowserPanelKind)
	if factory == nil {
		t.Fatal("EnsureService 必须为 deskweb.Service 注入 DefaultNewWebView 主窗默认工厂")
	}
	if wv, err := factory(mygo.WebViewOptions{}); wv != nil || !errors.Is(err, webpage.ErrDriverUnavailable) {
		t.Fatalf("主窗尚未就绪时默认工厂应安全返回 ErrDriverUnavailable，got wv=%v err=%v", wv, err)
	}

	// 未注入 MainWindow 提供方时，不伪造可用工厂。
	bNoWin := New(Deps{App: newTestBridgeApp(t)})
	bNoWin.WireRuntime()
	defer bNoWin.Close()
	svcNoWin := bNoWin.EnsureService()
	if svcNoWin == nil {
		t.Fatal("EnsureService without MainWindow returned nil")
	}
	if f, _ := svcNoWin.ResolveSurfaceFactory(bNoWin.PanelCtrl().BrowserLease(), webpage.BrowserPanelKind); f != nil {
		t.Fatal("未注入 MainWindow 时 DefaultNewWebView 应保持 nil")
	}
}
