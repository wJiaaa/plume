package storage

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	webpage "plume/internal/app/desktop/bridge/web/page"
)

func writeLocalPage(t *testing.T) (dir, page string) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	page = filepath.Join(dir, "a.html")
	if err := os.WriteFile(page, []byte("<h1>ok</h1>"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir, page
}

func TestRevalidateTabTargetRejectsUnsafeEntries(t *testing.T) {
	dir, page := writeLocalPage(t)
	other, _ := writeLocalPage(t)

	local, ok := RevalidateTabTarget(PersistedBrowserTab{Kind: webpage.TargetLocalHTML, LocalPath: page, AllowedRoots: []string{dir}}, "")
	fresh, err := webpage.ResolveTarget(page, webpage.PolicyOptions{CWD: dir})
	if err != nil || !ok || local.URL != fresh.URL || local.ApprovalSubject != fresh.ApprovalSubject {
		t.Fatalf("恢复出来的目标应和重新打开的一致，got %+v want %+v err=%v", local, fresh, err)
	}
	if web, ok := RevalidateTabTarget(PersistedBrowserTab{URL: "https://example.com/a"}, ""); !ok || web.Kind != webpage.TargetHTTP {
		t.Fatalf("没写类型的旧记录按网页处理，got %+v", web)
	}
	for name, item := range map[string]PersistedBrowserTab{
		"空地址":      {Kind: webpage.TargetHTTP},
		"空白页":      {Kind: webpage.TargetHTTP, URL: "about:blank"},
		"过期的内部地址":  {Kind: webpage.TargetHTTP, URL: webpage.LocalScheme + "://old/a.html"},
		"脚本地址":     {Kind: webpage.TargetHTTP, URL: "javascript:alert(1)"},
		"网页里塞本地文件": {Kind: webpage.TargetHTTP, URL: "file://" + page},
		"本地标签没路径":  {Kind: webpage.TargetLocalHTML},
		"允许目录之外":   {Kind: webpage.TargetLocalHTML, LocalPath: page, AllowedRoots: []string{other}},
		"不认识的类型":   {Kind: "other", URL: "https://example.com"},
	} {
		if got, ok := RevalidateTabTarget(item, ""); ok {
			t.Errorf("%s应丢弃，got %+v", name, got)
		}
	}
	if _, ok := RevalidateTabTarget(PersistedBrowserTab{Kind: webpage.TargetLocalHTML, LocalPath: page}, dir); ok {
		t.Error("应用数据目录里的文件应丢弃")
	}
}

func TestValidateLocalHTMLBeforeWakeChecksFileAgain(t *testing.T) {
	dir, page := writeLocalPage(t)
	target := webpage.ResolvedTarget{Kind: webpage.TargetLocalHTML, LocalPath: page}
	if err := ValidateLocalHTMLBeforeWake(target, webpage.PolicyOptions{CWD: dir}); err != nil {
		t.Fatal(err)
	}
	other, _ := writeLocalPage(t)
	if err := ValidateLocalHTMLBeforeWake(target, webpage.PolicyOptions{CWD: other}); !errors.Is(err, webpage.ErrPathTraversal) {
		t.Fatalf("会话目录变了应重新拦下，got %v", err)
	}
	if err := os.Remove(page); err != nil {
		t.Fatal(err)
	}
	if err := ValidateLocalHTMLBeforeWake(target, webpage.PolicyOptions{CWD: dir}); !errors.Is(err, webpage.ErrInvalidLocalHTML) {
		t.Fatalf("文件没了应报错，got %v", err)
	}
	if err := ValidateLocalHTMLBeforeWake(webpage.ResolvedTarget{Kind: webpage.TargetHTTP}, webpage.PolicyOptions{}); err != nil {
		t.Fatalf("普通网页不查文件，got %v", err)
	}
}

func TestTabsStoreKeepsLastSnapshotAfterClose(t *testing.T) {
	dataDir := t.TempDir()
	snapshot := func(url string) PersistedBrowserTabs {
		snap := DefaultPersistedBrowserTabs()
		snap.Pools["s1"] = PersistedBrowserSession{ActiveTabID: "tab-1", Tabs: []PersistedBrowserTab{{ID: "tab-1", Kind: webpage.TargetHTTP, URL: url}}}
		return snap
	}
	store := NewBrowserTabsStore(dataDir)
	store.BindSnapshotFunc(DefaultPersistedBrowserTabs)
	store.FlushAndClose(snapshot("https://example.com/final"))
	// 关停之后内存已经清空，迟到的保存不能把刚写好的标签覆盖成空的。
	store.SaveAsync()
	store.FlushAndClose(DefaultPersistedBrowserTabs())

	loaded, err := NewBrowserTabsStore(dataDir).Load()
	if err != nil || len(loaded.Pools["s1"].Tabs) != 1 || loaded.Pools["s1"].Tabs[0].URL != "https://example.com/final" {
		t.Fatalf("应保留关停时的标签，got %+v err=%v", loaded, err)
	}
	if NewBrowserTabsStore("").Path() != "" {
		t.Error("没有数据目录时不应落盘")
	}
}

func TestParseTabSeq(t *testing.T) {
	for id, want := range map[string]int64{"tab-1": 1, " tab-42 ": 42, "tab-0": 0, "tab--3": 0, "tab-": 0, "42": 0, "tab-x": 0} {
		if got, ok := ParseTabSeq(id); got != want || ok != (want > 0) {
			t.Errorf("%q：want %d got %d %v", id, want, got, ok)
		}
	}
}
