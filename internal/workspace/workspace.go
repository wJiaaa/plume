// Package workspace 守护模型读写本机文件时的安全边界：
// 1. 路径规范化（逐段解析已存在祖先的符号链接，防软链逃逸）
// 2. 密钥文件与 Plume 数据目录保护（始终需人工批准，禁止放宽）
// 3. 统一的读写判定（工作区主目录可读写，项目额外源目录可读，工作区外需审批）
package workspace

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"plume/internal/locales"
)

// Verdict 表示一次路径访问判定结果。
type Verdict string

const (
	VerdictAllow Verdict = "allow"
	VerdictAsk   Verdict = "ask"
)

// Decision 描述一次读写边界判定结果。
type Decision struct {
	Verdict Verdict
	Path    string
	Reason  string
	// MustAskHuman 为真时即使处于完全访问模式也必须由人点头，且不可「以后不再问」。
	MustAskHuman bool
	AllowAlways  bool
}

// Scope 描述一次会话的文件边界范围。
type Scope struct {
	CWD        string
	ExtraRoots []string
	DataDir    string
}

var secretPathPattern = regexp.MustCompile(`(?i)(?:^|[/\\])(?:\.plume(?:-mygo)?[/\\](?:settings\.json|credentials\.json|vault\.key|magpie[/\\]credentials\.json|plugin-data[/\\][^/\\]+[/\\]credentials\.json)|\.ssh[/\\]id_[A-Za-z0-9_.-]+|\.aws[/\\]credentials|\.gnupg(?:[/\\]|$)|\.netrc|\.config[/\\]gh[/\\]hosts\.yml|\.kube[/\\]config)(?:$|[/\\])`)

// ExpandAndAbs 将相对路径按 cwd 解析并展开开头的 ~。
func ExpandAndAbs(cwd, raw string) string {
	abs, _ := expandAndAbsChecked(cwd, raw)
	return abs
}

func expandAndAbsChecked(cwd, raw string) (string, bool) {
	p := strings.TrimSpace(raw)
	if p == "" {
		if cwd != "" {
			return canonicalDepth(cwd, 0)
		}
		if wd, err := os.Getwd(); err == nil {
			return canonicalDepth(wd, 0)
		}
		return ".", true
	}
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			p = filepath.Join(home, p[1:])
		}
	}
	if !filepath.IsAbs(p) && cwd != "" {
		p = filepath.Join(cwd, p)
	}
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	return canonicalDepth(p, 0)
}

// Canonical 解析路径中的真实符号链接（包含断裂软链），防止通过软链父目录或未落盘软链目标逃逸工作区。
func Canonical(p string) string {
	res, _ := canonicalDepth(p, 0)
	return res
}

func canonicalDepth(p string, depth int) (string, bool) {
	clean := filepath.Clean(p)
	if depth >= 16 {
		return clean, false
	}
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		return filepath.Clean(resolved), true
	}
	// 向上找最近存在的节点：若本身是断裂符号链接，先规范化其父目录再展开相对指向，避免 .. 错消在软链目录名上。
	var tail []string
	cur := clean
	for {
		if info, err := os.Lstat(cur); err == nil && info.Mode()&os.ModeSymlink != 0 {
			if linkTarget, rerr := os.Readlink(cur); rerr == nil {
				if !filepath.IsAbs(linkTarget) {
					parentCanon, ok := canonicalDepth(filepath.Dir(cur), depth+1)
					if !ok {
						return clean, false
					}
					linkTarget = filepath.Join(parentCanon, linkTarget)
				}
				for i := len(tail) - 1; i >= 0; i-- {
					linkTarget = filepath.Join(linkTarget, tail[i])
				}
				return canonicalDepth(linkTarget, depth+1)
			}
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return clean, true
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			return filepath.Clean(resolved), true
		}
	}
}

