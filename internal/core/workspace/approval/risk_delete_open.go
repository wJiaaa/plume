// risk_delete_open.go 实现精细 rm / Windows 删除豁免（工作区非根子目录相对/绝对路径、子目录非隐藏文件名通配及系统/同脉临时子目录）、find -delete 与 macOS open 逃逸判定。
package approval

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"plume/internal/core/workspace"
	"plume/internal/infra/locales"
)

// assessRM 评估 rm 命令风险：工作区内相对路径及系统/同脉临时目录子项允许豁免，越界、通配、变量与整根清空拦截。
func assessRM(args []string, scope workspace.Scope, staysInside bool) CommandRisk {
	recursive := false
	force := false
	var targets []string
	endOpts := false
	for _, raw := range args {
		tok := cleanWord(raw)
		if !endOpts && tok == "--" {
			endOpts = true
			continue
		}
		if !endOpts && strings.HasPrefix(tok, "-") && tok != "-" {
			if tok == "--recursive" {
				recursive = true
			} else if tok == "--force" {
				force = true
			} else if !strings.HasPrefix(tok, "--") {
				for i := 1; i < len(tok); i++ {
					switch tok[i] {
					case 'r', 'R':
						recursive = true
					case 'f':
						force = true
					}
				}
			}
			continue
		}
		if tok != "" {
			targets = append(targets, tok)
		}
	}
	if len(targets) == 0 {
		if recursive {
			return CommandRisk{Risky: true, Reason: locales.RiskRmRecursive(), AllowAlways: true}
		}
		return CommandRisk{}
	}
	for _, t := range targets {
		if isRootOrHomePath(t) {
			return CommandRisk{Risky: true, Reason: locales.RiskRmRecursive(), AllowAlways: false}
		}
	}
	if recursive {
		for _, t := range targets {
			if !isSafeRecursiveDeleteTarget(t, scope, staysInside) {
				return CommandRisk{Risky: true, Reason: locales.RiskRmRecursive(), AllowAlways: true}
			}
		}
		return CommandRisk{}
	}
	if force {
		for _, t := range targets {
			if strings.ContainsAny(t, "*?[") && !isSafeRecursiveDeleteTarget(t, scope, staysInside) {
				return CommandRisk{Risky: true, Reason: locales.RiskRmRecursive(), AllowAlways: true}
			}
		}
	}
	return CommandRisk{}
}

// assessWindowsDelete 评估 Windows/PowerShell 递归删除命令风险，复用与 rm -r 同口径的豁免与拦截判定。
func assessWindowsDelete(prog string, args []string, scope workspace.Scope, staysInside bool) CommandRisk {
	recursive := false
	var targets []string
	for _, raw := range args {
		tok := cleanWord(raw)
		low := strings.ToLower(tok)
		if low == "/s" || low == "-r" || low == "-recurse" || strings.HasPrefix(low, "-recur") {
			recursive = true
			continue
		}
		if strings.HasPrefix(tok, "-") || strings.HasPrefix(tok, "/") {
			continue
		}
		if tok != "" {
			targets = append(targets, tok)
		}
	}
	if !recursive {
		return CommandRisk{}
	}
	if len(targets) == 0 {
		return CommandRisk{Risky: true, Reason: locales.RiskRmRecursive(), AllowAlways: true}
	}
	for _, t := range targets {
		if isRootOrHomePath(t) || !isSafeRecursiveDeleteTarget(t, scope, staysInside) {
			return CommandRisk{Risky: true, Reason: locales.RiskRmRecursive(), AllowAlways: true}
		}
	}
	return CommandRisk{}
}

