// attachments_media_path.go 对齐正文 Markdown 图片加载器的本机路径解析与安全边界校验（支持工作区相对路径、安全绝对路径与软链，拦截设备/跨共享 UNC/敏感凭据）。
package media

import (
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"plume/internal/app/state"
	"plume/internal/core/workspace"
)

const maxLocalMarkdownImageBytes = 20 << 20

var (
	localImageSecretPattern        = regexp.MustCompile(`(?i)(?:^|[/\\])(?:\.plume(?:-mygo)?[/\\](?:settings\.json|credentials\.json|vault\.key|magpie[/\\]credentials\.json|plugin-data[/\\][^/\\]+[/\\]credentials\.json|mcp-servers\.json|search\.json|git-accounts\.json|ssh-hosts\.json)|\.ssh|\.aws[/\\](?:credentials|config|sso[/\\]cache)|\.gnupg|\.netrc|\.npmrc|\.pypirc|\.docker[/\\]config\.json|\.config[/\\](?:gh[/\\]hosts\.yml|gcloud)|\.azure|\.kube[/\\]config|id_(?:rsa|ed25519|ecdsa|dsa)|[^/\\]+\.(?:pem|key|p12|pfx|jks))(?:$|[/\\])`)
	localImageSecretEnvPattern     = regexp.MustCompile(`(?i)(?:^|[/\\])\.env(?:\.[^/\\]+)?$`)
	localImageDataDirSecretPattern = regexp.MustCompile(`(?i)^(?:settings\.json|credentials\.json|vault\.key|magpie/credentials\.json|plugin-data/[^/]+/credentials\.json|mcp-servers\.json|search\.json|git-accounts\.json|ssh-hosts\.json)$`)
	localImageEnvExampleSuffixes   = []string{".example", ".sample", ".template", ".dist", ".defaults"}
)

// ResolveMarkdownLocalImagePath 解析并校验正文或文档 Markdown 本地图片路径（支持相对路径、本机绝对路径、~/、file:// 与本机软链），
// 与 chat/markdown 正文图片校验保持同一安全边界（拦截远程 URL、跨共享 UNC、系统伪文件系统、Windows 保留设备名、敏感凭据与超大/非常规文件）。
func ResolveMarkdownLocalImagePath(a *state.App, baseDir, dest string) (string, bool) {
	cand := strings.TrimSpace(dest)
	if cand == "" || strings.HasPrefix(cand, "data:") || isRemoteImageURL(cand) {
		return "", false
	}
	if strings.HasPrefix(strings.ToLower(cand), "file:") {
		if u, err := url.Parse(cand); err == nil && strings.EqualFold(u.Scheme, "file") {
			switch {
			case u.Opaque != "":
				cand = u.Opaque
			case u.Host != "" && !strings.EqualFold(u.Host, "localhost"):
				cand = "//" + u.Host + u.Path
			default:
				cand = u.Path
			}
		} else {
			cand = strings.TrimPrefix(cand, "file:")
		}
	} else if strings.Contains(cand, "://") {
		return "", false
	}
	if strings.HasPrefix(cand, "~/") || strings.HasPrefix(cand, `~\`) {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			cand = filepath.Join(home, cand[2:])
		}
	}
	cand = filepath.FromSlash(cand)
	if !filepath.IsAbs(cand) && !isUNCLikePath(cand) {
		if strings.TrimSpace(baseDir) == "" {
			return "", false
		}
		baseAbs, err := filepath.Abs(baseDir)
		if err != nil {
			return "", false
		}
		cand = filepath.Join(baseAbs, cand)
	}
	cand = filepath.Clean(cand)
	roots := localImagePreviewRoots(a, baseDir)
	dataDir := ""
	if a != nil {
		dataDir = a.DataDir
	}
	if !isSafeLocalImagePreviewPath(cand, roots, dataDir) {
		return "", false
	}
	resolved, err := filepath.EvalSymlinks(cand)
	if err != nil {
		return "", false
	}
	if !isSafeLocalImagePreviewPath(resolved, roots, dataDir) {
		return "", false
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxLocalMarkdownImageBytes {
		return "", false
	}
	return resolved, true
}

func localImagePreviewRoots(a *state.App, baseDir string) []string {
	var roots []string
	add := func(p string) {
		if p = strings.TrimSpace(p); p != "" {
			roots = append(roots, p)
		}
	}
	add(baseDir)
	if a == nil {
		return roots
	}
	if cur := a.CurrentSessionCWD(); cur != "" {
		add(cur)
	}
	for _, proj := range a.Projects() {
		add(proj.Path)
		for _, extra := range proj.ExtraFolders() {
			add(extra)
		}
	}
	return roots
}

func isRemoteImageURL(dest string) bool {
	lower := strings.ToLower(strings.TrimSpace(dest))
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

func isUNCLikePath(p string) bool {
	return strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, "//")
}

func isSafeLocalImagePreviewPath(rawPath string, roots []string, dataDir string) bool {
	p := strings.TrimSpace(rawPath)
	if p == "" || strings.ContainsRune(p, '\x00') {
		return false
	}
	if isUNCLikePath(p) {
		if !checkUNCImagePath(p, roots) {
			return false
		}
	} else {
		slash := filepath.ToSlash(filepath.Clean(strings.ReplaceAll(p, `\`, "/")))
		lower := strings.ToLower(slash)
		if lower == "/dev" || strings.HasPrefix(lower, "/dev/") || strings.HasPrefix(lower, "/proc/") || strings.HasPrefix(lower, "/sys/") {
			return false
		}
		lastSeg := slash
		if idx := strings.LastIndexByte(slash, '/'); idx >= 0 {
			lastSeg = slash[idx+1:]
		}
		if workspace.IsWindowsReservedDeviceName(lastSeg) {
			return false
		}
	}
	return !isSecretImagePath(p) && !isDataDirSecretImagePath(dataDir, p)
}

func checkUNCImagePath(rawPath string, roots []string) bool {
	server, share, relSegs, ok := workspace.ParseUNCSharePath(rawPath)
	if !ok {
		return false
	}
	for _, seg := range relSegs {
		if workspace.IsWindowsReservedDeviceName(seg) {
			return false
		}
	}
	for _, r := range roots {
		rServer, rShare, _, rOK := workspace.ParseUNCSharePath(r)
		if rOK && strings.EqualFold(server, rServer) && strings.EqualFold(share, rShare) {
			return true
		}
	}
	return false
}

func isSecretImagePath(p string) bool {
	slash := filepath.ToSlash(filepath.Clean(p))
	if localImageSecretPattern.MatchString(slash) {
		return true
	}
	if !localImageSecretEnvPattern.MatchString(slash) {
		return false
	}
	base := strings.ToLower(filepath.Base(slash))
	if strings.HasPrefix(base, ".env.") {
		for _, suf := range localImageEnvExampleSuffixes {
			if strings.HasSuffix(base, suf) {
				return false
			}
		}
	}
	return true
}

func isDataDirSecretImagePath(dataDir, target string) bool {
	if strings.TrimSpace(dataDir) == "" || strings.TrimSpace(target) == "" {
		return false
	}
	base, err := filepath.Abs(dataDir)
	if err != nil {
		return false
	}
	if realBase, err := filepath.EvalSymlinks(base); err == nil {
		base = realBase
	}
	rel, err := filepath.Rel(base, filepath.Clean(target))
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	return localImageDataDirSecretPattern.MatchString(filepath.ToSlash(rel))
}
