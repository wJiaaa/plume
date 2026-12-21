// matrix.go 实现三档权限矩阵（ask / auto / full）与计划模式只读约束下的统一读、写、命令审批裁决。
package approval

import (
	"os"
	"path/filepath"
	"strings"

	"plume/internal/core/workspace"
	"plume/internal/infra/locales"
)

const (
	// PluginCore 为空字符串，表示 Plume 核心命名空间（如只读路径按 .git 根授权）。
	PluginCore = ""
	// PluginTools 表示内置工具提出方命名空间，与外部插件及核心严格隔离。
	PluginTools = "plume.tools"
)

// EvaluateRead 按三档权限矩阵裁决文件/目录读取请求：
// - 命中 AllowedPaths / ScratchDirs / 工作区 / ExtraRoots / 系统只读目录：直接放行；
// - 「帮我批准」(auto)：工作区外普通非密钥路径静默放行；密钥与非 scratch DataDir 自动拦下，不出审批卡；
// - 「完全访问」(full)：一律直接放行，不出审批卡；
// - 「请求批准」(ask)：工作区外普通存在路径询问并按 ReadGrantRoot（.git 根）授权，密钥禁永久授权。
func EvaluateRead(scope workspace.Scope, rawPath string, perm PermissionMode) FileDecision {
	perm = NormalizeMode(perm)
	dec := workspace.CheckRead(scope, rawPath)
	out := FileDecision{
		Path:         dec.Path,
		Reason:       dec.Reason,
		MustAskHuman: dec.MustAskHuman,
		AllowAlways:  dec.AllowAlways,
		Plugin:       PluginCore,
	}
	if dec.Verdict == workspace.VerdictAllow {
		return out
	}

	switch perm {
	case PermissionFull:
		// 完全访问不出审批卡：密钥与 DataDir 也直接读。
		out.MustAskHuman = false
		return out
	case PermissionAuto:
		// 帮我批准下读工作区外普通非密钥文件、.ssh 非私钥元数据与会话截图缓存不问；私钥、其他密钥或别处的 DataDir 自动拦下。
		if (!dec.IsSecret && !dec.IsDataDir && !dec.MustAskHuman) || (dec.IsSSHMeta && !dec.IsDataDir) || (!dec.IsSecret && inSessionMedia(scope, dec.Path)) {
			out.MustAskHuman = false
			return out
		}
		return blockedFile(out)
	default: // PermissionAsk
		out.NeedAsk = true
		if dec.IsSecret || dec.IsDataDir || dec.MustAskHuman {
			out.AllowAlways = false
			return out
		}
		// 工作区外不存在的文件无需弹卡（交由具体工具返回文件不存在错）。
		if _, err := os.Stat(dec.Path); err != nil {
			out.NeedAsk = false
			return out
		}
		if root := ReadGrantRoot(dec.Path); root != "" {
			out.AllowAlways = true
			out.Subject = "read:" + root
		} else {
			out.AllowAlways = false
		}
		return out
	}
}

// inSessionMedia 判断路径是否在 <dataDir>/session-media 里：会话截图和媒体缓存，没有密钥和配置。
func inSessionMedia(scope workspace.Scope, path string) bool {
	if scope.DataDir == "" || path == "" {
		return false
	}
	return workspace.WithinOrIs(filepath.Join(workspace.Canonical(scope.DataDir), "session-media"), workspace.Canonical(path))
}

// EvaluateWrite 按三档权限矩阵与计划只读模式裁决文件写入/修改请求：
// - readOnly=true（计划模式）：强制拒绝一切写文件（不走审批卡）；
// - 工作区内软链指向工作区外：强制拒绝并要求使用目标真实路径；
// - 临时目录（含各拍档自己的文件夹）：任何档位直接写；
// - 「帮我批准」(auto)：项目内与项目外普通目录直接放行，风险路径（密钥/DataDir/系统敏感目录/Shell 启动文件）自动拦下，不出审批卡；
// - 「完全访问」(full)：一律直接放行，不出审批卡；
// - 「请求批准」(ask)：一律询问，非高危允许按目录记住「以后不再问」。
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
	if dec.SymlinkEscape && !dec.IsDataDir && !dec.IsSecret {
		return FileDecision{
			Path:        dec.Path,
			Denied:      true,
			DenyMessage: locales.WorkspaceSymlinkWriteEscape(dec.Path),
		}
	}
	out := FileDecision{
		Path:         dec.Path,
		Reason:       dec.Reason,
		MustAskHuman: dec.MustAskHuman,
		AllowAlways:  dec.AllowAlways && !dec.MustAskHuman,
		Plugin:       PluginTools,
	}
	// 临时目录（含各拍档自己的文件夹）在任何档位都直接写，不拦不问。
	if workspace.IsScratchPath(scope.ScratchDirs, dec.Path) {
		out.MustAskHuman = false
		return out
	}

	switch perm {
	case PermissionFull:
		// 完全访问不出审批卡：DataDir、密钥与持久化路径也直接写（计划只读与软链逃逸已在上面拒绝）。
		out.MustAskHuman = false
	case PermissionAuto:
		// 帮我批准：写项目内外普通目录不问；DataDir / 密钥 / 系统敏感写路径自动拦下，不出审批卡。
		if dec.MustAskHuman || dec.IsDataDir || dec.IsSecret || dec.IsSensitiveWrite {
			return blockedFile(out)
		}
	default: // PermissionAsk
		out.NeedAsk = true
		if out.Reason == "" {
			out.Reason = locales.ToolAskWriteReasonModeAsk()
		}
		if out.AllowAlways {
			out.Subject = "write:" + filepath.Clean(dec.Path)
		}
	}
	return out
}

