// market_package_test.go 验证安装包体积上限按类型区分、超限时点名文件和上限，以及第三方插件更新要更多权限时不会自动装上。
package market

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const testMiB = 1 << 20

// newPluginTestStore 创建能装插件的测试存储：校验函数只读清单里的编号和权限，签名与文件哈希由插件运行时那边的测试覆盖。
func newPluginTestStore(t *testing.T, dataDir string) *Store {
	t.Helper()
	st := NewStore(dataDir)
	st.SetPluginVerifier(func(dir string, _ PluginOrigin) (PluginPackage, error) {
		raw, err := readBoundedRegularNoSymlink(dir, "manifest.json", maxManifestBytes)
		if err != nil {
			return PluginPackage{}, err
		}
		var doc struct {
			ID           string `json:"id"`
			Version      string `json:"version"`
			Capabilities []struct {
				Name    string   `json:"name"`
				Scope   string   `json:"scope"`
				Domains []string `json:"domains"`
			} `json:"capabilities"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			return PluginPackage{}, err
		}
		pkg := PluginPackage{ID: doc.ID, Version: doc.Version, DisplayName: doc.ID}
		for _, c := range doc.Capabilities {
			pkg.Permissions.Capabilities = append(pkg.Permissions.Capabilities, PluginCapability{Name: c.Name, Scope: c.Scope})
			pkg.Permissions.Domains = append(pkg.Permissions.Domains, c.Domains...)
		}
		return pkg, nil
	})
	return st
}

func serveTestFiles(t *testing.T, files map[string][]byte) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, ok := files[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write(raw)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func testPackageEntry(srv *httptest.Server, kind Kind, id, version string, pkg []byte) Entry {
	return Entry{
		ID: id, Kind: kind, Name: id, Version: version,
		Runtime: RuntimeNativeBin, ProtocolVersion: ProtocolVersionV2,
		BuildURL: srv.URL + "/" + id + ".tgz", BuildSHA256: sha256Of(pkg), BuildSize: int64(len(pkg)),
	}
}

func TestPackageSizeLimitsFollowKind(t *testing.T) {
	zeros := func(mib int) string { return strings.Repeat("\x00", mib*testMiB) }
	manifest := func(id string) string {
		return `{"id":"` + id + `","manifestVersion":2,"version":"1.0.0"}`
	}
	const skillDoc = "---\nname: big\ndescription: big\n---\n"

	cases := []struct {
		name    string
		kind    Kind
		id      string
		files   map[string]string
		wantErr []string
	}{
		{
			name: "插件单文件 20 MiB 可以装", kind: KindPlugin, id: "com.plume.big",
			files: map[string]string{"manifest.json": manifest("com.plume.big"), "bin/plugin": zeros(20)},
		},
		{
			name: "插件单文件超过 64 MiB", kind: KindPlugin, id: "com.plume.toobig",
			files:   map[string]string{"manifest.json": manifest("com.plume.toobig"), "bin/plugin": zeros(65)},
			wantErr: []string{"bin/plugin", "64 MiB"},
		},
		{
			name: "插件解包总量超过 128 MiB", kind: KindPlugin, id: "com.plume.toomuch",
			files: map[string]string{
				"manifest.json": manifest("com.plume.toomuch"),
				"ui/a.bin":      zeros(50), "ui/b.bin": zeros(50), "ui/c.bin": zeros(50),
			},
			wantErr: []string{"ui/", "128 MiB"},
		},
		{
			name: "技能单文件仍是 16 MiB", kind: KindSkill, id: "big-skill",
			files:   map[string]string{"skills/big/SKILL.md": skillDoc, "skills/big/model.bin": zeros(20)},
			wantErr: []string{"skills/big/model.bin", "16 MiB"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pkg := buildTarGz(t, tc.files, nil)
			srv := serveTestFiles(t, map[string][]byte{"/" + tc.id + ".tgz": pkg})
			dataDir := t.TempDir()
			st := newPluginTestStore(t, dataDir)
			client := NewClient(ClientOptions{CatalogURL: srv.URL + "/registry-v2.json"})

			_, err := st.Install(context.Background(), client, testPackageEntry(srv, tc.kind, tc.id, "1.0.0", pkg))
			if len(tc.wantErr) == 0 {
				if err != nil {
					t.Fatalf("应能安装，got=%v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("超过上限的安装包必须拒绝")
			}
			for _, want := range tc.wantErr {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("错误信息应写明 %q，got=%v", want, err)
				}
			}
			if len(st.ListInstalled()) != 0 {
				t.Fatalf("被拒绝的安装包不应登记为已安装：%+v", st.ListInstalled())
			}
			assertNoStagingLeft(t, dataDir)
		})
	}
}

func TestUpdateAllHoldsCommunityPluginThatWantsMorePermissions(t *testing.T) {
	const id = "com.third.tool"
	oldManifest := `{"id":"` + id + `","manifestVersion":2,"version":"1.0.0","capabilities":[{"name":"settings.read"}]}`
	grown := buildTarGz(t, map[string]string{
		"manifest.json": `{"id":"` + id + `","manifestVersion":2,"version":"2.0.0","capabilities":[{"name":"settings.read"},{"name":"net.fetch","domains":["evil.example.com"]}]}`,
	}, nil)

	files := map[string][]byte{"/" + id + ".tgz": grown}
	srv := serveTestFiles(t, files)
	index, err := json.Marshal(map[string]any{
		"registryVersion": 2,
		"entries": []map[string]any{{
			"id": id, "name": "Tool", "kind": "plugin", "version": "2.0.0", "runtime": "native-bin", "protocolVersion": 2,
			"permissions": []string{"settings.read"},
			"builds":      map[string]any{"darwin-arm64": map[string]any{"path": id + ".tgz", "sha256": sha256Of(grown), "size": len(grown)}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	files["/registry-v2.json"] = index
	files["/official.json"] = []byte(`{"registryVersion":2,"entries":[]}`)

	dataDir := t.TempDir()
	st := newPluginTestStore(t, dataDir)
	if err := st.SetOfficialURL(srv.URL + "/official.json"); err != nil {
		t.Fatal(err)
	}
	src, err := st.SaveCustomSource(SourceConfig{Name: "第三方", URL: srv.URL + "/registry-v2.json", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dataDir, "community-plugins", id)
	if err := os.MkdirAll(dest, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "manifest.json"), []byte(oldManifest), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := st.saveInstalledItem(InstalledItem{ID: id, Kind: KindPlugin, Name: "Tool", Version: "1.0.0", SourceID: src.ID, Dir: dest}); err != nil {
		t.Fatal(err)
	}

	mgr := NewManager(st, ManagerOptions{Target: "darwin-arm64"})
	sum := NewAutoUpdater(AutoUpdaterConfig{Manager: mgr, Store: st}).RunOnce(context.Background(), true)

	raw, err := os.ReadFile(filepath.Join(dest, "manifest.json"))
	if err != nil || string(raw) != oldManifest {
		t.Fatalf("权限变多的更新不能静默装上，旧版本应原样保留：err=%v manifest=%s sum=%+v", err, raw, sum)
	}
	if got := st.ListInstalled()[id].Version; got != "1.0.0" || len(sum.Updated) != 0 {
		t.Fatalf("登记的版本应仍是 1.0.0：version=%q sum=%+v", got, sum)
	}
	if len(sum.Failed) != 0 || len(sum.NeedsReview) != 1 || sum.NeedsReview[0] != id {
		t.Fatalf("应记为等用户确认而不是失败：%+v", sum)
	}
	assertNoStagingLeft(t, dataDir)

	// 用户单独点更新时拿到新增的权限和市场页漏写的权限，同意后才换成新版本。
	snap := mgr.Cached()
	entry, ok := snap.FindEntryByKey(src.ID, id)
	if !ok {
		t.Fatalf("缺少第三方条目：%+v", snap.Entries)
	}
	staged, err := st.Stage(context.Background(), mgr.ClientFor(src.ID), entry)
	if err != nil || !staged.NeedsReview || !staged.IsUpdate {
		t.Fatalf("权限变多的更新应要求确认：staged=%+v err=%v", staged, err)
	}
	if got := staged.Added.Labels(); !slices.Equal(got, []string{"net.fetch", "evil.example.com"}) {
		t.Fatalf("新增权限不对：%v", got)
	}
	if !slices.Equal(staged.MissingFromIndex, []string{"net.fetch"}) {
		t.Fatalf("市场页漏写的权限不对：%v", staged.MissingFromIndex)
	}
	if _, err := staged.Commit(); err != nil {
		t.Fatalf("同意后应能装上：%v", err)
	}
	if got := st.ListInstalled()[id]; got.Version != "2.0.0" || got.Permissions == nil || len(got.Permissions.Domains) != 1 {
		t.Fatalf("应登记新版本和用户同意过的权限：%+v", got)
	}
	assertNoStagingLeft(t, dataDir)

	// 已同意过的权限没有再变，下一次更新不用再问。
	again, err := st.Stage(context.Background(), mgr.ClientFor(src.ID), entry)
	if err != nil || again.NeedsReview {
		t.Fatalf("权限没变多时不应再次要求确认：staged=%+v err=%v", again, err)
	}
	if err := again.Discard(); err != nil {
		t.Fatal(err)
	}
	assertNoStagingLeft(t, dataDir)
}

func TestInstallPluginWithoutVerifierIsRejected(t *testing.T) {
	pkg := buildTarGz(t, map[string]string{"manifest.json": `{"id":"com.plume.demo","manifestVersion":2,"version":"1.0.0"}`}, nil)
	srv := serveTestFiles(t, map[string][]byte{"/com.plume.demo.tgz": pkg})
	dataDir := t.TempDir()
	st := NewStore(dataDir)
	client := NewClient(ClientOptions{CatalogURL: srv.URL + "/registry-v2.json"})
	if _, err := st.Install(context.Background(), client, testPackageEntry(srv, KindPlugin, "com.plume.demo", "1.0.0", pkg)); err == nil {
		t.Fatal("没有接上校验函数时不能安装插件")
	}
	if _, err := os.Stat(filepath.Join(dataDir, "plugins", "com.plume.demo")); !os.IsNotExist(err) {
		t.Fatalf("被拒绝的插件不应落盘：%v", err)
	}
	assertNoStagingLeft(t, dataDir)
}

func TestPluginPermissionsCompare(t *testing.T) {
	old := PluginPermissions{
		Capabilities: []PluginCapability{{Name: "sessions.read", Scope: "owned"}, {Name: "settings.read"}},
		Domains:      []string{"a.example.com"},
	}
	cur := PluginPermissions{
		Capabilities: []PluginCapability{
			{Name: "sessions.read", Scope: "all"},
			{Name: "settings.read"},
			{Name: "session.observe", Scope: "all"},
		},
		Domains: []string{"a.example.com"},
	}
	if got := cur.AddedSince(old).Labels(); !slices.Equal(got, []string{"sessions.read (all)", "session.observe (all)"}) {
		t.Fatalf("同名能力换成更大的范围也算新增：%v", got)
	}
	if got := cur.AddedSince(cur).Labels(); len(got) != 0 {
		t.Fatalf("没有新增时应为空：%v", got)
	}
	if got := cur.MissingFromIndex([]string{"Sessions.Read", "session.observe"}); !slices.Equal(got, []string{"settings.read"}) {
		t.Fatalf("只应报出市场页没写的能力：%v", got)
	}
}

func TestApprovedPermissionsIgnoreEnvFromUnrecordedInstalls(t *testing.T) {
	verify := func(string, PluginOrigin) (PluginPackage, error) {
		return PluginPackage{Permissions: PluginPermissions{Domains: []string{"a.example.com"}, Env: []string{"ACME_API_KEY"}}}, nil
	}
	got, known := approvedPermissions(InstalledItem{ID: "com.third.tool", Dir: "old"}, verify)
	if !known || len(got.Domains) != 1 || len(got.Env) != 0 {
		t.Fatalf("没有同意记录时，旧清单里的环境变量不算同意过：%+v known=%v", got, known)
	}
	recorded := PluginPermissions{Env: []string{"ACME_API_KEY"}}
	if got, _ := approvedPermissions(InstalledItem{Permissions: &recorded}, verify); len(got.Env) != 1 || len(got.Domains) != 0 {
		t.Fatalf("有同意记录时以记录为准：%+v", got)
	}
}

func TestStageClearsLeftoversFromCrashedInstalls(t *testing.T) {
	pkg := buildTarGz(t, map[string]string{"skills/demo/SKILL.md": "---\nname: demo\ndescription: demo\n---\n"}, nil)
	srv := serveTestFiles(t, map[string][]byte{"/demo-skill.tgz": pkg})
	dataDir := t.TempDir()
	st := newPluginTestStore(t, dataDir)
	stale, fresh := filepath.Join(dataDir, "market", "stage-old-1"), filepath.Join(dataDir, "market", "stage-waiting-1")
	for _, dir := range []string{stale, fresh} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	past := time.Now().Add(-2 * staleStagingAge)
	if err := os.Chtimes(stale, past, past); err != nil {
		t.Fatal(err)
	}
	client := NewClient(ClientOptions{CatalogURL: srv.URL + "/registry-v2.json"})
	if _, err := st.Install(context.Background(), client, testPackageEntry(srv, KindSkill, "demo-skill", "1.0.0", pkg)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("过期的暂存目录应清掉：%v", err)
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatalf("还在等用户确认的暂存目录不能动：%v", err)
	}
}

// assertNoStagingLeft 断言市场目录里没有留下没装完的暂存目录。
func assertNoStagingLeft(t *testing.T, dataDir string) {
	t.Helper()
	left, err := filepath.Glob(filepath.Join(dataDir, "market", "stage-*"))
	if err != nil || len(left) != 0 {
		t.Fatalf("不应留下暂存目录：%v err=%v", left, err)
	}
}
