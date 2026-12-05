// factory.go 提供四平台元数据目录、客户端工厂函数与 Git Remote URL 规范化匹配器。
package forge

import (
	"fmt"
	"net/url"
	"strings"
)

var platformMetas = map[Platform]PlatformMeta{
	PlatformGitHub: {
		Platform:        PlatformGitHub,
		DisplayName:     "GitHub",
		DefaultBaseURL:  "https://github.com",
		ScopesZH:        "Classic Token 需勾选 repo（私有仓）或 public_repo（公开仓）；Fine-grained Token 需 Pull requests（读/写）与 Commit statuses（只读）。",
		ScopesEN:        "Classic token: repo (private) or public_repo (public). Fine-grained: Pull requests (read/write) & Commit statuses (read).",
		TokenCreatePath: "/settings/tokens/new?description=Plume+Pull+Requests&scopes=repo",
		SupportsReviewd: true,
	},
	PlatformGitLab: {
		Platform:        PlatformGitLab,
		DisplayName:     "GitLab",
		DefaultBaseURL:  "https://gitlab.com",
		ScopesZH:        "需要 api 权限（若仅只读查看可仅勾选 read_api，提交评论/批准需要 api）。",
		ScopesEN:        "Requires api scope (read_api for read-only browsing; api to post comments and approvals).",
		TokenCreatePath: "/-/user_settings/personal_access_tokens",
		SupportsReviewd: true,
	},
	PlatformGitee: {
		Platform:        PlatformGitee,
		DisplayName:     "Gitee",
		DefaultBaseURL:  "https://gitee.com",
		ScopesZH:        "需要 projects、pull_requests 与 user_info 权限（仅扫描最近推送的 20 个仓库）。",
		ScopesEN:        "Requires projects, pull_requests, and user_info scopes (scans the 20 most recently pushed repos).",
		TokenCreatePath: "/profile/personal_access_tokens/new",
		SupportsReviewd: false,
	},
	PlatformGitea: {
		Platform:        PlatformGitea,
		DisplayName:     "Gitea / Forgejo",
		DefaultBaseURL:  "https://gitea.com",
		ScopesZH:        "需要 read:user 与 write:repository（或 write:issue）权限以查看与审查 PR。",
		ScopesEN:        "Requires read:user and write:repository (or write:issue) scopes to browse and review PRs.",
		TokenCreatePath: "/user/settings/applications",
		SupportsReviewd: true,
	},
}

// MetaFor 返回指定代码托管平台的静态元数据（默认地址、所需权限与建 Token 路径）。
func MetaFor(p Platform) PlatformMeta {
	if m, ok := platformMetas[p]; ok {
		return m
	}
	return platformMetas[PlatformGitHub]
}

// TokenCreateURL 基于用户填写的实例地址拼装前往创建个人访问令牌的完整网页链接。
func TokenCreateURL(p Platform, rawBaseURL string) string {
	meta := MetaFor(p)
	base, err := NormalizeBaseURL(p, rawBaseURL)
	if err != nil {
		base = meta.DefaultBaseURL
	}
	return strings.TrimRight(base, "/") + meta.TokenCreatePath
}

// NewClient 根据账号所属平台构造对应的安全网络客户端。
func NewClient(opts ClientOptions) (Client, error) {
	base, err := NormalizeBaseURL(opts.Account.Platform, opts.Account.BaseURL)
	if err != nil {
		return nil, err
	}
	opts.Account.BaseURL = base
	switch opts.Account.Platform {
	case PlatformGitHub:
		return newGitHubClient(opts), nil
	case PlatformGitLab:
		return newGitLabClient(opts), nil
	case PlatformGitee:
		return newGiteeClient(opts), nil
	case PlatformGitea:
		return newGiteaClient(opts), nil
	default:
		return nil, fmt.Errorf("不支持的代码托管平台：%q", opts.Account.Platform)
	}
}

// ParseGitRemote 将 SSH / HTTPS 形式的 Git origin URL 规范化为 (host, repoPath)，例如 ("github.com", "org/repo")。
// 对于带实例子路径的 GitLab（如 https://git.corp.com/gitlab/team/sub/repo.git），保留完整路径以便前缀剥离匹配。
func ParseGitRemote(raw string) (host, repoPath string, ok bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", "", false
	}
	// SCP 风格：git@github.com:owner/repo.git
	if !strings.Contains(s, "://") {
		if at := strings.IndexByte(s, '@'); at >= 0 {
			rest := s[at+1:]
			if colon := strings.IndexByte(rest, ':'); colon > 0 {
				h := strings.ToLower(strings.TrimSpace(rest[:colon]))
				p := normalizeRepoPath(rest[colon+1:])
				return h, p, h != "" && p != ""
			}
		}
		return "", "", false
	}
	u, err := url.Parse(s)
	if err != nil || strings.TrimSpace(u.Host) == "" {
		return "", "", false
	}
	h := strings.ToLower(u.Hostname())
	p := normalizeRepoPath(u.Path)
	return h, p, h != "" && p != ""
}

// MatchRemoteToPR 判断本地 Git origin URL 是否指向该拉取请求所在的实例与仓库（兼容实例子路径与 .git 后缀）。
func MatchRemoteToPR(originURL, instanceBaseURL, prRepoFullName string) bool {
	rHost, rPath, ok := ParseGitRemote(originURL)
	if !ok {
		return false
	}
	inst, err := url.Parse(strings.TrimSpace(instanceBaseURL))
	if err != nil || inst.Host == "" {
		return false
	}
	instHost := strings.ToLower(inst.Hostname())
	if rHost != instHost {
		return false
	}
	subPath := normalizeRepoPath(inst.Path)
	want := normalizeRepoPath(prRepoFullName)
	if want == "" {
		return false
	}
	if subPath != "" {
		if strings.EqualFold(rPath, subPath+"/"+want) {
			return true
		}
	}
	return strings.EqualFold(rPath, want)
}

func normalizeRepoPath(p string) string {
	s := strings.TrimSpace(p)
	s = strings.TrimPrefix(s, "/")
	s = strings.TrimSuffix(s, "/")
	s = strings.TrimSuffix(s, ".git")
	return strings.ToLower(s)
}

func splitTwoPartRepo(full string) (owner, repo string, ok bool) {
	parts := strings.Split(strings.Trim(strings.TrimSpace(full), "/"), "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	return parts[0], parts[1], true
}

func mapSimpleCheckState(state string) CheckState {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "success", "passed":
		return CheckSuccess
	case "failure", "failed", "error", "canceled", "cancelled":
		return CheckFailure
	case "pending", "running", "created", "waiting_for_resource", "preparing":
		return CheckPending
	default:
		return CheckNone
	}
}

func aggregateCheckState(items []CheckItem) CheckState {
	if len(items) == 0 {
		return CheckNone
	}
	hasPending := false
	for _, it := range items {
		if it.Conclusion == CheckFailure {
			return CheckFailure
		}
		if it.Conclusion == CheckPending {
			hasPending = true
		}
	}
	if hasPending {
		return CheckPending
	}
	return CheckSuccess
}

func statusByteFromWord(word string) byte {
	switch strings.ToLower(strings.TrimSpace(word)) {
	case "added", "new":
		return 'A'
	case "removed", "deleted":
		return 'D'
	case "renamed":
		return 'R'
	default:
		return 'M'
	}
}
