// spawn_bwrap_test.go 跨平台验证 Linux bwrap 沙箱参数构造、三档模式、联网/凭据只读保护与回锁顺序。
package procstdio

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func indexTriplet(args []string, flag, src, dst string) int {
	for i := 0; i+2 < len(args); i++ {
		if args[i] == flag && args[i+1] == src && args[i+2] == dst {
			return i
		}
	}
	return -1
}

func TestBuildLinuxBwrapArgsWorkspaceWriteAndReadOnly(t *testing.T) {
	ws := "/home/alice/project"
	dataDir := "/home/alice/.plume-mygo"
	homeDir := "/home/alice"
	allowDir := "/home/alice/.gemini/antigravity-cli"
	privTmp := "/tmp/plume-procstdio-tmp-123"
	bin := "/usr/local/bin/demo-cli"
	cliArgs := []string{"serve", "--port", "0"}

	// 1. workspace-write：只读根 + 联网 + 仅开放 /tmp、工作区与显式 allowWriteDirs/tempDir + DataDir 回锁只读。
	got := buildLinuxBwrapArgs(bin, cliArgs, SandboxModeWorkspaceWrite, ws, dataDir, homeDir, "/tmp", []string{allowDir, privTmp})
	for _, flag := range []string{"--unshare-all", "--share-net", "--die-with-parent", "--new-session"} {
		if !slices.Contains(got, flag) {
			t.Fatalf("missing required bwrap flag %q in %v", flag, got)
		}
	}
	roRoot := indexTriplet(got, "--ro-bind", "/", "/")
	rwTmp := indexTriplet(got, "--bind", "/tmp", "/tmp")
	rwWS := indexTriplet(got, "--bind", ws, ws)
	rwAllow := indexTriplet(got, "--bind-try", allowDir, allowDir)
	roData := indexTriplet(got, "--ro-bind-try", dataDir, dataDir)
	if roRoot < 0 || rwTmp < roRoot || rwWS < roRoot || rwAllow < roRoot || roData < rwWS {
		t.Fatalf("unexpected bwrap mount ordering: roRoot=%d rwTmp=%d rwWS=%d rwAllow=%d roData=%d args=%v", roRoot, rwTmp, rwWS, rwAllow, roData, got)
	}
	// 不得将整个 $HOME 设为可写。
	if indexTriplet(got, "--bind", homeDir, homeDir) >= 0 || indexTriplet(got, "--bind-try", homeDir, homeDir) >= 0 {
		t.Fatalf("$HOME must stay read-only when workspace is a subdirectory: %v", got)
	}
	// --chdir 与 -- <bin> <args...> 必须原样落尾。
	sepIdx := slices.Index(got, "--")
	if sepIdx < 2 || got[sepIdx-2] != "--chdir" || got[sepIdx-1] != ws || !slices.Equal(got[sepIdx+1:], append([]string{bin}, cliArgs...)) {
		t.Fatalf("unexpected tail args: %v", got)
	}

	// 2. read-only：保留联网与只读根/dev/proc，严禁任何 --bind / --bind-try 写入挂载。
	roArgs := buildLinuxBwrapArgs(bin, cliArgs, SandboxModeReadOnly, ws, dataDir, homeDir, "/tmp", []string{allowDir})
	if !slices.Contains(roArgs, "--share-net") || indexTriplet(roArgs, "--ro-bind", "/", "/") < 0 {
		t.Fatalf("read-only bwrap missing network or ro root: %v", roArgs)
	}
	for _, a := range roArgs {
		if a == "--bind" || a == "--bind-try" {
			t.Fatalf("read-only bwrap must not include writable bind %q: %v", a, roArgs)
		}
	}
}

func TestBuildLinuxBwrapArgsHomeWorkspacePostProtectAndNestedScratch(t *testing.T) {
	homeDir := "/home/alice"
	dataDir := "/home/alice/.plume-mygo"
	nestedScratch := "/home/alice/.plume-mygo/sessions/s1/scratch"

	got := buildLinuxBwrapArgs("/usr/bin/demo-cli", []string{"--stdio"}, SandboxModeWorkspaceWrite, homeDir, dataDir, homeDir, "/tmp", []string{nestedScratch})

	rwHome := indexTriplet(got, "--bind", homeDir, homeDir)
	roData := indexTriplet(got, "--ro-bind-try", dataDir, dataDir)
	roSSH := indexTriplet(got, "--ro-bind-try", "/home/alice/.ssh", "/home/alice/.ssh")
	roZshrc := indexTriplet(got, "--ro-bind-try", "/home/alice/.zshrc", "/home/alice/.zshrc")
	if rwHome < 0 || roData <= rwHome || roSSH <= rwHome || roZshrc <= rwHome {
		t.Fatalf("expected post-protect ro-binds after home rw bind: rwHome=%d roData=%d roSSH=%d roZshrc=%d args=%v", rwHome, roData, roSSH, roZshrc, got)
	}

	// DataDir 内嵌套的 scratchDir 必须在 --ro-bind-try dataDir 之后再次放行写权限。
	reopenIdx := -1
	for i := roData + 3; i+2 < len(got); i++ {
		if got[i] == "--bind-try" && got[i+1] == nestedScratch && got[i+2] == nestedScratch {
			reopenIdx = i
			break
		}
	}
	if reopenIdx < 0 {
		t.Fatalf("expected nested scratchDir reopened after ro-bind-try dataDir: %v", got)
	}
}

