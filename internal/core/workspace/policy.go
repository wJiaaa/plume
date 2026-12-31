// policy.go 实现敏感凭据路径、系统敏感写目录与 CheckRead/CheckWrite 访问边界策略判定。
package workspace

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"plume/internal/infra/locales"
)

const agentCLICredPatternExpr = `\.codex[/\\]auth\.json|` +
	`\.pi[/\\]agent[/\\]auth\.json|` +
	`\.gemini[/\\]antigravity-cli|` +
	`[^/\\]*antigravity-oauth-token[^/\\]*|` +
	`\.claude[/\\]\.credentials\.json|` +
	`\.git-credentials|` +
	`chatgpt_auth\.json`

var agentCLICredPattern = regexp.MustCompile(`(?i)(?:^|[/\\])(?:` + agentCLICredPatternExpr + `)(?:$|[/\\])`)

var secretDirOrCredPattern = regexp.MustCompile(
	`(?i)(?:^|[/\\])(?:` +
		`\.plume(?:-mygo)?[/\\](?:settings\.json|credentials\.json|auth\.json|providers\.json|vault\.key|magpie[/\\]credentials\.json|plugin-data[/\\][^/\\]+[/\\]credentials\.json|mcp-servers\.json|search\.json|git-accounts\.json|ssh-hosts\.json)|` +
		`\.ssh|\.aws[/\\](?:credentials|config|sso[/\\]cache)|\.gnupg|\.netrc|\.npmrc|\.pypirc|\.docker[/\\]config\.json|` +
		`\.config[/\\](?:gh[/\\]hosts\.yml|gcloud)|\.azure|\.kube[/\\]config|` +
		`id_(?:rsa|ed25519|ecdsa|dsa)|[^/\\]+\.(?:pem|key|p12|pfx|jks)|` +
		agentCLICredPatternExpr +
		`)(?:$|[/\\])`,
)

var secretEnvPattern = regexp.MustCompile(`(?i)(?:^|[/\\])\.env(?:\.[^/\\]+)?$`)

var sshDirSegmentPattern = regexp.MustCompile(`(?i)(?:^|[/\\])\.ssh(?:$|[/\\])`)

var sshSecretNamePattern = regexp.MustCompile(`(?i)(?:^id_(?:rsa|ed25519|ecdsa|dsa)$|\.(?:pem|key|p12|pfx|jks)$)`)