// isSafeRecursiveDeleteTarget 判断单个删除目标是否满足安全豁免：
// 1. 经规范化且无软链逃逸后严格落在当前工作区非根子目录（排除工作区根、.git、.plume）内的相对或绝对路径；
// 2. 该类工作区非根子目录下的非隐藏、非裸通配、非密钥文件名通配删除（如 dist/*.js）；
// 3. 系统临时目录或同脉 scratch 目录下的具体子项（排除工作区根/.git/.plume 及非临时 DataDir）。
func isSafeRecursiveDeleteTarget(raw string, scope workspace.Scope, staysInside bool) bool {
	t := strings.TrimSpace(raw)
	// 拒绝变量展开、波浪号、xargs 占位符 {} 与花括号展开 {a,b}。
	if t == "" || strings.ContainsAny(t, "$%{}") || strings.HasPrefix(t, "~") {
		return false
	}
	slash := filepath.ToSlash(t)
	trimmed := strings.TrimRight(slash, "/")
	if trimmed == "" || trimmed == "." || trimmed == ".." || strings.HasSuffix(trimmed, "/.") || strings.HasSuffix(trimmed, "/..") {
		return false
	}
	// 拦裸通配符（*、./*、/tmp/*、dist/* 等）。
	if isBareGlob(trimmed) {
		return false
	}
	if strings.ContainsAny(slash, "*?[") {
		return isSafeWorkspaceSubdirGlobTarget(t, scope, staysInside)
	}
	if isForbiddenWorkspaceOrDataDelete(t, scope) {
		return false
	}
	if isSafeWorkspaceSubdirTarget(t, scope, staysInside) {
		return true
	}
	return underScratchOrTempSubpath(t, scope)
}

func isForbiddenWorkspaceOrDataDelete(target string, scope workspace.Scope) bool {
	if scope.CWD != "" {
		if _, escaped := workspace.CheckSymlinkWriteEscape(scope, target); escaped {
			return true
		}
	}
	pair, ok := workspace.ExpandPathPair(scope.CWD, target)
	abs := pair.Canon
	if !ok || abs == "" {
		return true
	}
	if workspace.IsProjectPlumeConfigPath(abs) || workspace.IsProjectSensitiveConfigPath(abs) {
		return true
	}
	if scope.DataDir != "" && workspace.IsDataDirPath(scope.DataDir, abs) && !workspace.IsScratchPath(scope.ScratchDirs, abs) {
		return true
	}
	if scope.CWD != "" {
		cwdCanon := workspace.Canonical(scope.CWD)
		cwdClean := filepath.Clean(scope.CWD)
		if sameCanonicalPath(abs, cwdCanon) {
			return true
		}
		if (workspace.WithinOrIs(cwdCanon, abs) && isProtectedWorkspaceSubpath(cwdCanon, abs)) ||
			isProtectedLexicalWorkspaceSubpath(cwdClean, cwdCanon, pair.Lexical) {
			return true
		}
	}
	return false
}

// isSafeWorkspaceSubdirTarget 判断非通配路径是否无软链逃逸且严格落在当前工作区非根子目录（排除根、.git、.plume）。
func isSafeWorkspaceSubdirTarget(raw string, scope workspace.Scope, staysInside bool) bool {
	if scope.CWD == "" || strings.ContainsAny(raw, "*?[") {
		return false
	}
	slash := filepath.ToSlash(strings.TrimSpace(raw))
	isAbs := filepath.IsAbs(raw) || strings.HasPrefix(slash, "/")
	if !isAbs {
		if !staysInside || climbsOut(slash) {
			return false
		}
	}
	if _, escaped := workspace.CheckSymlinkWriteEscape(scope, raw); escaped {
		return false
	}
	cwdCanon := workspace.Canonical(scope.CWD)
	cwdClean := filepath.Clean(scope.CWD)
	pair, ok := workspace.ExpandPathPair(scope.CWD, raw)
	abs := pair.Canon
	if !ok || cwdCanon == "" || abs == "" || !workspace.WithinOrIs(cwdCanon, abs) || sameCanonicalPath(abs, cwdCanon) {
		return false
	}
	if isProtectedWorkspaceSubpath(cwdCanon, abs) || isProtectedLexicalWorkspaceSubpath(cwdClean, cwdCanon, pair.Lexical) {
		return false
	}
	if workspace.IsSecretPath(abs) || workspace.IsPersistenceOrCredWritePath(pair.Lexical) || workspace.IsPersistenceOrCredWritePath(abs) ||
		workspace.IsProjectPlumeConfigPath(abs) || workspace.IsProjectSensitiveConfigPath(abs) {
		return false
	}
	return true
}

