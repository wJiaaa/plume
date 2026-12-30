// startpage_ops_test.go 验证单轨收藏/快捷网址增删切换、自定义搜索引擎 CRUD 与起始页图片孤儿文件清理逻辑。
package browserdata

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestBookmarkUnifiedToggleAndLookup(t *testing.T) {
	st := DefaultBrowserSettings()
	if !st.IsBookmarked("https://github.com/") {
		t.Fatal("默认预置 GitHub 应能按规范化 URL 命中已收藏态")
	}
	if !st.IsBookmarked("https://GITHUB.COM:443/") {
		t.Fatal("带默认端口与大写的同站 URL 应命中已收藏态")
	}
	if st.IsBookmarked("https://github.com/org/repo") {
		t.Fatal("带子路径的 URL 不应误判为已收藏")
	}

	added, item, next, err := ToggleStartPageAppInSlice(st.StartPage.Apps, "Plume Docs", "https://docs.example.com/")
	if err != nil || !added || item.ID == "" {
		t.Fatalf("首次一键收藏应成功添加：added=%v item=%+v err=%v", added, item, err)
	}
	st.StartPage.Apps = next
	if !st.IsBookmarked("https://docs.example.com") {
		t.Fatal("新增后应可按规范化 URL 查到收藏")
	}
	found, ok := st.FindBookmark("https://docs.example.com/")
	if !ok || found.ID != item.ID {
		t.Fatalf("FindBookmark 应返回刚添加条目：ok=%v found=%+v", ok, found)
	}

	matched := MatchStartPageApps(st.StartPage.Apps, "docs.example", 5)
	if len(matched) != 1 || matched[0].ID != item.ID {
		t.Fatalf("MatchStartPageApps 匹配结果异常：%+v", matched)
	}

	added, removed, next, err := ToggleStartPageAppInSlice(st.StartPage.Apps, "Plume Docs", "https://docs.example.com")
	if err != nil || added || removed.ID != item.ID {
		t.Fatalf("再次切换应取消收藏并返回被删项：added=%v removed=%+v err=%v", added, removed, err)
	}
	st.StartPage.Apps = next
	if st.IsBookmarked("https://docs.example.com") {
		t.Fatal("取消收藏后不应再命中")
	}

	if _, _, _, err := ToggleStartPageAppInSlice(st.StartPage.Apps, "Bad", "javascript:alert(1)"); err == nil {
		t.Fatal("非 http/https 地址应被拒绝")
	}
}

func TestCustomSearchEngineUnifiedCRUD(t *testing.T) {
	st := DefaultBrowserSettings()
	created, next, err := AddCustomSearchEngineToSlice(st.CustomSearchEngines, "Kagi", "https://kagi.com/search?q=%s")
	if err != nil || created.ID == "" {
		t.Fatalf("新增自定义搜索引擎失败：created=%+v err=%v", created, err)
	}
	st.CustomSearchEngines = next
	st.SearchEngine = created.ID

	all := st.AllSearchEngines()
	if len(all) != len(BuiltinSearchEngines())+1 || all[len(all)-1].ID != created.ID {
		t.Fatalf("AllSearchEngines 应合并内置与自定义引擎：%+v", all)
	}
	if active := st.ActiveSearchEngine(); active.ID != created.ID || active.Name != "Kagi" {
		t.Fatalf("ActiveSearchEngine 返回错误：%+v", active)
	}
	if got := st.SearchEngineName(created.ID); got != "Kagi" {
		t.Fatalf("SearchEngineName 应返回自定义引擎名，实际 %q", got)
	}

	updated, next, err := UpdateCustomSearchEngineInSlice(st.CustomSearchEngines, created.ID, "Kagi Pro", "https://kagi.com/search?q={query}")
	if err != nil || updated.Name != "Kagi Pro" || updated.Template != "https://kagi.com/search?q={query}" {
		t.Fatalf("修改自定义搜索引擎失败：updated=%+v err=%v", updated, err)
	}
	st.CustomSearchEngines = next
	if url := st.SearchURL("plume go"); url != "https://kagi.com/search?q=plume+go" {
		t.Fatalf("SearchURL 未使用更新后的模板：%q", url)
	}

	if _, _, err := UpdateCustomSearchEngineInSlice(st.CustomSearchEngines, "bing", "Hack", "https://example.com/?q=%s"); !errors.Is(err, ErrSearchEngineNotFound) {
		t.Fatalf("内置引擎不允许被自定义修改，err=%v", err)
	}

	afterDel, deleted := DeleteCustomSearchEngineFromSlice(st.CustomSearchEngines, created.ID)
	if !deleted || len(afterDel) != 0 {
		t.Fatalf("删除自定义搜索引擎失败：deleted=%v len=%d", deleted, len(afterDel))
	}
	st.CustomSearchEngines = afterDel
	if norm := st.Normalize(); norm.SearchEngine != DefaultSearchEngineID {
		t.Fatalf("当前引擎被删除后 Normalize 应回退默认引擎，实际 %q", norm.SearchEngine)
	}
}

