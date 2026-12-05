package market

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"plume/internal/core/workspace/resources"
)

func TestPluginInstallLocalOverrideRestoreAndSDKCompat(t *testing.T) {
	pluginPkg := buildTarGz(t, map[string]string{
		"manifest.json":   `{"id":"com.plume.demo","version":"1.0.0"}`,
		"dist/build.json": `{"sdkVersion":"1.0.0"}`,
		"README.md":       "# Demo Plugin\n",
	}, nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/pkgs/demo.tgz":
			_, _ = w.Write(pluginPkg)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	dataDir := t.TempDir()
	st := NewStore(dataDir)
	client := NewClient(ClientOptions{CatalogURL: srv.URL + "/marketplace.json"})

	// 1. 市场安装原生插件进入 <DataDir>/plugins/<id>。
	entry := Entry{
		ID:          "com.plume.demo",
		Kind:        KindPlugin,
		Name:        "Demo Plugin",
		Version:     "1.0.0",
		BuildURL:    srv.URL + "/pkgs/demo.tgz",
		BuildSHA256: sha256Of(pluginPkg),
		BuildSize:   int64(len(pluginPkg)),
	}
	res, err := st.Install(context.Background(), client, entry)
	if err != nil {
		t.Fatalf("市场安装原生插件失败：%v", err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "plugins", "com.plume.demo", "manifest.json")); err != nil {
		t.Fatalf("原生插件未解包到 plugins/<id>：%v", err)
	}
	if res.Item.Kind != KindPlugin {
		t.Fatalf("Kind 应为 plugin，got=%q", res.Item.Kind)
	}

	// 2. 验证 build.json SDK 版本旧/新提示且绝不拒绝加载。
	compatOld := CheckSDKCompat(res.Item.Dir, "1.1.0")
	if compatOld.Status != SDKCompatOlder || !strings.Contains(compatOld.Notice, "1.0.0") {
		t.Fatalf("旧版 SDK 提示不符：%+v", compatOld)
	}
	compatNew := CheckSDKCompat(res.Item.Dir, "0.9.0")
	if compatNew.Status != SDKCompatNewer {
		t.Fatalf("新版 SDK 提示不符：%+v", compatNew)
	}

	// 3. 上传本地插件覆盖市场版，卸载本地版后自动恢复市场版。
	localSrc := t.TempDir()
	if err := os.MkdirAll(filepath.Join(localSrc, "dist"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(localSrc, "manifest.json"), []byte(`{"id":"com.plume.demo","version":"2.0.0-local"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(localSrc, "README.md"), []byte("# Local Override\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := st.InstallLocalPlugin(localSrc); err != nil {
		t.Fatalf("安装本地插件失败：%v", err)
	}

	sources := ResolvePluginSources(dataDir, "", nil, "1.1.0")
	if len(sources) != 1 || sources[0].Origin != OriginLocal || len(sources[0].Shadows) != 1 {
		t.Fatalf("本地上传插件应优先于市场版并记录遮蔽关系：%+v", sources)
	}

	// 4. plugin:// 只读资源协议按优先级读取当前生效（本地）版本，且拒绝写入与路径穿越。
	router := resources.NewRouter()
	if err := router.Register(NewPluginResourceHandler(dataDir, func() string { return "" })); err != nil {
		t.Fatalf("注册 plugin:// 协议失败：%v", err)
	}
	gotList, err := router.Resolve(context.Background(), "plugin://", resources.Scope{SessionID: "s1"})
	if err != nil || !strings.Contains(gotList.Content, "plugin://com.plume.demo") {
		t.Fatalf("plugin:// 列举失败：err=%v out=%s", err, gotList.Content)
	}
	gotReadme, err := router.Resolve(context.Background(), "plugin://com.plume.demo/README.md", resources.Scope{SessionID: "s1"})
	if err != nil || !strings.Contains(gotReadme.Content, "Local Override") {
		t.Fatalf("plugin:// 应优先读取本地版本：err=%v out=%s", err, gotReadme.Content)
	}
	if err := router.Write(context.Background(), "plugin://com.plume.demo/README.md", "pwn", resources.Scope{SessionID: "s1"}); err == nil {
		t.Fatal("plugin:// 必须强制只读")
	}
	if _, err := router.Resolve(context.Background(), "plugin://com.plume.demo/../../etc/passwd", resources.Scope{SessionID: "s1"}); err == nil {
		t.Fatal("plugin:// 必须拦截路径穿越")
	}

	// 5. 卸载本地插件后自动恢复市场版本。
	restored, err := st.UninstallLocalPlugin("com.plume.demo")
	if err != nil || !restored {
		t.Fatalf("卸载本地插件后应报告恢复了市场版本：restored=%v err=%v", restored, err)
	}
	gotRestored, err := router.Resolve(context.Background(), "plugin://com.plume.demo/README.md", resources.Scope{SessionID: "s1"})
	if err != nil || !strings.Contains(gotRestored.Content, "Demo Plugin") {
		t.Fatalf("卸载本地版后 plugin:// 应立即恢复市场版本：err=%v out=%s", err, gotRestored.Content)
	}
}

func TestResolveSafeReadmeImageAndAutoUpdater(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "assets"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "assets", "shot.png"), []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "assets", "bad.exe"), []byte("mz"), 0o600); err != nil {
		t.Fatal(err)
	}
	raw, mime, err := ResolveSafeReadmeImage(dir, "assets/shot.png")
	if err != nil || mime != "image/png" || len(raw) == 0 {
		t.Fatalf("合法相对 PNG 图片读取失败：err=%v mime=%q", err, mime)
	}
	if _, _, err := ResolveSafeReadmeImage(dir, "../etc/passwd"); err == nil {
		t.Fatal("路径穿越图片必须拒绝")
	}
	if _, _, err := ResolveSafeReadmeImage(dir, "assets/bad.exe"); err == nil {
		t.Fatal("非图片后缀必须拒绝")
	}

	// 验证 AutoUpdater 批量升级过期条目。
	v2Pkg := buildTarGz(t, map[string]string{
		"skills/auto-skill/SKILL.md": "---\nname: auto-skill\ndescription: Auto updated skill\n---\n# v2\n",
	}, nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/marketplace.json":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"plugins": []map[string]any{{
					"name":        "auto-pack",
					"displayName": "自动更新合集",
					"kind":        "skill",
					"version":     "2.0.0",
					"builds": map[string]any{
						"darwin-arm64": map[string]any{"path": "pkgs/v2.tgz", "sha256": sha256Of(v2Pkg), "size": len(v2Pkg)},
					},
				}},
			})
		case "/pkgs/v2.tgz":
			_, _ = w.Write(v2Pkg)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	dataDir := t.TempDir()
	st := NewStore(dataDir)
	if err := st.saveInstalledItem(InstalledItem{ID: "auto-pack", Kind: KindSkill, Name: "自动更新合集", Version: "1.0.0"}); err != nil {
		t.Fatal(err)
	}
	client := NewClient(ClientOptions{CatalogURL: srv.URL + "/marketplace.json", Target: "darwin-arm64"})
	updater := NewAutoUpdater(AutoUpdaterConfig{
		Client:   client,
		Store:    st,
		Interval: 30 * time.Minute,
		Enabled:  true,
	})
	sum := updater.RunOnce(context.Background(), true)
	if len(sum.Updated) != 1 || sum.Updated[0].Version != "2.0.0" {
		t.Fatalf("AutoUpdater 应将 v1.0.0 升级至 v2.0.0：%+v", sum)
	}

	// 回归校验：公网 HTTPS 目录禁止解析回环/私有/保留地址（含 IPv4-mapped IPv6、*.localhost、127.0.0.2、169.254/10/192.168），
	// IsOutdated 禁止降级回滚、validEntryID 禁点开头、FetchIcon(nil) 并发安全、plugin:// 截断为 O(1) 且不误清空。
	for _, blocked := range []string{
		"http://127.0.0.1:8080/pwn",
		"https://localhost/pwn",
		"https://localhost./pwn",
		"https://sub.localhost/pwn",
		"https://127.0.0.2:8443/pwn",
		"https://[::ffff:127.0.0.1]:8443/pwn",
		"https://[0:0:0:0:0:0:0:1]:8443/pwn",
		"https://0.0.0.0/pwn",
		"https://169.254.169.254/latest/meta-data/",
		"https://10.0.0.1/pwn",
		"https://192.168.1.1/pwn",
	} {
		if _, err := AllowedURLForBase(blocked, false); err == nil {
			t.Fatalf("公网目录必须拦截 SSRF 地址 %s", blocked)
		}
	}
	safePubClient := newSafeHTTPClient(false)
	if _, err := safePubClient.Get(srv.URL + "/marketplace.json"); err == nil {
		t.Fatal("公网安全拨号器必须拒绝直连本机回环服务")
	}
	if raw, err := client.FetchIcon(nil, Entry{ID: "nil-ctx"}); err != nil || raw != nil {
		t.Fatalf("FetchIcon(nil) 空图标应安全返回 nil：raw=%v err=%v", raw, err)
	}
	// O(1) UTF-8 截断回归：含中段 0xFF 非法字节与末尾腰斩中文的 512KiB+ 载荷不得触发 O(N²) 卡死或清空合法前缀。
	bigDir := t.TempDir()
	buf := make([]byte, maxPluginResourceBytes+64)
	for i := range buf {
		buf[i] = 'A'
	}
	buf[maxPluginResourceBytes/2] = 0xff
	// 在 512KiB 边界放一个被截断的 3 字节中文 '中' (E4 B8 AD)，边界内保留 E4 B8。
	buf[maxPluginResourceBytes-2] = 0xE4
	buf[maxPluginResourceBytes-1] = 0xB8
	buf[maxPluginResourceBytes] = 0xAD
	if err := os.WriteFile(filepath.Join(bigDir, "blob.txt"), buf, 0o600); err != nil {
		t.Fatal(err)
	}
	t0 := time.Now()
	resBig, err := readPluginSubfileResource("demo", bigDir, "blob.txt")
	if err != nil {
		t.Fatalf("readPluginSubfileResource 失败：%v", err)
	}
	if elapsed := time.Since(t0); elapsed > 500*time.Millisecond {
		t.Fatalf("readPluginSubfileResource 截断耗时异常（疑退化为 O(N²)）：%v", elapsed)
	}
	if !strings.HasPrefix(resBig.Content, "AAAA") || int64(len(resBig.Content)) < maxPluginResourceBytes-16 {
		t.Fatalf("O(1) 截断不得误清空合法前缀：len=%d", len(resBig.Content))
	}
	snap := CatalogSnapshot{
		Installed: map[string]InstalledItem{"a": {ID: "a", Version: "2.0.0"}},
	}
	if snap.IsOutdated(Entry{ID: "a", Version: "1.9.0"}) {
		t.Fatal("IsOutdated 绝不可将旧版本 1.9.0 误判为可更新以触发降级")
	}
	if validEntryID(".hidden-evil") {
		t.Fatal("validEntryID 必须拒绝以 '.' 开头的隐藏目录名")
	}
}
