// matrix.go 实现三档权限矩阵（ask / auto / bypass）与计划模式只读约束下的统一读、写、命令审批裁决。
package approval

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"plume/internal/core/workspace"
	"plume/internal/infra/locales"
)

var (
	// osWriteSandboxEnforced 判断当前是否由操作系统内核强制拦截工作区外写入（测试可替换）。
	osWriteSandboxEnforced = workspace.OSWriteSandboxAvailable
	// osSandboxMissing 判断本机本该有系统沙箱却用不了（Linux 没装 bubblewrap 或系统不许它运行；测试可替换）。
	osSandboxMissing = func() bool { return runtime.GOOS == "linux" && !workspace.OSWriteSandboxAvailable() }
)

const (
	// PluginCore 为空字符串，表示 Plume 核心命名空间（如只读路径按 .git 根授权）。
	PluginCore = ""
	// PluginTools 表示内置工具提出方命名空间，与外部插件及核心严格隔离。
	PluginTools = "plume.tools"
)

// SandboxMode 映射命令执行要套用的文件系统沙箱档位（避免 approval 反向依赖 sandbox）。
type SandboxMode string

// SandboxReadOnly、SandboxWorkspaceWrite 与 SandboxFullAccess 定义命令执行沙箱的写盘边界等级。
const (
	SandboxReadOnly       SandboxMode = "read-only"
	SandboxWorkspaceWrite SandboxMode = "workspace-write"
	SandboxFullAccess     SandboxMode = "danger-full-access"
)

// Dialect 指定 Shell 词法拆解使用的语法方言。
type Dialect string

// DialectPOSIX 与 DialectPowerShell 标识命令词法解析所用的 Shell 方言。
const (
	DialectPOSIX      Dialect = "posix"
	DialectPowerShell Dialect = "powershell"
)

// CommandRisk 描述对一条 shell 命令的综合风险判定。
type CommandRisk struct {
	Risky           bool
	Reason          string
	MustAskHuman    bool // ask/auto 下的敏感高危项：Hook 与会话/永久授权不可跳过（MaxGrant = GrantOnce）
	BypassNonExempt bool // 完全访问（bypass）下唯一不豁免的自保护红线：写 Plume DataDir 或写 .plume/config.json
	AllowAlways     bool
	Subject         string // 可选稳定授权主体（非硬红线但需按目录/动作记忆授权时由风控填充）
}

// FileDecision 描述一次文件读/写操作在特定权限档与只读态下的统一裁决。
type FileDecision struct {
	Path            string
	NeedAsk         bool
	Denied          bool // 仅限硬拒绝：计划只读写、工作区软链写逃逸
	DenyMessage     string
	Reason          string
	MustAskHuman    bool // ask/auto 下的敏感高危项：Hook 与会话/永久授权不可跳过（MaxGrant = GrantOnce）
	BypassNonExempt bool // 完全访问（bypass）下唯一不豁免的自保护红线：写 Plume DataDir 配置/核心库或写 .plume/config.json
	IsEscalation    bool
	MaxGrant        GrantScope
	Subject         string // "read:<git-root>" | "write:<canonical-parent-dir>"
	Plugin          string // 空表示 Plume 核心命名空间，非空表示插件提出方
}

// BashDecision 描述一次 bash 命令在特定权限档、计划只读态与提权参数下的统一裁决。
type BashDecision struct {
	Sandbox         SandboxMode
	NeedAsk         bool
	Denied          bool
	DenyMessage     string
	Reason          string
	MustAskHuman    bool
	BypassNonExempt bool // 命令触及写 Plume DataDir 配置/核心库或写 .plume/config.json 时置 true
	IsEscalation    bool
	MaxGrant        GrantScope
	Subject         string // "bash:<canonical-cwd>:<normalized-exact-command>"
	Plugin          string
	Risk            CommandRisk
	// NoOSSandbox 表示询问的唯一原因是本机没有系统沙箱、命令会运行项目里的脚本；由外部引擎在它自己的沙箱里执行时可以不问。
	NoOSSandbox bool
}

