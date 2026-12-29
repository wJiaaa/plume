// sleep_projection_test.go 验证 5 槽后台保活淘汰与休眠态标签在顶栏内联投影中的休眠标记、缓存 Favicon 与多语 Tooltip。
package panelctrl

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	deskweb "plume/internal/app/desktop/bridge/web"
	webpage "plume/internal/app/desktop/bridge/web/page"
	"plume/internal/infra/locales"
)

func TestBrowserPanelTabMetaProjectsSleepingStateFaviconAndTooltip(t *testing.T) {
	now := time.Date(2026, 12, 28, 20, 0, 0, 0, time.UTC)
	cachedFav := &ui.Bitmap{}
	drv := &fakeWebDriver{fav: cachedFav}
	svc := deskweb.NewService(deskweb.ServiceOptions{
		DataDir:    t.TempDir(),
		PageDriver: drv,
		Now:        func() time.Time { return now },
	})
	defer svc.Close()

	bctrl := New(Deps{Service: svc})
	defer bctrl.Close()
	mgr := svc.BrowserManager()

	const sid = "sess-ui-sleep"
	const panelTabID = 7
	surf := bctrl.BrowserSurfaceID(panelTabID)
	bctrl.BindPanelTabSession(panelTabID, sid)
	mgr.SetSurfaceVisible(sid, surf, true)

	// 在同一可见面板连续打开 7 个标签，最旧标签超过 5 槽后台保活上限进入休眠态。
	for i := range 7 {
		now = now.Add(time.Second)
		tgt, err := webpage.ResolveTarget(fmt.Sprintf("https://site%d.example.com", i), webpage.PolicyOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := mgr.OpenTabWithLease(context.Background(), bctrl.BrowserLease(), sid, surf, tgt, true, false); err != nil {
			t.Fatal(err)
		}
	}

	msgs := locales.In("zh-Hans")
	meta := bctrl.BrowserPanelTabMeta(panelTabID, msgs)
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

	// 对休眠标签发起用户导航（reload）应自动重新绑定租约并唤醒。
	if err := bctrl.NavigateAction(context.Background(), sid, sleptTab.ID, "reload"); err != nil {
		t.Fatalf("唤醒休眠标签失败：%v", err)
	}
	if info, ok := mgr.TabInfoByID(sid, sleptTab.ID); !ok || info.Sleeping || !info.Loaded {
		t.Fatalf("唤醒后标签应恢复已加载非休眠态：ok=%v info=%+v", ok, info)
	}
}
