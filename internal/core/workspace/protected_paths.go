// protected_paths.go 定义全仓唯一的宿主机敏感目录、启动脚本与凭据文件清单，供应用层审批与各平台沙箱共享。
package workspace

import (
	"os"
	"path/filepath"
	"strings"
)

// HostProtectedPathSet 汇集相对用户主目录（$HOME）的受保护目录与文件基线。
// HomeDirs 与 HomeStartupFiles 在应用层命中 IsPersistenceOrCredWritePath（ask / auto 档强制人审；完全访问下按方案 B 直通）；
// SandboxExtraHomeDirs / HomeCredFiles / SandboxExtraHomeFiles 叠加给 OS 沙箱用于后置写拦截。
type HostProtectedPathSet struct {
	HomeDirs              []string
	SandboxExtraHomeDirs  []string
	HomeStartupFiles      []string
	HomeCredFiles         []string
	SandboxExtraHomeFiles []string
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
}

// HostProtectedPaths 返回全仓共享的宿主敏感路径集合副本。
func HostProtectedPaths() HostProtectedPathSet {
	return HostProtectedPathSet{
		HomeDirs:              append([]string(nil), hostProtectedPaths.HomeDirs...),
		SandboxExtraHomeDirs:  append([]string(nil), hostProtectedPaths.SandboxExtraHomeDirs...),
		HomeStartupFiles:      append([]string(nil), hostProtectedPaths.HomeStartupFiles...),
		HomeCredFiles:         append([]string(nil), hostProtectedPaths.HomeCredFiles...),
		SandboxExtraHomeFiles: append([]string(nil), hostProtectedPaths.SandboxExtraHomeFiles...),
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
