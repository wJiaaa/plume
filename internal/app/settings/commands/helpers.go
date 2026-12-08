// helpers.go 提供命令作用域过滤、诊断分类计数与本地化文案映射辅助函数。
package commands

import (
	"plume/internal/core/commands"
	"plume/internal/infra/locales"
)

func filterCommandsByScope(cmds []commands.DiskCommand, scope commands.Scope) []commands.DiskCommand {
	var out []commands.DiskCommand
	for _, cmd := range cmds {
		if cmd.Scope == scope {
			out = append(out, cmd)
		}
	}
	return out
}

func partitionDiagnostics(res commands.LoadResult) (failed, warned []commands.Diagnostic) {
	if len(res.Diagnostics) == 0 {
		return nil, nil
	}
	loadedPaths := make(map[string]bool, len(res.Commands))
	for _, cmd := range res.Commands {
		if cmd.Path != "" {
			loadedPaths[cmd.Path] = true
		}
	}
	for _, diag := range res.Diagnostics {
		if loadedPaths[diag.Path] {
			warned = append(warned, diag)
		} else {
			failed = append(failed, diag)
		}
	}
	return failed, warned
}

func uniqueDiagPaths(items []commands.Diagnostic) int {
	if len(items) == 0 {
		return 0
	}
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		seen[item.Path] = struct{}{}
	}
	return len(seen)
}

func problemText(diag commands.Diagnostic, m locales.Messages) string {
	switch diag.Problem {
	case commands.ProblemUnclosed:
		return m.CmdDiagUnclosed()
	case commands.ProblemBadName:
		return m.CmdDiagBadName(diag.Detail)
	case commands.ProblemShadowed:
		return m.CmdDiagShadowed(diag.Detail)
	case commands.ProblemBadDeliver:
		return m.CmdDiagBadDeliver(diag.Detail)
	default:
		return m.CmdDiagUnreadable()
	}
}

func originText(cmd commands.DiskCommand, m locales.Messages) string {
	if cmd.Origin == commands.OriginClaude {
		if cmd.Scope == commands.ScopeWorkspace {
			return m.CmdSourceClaudeProject()
		}
		return m.CmdSourceClaudePersonal()
	}
	if cmd.Scope == commands.ScopeWorkspace {
		return m.CmdSourceProject()
	}
	return m.CmdSourcePersonal()
}
