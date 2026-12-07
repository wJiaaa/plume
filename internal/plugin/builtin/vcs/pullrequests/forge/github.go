// github.go 实现 GitHub 与 GitHub Enterprise（/api/v3）拉取请求客户端（三分组、检查状态、Diff 与审查动作）。
package forge

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

type githubClient struct {
	account Account
	apiBase string
	http    *safeHTTP
}

func newGitHubClient(opts ClientOptions) *githubClient {
	return &githubClient{
		account: opts.Account,
		apiBase: githubAPIBase(opts.Account.BaseURL),
		http:    newSafeHTTP(opts.Token, opts.Transport),
	}
}

func githubAPIBase(baseURL string) string {
	u, err := url.Parse(baseURL)
	if err == nil && strings.EqualFold(u.Hostname(), "github.com") {
		return "https://api.github.com"
	}
	trimmed := strings.TrimRight(baseURL, "/")
	if strings.HasSuffix(trimmed, "/api/v3") {
		return trimmed
	}
	return trimmed + "/api/v3"
}

func (c *githubClient) Platform() Platform { return PlatformGitHub }

func (c *githubClient) headers(accept string) map[string]string {
	if accept == "" {
		accept = "application/vnd.github+json"
	}
	h := map[string]string{"Accept": accept, "X-GitHub-Api-Version": "2022-11-28"}
	if tok := strings.TrimSpace(c.http.token); tok != "" {
		h["Authorization"] = "Bearer " + tok
	}
	return h
}

func (c *githubClient) Verify(ctx context.Context) (Identity, error) {
	var u struct {
		Login     string `json:"login"`
		Name      string `json:"name"`
		AvatarURL string `json:"avatar_url"`
	}
	if _, err := c.http.doJSON(ctx, "GET", c.apiBase+"/user", c.headers(""), nil, &u); err != nil {
		return Identity{}, err
	}
	if strings.TrimSpace(u.Login) == "" {
		return Identity{}, errors.New("GitHub 未返回有效用户名")
	}
	return Identity{Username: u.Login, DisplayName: u.Name, AvatarURL: u.AvatarURL}, nil
}

func (c *githubClient) ListPRs(ctx context.Context, _ string) ([]PRSummary, error) {
	queries := []struct {
		group PRGroup
		q     string
	}{
		{GroupWaitingReview, "is:pr is:open review-requested:@me"},
		{GroupAuthored, "is:pr is:open author:@me"},
		{GroupReviewed, "is:pr is:open reviewed-by:@me -author:@me"},
	}

	byKey := map[string]*PRSummary{}
	order := []string{}
	for _, spec := range queries {
		var res struct {
			Items []struct {
				Number        int    `json:"number"`
				Title         string `json:"title"`
				State         string `json:"state"`
				Draft         bool   `json:"draft"`
				HTMLURL       string `json:"html_url"`
				RepositoryURL string `json:"repository_url"`
				UpdatedAt     string `json:"updated_at"`
				Comments      int    `json:"comments"`
				User          struct {
					Login     string `json:"login"`
					AvatarURL string `json:"avatar_url"`
				} `json:"user"`
			} `json:"items"`
		}
		ep := fmt.Sprintf("%s/search/issues?q=%s&sort=updated&order=desc&per_page=50", c.apiBase, url.QueryEscape(spec.q))
		if _, err := c.http.doJSON(ctx, "GET", ep, c.headers(""), nil, &res); err != nil {
			return nil, err
		}
		for _, item := range res.Items {
			repo := parseGitHubRepoFromAPIURL(item.RepositoryURL)
			if repo == "" || item.Number <= 0 {
				continue
			}
			pr := PRSummary{
				AccountID: c.account.ID, AccountLabel: c.account.DisplayTitle(),
				Platform: PlatformGitHub, BaseURL: c.account.BaseURL,
				RepoFullName: repo, Number: item.Number, Title: item.Title,
				State: item.State, Draft: item.Draft, Author: item.User.Login,
				AuthorAvatar: item.User.AvatarURL, WebURL: item.HTMLURL,
				UpdatedAt: parseTimeFlexible(item.UpdatedAt), Checks: CheckNone, CommentCount: item.Comments,
			}
			key := pr.Key()
			if existing, ok := byKey[key]; ok {
				existing.Groups = MergePRGroups(existing.Groups, spec.group)
			} else {
				pr.Groups = []PRGroup{spec.group}
				cp := pr
				byKey[key] = &cp
				order = append(order, key)
			}
		}
	}

	// 为由我创建的 PR（最多前 12 条）补充 head 分支与检查状态，供环境卡片精准匹配。
	enriched := 0
	for _, k := range order {
		pr := byKey[k]
		if !pr.HasGroup(GroupAuthored) || enriched >= 12 {
			continue
		}
		enriched++
		c.enrichPRBranchAndChecks(ctx, pr)
	}
	out := make([]PRSummary, 0, len(order))
	for _, k := range order {
		out = append(out, *byKey[k])
	}
	return out, nil
}

