// gitee.go 实现 Gitee（码云）拉取请求客户端：扫描最近推送的 20 个仓库，仅归入等你审查/由我创建（无已审查组）。
package forge

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

const giteeMaxRecentRepos = 20

type giteeClient struct {
	account Account
	apiBase string
	http    *safeHTTP
}

func newGiteeClient(opts ClientOptions) *giteeClient {
	trimmed := strings.TrimRight(opts.Account.BaseURL, "/")
	apiBase := trimmed + "/api/v5"
	if strings.HasSuffix(trimmed, "/api/v5") {
		apiBase = trimmed
	}
	return &giteeClient{
		account: opts.Account,
		apiBase: apiBase,
		http:    newSafeHTTP(opts.Token, opts.Transport),
	}
}

func (c *giteeClient) Platform() Platform { return PlatformGitee }

func (c *giteeClient) headers() map[string]string {
	h := map[string]string{"Accept": "application/json"}
	if tok := strings.TrimSpace(c.http.token); tok != "" {
		h["Authorization"] = "Bearer " + tok
	}
	return h
}

func (c *giteeClient) Verify(ctx context.Context) (Identity, error) {
	var u struct {
		Login     string `json:"login"`
		Name      string `json:"name"`
		AvatarURL string `json:"avatar_url"`
	}
	if _, err := c.http.doJSON(ctx, "GET", c.apiBase+"/user", c.headers(), nil, &u); err != nil {
		return Identity{}, err
	}
	if strings.TrimSpace(u.Login) == "" {
		return Identity{}, errors.New("Gitee 未返回有效用户名")
	}
	return Identity{Username: u.Login, DisplayName: u.Name, AvatarURL: u.AvatarURL}, nil
}