// EvaluateRead 按三档权限矩阵裁决文件/目录读取请求：
// - 命中 AllowedPaths / ScratchDirs / 工作区 / ExtraRoots / 系统只读目录：直接放行；
// - 「完全访问」(bypass)：读写宿主机文件、密钥、.env 与 DataDir 读均直通放行；
// - 「帮我批准」(auto)：工作区外普通非密钥、.ssh 元数据与托管媒体直通；密钥与 DataDir 置 NeedAsk + MustAskHuman；
// - 「请求批准」(ask)：工作区外普通存在路径询问并按 ReadGrantRoot（.git 根）授权，密钥与 DataDir 置 MustAskHuman + GrantOnce。
func EvaluateRead(scope workspace.Scope, rawPath string, perm PermissionMode) FileDecision {
	perm = NormalizeMode(perm)
	dec := workspace.CheckRead(scope, rawPath)
	out := FileDecision{
		Path:         dec.Path,
		Reason:       dec.Reason,
		MustAskHuman: dec.MustAskHuman,
		Plugin:       PluginCore,
	}
	if dec.Verdict == workspace.VerdictAllow {
		return out
	}

	switch perm {
	case PermissionBypass:
		out.MustAskHuman = false
		return out
	case PermissionAuto:
		if (!dec.IsSecret && !dec.IsDataDir && !dec.MustAskHuman) ||
			(dec.IsSSHMeta && !dec.IsDataDir) ||
			(!dec.IsSecret && inManagedMedia(scope, dec.Path)) {
			out.MustAskHuman = false
			return out
		}
		out.NeedAsk = true
		out.MustAskHuman = true
		out.MaxGrant = GrantOnce
		return out
	default: // PermissionAsk
		out.NeedAsk = true
		if dec.IsSecret || dec.IsDataDir || dec.MustAskHuman {
			out.MustAskHuman = true
			out.MaxGrant = GrantOnce
			return out
		}
		// 工作区外不存在的文件无需弹卡（交由具体工具返回文件不存在错）。
		if _, err := os.Stat(dec.Path); err != nil {
			out.NeedAsk = false
			return out
		}
		if root := ReadGrantRoot(dec.Path); root != "" {
			out.MaxGrant = GrantAlways
			out.Subject = "read:" + root
		} else {
			out.MaxGrant = GrantOnce
		}
		return out
	}
}

// inManagedMedia 判断路径是否在 <dataDir>/media 里：托管截图和媒体缓存，没有密钥和配置。
func inManagedMedia(scope workspace.Scope, path string) bool {
	if scope.DataDir == "" || path == "" {
		return false
	}
	return workspace.WithinOrIs(filepath.Join(workspace.Canonical(scope.DataDir), "media"), workspace.Canonical(path))
}

