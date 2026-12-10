// fileops_containment_test.go 覆盖 workspace.CanonicalizePath 与 workspace.IsPathWithinAny 的契约测试。
package workspace

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestCanonicalizePathContract(t *testing.T) {
	// 空白与 "." 统一返回空串（区别于 Canonical，专供配置根目录与路径策略过滤空值）。
	for _, blank := range []string{"", "   ", "\t\n", ".", "./", " . "} {
		if got := CanonicalizePath(blank); got != "" {
			t.Fatalf("CanonicalizePath(%q) = %q, want empty", blank, got)
		}
	}
	// 确认既有 Canonical(".") 契约未被意外改动。
	if got := Canonical("."); got == "" {
		t.Fatalf("Canonical(\".\") should remain non-empty, got empty")
	}

	tmp := t.TempDir()
	realBase := filepath.Join(tmp, "real")
	linkBase := filepath.Join(tmp, "link")
	if err := os.MkdirAll(realBase, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realBase, linkBase); err != nil {
		t.Skip("symlink unavailable")
	}

	realCanon := CanonicalizePath(realBase)
	if realCanon == "" {
		t.Fatal("CanonicalizePath(realBase) returned empty")
	}

	// 已存在目录经软链访问时规范化结果与真实路径一致，且自动裁去首尾空白。
	if got := CanonicalizePath("  " + linkBase + "  "); got != realCanon {
		t.Fatalf("CanonicalizePath(linkBase) = %q, want %q", got, realCanon)
	}

	// 尚未创建的多级子目录沿最近已存在父目录展开符号链接。
	futureThroughLink := filepath.Join(linkBase, "a", "b", "future.html")
	wantFuture := filepath.Join(realCanon, "a", "b", "future.html")
	if got := CanonicalizePath(futureThroughLink); got != wantFuture {
		t.Fatalf("CanonicalizePath(nonexistent nested) = %q, want %q", got, wantFuture)
	}

	// macOS /var -> /private/var 别名对称规范化。
	if runtime.GOOS == "darwin" {
		gotVar := CanonicalizePath("/var/nonexistent_plume_e10_probe/sub/index.html")
		wantVar := "/private/var/nonexistent_plume_e10_probe/sub/index.html"
		if gotVar != wantVar {
			t.Fatalf("CanonicalizePath(/var/...) = %q, want %q", gotVar, wantVar)
		}
	}
}

func TestIsPathWithinAnyContract(t *testing.T) {
	tmp := t.TempDir()
	realBase := filepath.Join(tmp, "real")
	linkBase := filepath.Join(tmp, "link")
	rootA := filepath.Join(realBase, "root")
	rootSibling := filepath.Join(realBase, "root_sibling")
	rootB := filepath.Join(realBase, "extra")
	outside := filepath.Join(realBase, "outside")
	for _, d := range []string{rootA, rootSibling, rootB, outside} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(realBase, linkBase); err != nil {
		t.Skip("symlink unavailable")
	}
	escapeLink := filepath.Join(rootA, "escape")
	if err := os.Symlink(outside, escapeLink); err != nil {
		t.Fatal(err)
	}

	inA := filepath.Join(rootA, "index.html")
	inB := filepath.Join(rootB, "sub", "page.html")
	inSibling := filepath.Join(rootSibling, "page.html")
	inOutside := filepath.Join(outside, "secret.html")
	for _, f := range []string{inA, inSibling, inOutside} {
		if err := os.WriteFile(f, []byte("<h1>x</h1>"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// 1. 空白 / "." 目标或空根列表一律返回 false。
	for _, bad := range []string{"", "   ", "."} {
		if IsPathWithinAny(bad, []string{rootA}) {
			t.Fatalf("IsPathWithinAny(%q, [rootA]) = true, want false", bad)
		}
	}
	if IsPathWithinAny(inA, nil) || IsPathWithinAny(inA, []string{"", " ", "."}) {
		t.Fatalf("IsPathWithinAny with empty/blank roots must return false")
	}

	// 2. 命中根目录自身、第一根与第二根（忽略中间空白根），并跨软链别名匹配。
	roots := []string{"", ".", filepath.Join(linkBase, "root"), rootB}
	if !IsPathWithinAny(rootA, roots) {
		t.Fatal("root itself must be within roots")
	}
	if !IsPathWithinAny(inA, roots) {
		t.Fatal("file in first root via symlinked root alias must be allowed")
	}
	if !IsPathWithinAny(inB, roots) {
		t.Fatal("nonexistent child in second root must be allowed")
	}

	// 3. 拦截同前缀兄弟目录、.. 越界、根目录外路径以及符号链接逃逸（含未创建子路径）。
	denied := []struct {
		name   string
		target string
	}{
		{"sibling_prefix", inSibling},
		{"dotdot_escape", filepath.Join(rootA, "..", "outside", "secret.html")},
		{"outside_direct", inOutside},
		{"symlink_escape_existing", filepath.Join(escapeLink, "secret.html")},
		{"symlink_escape_future", filepath.Join(escapeLink, "future", "new.html")},
	}
	for _, tc := range denied {
		t.Run(tc.name, func(t *testing.T) {
			if IsPathWithinAny(tc.target, roots) {
				t.Fatalf("IsPathWithinAny(%q) = true, want false", tc.target)
			}
		})
	}

	// 4. macOS /var 与 /private/var 根目录别名匹配。
	if runtime.GOOS == "darwin" {
		if !IsPathWithinAny("/private/var/nonexistent_plume_e10/a.html", []string{"/var/nonexistent_plume_e10"}) {
			t.Fatal("macOS /private/var target must match /var root")
		}
		if !IsPathWithinAny("/var/nonexistent_plume_e10/a.html", []string{"/private/var/nonexistent_plume_e10"}) {
			t.Fatal("macOS /var target must match /private/var root")
		}
	}
}