// isSafeWorkspaceSubdirGlobTarget 放行工作区非根子目录下的非隐藏文件名通配删除（如 dist/*.js、/abs/cwd/dist/*.js），
// 根级 */*.go/.*、目录段含通配、隐藏文件通配（.* / .env*）及密钥通配一律拦截。
func isSafeWorkspaceSubdirGlobTarget(raw string, scope workspace.Scope, staysInside bool) bool {
	slash := filepath.ToSlash(strings.TrimSpace(raw))
	if strings.HasSuffix(slash, "/") {
		return false
	}
	lastSlash := strings.LastIndexByte(slash, '/')
	if lastSlash <= 0 {
		return false
	}
	dirPart := slash[:lastSlash]
	basePart := slash[lastSlash+1:]
	if dirPart == "" || dirPart == "." || dirPart == ".." || strings.ContainsAny(dirPart, "*?[") {
		return false
	}
	if basePart == "" || basePart == "." || basePart == ".." || strings.HasPrefix(basePart, ".") {
		return false
	}
	if strings.Contains(basePart, "**") || isBareGlob(basePart) || !hasGlobLiteralChar(basePart) {
		return false
	}
	if matchesSecretGlob(slash) || matchesSecretGlob(basePart) {
		return false
	}
	return isSafeWorkspaceSubdirTarget(filepath.FromSlash(dirPart), scope, staysInside)
}

func hasGlobLiteralChar(base string) bool {
	inClass := false
	for i := 0; i < len(base); i++ {
		ch := base[i]
		if inClass {
			if ch == ']' {
				inClass = false
			}
			continue
		}
		switch ch {
		case '*', '?':
			continue
		case '[':
			inClass = true
			continue
		default:
			if ch != '.' {
				return true
			}
		}
	}
	return false
}

func isProtectedLexicalWorkspaceSubpath(cwdClean, cwdCanon, lexical string) bool {
	if lexical == "" {
		return false
	}
	for _, root := range []string{cwdClean, cwdCanon} {
		if root == "" {
			continue
		}
		rCmp, lCmp := root, lexical
		if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
			rCmp = strings.ToLower(rCmp)
			lCmp = strings.ToLower(lCmp)
		}
		rel, err := filepath.Rel(rCmp, lCmp)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			continue
		}
		if isProtectedWorkspaceSubpath(root, lexical) {
			return true
		}
	}
	return false
}

func isProtectedWorkspaceSubpath(cwdCanon, abs string) bool {
	cCmp, aCmp := cwdCanon, abs
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		cCmp = strings.ToLower(cCmp)
		aCmp = strings.ToLower(aCmp)
	}
	rel, err := filepath.Rel(cCmp, aCmp)
	if err != nil || rel == "." || rel == "" || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return true
	}
	for _, seg := range strings.Split(filepath.ToSlash(rel), "/") {
		low := strings.ToLower(seg)
		if low == ".git" || low == ".plume" || low == ".claude" {
			return true
		}
	}
	return false
}

func hasDirSegment(raw, name string) bool {
	if strings.TrimSpace(raw) == "" {
		return false
	}
	lowName := strings.ToLower(name)
	for _, seg := range strings.Split(filepath.ToSlash(filepath.Clean(raw)), "/") {
		if strings.ToLower(seg) == lowName {
			return true
		}
	}
	return false
}

// hasProtectedDirSegment 同时检查未解软链词法路径与规范路径是否包含受保护目录段，
// 防止通过 <ws>/.plume -> plain 或反向软链绕过目录级写保护。
func hasProtectedDirSegment(raw, name string) bool {
	return hasDirSegment(raw, name) || hasDirSegment(workspace.Canonical(raw), name)
}