// EvaluateBash 按三档权限矩阵与计划只读模式裁决 shell 命令执行：
// - readOnly=true（计划模式）：强制锁死 read-only 沙箱，拒绝 escalate，禁止高危/写命令；
// - 「请求批准」(ask)：命令沙箱始终为 read-only，写工作区外层必须走 escalate=true 提权；
// - 「帮我批准」(auto)：命令沙箱为 workspace-write；没有风险的提权直接执行，高危/敏感命令自动拦下，不出审批卡；
// - 「完全访问」(full)：无沙箱直接执行，硬红线与提权也不出审批卡。
func EvaluateBash(scope workspace.Scope, command string, perm PermissionMode, readOnly bool, escalate bool, escalateReason string) BashDecision {
	perm = NormalizeMode(perm)
	risk := AssessCommand(command, scope, perm)

	if readOnly {
		if escalate {
			return BashDecision{
				Sandbox:     SandboxReadOnly,
				Denied:      true,
				DenyMessage: locales.PlanModeReadOnlyEscalateDenied(),
				Risk:        risk,
			}
		}
		if risk.MustAskHuman {
			return settleBash(BashDecision{
				Sandbox:      SandboxReadOnly,
				NeedAsk:      true,
				Reason:       risk.Reason,
				MustAskHuman: true,
				AllowAlways:  false,
				Risk:         risk,
			}, perm)
		}
		if !IsReadOnlyCommand(command) {
			return BashDecision{
				Sandbox:     SandboxReadOnly,
				Denied:      true,
				DenyMessage: locales.PlanModeReadOnlyBashDenied(),
				Risk:        risk,
			}
		}
		// 计划模式下的只读命令同样须受读边界审批约束，杜绝借 cat/rg 绕过工作区外或敏感文件读门禁。
		if readDec := AuthorizeCommandReads(scope, command, perm); readDec.NeedAsk || readDec.Denied {
			return settleBash(BashDecision{
				Sandbox:      SandboxReadOnly,
				NeedAsk:      true,
				Reason:       readDec.Reason,
				MustAskHuman: readDec.MustAskHuman,
				AllowAlways:  readDec.AllowAlways && !readDec.MustAskHuman,
				Subject:      readDec.Subject,
				Plugin:       readDec.Plugin,
				Risk:         risk,
			}, perm)
		}
		return BashDecision{Sandbox: SandboxReadOnly, Risk: risk}
	}

	out := BashDecision{
		Risk:        risk,
		Reason:      risk.Reason,
		AllowAlways: risk.AllowAlways,
		Subject:     risk.Subject,
		Plugin:      PluginTools,
	}

	// 检查命令隐含读取路径是否触发读边界审批（与文件工具同源）。
	readDecision := AuthorizeCommandReads(scope, command, perm)

	// 「完全访问」不出审批卡：无沙箱直接执行，硬红线（DataDir/私钥/持久化后门）与提权也不再询问。
	if perm == PermissionFull {
		out.Sandbox = SandboxFullAccess
		return out
	}

	if escalate {
		out.Sandbox = SandboxFullAccess
		if perm == PermissionAuto {
			// 帮我批准：没有风险的提权（联网装依赖、普通 git push 等）直接执行，有风险或碰到读红线的自动拦下。
			switch {
			case risk.MustAskHuman || risk.Risky:
				return blockedBash(out, risk.Reason)
			case readDecision.NeedAsk || readDecision.Denied:
				return blockedBash(out, readDecision.Reason)
			}
			return out
		}
		out.NeedAsk = true
		out.MustAskHuman = true
		out.AllowAlways = false
		out.Reason = mergeEscalateReason(risk.Reason, escalateReason)
		return out
	}

	switch perm {
	case PermissionAsk:
		// 「请求批准」档命令始终跑 read-only 沙箱；需要写文件系统时模型须显式 escalate=true 提权。
		out.Sandbox = SandboxReadOnly
		if risk.MustAskHuman {
			out.NeedAsk = true
			out.MustAskHuman = true
			out.AllowAlways = false
		} else if readDecision.NeedAsk {
			out.NeedAsk = true
			out.Reason = readDecision.Reason
			out.MustAskHuman = readDecision.MustAskHuman
			out.AllowAlways = readDecision.AllowAlways
			out.Subject = readDecision.Subject
			out.Plugin = readDecision.Plugin
		} else if !IsReadOnlyCommand(command) || risk.Risky {
			out.NeedAsk = true
			if out.Reason == "" {
				out.Reason = locales.ToolAskBashReasonModeAsk()
			}
			if risk.Risky {
				out.AllowAlways = risk.AllowAlways && risk.Subject != ""
			} else {
				out.AllowAlways = true
			}
		}
	default: // PermissionAuto
		// 帮我批准不出审批卡：高危/敏感命令与碰到读红线的命令自动拦下，原因回给模型。
		out.Sandbox = SandboxWorkspaceWrite
		switch {
		case risk.MustAskHuman || risk.Risky:
			return blockedBash(out, risk.Reason)
		case readDecision.NeedAsk || readDecision.Denied:
			return blockedBash(out, readDecision.Reason)
		}
	}

	if out.NeedAsk && out.AllowAlways {
		if out.Subject == "" {
			if risk.Risky || risk.MustAskHuman || !CanAllowAlwaysCommand(command) {
				out.AllowAlways = false
			} else {
				out.Subject = "bash:" + strings.TrimSpace(command)
			}
		} else if risk.MustAskHuman {
			out.AllowAlways = false
		}
	}
	return out
}

