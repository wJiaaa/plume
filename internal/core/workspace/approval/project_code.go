// project_code.go 识别会把工作区里的脚本运行起来的命令。没有系统沙箱的平台上，这些脚本能动用户的全部文件，
// 所以「帮我批准」要先问一次；核心入口为 runsProjectCode。
package approval

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"plume/internal/core/workspace"
)

var (
	// scriptHosts 是脚本解释器，值为「代码直接写在命令里」的短选项字母。
	scriptHosts = map[string]string{
		"python": "c", "python2": "c", "python3": "c", "pythonw": "c", "py": "c", "pypy": "c", "pypy3": "c",
		"node": "ep", "nodejs": "ep", "tsx": "ep", "ts-node": "ep",
		"ruby": "e", "perl": "eE", "php": "r", "lua": "e", "rscript": "e", "tclsh": "",
		"sh": "c", "bash": "c", "zsh": "c", "dash": "c", "ksh": "c", "fish": "c", "csh": "c", "tcsh": "c",
	}

	nodeQuerySubs = stringSet("help view info show ls list la ll outdated audit config get why explain root prefix bin search ping whoami doctor fund docs home repo bugs licenses store cache completion")
	pipQuerySubs  = stringSet("help list show freeze check config cache search index inspect debug hash completion")
	// projectRunners 是会执行项目脚本、或在安装依赖时执行包内脚本的工具，值为只查询、不执行的子命令。
	projectRunners = map[string]map[string]bool{
		"npm": nodeQuerySubs, "pnpm": nodeQuerySubs, "yarn": nodeQuerySubs, "bun": nodeQuerySubs,
		"deno": stringSet("help fmt lint check info doc completions types upgrade"),
		"pip":  pipQuerySubs, "pip3": pipQuerySubs, "uv": stringSet("help cache version self"),
		"poetry": stringSet("help show check config env version search about"), "pipenv": stringSet("graph check"),
		"make": nil, "gmake": nil, "mingw32-make": nil, "nmake": nil,
		"pytest": nil, "py.test": nil, "tox": nil, "nox": nil,
	}
	// commandLaunchers 把后面的参数当作命令或脚本去运行，自己的参数写法不统一，所以从每个位置起都认一遍。
	commandLaunchers = stringSet("call start start-process saps cmd import-module ipmo foreach-object %")

	programExtRe     = regexp.MustCompile(`(?i)\.(?:exe|com|cmd|bat|ps1)$`)
	runnableFileRe   = regexp.MustCompile(`(?i)\.(?:exe|com|cmd|bat|ps1|psm1|sh|bash|py|pyw|js|mjs|cjs|ts|mts|cts|rb|pl|php|lua|r|vbs|wsf)$`)
	runnableExts     = []string{".cmd", ".bat", ".exe", ".com", ".ps1"}
	inlineImportRe   = regexp.MustCompile(`(?:\b(?:import|from)\s+|(?:__import__|import_module|run_module)\s*\(\s*["'])([\w., \t]+)`)
	inlineFileNameRe = regexp.MustCompile(`[\w@.~/\\:-]+`)
	cmdSwitchRe      = regexp.MustCompile(`^//?[A-Za-z]$`)
)

func stringSet(words string) map[string]bool {
	set := map[string]bool{}
	for _, w := range strings.Fields(words) {
		set[w] = true
	}
	return set
}

// runsProjectCode 判断命令会不会运行工作区里的脚本或程序：用解释器执行脚本、模块或标准输入，直接运行工作区里的文件，
// 用包管理器安装依赖或跑脚本，以及 make 这类读取项目脚本的工具。看不出脚本在哪里时按「会」处理。
//
// 写在命令里的代码（python -c）用户在命令里就能看到，只有它再去加载项目里的脚本时才算。
// 编译器和测试工具（go、cargo、dotnet 等）不在这里：它们是日常编译，不是解释执行脚本。
func runsProjectCode(command string, scope workspace.Scope) bool {
	if IsReadOnlyCommand(command) {
		return false
	}
	homeDir, _ := os.UserHomeDir()
	expanded, _ := collectAllExpandedCommands(command)
	for _, sub := range expanded {
		if projectCodeInText(scope, homeDir, scope.CWD, sub) {
			return true
		}
	}
	return false
}

