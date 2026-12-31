// resolve_paths_hints.go 实现声明式 BinarySearchHint 校验与展开、受控通配扫描以及自然版本号降序排序。
package procstdio

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/workspace"
)

const maxExpandedDirsPerHint = 64

type systemAnchorRoots struct {
	applications string
	opt          string
	usrLocal     string
}

var searchHintSystemRoots = systemAnchorRoots{
	applications: "/Applications",
	opt:          "/opt",
	usrLocal:     "/usr/local",
}

// ExpandSearchHints 严格校验并展开一组声明式 BinarySearchHint，遇到任何越界或非法提示立即拒绝。
func ExpandSearchHints(hints []pluginapi.BinarySearchHint, goos string, env map[string]string) ([]string, error) {
	if len(hints) > pluginapi.MaxSearchHintsPerCap {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("searchHints exceeds limit %d", pluginapi.MaxSearchHintsPerCap))
	}
	isWin := goos == "windows"
	seen := make(map[string]struct{}, len(hints))
	var out []string
	for _, h := range hints {
		dirs, err := ExpandSearchHint(h, goos, env)
		if err != nil {
			return nil, err
		}
		for _, d := range dirs {
			key := d
			if isWin {
				key = strings.ToLower(d)
			}
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, d)
		}
	}
	return out, nil
}

// ExpandSearchHint 严格校验单条搜索提示（拒绝 ..、绝对路径、控制字符与非法根锚点）并在受控根锚点内展开相对路径或通配目录。
func ExpandSearchHint(hint pluginapi.BinarySearchHint, goos string, env map[string]string) ([]string, error) {
	if err := validateRuntimeSearchHint(hint); err != nil {
		return nil, err
	}
	if hint.OS != "" && hint.OS != goos {
		return nil, nil
	}
	isWin := goos == "windows"
	bases := resolveSearchHintRootDirs(hint.Root, goos, env)
	var out []string
	for _, base := range bases {
		cleanBase := filepath.Clean(base)
		startDir := cleanBase
		if hint.Subpath != "" {
			joined := filepath.Clean(filepath.Join(cleanBase, filepath.FromSlash(hint.Subpath)))
			if !workspace.RelPathWithinStrict(cleanBase, joined) {
				return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("searchHint subpath %q escapes root %s", hint.Subpath, hint.Root))
			}
			startDir = joined
		}
		if hint.Glob == "" {
			out = append(out, startDir)
			continue
		}
		matched := expandRelativeGlob(cleanBase, startDir, hint.Glob, isWin, maxExpandedDirsPerHint-len(out))
		out = append(out, matched...)
		if len(out) >= maxExpandedDirsPerHint {
			break
		}
	}
	return out, nil
}

func validateRuntimeSearchHint(h pluginapi.BinarySearchHint) error {
	if !pluginapi.ValidSearchHintRoot(h.Root) {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unsupported searchHint root %q", h.Root))
	}
	if h.OS != "" && h.OS != "darwin" && h.OS != "linux" && h.OS != "windows" {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unsupported searchHint os %q", h.OS))
	}
	if h.Root != pluginapi.SearchHintRootPath && h.Subpath == "" && h.Glob == "" {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("searchHint root %q requires subpath or glob", h.Root))
	}
	if h.Subpath != "" {
		if !pluginapi.IsSafeRelativePath(h.Subpath) || strings.ContainsAny(h.Subpath, "*?[]") {
			return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("invalid searchHint subpath %q", h.Subpath))
		}
	}
	if h.Glob != "" {
		if !pluginapi.IsSafeRelativePath(h.Glob) || strings.Contains(h.Glob, "**") {
			return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("invalid searchHint glob %q", h.Glob))
		}
		wild := 0
		for _, seg := range strings.Split(h.Glob, "/") {
			if strings.Contains(seg, "..") {
				return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("invalid searchHint glob %q", h.Glob))
			}
			if strings.ContainsAny(seg, "*?[") {
				wild++
				if wild > 2 {
					return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("searchHint glob %q exceeds wildcard segment limit", h.Glob))
				}
			}
		}
	}
	return nil
}

func resolveSearchHintRootDirs(root pluginapi.SearchHintRoot, goos string, env map[string]string) []string {
	isWin := goos == "windows"
	switch root {
	case pluginapi.SearchHintRootHome:
		if home := resolveHomeDirForOS(goos, env); home != "" {
			return []string{home}
		}
	case pluginapi.SearchHintRootPath:
		raw := envGetCaseAware(env, "PATH", isWin)
		var out []string
		for _, p := range splitPathListForOS(raw, goos) {
			if dir := normalizePathDir(p, isWin); dir != "" {
				out = append(out, dir)
			}
		}
		return out
	case pluginapi.SearchHintRootApplications:
		if goos == "darwin" && searchHintSystemRoots.applications != "" {
			return []string{searchHintSystemRoots.applications}
		}
	case pluginapi.SearchHintRootLocalAppData:
		if v := normalizePathDir(envGetCaseAware(env, "LOCALAPPDATA", true), true); v != "" {
			return []string{v}
		}
	case pluginapi.SearchHintRootProgramFiles:
		if v := normalizePathDir(envGetCaseAware(env, "ProgramFiles", true), true); v != "" {
			return []string{v}
		}
	case pluginapi.SearchHintRootOpt:
		if !isWin && searchHintSystemRoots.opt != "" {
			return []string{searchHintSystemRoots.opt}
		}
	case pluginapi.SearchHintRootUsrLocal:
		if !isWin && searchHintSystemRoots.usrLocal != "" {
			return []string{searchHintSystemRoots.usrLocal}
		}
	}
	return nil
}

