// risk_delete_open.go 实现精细 rm / Windows 删除豁免（工作区内相对路径与系统/同脉临时子目录）、find -delete 与 macOS open 逃逸判定。
package approval

import (
	"os"
	"path/filepath"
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

// isSafeRecursiveDeleteTarget 判断单个递归删除目标是否满足安全豁免（工作区内具体相对子路径，或系统/同脉临时目录子项）。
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
	// 拦裸通配符（*、./*、/tmp/* 等）。
	if isBareGlob(trimmed) {
		return false
	}
	// 判断是否落在系统临时目录或同脉 scratch 目录的子路径（且不能清空临时根本身）。
	if underScratchOrTempSubpath(t, scope) {
		return true
	}
	// 其余情况必须在已知工作区内、前驱未 cd 越界，且目标为不向上越界的相对路径（不含通配符逃逸）。
	if scope.CWD == "" || !staysInside {
		return false
	}
	if filepath.IsAbs(t) || strings.HasPrefix(slash, "/") {
		return false
	}
	if climbsOut(slash) || strings.ContainsAny(slash, "*?[") {
		return false
	}
	abs := workspace.ExpandAndAbs(scope.CWD, t)
	if !workspace.WithinOrIs(scope.CWD, abs) {
		return false
	}
	// 禁止删除工作区根本身。
	if workspace.Canonical(abs) == workspace.Canonical(scope.CWD) {
		return false
	}
	return true
}

func underScratchOrTempSubpath(raw string, scope workspace.Scope) bool {
	if strings.ContainsAny(raw, "*?[") {
		return false
	}
	if !filepath.IsAbs(raw) && !strings.HasPrefix(raw, "/") {
		return false
	}
	abs := workspace.Canonical(raw)
	roots := []string{"/tmp", "/private/tmp", os.TempDir()}
	roots = append(roots, scope.ScratchDirs...)
	for _, r := range roots {
		if strings.TrimSpace(r) == "" {
			continue
		}
		rc := workspace.Canonical(r)
		if rc != "" && workspace.WithinOrIs(rc, abs) && abs != rc {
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
