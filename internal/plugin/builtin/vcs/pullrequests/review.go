// review.go 提供评论、批准、请求修改的目标绑定校验与防串发审查载荷定义。
package pullrequests

import (
	"strings"

	"plume/internal/plugin/builtin/vcs/pullrequests/forge"
)

// ReviewSubmission 冻结一次审查提交的完整目标坐标（账号、仓库、PR 编号、动作与正文），
// 保证提交确认与异步网络写回期间即便用户切换了当前选中的 PR 也绝不串发。
type ReviewSubmission struct {
	AccountID    string
	AccountLabel string
	RepoFullName string
	Number       int
	Action       forge.ReviewAction
	Body         string
}

// PRKey 返回本次提交绑定的唯一 PR 键。
func (r ReviewSubmission) PRKey() string {
	return (forge.PRSummary{
		AccountID:    r.AccountID,
		RepoFullName: r.RepoFullName,
		Number:       r.Number,
	}).Key()
}

// ValidateReviewSubmission 校验审查提交的必填字段（请求修改强制非空理由，评论强制非空正文）。
func ValidateReviewSubmission(sub ReviewSubmission) error {
	if strings.TrimSpace(sub.AccountID) == "" || strings.TrimSpace(sub.RepoFullName) == "" || sub.Number <= 0 {
		return ErrAccountNotFound
	}
	body := strings.TrimSpace(sub.Body)
	switch sub.Action {
	case forge.ActionComment:
		if body == "" {
			return ErrCommentRequired
		}
	case forge.ActionRequestChanges:
		if body == "" {
			return ErrReasonRequired
		}
	case forge.ActionApprove:
		// 批准允许留空正文或附简短意见
	default:
		return ErrCommentRequired
	}
	return nil
}
