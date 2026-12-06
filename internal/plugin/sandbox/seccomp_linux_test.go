package sandbox

import (
	"bytes"
	"encoding/binary"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	pluginhost "plume/internal/plugin/host"
)

const (
	testAuditArchI386 uint32 = 0x40000003

	testAFInet    uint64 = 2
	testAFInet6   uint64 = 10
	testAFNetlink uint64 = 16

	testCloneSigchld uint64 = 17
	testCloneThread  uint64 = 0x00010f00 // CLONE_VM|CLONE_FS|CLONE_FILES|CLONE_SIGHAND|CLONE_THREAD
)

// evalSeccompBPF 按 Linux 内核经典 cBPF 虚拟机语义逐条解释执行小端 sock_filter 字节码，
// 验证每条指令操作码、seccomp_data 偏移对齐、跳转边界与最终返回值。
func evalSeccompBPF(t *testing.T, prog []byte, arch, nr uint32, args [6]uint64) uint32 {
	t.Helper()
	if len(prog) == 0 || len(prog)%bpfInsnBytes != 0 {
		t.Fatalf("BPF 字节码长度未按 8 字节对齐：len=%d", len(prog))
	}
	nInsns := len(prog) / bpfInsnBytes
	if nInsns > bpfMaxInsns {
		t.Fatalf("BPF 指令数超内核上限：%d > %d", nInsns, bpfMaxInsns)
	}

	var data [64]byte
	binary.LittleEndian.PutUint32(data[0:4], nr)
	binary.LittleEndian.PutUint32(data[4:8], arch)
	for i := 0; i < 6; i++ {
		binary.LittleEndian.PutUint64(data[16+i*8:24+i*8], args[i])
	}

	var acc uint32
	pc := 0
	for steps := 0; steps <= nInsns; steps++ {
		if pc < 0 || pc >= nInsns {
			t.Fatalf("BPF PC 越界：pc=%d nInsns=%d", pc, nInsns)
		}
		off := pc * bpfInsnBytes
		code := binary.LittleEndian.Uint16(prog[off : off+2])
		jt := int(prog[off+2])
		jf := int(prog[off+3])
		k := binary.LittleEndian.Uint32(prog[off+4 : off+8])

		switch code {
		case bpfLdWAbs:
			if k+4 > uint32(len(data)) || k%4 != 0 {
				t.Fatalf("BPF LD_W_ABS 偏移非法：k=%d", k)
			}
			acc = binary.LittleEndian.Uint32(data[k : k+4])
			pc++
		case bpfJmpJeqK:
			if acc == k {
				pc += 1 + jt
			} else {
				pc += 1 + jf
			}
		case bpfJmpJsetK:
			if (acc & k) != 0 {
				pc += 1 + jt
			} else {
				pc += 1 + jf
			}
		case bpfRetK:
			return k
		default:
			t.Fatalf("未知 BPF 操作码：pc=%d code=0x%x", pc, code)
		}
	}
	t.Fatal("BPF 程序未在有限步内返回")
	return 0
}

func TestBuildSeccompBPF_ArchValidationAndAlignment(t *testing.T) {
	cases := []struct {
		arch      string
		wantArch  uint32
		wrongArch uint32
		benignNr  uint32
	}{
		{arch: "amd64", wantArch: auditArchX8664, wrongArch: auditArchAarch64, benignNr: 0},
		{arch: "arm64", wantArch: auditArchAarch64, wrongArch: auditArchX8664, benignNr: 63},
	}

	for _, tc := range cases {
		t.Run(tc.arch, func(t *testing.T) {
			prog, err := BuildSeccompBPF(tc.arch, false, false)
			if err != nil {
				t.Fatalf("BuildSeccompBPF(%s) 失败：%v", tc.arch, err)
			}
			if len(prog) == 0 || len(prog)%bpfInsnBytes != 0 {
				t.Fatalf("指令长度必须为 8 字节正整数倍，got=%d", len(prog))
			}
			lastCode := binary.LittleEndian.Uint16(prog[len(prog)-bpfInsnBytes : len(prog)-bpfInsnBytes+2])
			if lastCode != bpfRetK {
				t.Fatalf("内核要求最后一条指令必须为 BPF_RET，got=0x%x", lastCode)
			}

			// 错架构与 32 位兼容 ABI 必须直接触发 SECCOMP_RET_KILL_PROCESS。
			for _, badArch := range []uint32{tc.wrongArch, testAuditArchI386} {
				got := evalSeccompBPF(t, prog, badArch, tc.benignNr, [6]uint64{})
				if got != seccompRetKillProcess {
					t.Fatalf("错架构 0x%x 期望 SECCOMP_RET_KILL_PROCESS(0x%x)，got=0x%x", badArch, seccompRetKillProcess, got)
				}
			}

			// 匹配架构的普通系统调用放行。
			got := evalSeccompBPF(t, prog, tc.wantArch, tc.benignNr, [6]uint64{})
			if got != seccompRetAllow {
				t.Fatalf("普通系统调用期望 ALLOW，got=0x%x", got)
			}
		})
	}

	for _, bad := range []string{"", "386", "riscv64"} {
		if _, err := BuildSeccompBPF(bad, false, false); err == nil {
			t.Fatalf("不支持的架构 %q 必须返回错误", bad)
		}
	}
}

