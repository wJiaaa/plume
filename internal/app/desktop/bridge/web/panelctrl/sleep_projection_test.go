// sleep_projection_test.go 验证 5 槽后台保活淘汰与休眠态标签在顶栏内联投影中的休眠标记、缓存 Favicon 与多语 Tooltip。
package panelctrl

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	deskweb "plume/internal/app/desktop/bridge/web"
	webpage "plume/internal/app/desktop/bridge/web/page"
	webstorage "plume/internal/app/desktop/bridge/web/storage"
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

func TestRestoredLocalTabWithoutFolderWaitsForClick(t *testing.T) {
	dataDir, workDir := t.TempDir(), t.TempDir()
	local := func(name string) string {
		p := filepath.Join(workDir, name)
		if err := os.WriteFile(p, []byte("<h1>ok</h1>"), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	saved := webstorage.PersistedBrowserTabs{Version: 1, Pools: map[string]webstorage.PersistedBrowserSession{
		"sess-free": {ActiveTabID: "tab-1", Tabs: []webstorage.PersistedBrowserTab{
			{ID: "tab-1", Kind: webpage.TargetLocalHTML, LocalPath: local("a.html")},
			{ID: "tab-2", Kind: webpage.TargetLocalHTML, LocalPath: local("b.html")},
			{ID: "tab-3", Kind: webpage.TargetHTTP, URL: "https://example.com/"},
		}},
		"sess-proj": {ActiveTabID: "tab-4", Tabs: []webstorage.PersistedBrowserTab{
			{ID: "tab-4", Kind: webpage.TargetLocalHTML, LocalPath: local("c.html"), AllowedRoots: []string{workDir}},
		}},
	}}
	raw, err := json.Marshal(saved)
	if err != nil {
		t.Fatal(err)
	}
	tabsPath := webstorage.BrowserTabsFilePath(dataDir)
	if err := os.MkdirAll(filepath.Dir(tabsPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tabsPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	svc := deskweb.NewService(deskweb.ServiceOptions{DataDir: dataDir, PageDriver: &fakeWebDriver{}})
	defer svc.Close()
	bctrl := New(Deps{Service: svc})
	defer bctrl.Close()

	tab := func(sid, id string) BrowserTabSnapshot {
		for _, tv := range bctrl.SampleBrowserSnapshot(sid, "").Tabs {
			if tv.ID == id {
				return tv
			}
		}
		t.Fatalf("找不到标签 %s", id)
		return BrowserTabSnapshot{}
	}
	// 面板对「没加载」或「休眠」的当前标签会自动唤醒，等用户点击的标签两样都不能报。
	autoWakes := func(tv BrowserTabSnapshot) bool { return tv.Sleeping || !(tv.Loaded || tv.Loading || tv.Creating) }
	for _, id := range []string{"tab-1", "tab-2"} {
		if tv := tab("sess-free", id); autoWakes(tv) || !tv.AwaitsUserLoad || tv.LoadErr != locales.BrowserLocalTabNeedsClick() {
			t.Fatalf("没有允许目录的本地标签应停在提示页，got %+v", tv)
		}
	}
	for sid, id := range map[string]string{"sess-free": "tab-3", "sess-proj": "tab-4"} {
		if tv := tab(sid, id); !autoWakes(tv) || tv.LoadErr != "" {
			t.Fatalf("普通网页和有允许目录的本地标签照旧自动恢复，got %+v", tv)
		}
	}

	// 点提示页上的按钮就加载。
	if err := bctrl.NavigateAction(context.Background(), "sess-free", "tab-1", "reload"); err != nil {
		t.Fatal(err)
	}
	if tv := tab("sess-free", "tab-1"); !tv.Loaded || tv.AwaitsUserLoad || tv.LoadErr != "" {
		t.Fatalf("用户点过后应正常加载，got %+v", tv)
	}
	if info, _ := svc.BrowserManager().TabInfoByID("sess-free", "tab-1"); !info.Loaded {
		t.Fatal("网页应真的加载了")
	}
	// 切到另一个标签也算用户点击，之后由面板正常唤醒。
	if _, err := svc.BrowserManager().SwitchTab("sess-free", "tab-2", false); err != nil {
		t.Fatal(err)
	}
	if tv := tab("sess-free", "tab-2"); !autoWakes(tv) || tv.LoadErr != "" {
		t.Fatalf("用户点过标签后应交给面板唤醒，got %+v", tv)
	}
}