// EvaluateWrite 按三档权限矩阵与计划只读模式裁决文件写入/修改请求：
// - readOnly=true（计划/策略只读）：强制硬拒绝一切写文件；
// - 工作区内软链写逃逸：全档位（含 bypass）一律硬拒绝，要求使用目标真实路径；
// - 自保护红线（.plume/config.json 先于 ScratchDirs、非临时 DataDir）：全档位（含 bypass）置 BypassNonExempt + MustAskHuman + GrantOnce；
// - 临时目录（含拍档自有目录普通文件）：三档直通；
// - 「完全访问」(bypass)：其余工作区内外与宿主机文件全部直通；
// - 「帮我批准」(auto)：工作区内普通写直通；工作区外写、.mcp.json、密钥、Shell 启动与敏感路径置 NeedAsk；
// - 「请求批准」(ask)：一律询问，普通目录按直接父目录精确键 write:<canonical-parent-dir> 授权。
func EvaluateWrite(scope workspace.Scope, rawPath string, perm PermissionMode, readOnly bool) FileDecision {
	perm = NormalizeMode(perm)
	dec := workspace.CheckWrite(scope, rawPath)
	if readOnly {
		return FileDecision{
			Path:        dec.Path,
			Denied:      true,
			DenyMessage: locales.PlanModeReadOnlyWriteDenied(),
		}
	}
	if dec.SymlinkEscape {
		return FileDecision{
			Path:        dec.Path,
			Denied:      true,
			DenyMessage: locales.WorkspaceSymlinkWriteEscape(dec.Path),
		}
	}
	out := FileDecision{
		Path:            dec.Path,
		Reason:          dec.Reason,
		MustAskHuman:    dec.MustAskHuman,
		BypassNonExempt: dec.BypassNonExempt,
		Plugin:          PluginTools,
	}
	if dec.BypassNonExempt {
		out.NeedAsk = true
		out.MustAskHuman = true
		out.BypassNonExempt = true
		out.MaxGrant = GrantOnce
		return out
	}
	if dec.Verdict == workspace.VerdictAllow && workspace.IsScratchPath(scope.ScratchDirs, dec.Path) {
		out.MustAskHuman = false
		return out
	}

	switch perm {
	case PermissionBypass:
		out.MustAskHuman = false
		return out
	case PermissionAuto:
		if dec.Verdict == workspace.VerdictAllow {
			out.MustAskHuman = false
			return out
		}
		out.NeedAsk = true
		if dec.MustAskHuman || dec.IsDataDir || dec.IsSecret || dec.IsSensitiveWrite {
			out.MaxGrant = GrantOnce
			return out
		}
		assignWriteGrant(&out, scope, dec)
		return out
	default: // PermissionAsk
		out.NeedAsk = true
		if out.Reason == "" {
			out.Reason = locales.ToolAskWriteReasonModeAsk()
		}
		if dec.MustAskHuman || dec.IsDataDir || dec.IsSecret || dec.IsSensitiveWrite || !dec.AllowAlways {
			out.MaxGrant = GrantOnce
			return out
		}
		assignWriteGrant(&out, scope, dec)
		return out
	}
}

func assignWriteGrant(out *FileDecision, scope workspace.Scope, dec workspace.Decision) {
	if !dec.AllowAlways || dec.MustAskHuman {
		out.MaxGrant = GrantOnce
		return
	}
	if subj := WriteGrantSubject(scope, dec.Path); subj != "" {
		out.Subject = subj
		out.MaxGrant = GrantAlways
		return
	}
	out.MaxGrant = GrantOnce
}

