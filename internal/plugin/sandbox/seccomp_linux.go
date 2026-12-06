//go:build linux

// seccomp_linux.go 使用纯 Go（零 cgo）与标准库 encoding/binary 手工构造经典 Linux seccomp-bpf（sock_filter）字节码，
// 经 bubblewrap (--seccomp <fd>) 在进入目标插件进程前注入内核，强制拦截子进程派生、非 AF_UNIX 套接字与逃逸类系统调用。
package sandbox

import (
	"encoding/binary"
	"fmt"
)

const (
	// 经典 BPF 指令操作码（<linux/bpf_common.h>）。
	bpfLdWAbs   uint16 = 0x20 // BPF_LD | BPF_W | BPF_ABS
	bpfJmpJeqK  uint16 = 0x15 // BPF_JMP | BPF_JEQ | BPF_K
	bpfJmpJsetK uint16 = 0x45 // BPF_JMP | BPF_JSET | BPF_K
	bpfRetK     uint16 = 0x06 // BPF_RET | BPF_K

	// struct seccomp_data 字段字节偏移（小端 64 位架构 x86_64 / aarch64 一致）。
	seccompOffsetNr       uint32 = 0
	seccompOffsetArch     uint32 = 4
	seccompOffsetArg0Low  uint32 = 16
	seccompOffsetArg0High uint32 = 20

	// Linux audit 架构标识（<linux/audit.h> & <linux/elf-em.h>）。
	auditArchX8664   uint32 = 0xC000003E // EM_X86_64 (62)  | __AUDIT_ARCH_64BIT | __AUDIT_ARCH_LE
	auditArchAarch64 uint32 = 0xC00000B7 // EM_AARCH64 (183) | __AUDIT_ARCH_64BIT | __AUDIT_ARCH_LE

	// seccomp 动作返回值（<linux/seccomp.h>）。
	seccompRetKillProcess uint32 = 0x80000000
	seccompRetErrno       uint32 = 0x00050000
	seccompRetAllow       uint32 = 0x7FFF0000

	// Linux x86_64 / arm64 通用常量。
	linuxErrnoEPERM  uint32 = 1          // EPERM
	linuxErrnoENOSYS uint32 = 38         // ENOSYS
	linuxAFUnix      uint32 = 1          // AF_UNIX
	linuxCloneThread uint32 = 0x00010000 // CLONE_THREAD

	bpfInsnBytes = 8
	bpfMaxInsns  = 4096
)

type seccompArchSpec struct {
	auditArch     uint32
	nrSocket      uint32
	nrClone       uint32
	nrClone3      uint32
	denyAlways    []uint32
	denyNoSubproc []uint32
}

var seccompArchSpecs = map[string]seccompArchSpec{
	"amd64": {
		auditArch: auditArchX8664,
		nrSocket:  41,  // SYS_SOCKET
		nrClone:   56,  // SYS_CLONE
		nrClone3:  435, // SYS_CLONE3
		denyAlways: []uint32{
			101, // SYS_PTRACE
			165, // SYS_MOUNT
			166, // SYS_UMOUNT2
			272, // SYS_UNSHARE
			308, // SYS_SETNS
			161, // SYS_CHROOT
			155, // SYS_PIVOT_ROOT
		},
		denyNoSubproc: []uint32{
			57,  // SYS_FORK
			58,  // SYS_VFORK
			322, // SYS_EXECVEAT
		},
	},
	"arm64": {
		auditArch: auditArchAarch64,
		nrSocket:  198, // SYS_SOCKET
		nrClone:   220, // SYS_CLONE
		nrClone3:  435, // SYS_CLONE3
		denyAlways: []uint32{
			117, // SYS_PTRACE
			40,  // SYS_MOUNT
			39,  // SYS_UMOUNT2
			97,  // SYS_UNSHARE
			268, // SYS_SETNS
			51,  // SYS_CHROOT
			41,  // SYS_PIVOT_ROOT
		},
		// arm64 asm-generic ABI 无独立 fork/vfork 系统调用号，进程派生经 clone/clone3 与 execveat 完成。
		denyNoSubproc: []uint32{
			281, // SYS_EXECVEAT
		},
	},
}

type bpfInsn struct {
	code uint16
	jt   uint8
	jf   uint8
	k    uint32
}

type bpfJumpPatch struct {
	idx    int
	onTrue bool
	label  string
}

type bpfProgram struct {
	insns   []bpfInsn
	labels  map[string]int
	patches []bpfJumpPatch
}

func newBPFProgram() *bpfProgram {
	return &bpfProgram{
		insns:  make([]bpfInsn, 0, 36),
		labels: make(map[string]int, 4),
	}
}

func (p *bpfProgram) emit(code uint16, jt, jf uint8, k uint32) int {
	idx := len(p.insns)
	p.insns = append(p.insns, bpfInsn{code: code, jt: jt, jf: jf, k: k})
	return idx
}

func (p *bpfProgram) emitJeqToLabel(k uint32, label string) {
	idx := p.emit(bpfJmpJeqK, 0, 0, k)
	p.patches = append(p.patches, bpfJumpPatch{idx: idx, onTrue: true, label: label})
}

func (p *bpfProgram) mark(label string) {
	p.labels[label] = len(p.insns)
}