func (c *githubClient) enrichPRBranchAndChecks(ctx context.Context, pr *PRSummary) {
	owner, repo, ok := splitTwoPartRepo(pr.RepoFullName)
	if !ok {
		return
	}
	var raw struct {
		Head         struct{ Ref, SHA string } `json:"head"`
		Base         struct{ Ref string }      `json:"base"`
		Additions    int                       `json:"additions"`
		Deletions    int                       `json:"deletions"`
		ChangedFiles int                       `json:"changed_files"`
	}
	ep := fmt.Sprintf("%s/repos/%s/%s/pulls/%d", c.apiBase, url.PathEscape(owner), url.PathEscape(repo), pr.Number)
	if _, err := c.http.doJSON(ctx, "GET", ep, c.headers(""), nil, &raw); err != nil {
		return
	}
	pr.HeadBranch, pr.BaseBranch, pr.HeadSHA = raw.Head.Ref, raw.Base.Ref, raw.Head.SHA
	pr.Additions, pr.Deletions, pr.ChangedFiles = raw.Additions, raw.Deletions, raw.ChangedFiles
	if pr.HeadSHA != "" {
		pr.Checks = aggregateCheckState(c.fetchChecks(ctx, owner, repo, pr.HeadSHA))
	}
}

func (c *githubClient) GetDetail(ctx context.Context, repoFull string, number int, includeDiff, includeComments bool) (PRDetail, error) {
	owner, repo, ok := splitTwoPartRepo(repoFull)
	if !ok || number <= 0 {
		return PRDetail{}, errors.New("GitHub 仓库名格式应为 owner/repo 且 PR 编号须大于 0")
	}
	var raw struct {
		Number       int    `json:"number"`
		Title        string `json:"title"`
		Body         string `json:"body"`
		State        string `json:"state"`
		Draft        bool   `json:"draft"`
		HTMLURL      string `json:"html_url"`
		CreatedAt    string `json:"created_at"`
		UpdatedAt    string `json:"updated_at"`
		Additions    int    `json:"additions"`
		Deletions    int    `json:"deletions"`
		ChangedFiles int    `json:"changed_files"`
		Comments     int    `json:"comments"`
		Mergeable    *bool  `json:"mergeable"`
		Labels       []struct {
			Name string `json:"name"`
		} `json:"labels"`
		RequestedReviewers []struct {
			Login string `json:"login"`
		} `json:"requested_reviewers"`
		User struct {
			Login     string `json:"login"`
			AvatarURL string `json:"avatar_url"`
		} `json:"user"`
		Head struct{ Ref, SHA string } `json:"head"`
		Base struct{ Ref string }      `json:"base"`
	}
	baseRepoURL := fmt.Sprintf("%s/repos/%s/%s", c.apiBase, url.PathEscape(owner), url.PathEscape(repo))
	if _, err := c.http.doJSON(ctx, "GET", fmt.Sprintf("%s/pulls/%d", baseRepoURL, number), c.headers(""), nil, &raw); err != nil {
		return PRDetail{}, err
	}

	checks := c.fetchChecks(ctx, owner, repo, raw.Head.SHA)
	labels := make([]string, 0, len(raw.Labels))
	for _, lb := range raw.Labels {
		if lb.Name != "" {
			labels = append(labels, lb.Name)
		}
	}
	mergeable := ""
	if raw.Mergeable != nil {
		if *raw.Mergeable {
			mergeable = "MERGEABLE"
		} else {
			mergeable = "CONFLICTING"
		}
	}
	det := PRDetail{
		Summary: PRSummary{
			AccountID: c.account.ID, AccountLabel: c.account.DisplayTitle(),
			Platform: PlatformGitHub, BaseURL: c.account.BaseURL,
			RepoFullName: owner + "/" + repo, Number: raw.Number, Title: raw.Title,
			State: raw.State, Draft: raw.Draft, Author: raw.User.Login, AuthorAvatar: raw.User.AvatarURL,
			HeadBranch: raw.Head.Ref, BaseBranch: raw.Base.Ref, HeadSHA: raw.Head.SHA,
			WebURL: raw.HTMLURL, CreatedAt: parseTimeFlexible(raw.CreatedAt), UpdatedAt: parseTimeFlexible(raw.UpdatedAt),
			Checks: aggregateCheckState(checks), Mergeable: mergeable, Labels: labels,
			Additions: raw.Additions, Deletions: raw.Deletions,
			ChangedFiles: raw.ChangedFiles, CommentCount: raw.Comments,
		},
		Body:   c.http.sanitizeString(raw.Body),
		Checks: checks,
	}
	for _, rr := range raw.RequestedReviewers {
		if rr.Login != "" {
			det.Reviewers = append(det.Reviewers, PRReviewer{Login: rr.Login, State: "REQUESTED"})
		}
	}
	if includeComments {
		det.Comments = c.fetchComments(ctx, baseRepoURL, number)
	}
	if includeDiff {
		diff, err := c.fetchDiff(ctx, baseRepoURL, number)
		if err != nil {
			return PRDetail{}, err
		}
		det.Diff = diff
	}
	return det, nil
}