type giteePRItem struct {
	Number    int    `json:"number"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	State     string `json:"state"`
	Draft     bool   `json:"draft"`
	HTMLURL   string `json:"html_url"`
	UpdatedAt string `json:"updated_at"`
	Comments  int    `json:"comments"`
	User      struct {
		Login     string `json:"login"`
		AvatarURL string `json:"avatar_url"`
	} `json:"user"`
	Head struct {
		Ref string `json:"ref"`
		SHA string `json:"sha"`
	} `json:"head"`
	Base struct {
		Ref string `json:"ref"`
	} `json:"base"`
	Assignees []struct {
		Login string `json:"login"`
	} `json:"assignees"`
	Testers []struct {
		Login string `json:"login"`
	} `json:"testers"`
}

func (c *giteeClient) ListPRs(ctx context.Context, username string) ([]PRSummary, error) {
	user := strings.TrimSpace(username)
	if user == "" {
		user = c.account.Username
	}
	var repos []struct {
		FullName string `json:"full_name"`
	}
	ep := fmt.Sprintf("%s/user/repos?sort=pushed&direction=desc&per_page=%d&page=1", c.apiBase, giteeMaxRecentRepos)
	if _, err := c.http.doJSON(ctx, "GET", ep, c.headers(), nil, &repos); err != nil {
		return nil, err
	}
	if len(repos) > giteeMaxRecentRepos {
		repos = repos[:giteeMaxRecentRepos]
	}

	var out []PRSummary
	for _, r := range repos {
		owner, name, ok := splitTwoPartRepo(r.FullName)
		if !ok {
			continue
		}
		var list []giteePRItem
		prEP := fmt.Sprintf("%s/repos/%s/%s/pulls?state=open&sort=updated&direction=desc&per_page=30", c.apiBase, url.PathEscape(owner), url.PathEscape(name))
		if _, err := c.http.doJSON(ctx, "GET", prEP, c.headers(), nil, &list); err != nil {
			continue
		}
		for _, it := range list {
			var groups []PRGroup
			isAuthor := strings.EqualFold(it.User.Login, user)
			if isAuthor {
				groups = MergePRGroups(groups, GroupAuthored)
			}
			if !isAuthor && giteeMentionsUser(it, user) {
				groups = MergePRGroups(groups, GroupWaitingReview)
			}
			if len(groups) == 0 {
				continue
			}
			pr := c.toPRSummary(it, owner+"/"+name)
			pr.Groups = groups
			out = append(out, pr)
		}
	}
	return out, nil
}

func giteeMentionsUser(it giteePRItem, user string) bool {
	for _, a := range it.Assignees {
		if strings.EqualFold(a.Login, user) {
			return true
		}
	}
	for _, t := range it.Testers {
		if strings.EqualFold(t.Login, user) {
			return true
		}
	}
	return false
}

func (c *giteeClient) toPRSummary(it giteePRItem, repo string) PRSummary {
	return PRSummary{
		AccountID:    c.account.ID,
		AccountLabel: c.account.DisplayTitle(),
		Platform:     PlatformGitee,
		BaseURL:      c.account.BaseURL,
		RepoFullName: repo,
		Number:       it.Number,
		Title:        it.Title,
		State:        it.State,
		Draft:        it.Draft,
		Author:       it.User.Login,
		AuthorAvatar: it.User.AvatarURL,
		HeadBranch:   it.Head.Ref,
		BaseBranch:   it.Base.Ref,
		HeadSHA:      it.Head.SHA,
		WebURL:       it.HTMLURL,
		UpdatedAt:    parseTimeFlexible(it.UpdatedAt),
		Checks:       CheckNone,
		CommentCount: it.Comments,
	}
}

func (c *giteeClient) GetDetail(ctx context.Context, repoFull string, number int, includeDiff, includeComments bool) (PRDetail, error) {
	owner, repo, ok := splitTwoPartRepo(repoFull)
	if !ok || number <= 0 {
		return PRDetail{}, errors.New("Gitee 仓库名或 PR 编号无效")
	}
	prBase := fmt.Sprintf("%s/repos/%s/%s/pulls/%d", c.apiBase, url.PathEscape(owner), url.PathEscape(repo), number)
	var it giteePRItem
	if _, err := c.http.doJSON(ctx, "GET", prBase, c.headers(), nil, &it); err != nil {
		return PRDetail{}, err
	}
	det := PRDetail{
		Summary: c.toPRSummary(it, owner+"/"+repo),
		Body:    c.http.sanitizeString(it.Body),
	}

	if includeComments {
		var cmts []struct {
			ID        int64  `json:"id"`
			Body      string `json:"body"`
			CreatedAt string `json:"created_at"`
			User      struct {
				Login     string `json:"login"`
				AvatarURL string `json:"avatar_url"`
			} `json:"user"`
		}
		if _, err := c.http.doJSON(ctx, "GET", prBase+"/comments?per_page=100", c.headers(), nil, &cmts); err == nil {
			for _, cm := range cmts {
				det.Comments = append(det.Comments, PRComment{
					ID:           fmt.Sprintf("%d", cm.ID),
					Author:       cm.User.Login,
					AuthorAvatar: cm.User.AvatarURL,
					Body:         c.http.sanitizeString(cm.Body),
					CreatedAt:    parseTimeFlexible(cm.CreatedAt),
					Kind:         "comment",
				})
			}
		}
	}

	if includeDiff {
		var files []struct {
			Filename  string `json:"filename"`
			Status    string `json:"status"`
			Additions string `json:"additions"`
			Deletions string `json:"deletions"`
			Patch     struct {
				Diff string `json:"diff"`
			} `json:"patch"`
		}
		if _, err := c.http.doJSON(ctx, "GET", prBase+"/files", c.headers(), nil, &files); err != nil {
			return PRDetail{}, err
		}
		out := make([]DiffFile, 0, len(files))
		for _, f := range files {
			out = append(out, DiffFile{
				Path:   f.Filename,
				Status: statusByteFromWord(f.Status),
				Patch:  c.http.sanitizeString(f.Patch.Diff),
			})
		}
		det.Diff = CapPRDiff(out)
		det.Summary.ChangedFiles = det.Diff.TotalFiles
		for _, f := range det.Diff.Files {
			det.Summary.Additions += f.Added
			det.Summary.Deletions += f.Removed
		}
	}
	return det, nil
}

func (c *giteeClient) SubmitReview(ctx context.Context, req ReviewRequest) error {
	owner, repo, ok := splitTwoPartRepo(req.RepoFullName)
	if !ok || req.Number <= 0 {
		return errors.New("无效的 Gitee 仓库名或 PR 编号")
	}
	body := strings.TrimSpace(req.Body)
	prBase := fmt.Sprintf("%s/repos/%s/%s/pulls/%d", c.apiBase, url.PathEscape(owner), url.PathEscape(repo), req.Number)
	switch req.Action {
	case ActionComment:
		if body == "" {
			return errors.New("评论正文不能为空")
		}
		_, err := c.http.doJSON(ctx, "POST", prBase+"/comments", c.headers(), map[string]string{"body": body}, nil)
		return err
	case ActionApprove:
		if _, err := c.http.doJSON(ctx, "POST", prBase+"/review", c.headers(), map[string]any{"force": false}, nil); err != nil {
			return err
		}
		if body != "" {
			_, err := c.http.doJSON(ctx, "POST", prBase+"/comments", c.headers(), map[string]string{"body": body}, nil)
			return err
		}
		return nil
	case ActionRequestChanges:
		if body == "" {
			return errors.New("请求修改时必须填写理由")
		}
		_, err := c.http.doJSON(ctx, "POST", prBase+"/comments", c.headers(), map[string]string{"body": "[请求修改] " + body}, nil)
		return err
	default:
		return fmt.Errorf("不支持的审查操作：%q", req.Action)
	}
}