func TestBuildSeccompBPF_NetworkIsolation(t *testing.T) {
	wantEPERM := seccompRetErrno | linuxErrnoEPERM
	arches := []struct {
		name      string
		auditArch uint32
		nrSocket  uint32
	}{
		{name: "amd64", auditArch: auditArchX8664, nrSocket: 41},
		{name: "arm64", auditArch: auditArchAarch64, nrSocket: 198},
	}

	for _, a := range arches {
		t.Run(a.name, func(t *testing.T) {
			denyNet, err := BuildSeccompBPF(a.name, false, false)
			if err != nil {
				t.Fatalf("BuildSeccompBPF 失败：%v", err)
			}
			if got := evalSeccompBPF(t, denyNet, a.auditArch, a.nrSocket, [6]uint64{uint64(linuxAFUnix)}); got != seccompRetAllow {
				t.Fatalf("AF_UNIX 必须放行，got=0x%x", got)
			}
			for _, domain := range []uint64{testAFInet, testAFInet6, testAFNetlink, (1 << 32) | uint64(linuxAFUnix)} {
				if got := evalSeccompBPF(t, denyNet, a.auditArch, a.nrSocket, [6]uint64{domain}); got != wantEPERM {
					t.Fatalf("断网模式下 socket(domain=0x%x) 期望 EPERM(0x%x)，got=0x%x", domain, wantEPERM, got)
				}
			}

			allowNet, err := BuildSeccompBPF(a.name, true, false)
			if err != nil {
				t.Fatalf("BuildSeccompBPF(allowNetwork=true) 失败：%v", err)
			}
			for _, domain := range []uint64{uint64(linuxAFUnix), testAFInet, testAFInet6} {
				if got := evalSeccompBPF(t, allowNet, a.auditArch, a.nrSocket, [6]uint64{domain}); got != seccompRetAllow {
					t.Fatalf("放网模式下 socket(domain=%d) 期望 ALLOW，got=0x%x", domain, got)
				}
			}
		})
	}
}

