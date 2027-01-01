// archive_extract_test.go 验证 ExtractDeterministicTar 对多跳相对软链穿越、乱序链式逃逸与软链覆写的拦截，并确保合法 Bundle 软链正常解包。
package ota

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

type tarFixtureEntry struct {
	name     string
	typeflag byte
	body     string
	linkname string
	mode     int64
}

func buildTarStream(t *testing.T, entries []tarFixtureEntry) *bytes.Reader {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, e := range entries {
		mode := e.mode
		if mode == 0 {
			if e.typeflag == tar.TypeDir {
				mode = 0o755
			} else {
				mode = 0o644
			}
		}
		hdr := &tar.Header{
			Name:     e.name,
			Typeflag: e.typeflag,
			Linkname: e.linkname,
			Mode:     mode,
			Size:     int64(len(e.body)),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("WriteHeader(%s): %v", e.name, err)
		}
		if e.typeflag == tar.TypeReg {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatalf("Write(%s): %v", e.name, err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return bytes.NewReader(buf.Bytes())
}

func TestExtractDeterministicTarBlocksSymlinkTraversal(t *testing.T) {
	cases := []struct {
		name    string
		entries []tarFixtureEntry
	}{
		{
			name: "multi-hop symlink via parent alias",
			entries: []tarFixtureEntry{
				{name: "a/b", typeflag: tar.TypeSymlink, linkname: ".."},
				{name: "a/b/c", typeflag: tar.TypeSymlink, linkname: "../outside"},
			},
		},
		{
			name: "regular file write through extracted symlink parent",
			entries: []tarFixtureEntry{
				{name: "a/b", typeflag: tar.TypeSymlink, linkname: ".."},
				{name: "a/b/pwned.txt", typeflag: tar.TypeReg, body: "boom"},
			},
		},
		{
			name: "out-of-order chained symlink escape",
			entries: []tarFixtureEntry{
				{name: "a/link1", typeflag: tar.TypeSymlink, linkname: "../b/link2/.."},
				{name: "b/link2", typeflag: tar.TypeSymlink, linkname: ".."},
			},
		},
		{
			name: "overwrite symlink with regular file",
			entries: []tarFixtureEntry{
				{name: "safe/link", typeflag: tar.TypeSymlink, linkname: "target.txt"},
				{name: "safe/link", typeflag: tar.TypeReg, body: "overwrite"},
			},
		},
		{
			name: "cyclic symlink chain",
			entries: []tarFixtureEntry{
				{name: "x", typeflag: tar.TypeSymlink, linkname: "y"},
				{name: "y", typeflag: tar.TypeSymlink, linkname: "x"},
			},
		},
		{
			name: "absolute symlink target",
			entries: []tarFixtureEntry{
				{name: "abs", typeflag: tar.TypeSymlink, linkname: "/etc/passwd"},
			},
		},
		{
			name: "direct lexical escape symlink",
			entries: []tarFixtureEntry{
				{name: "a/esc", typeflag: tar.TypeSymlink, linkname: "../../outside"},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parent := t.TempDir()
			dst := filepath.Join(parent, "extract")
			if _, err := ExtractDeterministicTar(buildTarStream(t, tc.entries), dst); err == nil {
				t.Fatalf("expected error for malicious tar %q, got nil", tc.name)
			}
			if pathExists(filepath.Join(parent, "outside")) || pathExists(filepath.Join(parent, "pwned.txt")) {
				t.Fatalf("tar %q escaped extraction root", tc.name)
			}
		})
	}
}

func TestExtractDeterministicTarAllowsValidBundleSymlinks(t *testing.T) {
	dst := t.TempDir()
	entries := []tarFixtureEntry{
		{name: "Contents/Frameworks/Foo.framework/Versions/A/Foo", typeflag: tar.TypeReg, body: "framework-bin", mode: 0o755},
		{name: "Contents/Frameworks/Foo.framework/Versions/Current", typeflag: tar.TypeSymlink, linkname: "A"},
		{name: "Contents/Frameworks/Foo.framework/Foo", typeflag: tar.TypeSymlink, linkname: "Versions/Current/Foo"},
	}
	if _, err := ExtractDeterministicTar(buildTarStream(t, entries), dst); err != nil {
		t.Fatalf("valid relative bundle symlinks should extract cleanly: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dst, "Contents/Frameworks/Foo.framework/Foo"))
	if err != nil || string(got) != "framework-bin" {
		t.Fatalf("resolved framework symlink content mismatch: got=%q err=%v", got, err)
	}
}
