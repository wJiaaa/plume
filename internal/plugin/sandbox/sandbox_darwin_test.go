//go:build darwin

package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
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

func TestDarwinSeatbeltNodeProfileAndLiveIsolation(t *testing.T) {
	// 1. 静态断言：Node 启动参数（含 --jitless、--no-addons、内存上限钳位）与 SBPL 最小权限规则。
	mockPaths := darwinSandboxPaths{
		nodeReal:   "/Users/mockuser/.plume-mygo/runtimes/node-22/bin/node",
		stagedReal: "/Users/mockuser/.plume-mygo/staging/com.demo.node/g1/index.mjs",
		tempReal:   "/private/var/folders/aa/bb/T/plume-run-1",
		dataReal:   "/Users/mockuser/.plume-mygo/plugin-data/com.demo.node",
	}

	memCases := []struct {
		bytes  int64
		wantMB string
	}{
		{0, "--max-old-space-size=256"},
		{16 * 1024 * 1024, "--max-old-space-size=64"},
		{384 * 1024 * 1024, "--max-old-space-size=384"},
		{1024 * 1024 * 1024, "--max-old-space-size=512"},
	}
	for _, mc := range memCases {
		args := buildDarwinTargetArgs(mockPaths, pluginapi.RuntimeNode, pluginhost.LaunchPolicy{MaxMemoryBytes: mc.bytes})
		want := []string{
			mockPaths.nodeReal,
			"--jitless",
			mc.wantMB,
			"--no-addons",
			"--disallow-code-generation-from-strings",
			mockPaths.stagedReal,
		}
		if strings.Join(args, "\x00") != strings.Join(want, "\x00") {
			t.Fatalf("Node 启动参数不符（bytes=%d）：got=%v want=%v", mc.bytes, args, want)
		}
	}

	nodeProf, err := buildDarwinSBPLProfileFor(mockPaths, pluginapi.RuntimeNode, pluginhost.LaunchPolicy{})
	if err != nil {
		t.Fatalf("buildDarwinSBPLProfileFor(node) 失败：%v", err)
	}
	cmd := buildDarwinSandboxedCmdFor(defaultDarwinSeatbeltPath, nodeProf, buildDarwinTargetArgs(mockPaths, pluginapi.RuntimeNode, pluginhost.LaunchPolicy{}), pluginhost.LaunchPolicy{})
	cmdLine := strings.Join(cmd.Args, " ")
	for _, flag := range []string{"-p", "--", "--jitless", "--max-old-space-size=256", "--no-addons", "--disallow-code-generation-from-strings"} {
		if !strings.Contains(cmdLine, flag) {
			t.Fatalf("Node Seatbelt 启动命令缺少 %q：%v", flag, cmd.Args)
		}
	}

	for _, want := range []string{
		`(allow file-read-metadata (literal "/Users"))`,
		`(allow file-read-metadata (literal "/Users/mockuser"))`,
		`(allow file-read-metadata (literal "/Users/mockuser/.plume-mygo/runtimes/node-22/bin"))`,
		`(allow file-read-metadata (literal "/Users/mockuser/.plume-mygo/staging/com.demo.node/g1"))`,
		`(allow file-read-metadata (literal "/Users/mockuser/.plume-mygo/plugin-data"))`,
		`(allow file-read* (literal "/Users/mockuser/.plume-mygo/runtimes/node-22/bin/node"))`,
		`(allow file-map-executable (literal "/Users/mockuser/.plume-mygo/runtimes/node-22/bin/node"))`,
		`(allow process-exec (literal "/Users/mockuser/.plume-mygo/runtimes/node-22/bin/node"))`,
		`(allow file-read* (subpath "/Users/mockuser/.plume-mygo/staging/com.demo.node/g1"))`,
		`(allow file-read* (subpath "/Users/mockuser/.plume-mygo/plugin-data/com.demo.node"))`,
		`(allow file-write* (subpath "/Users/mockuser/.plume-mygo/plugin-data/com.demo.node"))`,
		`(deny network*)`,
		`(deny process-fork)`,
		`opendirectoryd`,
		`DirectoryService`,
		`cfprefsd`,
		`(literal "/private/etc/passwd")`,
	} {
		if !strings.Contains(nodeProf, want) {
			t.Fatalf("Node SBPL 策略缺少预期规则 %s", want)
		}
	}
	assertNoBroadSubpathAllow(t, nodeProf)

	// 验证 native-bin 配置 PluginDataDir 时同步放行专属目录与祖先 literal 元数据且不放宽 /Users subpath。
	binProf, err := buildDarwinSBPLProfileFor(darwinSandboxPaths{
		stagedReal: "/Users/mockuser/.plume-mygo/staging/com.demo.bin/g1/plugin",
		tempReal:   mockPaths.tempReal,
		dataReal:   mockPaths.dataReal,
	}, pluginapi.RuntimeNativeBin, pluginhost.LaunchPolicy{})
	if err != nil {
		t.Fatalf("buildDarwinSBPLProfileFor(native-bin) 失败：%v", err)
	}
	for _, want := range []string{
		`(allow file-read-metadata (literal "/Users"))`,
		`(allow file-read-metadata (literal "/Users/mockuser/.plume-mygo/staging/com.demo.bin/g1"))`,
		`(allow file-read-metadata (literal "/private/var/folders/aa/bb/T"))`,
		`(allow file-read* (subpath "/Users/mockuser/.plume-mygo/plugin-data/com.demo.node"))`,
		`(allow file-write* (subpath "/Users/mockuser/.plume-mygo/plugin-data/com.demo.node"))`,
	} {
		if !strings.Contains(binProf, want) {
			t.Fatalf("native-bin SBPL 策略缺少规则 %s", want)
		}
	}
	assertNoBroadSubpathAllow(t, binProf)

	// 验证 native-bin 在 PluginDataDir 为空时同样对 stagedReal 与 tempReal 的深层祖先放行精确 literal file-read-metadata，
	// 绝不放行任何祖先 subpath 列举。
	noDataProf, err := buildDarwinSBPLProfileFor(darwinSandboxPaths{
		stagedReal: "/Users/mockuser/deep/a/b/staging/plugin",
		tempReal:   "/private/var/folders/aa/bb/T/deep/nested/run-1",
	}, pluginapi.RuntimeNativeBin, pluginhost.LaunchPolicy{})
	if err != nil {
		t.Fatalf("buildDarwinSBPLProfileFor(native-bin without dataReal) 失败：%v", err)
	}
	for _, want := range []string{
		`(allow file-read-metadata (literal "/Users"))`,
		`(allow file-read-metadata (literal "/Users/mockuser/deep/a/b/staging"))`,
		`(allow file-read-metadata (literal "/private/var/folders"))`,
		`(allow file-read-metadata (literal "/private/var/folders/aa/bb/T/deep/nested"))`,
	} {
		if !strings.Contains(noDataProf, want) {
			t.Fatalf("无 PluginDataDir 的 native-bin SBPL 策略缺少祖先 literal 规则 %s", want)
		}
	}
	for _, forbidden := range []string{
		`(allow file-read-metadata (subpath "/Users/mockuser/deep/a/b/staging"))`,
		`(allow file-read-metadata (subpath "/private/var/folders/aa/bb/T/deep/nested"))`,
		`(allow file-read* (subpath "/Users/mockuser/deep/a/b/staging"))`,
	} {
		if strings.Contains(noDataProf, forbidden) {
			t.Fatalf("native-bin SBPL 绝不可对祖先目录放行 subpath 列举：%s", forbidden)
		}
	}
	assertNoBroadSubpathAllow(t, noDataProf)

	// 2. 实机否定测试：复制本机独立 node 到临时只读目录，在真实 sandbox-exec 中验证计算、专属目录写入与硬拦截。
	nodeSrc, err := exec.LookPath("node")
	if err != nil {
		t.Skip("本机未安装 node，跳过实机 Node Seatbelt 隔离测试")
	}
	nodeSrcReal, err := filepath.EvalSymlinks(nodeSrc)
	if err != nil {
		t.Fatalf("解析本机 node 路径失败：%v", err)
	}
	if !isStandaloneDarwinNode(nodeSrcReal) {
		t.Skipf("本机 node(%s) 依赖非系统目录动态库，跳过托管独立 Node 实机测试", nodeSrcReal)
	}

	rtDir := filepath.Join(t.TempDir(), "managed-node")
	if err := os.MkdirAll(rtDir, 0o700); err != nil {
		t.Fatal(err)
	}
	nodeCopy := filepath.Join(rtDir, "node")
	if err := copyFileMode(nodeSrcReal, nodeCopy, 0o500); err != nil {
		t.Fatalf("复制测试托管 node 失败：%v", err)
	}

	stagedDir := filepath.Join(t.TempDir(), "staged-node")
	if err := os.MkdirAll(stagedDir, 0o700); err != nil {
		t.Fatal(err)
	}
	scriptPath := filepath.Join(stagedDir, "index.mjs")
	scriptSrc := `import fs from "node:fs";
import path from "node:path";
import { execSync } from "node:child_process";

const rep = {
  calc: 21 * 2,
  writeDataOk: false,
  readPasswdOk: false,
  readPasswdCode: "",
  listUsersOk: false,
  listUsersCode: "",
  execSubprocOk: false,
  execSubprocCode: "",
  evalBlocked: false,
};

const target = path.join(process.env.TEST_PLUGIN_DATA, "state.txt");
fs.writeFileSync(target, "plume-node-ok", "utf8");
rep.writeDataOk = fs.readFileSync(target, "utf8") === "plume-node-ok";

try {
  fs.readFileSync("/etc/passwd", "utf8");
  rep.readPasswdOk = true;
} catch (e) {
  rep.readPasswdCode = e && e.code ? String(e.code) : String(e);
}

try {
  fs.readdirSync("/Users");
  rep.listUsersOk = true;
} catch (e) {
  rep.listUsersCode = e && e.code ? String(e.code) : String(e);
}

try {
  execSync("/bin/echo hi");
  rep.execSubprocOk = true;
} catch (e) {
  rep.execSubprocCode = e && e.code ? String(e.code) : String(e);
}

try {
  eval("1 + 1");
} catch (_e) {
  rep.evalBlocked = true;
}

process.stdout.write(JSON.stringify(rep) + "\n");
`
	if err := os.WriteFile(scriptPath, []byte(scriptSrc), 0o400); err != nil {
		t.Fatal(err)
	}

	tempDir := t.TempDir()
	dataDir := t.TempDir()
	dataDirReal, err := filepath.EvalSymlinks(dataDir)
	if err != nil {
		t.Fatal(err)
	}

	launcher := NewLauncher(Options{
		ExtraEnv: []string{"TEST_PLUGIN_DATA=" + dataDirReal},
	})
	child, err := launcher.Launch(context.Background(), pluginhost.VerifiedImage{
		PluginID:   "com.plume.node-probe",
		Generation: "g-node",
		Runtime:    pluginapi.RuntimeNode,
		StagedPath: scriptPath,
	}, pluginhost.LaunchPolicy{
		PluginID:       "com.plume.node-probe",
		Generation:     "g-node",
		Runtime:        pluginapi.RuntimeNode,
		TempDir:        tempDir,
		PluginDataDir:  dataDir,
		NodeBinaryPath: nodeCopy,
		MaxMemoryBytes: 128 * 1024 * 1024,
		AllowNetwork:   false,
		AllowSubprocs:  false,
	})
	if err != nil {
		t.Fatalf("启动 Node Seatbelt 沙箱失败：%v", err)
	}
	outBytes, _ := io.ReadAll(child.Stdout())
	errBytes, _ := io.ReadAll(child.Stderr())
	if waitErr := child.Wait(); waitErr != nil {
		t.Fatalf("Node 沙箱探针异常退出：%v stderr=%q stdout=%q", waitErr, string(errBytes), string(outBytes))
	}

	var rep struct {
		Calc            int    `json:"calc"`
		WriteDataOK     bool   `json:"writeDataOk"`
		ReadPasswdOK    bool   `json:"readPasswdOk"`
		ReadPasswdCode  string `json:"readPasswdCode"`
		ListUsersOK     bool   `json:"listUsersOk"`
		ListUsersCode   string `json:"listUsersCode"`
		ExecSubprocOK   bool   `json:"execSubprocOk"`
		ExecSubprocCode string `json:"execSubprocCode"`
		EvalBlocked     bool   `json:"evalBlocked"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(outBytes), &rep); err != nil {
		t.Fatalf("解析 Node 探针输出失败：%v raw=%q stderr=%q", err, string(outBytes), string(errBytes))
	}
	if rep.Calc != 42 {
		t.Fatalf("Node 基础计算结果不符：got=%d want=42", rep.Calc)
	}
	if !rep.WriteDataOK {
		t.Fatalf("写入专属 PluginDataDir 应成功，rep=%+v", rep)
	}
	gotData, err := os.ReadFile(filepath.Join(dataDirReal, "state.txt"))
	if err != nil || string(gotData) != "plume-node-ok" {
		t.Fatalf("宿主机复核 PluginDataDir 写入内容不符：err=%v got=%q", err, string(gotData))
	}
	if rep.ReadPasswdOK || rep.ReadPasswdCode != "EPERM" {
		t.Fatalf("读取 /etc/passwd 必须被 Seatbelt 以 EPERM 硬拦截，rep=%+v", rep)
	}
	if rep.ListUsersOK || rep.ListUsersCode != "EPERM" {
		t.Fatalf("列举 /Users 必须被 Seatbelt 以 EPERM 硬拦截，rep=%+v", rep)
	}
	if rep.ExecSubprocOK || rep.ExecSubprocCode != "EPERM" {
		t.Fatalf("child_process.execSync 必须被 Seatbelt 以 EPERM 硬拦截，rep=%+v", rep)
	}
	if !rep.EvalBlocked {
		t.Fatalf("--disallow-code-generation-from-strings 必须阻断 eval，rep=%+v", rep)
	}
}

func assertNoBroadSubpathAllow(t *testing.T, profile string) {
	t.Helper()
	for _, line := range strings.Split(profile, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "(allow ") {
			continue
		}
		if strings.Contains(trimmed, `(subpath "/Users")`) || strings.Contains(trimmed, `(subpath "/private/var/folders")`) {
			t.Fatalf("SBPL 严禁对 /Users 或 /private/var/folders 放行 subpath：%s", trimmed)
		}
	}
}

func isStandaloneDarwinNode(nodePath string) bool {
	otoolPath, err := exec.LookPath("otool")
	if err != nil {
		return true
	}
	out, err := exec.Command(otoolPath, "-L", nodePath).Output()
	if err != nil {
		return true
	}
	lines := strings.Split(string(out), "\n")
	for _, line := range lines[1:] {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		dep := fields[0]
		if !strings.HasPrefix(dep, "/System/") && !strings.HasPrefix(dep, "/usr/lib/") {
			return false
		}
	}
	return true
}

func copyFileMode(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Chmod(mode); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