func projectCodeInText(scope workspace.Scope, homeDir, dir, text string) bool {
	for _, dialect := range []Dialect{DialectPOSIX, DialectPowerShell} {
		at := projectCodeScanner{scope: scope, homeDir: homeDir, dir: dir, source: text}
		for _, piece := range SplitPieces(dropHeredocBodies(text), dialect) {
			for i, stage := range SplitPipeline(piece, dialect) {
				if at.stageRuns(skipLeadingShellSyntax(SplitWords(stage, dialect)), i > 0) {
					return true
				}
			}
		}
	}
	return false
}

// projectCodeScanner 带着当前目录逐段检查一条命令。
type projectCodeScanner struct {
	scope   workspace.Scope
	homeDir string
	dir     string // 当前目录；空表示认不出 cd 去了哪里
	source  string // 正在检查的整条命令，用来核对 here-doc 里的内联代码
}

func (s *projectCodeScanner) stageRuns(words []ShellWord, piped bool) bool {
	tokens := make([]string, 0, len(words))
	for _, w := range words {
		tokens = append(tokens, cleanWord(w.Text))
	}
	if len(tokens) > 0 && isChangeDirCmd(normalizeProgName(tokens[0])) {
		next, known := advanceTrackedCWD(s.dir, tokens[1:], s.homeDir)
		if !known {
			next = ""
		}
		s.dir = next
		return false
	}
	for i := range tokens {
		// 命令也会出现在子 Shell、花括号代码块和 PowerShell 赋值里，这些位置后面同样是一条命令。
		if i > 0 && !strings.HasSuffix(tokens[i-1], "{") && !strings.HasSuffix(tokens[i-1], "(") && tokens[i-1] != "=" &&
			(words[i].Quoted || !strings.HasPrefix(tokens[i], "{")) {
			continue
		}
		if s.commandRuns(tokens[i:], piped) {
			return true
		}
	}
	return false
}

