// readonly_whitelist.go 实现 sort/rg/fd/yq 只读命令的严格选项白名单校验，拒绝未列出的 --* GNU 长选项缩写与高危短选项。
package approval

import (
	"os"
	"strings"

	"plume/internal/core/workspace"
)

type optionWhitelist struct {
	shortNoArg string
	shortArg   string
	longNoArg  map[string]bool
	longArg    map[string]bool
}

var (
	sortWhitelist = optionWhitelist{
		shortNoArg: "bdfgiMhnRrVcCmsuz",
		shortArg:   "ktS",
		longNoArg: map[string]bool{
			"--ignore-leading-blanks": true, "--dictionary-order": true, "--ignore-case": true,
			"--general-numeric-sort": true, "--human-numeric-sort": true, "--ignore-nonprinting": true,
			"--month-sort": true, "--numeric-sort": true, "--random-sort": true, "--reverse": true,
			"--version-sort": true, "--check": true, "--check=diagnose-first": true,
			"--check=quiet": true, "--check=silent": true, "--merge": true, "--stable": true,
			"--unique": true, "--zero-terminated": true, "--debug": true, "--help": true, "--version": true,
		},
		longArg: map[string]bool{
			"--key": true, "--field-separator": true, "--buffer-size": true,
			"--parallel": true, "--sort": true,
		},
	}

	rgWhitelist = optionWhitelist{
		shortNoArg: "abcFHhiILlnNoPqSsUuvwxz0123456789",
		shortArg:   "ABCegjmMtTEr",
		longNoArg: map[string]bool{
			"--hidden": true, "--no-ignore": true, "--no-ignore-vcs": true, "--no-ignore-dot": true,
			"--no-ignore-global": true, "--no-ignore-parent": true, "--ignore-case": true,
			"--case-sensitive": true, "--smart-case": true, "--fixed-strings": true,
			"--word-regexp": true, "--line-regexp": true, "--invert-match": true, "--line-number": true,
			"--no-line-number": true, "--column": true, "--no-column": true, "--with-filename": true,
			"--no-filename": true, "--heading": true, "--no-heading": true, "--files": true,
			"--files-with-matches": true, "--files-without-match": true, "--count": true,
			"--count-matches": true, "--only-matching": true, "--multiline": true,
			"--multiline-dotall": true, "--pcre2": true, "--text": true, "--binary": true,
			"--quiet": true, "--stats": true, "--json": true, "--vimgrep": true, "--null": true,
			"--null-data": true, "--trim": true, "--no-messages": true, "--no-config": true,
			"--sort-files": true, "--type-list": true, "--passthru": true, "--search-zip": true,
			"--byte-offset": true, "--follow": true, "--one-file-system": true, "--help": true, "--version": true,
		},
		longArg: map[string]bool{
			"--after-context": true, "--before-context": true, "--context": true, "--glob": true,
			"--iglob": true, "--type": true, "--type-not": true, "--type-add": true, "--regexp": true,
			"--max-count": true, "--max-depth": true, "--max-columns": true, "--max-filesize": true,
			"--threads": true, "--color": true, "--colors": true, "--sort": true, "--sortr": true,
			"--encoding": true, "--replace": true, "--context-separator": true,
			"--field-context-separator": true, "--field-match-separator": true,
			"--path-separator": true, "--engine": true,
		},
	}

	fdWhitelist = optionWhitelist{
		shortNoArg: "HIusigFalLp0q1hV",
		shortArg:   "dteEcjS",
		longNoArg: map[string]bool{
			"--hidden": true, "--no-ignore": true, "--no-ignore-vcs": true, "--no-ignore-parent": true,
			"--unrestricted": true, "--case-sensitive": true, "--ignore-case": true, "--glob": true,
			"--regex": true, "--fixed-strings": true, "--full-path": true, "--absolute-path": true,
			"--list-details": true, "--follow": true, "--print0": true, "--prune": true, "--quiet": true,
			"--strip-cwd-prefix": true, "--one-file-system": true, "--show-errors": true,
			"--no-require-git": true, "--help": true, "--version": true,
		},
		longArg: map[string]bool{
			"--max-depth": true, "--min-depth": true, "--exact-depth": true, "--type": true,
			"--extension": true, "--exclude": true, "--max-results": true, "--color": true,
			"--threads": true, "--size": true, "--changed-within": true, "--changed-before": true,
			"--owner": true, "--base-directory": true, "--path-separator": true, "--search-path": true,
			"--ignore-file": true, "--format": true, "--max-buffer-time": true,
		},
	}

	yqWhitelist = optionWhitelist{
		shortNoArg: "rNCMP0jyxcehV",
		shortArg:   "op",
		longNoArg: map[string]bool{
			"--null-input": true, "--no-doc": true, "--colors": true, "--no-colors": true,
			"--prettyPrint": true, "--unwrapScalar": true, "--no-unwrapScalar": true,
			"--nul-output": true, "--exit-status": true, "--front-matter": true,
			"--header-preprocess": true, "--help": true, "--version": true,
		},
		longArg: map[string]bool{
			"--output-format": true, "--input-format": true, "--indent": true, "--expression": true,
			"--csv-separator": true, "--xml-attribute-prefix": true, "--xml-content-name": true,
		},
	}
)