func (c *githubClient) fetchChecks(ctx context.Context, owner, repo, sha string) []CheckItem {
	if sha == "" {
		return nil
	}
	var cr struct {
		CheckRuns []struct {
			Name       string `json:"name"`
			Status     string `json:"status"`
			Conclusion string `json:"conclusion"`
			HTMLURL    string `json:"html_url"`
		} `json:"check_runs"`
	}
	ep := fmt.Sprintf("%s/repos/%s/%s/commits/%s/check-runs?per_page=50", c.apiBase, url.PathEscape(owner), url.PathEscape(repo), url.PathEscape(sha))
	if _, err := c.http.doJSON(ctx, "GET", ep, c.headers(""), nil, &cr); err == nil && len(cr.CheckRuns) > 0 {
		items := make([]CheckItem, 0, len(cr.CheckRuns))
		for _, r := range cr.CheckRuns {
			items = append(items, CheckItem{Name: r.Name, Status: r.Status, Conclusion: mapGitHubCheckConclusion(r.Status, r.Conclusion), URL: r.HTMLURL})
		}
		return items
	}
	var st struct {
		Statuses []struct {
			Context   string `json:"context"`
			State     string `json:"state"`
			TargetURL string `json:"target_url"`
		} `json:"statuses"`
	}
	sep := fmt.Sprintf("%s/repos/%s/%s/commits/%s/status", c.apiBase, url.PathEscape(owner), url.PathEscape(repo), url.PathEscape(sha))
	if _, err := c.http.doJSON(ctx, "GET", sep, c.headers(""), nil, &st); err == nil {
		items := make([]CheckItem, 0, len(st.Statuses))
		for _, s := range st.Statuses {
			items = append(items, CheckItem{Name: s.Context, Status: s.State, Conclusion: mapSimpleCheckState(s.State), URL: s.TargetURL})
		}
		return items
	}
	return nil
}

func (c *githubClient) fetchComments(ctx context.Context, baseRepoURL string, number int) []PRComment {
	var raw []struct {
		ID        int64  `json:"id"`
		Body      string `json:"body"`
		CreatedAt string `json:"created_at"`
		User      struct {
			Login     string `json:"login"`
			AvatarURL string `json:"avatar_url"`
		} `json:"user"`
	}
	ep := fmt.Sprintf("%s/issues/%d/comments?per_page=100", baseRepoURL, number)
	if _, err := c.http.doJSON(ctx, "GET", ep, c.headers(""), nil, &raw); err != nil {
		return nil
	}
	out := make([]PRComment, 0, len(raw))
	for _, it := range raw {
		out = append(out, PRComment{
			ID: fmt.Sprintf("%d", it.ID), Author: it.User.Login, AuthorAvatar: it.User.AvatarURL,
			Body: c.http.sanitizeString(it.Body), CreatedAt: parseTimeFlexible(it.CreatedAt), Kind: "comment",
		})
	}
	return out
}

