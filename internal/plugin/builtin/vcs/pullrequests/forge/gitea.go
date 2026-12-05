// gitea.go 实现 Gitea / Forgejo（/api/v1）拉取请求客户端（支持自建子路径、三分组、状态检查与审查动作）。
package forge

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

type giteaClient struct {
	account Account
	apiBase string
	http    *safeHTTP
}

func newGiteaClient(opts ClientOptions) *giteaClient {
	trimmed := strings.TrimRight(opts.Account.BaseURL, "/")
	apiBase := trimmed + "/api/v1"
	if strings.HasSuffix(trimmed, "/api/v1") {
		apiBase = trimmed
	}
	return &giteaClient{
		account: opts.Account,
		apiBase: apiBase,
		http:    newSafeHTTP(opts.Token, opts.Transport),
	}
}

func (c *giteaClient) Platform() Platform { return PlatformGitea }

func (c *giteaClient) headers(accept string) map[string]string {
	if accept == "" {
		accept = "application/json"
	}
	h := map[string]string{"Accept": accept}
	if tok := strings.TrimSpace(c.http.token); tok != "" {
		h["Authorization"] = "token " + tok
	}
	return h
}

func (c *giteaClient) Verify(ctx context.Context) (Identity, error) {
	var u struct {
		Login     string `json:"login"`
		FullName  string `json:"full_name"`
		AvatarURL string `json:"avatar_url"`
	}
	if _, err := c.http.doJSON(ctx, "GET", c.apiBase+"/user", c.headers(""), nil, &u); err != nil {
		return Identity{}, err
	}
	if strings.TrimSpace(u.Login) == "" {
		return Identity{}, errors.New("Gitea/Forgejo 未返回有效用户名")
	}
	return Identity{Username: u.Login, DisplayName: u.FullName, AvatarURL: u.AvatarURL}, nil
}

func (c *giteaClient) ListPRs(ctx context.Context, username string) ([]PRSummary, error) {
	user := strings.TrimSpace(username)
	if user == "" {
		user = c.account.Username
	}
	specs := []struct {
		group PRGroup
		query string
	}{
		{GroupWaitingReview, "type=pulls&state=open&review_requested=true&limit=50"},
		{GroupAuthored, "type=pulls&state=open&created=true&limit=50"},
		{GroupReviewed, "type=pulls&state=open&reviewed=true&limit=50"},
	}

	byKey := map[string]*PRSummary{}
	order := []string{}
	for _, sp := range specs {
		var list []struct {
			Number     int    `json:"number"`
			Title      string `json:"title"`
			State      string `json:"state"`
			HTMLURL    string `json:"html_url"`
			UpdatedAt  string `json:"updated_at"`
			Comments   int    `json:"comments"`
			Repository struct {
				FullName string `json:"full_name"`
			} `json:"repository"`
			User struct {
				Login     string `json:"login"`
				AvatarURL string `json:"avatar_url"`
			} `json:"user"`
		}
		if _, err := c.http.doJSON(ctx, "GET", c.apiBase+"/repos/issues/search?"+sp.query, c.headers(""), nil, &list); err != nil {
			return nil, err
		}
		for _, it := range list {
			repo := strings.Trim(it.Repository.FullName, "/")
			if repo == "" || it.Number <= 0 {
				continue
			}
			if sp.group == GroupReviewed && strings.EqualFold(it.User.Login, user) {
				continue
			}
			pr := PRSummary{
				AccountID:    c.account.ID,
				AccountLabel: c.account.DisplayTitle(),
				Platform:     PlatformGitea,
				BaseURL:      c.account.BaseURL,
				RepoFullName: repo,
				Number:       it.Number,
				Title:        it.Title,
				State:        it.State,
				Author:       it.User.Login,
				AuthorAvatar: it.User.AvatarURL,
				WebURL:       it.HTMLURL,
				UpdatedAt:    parseTimeFlexible(it.UpdatedAt),
				Checks:       CheckNone,
				CommentCount: it.Comments,
			}
			key := pr.Key()
			if existing, ok := byKey[key]; ok {
				existing.Groups = MergePRGroups(existing.Groups, sp.group)
			} else {
				pr.Groups = []PRGroup{sp.group}
				cp := pr
				byKey[key] = &cp
				order = append(order, key)
			}
		}
	}

	out := make([]PRSummary, 0, len(order))
	for _, k := range order {
		out = append(out, *byKey[k])
	}
	return out, nil
}