// IsSSHMetaPath 识别 .ssh 目录下不含私钥材料的只读配置元数据与公钥文件：
// config、config.d/*.conf（非私钥文件名）、known_hosts(.old) 与顶层 *.pub。
// 裸 .ssh 目录、id_* 私钥、authorized_keys 及证书文件绝不命中；写入 .ssh 仍由 IsPersistenceOrCredWritePath 整目录强拦。
func IsSSHMetaPath(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	canon := Canonical(path)
	slash := strings.ReplaceAll(filepath.ToSlash(canon), `\`, "/")
	low := strings.ToLower(strings.TrimRight(slash, "/"))
	var rel string
	if idx := strings.LastIndex(low, "/.ssh/"); idx >= 0 {
		rel = low[idx+len("/.ssh/"):]
	} else if strings.HasPrefix(low, ".ssh/") {
		rel = low[len(".ssh/"):]
	} else {
		return false
	}
	if rel == "" || strings.Contains(rel, "..") {
		return false
	}
	switch rel {
	case "config", "known_hosts", "known_hosts.old":
		return true
	}
	if !strings.Contains(rel, "/") {
		return strings.HasSuffix(rel, ".pub") && len(rel) > len(".pub")
	}
	if strings.HasPrefix(rel, "config.d/") {
		base := filepath.Base(rel)
		return base != "" && base != "." && base != "config.d" && !sshSecretNamePattern.MatchString(base)
	}
	return false
}

var dataDirSecretRelPattern = regexp.MustCompile(`(?i)^(?:settings\.json|credentials\.json|auth\.json|providers\.json|vault\.key|magpie/credentials\.json|plugin-data/[^/]+/credentials\.json|mcp-servers\.json|search\.json|git-accounts\.json|ssh-hosts\.json)$`)

var envExampleSuffixes = []string{".example", ".sample", ".template", ".dist", ".defaults"}

func isDotEnvSecretPath(slash string) bool {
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

// IsHostSecretPath 判断路径是否命中宿主机凭据目录、Plume 应用密钥文件或私钥/证书文件（不含普通项目 .env）。
func IsHostSecretPath(path string) bool {
	slash := filepath.ToSlash(Canonical(path))
	return secretDirOrCredPattern.MatchString(slash)
}

// IsWorkspaceEnvPath 判断目标路径经规范化解软链后是否为严格位于当前工作区根目录（CWD 或 ExtraRoots）内的本地 .env 配置文件，
// 且不属于宿主机私钥/凭据目录、Plume DataDir、.git 目录（含软链）或宿主持久化后门路径。
func IsWorkspaceEnvPath(scope Scope, path string) bool {
	pair, ok := ExpandPathPair(scope.CWD, path)
	if !ok || pair.Canon == "" {
		return false
	}
	abs := pair.Canon
	if IsHostSecretPath(abs) || IsDataDirPath(scope.DataDir, abs) || isPersistenceOrCredWritePair(pair) ||
		isUnderGitDir(abs) || isUnderGitDir(pair.Lexical) {
		return false
	}
	if !isDotEnvSecretPath(filepath.ToSlash(abs)) {
		return false
	}
	if scope.CWD != "" && WithinOrIs(scope.CWD, abs) {
		return true
	}
	for _, extra := range scope.ExtraRoots {
		if extra != "" && WithinOrIs(extra, abs) {
			return true
		}
	}
	return false
}

func isUnderGitDir(p string) bool {
	if p == "" {
		return false
	}
	slash := strings.ToLower(filepath.ToSlash(p))
	return strings.Contains(slash, "/.git/") || strings.HasPrefix(slash, ".git/")
}

// IsSecretPath 判断路径是否命中敏感凭据/私钥/.env 文件（.env.example 仅豁免 .env 规则，绝不绕过敏感目录规则）。
func IsSecretPath(path string) bool {
	return IsSecretPathLexical(Canonical(path))
}

// IsSecretPathLexical 在调用方已保证路径及其祖先目录不含符号链接且完成规范化时，
// 按与 IsSecretPath 相同的单一规则执行纯词法敏感路径判定，避免目录遍历热路径逐文件触发 EvalSymlinks。
func IsSecretPathLexical(canonicalPath string) bool {
	slash := filepath.ToSlash(canonicalPath)
	if secretDirOrCredPattern.MatchString(slash) {
		return true
	}
	return isDotEnvSecretPath(slash)
}

// IsSensitiveWritePath 判断写入 target 是否落在用户主目录敏感区或工作区外的系统保护目录。
func IsSensitiveWritePath(cwd, target string) bool {
	if cwd == "" {
		return IsSensitiveWritePathForRoots(nil, target)
	}
	return IsSensitiveWritePathForRoots([]string{cwd}, target)
}

var sysPersistenceRoots = []string{
	"/Library/LaunchAgents", "/Library/LaunchDaemons",
	"/System/Library/LaunchAgents", "/System/Library/LaunchDaemons",
	"/etc/crontab", "/etc/cron.d", "/etc/cron.daily", "/etc/cron.hourly",
	"/etc/cron.weekly", "/etc/cron.monthly", "/etc/sudoers", "/etc/sudoers.d",
	"/etc/systemd", "/etc/profile", "/etc/profile.d", "/etc/zshrc", "/etc/bashrc",
	"/private/etc/crontab", "/private/etc/cron.d", "/private/etc/cron.daily",
	"/private/etc/cron.hourly", "/private/etc/cron.weekly", "/private/etc/cron.monthly",
	"/private/etc/sudoers", "/private/etc/sudoers.d", "/private/etc/systemd",
	"/private/etc/profile", "/private/etc/profile.d", "/private/etc/zshrc", "/private/etc/bashrc",
}

func pathPairForTarget(target string) PathPair {
	pair, _ := ExpandPathPair("", target)
	if pair.Lexical == "" && pair.Canon == "" {
		clean := filepath.Clean(stripWindowsExtendedPrefix(target))
		return PathPair{Lexical: clean, Canon: Canonical(clean)}
	}
	return pair
}

// IsPersistenceOrCredWritePath 判断写入目标是否命中宿主持久化后门、高危凭证目录或外部编码代理 CLI 凭据
// （如 Shell RC、LaunchAgents/LaunchDaemons、.git/hooks、~/.ssh、~/.aws、~/.codex/auth.json、~/.pi/agent/auth.json、
// ~/.gemini/antigravity-cli、antigravity-oauth-token、~/.claude/.credentials.json、.git-credentials、chatgpt_auth.json 等）。
// 命中此集合的路径在 ask / auto 模式下强制人工确认（MustAskHuman），完全访问下按方案 B 直通。
func IsPersistenceOrCredWritePath(target string) bool {
	if strings.TrimSpace(target) == "" {
		return false
	}
	return isPersistenceOrCredWritePair(pathPairForTarget(target))
}

func isPersistenceOrCredWritePair(pair PathPair) bool {
	if isPersistenceOrCredWriteView(pair.Canon, false) {
		return true
	}
	return pair.Lexical != "" && pair.Lexical != pair.Canon && isPersistenceOrCredWriteView(pair.Lexical, true)
}

func isPersistenceOrCredWriteView(p string, lexical bool) bool {
	if p == "" {
		return false
	}
	slash := filepath.ToSlash(p)
	if isGitAdminWritePath(p) || sshDirSegmentPattern.MatchString(slash) || agentCLICredPattern.MatchString(slash) {
		return true
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if matchesHomePersistencePath(home, p, lexical) {
			return true
		}
	}
	if isTempWriteRootView(p, lexical) {
		return false
	}
	for _, root := range sysPersistenceRoots {
		if matchesRootView(root, p, lexical) {
			return true
		}
	}
	return false
}

func matchesHomePersistencePath(home, p string, lexical bool) bool {
	homeBase := Canonical(home)
	if lexical {
		homeBase = filepath.Clean(stripWindowsExtendedPrefix(home))
	}
	for _, sub := range hostProtectedPaths.HomeDirs {
		if matchesRootView(filepath.Join(homeBase, sub), p, lexical) {
			return true
		}
	}
	var (
		rel string
		ok  bool
	)
	if lexical {
		rel, ok = relWithinLexicalCaseAware(homeBase, p)
	} else {
		rel, ok = relWithinCaseAware(homeBase, p)
	}
	return ok && !strings.ContainsRune(rel, filepath.Separator) && IsHomeStartupFile(rel)
}

func matchesRootView(root, p string, lexical bool) bool {
	if lexical {
		return isLexicallyWithin(root, p)
	}
	return WithinOrIs(root, p)
}

// IsSensitiveWritePathForRoots 对多根工作区（含 ExtraRoots）执行主目录敏感区与系统目录写入拦截。
// 包含持久化后门/凭证路径（MustAskHuman）以及常规开发敏感路径（如 ~/.gitconfig、/usr/local、/opt 等）。
func IsSensitiveWritePathForRoots(roots []string, target string) bool {
	if strings.TrimSpace(target) == "" {
		return false
	}
	return isSensitiveWritePairForRoots(roots, pathPairForTarget(target))
}

func isSensitiveWritePairForRoots(roots []string, pair PathPair) bool {
	if isPersistenceOrCredWritePair(pair) {
		return true
	}
	t := pair.Canon
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if rel, ok := relWithinCaseAware(Canonical(home), t); ok && !strings.ContainsRune(rel, filepath.Separator) && strings.ToLower(rel) == ".gitconfig" {
			return true
		}
		if pair.Lexical != "" && pair.Lexical != t {
			if rel, ok := relWithinLexicalCaseAware(home, pair.Lexical); ok && !strings.ContainsRune(rel, filepath.Separator) && strings.ToLower(rel) == ".gitconfig" {
				return true
			}
		}
	}
	if isTempWriteRootView(t, false) {
		return false
	}
	for _, r := range roots {
		if r != "" && WithinOrIs(r, t) {
			return false
		}
	}
	sysWriteRoots := []string{
		"/etc", "/private/etc", "/usr", "/opt", "/bin", "/sbin", "/System", "/Library",
		"/var", "/private/var", `C:\Windows`, `C:\Program Files`, `C:\Program Files (x86)`, `C:\ProgramData`,
		os.Getenv("SystemRoot"), os.Getenv("WINDIR"),
	}
	for _, root := range sysWriteRoots {
		if root != "" && WithinOrIs(root, t) {
			return true
		}
	}
	return false
}

func isTempWriteRootView(target string, lexical bool) bool {
	tempRoots := []string{"/tmp", "/private/tmp", "/var/folders", "/private/var/folders", os.TempDir()}
	for _, root := range tempRoots {
		if root != "" && matchesRootView(root, target, lexical) {
			return true
		}
	}
	return false
}

// IsProjectPlumeConfigPath 判断路径经规范化解软链后是否指向任意 .plume/config.json 项目配置文件。
func IsProjectPlumeConfigPath(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	slash := strings.ToLower(strings.ReplaceAll(filepath.ToSlash(Canonical(path)), `\`, "/"))
	return slash == ".plume/config.json" || strings.HasSuffix(slash, "/.plume/config.json")
}

// IsProjectPlumeSkillsPath 判断路径经规范化解软链后是否指向任意 .plume/skills 目录或其下任意文件。
func IsProjectPlumeSkillsPath(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	slash := strings.ToLower(strings.ReplaceAll(filepath.ToSlash(Canonical(path)), `\`, "/"))
	return slash == ".plume/skills" ||
		strings.HasPrefix(slash, ".plume/skills/") ||
		strings.HasSuffix(slash, "/.plume/skills") ||
		strings.Contains(slash, "/.plume/skills/")
}

// IsPlumeProtectedConfigOrSkillsPath 判断路径是否命中绝不允许免审批写穿的 .plume/config.json 或 .plume/skills/。
func IsPlumeProtectedConfigOrSkillsPath(path string) bool {
	return IsProjectPlumeConfigPath(path) || IsProjectPlumeSkillsPath(path)
}

// IsProjectMCPConfigPath 判断路径经规范化解软链后是否指向项目级 MCP 配置文件（.mcp.json 或 .plume/mcp.json）。
func IsProjectMCPConfigPath(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	slash := strings.ToLower(strings.ReplaceAll(filepath.ToSlash(Canonical(path)), `\`, "/"))
	return slash == ".mcp.json" || strings.HasSuffix(slash, "/.mcp.json") ||
		slash == ".plume/mcp.json" || strings.HasSuffix(slash, "/.plume/mcp.json")
}

// IsProjectSensitiveConfigPath 判断路径经规范化解软链后是否落入项目敏感配置区：
// 包括任意 .plume/ 或 .claude/ 目录及其下全部文件（hooks/rules/skills/config/mcp/settings*.json 等）以及 .mcp.json。
func IsProjectSensitiveConfigPath(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	if IsProjectMCPConfigPath(path) {
		return true
	}
	slash := strings.ToLower(strings.ReplaceAll(filepath.ToSlash(Canonical(path)), `\`, "/"))
	for _, seg := range strings.Split(slash, "/") {
		if seg == ".plume" || seg == ".claude" {
			return true
		}
	}
	return false
}

// IsDataDirPath 判断路径是否落在 Plume 受保护数据目录内（豁免 `<dataDir>/worktrees/<工作树子目录>` 内的用户项目代码，
// 同时严格保留 `<dataDir>/worktrees` 根目录及 `worktree.json`/`sessions.json` 等内部元数据的保护）。
func IsDataDirPath(dataDir, target string) bool {
	if dataDir == "" || !WithinOrIs(dataDir, target) {
		return false
	}
	return !IsDefaultWorktreeSubpath(dataDir, target)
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

// IsScratchPath 判断目标路径是否落在当前会话或同脉允许的 scratch 目录内。
func IsScratchPath(scratchDirs []string, target string) bool {
	if len(scratchDirs) == 0 || strings.TrimSpace(target) == "" {
		return false
	}
	t := Canonical(target)
	for _, dir := range scratchDirs {
		if strings.TrimSpace(dir) != "" && WithinOrIs(dir, t) {
			return true
		}
	}
	return false
}

// IsAllowedReadPath 判断目标路径是否命中用户附带的白名单路径（仅放宽读，绝不放宽写）。
func IsAllowedReadPath(allowed []string, target string) bool {
	if len(allowed) == 0 || strings.TrimSpace(target) == "" {
		return false
	}
	t := Canonical(target)
	for _, item := range allowed {
		if strings.TrimSpace(item) != "" && WithinOrIs(item, t) {
			return true
		}
	}
	return false
}

// CheckSymlinkWriteEscape 检查词法上位于工作区内的路径是否经符号链接逃逸到工作区外部。
func CheckSymlinkWriteEscape(scope Scope, rawTarget string) (realPath string, escaped bool) {
	if scope.CWD == "" || strings.TrimSpace(rawTarget) == "" {
		return "", false
	}
	pair, ok := ExpandPathPair(scope.CWD, rawTarget)
	cwdClean := filepath.Clean(stripWindowsExtendedPrefix(scope.CWD))
	cwdCanon := Canonical(scope.CWD)
	// 必须使用纯词法判断（严禁对 lexical 解软链），确保工作区内软链指向外部时能准确命中逃逸拦截。
	inLexical := isLexicallyWithin(cwdClean, pair.Lexical) || isLexicallyWithin(cwdCanon, pair.Lexical)
	if !inLexical {
		return "", false
	}
	if !ok {
		return pair.Canon, true
	}
	if WithinOrIs(cwdCanon, pair.Canon) || IsScratchPath(scope.ScratchDirs, pair.Canon) {
		return pair.Canon, false
	}
	return pair.Canon, true
}

// CheckRead 判定读取 target 是否直接放行或需要人工确认。
func CheckRead(scope Scope, target string) Decision {
	pair, ok := ExpandPathPair(scope.CWD, target)
	abs := pair.Canon
	if !ok {
		return Decision{
			Verdict:      VerdictAsk,
			Path:         abs,
			Reason:       locales.WorkspaceReadOutside(),
			MustAskHuman: true,
			AllowAlways:  false,
			IsOutside:    true,
		}
	}
	// 密钥文件与 DataDir 硬保护优先于用户附带文件夹白名单，杜绝通过附带大目录绕过凭据/数据目录防护。
	if IsSecretPath(abs) {
		return Decision{
			Verdict:        VerdictAsk,
			Path:           abs,
			Reason:         locales.WorkspaceReadSecret(),
			MustAskHuman:   true,
			AllowAlways:    false,
			IsSecret:       true,
			IsWorkspaceEnv: IsWorkspaceEnvPath(scope, abs),
			IsSSHMeta:      IsSSHMetaPath(abs),
		}
	}
	if IsScratchPath(scope.ScratchDirs, abs) {
		return Decision{Verdict: VerdictAllow, Path: abs}
	}
	if IsDataDirPath(scope.DataDir, abs) {
		return Decision{
			Verdict:      VerdictAsk,
			Path:         abs,
			Reason:       locales.WorkspaceReadSecret(),
			MustAskHuman: true,
			AllowAlways:  false,
			IsDataDir:    true,
			IsSecret:     IsDataDirSecretPath(scope.DataDir, abs),
		}
	}
	if IsAllowedReadPath(scope.AllowedPaths, abs) {
		return Decision{Verdict: VerdictAllow, Path: abs}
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
		IsOutside:   true,
	}
}

// CheckWrite 判定写入/修改 target 的边界。
// 命中任意 .plume/config.json、.plume/skills/*（先于 ScratchDirs 核验真实路径）或非临时区 Plume 数据目录时，
// 置 BypassNonExempt=true、MustAskHuman=true 且禁止永久授权，防止完全访问或免审批临时区写穿权限配置与技能目录。
func CheckWrite(scope Scope, target string) Decision {
	pair, ok := ExpandPathPair(scope.CWD, target)
	abs := pair.Canon
	if !ok {
		return Decision{
			Verdict:      VerdictAsk,
			Path:         abs,
			Reason:       locales.WorkspaceWriteOutside(),
			MustAskHuman: true,
			AllowAlways:  false,
			IsOutside:    true,
		}
	}
	_, symlinkEscaped := CheckSymlinkWriteEscape(scope, target)
	// 因为工作区、插件工作目录或会话临时目录若允许写入 .plume/config.json 或 .plume/skills/* 会绕过权限与技能审批，
	// 所以先于 IsScratchPath 核验真实路径。
	if IsPlumeProtectedConfigOrSkillsPath(abs) {
		return Decision{
			Verdict:         VerdictAsk,
			Path:            abs,
			Reason:          locales.WorkspaceWriteDataDir(),
			MustAskHuman:    true,
			BypassNonExempt: true,
			AllowAlways:     false,
			SymlinkEscape:   symlinkEscaped,
		}
	}
	if IsScratchPath(scope.ScratchDirs, abs) {
		return Decision{
			Verdict:       VerdictAllow,
			Path:          abs,
			AllowAlways:   true,
			SymlinkEscape: symlinkEscaped,
		}
	}
	if IsDataDirPath(scope.DataDir, abs) {
		return Decision{
			Verdict:         VerdictAsk,
			Path:            abs,
			Reason:          locales.WorkspaceWriteDataDir(),
			MustAskHuman:    true,
			BypassNonExempt: true,
			AllowAlways:     false,
			IsDataDir:       true,
			IsSecret:        IsDataDirSecretPath(scope.DataDir, abs),
			SymlinkEscape:   symlinkEscaped,
		}
	}
	if IsProjectSensitiveConfigPath(abs) {
		return Decision{
			Verdict:          VerdictAsk,
			Path:             abs,
			Reason:           locales.WorkspaceWriteSensitive(),
			MustAskHuman:     true,
			AllowAlways:      false,
			IsSensitiveWrite: true,
			SymlinkEscape:    symlinkEscaped,
		}
	}
	if IsSecretPath(abs) {
		return Decision{
			Verdict:        VerdictAsk,
			Path:           abs,
			Reason:         locales.WorkspaceWriteSecret(),
			MustAskHuman:   true,
			AllowAlways:    false,
			IsSecret:       true,
			IsWorkspaceEnv: !symlinkEscaped && IsWorkspaceEnvPath(scope, pair.Lexical),
			SymlinkEscape:  symlinkEscaped,
		}
	}
	if isPersistenceOrCredWritePair(pair) {
		return Decision{
			Verdict:          VerdictAsk,
			Path:             abs,
			Reason:           locales.WorkspaceWriteSensitive(),
			MustAskHuman:     true,
			AllowAlways:      false,
			IsSensitiveWrite: true,
			SymlinkEscape:    symlinkEscaped,
		}
	}
	allRoots := make([]string, 0, 1+len(scope.ExtraRoots))
	if scope.CWD != "" {
		allRoots = append(allRoots, scope.CWD)
	}
	allRoots = append(allRoots, scope.ExtraRoots...)
	if isSensitiveWritePairForRoots(allRoots, pair) {
		// 非后门类常规敏感路径（如 ~/.gitconfig、/usr/local、/opt 等）：
		// 标记 IsSensitiveWrite=true 但 MustAskHuman=false，使 PermissionAuto 询问而 PermissionBypass 直通。
		return Decision{
			Verdict:          VerdictAsk,
			Path:             abs,
			Reason:           locales.WorkspaceWriteSensitive(),
			MustAskHuman:     false,
			AllowAlways:      false,
			IsSensitiveWrite: true,
			SymlinkEscape:    symlinkEscaped,
		}
	}
	if scope.CWD != "" && WithinOrIs(scope.CWD, abs) {
		return Decision{Verdict: VerdictAllow, Path: abs, AllowAlways: true}
	}
	return Decision{
		Verdict:       VerdictAsk,
		Path:          abs,
		Reason:        locales.WorkspaceWriteOutside(),
		AllowAlways:   true,
		IsOutside:     true,
		SymlinkEscape: symlinkEscaped,
	}
}
