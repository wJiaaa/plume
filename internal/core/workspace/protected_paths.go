// protected_paths.go 定义宿主机敏感目录、启动脚本、凭据文件与项目配置/DataDir 双视保护谓词，供应用层审批与各平台沙箱共享。
package workspace

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// dataDirSecretFiles 是 Plume 数据目录里存放密钥与登录凭据的文件（相对路径，* 匹配一段目录名），文件工具与命令沙箱共用。
var dataDirSecretFiles = []string{
	"settings.json", "credentials.json", "auth.json", "providers.json", "vault.key",
	"magpie/credentials.json", "plugin-data/*/credentials.json",
	"mcp-servers.json", "mcp/servers.json", "search.json", "git-accounts.json", "ssh-hosts.json",
}

var dataDirSecretRelPattern = regexp.MustCompile(
	`(?i)^(?:` + strings.NewReplacer("\n", "|", `\*`, `[^/]+`).Replace(regexp.QuoteMeta(strings.Join(dataDirSecretFiles, "\n"))) + `)$`,
)

// HostProtectedPathSet 汇集相对用户主目录（$HOME）的受保护目录与文件基线。
// HomeDirs 与 HomeStartupFiles 在应用层命中 IsPersistenceOrCredWritePath（ask / auto 档强制人审；完全访问下按方案 B 直通）；
// SandboxExtraHomeDirs / HomeCredFiles / SandboxExtraHomeFiles 叠加给 OS 沙箱用于后置写拦截。
// SecretHomeDirs 与 SecretHomeFiles 连同 HomeCredFiles 是密钥本身，OS 沙箱里也不许读（见 SandboxSecretReads）；
// HomeDirs 里其余目录是启动项和普通配置，git、Shell 等日常命令要读，只拦写。
type HostProtectedPathSet struct {
	HomeDirs              []string
	SandboxExtraHomeDirs  []string
	HomeStartupFiles      []string
	HomeCredFiles         []string
	SandboxExtraHomeFiles []string
	SecretHomeDirs        []string
	SecretHomeFiles       []string
}

var hostProtectedPaths = HostProtectedPathSet{
	HomeDirs: []string{
		".ssh",
		".aws",
		".gnupg",
		".kube",
		filepath.Join(".config", "gh"),
		filepath.Join(".config", "gcloud"),
		filepath.Join(".config", "fish"),
		filepath.Join(".config", "git"),
		".azure",
		filepath.Join(".config", "autostart"),
		filepath.Join(".config", "systemd", "user"),
		filepath.Join("Library", "LaunchAgents"),
		filepath.Join(".gemini", "antigravity-cli"),
	},
	SandboxExtraHomeDirs: nil,
	HomeStartupFiles: []string{
		".zshrc",
		".zprofile",
		".zshenv",
		".bashrc",
		".bash_profile",
		".bash_login",
		".profile",
		".login",
	},
	HomeCredFiles: []string{
		filepath.Join(".codex", "auth.json"),
		filepath.Join(".pi", "agent", "auth.json"),
		filepath.Join(".claude", ".credentials.json"),
		filepath.Join(".docker", "config.json"),
		"chatgpt_auth.json",
		".git-credentials",
		".netrc",
		".npmrc",
		".pypirc",
	},
	SandboxExtraHomeFiles: []string{
		".gitconfig",
	},
	SecretHomeDirs: []string{
		".ssh",
		".aws",
		".gnupg",
		".kube",
		filepath.Join(".config", "gcloud"),
		".azure",
		filepath.Join(".gemini", "antigravity-cli"),
	},
	SecretHomeFiles: []string{
		filepath.Join(".config", "gh", "hosts.yml"),
		filepath.Join(".config", "git", "credentials"),
	},
}

// HostProtectedPaths 返回全仓共享的宿主敏感路径集合副本。
func HostProtectedPaths() HostProtectedPathSet {
	return HostProtectedPathSet{
		HomeDirs:              append([]string(nil), hostProtectedPaths.HomeDirs...),
		SandboxExtraHomeDirs:  append([]string(nil), hostProtectedPaths.SandboxExtraHomeDirs...),
		HomeStartupFiles:      append([]string(nil), hostProtectedPaths.HomeStartupFiles...),
		HomeCredFiles:         append([]string(nil), hostProtectedPaths.HomeCredFiles...),
		SandboxExtraHomeFiles: append([]string(nil), hostProtectedPaths.SandboxExtraHomeFiles...),
		SecretHomeDirs:        append([]string(nil), hostProtectedPaths.SecretHomeDirs...),
		SecretHomeFiles:       append([]string(nil), hostProtectedPaths.SecretHomeFiles...),
	}
}