// settleBash 落实「完全访问」「帮我批准」不出审批卡：本该询问的命令，完全访问直接执行，帮我批准自动拦下。
func settleBash(out BashDecision, perm PermissionMode) BashDecision {
	if !out.NeedAsk {
		return out
	}
	switch perm {
	case PermissionFull:
		out.NeedAsk, out.MustAskHuman, out.AllowAlways, out.Subject = false, false, false, ""
	case PermissionAuto:
		return blockedBash(out, out.Reason)
	}
	return out
}

// blockedBash 是「帮我批准」自动拦下的命令：不出审批卡，原因回给模型。
func blockedBash(out BashDecision, reason string) BashDecision {
	return BashDecision{
		Sandbox: out.Sandbox, Denied: true, Blocked: true, Reason: reason,
		DenyMessage: BlockedMessage(reason), Plugin: out.Plugin, Risk: out.Risk,
	}
}

// blockedFile 是「帮我批准」自动拦下的文件读写：不出审批卡，原因回给模型。
func blockedFile(out FileDecision) FileDecision {
	return FileDecision{
		Path: out.Path, Denied: true, Blocked: true, Reason: out.Reason,
		DenyMessage: BlockedMessage(out.Reason), Plugin: out.Plugin,
	}
}

// BlockedReason 返回自动拦下的原因；没有具体原因时用通用说法。
func BlockedReason(reason string) string {
	if r := strings.TrimSpace(reason); r != "" {
		return r
	}
	return locales.ToolBlockedDefaultReason()
}

// BlockedMessage 是「帮我批准」自动拦下时回给模型的话：说清原因，让它换个做法或告诉用户。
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
			// 认不出 cd 去了哪里时只有「请求批准」询问；另外两档不出审批卡，交给沙箱兜底。
			if NormalizeMode(perm) == PermissionAsk {
				return FileDecision{NeedAsk: true, Reason: locales.ToolAskBashReasonModeAsk(), AllowAlways: false}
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

// PermissionMode 控制工具与命令沙箱的审批档位。
type PermissionMode string

// PermissionAsk、PermissionAuto 与 PermissionFull 定义工作区操作的三档权限审批模式。
const (
	PermissionAsk  PermissionMode = "ask"
	PermissionAuto PermissionMode = "auto"
	PermissionFull PermissionMode = "full"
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
	MustAskHuman bool // 命中密钥、写 Plume 数据目录或提权等硬红线：请求批准下必须人工确认且不可永久授权，帮我批准下自动拦下
	AllowAlways  bool
	Subject      string // 可选稳定授权主体（非硬红线但需按目录/动作记忆「总是允许」时由风控填充）
}

// FileDecision 描述一次文件读/写操作在特定权限档与只读态下的统一裁决。
type FileDecision struct {
	Path         string
	NeedAsk      bool
	Denied       bool // 计划模式强制只读拒写、工作区内软链写逃逸或「帮我批准」自动拦下时为 true
	Blocked      bool // 「帮我批准」把本该询问的操作自动拦下（不出审批卡），此时 Denied 也为 true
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
	Blocked      bool // 「帮我批准」把本该询问的命令自动拦下（不出审批卡），此时 Denied 也为 true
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
