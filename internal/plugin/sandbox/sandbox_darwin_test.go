//go:build darwin

package sandbox

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	pluginhost "plume/internal/plugin/host"
)

func TestDarwinSeatbeltBlocksOpendirectorydUserEnumeration(t *testing.T) {
	idPath, err := filepath.EvalSymlinks("/usr/bin/id")
	if err != nil {
		t.Skipf("/usr/bin/id 不可用：%v", err)
	}
	tmpDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	profile, err := buildDarwinSBPLProfile(idPath, tmpDir, pluginhost.LaunchPolicy{})
	if err != nil {
		t.Fatalf("buildDarwinSBPLProfile 失败：%v", err)
	}
	out, runErr := exec.Command("/usr/bin/sandbox-exec", "-p", profile, idPath, "-P").CombinedOutput()
	if runErr == nil && strings.Contains(string(out), "/Users/") {
		t.Fatalf("Seatbelt 逃逸：仍可通过 opendirectoryd 枚举系统用户与家目录！output=%q", string(out))
	}
}