// EvaluateBash 按三档权限矩阵与计划只读模式裁决 shell 命令执行：
// - readOnly=true：强制 read-only 沙箱，硬拒绝 escalate 与非只读命令；
// - 「完全访问」(bypass)：无沙箱直通，仅写/改 Plume DataDir 或 .plume/config.json 置 BypassNonExempt + NeedAsk；
// - 「帮我批准」(auto)：workspace-write 沙箱，高危/敏感操作与离开沙箱置 NeedAsk（无人值守由闸门拦截）；
// - 「请求批准」(ask)：read-only 沙箱，非只读/风险/读越界/提权一律 NeedAsk，精确命令键为 bash:<canonical-cwd>:<normalized-exact-command>。
func EvaluateBash(scope workspace.Scope, command string, perm PermissionMode, readOnly bool, escalate bool, escalateReason string) BashDecision {
	perm = NormalizeMode(perm)
	risk := AssessCommand(command, scope, perm)

	if readOnly {
		return evaluateReadOnlyBash(scope, command, perm, escalate, risk)
	}

	out := BashDecision{
		Risk:            risk,
		Reason:          risk.Reason,
		BypassNonExempt: risk.BypassNonExempt,
		Plugin:          PluginTools,
	}

	if perm == PermissionBypass {
		out.Sandbox = SandboxFullAccess
		if risk.BypassNonExempt {
			out.NeedAsk = true
			out.MustAskHuman = true
			out.BypassNonExempt = true
			out.MaxGrant = GrantOnce
			if escalate {
				out.IsEscalation = true
				out.Reason = mergeEscalateReason(risk.Reason, escalateReason)
			}
		}
		return out
	}

	readDecision := AuthorizeCommandReads(scope, command, perm)

	if escalate {
		return evaluateEscalatedBash(out, scope, command, perm, risk, readDecision, escalateReason)
	}

	switch perm {
	case PermissionAsk:
		out.Sandbox = SandboxReadOnly
		switch {
		case risk.BypassNonExempt:
			out.NeedAsk = true
			out.MustAskHuman = true
			out.BypassNonExempt = true
			out.MaxGrant = GrantOnce
		case risk.MustAskHuman:
			out.NeedAsk = true
			out.MustAskHuman = true
			out.MaxGrant = GrantOnce
		case readDecision.NeedAsk:
			applyReadDecisionToBash(&out, readDecision)
		case !IsReadOnlyCommand(command) || risk.Risky:
			out.NeedAsk = true
			if out.Reason == "" {
				out.Reason = locales.ToolAskBashReasonModeAsk()
			}
			assignBashGrant(&out, scope, command, risk)
		}
	default: // PermissionAuto
		out.Sandbox = SandboxWorkspaceWrite
		switch {
		case risk.BypassNonExempt:
			out.NeedAsk = true
			out.MustAskHuman = true
			out.BypassNonExempt = true
			out.MaxGrant = GrantOnce
		case risk.MustAskHuman:
			out.NeedAsk = true
			out.MustAskHuman = true
			out.MaxGrant = GrantOnce
		case risk.Risky:
			out.NeedAsk = true
			assignBashGrant(&out, scope, command, risk)
		case readDecision.NeedAsk || readDecision.Denied:
			applyReadDecisionToBash(&out, readDecision)
		case !osWriteSandboxEnforced() && CommandWritesOutsideWorkspace(command, scope):
			// Windows 等无内核写沙箱平台在 auto 档须由应用层拦截明确指向工作区外的写目标。
			out.NeedAsk = true
			out.Reason = locales.WorkspaceWriteOutside()
			assignBashGrant(&out, scope, command, risk)
		case projectCodeUnsandboxed(command, scope):
			askBeforeProjectCode(&out, scope, command, risk)
		}
		if osSandboxMissing() {
			runWithoutOSSandbox(&out, scope, command, risk)
		}
	}
	return out
}

// runWithoutOSSandbox 处理「帮我批准」下系统沙箱用不了的 Linux：命令只能以用户权限直接运行，所以除只读命令外逐条询问。
func runWithoutOSSandbox(out *BashDecision, scope workspace.Scope, command string, risk CommandRisk) {
	out.Sandbox = SandboxFullAccess
	switch {
	case !out.NeedAsk && !IsReadOnlyCommand(command):
		out.NeedAsk = true
		out.Reason = locales.ToolAskBashReasonNoSandbox()
		assignEscalationGrant(out, scope, command, risk)
	case strings.HasPrefix(out.Subject, bashGrantPrefix):
		assignEscalationGrant(out, scope, command, risk)
	}
}

// projectCodeUnsandboxed 判断命令会不会在没有系统沙箱的 Windows 上运行工作区里的脚本；缺沙箱的 Linux 由 runWithoutOSSandbox 逐条询问。
func projectCodeUnsandboxed(command string, scope workspace.Scope) bool {
	return !osWriteSandboxEnforced() && !osSandboxMissing() && runsProjectCode(command, scope)
}

