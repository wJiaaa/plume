// browser_sleep_projection_test.go 验证休眠标签在顶栏内联投影中的休眠状态、缓存 Favicon 与多语 Tooltip 展示。
package web

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	deskweb "plume/internal/app/desktop/bridge/web"
	"plume/internal/infra/locales"
	webbrowser "plume/internal/plugin/builtin/web/browser"
)

type faviconSleepDriver struct {
	*fakeWebDriver
	fav *ui.Bitmap
}

type faviconSleepPage struct {
	*fakeBrowserPage
	fav *ui.Bitmap
}

func (p *faviconSleepPage) Favicon() *ui.Bitmap { return p.fav }

func (d *faviconSleepDriver) NewBrowserPage(ctx context.Context, req deskweb.BrowserPageCreateRequest) (deskweb.BrowserPageHandle, error) {
	base, err := d.fakeWebDriver.NewBrowserPage(ctx, req)
	if err != nil {
		return nil, err
	}
	return &faviconSleepPage{fakeBrowserPage: base.(*fakeBrowserPage), fav: d.fav}, nil
}

func TestBrowserPanelTabMetaProjectsSleepingStateFaviconAndTooltip(t *testing.T) {
	now := time.Date(2026, 12, 28, 20, 0, 0, 0, time.UTC)
	cachedFav := &ui.Bitmap{}
	drv := &faviconSleepDriver{fakeWebDriver: newFakeWebDriver(t), fav: cachedFav}
	svc := deskweb.NewService(deskweb.ServiceOptions{
		DataDir:    t.TempDir(),
		PageDriver: drv,
		Now:        func() time.Time { return now },
	})
	defer svc.Close()

	lease := deskweb.Lease{PluginID: webbrowser.PluginID, InstanceGen: 1}
	svc.RegisterLease(lease)
	mgr := svc.BrowserManager()
	bctrl := NewBrowserPanelController()

	const sid = "sess-ui-sleep"
	const panelTabID = 7
	surf := fmt.Sprintf("ext:%s:%s:%d", webbrowser.PluginID, webbrowser.PanelSlotID, panelTabID)
	bctrl.BindPanelTabSession(panelTabID, sid)
	mgr.SetSurfaceVisible(sid, surf, true)

	// 在同一可见面板打开 7 个网页，第 0 页超出 5 槽后台保活上限进入休眠态。
	for i := range 7 {
		now = now.Add(time.Second)
		tgt, err := deskweb.ResolveTarget(fmt.Sprintf("https://site%d.example.com", i), deskweb.PolicyOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := mgr.OpenTabWithLease(context.Background(), lease, sid, surf, tgt, true, false); err != nil {
			t.Fatal(err)
		}
	}

	msgs := locales.In("zh-Hans")
	meta := BrowserPanelTabMeta(nil, nil, bctrl, svc, panelTabID, msgs, nil, nil, nil)
	if len(meta.InlineTabs) != 7 {
		t.Fatalf("期望 7 个内联顶栏标签，实际 %d", len(meta.InlineTabs))
	}

	sleptTab := meta.InlineTabs[0]
	activeTab := meta.InlineTabs[len(meta.InlineTabs)-1]
	if !sleptTab.Sleeping || sleptTab.Active {
		t.Fatalf("最旧标签应投影为非激活休眠态：%+v", sleptTab)
	}
	if sleptTab.Favicon != cachedFav {
		t.Fatal("休眠标签应继续透传休眠前缓存的站点 Favicon")
	}
	if !strings.Contains(sleptTab.Tooltip, locales.BrowserTabSleeping()) {
		t.Fatalf("休眠标签 Tooltip 应包含休眠前缀，实际 %q", sleptTab.Tooltip)
	}
	if activeTab.Sleeping || !activeTab.Active {
		t.Fatalf("当前可见激活标签不得标记休眠：%+v", activeTab)
	}
	if strings.Contains(activeTab.Tooltip, locales.BrowserTabSleeping()) {
		t.Fatalf("激活标签 Tooltip 不应包含休眠前缀，实际 %q", activeTab.Tooltip)
	}
}