func TestBuildLinuxBwrapArgsDefaultWorktreeReopenedAfterDataDirLock(t *testing.T) {
	homeDir := "/home/alice"
	dataDir := "/home/alice/.plume-mygo"
	wtDir := "/home/alice/.plume-mygo/worktrees/my-app-12345678"

	got := buildLinuxBwrapArgs("/usr/bin/demo-cli", []string{"--stdio"}, SandboxModeWorkspaceWrite, wtDir, dataDir, homeDir, "/tmp", nil)
	roData := indexTriplet(got, "--ro-bind-try", dataDir, dataDir)
	if roData < 0 {
		t.Fatalf("expected ro-bind-try dataDir: %v", got)
	}
	reopenIdx := -1
	for i := roData + 3; i+2 < len(got); i++ {
		if got[i] == "--bind-try" && got[i+1] == wtDir && got[i+2] == wtDir {
			reopenIdx = i
			break
		}
	}
	if reopenIdx < 0 {
		t.Fatalf("expected default worktree cwd reopened after ro-bind-try dataDir: %v", got)
	}

	// <dataDir>/worktrees 根目录与元数据文件绝不可在回锁后重新开放写权限。
	for _, blockedCWD := range []string{dataDir + "/worktrees", dataDir + "/worktrees/sessions.json"} {
		blocked := buildLinuxBwrapArgs("/usr/bin/demo-cli", []string{"--stdio"}, SandboxModeWorkspaceWrite, blockedCWD, dataDir, homeDir, "/tmp", nil)
		roIdx := indexTriplet(blocked, "--ro-bind-try", dataDir, dataDir)
		for i := roIdx + 3; i+2 < len(blocked); i++ {
			if blocked[i] == "--bind-try" && blocked[i+1] == blockedCWD {
				t.Fatalf("blocked path %q must not be reopened after ro-bind-try dataDir: %v", blockedCWD, blocked)
			}
		}
	}
}

func TestBuildPlatformExecCmdLinuxBranchAndFallback(t *testing.T) {
	origProbe := probeLinuxBwrap
	origHome := spawnUserHomeDir
	t.Cleanup(func() {
		probeLinuxBwrap = origProbe
		spawnUserHomeDir = origHome
	})
	spawnUserHomeDir = func() (string, error) { return "/home/tester", nil }

	// 1. bwrap 可用时，Linux workspace-write 走 bwrap 包装。
	probeLinuxBwrap = func() (string, bool) { return "/usr/bin/bwrap", true }
	cmd, err := buildPlatformExecCmdForOS("linux", "", "/usr/local/bin/demo-cli", []string{"run"}, SandboxModeWorkspaceWrite, "/home/tester/work", "/home/tester/.plume-mygo", []string{"/home/tester/.tool-cache"})
	if err != nil {
		t.Fatalf("buildPlatformExecCmdForOS linux failed: %v", err)
	}
	if cmd.Path != "/usr/bin/bwrap" && !strings.HasSuffix(cmd.Args[0], "bwrap") {
		t.Fatalf("expected bwrap wrapper, got path=%q args=%v", cmd.Path, cmd.Args)
	}
	if !slices.Contains(cmd.Args, "--share-net") || indexTriplet(cmd.Args, "--bind", "/home/tester/work", "/home/tester/work") < 0 {
		t.Fatalf("expected workspace bind and share-net in bwrap cmd: %v", cmd.Args)
	}

	// 2. SandboxModeNone 不套 bwrap。
	cmdNone, err := buildPlatformExecCmdForOS("linux", "", "/usr/local/bin/demo-cli", []string{"run"}, SandboxModeNone, "/home/tester/work", "/home/tester/.plume-mygo", nil)
	if err != nil {
		t.Fatalf("buildPlatformExecCmdForOS linux none failed: %v", err)
	}
	if cmdNone.Args[0] != "/usr/local/bin/demo-cli" {
		t.Fatalf("sandboxMode=none must not wrap bwrap, got %v", cmdNone.Args)
	}

	// 3. bwrap 不可用时，受限模式（workspace-write / read-only）必须 fail-closed 返回明确错误，严禁静默降级无沙箱直启。
	probeLinuxBwrap = func() (string, bool) { return "", false }
	for _, restrictedMode := range []string{SandboxModeWorkspaceWrite, SandboxModeReadOnly} {
		cmdFail, err := buildPlatformExecCmdForOS("linux", "", "/usr/local/bin/demo-cli", []string{"run"}, restrictedMode, "/home/tester/work", "/home/tester/.plume-mygo", nil)
		if err == nil || cmdFail != nil {
			t.Fatalf("linux %q must fail-closed when bwrap is unavailable, got cmd=%v err=%v", restrictedMode, cmdFail, err)
		}
		var perr *pluginapi.Error
		if !errors.As(err, &perr) || perr.Code != pluginapi.CodeUnsupported {
			t.Fatalf("expected pluginapi.CodeUnsupported for linux %q without bwrap, got %v", restrictedMode, err)
		}
	}
}
