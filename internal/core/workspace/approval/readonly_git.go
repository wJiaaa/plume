// readonly_git.go 判定 git 命令行是否只读，并列出它可能进入的目录，供执行前检查仓库配置。
package approval

import (
	"os"
	"slices"
	"strings"

	"plume/internal/core/workspace"
)

// maxReadOnlyGitDirs 限制一条命令里要检查的候选目录数，超出按认不出处理。
const maxReadOnlyGitDirs = 16

var (
	readOnlyGitGlobalFlags = map[string]bool{
		"--no-pager": true, "-P": true, "--no-optional-locks": true, "--no-replace-objects": true,
		"--literal-pathspecs": true, "--no-lazy-fetch": true,
	}
	// gitProgramOptions 会启动外部程序、进入子模块或写文件；git 接受长选项的任意无歧义缩写，所以按前缀匹配。
	gitProgramOptions = []string{
		"--ext-diff", "--textconv", "--filters", "--submodule", "--recurse-submodules", "--ignore-submodules", "--output",
	}
	// gitHarmlessOptions 是恰好为上面某项前缀的独立选项。
	gitHarmlessOptions = map[string]bool{"--text": true, "--filter": true}
)

func isReadOnlyGitCommand(args []string) bool {
	sub, rest, _, ok := splitGitInvocation(args)
	if !ok || !readOnlyGitSubs[sub] {
		return false
	}
	for _, f := range rest {
		if f == "-c" || strings.HasPrefix(f, "-c") || launchesGitProgram(f) {
			return false
		}
	}
	switch sub {
	case "branch":
		for _, f := range rest {
			switch {
			case f == "-a" || f == "--all" || f == "-r" || f == "--remotes" ||
				f == "-v" || f == "-vv" || f == "--verbose" ||
				f == "-l" || f == "--list" || f == "--show-current" ||
				f == "--contains" || f == "--no-contains" ||
				f == "--merged" || f == "--no-merged" ||
				strings.HasPrefix(f, "--sort=") || strings.HasPrefix(f, "--format="):
			default:
				return false
			}
		}
	case "remote":
		return isReadOnlyGitRemoteArgs(rest)
	case "config":
		return isReadOnlyGitConfigArgs(rest)
	}
	return true
}

// splitGitInvocation 拆出子命令、其参数和 -C 目录；出现白名单外的全局选项（如 -c、--git-dir）时 ok 为 false。
func splitGitInvocation(args []string) (sub string, rest, chdirs []string, ok bool) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-C" && i+1 < len(args):
			i++
			// 变量、通配和 ~用户名 看不出真正的目录。
			if dir := args[i]; strings.ContainsAny(dir, "$%*?[") || (strings.HasPrefix(dir, "~") && dir != "~" && !strings.HasPrefix(dir, "~/")) {
				return "", nil, nil, false
			}
			chdirs = append(chdirs, args[i])
		case readOnlyGitGlobalFlags[a]:
		case strings.HasPrefix(a, "-"):
			return "", nil, nil, false
		default:
			return strings.ToLower(a), args[i+1:], chdirs, true
		}
	}
	return "", nil, nil, false
}

func launchesGitProgram(flag string) bool {
	name, value, _ := strings.Cut(flag, "=")
	if len(name) < 4 || !strings.HasPrefix(name, "--") || gitHarmlessOptions[name] {
		return false
	}
	if name == "--ignore-submodules" && (value == "" || value == "all" || value == "dirty") {
		return false
	}
	return slices.ContainsFunc(gitProgramOptions, func(opt string) bool { return strings.HasPrefix(opt, name) })
}

// ReadOnlyGitDirs 返回只读命令里的 git 可能进入的全部目录；没有 git 调用时返回空。
// dialect 必须是真正执行命令的 Shell 的规则：反斜杠在 Bash 里是转义，在 PowerShell 里是路径分隔符，弄错就会查错目录。
// 因为 cd 可能失败、也可能写在子 Shell 里，所以切换前后的目录都算候选；认不出目录时 ok 为 false。
func ReadOnlyGitDirs(command, cwd string, dialect Dialect) (dirs []string, ok bool) {
	homeDir, _ := os.UserHomeDir()
	candidates := []string{workspace.Canonical(cwd)}
	unknown := false
	for _, piece := range SplitPieces(command, dialect) {
		for _, stage := range SplitPipeline(piece, dialect) {
			prog, args, readable := readOnlyStageCommand(stage, dialect)
			if !readable {
				return nil, false
			}
			if isChangeDirCmd(prog) {
				for _, dir := range slices.Clone(candidates) {
					next, known := advanceTrackedCWD(dir, args, homeDir)
					if !known {
						unknown = true
						break
					}
					if !slices.Contains(candidates, next) {
						candidates = append(candidates, next)
					}
				}
				continue
			}
			if prog != "git" {
				continue
			}
			_, _, chdirs, valid := splitGitInvocation(args)
			if unknown || !valid || len(candidates) > maxReadOnlyGitDirs {
				return nil, false
			}
			for _, dir := range candidates {
				for _, next := range chdirs {
					dir = workspace.ExpandAndAbs(dir, expandShellHomePrefix(next, homeDir))
				}
				if !slices.Contains(dirs, dir) {
					dirs = append(dirs, dir)
				}
			}
		}
	}
	return dirs, true
}
