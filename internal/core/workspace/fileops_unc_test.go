package workspace

import (
	"reflect"
	"testing"
)

func TestParseUNCSharePathContract(t *testing.T) {
	valid := []struct {
		name       string
		raw        string
		wantServer string
		wantShare  string
		wantSegs   []string
	}{
		{"backslash", `\\server\share\a\b`, "server", "share", []string{"a", "b"}},
		{"slash", "//server/share/a", "server", "share", []string{"a"}},
		{"extended_question_unc", `\\?\UNC\server\share\a`, "server", "share", []string{"a"}},
		{"extended_dot_unc_lower", `\\.\unc\server\share\a\.\b`, "server", "share", []string{"a", "b"}},
		{"dotdot_folded_within_share", `\\server\share\a\b\..\c`, "server", "share", []string{"a", "c"}},
		{"share_root_only", `\\server\share`, "server", "share", nil},
	}
	for _, tc := range valid {
		t.Run(tc.name, func(t *testing.T) {
			srv, share, segs, ok := ParseUNCSharePath(tc.raw)
			if !ok || srv != tc.wantServer || share != tc.wantShare || !reflect.DeepEqual(segs, tc.wantSegs) {
				t.Fatalf("ParseUNCSharePath(%q) = (%q, %q, %#v, %v), want (%q, %q, %#v, true)",
					tc.raw, srv, share, segs, ok, tc.wantServer, tc.wantShare, tc.wantSegs)
			}
		})
	}

	invalid := []struct {
		name string
		raw  string
	}{
		{"empty", ""},
		{"nul_byte", `\\server\share\a` + "\x00" + `b`},
		{"device_dot", `\\.\device`},
		{"device_question_drive", `\\?\C:\Windows\win.ini`},
		{"dotdot_escape_root", `\\server\share\..\secret`},
		{"dotdot_escape_nested", `\\server\share\a\..\..\secret`},
		{"triple_slash", "///server/share/a"},
		{"missing_share", `\\server`},
		{"dot_server", `\\.\share\a`},
		{"dotdot_share", `\\server\..\a`},
		{"local_posix", "/Users/dev/file.txt"},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			if srv, share, segs, ok := ParseUNCSharePath(tc.raw); ok {
				t.Fatalf("ParseUNCSharePath(%q) should fail, got (%q, %q, %#v)", tc.raw, srv, share, segs)
			}
		})
	}
}

func TestIsWindowsReservedDeviceNameContract(t *testing.T) {
	reserved := []string{
		"CON", "con", "Con",
		"CON.txt.bak", "con.png",
		"LPT9 .", "lpt1.. ", "COM1", "com9.log",
		"PRN", "AUX", "NUL", "  nul  ",
	}
	for _, name := range reserved {
		if !IsWindowsReservedDeviceName(name) {
			t.Fatalf("IsWindowsReservedDeviceName(%q) = false, want true", name)
		}
	}

	allowed := []string{
		"", ".", "..", "console.go", "con1", "COM0", "COM10", "LPT0", "LPT10", "a.con", "my_nul.txt",
	}
	for _, name := range allowed {
		if IsWindowsReservedDeviceName(name) {
			t.Fatalf("IsWindowsReservedDeviceName(%q) = true, want false", name)
		}
	}
}

func TestIsSafeLocalPreviewPathUNCSameSharePolicy(t *testing.T) {
	uncRoot := `\\filesrv\proj\app`
	uncRootSlash := "//filesrv/proj"
	localRoot := "/Users/tester/work"

	// 1. 同 server/share 下允许只读预览（兼容 \\ 与 // 及大小写无关）。
	allowed := []struct {
		name  string
		path  string
		roots []string
	}{
		{"backslash_same_share", `\\filesrv\proj\src\main.go`, []string{uncRoot}},
		{"slash_same_share_case_insensitive", "//FILESRV/PROJ/docs/readme.md", []string{uncRoot}},
		{"backslash_against_slash_root", `\\filesrv\proj\sub\a.txt`, []string{localRoot, uncRootSlash}},
		{"extended_unc_same_share", `\\?\UNC\filesrv\proj\notes.md`, []string{uncRoot}},
		{"inner_dotdot_stays_in_share", `\\filesrv\proj\a\..\b.go`, []string{uncRoot}},
	}
	for _, tc := range allowed {
		t.Run(tc.name, func(t *testing.T) {
			if err := IsSafeLocalPreviewPath(tc.path, tc.roots); err != nil {
				t.Fatalf("同共享 UNC 路径 %q 应允许预览，got err=%v", tc.path, err)
			}
		})
	}

	// 2. 跨共享、跨主机、无匹配 root、目录穿越出共享、设备路径与 Windows 保留设备名必须拒绝。
	denied := []struct {
		name  string
		path  string
		roots []string
	}{
		{"different_share", `\\filesrv\other\secret.txt`, []string{uncRoot}},
		{"different_server", `\\other-srv\proj\a.txt`, []string{uncRoot}},
		{"no_unc_root", `\\filesrv\proj\a.txt`, []string{localRoot}},
		{"nil_roots", `\\filesrv\proj\a.txt`, nil},
		{"missing_share", `\\filesrv`, []string{uncRoot}},
		{"escape_share_dotdot", `\\filesrv\proj\..\other\secret.txt`, []string{uncRoot}},
		{"escape_nested_dotdot", `\\filesrv\proj\a\..\..\other\secret.txt`, []string{uncRoot}},
		{"device_namespace", `\\.\PhysicalDrive0`, []string{`\\.\PhysicalDrive0`}},
		{"extended_local_device", `\\?\C:\Windows\win.ini`, []string{`\\?\C:\Windows`}},
		{"unc_windows_device_name", `\\filesrv\proj\CON.txt`, []string{uncRoot}},
		{"unc_windows_nul", `\\filesrv\proj\sub\NUL`, []string{uncRoot}},
		{"posix_dev_still_denied", "/dev/null", []string{"/"}},
	}
	for _, tc := range denied {
		t.Run(tc.name, func(t *testing.T) {
			if err := IsSafeLocalPreviewPath(tc.path, tc.roots); err == nil {
				t.Fatalf("不安全路径 %q（roots=%v）必须被拒绝", tc.path, tc.roots)
			}
		})
	}
}
