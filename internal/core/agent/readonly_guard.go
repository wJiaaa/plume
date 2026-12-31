// readonly_guard.go 在只读命令免审批执行前检查它会进入的 git 仓库，供内置 bash 与插件执行能力共用。
package agent

import (
	"context"
	"maps"

	"plume/internal/core/workspace/approval"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/core/workspace/sandbox"
	"plume/internal/infra/locales"
)

// commandShellKind 返回真正执行命令的 Shell 类型；Windows 没装 Git Bash 时是 PowerShell。
var commandShellKind = func() sandbox.ShellKind {
	return sandbox.ResolveShell(sandbox.ModeReadOnly, "").Kind
}

// GuardReadOnlyCommand 对即将免审批执行的只读命令返回沙箱防护；仓库自己配置了 git 要启动的程序、
// 又没有不影响结果的关法时，改为询问用户。grantCWD 是授权记忆所用目录，runCWD 是命令实际执行目录。
//
// 「帮我批准」本来就允许在沙箱里运行项目代码，所以只加防护、不询问；完全访问不处理。
func GuardReadOnlyCommand(
	ctx context.Context, dec approval.BashDecision, perm approval.PermissionMode, command, grantCWD, runCWD string,
) (approval.BashDecision, *sandbox.ReadOnlyGuard) {
	fullAccess := approval.NormalizeMode(perm) == approval.PermissionBypass && dec.Sandbox == approval.SandboxFullAccess
	if dec.NeedAsk || dec.Denied || fullAccess || !approval.IsReadOnlyCommand(command) {
		return dec, nil
	}
	guard := &sandbox.ReadOnlyGuard{}
	dialect, reason := approval.DialectPOSIX, locales.ToolAskBashReasonRepoPrograms()
	understood := true
	if commandShellKind() != sandbox.ShellPOSIX {
		dialect = approval.DialectPowerShell
		if understood = approval.IsReadOnlyForNonPOSIXShell(command); !understood {
			reason = locales.ToolAskBashReasonOtherShell()
		}
	}
	// 工作区沙箱里本来就能 go build、能下载依赖，只在按只读放行时才禁网。
	if dec.Sandbox != approval.SandboxWorkspaceWrite {
		guard.Env = approval.ReadOnlyCommandEnv(command, dialect)
	}
	dirs, known := approval.ReadOnlyGitDirs(command, runCWD, dialect)
	known = known && understood
	if known && len(dirs) == 0 {
		return dec, guard
	}
	if known {
		repos, err := gitutil.InspectReadOnlyRepos(ctx, dirs)
		guard.Env = mergeEnv(guard.Env, repos.Env)
		known = err == nil && len(repos.Programs) == 0
	}
	if known || dec.Sandbox == approval.SandboxWorkspaceWrite {
		return dec, guard
	}
	dec.NeedAsk = true
	dec.Reason = reason
	dec.MaxGrant, dec.Subject = approval.GrantOnce, ""
	if approval.CanAllowAlwaysCommand(command) {
		if subject := approval.BashGrantSubject(grantCWD, command); subject != "" {
			dec.MaxGrant, dec.Subject = approval.GrantAlways, subject
		}
	}
	return dec, nil
}

func mergeEnv(envs ...map[string]string) map[string]string {
	merged := map[string]string{}
	for _, env := range envs {
		maps.Copy(merged, env)
	}
	return merged
}