func TestBuildSeccompBPF_SubprocAndEscapeIsolation(t *testing.T) {
	wantEPERM := seccompRetErrno | linuxErrnoEPERM
	wantENOSYS := seccompRetErrno | linuxErrnoENOSYS

	arches := []struct {
		name      string
		auditArch uint32
		nrExecve  uint32
		nrClone   uint32
		nrClone3  uint32
		subprocNr []uint32
		escapeNr  []uint32
	}{
		{
			name:      "amd64",
			auditArch: auditArchX8664,
			nrExecve:  59,
			nrClone:   56,
			nrClone3:  435,
			subprocNr: []uint32{57, 58, 322}, // fork, vfork, execveat
			escapeNr:  []uint32{101, 165, 166, 272, 308, 161, 155},
		},
		{
			name:      "arm64",
			auditArch: auditArchAarch64,
			nrExecve:  221,
			nrClone:   220,
			nrClone3:  435,
			subprocNr: []uint32{281}, // execveat
			escapeNr:  []uint32{117, 40, 39, 97, 268, 51, 41},
		},
	}

	for _, a := range arches {
		t.Run(a.name, func(t *testing.T) {
			strict, err := BuildSeccompBPF(a.name, false, false)
			if err != nil {
				t.Fatalf("BuildSeccompBPF 失败：%v", err)
			}

			for _, nr := range a.subprocNr {
				if got := evalSeccompBPF(t, strict, a.auditArch, nr, [6]uint64{}); got != wantEPERM {
					t.Fatalf("禁子进程下 nr=%d 期望 EPERM(0x%x)，got=0x%x", nr, wantEPERM, got)
				}
			}
			for _, nr := range a.escapeNr {
				if got := evalSeccompBPF(t, strict, a.auditArch, nr, [6]uint64{}); got != wantEPERM {
					t.Fatalf("高危逃逸 nr=%d 期望 EPERM(0x%x)，got=0x%x", nr, wantEPERM, got)
				}
			}
			if got := evalSeccompBPF(t, strict, a.auditArch, a.nrClone, [6]uint64{testCloneSigchld}); got != wantEPERM {
				t.Fatalf("不带 CLONE_THREAD 的 clone 期望 EPERM，got=0x%x", got)
			}
			if got := evalSeccompBPF(t, strict, a.auditArch, a.nrClone, [6]uint64{testCloneThread}); got != seccompRetAllow {
				t.Fatalf("带 CLONE_THREAD 的线程 clone 必须放行，got=0x%x", got)
			}
			if got := evalSeccompBPF(t, strict, a.auditArch, a.nrClone3, [6]uint64{}); got != wantENOSYS {
				t.Fatalf("clone3 期望返回 ENOSYS(0x%x) 以兼容 glibc pthread 回退，got=0x%x", wantENOSYS, got)
			}
			if got := evalSeccompBPF(t, strict, a.auditArch, a.nrExecve, [6]uint64{}); got != seccompRetAllow {
				t.Fatalf("execve 必须放行以允许 bwrap 在挂载 seccomp 后启动目标进程，got=0x%x", got)
			}

			// allowSubprocs=true 时放行派生，但仍拦截 ptrace/mount 等高危系统调用。
			relaxed, err := BuildSeccompBPF(a.name, false, true)
			if err != nil {
				t.Fatalf("BuildSeccompBPF(allowSubprocs=true) 失败：%v", err)
			}
			for _, nr := range a.subprocNr {
				if got := evalSeccompBPF(t, relaxed, a.auditArch, nr, [6]uint64{}); got != seccompRetAllow {
					t.Fatalf("allowSubprocs=true 时 nr=%d 期望 ALLOW，got=0x%x", nr, got)
				}
			}
			if got := evalSeccompBPF(t, relaxed, a.auditArch, a.nrClone, [6]uint64{testCloneSigchld}); got != seccompRetAllow {
				t.Fatalf("allowSubprocs=true 时 clone 期望 ALLOW，got=0x%x", got)
			}
			for _, nr := range a.escapeNr {
				if got := evalSeccompBPF(t, relaxed, a.auditArch, nr, [6]uint64{}); got != wantEPERM {
					t.Fatalf("allowSubprocs=true 时高危逃逸 nr=%d 仍应返回 EPERM，got=0x%x", nr, got)
				}
			}
		})
	}
}