// SandboxDenyHomeDirs 返回 OS 沙箱需要整目录后置禁写的主目录相对路径列表。
func (s HostProtectedPathSet) SandboxDenyHomeDirs() []string {
	out := make([]string, 0, len(s.HomeDirs)+len(s.SandboxExtraHomeDirs))
	out = append(out, s.HomeDirs...)
	out = append(out, s.SandboxExtraHomeDirs...)
	return out
}

// SandboxDenyHomeFiles 返回 OS 沙箱需要按文件后置禁写的主目录相对路径列表。
func (s HostProtectedPathSet) SandboxDenyHomeFiles() []string {
	out := make([]string, 0, len(s.HomeCredFiles)+len(s.HomeStartupFiles)+len(s.SandboxExtraHomeFiles))
	out = append(out, s.HomeCredFiles...)
	out = append(out, s.HomeStartupFiles...)
	out = append(out, s.SandboxExtraHomeFiles...)
	return out
}

// IsHomeStartupFile 判断文件名是否命中全仓共享的主目录顶层 Shell 启动脚本清单（不区分大小写）。
func IsHomeStartupFile(name string) bool {
	low := strings.ToLower(name)
	for _, f := range hostProtectedPaths.HomeStartupFiles {
		if low == f {
			return true
		}
	}
	return false
}

// IsWorktreeRootMetadataEntry 判断 `<dataDir>/worktrees/` 下的直接条目名是否属于 Plume 内部元数据、
// 原子写临时文件或隐藏/数据库保留名（例如 worktree.json、sessions.json 及 *.tmp）。
func IsWorktreeRootMetadataEntry(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	if low == "" || low == "." || low == ".." || strings.HasPrefix(low, ".") {
		return true
	}
	if low == "worktree.json" || strings.HasPrefix(low, "worktree.json.") ||
		low == "sessions.json" || strings.HasPrefix(low, "sessions.json.") {
		return true
	}
	for _, ext := range []string{".json", ".tmp", ".bak", ".lock", ".db", ".sqlite", ".wal", ".shm"} {
		if strings.HasSuffix(low, ext) {
			return true
		}
	}
	return false
}