func isReadOnlySortArgs(args []string) bool { return matchOptionWhitelist(args, sortWhitelist) }
func isReadOnlyRgArgs(args []string) bool   { return matchOptionWhitelist(args, rgWhitelist) }
func isReadOnlyFdArgs(args []string) bool   { return matchOptionWhitelist(args, fdWhitelist) }
func isReadOnlyYqArgs(args []string) bool   { return matchOptionWhitelist(args, yqWhitelist) }

func matchOptionWhitelist(args []string, wl optionWhitelist) bool {
	endOpts := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !endOpts && a == "--" {
			endOpts = true
			continue
		}
		if endOpts || !strings.HasPrefix(a, "-") || a == "-" {
			continue
		}
		if strings.HasPrefix(a, "--") {
			if wl.longNoArg[a] {
				continue
			}
			if name, _, hasEq := strings.Cut(a, "="); hasEq {
				if wl.longArg[name] {
					continue
				}
				return false
			}
			if wl.longArg[a] {
				if i+1 >= len(args) {
					return false
				}
				i++
				continue
			}
			return false
		}
		for k := 1; k < len(a); k++ {
			ch := a[k]
			if strings.IndexByte(wl.shortNoArg, ch) >= 0 {
				continue
			}
			if strings.IndexByte(wl.shortArg, ch) >= 0 {
				if k+1 < len(a) {
					break
				}
				if i+1 >= len(args) {
					return false
				}
				i++
				break
			}
			return false
		}
	}
	return true
}

// IsSafeDataDirCopyOut 仅放行单段简单 `cp <dataDir>/non-secret-regular-file <outside>` 只读备份，
// 严禁递归/解软链（-r/-R/-a/-L/-H）以及复制目录、软链、DataDir 根或敏感子文件。
func IsSafeDataDirCopyOut(command string, scope workspace.Scope) bool {
	if scope.DataDir == "" || IsCompoundCommand(command) || CommandWritesDataDir(command, scope) {
		return false
	}
	words := SplitWords(strings.TrimSpace(command), DialectPOSIX)
	if len(words) < 3 {
		return false
	}
	prog := normalizeProgName(words[0].Text)
	if prog != "cp" && prog != "copy" && prog != "copy-item" {
		return false
	}
	var operands []string
	endOpts := false
	for _, w := range words[1:] {
		clean := cleanWord(w.Text)
		if !endOpts && clean == "--" {
			endOpts = true
			continue
		}
		if !endOpts && strings.HasPrefix(clean, "-") {
			if !isSafeCopyOutFlag(clean) {
				return false
			}
			continue
		}
		operands = append(operands, clean)
	}
	if len(operands) < 2 {
		return false
	}
	homeDir, _ := os.UserHomeDir()
	canonDataDir := workspace.Canonical(scope.DataDir)
	for _, srcRaw := range operands[:len(operands)-1] {
		if !isSafeCopyOutSource(srcRaw, scope, homeDir, canonDataDir) {
			return false
		}
	}
	dst := workspace.ExpandAndAbs(scope.CWD, expandShellHomePrefix(operands[len(operands)-1], homeDir))
	if dst == "" || workspace.IsDataDirPath(scope.DataDir, dst) || matchesDataDirAlias(dst, scope.DataDir) {
		return false
	}
	return true
}

func isSafeCopyOutSource(srcRaw string, scope workspace.Scope, homeDir, canonDataDir string) bool {
	if srcRaw == "" || strings.ContainsAny(srcRaw, "*?[$%") {
		return false
	}
	expanded := expandShellHomePrefix(srcRaw, homeDir)
	src := workspace.ExpandAndAbs(scope.CWD, expanded)
	if src == "" {
		return false
	}
	if workspace.IsSecretPath(expanded) || workspace.IsSecretPath(src) || workspace.IsDataDirSecretPath(scope.DataDir, src) {
		return false
	}
	info, err := os.Lstat(src)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return false
	}
	canonSrc := workspace.Canonical(src)
	if canonSrc == "" || (canonDataDir != "" && canonSrc == canonDataDir) {
		return false
	}
	if workspace.IsSecretPath(canonSrc) || workspace.IsDataDirSecretPath(scope.DataDir, canonSrc) {
		return false
	}
	if st, err := os.Stat(canonSrc); err != nil || !st.Mode().IsRegular() {
		return false
	}
	return true
}

func isSafeCopyOutFlag(opt string) bool {
	if len(opt) < 2 || strings.HasPrefix(opt, "--") {
		return false
	}
	for i := 1; i < len(opt); i++ {
		switch opt[i] {
		// 严禁 -r/-R/-a/-L/-H（递归拷贝或解软链），仅允许普通单文件拷贝标志。
		case 'f', 'i', 'n', 'p', 'P', 'v', 'c':
		default:
			return false
		}
	}
	return true
}