func (c *giteaClient) GetDetail(ctx context.Context, repoFull string, number int, includeDiff, includeComments bool) (PRDetail, error) {
	owner, repo, ok := splitTwoPartRepo(repoFull)
	if !ok || number <= 0 {
		return PRDetail{}, errors.New("Gitea/Forgejo 仓库名或 PR 编号无效")
	}
	repoBase := fmt.Sprintf("%s/repos/%s/%s", c.apiBase, url.PathEscape(owner), url.PathEscape(repo))
	var raw struct {
		Number       int    `json:"number"`
		Title        string `json:"title"`
		Body         string `json:"body"`
		State        string `json:"state"`
		Draft        bool   `json:"draft"`
		HTMLURL      string `json:"html_url"`
		UpdatedAt    string `json:"updated_at"`
		Comments     int    `json:"comments"`
		Additions    int    `json:"additions"`
		Deletions    int    `json:"deletions"`
		ChangedFiles int    `json:"changed_files"`
		User         struct {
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
	}
	if _, err := c.http.doJSON(ctx, "GET", fmt.Sprintf("%s/pulls/%d", repoBase, number), c.headers(""), nil, &raw); err != nil {
		return PRDetail{}, err
	}

	checks := c.fetchChecks(ctx, repoBase, raw.Head.SHA)
	det := PRDetail{
		Summary: PRSummary{
			AccountID:    c.account.ID,
			AccountLabel: c.account.DisplayTitle(),
			Platform:     PlatformGitea,
			BaseURL:      c.account.BaseURL,
			RepoFullName: owner + "/" + repo,
			Number:       raw.Number,
			Title:        raw.Title,
			State:        raw.State,
			Draft:        raw.Draft,
			Author:       raw.User.Login,
			AuthorAvatar: raw.User.AvatarURL,
			HeadBranch:   raw.Head.Ref,
			BaseBranch:   raw.Base.Ref,
			HeadSHA:      raw.Head.SHA,
			WebURL:       raw.HTMLURL,
			UpdatedAt:    parseTimeFlexible(raw.UpdatedAt),
			Checks:       aggregateCheckState(checks),
			Additions:    raw.Additions,
			Deletions:    raw.Deletions,
			ChangedFiles: raw.ChangedFiles,
			CommentCount: raw.Comments,
		},
		Body:   c.http.sanitizeString(raw.Body),
		Checks: checks,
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
		if _, err := c.http.doJSON(ctx, "GET", fmt.Sprintf("%s/issues/%d/comments?limit=100", repoBase, number), c.headers(""), nil, &cmts); err == nil {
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
		rawDiff, _, _, err := c.http.doBytes(ctx, "GET", fmt.Sprintf("%s/pulls/%d.diff", repoBase, number), c.headers("text/plain"), nil, true)
		if err != nil {
			return PRDetail{}, err
		}
		det.Diff = ParseUnifiedDiff(c.http.sanitizeString(string(rawDiff)))
	}
	return det, nil
}

func (c *giteaClient) fetchChecks(ctx context.Context, repoBase, sha string) []CheckItem {
	if sha == "" {
		return nil
	}
	var st struct {
		Statuses []struct {
			Context   string `json:"context"`
			Status    string `json:"status"`
			TargetURL string `json:"target_url"`
		} `json:"statuses"`
	}
	if _, err := c.http.doJSON(ctx, "GET", fmt.Sprintf("%s/commits/%s/status", repoBase, url.PathEscape(sha)), c.headers(""), nil, &st); err != nil {
		return nil
	}
	items := make([]CheckItem, 0, len(st.Statuses))
	for _, s := range st.Statuses {
		items = append(items, CheckItem{
			Name:       s.Context,
			Status:     s.Status,
			Conclusion: mapSimpleCheckState(s.Status),
			URL:        s.TargetURL,
		})
	}
	return items
}

func (c *giteaClient) SubmitReview(ctx context.Context, req ReviewRequest) error {
	owner, repo, ok := splitTwoPartRepo(req.RepoFullName)
	if !ok || req.Number <= 0 {
		return errors.New("无效的 Gitea/Forgejo 仓库名或 PR 编号")
	}
	body := strings.TrimSpace(req.Body)
	repoBase := fmt.Sprintf("%s/repos/%s/%s", c.apiBase, url.PathEscape(owner), url.PathEscape(repo))
	switch req.Action {
	case ActionComment:
		if body == "" {
			return errors.New("评论正文不能为空")
		}
		_, err := c.http.doJSON(ctx, "POST", fmt.Sprintf("%s/issues/%d/comments", repoBase, req.Number), c.headers(""), map[string]string{"body": body}, nil)
		return err
	case ActionApprove:
		payload := map[string]string{"event": "APPROVED"}
		if body != "" {
			payload["body"] = body
		}
		_, err := c.http.doJSON(ctx, "POST", fmt.Sprintf("%s/pulls/%d/reviews", repoBase, req.Number), c.headers(""), payload, nil)
		return err
	case ActionRequestChanges:
		if body == "" {
			return errors.New("请求修改时必须填写理由")
		}
		payload := map[string]string{"event": "REQUEST_CHANGES", "body": body}
		_, err := c.http.doJSON(ctx, "POST", fmt.Sprintf("%s/pulls/%d/reviews", repoBase, req.Number), c.headers(""), payload, nil)
		return err
	default:
		return fmt.Errorf("不支持的审查操作：%q", req.Action)
	}
}