func sameCanonicalPath(a, b string) bool {
	ac := workspace.Canonical(a)
	bc := workspace.Canonical(b)
	if ac == "" || bc == "" {
		return false
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		return strings.EqualFold(ac, bc)
	}
	return ac == bc
}

func underScratchOrTempSubpath(raw string, scope workspace.Scope) bool {
	if strings.ContainsAny(raw, "*?[") {
		return false
	}
	if !filepath.IsAbs(raw) && !strings.HasPrefix(raw, "/") {
		return false
	}
	abs := workspace.Canonical(raw)
	if hasProtectedDirSegment(abs, ".plume") || workspace.IsProjectPlumeConfigPath(abs) {
		return false
	}
	roots := []string{"/tmp", "/private/tmp", os.TempDir()}
	roots = append(roots, scope.ScratchDirs...)
	for _, r := range roots {
		if strings.TrimSpace(r) == "" {
			continue
		}
		rc := workspace.Canonical(r)
		if rc != "" && workspace.WithinOrIs(rc, abs) && !sameCanonicalPath(abs, rc) {
			return true
		}
	}
	return false
}

func isBareGlob(slash string) bool {
	base := filepath.Base(slash)
	if base == "*" || base == "**" || base == "*.*" {
		return true
	}
	return false
}

func isRootOrHomePath(raw string) bool {
	t := strings.TrimSpace(filepath.ToSlash(raw))
	return t == "/" || t == "~" || t == "~/" || t == `\` || (len(t) == 3 && t[1] == ':' && t[2] == '/')
}

func climbsOut(slash string) bool {
	depth := 0
	for _, part := range strings.Split(slash, "/") {
		switch part {
		case "", ".":
		case "..":
			depth--
			if depth < 0 {
				return true
			}
		default:
			depth++
		}
	}
	return false
}

// assessXargs 拦截将标准输入动态目标送入删除器（rm/unlink/rmdir/shred/remove-item）的 xargs 调用。
func assessXargs(args []string) CommandRisk {
	i := 0
	for i < len(args) {
		tok := cleanWord(args[i])
		if tok == "--" {
			i++
			break
		}
		if strings.HasPrefix(tok, "-") && tok != "-" {
			i++
			if wrapperTakesValue("xargs", tok) && i < len(args) {
				i++
			}
			continue
		}
		break
	}
	if i >= len(args) {
		return CommandRisk{}
	}
	inner := normalizeProgName(args[i])
	if inner == "rm" || inner == "rmdir" || inner == "unlink" || inner == "shred" || windowsDeleters[inner] {
		return CommandRisk{Risky: true, Reason: locales.RiskRmRecursive(), AllowAlways: false}
	}
	return CommandRisk{}
}

// assessFind 评估 find 命令：-exec/-execdir/-ok/-okdir/-fprint/-fls 一律拦截；
// -delete 仅当不含 -o/-or、出现在首个筛选谓词之后且起点落在工作区/临时子路径内时放行。
func assessFind(args []string, scope workspace.Scope, staysInside bool) CommandRisk {
	hasDelete := false
	hasFilterBeforeDelete := false
	hasOrExpr := false
	hasFilter := false
	var startPaths []string
	readingStarts := true
	for i := 0; i < len(args); i++ {
		tok := cleanWord(args[i])
		low := strings.ToLower(tok)
		if readingStarts {
			if tok == "-H" || tok == "-L" || tok == "-P" || strings.HasPrefix(tok, "-O") {
				continue
			}
			if tok == "-D" && i+1 < len(args) {
				i++
				continue
			}
			if strings.HasPrefix(tok, "-") || tok == "!" || tok == "(" {
				readingStarts = false
			} else if tok != "" {
				startPaths = append(startPaths, tok)
				continue
			}
		}
		switch low {
		case "-exec", "-execdir", "-ok", "-okdir", "-fprint", "-fprint0", "-fprintf", "-fls":
			return CommandRisk{Risky: true, Reason: locales.RiskFindDelete(), AllowAlways: true}
		case "-o", "-or":
			hasOrExpr = true
		case "-delete":
			hasDelete = true
			if !hasFilter {
				return CommandRisk{Risky: true, Reason: locales.RiskFindDelete(), AllowAlways: true}
			}
			hasFilterBeforeDelete = true
		default:
			if findFilters[low] {
				hasFilter = true
			}
		}
	}
	if !hasDelete {
		return CommandRisk{}
	}
	if !hasFilterBeforeDelete || hasOrExpr {
		return CommandRisk{Risky: true, Reason: locales.RiskFindDelete(), AllowAlways: true}
	}
	if len(startPaths) == 0 {
		startPaths = []string{"."}
	}
	for _, p := range startPaths {
		if p == "." {
			if scope.CWD == "" || !staysInside {
				return CommandRisk{Risky: true, Reason: locales.RiskFindDelete(), AllowAlways: true}
			}
			continue
		}
		if !isSafeRecursiveDeleteTarget(p, scope, staysInside) {
			return CommandRisk{Risky: true, Reason: locales.RiskFindDelete(), AllowAlways: true}
		}
	}
	return CommandRisk{}
}

// assessOpen 评估 macOS open 命令：拦截应用启动/组合短选项/环境变量标志、可执行/安装包扩展名（含尾斜杠）、无扩展名文件与非常规 URL 协议。
func assessOpen(args []string, scope workspace.Scope) CommandRisk {
	endOpts := false
	for i := 0; i < len(args); i++ {
		tok := cleanWord(args[i])
		low := strings.ToLower(tok)
		if !endOpts && tok == "--" {
			endOpts = true
			continue
		}
		if !endOpts && strings.HasPrefix(tok, "-") && tok != "-" {
			if isOpenLaunchOption(low) {
				return CommandRisk{Risky: true, Reason: locales.RiskOpenLaunch(), AllowAlways: false}
			}
			continue
		}
		if hasURLScheme(tok) {
			if !strings.HasPrefix(low, "http://") && !strings.HasPrefix(low, "https://") && !strings.HasPrefix(low, "mailto:") {
				return CommandRisk{Risky: true, Reason: locales.RiskOpenLaunch(), AllowAlways: false}
			}
			continue
		}
		trimmed := strings.TrimRight(tok, `/\`)
		ext := strings.ToLower(filepath.Ext(trimmed))
		if openExecExts[ext] {
			return CommandRisk{Risky: true, Reason: locales.RiskOpenLaunch(), AllowAlways: false}
		}
		if ext == "" {
			abs := workspace.ExpandAndAbs(scope.CWD, tok)
			if info, err := os.Stat(abs); err != nil || !info.IsDir() {
				return CommandRisk{Risky: true, Reason: locales.RiskOpenLaunch(), AllowAlways: false}
			}
		}
	}
	return CommandRisk{}
}

func isOpenLaunchOption(low string) bool {
	if openLaunchFlags[low] {
		return true
	}
	for flag := range openLaunchFlags {
		if strings.HasPrefix(low, flag+"=") {
			return true
		}
	}
	// 解析组合短选项及贴合值写法（如 -ga、-aTerminal、-bcom.apple.Terminal、-gn）。
	if strings.HasPrefix(low, "-") && !strings.HasPrefix(low, "--") && len(low) >= 2 {
		if strings.HasPrefix(low, "-a") || strings.HasPrefix(low, "-b") {
			return true
		}
		for i := 1; i < len(low); i++ {
			switch low[i] {
			case 'a', 'b', 'n':
				return true
			}
		}
	}
	return false
}

func hasURLScheme(tok string) bool {
	colon := strings.IndexByte(tok, ':')
	if colon <= 1 {
		return false
	}
	// 排除 Windows 盘符（如 C:\... / C:/...）。
	if colon == 1 {
		return false
	}
	for i := 0; i < colon; i++ {
		c := tok[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := c >= '0' && c <= '9'
		if i == 0 && !isAlpha {
			return false
		}
		if !isAlpha && !isDigit && c != '+' && c != '-' && c != '.' {
			return false
		}
	}
	return true
}
