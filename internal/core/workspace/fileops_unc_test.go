package workspace

import "testing"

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
