//go:build darwin

package sandbox

import (
	"os"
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

func TestL115_DarwinSeatbeltBlocksSharedTmpVolumesAndAppliesRlimit(t *testing.T) {
	tmpDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	staged, err := filepath.EvalSymlinks("/bin/sh")
	if err != nil {
		t.Skipf("/bin/sh 不可用：%v", err)
	}
	profile, err := buildDarwinSBPLProfile(staged, tmpDir, pluginhost.LaunchPolicy{})
	if err != nil {
		t.Fatalf("buildDarwinSBPLProfile 失败：%v", err)
	}
	for _, needle := range []string{`(subpath "/private/tmp")`, `(subpath "/var/tmp")`, `(subpath "/Volumes")`} {
		if !strings.Contains(profile, needle) {
			t.Fatalf("SBPL 策略缺少拒绝规则 %s", needle)
		}
	}
	// 验证实际 sandbox-exec 下无法读取 /private/tmp 里的外部文件，且专属 tmpDir 仍可读。
	otherTmp, err := os.CreateTemp("/private/tmp", "plume-sb-probe-*")
	if err == nil {
		otherPath := otherTmp.Name()
		_, _ = otherTmp.WriteString("SECRET_TMP")
		_ = otherTmp.Close()
		defer os.Remove(otherPath)

		catPath, cerr := filepath.EvalSymlinks("/bin/cat")
		if cerr == nil {
			catProf, perr := buildDarwinSBPLProfile(catPath, tmpDir, pluginhost.LaunchPolicy{})
			if perr != nil {
				t.Fatal(perr)
			}
			out, rerr := exec.Command("/usr/bin/sandbox-exec", "-p", catProf, catPath, otherPath).CombinedOutput()
			if rerr == nil && strings.Contains(string(out), "SECRET_TMP") {
				t.Fatalf("Seatbelt 逃逸：仍可读取 /private/tmp 外部文件！out=%q", string(out))
			}
		}
	}

	// 验证 RLIMIT_NOFILE 与 GOMEMLIMIT 生效。
	cmd := buildDarwinSandboxedCmd("/usr/bin/sandbox-exec", "(version 1) (allow default)", "/bin/sh", pluginhost.LaunchPolicy{MaxOpenFiles: 96})
	cmd.Args = append(cmd.Args, "-c", "ulimit -n")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("带 RLIMIT_NOFILE 启动失败：%v (%s)", err, string(out))
	}
	if strings.TrimSpace(string(out)) != "96" {
		t.Fatalf("RLIMIT_NOFILE 未生效：got=%q want=96", strings.TrimSpace(string(out)))
	}
	env := appendDarwinResourceEnv(nil, pluginhost.LaunchPolicy{MaxMemoryBytes: 64 * 1024 * 1024})
	if len(env) != 1 || env[0] != "GOMEMLIMIT=67108864B" {
		t.Fatalf("GOMEMLIMIT 注入不符预期：%v", env)
	}
}
