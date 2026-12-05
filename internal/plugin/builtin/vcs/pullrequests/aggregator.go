// aggregator.go 实现三分组 PR 聚合排序、按账号/标题/仓库/分支/编号筛选以及更新行变化检测。
package pullrequests

import (
	"sort"
	"strconv"
	"strings"
	"time"

	"plume/internal/plugin/builtin/vcs/pullrequests/forge"
)

// FilterOptions 描述 PR 列表的筛选条件。
type FilterOptions struct {
	AccountID string // 空串表示全部账号
	Query     string // 匹配标题、仓库名、头分支、尾分支、#编号或纯数字编号
}

// GroupedPRs 汇总按三分组归类且按更新时间降序排列后的 PR 切片。
type GroupedPRs struct {
	WaitingReview []forge.PRSummary
	Authored      []forge.PRSummary
	Reviewed      []forge.PRSummary
}

// Total 返回三分组去重前的条目总数（用于判断是否命中筛选结果）。
func (g GroupedPRs) Total() int {
	return len(g.WaitingReview) + len(g.Authored) + len(g.Reviewed)
}

// Snapshot 表示一次全量刷新后的跨账号 PR 聚合快照。
type Snapshot struct {
	Items         []forge.PRSummary
	AccountErrors map[string]string // accountID -> 脱敏后的错误提示
	FetchedAt     time.Time
	UpdatedKeys   map[string]bool // 相对上次刷新发生变化（新出现/更新时间/SHA/评论数变更）的 PR 键集合
}

// WaitingReviewCount 返回待当前用户审查的 PR 数量，用于活动栏角标与未读指示。
func (s Snapshot) WaitingReviewCount() int {
	n := 0
	for _, item := range s.Items {
		if item.HasGroup(forge.GroupWaitingReview) {
			n++
		}
	}
	return n
}

// FilterAndGroup 对 PR 列表执行账号与关键字筛选，并拆分到三分组（每组按 UpdatedAt 降序、Key 升序稳定排序）。
func FilterAndGroup(items []forge.PRSummary, opts FilterOptions) GroupedPRs {
	acctFilter := strings.TrimSpace(opts.AccountID)
	query := strings.ToLower(strings.TrimSpace(opts.Query))
	queryNum := strings.TrimPrefix(query, "#")

	filtered := make([]forge.PRSummary, 0, len(items))
	for _, pr := range items {
		if acctFilter != "" && pr.AccountID != acctFilter {
			continue
		}
		if query != "" && !matchesQuery(pr, query, queryNum) {
			continue
		}
		filtered = append(filtered, pr)
	}

	sort.SliceStable(filtered, func(i, j int) bool {
		if !filtered[i].UpdatedAt.Equal(filtered[j].UpdatedAt) {
			return filtered[i].UpdatedAt.After(filtered[j].UpdatedAt)
		}
		return filtered[i].Key() < filtered[j].Key()
	})

	var res GroupedPRs
	for _, pr := range filtered {
		if pr.HasGroup(forge.GroupWaitingReview) {
			res.WaitingReview = append(res.WaitingReview, pr)
		}
		if pr.HasGroup(forge.GroupAuthored) {
			res.Authored = append(res.Authored, pr)
		}
		if pr.HasGroup(forge.GroupReviewed) {
			res.Reviewed = append(res.Reviewed, pr)
		}
	}
	return res
}

func matchesQuery(pr forge.PRSummary, query, queryNum string) bool {
	if strings.Contains(strings.ToLower(pr.Title), query) {
		return true
	}
	if strings.Contains(strings.ToLower(pr.RepoFullName), query) {
		return true
	}
	if strings.Contains(strings.ToLower(pr.HeadBranch), query) || strings.Contains(strings.ToLower(pr.BaseBranch), query) {
		return true
	}
	if strings.Contains(strings.ToLower(pr.Author), query) || strings.Contains(strings.ToLower(pr.AccountLabel), query) {
		return true
	}
	numStr := strconv.Itoa(pr.Number)
	if queryNum != "" && (numStr == queryNum || strings.Contains("#"+numStr, query)) {
		return true
	}
	return false
}

// DiffUpdatedKeys 比较两次刷新快照，识别发生新增或实质更新的 PR 键集合（首次冷加载返回空集避免整屏闪烁）。
func DiffUpdatedKeys(prev, next []forge.PRSummary) map[string]bool {
	if len(prev) == 0 || len(next) == 0 {
		return nil
	}
	prevByKey := make(map[string]forge.PRSummary, len(prev))
	for _, p := range prev {
		prevByKey[p.Key()] = p
	}
	changed := map[string]bool{}
	for _, n := range next {
		k := n.Key()
		old, exists := prevByKey[k]
		if !exists {
			changed[k] = true
			continue
		}
		if !old.UpdatedAt.Equal(n.UpdatedAt) || old.HeadSHA != n.HeadSHA || old.CommentCount != n.CommentCount || old.Checks != n.Checks || old.Title != n.Title {
			changed[k] = true
		}
	}
	if len(changed) == 0 {
		return nil
	}
	return changed
}