func (c *githubClient) fetchDiff(ctx context.Context, baseRepoURL string, number int) (PRDiff, error) {
	raw, _, _, err := c.http.doBytes(ctx, "GET", fmt.Sprintf("%s/pulls/%d", baseRepoURL, number), c.headers("application/vnd.github.v3.diff"), nil, true)
	if err == nil && len(raw) > 0 {
		return ParseUnifiedDiff(c.http.sanitizeString(string(raw))), nil
	}
	var files []struct {
		Filename         string `json:"filename"`
		PreviousFilename string `json:"previous_filename"`
		Status           string `json:"status"`
		Additions        int    `json:"additions"`
		Deletions        int    `json:"deletions"`
		Patch            string `json:"patch"`
	}
	if _, ferr := c.http.doJSON(ctx, "GET", fmt.Sprintf("%s/pulls/%d/files?per_page=100", baseRepoURL, number), c.headers(""), nil, &files); ferr != nil {
		if err != nil {
			return PRDiff{}, err
		}
		return PRDiff{}, ferr
	}
	out := make([]DiffFile, 0, len(files))
	for _, f := range files {
		out = append(out, DiffFile{
			Path: f.Filename, OldPath: f.PreviousFilename, Status: statusByteFromWord(f.Status),
			Added: f.Additions, Removed: f.Deletions, Binary: f.Patch == "" && f.Additions == 0 && f.Deletions == 0,
			Patch: c.http.sanitizeString(f.Patch),
		})
	}
	return CapPRDiff(out), nil
}

func (c *githubClient) SubmitReview(ctx context.Context, req ReviewRequest) error {
	owner, repo, ok := splitTwoPartRepo(req.RepoFullName)
	if !ok || req.Number <= 0 {
		return errors.New("无效的仓库名或 PR 编号")
	}
	body := strings.TrimSpace(req.Body)
	baseRepoURL := fmt.Sprintf("%s/repos/%s/%s", c.apiBase, url.PathEscape(owner), url.PathEscape(repo))
	switch req.Action {
	case ActionComment:
		if body == "" {
			return errors.New("评论正文不能为空")
		}
		_, err := c.http.doJSON(ctx, "POST", fmt.Sprintf("%s/issues/%d/comments", baseRepoURL, req.Number), c.headers(""), map[string]string{"body": body}, nil)
		return err
	case ActionApprove:
		payload := map[string]string{"event": "APPROVE"}
		if body != "" {
			payload["body"] = body
		}
		_, err := c.http.doJSON(ctx, "POST", fmt.Sprintf("%s/pulls/%d/reviews", baseRepoURL, req.Number), c.headers(""), payload, nil)
		return err
	case ActionRequestChanges:
		if body == "" {
			return errors.New("请求修改时必须填写理由")
		}
		payload := map[string]string{"event": "REQUEST_CHANGES", "body": body}
		_, err := c.http.doJSON(ctx, "POST", fmt.Sprintf("%s/pulls/%d/reviews", baseRepoURL, req.Number), c.headers(""), payload, nil)
		return err
	default:
		return fmt.Errorf("不支持的审查操作：%q", req.Action)
	}
}

func parseGitHubRepoFromAPIURL(raw string) string {
	idx := strings.Index(raw, "/repos/")
	if idx < 0 {
		return ""
	}
	return strings.Trim(raw[idx+len("/repos/"):], "/")
}

func mapGitHubCheckConclusion(status, conclusion string) CheckState {
	if status != "" && !strings.EqualFold(status, "completed") {
		return CheckPending
	}
	switch strings.ToLower(conclusion) {
	case "success", "neutral", "skipped":
		return CheckSuccess
	case "failure", "timed_out", "cancelled", "action_required", "startup_failure":
		return CheckFailure
	default:
		return CheckPending
	}
}
