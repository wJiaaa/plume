package market

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func buildTarGz(t *testing.T, files map[string]string, symlinks map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, content := range files {
		raw := []byte(content)
		if err := tw.WriteHeader(&tar.Header{
			Name:     name,
			Typeflag: tar.TypeReg,
			Mode:     0o600,
			Size:     int64(len(raw)),
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(raw); err != nil {
			t.Fatal(err)
		}
	}
	for name, target := range symlinks {
		if err := tw.WriteHeader(&tar.Header{
			Name:     name,
			Typeflag: tar.TypeSymlink,
			Linkname: target,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func sha256Of(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func TestAllowedURLPolicy(t *testing.T) {
	for _, okURL := range []string{
		"https://wjiaaa.github.io/plume-plugins/marketplace.json",
		"http://127.0.0.1:8080/marketplace.json",
		"http://localhost:9000/a.tgz",
		"http://[::1]:9000/a.tgz",
	} {
		if _, err := AllowedURL(okURL); err != nil {
			t.Fatalf("应放行合法地址 %q: %v", okURL, err)
		}
	}
	for _, badURL := range []string{
		"http://example.com/marketplace.json",
		"file:///etc/passwd",
		"ftp://127.0.0.1/a.tgz",
		"",
	} {
		if _, err := AllowedURL(badURL); err == nil {
			t.Fatalf("应拒绝非法地址 %q", badURL)
		}
	}
}

func TestFetchCatalogCacheStaleFallbackAndInstallSkillConnector(t *testing.T) {
	skillPkg := buildTarGz(t, map[string]string{
		"skills/design-audit/SKILL.md": "---\nname: design-audit\ndescription: Audit UI layouts and compare against design specifications thoroughly.\n---\n# Body\n",
	}, nil)
	connPkg := buildTarGz(t, map[string]string{
		".mcp.json": `{"mcpServers":{"github":{"command":"npx","args":["-y","@modelcontextprotocol/server-github"],"env":{"GITHUB_TOKEN":"${GITHUB_TOKEN}"}}}}`,
	}, nil)
	pluginPkg := buildTarGz(t, map[string]string{
		"package.json": `{"name":"demo-plugin","version":"1.0.0"}`,
	}, nil)

	var failIndex atomic.Bool
	var indexHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/marketplace.json":
			indexHits.Add(1)
			if failIndex.Load() {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			doc := map[string]any{
				"plugins": []map[string]any{
					{
						"name":        "design-pack",
						"displayName": "设计合集",
						"description": "高质量设计评审与检查技能",
						"kind":        "skill",
						"version":     "1.2.0",
						"author":      "Plume",
						"category":    "效率",
						"skills":      1,
						"readme":      "assets/design-pack/README.md",
						"builds": map[string]any{
							"darwin-arm64": map[string]any{"path": "pkgs/design-pack.tgz", "sha256": sha256Of(skillPkg), "size": len(skillPkg)},
						},
					},
					{
						"name":        "github-mcp",
						"displayName": "GitHub 连接器",
						"description": "连接 GitHub 仓库与议题",
						"kind":        "connector",
						"version":     "2.0.0",
						"author":      "Plume",
						"category":    "开发",
						"builds": map[string]any{
							"linux-x64": map[string]any{"path": "pkgs/github-mcp.tgz", "sha256": sha256Of(connPkg), "size": len(connPkg)},
						},
					},
					{
						"name":        "native-demo",
						"displayName": "原生演示插件",
						"description": "Phase 10 原生插件示例",
						"kind":        "plugin",
						"version":     "0.1.0",
						"author":      "Plume",
						"builds": map[string]any{
							"darwin-arm64": map[string]any{"path": "pkgs/native-demo.tgz", "sha256": sha256Of(pluginPkg), "size": len(pluginPkg)},
						},
					},
				},
			}
			_ = json.NewEncoder(w).Encode(doc)
		case "/assets/design-pack/README.md":
			_, _ = w.Write([]byte("# 设计合集\n\n内含设计审阅技能。"))
		case "/pkgs/design-pack.tgz":
			_, _ = w.Write(skillPkg)
		case "/pkgs/github-mcp.tgz":
			_, _ = w.Write(connPkg)
		case "/pkgs/native-demo.tgz":
			_, _ = w.Write(pluginPkg)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	client := NewClient(ClientOptions{
		CatalogURL: srv.URL + "/marketplace.json",
		Target:     "darwin-arm64",
		Clock:      func() time.Time { return now },
	})

	snap, err := client.FetchCatalog(context.Background(), false)
	if err != nil {
		t.Fatalf("首次拉取目录失败：%v", err)
	}
	if len(snap.Entries) != 3 {
		t.Fatalf("期望 3 条目录记录（含跨平台回退的 connector），got=%d", len(snap.Entries))
	}

	// 5 分钟缓存命中不应重复请求。
	if _, err := client.FetchCatalog(context.Background(), false); err != nil {
		t.Fatalf("缓存读取失败：%v", err)
	}
	if indexHits.Load() != 1 {
		t.Fatalf("5 分钟内不应重复请求远端索引，hits=%d", indexHits.Load())
	}

	// 断网强刷时必须保留上次已加载条目。
	failIndex.Store(true)
	stale, err := client.FetchCatalog(context.Background(), true)
	if err == nil {
		t.Fatal("502 时应返回错误")
	}
	if len(stale.Entries) != 3 || stale.CatalogError == "" {
		t.Fatalf("失败时应保旧并记录 CatalogError：entries=%d err=%q", len(stale.Entries), stale.CatalogError)
	}

	// README 拉取与缓存。
	skillEntry, _ := snap.FindEntry("design-pack")
	readme, err := client.FetchReadme(context.Background(), skillEntry)
	if err != nil || !strings.Contains(readme, "设计审阅技能") {
		t.Fatalf("README 读取失败：err=%v text=%q", err, readme)
	}

	// 1. 安装技能合集并导出 SkillPluginBundles。
	st := NewStore(t.TempDir())
	resSkill, err := st.Install(context.Background(), client, skillEntry)
	if err != nil {
		t.Fatalf("安装技能合集失败：%v", err)
	}
	if _, err := os.Stat(filepath.Join(resSkill.Item.Dir, "skills", "design-audit", "SKILL.md")); err != nil {
		t.Fatalf("技能合集 SKILL.md 未解包落盘：%v", err)
	}
	if bundles := st.SkillPluginBundles(); len(bundles) != 1 || bundles[0].ID != "market:design-pack" {
		t.Fatalf("SkillPluginBundles 导出异常：%+v", bundles)
	}

	// 2. 安装连接器并解析出 MCP ServerConfig。
	connEntry, _ := snap.FindEntry("github-mcp")
	resConn, err := st.Install(context.Background(), client, connEntry)
	if err != nil {
		t.Fatalf("安装连接器失败：%v", err)
	}
	if len(resConn.MCPServers) != 1 || resConn.MCPServers[0].Name != "github" {
		t.Fatalf("连接器解析异常：%+v", resConn.MCPServers)
	}

	// 3. 原生插件同样可直装解包至 <DataDir>/plugins/<id>。
	pluginEntry, _ := snap.FindEntry("native-demo")
	if resPlug, err := st.Install(context.Background(), client, pluginEntry); err != nil || resPlug.Item.Kind != KindPlugin {
		t.Fatalf("原生插件应正常安装至 plugins/<id>，err=%v res=%+v", err, resPlug)
	}

	// 4. 卸载技能合集清理磁盘与登记。
	if _, err := st.Uninstall("design-pack"); err != nil {
		t.Fatalf("卸载技能合集失败：%v", err)
	}
	if len(st.SkillPluginBundles()) != 0 {
		t.Fatal("卸载后 SkillPluginBundles 应清空")
	}
}

func TestInstallRejectsChecksumMismatchAndTarTraversalOrSymlink(t *testing.T) {
	traversalPkg := buildTarGz(t, map[string]string{
		"../evil.txt": "pwn",
	}, nil)
	symlinkPkg := buildTarGz(t, nil, map[string]string{
		"skills/link": "/etc/passwd",
	})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/traversal.tgz":
			_, _ = w.Write(traversalPkg)
		case "/symlink.tgz":
			_, _ = w.Write(symlinkPkg)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := NewClient(ClientOptions{CatalogURL: srv.URL + "/marketplace.json"})
	st := NewStore(t.TempDir())

	// SHA-256 篡改必拒。
	_, err := st.Install(context.Background(), client, Entry{
		ID: "bad-hash", Kind: KindSkill, Version: "1.0.0",
		BuildURL: srv.URL + "/traversal.tgz", BuildSHA256: strings.Repeat("0", 64), BuildSize: int64(len(traversalPkg)),
	})
	if err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("SHA-256 不匹配必须拦截，got=%v", err)
	}

	// 路径穿越必拒。
	_, err = st.Install(context.Background(), client, Entry{
		ID: "trav", Kind: KindSkill, Version: "1.0.0",
		BuildURL: srv.URL + "/traversal.tgz", BuildSHA256: sha256Of(traversalPkg), BuildSize: int64(len(traversalPkg)),
	})
	if err == nil || !strings.Contains(err.Error(), "traversal") {
		t.Fatalf("tar 路径穿越必须拦截，got=%v", err)
	}

	// 符号链接逃逸必拒。
	_, err = st.Install(context.Background(), client, Entry{
		ID: "sym", Kind: KindSkill, Version: "1.0.0",
		BuildURL: srv.URL + "/symlink.tgz", BuildSHA256: sha256Of(symlinkPkg), BuildSize: int64(len(symlinkPkg)),
	})
	if err == nil || !strings.Contains(err.Error(), "links are not allowed") {
		t.Fatalf("tar 符号链接必须拦截，got=%v", err)
	}
}

func TestFetchIconsValidatesPNGAndCaches(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.NRGBA{R: 59, G: 130, B: 246, A: 255})
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	validPNG := pngBuf.Bytes()

	var pngHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok.png":
			pngHits.Add(1)
			_, _ = w.Write(validPNG)
		case "/bad.png":
			_, _ = w.Write([]byte("not-a-png-header"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := NewClient(ClientOptions{CatalogURL: srv.URL + "/marketplace.json"})
	entries := []Entry{
		{ID: "a", IconURL: srv.URL + "/ok.png"},
		{ID: "b", IconURL: srv.URL + "/bad.png"},
		{ID: "c", IconURL: srv.URL + "/missing.png"},
	}
	got := client.FetchIcons(context.Background(), entries)
	if len(got) != 1 || !bytes.Equal(got[srv.URL+"/ok.png"], validPNG) {
		t.Fatalf("应仅返回合法 PNG 图标并丢弃非 PNG/404，got=%d", len(got))
	}
	// 第二次调用应命中内存图标缓存，不再发起网络请求。
	got2 := client.FetchIcons(context.Background(), entries)
	if len(got2) != 1 || pngHits.Load() != 1 {
		t.Fatalf("图标二次读取应命中缓存，hits=%d len=%d", pngHits.Load(), len(got2))
	}
}