// IsDefaultWorktreeSubpath 判断 target 经规范化解软链后是否严格落在默认工作树根目录
// `<dataDir>/worktrees/<已存在工作树子目录>` 内，用于豁免工作树中的用户项目代码；
// `<dataDir>/worktrees` 根目录本身、直属元数据文件（worktree.json / sessions.json 及其原子临时文件）、
// 非目录/软链或尚不存在的顶层条目均返回 false，继续按受保护 DataDir 强拦。
func IsDefaultWorktreeSubpath(dataDir, target string) bool {
	if strings.TrimSpace(dataDir) == "" || strings.TrimSpace(target) == "" {
		return false
	}
	canonData, okD := canonicalDepth(dataDir, 0)
	canonTarget, okT := canonicalDepth(target, 0)
	if !okD || !okT {
		return false
	}
	rel, ok := relWithinLexicalCaseAware(canonData, canonTarget)
	if !ok {
		return false
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if len(parts) < 2 || !strings.EqualFold(parts[0], "worktrees") {
		return false
	}
	if IsWorktreeRootMetadataEntry(parts[1]) {
		return false
	}
	// 沿规范目标路径保留原始大小写回溯到 `<dataDir>/worktrees/<entry>`，兼容大小写敏感与不敏感文件系统。
	wtRoot := canonTarget
	for i := len(parts); i > 2; i-- {
		wtRoot = filepath.Dir(wtRoot)
	}
	info, err := os.Lstat(wtRoot)
	return err == nil && info.IsDir()
}

func normalizePathView(p string) string {
	return strings.ToLower(strings.ReplaceAll(filepath.ToSlash(p), `\`, "/"))
}

func isProjectPlumeConfigView(p string) bool {
	if strings.TrimSpace(p) == "" {
		return false
	}
	slash := normalizePathView(p)
	return slash == ".plume/config.json" || strings.HasSuffix(slash, "/.plume/config.json")
}

func isProjectPlumeSkillsView(p string) bool {
	if strings.TrimSpace(p) == "" {
		return false
	}
	slash := normalizePathView(p)
	return slash == ".plume/skills" ||
		strings.HasPrefix(slash, ".plume/skills/") ||
		strings.HasSuffix(slash, "/.plume/skills") ||
		strings.Contains(slash, "/.plume/skills/")
}

func isPlumeProtectedView(p string) bool {
	return isProjectPlumeConfigView(p) || isProjectPlumeSkillsView(p)
}

func isProjectMCPConfigView(p string) bool {
	if strings.TrimSpace(p) == "" {
		return false
	}
	slash := normalizePathView(p)
	return slash == ".mcp.json" || strings.HasSuffix(slash, "/.mcp.json") ||
		slash == ".plume/mcp.json" || strings.HasSuffix(slash, "/.plume/mcp.json")
}

func isProjectSensitiveView(p string) bool {
	if strings.TrimSpace(p) == "" {
		return false
	}
	if isProjectMCPConfigView(p) {
		return true
	}
	for _, seg := range strings.Split(normalizePathView(p), "/") {
		if seg == ".plume" || seg == ".claude" {
			return true
		}
	}
	return false
}

// isDefaultWorktreeSubpathLexical 纯词法判断 target 是否位于 `<dataDir>/worktrees/<已存在真实工作树目录>/...`，
// 绝不对 target 解软链，防止 `<DataDir>/preferences.json -> <DataDir>/worktrees/<wt>/plain.json` 绕过词法 DataDir 拦截。
func isDefaultWorktreeSubpathLexical(dataDir, target string) bool {
	if strings.TrimSpace(dataDir) == "" || strings.TrimSpace(target) == "" {
		return false
	}
	canonData, okD := canonicalDepth(dataDir, 0)
	if !okD || canonData == "" {
		return false
	}
	rel, ok := relWithinLexicalCaseAware(dataDir, target)
	if !ok {
		rel, ok = relWithinLexicalCaseAware(canonData, target)
	}
	if !ok {
		return false
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if len(parts) < 2 || !strings.EqualFold(parts[0], "worktrees") {
		return false
	}
	if IsWorktreeRootMetadataEntry(parts[1]) {
		return false
	}
	// 沿原始词法路径回溯到 `<worktrees>/<entry>` 保留原始大小写，并对两级目录均做 Lstat 确认均为真实非软链目录。
	wtSeg := filepath.Clean(stripWindowsExtendedPrefix(target))
	for i := len(parts); i > 2; i-- {
		wtSeg = filepath.Dir(wtSeg)
	}
	worktreesDir := filepath.Join(canonData, filepath.Base(filepath.Dir(wtSeg)))
	parentInfo, err := os.Lstat(worktreesDir)
	if err != nil || parentInfo.Mode()&os.ModeSymlink != 0 || !parentInfo.IsDir() {
		return false
	}
	wtInfo, err := os.Lstat(filepath.Join(worktreesDir, filepath.Base(wtSeg)))
	return err == nil && wtInfo.Mode()&os.ModeSymlink == 0 && wtInfo.IsDir()
}

func isDataDirLexical(dataDir, target string) bool {
	if strings.TrimSpace(dataDir) == "" || strings.TrimSpace(target) == "" {
		return false
	}
	if !isLexicallyWithin(dataDir, target) && !isLexicallyWithin(Canonical(dataDir), target) {
		return false
	}
	// 保留默认工作树子目录纯词法豁免，绝不对 target 解软链，避免 DataDir 内软链指向工作树时被误放行。
	return !isDefaultWorktreeSubpathLexical(dataDir, target)
}

func isDataDirSecretLexical(dataDir, target string) bool {
	if !isDataDirLexical(dataDir, target) {
		return false
	}
	rel, ok := relWithinLexicalCaseAware(dataDir, target)
	if !ok {
		rel, ok = relWithinLexicalCaseAware(Canonical(dataDir), target)
	}
	return ok && dataDirSecretRelPattern.MatchString(filepath.ToSlash(rel))
}

// IsProjectPlumeConfigPath 判断路径经规范化解软链后是否指向任意 .plume/config.json 项目配置文件。
func IsProjectPlumeConfigPath(path string) bool {
	return strings.TrimSpace(path) != "" && isProjectPlumeConfigView(Canonical(path))
}

// IsProjectPlumeSkillsPath 判断路径经规范化解软链后是否指向任意 .plume/skills 目录或其下任意文件。
func IsProjectPlumeSkillsPath(path string) bool {
	return strings.TrimSpace(path) != "" && isProjectPlumeSkillsView(Canonical(path))
}

// IsPlumeProtectedConfigOrSkillsPath 判断路径是否命中绝不允许免审批写穿的 .plume/config.json 或 .plume/skills/。
func IsPlumeProtectedConfigOrSkillsPath(path string) bool {
	return IsProjectPlumeConfigPath(path) || IsProjectPlumeSkillsPath(path)
}

// IsPlumeProtectedPair 同时校验规范路径与词法路径，防 .plume 软链指向普通目录绕过自保护写审批。
func IsPlumeProtectedPair(pair PathPair) bool {
	return isPlumeProtectedView(pair.Canon) || isPlumeProtectedView(pair.Lexical)
}

// IsProjectSensitiveConfigPath 判断路径经规范化解软链后是否落入项目敏感配置区：
// 包括任意 .plume/ 或 .claude/ 目录及其下全部文件（hooks/rules/skills/config/mcp/settings*.json 等）以及 .mcp.json。
func IsProjectSensitiveConfigPath(path string) bool {
	return strings.TrimSpace(path) != "" && isProjectSensitiveView(Canonical(path))
}

// IsProjectSensitivePair 同时校验规范路径与词法路径，防 .mcp.json/.plume/.claude 软链指向普通文件绕过敏感配置拦截。
func IsProjectSensitivePair(pair PathPair) bool {
	return isProjectSensitiveView(pair.Canon) || isProjectSensitiveView(pair.Lexical)
}

// IsDataDirPath 判断路径是否落在 Plume 受保护数据目录内（豁免 `<dataDir>/worktrees/<工作树子目录>` 内的用户项目代码，
// 同时严格保留 `<dataDir>/worktrees` 根目录及 `worktree.json`/`sessions.json` 等内部元数据的保护）。
func IsDataDirPath(dataDir, target string) bool {
	if dataDir == "" || !WithinOrIs(dataDir, target) {
		return false
	}
	return !IsDefaultWorktreeSubpath(dataDir, target)
}

// IsDataDirPair 同时校验规范路径与词法路径是否命中受保护 DataDir（均保留默认工作树子目录豁免）。
func IsDataDirPair(dataDir string, pair PathPair) bool {
	return IsDataDirPath(dataDir, pair.Canon) || isDataDirLexical(dataDir, pair.Lexical)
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

func isDataDirSecretPair(dataDir string, pair PathPair) bool {
	return IsDataDirSecretPath(dataDir, pair.Canon) || isDataDirSecretLexical(dataDir, pair.Lexical)
}

// isGitAdminWritePath 识别 Git 仓库可执行控制与对象指向文件：
// linked worktree / 子模块根目录的 .git 指针文件、.git/hooks、.git/config、.git/config.worktree、.git/commondir、
// .git/objects/info/alternates、.git/objects/info/http-alternates，以及子模块（modules/）与 linked worktree（worktrees/）对应路径。
func isGitAdminWritePath(canon string) bool {
	slash := strings.ToLower(filepath.ToSlash(canon))
	if strings.HasSuffix(slash, "/.git") || slash == ".git" {
		return true
	}
	idx := strings.LastIndex(slash, "/.git/")
	if idx < 0 {
		return false
	}
	rel := strings.TrimPrefix(slash[idx+len("/.git/"):], "/")
	switch {
	case rel == "hooks" || strings.HasPrefix(rel, "hooks/"):
		return true
	case rel == "config" || rel == "config.worktree" || rel == "commondir":
		return true
	case rel == "objects/info/alternates" || rel == "objects/info/http-alternates":
		return true
	case strings.HasPrefix(rel, "modules/") || strings.HasPrefix(rel, "worktrees/"):
		return strings.HasSuffix(rel, "/config") ||
			strings.HasSuffix(rel, "/config.worktree") ||
			strings.HasSuffix(rel, "/commondir") ||
			strings.HasSuffix(rel, "/objects/info/alternates") ||
			strings.HasSuffix(rel, "/objects/info/http-alternates") ||
			strings.HasSuffix(rel, "/hooks") ||
			strings.Contains(rel, "/hooks/")
	default:
		return false
	}
}