// askBeforeProjectCode 在运行项目脚本前先问一次；授权和「离开沙箱」记在同一类里，因为两者都是以用户的全部权限运行。
func askBeforeProjectCode(out *BashDecision, scope workspace.Scope, command string, risk CommandRisk) {
	out.NeedAsk = true
	out.NoOSSandbox = true
	out.Reason = locales.ToolAskBashReasonProjectCode()
	assignEscalationGrant(out, scope, command, risk)
	if out.Subject == "" && !risk.Risky && isShellScriptFileCommand(command) {
		// bash build.sh 和 python build.py 一样只认准一个文件，通用规则不许记住 bash 是因为它还能带 -c。
		if rest, ok := strings.CutPrefix(BashGrantSubject(scope.CWD, command), bashGrantPrefix); ok {
			out.MaxGrant, out.Subject = GrantAlways, EscalatedBashGrantPrefix+rest
		}
	}
}

func evaluateReadOnlyBash(scope workspace.Scope, command string, perm PermissionMode, escalate bool, risk CommandRisk) BashDecision {
	if escalate {
		return BashDecision{
			Sandbox:     SandboxReadOnly,
			Denied:      true,
			DenyMessage: locales.PlanModeReadOnlyEscalateDenied(),
			Risk:        risk,
		}
	}
	if !IsReadOnlyCommand(command) {
		return BashDecision{
			Sandbox:     SandboxReadOnly,
			Denied:      true,
			DenyMessage: locales.PlanModeReadOnlyBashDenied(),
			Risk:        risk,
		}
	}
	if risk.BypassNonExempt {
		return BashDecision{
			Sandbox:         SandboxReadOnly,
			NeedAsk:         true,
			Reason:          risk.Reason,
			MustAskHuman:    true,
			BypassNonExempt: true,
			MaxGrant:        GrantOnce,
			Plugin:          PluginTools,
			Risk:            risk,
		}
	}
	if risk.MustAskHuman && perm != PermissionBypass {
		return BashDecision{
			Sandbox:      SandboxReadOnly,
			NeedAsk:      true,
			Reason:       risk.Reason,
			MustAskHuman: true,
			MaxGrant:     GrantOnce,
			Plugin:       PluginTools,
			Risk:         risk,
		}
	}
	if readDec := AuthorizeCommandReads(scope, command, perm); readDec.NeedAsk || readDec.Denied {
		out := BashDecision{Sandbox: SandboxReadOnly, Risk: risk}
		applyReadDecisionToBash(&out, readDec)
		return out
	}
	return BashDecision{Sandbox: SandboxReadOnly, Risk: risk}
}

func evaluateEscalatedBash(
	out BashDecision,
	scope workspace.Scope,
	command string,
	perm PermissionMode,
	risk CommandRisk,
	readDecision FileDecision,
	escalateReason string,
) BashDecision {
	out.Sandbox = SandboxFullAccess
	if perm == PermissionAuto {
		switch {
		case risk.BypassNonExempt:
			out.BypassNonExempt = true
			out.Reason = mergeEscalateReason(risk.Reason, escalateReason)
		case risk.MustAskHuman:
			out.Reason = mergeEscalateReason(risk.Reason, escalateReason)
		case risk.Risky:
			out.Reason = mergeEscalateReason(risk.Reason, escalateReason)
			if risk.AllowAlways && CanAllowAlwaysCommand(command) {
				// 允许精确命令记忆的远程包即时执行等风险命令在 auto 提权时仅提示确认，开放本对话/永久精确命令授权。
				out.NeedAsk = true
				assignEscalationGrant(&out, scope, command, risk)
				return out
			}
		case readDecision.NeedAsk || readDecision.Denied:
			out.Reason = mergeEscalateReason(readDecision.Reason, escalateReason)
		case !osWriteSandboxEnforced() && CommandWritesOutsideWorkspace(command, scope):
			out.Reason = mergeEscalateReason(locales.WorkspaceWriteOutside(), escalateReason)
		case projectCodeUnsandboxed(command, scope):
			askBeforeProjectCode(&out, scope, command, risk)
			return out
		case !osWriteSandboxEnforced() && !osSandboxMissing():
			// Windows 没有系统沙箱，提权不改变实际权限，多问一次没有意义。
			return out
		case IsReadOnlyCommand(command):
			// 只看不改的命令在不在沙箱里都一样。
			return out
		default:
			// 任意脚本都不会被识别成有风险，所以离开沙箱本身就要先问；记住后同一条命令不再打扰。
			out.NeedAsk = true
			out.Reason = mergeEscalateReason("", escalateReason)
			assignEscalationGrant(&out, scope, command, risk)
			return out
		}
		out.NeedAsk = true
		out.MustAskHuman = true
		out.IsEscalation = true
		out.MaxGrant = GrantOnce
		return out
	}
	// PermissionAsk 下所有提权均强制人审且仅限本次。
	out.NeedAsk = true
	out.MustAskHuman = true
	out.BypassNonExempt = risk.BypassNonExempt
	out.IsEscalation = true
	out.MaxGrant = GrantOnce
	if risk.Reason == "" && readDecision.NeedAsk {
		out.Reason = mergeEscalateReason(readDecision.Reason, escalateReason)
	} else {
		out.Reason = mergeEscalateReason(risk.Reason, escalateReason)
	}
	return out
}