func expandRelativeGlob(anchorBase, startDir, glob string, caseInsensitive bool, limit int) []string {
	if limit <= 0 {
		return nil
	}
	segs := strings.Split(glob, "/")
	current := []string{startDir}
	for _, seg := range segs {
		isWild := strings.ContainsAny(seg, "*?[")
		next := make([]string, 0, len(current))
		for _, dir := range current {
			if !isWild {
				cand := filepath.Clean(filepath.Join(dir, seg))
				if workspace.RelPathWithinStrict(anchorBase, cand) && isExistingDir(cand) {
					next = append(next, cand)
				}
				continue
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				continue
			}
			var matched []string
			for _, entry := range entries {
				name := entry.Name()
				if !matchGlobSegment(seg, name, caseInsensitive) {
					continue
				}
				if entry.IsDir() || isExistingDir(filepath.Join(dir, name)) {
					matched = append(matched, name)
				}
			}
			slices.SortFunc(matched, compareNaturalVersionDesc)
			for _, name := range matched {
				cand := filepath.Clean(filepath.Join(dir, name))
				if workspace.RelPathWithinStrict(anchorBase, cand) {
					next = append(next, cand)
					if len(next) >= limit {
						break
					}
				}
			}
			if len(next) >= limit {
				break
			}
		}
		current = next
		if len(current) == 0 {
			break
		}
	}
	return current
}

func matchGlobSegment(pattern, name string, caseInsensitive bool) bool {
	if caseInsensitive {
		pattern = strings.ToLower(pattern)
		name = strings.ToLower(name)
	}
	ok, err := path.Match(pattern, name)
	return err == nil && ok
}

func scanVersionedSubdirs(parent string, tail ...string) []string {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return nil
	}
	var names []string
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || isExistingDir(filepath.Join(parent, name)) {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	slices.SortFunc(names, compareNaturalVersionDesc)
	dirs := make([]string, 0, len(names))
	for _, name := range names {
		cand := filepath.Join(append([]string{parent, name}, tail...)...)
		if isExistingDir(cand) {
			dirs = append(dirs, cand)
		}
	}
	return dirs
}

func isExistingDir(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

// compareNaturalVersionDesc 按自然版本号降序比较目录名（v0.10.2 > v0.9.9，正式版 > 预发布版，版本目录优先于非版本目录）。
func compareNaturalVersionDesc(a, b string) int {
	aNorm, aVer := normalizeVersionCandidate(a)
	bNorm, bVer := normalizeVersionCandidate(b)
	if aVer != bVer {
		if aVer {
			return -1
		}
		return 1
	}
	if aVer {
		aMain, aPre, aHasPre := strings.Cut(aNorm, "-")
		bMain, bPre, bHasPre := strings.Cut(bNorm, "-")
		if c := compareNaturalChunksDesc(aMain, bMain); c != 0 {
			return c
		}
		if aHasPre != bHasPre {
			if !aHasPre {
				return -1
			}
			return 1
		}
		if aHasPre {
			if c := compareNaturalChunksDesc(aPre, bPre); c != 0 {
				return c
			}
		}
	} else if c := compareNaturalChunksDesc(a, b); c != 0 {
		return c
	}
	return strings.Compare(b, a)
}

func normalizeVersionCandidate(s string) (string, bool) {
	if len(s) >= 2 && (s[0] == 'v' || s[0] == 'V') && isASCIIDigit(s[1]) {
		return s[1:], true
	}
	if len(s) >= 1 && isASCIIDigit(s[0]) {
		return s, true
	}
	return s, false
}

func compareNaturalChunksDesc(a, b string) int {
	ia, ib := 0, 0
	for ia < len(a) && ib < len(b) {
		da, db := isASCIIDigit(a[ia]), isASCIIDigit(b[ib])
		if da && db {
			naStart, nbStart := ia, ib
			for ia < len(a) && isASCIIDigit(a[ia]) {
				ia++
			}
			for ib < len(b) && isASCIIDigit(b[ib]) {
				ib++
			}
			na := strings.TrimLeft(a[naStart:ia], "0")
			nb := strings.TrimLeft(b[nbStart:ib], "0")
			if len(na) != len(nb) {
				if len(na) > len(nb) {
					return -1
				}
				return 1
			}
			if na != nb {
				if na > nb {
					return -1
				}
				return 1
			}
			continue
		}
		if a[ia] != b[ib] {
			if a[ia] > b[ib] {
				return -1
			}
			return 1
		}
		ia++
		ib++
	}
	if len(a)-ia != len(b)-ib {
		if len(a)-ia > len(b)-ib {
			return -1
		}
		return 1
	}
	return 0
}

func isASCIIDigit(c byte) bool { return c >= '0' && c <= '9' }
