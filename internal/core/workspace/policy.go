// policy.go 实现敏感凭据路径、系统敏感写目录与 CheckRead/CheckWrite 访问边界策略判定。
package workspace

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"plume/internal/infra/locales"
)

var secretDirOrCredPattern = regexp.MustCompile(`(?i)(?:^|[/\\])(?:\.plume(?:-mygo)?[/\\](?:settings\.json|credentials\.json|vault\.key|magpie[/\\]credentials\.json|plugin-data[/\\][^/\\]+[/\\]credentials\.json|mcp-servers\.json|search\.json|git-accounts\.json|ssh-hosts\.json)|\.ssh|\.aws[/\\](?:credentials|config)|\.gnupg|\.netrc|\.npmrc|\.pypirc|\.docker[/\\]config\.json|\.config[/\\](?:gh[/\\]hosts\.yml|gcloud)|\.azure|\.kube[/\\]config|[^/\\]+\.(?:pem|key))(?:$|[/\\])`)

var secretEnvPattern = regexp.MustCompile(`(?i)(?:^|[/\\])\.env(?:\.[^/\\]+)?$`)

var dataDirSecretRelPattern = regexp.MustCompile(`(?i)^(?:settings\.json|credentials\.json|vault\.key|magpie/credentials\.json|plugin-data/[^/]+/credentials\.json|mcp-servers\.json|search\.json|git-accounts\.json|ssh-hosts\.json)$`)

var envExampleSuffixes = []string{".example", ".sample", ".template", ".dist", ".defaults"}

var shellStartupFiles = map[string]bool{
	".zshrc":        true,
	".zprofile":     true,
	".zshenv":       true,
	".bashrc":       true,
	".bash_profile": true,
	".bash_login":   true,
	".profile":      true,
	".login":        true,
}

// IsSecretPath 判断路径是否命中敏感凭据/私钥/.env 文件（.env.example 仅豁免 .env 规则，绝不绕过敏感目录规则）。
func IsSecretPath(path string) bool {
	slash := filepath.ToSlash(Canonical(path))
	if secretDirOrCredPattern.MatchString(slash) {
		return true
	}
	if !secretEnvPattern.MatchString(slash) {
		return false
	}
	base := strings.ToLower(filepath.Base(slash))
	if strings.HasPrefix(base, ".env.") {
		for _, suf := range envExampleSuffixes {
			if strings.HasSuffix(base, suf) {
				return false
			}
		}
	}
	return true
}

// IsSensitiveWritePath 判断写入 target 是否落在用户主目录敏感区或工作区外的系统保护目录。
func IsSensitiveWritePath(cwd, target string) bool {
	if cwd == "" {
		return IsSensitiveWritePathForRoots(nil, target)
	}
	return IsSensitiveWritePathForRoots([]string{cwd}, target)
}

// IsSensitiveWritePathForRoots 对多根工作区（含 ExtraRoots）执行主目录敏感区与系统目录写入拦截。
func IsSensitiveWritePathForRoots(roots []string, target string) bool {
	t := Canonical(target)
	if isTempWriteRoot(t) {
		return false
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		homeCanon := Canonical(home)
		homeProtectedDirs := []string{
			filepath.Join(homeCanon, ".ssh"), filepath.Join(homeCanon, ".aws"),
			filepath.Join(homeCanon, ".gnupg"), filepath.Join(homeCanon, ".kube"),
			filepath.Join(homeCanon, ".config", "gh"), filepath.Join(homeCanon, ".config", "gcloud"),
			filepath.Join(homeCanon, ".azure"),
		}
		for _, dir := range homeProtectedDirs {
			if WithinOrIs(dir, t) {
				return true
			}
		}
		if rel, ok := relWithinCaseAware(homeCanon, t); ok && !strings.ContainsRune(rel, filepath.Separator) {
			if shellStartupFiles[strings.ToLower(rel)] {
				return true
			}
		}
	}
	for _, r := range roots {
		if r != "" && WithinOrIs(r, t) {
			return false
		}
	}
	sysWriteRoots := []string{
		"/etc", "/private/etc", "/usr", "/bin", "/sbin", "/System", "/Library",
		"/var", "/private/var", `C:\Windows`, `C:\Program Files`, `C:\Program Files (x86)`,
	}
	for _, root := range sysWriteRoots {
		if root != "" && WithinOrIs(root, t) {
			return true
		}
	}
	return false
}

func isTempWriteRoot(target string) bool {
	tempRoots := []string{"/tmp", "/private/tmp", "/var/folders", "/private/var/folders", os.TempDir()}
	for _, root := range tempRoots {
		if root != "" && WithinOrIs(root, target) {
			return true
		}
	}
	return false
}

// IsDataDirPath 判断路径是否落在 Plume 自身数据目录内。
func IsDataDirPath(dataDir, target string) bool {
	if dataDir == "" {
		return false
	}
	return WithinOrIs(dataDir, target)
}

// IsDataDirSecretPath 判断 target 是否命中自定义 DataDir 内的敏感凭据/配置文件（兼容 PLUME_MYGO_HOME 改名与大小写变体）。
func IsDataDirSecretPath(dataDir, target string) bool {
	if !IsDataDirPath(dataDir, target) {
		return false
	}
	rel, ok := relWithinCaseAware(dataDir, target)
	if !ok {
		return false
	}
	return dataDirSecretRelPattern.MatchString(filepath.ToSlash(rel))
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
	allRoots := make([]string, 0, 1+len(scope.ExtraRoots))
	if scope.CWD != "" {
		allRoots = append(allRoots, scope.CWD)
	}
	allRoots = append(allRoots, scope.ExtraRoots...)
	if IsSensitiveWritePathForRoots(allRoots, abs) {
		return Decision{
			Verdict:      VerdictAsk,
			Path:         abs,
			Reason:       locales.WorkspaceWriteSensitive(),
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
