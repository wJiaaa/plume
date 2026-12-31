package page

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func writeHTML(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("<h1>ok</h1>"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// realTempDir 返回去掉软链后的临时目录；macOS 的临时目录本身就在软链下面。
func realTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestResolveTargetAcceptsOnlyWebPages(t *testing.T) {
	for raw, want := range map[string]string{
		"https://Example.com/a?b=1": "browser:site:https://example.com",
		" http://example.com:8080 ": "browser:site:http://example.com:8080",
	} {
		got, err := ResolveTarget(raw, PolicyOptions{})
		if err != nil || got.Kind != TargetHTTP || got.ApprovalSubject != want {
			t.Errorf("%q 应能打开，got %+v err=%v", raw, got, err)
		}
	}
	for _, raw := range []string{"javascript:alert(1)", "ftp://example.com/a", "data:text/html,x", `\\server\share\a.html`, "//server/a.html"} {
		var blocked *SchemeBlockedError
		if _, err := ResolveTarget(raw, PolicyOptions{}); !errors.As(err, &blocked) {
			t.Errorf("%q 的协议应被拦下，got %v", raw, err)
		}
	}
	if _, err := ResolveTarget("  ", PolicyOptions{}); !errors.Is(err, ErrEmptyTarget) {
		t.Errorf("空地址应单独报错，got %v", err)
	}
	for _, raw := range []string{"https://", "example.com/a"} {
		if _, err := ResolveTarget(raw, PolicyOptions{}); err == nil {
			t.Errorf("%q 缺协议或主机，应报错", raw)
		}
	}
}

func TestResolveTargetKeepsLocalHTMLInsideFolders(t *testing.T) {
	home, root, outside := realTempDir(t), realTempDir(t), realTempDir(t)
	page := writeHTML(t, filepath.Join(root, "docs", "报告.HTML"))
	stray := writeHTML(t, filepath.Join(outside, "stray.html"))
	opts := PolicyOptions{CWD: root, HomeDir: home, DataDir: filepath.Join(root, "data")}

	for _, raw := range []string{page, "docs/报告.HTML", "file://" + filepath.ToSlash(page)} {
		got, err := ResolveTarget(raw, opts)
		if err != nil || got.LocalPath != page || got.DisplayLabel != "报告.HTML" || len(got.AllowedRoots) != 1 {
			t.Errorf("%q 应能打开，got %+v err=%v", raw, got, err)
		}
	}
	extra := opts
	extra.ExtraRoots = []string{outside}
	if _, err := ResolveTarget(stray, extra); err != nil {
		t.Errorf("额外允许的目录里的文件应能打开：%v", err)
	}

	secret := writeHTML(t, filepath.Join(home, ".ssh", "a.html"))
	private := writeHTML(t, filepath.Join(root, "data", "a.html"))
	note := filepath.Join(root, "note.txt")
	if err := os.WriteFile(note, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(root, "folder.html")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	withHome := opts
	withHome.ExtraRoots = []string{home}
	for name, tc := range map[string]struct {
		raw  string
		opts PolicyOptions
		want error
	}{
		"目录外":       {stray, opts, ErrPathTraversal},
		"往上跳":       {root + "/docs/../../x.html", opts, ErrPathTraversal},
		"密钥目录":      {secret, withHome, ErrSensitivePath},
		"应用数据目录":    {private, opts, ErrSensitivePath},
		"不是网页":      {note, opts, ErrInvalidLocalHTML},
		"是个文件夹":     {folder, opts, ErrInvalidLocalHTML},
		"不存在":       {filepath.Join(root, "none.html"), opts, ErrInvalidLocalHTML},
		"别的机器":      {"file://server/a.html", opts, ErrInvalidLocalHTML},
		"没有起点的相对路径": {"a.html", PolicyOptions{HomeDir: home}, ErrInvalidLocalHTML},
	} {
		if _, err := ResolveTarget(tc.raw, tc.opts); !errors.Is(err, tc.want) {
			t.Errorf("%s：应报 %v，got %v", name, tc.want, err)
		}
	}
}

func TestLocalHTMLSymlinkCannotEscape(t *testing.T) {
	root, outside := realTempDir(t), realTempDir(t)
	stray := writeHTML(t, filepath.Join(outside, "stray.html"))
	link := filepath.Join(root, "link.html")
	if err := os.Symlink(stray, link); err != nil {
		t.Skipf("当前系统不能建软链：%v", err)
	}
	if _, err := ResolveTarget(link, PolicyOptions{CWD: root}); !errors.Is(err, ErrPathTraversal) {
		t.Errorf("软链指到目录外应拒绝，got %v", err)
	}

	// 打开之后再被换成软链，读盘时也要拦下。
	page := writeHTML(t, filepath.Join(root, "page.html"))
	if raw, err := RevalidateLocalHTMLFile(page, "", []string{root}); err != nil || string(raw) != "<h1>ok</h1>" {
		t.Fatalf("正常文件应能读：%q %v", raw, err)
	}
	if err := os.Remove(page); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(stray, page); err != nil {
		t.Fatal(err)
	}
	if _, err := RevalidateLocalHTMLFile(page, "", []string{root}); !errors.Is(err, ErrLocalHTMLRejected) {
		t.Errorf("读盘前被换成软链应拒绝，got %v", err)
	}
	if _, err := RevalidateLocalHTMLFile(stray, "", []string{root}); !errors.Is(err, ErrLocalHTMLRejected) {
		t.Errorf("目录外的文件应拒绝，got %v", err)
	}
}

func TestLocalHTMLReadHasSizeLimit(t *testing.T) {
	root := realTempDir(t)
	big := writeHTML(t, filepath.Join(root, "big.html"))
	if err := os.Truncate(big, MaxLocalHTMLBytes+1); err != nil {
		t.Fatal(err)
	}
	if _, err := RevalidateLocalHTMLFile(big, "", []string{root}); !errors.Is(err, ErrLocalHTMLRejected) {
		t.Errorf("超过上限应拒绝，got %v", err)
	}
	if err := os.Truncate(big, MaxLocalHTMLBytes); err != nil {
		t.Fatal(err)
	}
	if raw, err := RevalidateLocalHTMLFile(big, "", []string{root}); err != nil || len(raw) != MaxLocalHTMLBytes {
		t.Errorf("正好等于上限应能读，got %d %v", len(raw), err)
	}
}

func TestPreviewPathNeedsAllowedFolder(t *testing.T) {
	root := realTempDir(t)
	page := writeHTML(t, filepath.Join(root, "a.html"))
	if _, _, err := ValidateLocalHTMLPathWithRoots(page, "", "", nil); !errors.Is(err, ErrLocalHTMLRejected) {
		t.Errorf("没有允许目录时预览应拒绝，got %v", err)
	}
	if got, roots, err := ValidateLocalHTMLPathWithRoots(page, root, "", nil); err != nil || got != page || len(roots) != 1 {
		t.Errorf("允许目录里的文件应通过，got %q %v %v", got, roots, err)
	}
}