func applyReadDecisionToBash(out *BashDecision, readDec FileDecision) {
	out.NeedAsk = true
	out.Reason = readDec.Reason
	out.MustAskHuman = readDec.MustAskHuman
	out.BypassNonExempt = out.BypassNonExempt || readDec.BypassNonExempt
	out.MaxGrant = readDec.MaxGrant
	out.Subject = readDec.Subject
	out.Plugin = readDec.Plugin
}

func assignBashGrant(out *BashDecision, scope workspace.Scope, command string, risk CommandRisk) {
	if risk.BypassNonExempt || risk.MustAskHuman {
		out.MaxGrant = GrantOnce
		out.Subject = ""
		return
	}
	if risk.Risky {
		if !risk.AllowAlways {
			out.MaxGrant = GrantOnce
			out.Subject = ""
			return
		}
		if risk.Subject != "" {
			out.Subject = risk.Subject
			out.MaxGrant = GrantAlways
			return
		}
	}
	if !CanAllowAlwaysCommand(command) {
		out.MaxGrant = GrantOnce
		out.Subject = ""
		return
	}
	if subj := BashGrantSubject(scope.CWD, command); subj != "" {
		out.Subject = subj
		out.MaxGrant = GrantAlways
		return
	}
	out.MaxGrant = GrantOnce
	out.Subject = ""
}

// assignEscalationGrant 为离开沙箱的命令分配可记住的授权，主体与普通运行分开，避免沙箱内的授权顺带放开沙箱。
func assignEscalationGrant(out *BashDecision, scope workspace.Scope, command string, risk CommandRisk) {
	assignBashGrant(out, scope, command, risk)
	if rest, ok := strings.CutPrefix(out.Subject, bashGrantPrefix); ok {
		out.Subject = EscalatedBashGrantPrefix + rest
	}
}

// BlockedReason 返回自动拦下的原因；没有具体原因时用通用说法。
func BlockedReason(reason string) string {
	if r := strings.TrimSpace(reason); r != "" {
		return r
	}
	return locales.ToolBlockedDefaultReason()
}

// BlockedMessage 是无人值守自动拦下时回给模型的话：说清原因，让它换个做法或告诉用户。
func BlockedMessage(reason string) string { return locales.ToolAutoBlocked(BlockedReason(reason)) }

// BlockedSummary 是被自动拦下的那张工具卡上的一句话：「已拦下：原因」。
func BlockedSummary(reason string) string { return locales.ToolSummaryBlocked(BlockedReason(reason)) }

