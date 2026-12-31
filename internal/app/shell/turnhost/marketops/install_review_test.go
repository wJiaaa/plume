// install_review_test.go 验证第三方插件先下载校验、再按包内清单弹确认框，取消不留半成品，同意后才落盘。
package marketops

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateext "plume/internal/app/state/extensions"
	coremarket "plume/internal/core/commands/market"
	"plume/internal/infra/locales"
)

// communityFixture 是一个本机假市场里的第三方插件：索引说只要一项权限，包里实际要两项。
type communityFixture struct {
	app   *state.App
	rt    *state.Runtime
	hub   *stateext.HubState
	deps  Deps
	entry coremarket.Entry
	dest  string
	stage string
}

func newCommunityFixture(t *testing.T) *communityFixture {
	t.Helper()
	const id = "com.third.tool"
	pkg := pluginArchive(t, []byte(`{"id":"`+id+`","manifestVersion":2,"version":"1.0.0"}`))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(pkg) }))
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	st := coremarket.NewStore(dir)
	st.SetPluginVerifier(func(string, coremarket.PluginOrigin) (coremarket.PluginPackage, error) {
		return coremarket.PluginPackage{ID: id, Version: "1.0.0", Permissions: coremarket.PluginPermissions{
			Capabilities: []coremarket.PluginCapability{{Name: "settings.read"}, {Name: "net.fetch"}},
			Domains:      []string{"api.example.com"},
		}}, nil
	})
	src, err := st.SaveCustomSource(coremarket.SourceConfig{Name: "第三方", URL: srv.URL + "/registry-v2.json", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	app, rt := newMarketTestApp(t, dir)
	rt.Ext.MarketStore = st
	rt.Ext.MarketManager = coremarket.NewManager(st, coremarket.ManagerOptions{})
	hub := &stateext.HubState{}
	sum := sha256.Sum256(pkg)
	return &communityFixture{
		app: app, rt: rt, hub: hub, deps: Deps{Hub: hub},
		entry: coremarket.Entry{
			ID: id, Kind: coremarket.KindPlugin, Name: "Tool", Version: "1.0.0", SourceID: src.ID, SourceName: src.Name,
			Runtime: coremarket.RuntimeNativeBin, ProtocolVersion: coremarket.ProtocolVersionV2, Permissions: []string{"settings.read"},
			BuildURL: srv.URL + "/tool.tgz", BuildSHA256: hex.EncodeToString(sum[:]), BuildSize: int64(len(pkg)),
		},
		dest:  filepath.Join(dir, "community-plugins", id),
		stage: filepath.Join(dir, "market", "stage-*"),
	}
}

func pluginArchive(t *testing.T, manifest []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "manifest.json", Typeflag: tar.TypeReg, Mode: 0o600, Size: int64(len(manifest))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(manifest); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// startInstall 点一次安装并等到确认框弹出，返回等用户决定的安装包。
func (f *communityFixture) startInstall(t *testing.T) *coremarket.StagedInstall {
	t.Helper()
	f.rt.CallUI(context.Background(), func() { InstallEntryAsync(f.app, f.deps, f.entry) })
	f.rt.WaitTurns()
	var staged *coremarket.StagedInstall
	f.rt.CallUI(context.Background(), func() {
		confirm := f.hub.Market.CommunityConfirm
		if !confirm.Open || confirm.Staged == nil || f.hub.Market.BusyEntryID != "" {
			t.Errorf("下载校验后应弹确认框：confirm=%+v busy=%q err=%q", confirm, f.hub.Market.BusyEntryID, f.hub.ActionError)
		}
		staged = confirm.Staged
		f.hub.Market.CloseCommunityConfirm()
	})
	if staged == nil {
		t.FailNow()
	}
	if _, err := os.Stat(f.dest); !os.IsNotExist(err) {
		t.Fatalf("用户同意之前不能落盘：%v", err)
	}
	return staged
}

func TestCommunityInstallAsksWithPackagePermissionsBeforeTouchingDisk(t *testing.T) {
	f := newCommunityFixture(t)
	staged := f.startInstall(t)
	if got := staged.Package.Permissions.Labels(); !slices.Equal(got, []string{"settings.read", "net.fetch", "api.example.com"}) {
		t.Fatalf("确认框应拿到包内清单的真实权限，got=%v", got)
	}
	if !slices.Equal(staged.MissingFromIndex, []string{"net.fetch"}) {
		t.Fatalf("应指出市场页漏写的权限，got=%v", staged.MissingFromIndex)
	}

	f.rt.CallUI(context.Background(), func() { ResolveCommunityInstall(f.app, f.deps, staged, true) })
	f.rt.WaitTurns()
	if _, err := os.Stat(filepath.Join(f.dest, "manifest.json")); err != nil {
		t.Fatalf("同意后应装到第三方插件目录：%v", err)
	}
	f.rt.CallUI(context.Background(), func() {
		if _, ok := f.hub.Market.Catalog.Installed[f.entry.ID]; !ok || f.hub.Market.BusyEntryID != "" || f.hub.ActionError != "" {
			t.Errorf("装完应刷新已装列表：%+v busy=%q err=%q", f.hub.Market.Catalog.Installed, f.hub.Market.BusyEntryID, f.hub.ActionError)
		}
	})
	f.assertNoStaging(t)
}

func TestDecliningCommunityInstallLeavesNothingBehind(t *testing.T) {
	f := newCommunityFixture(t)
	staged := f.startInstall(t)
	f.rt.CallUI(context.Background(), func() { ResolveCommunityInstall(f.app, f.deps, staged, false) })
	f.rt.WaitTurns()
	if _, err := os.Stat(f.dest); !os.IsNotExist(err) {
		t.Fatalf("取消后不能装上：%v", err)
	}
	if len(f.rt.Ext.MarketStore.ListInstalled()) != 0 {
		t.Fatal("取消后不应登记为已安装")
	}
	f.assertNoStaging(t)
}

func (f *communityFixture) assertNoStaging(t *testing.T) {
	t.Helper()
	if left, err := filepath.Glob(f.stage); err != nil || len(left) != 0 {
		t.Fatalf("不应留下暂存目录：%v err=%v", left, err)
	}
}

func TestUpdateAllReportsPendingReviewsAndFailures(t *testing.T) {
	tt := ui.NewTester(func() {}, 10, 10)
	defer tt.Close()
	defer tt.SetLocale("")
	tt.SetLocale("en")

	app, hub := &state.App{}, &stateext.HubState{}
	SyncAutoUpdateResult(app, Deps{Hub: hub}, coremarket.UpdateAllSummary{
		NeedsReview: []string{"com.third.tool"},
		Failed:      map[string]error{"b.plugin": errors.New("bad signature"), "a.plugin": errors.New("too large")},
	})
	if len(app.PendingToasts) != 1 || app.PendingToasts[0].Title != locales.In("en").ExtMarketUpdateNeedsReviewToast(1) {
		t.Fatalf("应提示有更新等用户确认：%+v", app.PendingToasts)
	}
	if hub.Market.CommunityConfirm.Open {
		t.Fatal("全部更新不能弹确认框打断用户")
	}
	if hub.ActionError != "a.plugin: too large\nb.plugin: bad signature" {
		t.Fatalf("没更新成的要说明原因：%q", hub.ActionError)
	}
}

// newMarketTestApp 创建带单协程界面队列的最小应用状态。
func newMarketTestApp(t *testing.T, dir string) (*state.App, *state.Runtime) {
	t.Helper()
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
	return &state.App{RT: rt, DataDir: dir}, rt
}
