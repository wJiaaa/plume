// marketops_test.go 验证 marketops 在 MyGo 1.0 信号总线下的状态同步、本地目录异步校验、图标解码提交与并发安全。
package marketops

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
	"unicode"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateext "plume/internal/app/state/extensions"
	"plume/internal/app/state/kit"
	coremarket "plume/internal/core/commands/market"
	"plume/internal/core/commands/skills"
	"plume/internal/infra/locales"
)

func makeTinyPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			img.Set(x, y, color.RGBA{R: 51, G: 156, B: 255, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestMarketOpsNotifiesSignalsAndDecodesIcons(t *testing.T) {
	dir := t.TempDir()
	uiCh := make(chan func(), 64)
	pumpDone := make(chan struct{})
	go func() {
		defer close(pumpDone)
		for fn := range uiCh {
			fn()
		}
	}()

	rt := state.NewRuntime(state.RuntimeOptions{
		DataDir: dir,
		Dispatch: func(fn func()) {
			defer func() { _ = recover() }()
			uiCh <- fn
		},
	})
	t.Cleanup(func() {
		rt.Close(time.Second, nil, nil)
		close(uiCh)
		<-pumpDone
	})

	a := &state.App{RT: rt, DataDir: dir}
	a.AgentRuntime.SidebarNav.SwitchTo("extensions")
	sigStage := a.LayoutSignals().StageNav
	sigSidebar := a.Signals.Signal(kit.DomainSidebar)
	sigComposer := a.Signals.Signal(kit.DomainComposer)
	ps := a.PluginsSignals()
	sigExtHub := ps.ExtHubRev
	sigOverlays := a.Signals.Signal(kit.DomainOverlays)
	sigChat := a.Signals.Signal(kit.DomainChat)
	sigFrame := a.PanelSignals().FrameRev
	sigTabMeta := a.PanelSignals().TabMetaRev
	var syncHits int
	deps := Deps{
		SyncHubState: func() { syncHits++ },
	}

	// 1. StartPromptInNewChat 与 ClearIconNegativeCache 必须驱动精确目标域信号递增且不向无关域广播。
	beforeStage, beforeSidebar, beforeComposer := sigStage.Peek(), sigSidebar.Peek(), sigComposer.Peek()
	StartPromptInNewChat(a, deps, "hello market")
	if !beforeStage.InExtensions || sigStage.Peek().InExtensions || sigSidebar.Peek() <= beforeSidebar || sigComposer.Peek() <= beforeComposer ||
		syncHits != 1 || !a.Composer.PendingDraftSet || a.Composer.PendingDraft != "hello market" {
		t.Fatalf("StartPromptInNewChat 信号或草稿异常: inExt=%v->%v sidebar=%d->%d composer=%d->%d sync=%d draft=%q",
			beforeStage.InExtensions, sigStage.Peek().InExtensions, beforeSidebar, sigSidebar.Peek(), beforeComposer, sigComposer.Peek(), syncHits, a.Composer.PendingDraft)
	}

	beforeExtHub := sigExtHub.Peek()
	beforeSync := syncHits
	a.AgentRuntime.ExtensionsHub.Market.EnsureInit()
	a.AgentRuntime.ExtensionsHub.Market.IconsFailed["file:/tmp/x"] = true
	ClearIconNegativeCache(a, true, deps.SyncHubState)
	if sigExtHub.Peek() <= beforeExtHub || syncHits <= beforeSync || len(a.AgentRuntime.ExtensionsHub.Market.IconsFailed) != 0 {
		t.Fatalf("ClearIconNegativeCache 应清空负缓存并递增 ExtHubRev 与 SyncHubState")
	}

	// 2. InspectLocalDirAsync 后台校验回主线程后应填充预览并触发信号同步。
	srcDir := filepath.Join(dir, "demo-plugin")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "icon.png"), makeTinyPNG(t), 0o600); err != nil {
		t.Fatal(err)
	}

	beforeExtHub, beforeOverlays := sigExtHub.Peek(), sigOverlays.Peek()
	rt.CallUI(context.Background(), func() {
		a.AgentRuntime.ExtensionsHub.LocalUpload = stateext.LocalPluginUploadState{
			Open:    true,
			Preview: stateext.LocalPluginPreview{SrcDir: srcDir},
		}
		InspectLocalDirAsync(a, Deps{
			SyncHubState: deps.SyncHubState,
			InspectLocalDir: func(d string) (LocalInspectInfo, error) {
				return LocalInspectInfo{
					Dir:          d,
					ID:           "demo.plugin",
					DisplayName:  "Demo Plugin",
					Version:      "1.0.0",
					Capabilities: []string{"ui.panel"},
				}, nil
			},
		}, srcDir)
	})
	rt.WaitTurns()
	var gotID string
	var afterExtHub, afterOverlays uint64
	rt.CallUI(context.Background(), func() {
		gotID = a.AgentRuntime.ExtensionsHub.LocalUpload.Preview.ID
		afterExtHub = sigExtHub.Peek()
		afterOverlays = sigOverlays.Peek()
	})
	if gotID != "demo.plugin" || afterExtHub <= beforeExtHub || afterOverlays <= beforeOverlays {
		t.Fatalf("InspectLocalDirAsync 应填充预览并触发信号: id=%q extHub=%d->%d overlays=%d->%d",
			gotID, beforeExtHub, afterExtHub, beforeOverlays, afterOverlays)
	}

	// 3. LoadLocalBundleIconsAsync 解码 icon.png 后应写入位图缓存、触发 SyncHubState 并递增信号。
	beforeExtHub = afterExtHub
	beforeSync = syncHits
	rt.CallUI(context.Background(), func() {
		LoadLocalBundleIconsAsync(a, skills.SkillLoadResult{}, []coremarket.ResolvedPluginSource{{ID: "demo.plugin", Dir: srcDir}}, deps.SyncHubState)
	})
	rt.WaitTurns()
	var hasBmp bool
	rt.CallUI(context.Background(), func() {
		hasBmp = a.AgentRuntime.ExtensionsHub.Market.Icons["file:"+filepath.Clean(srcDir)] != nil
		afterExtHub = sigExtHub.Peek()
	})
	if !hasBmp || afterExtHub <= beforeExtHub || syncHits <= beforeSync {
		t.Fatalf("LoadLocalBundleIconsAsync 应解码位图、触发 SyncHubState 并递增信号: hasBmp=%v rev=%d->%d sync=%d->%d", hasBmp, beforeExtHub, afterExtHub, beforeSync, syncHits)
	}
	if sigChat.Peek() != 0 || sigFrame.Peek() != 0 || sigTabMeta.Peek() != 0 || ps.CatalogRev.Peek() != 0 || ps.LightSlotsRev.Peek() != 0 {
		t.Fatalf("市场操作不应触发无关 DomainChat/FrameRev/TabMetaRev/CatalogRev/LightSlotsRev 广播，got chat=%d frame=%d tabMeta=%d catalog=%d light=%d",
			sigChat.Peek(), sigFrame.Peek(), sigTabMeta.Peek(), ps.CatalogRev.Peek(), ps.LightSlotsRev.Peek())
	}

	// 4. 仅存在 icon.svg 时应解析写入 IconSVGs 并触发 SyncHubState。
	svgDir := filepath.Join(dir, "svg-plugin")
	if err := os.MkdirAll(svgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(svgDir, "icon.svg"), []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><circle cx="8" cy="8" r="6" fill="#339cff"/></svg>`), 0o600); err != nil {
		t.Fatal(err)
	}
	beforeSync = syncHits
	rt.CallUI(context.Background(), func() {
		LoadLocalBundleIconsAsync(a, skills.SkillLoadResult{}, []coremarket.ResolvedPluginSource{{ID: "svg.plugin", Dir: svgDir}}, deps.SyncHubState)
	})
	rt.WaitTurns()
	var hasSVG bool
	rt.CallUI(context.Background(), func() {
		hasSVG = a.AgentRuntime.ExtensionsHub.Market.IconSVGs["file:"+filepath.Clean(svgDir)] != nil
	})
	if !hasSVG || syncHits <= beforeSync {
		t.Fatalf("LoadLocalBundleIconsAsync 应解析 icon.svg 并触发 SyncHubState: hasSVG=%v sync=%d->%d", hasSVG, beforeSync, syncHits)
	}
}

func TestSyncAutoUpdateResultLocaleToast(t *testing.T) {
	tt := ui.NewTester(func() {}, 10, 10)
	defer tt.Close()
	defer tt.SetLocale("")
	sum := coremarket.UpdateAllSummary{
		Updated: []coremarket.InstalledItem{{ID: "demo.ext", Name: "Demo"}},
	}

	tt.SetLocale("zh-Hans")
	appZh := &state.App{}
	SyncAutoUpdateResult(appZh, Deps{}, sum)
	if len(appZh.PendingToasts) == 0 || appZh.PendingToasts[0].Title != locales.In("zh-Hans").ExtMarketUpdatedToast(1) {
		t.Fatalf("中文态市场自动更新 Toast 不符：%+v", appZh.PendingToasts)
	}

	tt.SetLocale("en")
	appEn := &state.App{}
	SyncAutoUpdateResult(appEn, Deps{}, sum)
	if len(appEn.PendingToasts) == 0 || appEn.PendingToasts[0].Title != locales.In("en").ExtMarketUpdatedToast(1) {
		t.Fatalf("英文态市场自动更新 Toast 不符：%+v", appEn.PendingToasts)
	}
	for _, r := range appEn.PendingToasts[0].Title {
		if unicode.Is(unicode.Han, r) {
			t.Fatalf("英文态市场自动更新 Toast 残留中文字符: %q", appEn.PendingToasts[0].Title)
		}
	}

	tt.SetLocale("zh-Hans")
	appBack := &state.App{}
	SyncAutoUpdateResult(appBack, Deps{}, sum)
	if len(appBack.PendingToasts) == 0 || appBack.PendingToasts[0].Title != locales.In("zh-Hans").ExtMarketUpdatedToast(1) {
		t.Fatalf("切回中文后市场自动更新 Toast 未恢复：%+v", appBack.PendingToasts)
	}
}

func TestSyncUpdateCheckResultAndRemoveSourceAsync(t *testing.T) {
	dir := t.TempDir()
	st := coremarket.NewStore(dir)
	src, err := st.SaveCustomSource(coremarket.SourceConfig{
		Name:    "Local Custom",
		URL:     "http://127.0.0.1:18080/registry-v2.json",
		Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	mgr := coremarket.NewManager(st, coremarket.ManagerOptions{})

	uiCh := make(chan func(), 64)
	pumpDone := make(chan struct{})
	go func() {
		defer close(pumpDone)
		for fn := range uiCh {
			fn()
		}
	}()
	rt := state.NewRuntime(state.RuntimeOptions{
		DataDir: dir,
		Dispatch: func(fn func()) {
			defer func() { _ = recover() }()
			uiCh <- fn
		},
	})
	t.Cleanup(func() {
		rt.Close(time.Second, nil, nil)
		close(uiCh)
		<-pumpDone
	})
	rt.Ext.MarketStore = st
	rt.Ext.MarketManager = mgr
	app := &state.App{RT: rt}
	app.AgentRuntime.ExtensionsHub.Market.SelectedSourceID = src.ID

	syncHits := 0
	deps := Deps{SyncHubState: func() { syncHits++ }}
	rt.CallUI(context.Background(), func() {
		SyncUpdateCheckResult(app, deps, mgr.Cached())
	})
	if len(app.AgentRuntime.ExtensionsHub.Market.Catalog.Sources) != 2 || syncHits == 0 {
		t.Fatalf("SyncUpdateCheckResult 应同步多源快照：sources=%+v syncHits=%d",
			app.AgentRuntime.ExtensionsHub.Market.Catalog.Sources, syncHits)
	}

	rt.CallUI(context.Background(), func() {
		RemoveSourceAsync(app, deps, src.ID)
	})
	rt.WaitTurns()

	var (
		selectedAfter string
		sourceCount   int
	)
	rt.CallUI(context.Background(), func() {
		selectedAfter = app.AgentRuntime.ExtensionsHub.Market.SelectedSourceID
		sourceCount = len(app.AgentRuntime.ExtensionsHub.Market.Catalog.Sources)
	})
	if selectedAfter != "" || sourceCount != 1 {
		t.Fatalf("移除选中自定义源后应清空 SelectedSourceID 并仅剩官方源：selected=%q count=%d", selectedAfter, sourceCount)
	}
}

func TestUninstallEntryWaitsForRefreshPluginsAndLocalizesToast(t *testing.T) {
	tt := ui.NewTester(func() {}, 10, 10)
	defer tt.Close()
	defer tt.SetLocale("")
	tt.SetLocale("en")

	dir := t.TempDir()
	marketDir := filepath.Join(dir, "market")
	pluginDir := filepath.Join(dir, "plugins", "com.plumeai.demo")
	if err := os.MkdirAll(marketDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		t.Fatal(err)
	}
	rawIdx, err := json.Marshal(struct {
		Items map[string]coremarket.InstalledItem `json:"items"`
	}{
		Items: map[string]coremarket.InstalledItem{
			"com.plumeai.demo": {
				ID:      "com.plumeai.demo",
				Kind:    coremarket.KindPlugin,
				Name:    "Demo Plugin",
				Version: "1.0.0",
				Dir:     pluginDir,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(marketDir, "installed.json"), rawIdx, 0o600); err != nil {
		t.Fatal(err)
	}
	st := coremarket.NewStore(dir)

	uiCh := make(chan func(), 64)
	pumpDone := make(chan struct{})
	go func() {
		defer close(pumpDone)
		for fn := range uiCh {
			fn()
		}
	}()
	rt := state.NewRuntime(state.RuntimeOptions{
		DataDir: dir,
		Dispatch: func(fn func()) {
			defer func() { _ = recover() }()
			uiCh <- fn
		},
	})
	t.Cleanup(func() {
		rt.Close(time.Second, nil, nil)
		close(uiCh)
		<-pumpDone
	})
	rt.Ext.MarketStore = st
	app := &state.App{RT: rt, DataDir: dir}
	app.AgentRuntime.ExtensionsHub.Market.Catalog.Installed = st.ListInstalled()

	refreshEntered := make(chan struct{})
	releaseRefresh := make(chan struct{})
	deps := Deps{
		RefreshPlugins: func(context.Context) error {
			close(refreshEntered)
			<-releaseRefresh
			return nil
		},
	}
	entry := coremarket.Entry{ID: "com.plumeai.demo", Kind: coremarket.KindPlugin, Name: "Demo Plugin"}
	rt.CallUI(context.Background(), func() {
		UninstallEntry(app, deps, entry)
	})

	select {
	case <-refreshEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("等待 RefreshPlugins 超时")
	}
	var busyBefore string
	var toastsBefore int
	rt.CallUI(context.Background(), func() {
		busyBefore = app.AgentRuntime.ExtensionsHub.Market.BusyEntryID
		toastsBefore = len(app.PendingToasts)
	})
	if busyBefore != "com.plumeai.demo" || toastsBefore != 0 {
		t.Fatalf("RefreshPlugins 完成前应保持 Busy 状态且不得提前弹卸载 Toast：busy=%q toasts=%d", busyBefore, toastsBefore)
	}

	close(releaseRefresh)
	rt.WaitTurns()

	var busyAfter string
	var installedAfter int
	var toastTitle string
	rt.CallUI(context.Background(), func() {
		busyAfter = app.AgentRuntime.ExtensionsHub.Market.BusyEntryID
		installedAfter = len(app.AgentRuntime.ExtensionsHub.Market.Catalog.Installed)
		if len(app.PendingToasts) > 0 {
			toastTitle = app.PendingToasts[0].Title
		}
	})
	wantToast := locales.In("en").ExtMarketUninstalledToast("Demo Plugin")
	if busyAfter != "" || installedAfter != 0 || toastTitle != wantToast {
		t.Fatalf("卸载完成后状态或英文 Toast 不符：busy=%q installed=%d toast=%q want=%q",
			busyAfter, installedAfter, toastTitle, wantToast)
	}
	for _, r := range toastTitle {
		if unicode.Is(unicode.Han, r) {
			t.Fatalf("英文态卸载 Toast 残留中文字符: %q", toastTitle)
		}
	}
}