func (p *bpfProgram) encode() ([]byte, error) {
	if len(p.insns) == 0 || len(p.insns) > bpfMaxInsns {
		return nil, fmt.Errorf("seccomp BPF instruction count out of range: %d", len(p.insns))
	}
	for _, patch := range p.patches {
		target, ok := p.labels[patch.label]
		if !ok {
			return nil, fmt.Errorf("seccomp BPF missing label %q", patch.label)
		}
		delta := target - (patch.idx + 1)
		if delta < 0 || delta > 255 {
			return nil, fmt.Errorf("seccomp BPF jump offset out of range for %q: %d", patch.label, delta)
		}
		if patch.onTrue {
			p.insns[patch.idx].jt = uint8(delta)
		} else {
			p.insns[patch.idx].jf = uint8(delta)
		}
	}

	out := make([]byte, len(p.insns)*bpfInsnBytes)
	for i, insn := range p.insns {
		off := i * bpfInsnBytes
		binary.LittleEndian.PutUint16(out[off:], insn.code)
		out[off+2] = insn.jt
		out[off+3] = insn.jf
		binary.LittleEndian.PutUint32(out[off+4:], insn.k)
	}
	return out, nil
}

// BuildSeccompBPF 为指定目标架构（"amd64" 或 "arm64"）生成小端经典 Linux seccomp-bpf 原始字节码（每指令 8 字节）。
//
// 内核与 bubblewrap 关键不变量：
//  1. bwrap 在加载 --seccomp <fd> 过滤器之后才执行最后一次 execve 启动目标二进制（或托管 Node），
//     因此本过滤器不得拦截 execve，否则 bwrap 自身启动目标进程即会因 EPERM 必然失败；
//     进程隔离由拦截 fork/vfork/execveat/clone(无 CLONE_THREAD)/clone3 与 bwrap 最小只读根目录共同保证。
//  2. 对 clone3 返回 ENOSYS 而非 EPERM：glibc 2.34+ 的 pthread_create 优先调用 clone3，收到 ENOSYS 后会透明回退至
//     带 CLONE_THREAD 标志的 clone（被本过滤器放行），从而兼容 Go runtime 多 OS 线程与 Node libuv/V8 线程池，
//     同时彻底阻断通过 clone3 派生独立子进程。
func BuildSeccompBPF(arch string, allowNetwork, allowSubprocs bool) ([]byte, error) {
	spec, ok := seccompArchSpecs[arch]
	if !ok {
		return nil, fmt.Errorf("unsupported Linux seccomp architecture: %q", arch)
	}

	prog := newBPFProgram()

	// 1. 强校验 seccomp_data.arch，防跨 ABI（如 x86 32-bit 兼容层）绕过系统调用号表。
	prog.emit(bpfLdWAbs, 0, 0, seccompOffsetArch)
	prog.emit(bpfJmpJeqK, 1, 0, spec.auditArch)
	prog.emit(bpfRetK, 0, 0, seccompRetKillProcess)

	// 2. 加载 seccomp_data.nr，后续各检查分支若未命中均保持累加器 A 仍为 nr。
	prog.emit(bpfLdWAbs, 0, 0, seccompOffsetNr)

	// 3. 始终拒绝高危逃逸/调试/挂载类系统调用（返回 EPERM）。
	for _, nr := range spec.denyAlways {
		prog.emitJeqToLabel(nr, "ret_eperm")
	}

	// 4. 禁止派生子进程：阻断 fork/vfork/execveat、clone3(ENOSYS) 与不带 CLONE_THREAD 的 clone。
	if !allowSubprocs {
		for _, nr := range spec.denyNoSubproc {
			prog.emitJeqToLabel(nr, "ret_eperm")
		}
		prog.emitJeqToLabel(spec.nrClone3, "ret_enosys")

		// clone(flags, ...): 仅当 flags 含 CLONE_THREAD 时放行线程创建，否则返回 EPERM。
		prog.emit(bpfJmpJeqK, 0, 4, spec.nrClone)
		prog.emit(bpfLdWAbs, 0, 0, seccompOffsetArg0Low)
		prog.emit(bpfJmpJsetK, 0, 1, linuxCloneThread)
		prog.emit(bpfRetK, 0, 0, seccompRetAllow)
		prog.emit(bpfRetK, 0, 0, seccompRetErrno|linuxErrnoEPERM)
	}

	// 5. 禁止网络：拦截 socket(domain, ...)，仅放行 domain == AF_UNIX（高 32 位为 0 且低 32 位为 1）。
	if !allowNetwork {
		prog.emit(bpfJmpJeqK, 0, 6, spec.nrSocket)
		prog.emit(bpfLdWAbs, 0, 0, seccompOffsetArg0High)
		prog.emit(bpfJmpJeqK, 0, 3, 0)
		prog.emit(bpfLdWAbs, 0, 0, seccompOffsetArg0Low)
		prog.emit(bpfJmpJeqK, 0, 1, linuxAFUnix)
		prog.emit(bpfRetK, 0, 0, seccompRetAllow)
		prog.emit(bpfRetK, 0, 0, seccompRetErrno|linuxErrnoEPERM)
	}

	// 6. 公共返回尾块（所有未命中上述拒绝规则的系统调用默认放行）。
	prog.mark("ret_allow")
	prog.emit(bpfRetK, 0, 0, seccompRetAllow)
	prog.mark("ret_eperm")
	prog.emit(bpfRetK, 0, 0, seccompRetErrno|linuxErrnoEPERM)
	if !allowSubprocs {
		prog.mark("ret_enosys")
		prog.emit(bpfRetK, 0, 0, seccompRetErrno|linuxErrnoENOSYS)
	}

	return prog.encode()
}