func (s *projectCodeScanner) commandRuns(tokens []string, piped bool) bool {
	raw, args := strings.TrimLeft(tokens[0], "({&"), tokens[1:]
	switch {
	case raw == "" || strings.HasPrefix(raw, "["):
		// [IO.File]::ReadAllText(…) 这类 PowerShell 表达式和 [ -f x ] 都不是在运行程序。
		return false
	case strings.HasPrefix(raw, "$"):
		return s.variableRuns(raw, args)
	case strings.ContainsAny(raw, `/\`) && !cmdSwitchRe.MatchString(raw) && s.inProject(raw):
		return true
	}
	prog := programName(raw)
	if isReadOnlyVersionQuery(prog, args) {
		return false
	}
	if inlineFlags, ok := scriptHosts[prog]; ok {
		return s.hostRuns(args, inlineFlags, shellWrappers[prog], piped)
	}
	if querySubs, ok := projectRunners[prog]; ok {
		return projectRunnerRuns(prog, args, querySubs)
	}
	switch {
	case prog == "powershell" || prog == "pwsh":
		return s.powerShellFileRuns(args)
	case prog == "source" || prog == ".":
		return len(args) > 0 && s.inProject(args[0])
	case prog == "iex" || prog == "invoke-expression":
		text := strings.Join(args, " ")
		return s.loadsProjectFile(text) || projectCodeInText(s.scope, s.homeDir, s.dir, text)
	case commandLaunchers[prog]:
		return s.launcherRuns(args)
	default:
		return !strings.ContainsAny(raw, `/\`) && s.isBareScript(raw)
	}
}

// projectRunnerRuns 判断包管理器、make 这类工具这次会不会执行项目脚本或安装依赖。
func projectRunnerRuns(prog string, args []string, querySubs map[string]bool) bool {
	sub := firstSubcommandToken(prog, args)
	if sub != "" {
		return !querySubs[sub] || (sub == "audit" && strings.Contains(strings.Join(args, " "), "fix"))
	}
	// yarn 不带参数就是安装依赖，make 不带参数就是跑默认目标；其余工具只会打印帮助。
	return (prog == "yarn" && !hasVersionOrHelpFlag(args, "-v")) || (querySubs == nil && !hasVersionOrHelpFlag(args))
}

// powerShellFileRuns 只看 -File；-Command 和 -EncodedCommand 的内容已经拆出来单独检查。
func (s *projectCodeScanner) powerShellFileRuns(args []string) bool {
	for i, a := range args {
		if isPowerShellFileFlag(a) && i+1 < len(args) {
			return s.inProject(args[i+1])
		}
	}
	return false
}

func (s *projectCodeScanner) launcherRuns(args []string) bool {
	for i, a := range args {
		if a == "" || strings.HasPrefix(a, "-") || strings.Contains(a, "://") || cmdSwitchRe.MatchString(a) {
			continue
		}
		// start docs/a.txt 只是打开文档，不带扩展名或扩展名可运行的才算。
		if strings.ContainsAny(a, `/\`) && !runnableFileRe.MatchString(a) && filepath.Ext(a) != "" {
			continue
		}
		if (runnableFileRe.MatchString(a) && s.inProject(a)) || s.commandRuns(args[i:], false) {
			return true
		}
	}
	return false
}

// hostRuns 判断解释器这次运行的是不是工作区里的东西：没有写脚本名时它从标准输入读代码，而命令的标准输入默认是空的。
func (s *projectCodeScanner) hostRuns(args []string, inlineFlags string, isShell, piped bool) bool {
	if len(args) == 0 {
		return piped
	}
	for i, a := range args {
		switch {
		case strings.HasPrefix(a, "<<") || (a == "-" && i+1 < len(args) && strings.HasPrefix(args[i+1], "<<")):
			return s.loadsProjectFile(s.source)
		case a == "-m" || a == "-":
			return true
		case isInlineCodeFlag(a, inlineFlags):
			// bash -c 的内容已经拆出来单独检查。
			return !isShell && s.loadsProjectFile(strings.Join(args[i:], " "))
		case strings.HasPrefix(a, "-"):
		case strings.HasPrefix(a, ">") || strings.HasPrefix(a, "2>"):
			return piped
		default:
			return s.inProject(strings.TrimLeft(a, "<"))
		}
	}
	return !hasVersionOrHelpFlag(args, "-v")
}

// variableRuns 处理以变量开头的一段：$PWD/x.sh 和 $PYTHON x.py 看不出实际运行什么，按会运行处理；
// $x = … 的右边由调用方单独检查，$x.Count、$x -eq 1 只是取值。
func (s *projectCodeScanner) variableRuns(raw string, args []string) bool {
	if strings.Contains(raw, "=") {
		return false
	}
	if strings.HasPrefix(raw, "$(") || strings.ContainsAny(raw, `/\`) {
		return true
	}
	return len(args) > 0 && args[0] != "" && !strings.ContainsAny(args[0][:1], "-=+*/|)<>,.")
}

// inProject 判断脚本路径是否落在工作区里；带变量、通配或认不出当前目录时按在里面处理。
func (s *projectCodeScanner) inProject(ref string) bool {
	ref = strings.Trim(ref, "(){},;")
	if ref == "" || strings.ContainsAny(ref, "$%*?`") {
		return true
	}
	expanded := expandShellHomePrefix(ref, s.homeDir)
	if s.dir == "" && !filepath.IsAbs(workspace.NormalizeWindowsPath(expanded, "windows")) && !filepath.IsAbs(expanded) {
		return true
	}
	abs := workspace.ExpandAndAbs(s.dir, filepath.FromSlash(expanded))
	for _, root := range append([]string{s.scope.CWD}, s.scope.ExtraRoots...) {
		if root != "" && workspace.WithinOrIs(root, abs) {
			return true
		}
	}
	return false
}

// isBareScript 判断不带路径的程序名是不是当前目录里的脚本；cmd 会先在当前目录里找。
func (s *projectCodeScanner) isBareScript(name string) bool {
	if s.dir == "" {
		return false
	}
	candidates := []string{name}
	if !runnableFileRe.MatchString(name) {
		candidates = candidates[:0]
		for _, ext := range runnableExts {
			candidates = append(candidates, name+ext)
		}
	}
	// 解析真实路径在 Windows 上较慢，所以先看文件在不在。
	return slices.ContainsFunc(candidates, func(file string) bool {
		return isRegularFile(filepath.Join(s.dir, file)) && s.inProject(file)
	})
}

// loadsProjectFile 判断写在命令里的代码会不会再去加载工作区里的脚本：import 同名模块、require 相对路径、读入脚本文件。
func (s *projectCodeScanner) loadsProjectFile(code string) bool {
	dir := s.dir
	if dir == "" {
		dir = s.scope.CWD
	}
	for _, m := range inlineImportRe.FindAllStringSubmatch(code, -1) {
		for _, name := range strings.FieldsFunc(m[1], func(r rune) bool { return r == ',' || r == ' ' || r == '\t' }) {
			top, _, _ := strings.Cut(name, ".")
			if top == "" {
				continue
			}
			if info, err := os.Stat(filepath.Join(dir, top)); (err == nil && info.IsDir()) || isRegularFile(filepath.Join(dir, top+".py")) {
				return true
			}
		}
	}
	for _, name := range inlineFileNameRe.FindAllString(code, -1) {
		relative := strings.HasPrefix(name, "./") || strings.HasPrefix(name, "../") || strings.HasPrefix(name, `.\`)
		if (relative || runnableFileRe.MatchString(name)) && s.inProject(name) {
			if relative && !runnableFileRe.MatchString(name) && filepath.Ext(name) != "" {
				continue
			}
			if relative || isRegularFile(workspace.ExpandAndAbs(dir, name)) {
				return true
			}
		}
	}
	return false
}

// isInlineCodeFlag 识别 -c、-e 这类内联代码选项，包括与其他短选项写在一起和紧跟代码的写法。
func isInlineCodeFlag(tok, letters string) bool {
	if letters == "" || len(tok) < 2 || tok[0] != '-' {
		return false
	}
	if strings.HasPrefix(tok, "--") {
		name, _, _ := strings.Cut(tok, "=")
		return name == "--eval" || name == "--print" || name == "--command"
	}
	return strings.ContainsAny(tok[1:], letters)
}

func isPowerShellFileFlag(tok string) bool {
	switch strings.ToLower(tok) {
	case "-f", "-file", "/f", "/file":
		return true
	default:
		return false
	}
}

// hasVersionOrHelpFlag 判断是否只在查版本或帮助；-v 在 pytest 等工具里是详细输出，所以由调用方通过 also 决定认不认。
func hasVersionOrHelpFlag(args []string, also ...string) bool {
	for _, a := range args {
		if low := strings.ToLower(a); low == "--version" || low == "-h" || low == "--help" || slices.Contains(also, low) {
			return true
		}
	}
	return false
}

func programName(raw string) string {
	return programExtRe.ReplaceAllString(normalizeProgName(raw), "")
}

func isRegularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// isShellScriptFileCommand 识别只运行一个 Shell 脚本文件的单条命令（bash build.sh、powershell -File build.ps1），不含 -c 和标准输入。
func isShellScriptFileCommand(command string) bool {
	if IsCompoundCommand(command) {
		return false
	}
	words := SplitWords(strings.TrimSpace(command), DialectPowerShell)
	if len(words) < 2 {
		return false
	}
	prog := programName(words[0].Text)
	isPowerShell := prog == "powershell" || prog == "pwsh"
	if !isPowerShell && !shellWrappers[prog] {
		return false
	}
	for _, w := range words[1:] {
		a := strings.ToLower(cleanWord(w.Text))
		switch {
		case isPowerShell && isPowerShellFileFlag(a):
			return true
		case !strings.HasPrefix(a, "-"):
			if !isPowerShell {
				return !strings.ContainsAny(a, "$%*?`")
			}
		case !isPowerShell && isInlineCodeFlag(a, "c"):
			return false
		}
	}
	return false
}