func TestStartPageAssetReplaceAndOrphanCleanup(t *testing.T) {
	root := t.TempDir()
	bgDir := filepath.Join(root, "bg")
	iconDir := filepath.Join(root, "icons")
	payload := []byte("fake-image-bytes")

	firstBg, err := SaveStartPageAssetToDir(bgDir, "bg", "png", payload)
	if err != nil {
		t.Fatalf("SaveStartPageAssetToDir first bg: %v", err)
	}
	secondBg, err := SaveStartPageAssetToDir(bgDir, "bg", "png", payload, firstBg)
	if err != nil {
		t.Fatalf("SaveStartPageAssetToDir replace bg: %v", err)
	}
	if _, err := os.Stat(filepath.Join(bgDir, firstBg)); !os.IsNotExist(err) {
		t.Fatalf("替换背景图后旧磁盘文件应被同步清理，stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(bgDir, secondBg)); err != nil {
		t.Fatalf("新背景图文件应存在：err=%v", err)
	}

	iconA, err := SaveStartPageAssetToDir(iconDir, "icons", "png", payload)
	if err != nil {
		t.Fatal(err)
	}
	iconShared, err := SaveStartPageAssetToDir(iconDir, "icons", "png", payload)
	if err != nil {
		t.Fatal(err)
	}

	prev := StartPageConfig{
		AppsInitialized: true,
		Apps: []StartPageApp{
			{ID: "a1", Name: "One", URL: "https://one.example.com", IconMode: StartPageIconModeImage, IconFile: iconA},
			{ID: "a2", Name: "Two", URL: "https://two.example.com", IconMode: StartPageIconModeImage, IconFile: iconShared},
			{ID: "a3", Name: "Three", URL: "https://three.example.com", IconMode: StartPageIconModeImage, IconFile: iconShared},
		},
		Background: StartPageBackground{Mode: StartPageBgModeCustom, CustomFile: secondBg},
	}.Normalize()

	next := prev.Clone()
	next.Background.Mode = StartPageBgModeNone
	next.Apps = []StartPageApp{
		{ID: "a1", Name: "One", URL: "https://one.example.com", IconMode: StartPageIconModeText, IconText: "1"},
		{ID: "a2", Name: "Two", URL: "https://two.example.com", IconMode: StartPageIconModeImage, IconFile: iconShared},
	}
	next = next.Normalize()

	if next.Background.CustomFile != "" {
		t.Fatalf("切换到无背景后 Normalize 应清空 CustomFile，实际 %q", next.Background.CustomFile)
	}
	if next.Apps[0].IconFile != "" {
		t.Fatalf("切换为文字图标后 Normalize 应清空 IconFile，实际 %q", next.Apps[0].IconFile)
	}

	if err := CleanupOrphanStartPageAssets(bgDir, iconDir, prev, next); err != nil {
		t.Fatalf("CleanupOrphanStartPageAssets: %v", err)
	}
	if _, err := os.Stat(filepath.Join(bgDir, secondBg)); !os.IsNotExist(err) {
		t.Fatalf("不再使用的旧背景图应被清理，stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(iconDir, iconA)); !os.IsNotExist(err) {
		t.Fatalf("切换为文字图标后的旧图标应被清理，stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(iconDir, iconShared)); err != nil {
		t.Fatalf("仍被其他条目共享引用的图标绝不可误删，stat err=%v", err)
	}

	// 路径穿越与软链保护必须拒绝删除。
	outside := filepath.Join(root, "keep.txt")
	if err := os.WriteFile(outside, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := DeleteStartPageAssetFromDir(bgDir, "../keep.txt"); err == nil {
		t.Fatal("路径穿越删除必须被拒绝")
	}
	sym := filepath.Join(bgDir, "sym.png")
	if err := os.Symlink(outside, sym); err != nil {
		t.Fatal(err)
	}
	if err := DeleteStartPageAssetFromDir(bgDir, "sym.png"); err == nil {
		t.Fatal("软链文件删除必须被拒绝")
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("外部文件应完好无损：err=%v", err)
	}
}