func TestBuildLinuxBwrapArgs_NodeAndNativeBin(t *testing.T) {
	stagedNode := "/var/lib/plume/staging/com.demo/g1/index.mjs"
	nodeBin := "/var/lib/plume/runtimes/node-22/bin/node"
	tempDir := "/tmp/plume-run-1"
	dataDir := "/var/lib/plume/plugin-data/com.demo"

	args := buildLinuxBwrapArgs(stagedNode, tempDir, nodeBin, dataDir, pluginapi.RuntimeNode, pluginhost.LaunchPolicy{
		MaxMemoryBytes: 384 * 1024 * 1024,
	})
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"--unshare-all",
		"--die-with-parent",
		"--seccomp 3",
		"--bind " + tempDir + " " + tempDir,
		"--bind " + dataDir + " " + dataDir,
		"--ro-bind " + nodeBin + " " + nodeBin,
		"--ro-bind " + filepath.Dir(stagedNode) + " " + filepath.Dir(stagedNode),
		"-- " + nodeBin + " --jitless --max-old-space-size=384 --no-addons --disallow-code-generation-from-strings " + stagedNode,
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("Linux Node bwrap 参数缺少 %q，完整参数=%q", want, joined)
		}
	}

	if got := resolveLinuxNodeMaxOldSpaceMB(0); got != 256 {
		t.Fatalf("默认内存上限期望 256MB，got=%d", got)
	}
	if got := resolveLinuxNodeMaxOldSpaceMB(16 * 1024 * 1024); got != 64 {
		t.Fatalf("下限钳位期望 64MB，got=%d", got)
	}
	if got := resolveLinuxNodeMaxOldSpaceMB(1024 * 1024 * 1024); got != 512 {
		t.Fatalf("上限钳位期望 512MB，got=%d", got)
	}

	binArgs := buildLinuxBwrapArgs("/var/lib/plume/staging/com.demo/g1/plugin", tempDir, "", dataDir, pluginapi.RuntimeNativeBin, pluginhost.LaunchPolicy{})
	binJoined := strings.Join(binArgs, " ")
	for _, want := range []string{
		"--seccomp 3",
		"--bind " + dataDir + " " + dataDir,
		"--ro-bind /var/lib/plume/staging/com.demo/g1/plugin /plugin-bin",
		"-- /plugin-bin",
	} {
		if !strings.Contains(binJoined, want) {
			t.Fatalf("Linux native-bin bwrap 参数缺少 %q，完整参数=%q", want, binJoined)
		}
	}

	bpf, err := BuildSeccompBPF("amd64", false, false)
	if err != nil {
		t.Fatalf("BuildSeccompBPF 失败：%v", err)
	}
	r, err := openSeccompPipe(bpf)
	if err != nil {
		t.Fatalf("openSeccompPipe 失败：%v", err)
	}
	defer func() { _ = r.Close() }()
	gotPipe, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("读取 seccomp 管道失败：%v", err)
	}
	if !bytes.Equal(gotPipe, bpf) {
		t.Fatalf("seccomp 管道读出内容与原字节码不一致：got=%d want=%d", len(gotPipe), len(bpf))
	}
}

func TestLinuxResourceEnvAndSandboxedCmdRlimit(t *testing.T) {
	customMem := int64(128 * 1024 * 1024)
	envCustom := appendLinuxResourceEnv([]string{"HOME=/tmp"}, pluginhost.LaunchPolicy{MaxMemoryBytes: customMem})
	if len(envCustom) != 2 || envCustom[1] != "GOMEMLIMIT=134217728B" {
		t.Fatalf("指定 MaxMemoryBytes 时 GOMEMLIMIT 注入不符：%v", envCustom)
	}
	envDefault := appendLinuxResourceEnv(nil, pluginhost.LaunchPolicy{})
	if len(envDefault) != 1 || envDefault[0] != "GOMEMLIMIT=536870912B" {
		t.Fatalf("默认 MaxMemoryBytes 时 GOMEMLIMIT 注入不符：%v", envDefault)
	}

	if got := resolveLinuxMaxOpenFiles(8); got < minLinuxMaxOpenFiles {
		t.Fatalf("MaxOpenFiles 下限钳位异常：got=%d", got)
	}
	if got := resolveLinuxDataLimitKiB(16 * 1024 * 1024); got == 0 {
		t.Fatal("RLIMIT_DATA KiB 计算不应为 0")
	}

	bwrapArgs := buildLinuxBwrapArgs("/var/lib/plume/staging/p", "/tmp/p", "", "", pluginapi.RuntimeNativeBin, pluginhost.LaunchPolicy{})
	cmd := buildLinuxSandboxedCmd("/usr/bin/bwrap", bwrapArgs, pluginhost.LaunchPolicy{
		MaxMemoryBytes: customMem,
		MaxOpenFiles:   96,
	})
	joined := strings.Join(cmd.Args, " ")
	for _, want := range []string{"ulimit -n 96", "ulimit -d ", `exec "$@"`, "-- /usr/bin/bwrap", "--seccomp 3", "-- /plugin-bin"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("Linux bwrap 启动命令缺少 %q：%v", want, cmd.Args)
		}
	}
}
