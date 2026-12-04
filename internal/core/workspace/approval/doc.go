// Package approval 实现 Plume 统一权限审批规则引擎：
// 包含三档权限矩阵（ask / auto / full）、多方言（POSIX + PowerShell）命令拆解与包装器递归展开、
// Bash/PowerShell 双语法高危规则、写目标解析、权威只读命令判定以及按提出方隔离的授权主题计算。
package approval

import (
	"os"
	"path/filepath"
	"strings"

	"plume/internal/core/workspace"
)

// PermissionMode 控制工具与命令沙箱的审批档位。
type PermissionMode string

const (
	PermissionAsk  PermissionMode = "ask"
	PermissionAuto PermissionMode = "auto"
	PermissionFull PermissionMode = "full"
)

// SandboxMode 映射命令执行要套用的文件系统沙箱档位（避免 approval 反向依赖 sandbox）。
type SandboxMode string

const (
	SandboxReadOnly       SandboxMode = "read-only"
	SandboxWorkspaceWrite SandboxMode = "workspace-write"
	SandboxFullAccess     SandboxMode = "danger-full-access"
)

// Dialect 指定 Shell 词法拆解使用的语法方言。
type Dialect string

const (
	DialectPOSIX      Dialect = "posix"
	DialectPowerShell Dialect = "powershell"
)

// NormalizeMode 将未知权限档回落到默认档「帮我批准」。
func NormalizeMode(mode PermissionMode) PermissionMode {
	switch mode {
	case PermissionAsk, PermissionAuto, PermissionFull:
		return mode
	default:
		return PermissionAuto
	}
}

// CommandRisk 描述对一条 shell 命令的综合风险判定。
type CommandRisk struct {
	Risky        bool
	Reason       string
	MustAskHuman bool // 命中密钥、写 Plume 数据目录或提权时，连完全访问模式也必须人工确认
	AllowAlways  bool
}

// FileDecision 描述一次文件读/写操作在特定权限档与只读态下的统一裁决。
type FileDecision struct {
	Path         string
	NeedAsk      bool
	Denied       bool // 计划模式强制只读拒写或工作区内软链写逃逸时为 true
	DenyMessage  string
	Reason       string
	MustAskHuman bool
	AllowAlways  bool
	Subject      string
	Plugin       string // 空表示 Plume 核心命名空间，非空表示插件提出方
}

// BashDecision 描述一次 bash 命令在特定权限档、计划只读态与提权参数下的统一裁决。
type BashDecision struct {
	Sandbox      SandboxMode
	NeedAsk      bool
	Denied       bool
	DenyMessage  string
	Reason       string
	MustAskHuman bool
	AllowAlways  bool
	Subject      string
	Plugin       string
	Risk         CommandRisk
}

// ReadGrantRoot 为工作区外只读「以后不再问」收敛授权目录：
// 从文件所在目录向上最多 40 步寻找 .git 仓库根，绝不扩大到用户主目录或文件系统根目录。
func ReadGrantRoot(targetPath string) string {
	abs := workspace.Canonical(targetPath)
	if abs == "" {
		return ""
	}
	dir := abs
	if info, err := os.Stat(abs); err != nil || !info.IsDir() {
		dir = filepath.Dir(abs)
	}
	homeDir, _ := os.UserHomeDir()
	homeCanon := ""
	if homeDir != "" {
		homeCanon = workspace.Canonical(homeDir)
	}
	isForbiddenRoot := func(p string) bool {
		c := workspace.Canonical(p)
		if c == "" || filepath.Dir(c) == c {
			return true
		}
		if homeCanon != "" && strings.EqualFold(c, homeCanon) {
			return true
		}
		return false
	}

	cur := dir
	for step := 0; step < 40; step++ {
		if isForbiddenRoot(cur) {
			break
		}
		if _, err := os.Stat(filepath.Join(cur, ".git")); err == nil {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	if isForbiddenRoot(dir) {
		return ""
	}
	return dir
}
