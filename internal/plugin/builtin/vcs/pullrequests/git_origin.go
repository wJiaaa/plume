// git_origin.go 通过 gitutil 只读安全执行接口读取工作区 origin URL 与当前分支，并匹配「由我创建」的拉取请求。
package pullrequests

import (
	"context"
	"strings"
	"time"

	"plume/internal/core/workspace/gitutil"
	"plume/internal/plugin/builtin/vcs/pullrequests/forge"
)

// RepoHeadInfo 记录本地 Git 目录的 origin 远端地址与当前检出分支。
type RepoHeadInfo struct {
	OriginURL string
	Branch    string
}

// ReadRepoHeadInfo 安全只读地读取指定本地工作目录的 origin URL 与当前分支名（零修改 gitutil）。
func ReadRepoHeadInfo(ctx context.Context, cwd string) (RepoHeadInfo, bool) {
	dir := strings.TrimSpace(cwd)
	if dir == "" {
		return RepoHeadInfo{}, false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	// RunSafeReadLimited 内部会先查询动态驱动配置再执行只读命令，预留充足预算避免并发负载下误超时。
	rctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	origin, err := gitutil.RunSafeReadLimited(rctx, dir, 4096, "config", "--get", "remote.origin.url")
	if err != nil {
		return RepoHeadInfo{}, false
	}
	origin = strings.TrimSpace(origin)
	if origin == "" {
		return RepoHeadInfo{}, false
	}
	branch, err := gitutil.RunSafeReadLimited(rctx, dir, 1024, "symbolic-ref", "--short", "-q", "HEAD")
	if err != nil || strings.TrimSpace(branch) == "" {
		branch, err = gitutil.RunSafeReadLimited(rctx, dir, 1024, "rev-parse", "--abbrev-ref", "HEAD")
		if err != nil {
			return RepoHeadInfo{OriginURL: origin}, true
		}
	}
	branch = strings.TrimSpace(branch)
	if branch == "HEAD" {
		branch = ""
	}
	return RepoHeadInfo{OriginURL: origin, Branch: branch}, true
}

// MatchAuthoredPRForRepo 在 PR 列表中查找与本地 origin 和当前分支匹配且属于「由我创建」分组的 PR。
func MatchAuthoredPRForRepo(items []forge.PRSummary, originURL, branch string) (forge.PRSummary, bool) {
	b := strings.TrimSpace(branch)
	if strings.TrimSpace(originURL) == "" || b == "" {
		return forge.PRSummary{}, false
	}
	for _, pr := range items {
		if !pr.HasGroup(forge.GroupAuthored) {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(pr.HeadBranch), b) {
			continue
		}
		if forge.MatchRemoteToPR(originURL, pr.BaseURL, pr.RepoFullName) {
			return pr, true
		}
	}
	return forge.PRSummary{}, false
}
