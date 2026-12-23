// webview_console_test.go 验证隔离插件 WebView 的高刷新率选项与控制台消息脱敏格式化。
package pluginui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"github.com/wJiaaa/plume/pkg/uischema"
)

func TestSanitizeWebViewConsoleText(t *testing.T) {
	got := sanitizeWebViewConsoleText(mygo.ConsoleMessage{
		Level: mygo.ConsoleError,
		Text:  "Uncaught TypeError:\tbad\x07\nline2",
		URL:   "plume-plugin-ui://com.acme.demo/panel-1/ui/app.js",
		Line:  42,
	})
	want := "Uncaught TypeError: bad line2 (plume-plugin-ui://com.acme.demo/panel-1/ui/app.js:42)"
	if got != want {
		t.Fatalf("sanitizeWebViewConsoleText got=%q want=%q", got, want)
	}

	longText := strings.Repeat("a", maxWebViewConsoleLogBytes+128)
	truncated := sanitizeWebViewConsoleText(mygo.ConsoleMessage{Text: longText})
	if !strings.HasSuffix(truncated, "…") || len(truncated) > maxWebViewConsoleLogBytes+len("…") {
		t.Fatalf("超长控制台消息应截断并带省略号：len=%d", len(truncated))
	}
}

func TestCreateIsolatedWebViewEnablesHighRefreshRate(t *testing.T) {
	var gotOpts mygo.WebViewOptions
	mgr := NewManager(ManagerConfig{
		WebViewFactory: func(_ *mygo.Window, opts mygo.WebViewOptions) (WebViewHandle, error) {
			gotOpts = opts
			return newFakeWebView(opts), nil
		},
	})
	defer mgr.Close()

	_, err := mgr.createIsolatedWebView(nil, SurfaceDescriptor{
		PluginID:  "com.acme.demo",
		SurfaceID: "panel-1",
		Slot:      uischema.SlotPanel,
	})
	if err != nil {
		t.Fatalf("createIsolatedWebView failed: %v", err)
	}
	if !gotOpts.Page.HighRefreshRate {
		t.Fatal("隔离插件 WebView 应开启 HighRefreshRate 以匹配 120Hz 高刷屏幕")
	}
	if !gotOpts.Page.Untrusted || gotOpts.Page.DevTools != mygo.DevToolsDisabled {
		t.Fatalf("隔离安全参数不得退化：%+v", gotOpts.Page)
	}
}