// WithinOrIs 判断 target 是否等于 root 或位于 root 目录内（按整段目录边界比较，/a/bc 不在 /a/b 内）。
// 在 macOS/Windows 默认大小写不敏感文件系统上按不区分大小写比较，防止大小写变体绕过目录边界。
func WithinOrIs(root, target string) bool {
	if root == "" || target == "" {
		return false
	}
	r, okR := canonicalDepth(root, 0)
	t, okT := canonicalDepth(target, 0)
	if !okR || !okT {
		return false
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		r = strings.ToLower(r)
		t = strings.ToLower(t)
	}
	if r == t {
		return true
	}
	rel, err := filepath.Rel(r, t)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// IsSecretPath 判断路径是否命中敏感凭据/私钥文件。
func IsSecretPath(path string) bool {
	return secretPathPattern.MatchString(filepath.ToSlash(Canonical(path)))
}

// IsDataDirPath 判断路径是否落在 Plume 自身数据目录内。
func IsDataDirPath(dataDir, target string) bool {
	if dataDir == "" {
		return false
	}
	return WithinOrIs(dataDir, target)
}

func isSystemReadRoot(target string) bool {
	t := Canonical(target)
	sysRoots := []string{"/usr", "/bin", "/sbin", "/opt", "/etc", "/Library", "/System", "/tmp", "/private/tmp", os.TempDir()}
	for _, root := range sysRoots {
		if root != "" && WithinOrIs(root, t) {
			return true
		}
	}
	return false
}

// CheckRead 判定读取 target 是否直接放行或需要人工确认。
func CheckRead(scope Scope, target string) Decision {
	abs, ok := expandAndAbsChecked(scope.CWD, target)
	if !ok {
		return Decision{
			Verdict:      VerdictAsk,
			Path:         abs,
			Reason:       locales.WorkspaceReadOutside(),
			MustAskHuman: true,
			AllowAlways:  false,
		}
	}
	if IsDataDirPath(scope.DataDir, abs) {
		return Decision{
			Verdict:      VerdictAsk,
			Path:         abs,
			Reason:       locales.WorkspaceReadSecret(),
			MustAskHuman: true,
			AllowAlways:  false,
		}
	}
	if IsSecretPath(abs) {
		return Decision{
			Verdict:      VerdictAsk,
			Path:         abs,
			Reason:       locales.WorkspaceReadSecret(),
			MustAskHuman: true,
			AllowAlways:  false,
		}
	}
	if scope.CWD != "" && WithinOrIs(scope.CWD, abs) {
		return Decision{Verdict: VerdictAllow, Path: abs}
	}
	for _, extra := range scope.ExtraRoots {
		if extra != "" && WithinOrIs(extra, abs) {
			return Decision{Verdict: VerdictAllow, Path: abs}
		}
	}
	if isSystemReadRoot(abs) {
		return Decision{Verdict: VerdictAllow, Path: abs}
	}
	return Decision{
		Verdict:     VerdictAsk,
		Path:        abs,
		Reason:      locales.WorkspaceReadOutside(),
		AllowAlways: true,
	}
}

// CheckWrite 判定写入/修改 target 的边界。
// 命中 Plume 数据目录或密钥文件时，任何权限档都必须人工确认且不允许「以后不再问」。
func CheckWrite(scope Scope, target string) Decision {
	abs, ok := expandAndAbsChecked(scope.CWD, target)
	if !ok {
		return Decision{
			Verdict:      VerdictAsk,
			Path:         abs,
			Reason:       locales.WorkspaceWriteOutside(),
			MustAskHuman: true,
			AllowAlways:  false,
		}
	}
	if IsDataDirPath(scope.DataDir, abs) {
		return Decision{
			Verdict:      VerdictAsk,
			Path:         abs,
			Reason:       locales.WorkspaceWriteDataDir(),
			MustAskHuman: true,
			AllowAlways:  false,
		}
	}
	if IsSecretPath(abs) {
		return Decision{
			Verdict:      VerdictAsk,
			Path:         abs,
			Reason:       locales.WorkspaceWriteSecret(),
			MustAskHuman: true,
			AllowAlways:  false,
		}
	}
	if scope.CWD != "" && WithinOrIs(scope.CWD, abs) {
		return Decision{Verdict: VerdictAllow, Path: abs, AllowAlways: true}
	}
	return Decision{
		Verdict:     VerdictAsk,
		Path:        abs,
		Reason:      locales.WorkspaceWriteOutside(),
		AllowAlways: true,
	}
}

// DisplayPath 将绝对路径格式化为相对 cwd 的简洁展示形式（不在 cwd 内时返回原路径）。
func DisplayPath(cwd, abs string) string {
	if cwd == "" {
		return abs
	}
	if WithinOrIs(cwd, abs) {
		if rel, err := filepath.Rel(Canonical(cwd), Canonical(abs)); err == nil && rel != "" {
			return rel
		}
	}
	return abs
}
