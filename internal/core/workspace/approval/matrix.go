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
// - 「帮我批准」(auto)：工作区外普通非密钥路径静默放行，仅拦截密钥与非 scratch DataDir；
// - 「完全访问」(full)：非密钥（含 <dataDir> 非密钥如 projects.json）直接放行，仅密钥强拦；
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
		// 完全访问下只读 <dataDir> 非密钥不问；密钥仍强制人工确认。
		if dec.IsSecret {
			out.NeedAsk = true
			out.MustAskHuman = true
			out.AllowAlways = false
			return out
		}
		return out
	case PermissionAuto:
		// 帮我批准下读工作区外普通非密钥文件不问；密钥或非 scratch DataDir 询问。
		if !dec.IsSecret && !dec.IsDataDir && !dec.MustAskHuman {
			return out
		}
		out.NeedAsk = true
		out.AllowAlways = false
		return out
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

// EvaluateWrite 按三档权限矩阵与计划只读模式裁决文件写入/修改请求：
// - readOnly=true（计划模式）：强制拒绝一切写文件（不走审批卡）；
// - 工作区内软链指向工作区外：强制拒绝并要求使用目标真实路径；
// - 「帮我批准」(auto)：项目内与项目外普通目录直接放行，仅拦截风险路径（密钥/DataDir/系统敏感目录/Shell 启动文件）；
// - 「完全访问」(full)：仅拦截 DataDir、密钥与敏感保护路径；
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

	switch perm {
	case PermissionFull:
		if dec.MustAskHuman || dec.IsDataDir || dec.IsSecret {
			out.NeedAsk = true
			out.MustAskHuman = true
			out.AllowAlways = false
		}
	case PermissionAuto:
		// 帮我批准：写项目外普通目录不问，仅拦截 DataDir / 密钥 / 系统敏感写路径。
		if dec.MustAskHuman || dec.IsDataDir || dec.IsSecret || dec.IsSensitiveWrite {
			out.NeedAsk = true
			out.AllowAlways = false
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
// - 「帮我批准」(auto)：命令沙箱为 workspace-write，仅高危/敏感/提权询问；
// - 「完全访问」(full)：无沙箱，只读 <dataDir> 非密钥不问，仅写 <dataDir>/读密钥/显式提权询问。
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
			return BashDecision{
				Sandbox:      SandboxReadOnly,
				NeedAsk:      true,
				Reason:       risk.Reason,
				MustAskHuman: true,
				AllowAlways:  false,
				Risk:         risk,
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
		// 计划模式下的只读命令同样须受读边界审批约束，杜绝借 cat/rg 绕过工作区外或敏感文件读门禁。
		if readDec := AuthorizeCommandReads(scope, command, perm); readDec.NeedAsk {
			return BashDecision{
				Sandbox:      SandboxReadOnly,
				NeedAsk:      true,
				Reason:       readDec.Reason,
				MustAskHuman: readDec.MustAskHuman,
				AllowAlways:  readDec.AllowAlways && !readDec.MustAskHuman,
				Subject:      readDec.Subject,
				Plugin:       readDec.Plugin,
				Risk:         risk,
			}
		}
		return BashDecision{Sandbox: SandboxReadOnly, Risk: risk}
	}

	out := BashDecision{
		Risk:        risk,
		Reason:      risk.Reason,
		AllowAlways: risk.AllowAlways,
		Plugin:      PluginTools,
	}

	if escalate {
		out.Sandbox = SandboxFullAccess
		out.NeedAsk = true
		out.MustAskHuman = true
		out.AllowAlways = false
		modelReason := strings.TrimSpace(escalateReason)
		switch {
		case risk.Reason != "" && modelReason != "" && !strings.Contains(modelReason, risk.Reason):
			out.Reason = risk.Reason + "（" + modelReason + "）"
		case risk.Reason != "":
			out.Reason = risk.Reason
		case modelReason != "":
			out.Reason = modelReason
		default:
			out.Reason = locales.ToolAskBashEscalateReason()
		}
		return out
	}

	// 检查命令隐含读取路径是否触发读边界审批（与文件工具同源）。
	readDecision := AuthorizeCommandReads(scope, command, perm)

	switch perm {
	case PermissionFull:
		out.Sandbox = SandboxFullAccess
		if risk.MustAskHuman {
			out.NeedAsk = true
			out.MustAskHuman = true
			out.AllowAlways = false
		}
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
			out.AllowAlways = !risk.Risky
		}
	default: // PermissionAuto
		out.Sandbox = SandboxWorkspaceWrite
		if risk.MustAskHuman {
			out.NeedAsk = true
			out.MustAskHuman = true
			out.AllowAlways = false
		} else if risk.Risky {
			out.NeedAsk = true
		} else if readDecision.NeedAsk {
			out.NeedAsk = true
			out.Reason = readDecision.Reason
			out.MustAskHuman = readDecision.MustAskHuman
			out.AllowAlways = false
		}
	}

	if out.NeedAsk && out.Subject == "" && out.AllowAlways {
		if risk.Risky || risk.MustAskHuman || !CanAllowAlwaysCommand(command) {
			out.AllowAlways = false
		} else {
			out.Subject = "bash:" + strings.TrimSpace(command)
		}
	}
	return out
}

// AuthorizeCommandReads 检查命令行引用的路径参数是否命中读审批边界（结合逐段 cd 追踪与工作区目录软链穿透检测）。
func AuthorizeCommandReads(scope workspace.Scope, command string, perm PermissionMode) FileDecision {
	homeDir, _ := os.UserHomeDir()
	for _, tk := range extractPathTokensWithCWD(command, scope.CWD, homeDir) {
		if tk.UnknownDir && !strings.HasPrefix(tk.Token, "-") {
			return FileDecision{NeedAsk: true, Reason: locales.ToolAskBashReasonModeAsk(), AllowAlways: false}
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
		if dec.NeedAsk {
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
	if strings.HasPrefix(slash, "/") || strings.HasPrefix(slash, "~/") || slash == "~" ||
		strings.HasPrefix(slash, "$HOME/") || strings.HasPrefix(slash, "${HOME}/") ||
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