func mergeEscalateReason(riskReason, escalateReason string) string {
	modelReason := strings.TrimSpace(escalateReason)
	switch {
	case riskReason != "" && modelReason != "" && !strings.Contains(modelReason, riskReason):
		return riskReason + "（" + modelReason + "）"
	case riskReason != "":
		return riskReason
	case modelReason != "":
		return modelReason
	default:
		return locales.ToolAskBashEscalateReason()
	}
}

// AuthorizeCommandReads 检查命令行引用的路径参数是否命中读审批边界（结合逐段 cd 追踪与工作区目录软链穿透检测）。
func AuthorizeCommandReads(scope workspace.Scope, command string, perm PermissionMode) FileDecision {
	homeDir, _ := os.UserHomeDir()
	for _, tk := range extractPathTokensWithCWD(command, scope.CWD, homeDir) {
		if tk.UnknownDir && !strings.HasPrefix(tk.Token, "-") {
			// 认不出 cd 去了哪里时只有「请求批准」询问；另外两档交给沙箱兜底。
			if NormalizeMode(perm) == PermissionAsk {
				return FileDecision{NeedAsk: true, Reason: locales.ToolAskBashReasonModeAsk(), MaxGrant: GrantOnce}
			}
			continue
		}
		baseDir := tk.BaseDir
		if baseDir == "" {
			baseDir = scope.CWD
		}
		if !tk.DirChanged && !looksLikeFilesystemPath(tk.Token, baseDir) {
			continue
		}
		if tk.Token == "" || strings.HasPrefix(tk.Token, "-") || strings.Contains(tk.Token, "://") {
			continue
		}
		expanded := expandShellHomePrefix(tk.Token, homeDir)
		target := expanded
		if tk.DirChanged && !filepath.IsAbs(expanded) && !strings.HasPrefix(expanded, "~") {
			target = filepath.Join(baseDir, expanded)
		}
		dec := EvaluateRead(scope, target, perm)
		if dec.NeedAsk || dec.Denied {
			return dec
		}
	}
	return FileDecision{}
}

func looksLikeFilesystemPath(tok, cwd string) bool {
	if tok == "" || strings.HasPrefix(tok, "-") || strings.Contains(tok, "://") {
		return false
	}
	slash := filepath.ToSlash(tok)
	lowSlash := strings.ToLower(slash)
	if strings.HasPrefix(slash, "/") || strings.HasPrefix(slash, "~/") || slash == "~" ||
		strings.HasPrefix(slash, "$HOME/") || strings.HasPrefix(slash, "${HOME}/") ||
		strings.HasPrefix(lowSlash, "$env:userprofile/") || lowSlash == "$env:userprofile" ||
		strings.HasPrefix(lowSlash, "%userprofile%/") || lowSlash == "%userprofile%" ||
		strings.HasPrefix(slash, "./") || slash == ".." || strings.HasPrefix(slash, "../") ||
		strings.Contains(slash, "/../") || strings.HasSuffix(slash, "/..") ||
		(len(tok) >= 3 && tok[1] == ':' && (tok[2] == '\\' || tok[2] == '/')) {
		return true
	}
	// 逐段检查工作区内相对路径及其全部父目录段是否包含符号链接或规范化逃逸（封死 cat escape_link/notes.txt）。
	if cwd != "" && !strings.ContainsAny(tok, " \t\n;|&$<>") {
		cleanRel := filepath.Clean(tok)
		if cleanRel != "." && cleanRel != "" {
			parts := strings.Split(filepath.ToSlash(cleanRel), "/")
			cur := cwd
			for _, seg := range parts {
				if seg == "" || seg == "." {
					continue
				}
				cur = filepath.Join(cur, seg)
				if info, err := os.Lstat(cur); err == nil && info.Mode()&os.ModeSymlink != 0 {
					return true
				}
			}
			abs := workspace.ExpandAndAbs(cwd, cleanRel)
			if !workspace.WithinOrIs(cwd, abs) {
				return true
			}
		}
	}
	return false
}
