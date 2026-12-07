// Package forge 提供 GitHub/Enterprise、GitLab、Gitee 与 Gitea/Forgejo 四大代码托管平台的只读/审查客户端。
// 本包属于 L1 纯领域层（零 GUI），统一实施禁自动重定向、无浏览器 Cookie、响应限流、头像防 SSRF、300×4000 Diff 硬限与脱敏。
//
// types.go 定义跨平台统一的账号、拉取请求、检查项、活动评论、代码 Diff 与审查动作模型。
package forge

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Platform 标识受支持的代码托管平台类型。
type Platform string

const (
	PlatformGitHub Platform = "github"
	PlatformGitLab Platform = "gitlab"
	PlatformGitee  Platform = "gitee"
	PlatformGitea  Platform = "gitea"
)

// AllPlatforms 按界面展示顺序列出全部受支持的代码托管平台。
var AllPlatforms = []Platform{
	PlatformGitHub,
	PlatformGitLab,
	PlatformGitee,
	PlatformGitea,
}

// PRGroup 标识拉取请求列表的三个业务分组。
type PRGroup string

const (
	GroupWaitingReview PRGroup = "waiting_review" // 等你审查
	GroupAuthored      PRGroup = "authored"       // 由我创建
	GroupReviewed      PRGroup = "reviewed"       // 之前已审查（Gitee 不提供）
)

// CheckState 标识拉取请求关联 CI / 状态检查的聚合结论。
type CheckState string

const (
	CheckNone    CheckState = "none"
	CheckPending CheckState = "pending"
	CheckSuccess CheckState = "success"
	CheckFailure CheckState = "failure"
)

// ReviewAction 标识用户在拉取请求详情底部可执行的三类操作。
type ReviewAction string

const (
	ActionComment        ReviewAction = "comment"
	ActionApprove        ReviewAction = "approve"
	ActionRequestChanges ReviewAction = "request_changes"
)

// PlatformMeta 描述代码托管平台的展示名称、默认实例地址、所需 PAT 权限与令牌创建链接。
type PlatformMeta struct {
	Platform        Platform
	DisplayName     string
	DefaultBaseURL  string
	ScopesZH        string
	ScopesEN        string
	TokenCreatePath string // 相对实例根路径的创建令牌页面
	SupportsReviewd bool
}

// Account 存储单个已连接的代码托管账号非敏感元数据（绝不包含明文 PAT）。
type Account struct {
	ID          string    `json:"id"`
	Platform    Platform  `json:"platform"`
	BaseURL     string    `json:"baseUrl"`
	Label       string    `json:"label,omitempty"`
	Username    string    `json:"username"`
	DisplayName string    `json:"displayName,omitempty"`
	AvatarURL   string    `json:"avatarUrl,omitempty"`
	Enabled     bool      `json:"enabled"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// DisplayTitle 返回账号在设置页与筛选下拉中的友好展示名。
func (a Account) DisplayTitle() string {
	if s := strings.TrimSpace(a.Label); s != "" {
		return s
	}
	if s := strings.TrimSpace(a.Username); s != "" {
		return fmt.Sprintf("%s (@%s)", MetaFor(a.Platform).DisplayName, s)
	}
	return MetaFor(a.Platform).DisplayName
}

// Identity 表示平台验证凭据后返回的当前登录用户信息。
type Identity struct {
	Username    string
	DisplayName string
	AvatarURL   string
}

// CheckItem 表示单条 CI / 流水线 / Commit Status 检查记录。
type CheckItem struct {
	Name       string
	Status     string
	Conclusion CheckState
	URL        string
}

// PRSummary 是跨平台归一化的拉取请求列表摘要项。
type PRSummary struct {
	AccountID    string
	AccountLabel string
	Platform     Platform
	BaseURL      string
	RepoFullName string // 如 owner/repo 或 group/sub/repo
	Number       int
	Title        string
	State        string // open | closed | merged
	Draft        bool
	Author       string
	AuthorAvatar string
	HeadBranch   string
	BaseBranch   string
	HeadSHA      string
	WebURL       string
	CreatedAt    time.Time
	UpdatedAt    time.Time
	Groups       []PRGroup
	Checks       CheckState
	ReviewState  string
	Mergeable    string // "MERGEABLE" | "CONFLICTING" | ""
	Labels       []string
	Additions    int
	Deletions    int
	ChangedFiles int
	CommentCount int
}

// Key 返回跨账号全局唯一的拉取请求键，用于草稿隔离、选中追踪与更新行高亮。
func (p PRSummary) Key() string {
	return fmt.Sprintf("%s::%s#%d", strings.TrimSpace(p.AccountID), strings.ToLower(strings.TrimSpace(p.RepoFullName)), p.Number)
}

// HasGroup 报告该 PR 是否归属指定分组。
func (p PRSummary) HasGroup(g PRGroup) bool {
	for _, x := range p.Groups {
		if x == g {
			return true
		}
	}
	return false
}

// PRReviewer 表示拉取请求上的审查人及其当前评审结论。
type PRReviewer struct {
	Login string
	State string // "APPROVED" | "CHANGES_REQUESTED" | "REQUESTED" | "COMMENTED" | "DISMISSED"
}

// PRCommit 表示拉取请求活动时间线中的单条提交摘要。
type PRCommit struct {
	SHA       string
	Headline  string
	Author    string
	CreatedAt time.Time
}

// PRComment 表示拉取请求上的单条普通评论、审查意见或行级评注。
type PRComment struct {
	ID           string
	Author       string
	AuthorAvatar string
	Body         string
	CreatedAt    time.Time
	Path         string
	Line         int
	Kind         string // "comment" | "review" | "system"
	ReviewState  string // 可选："APPROVED" | "CHANGES_REQUESTED" | "COMMENTED" | "DISMISSED"
}

// DiffFile 表示拉取请求变更中的单个文件 Diff 切片。
type DiffFile struct {
	Path           string
	OldPath        string
	Status         byte // 'A' | 'M' | 'D' | 'R'
	Added          int
	Removed        int
	Binary         bool
	Patch          string
	TruncatedLines bool
}

// PRDiff 表示受 300 文件 × 4000 行/文件硬限约束的完整 PR Diff 集合。
type PRDiff struct {
	Files          []DiffFile
	TotalFiles     int
	TruncatedFiles bool
}

// PRDetail 聚合单个拉取请求的完整只读详情（正文、检查明细、审查者、提交、评论活动与受限代码变更）。
type PRDetail struct {
	Summary   PRSummary
	Body      string
	Checks    []CheckItem
	Reviewers []PRReviewer
	Commits   []PRCommit
	Comments  []PRComment
	Diff      PRDiff
}

// ReviewRequest 描述提交评论、批准或请求修改的参数载荷。
type ReviewRequest struct {
	RepoFullName string
	Number       int
	Action       ReviewAction
	Body         string
}

// Client 定义四大代码托管平台统一实现的网络访问契约（仅只读与审查写回，严禁合并/推送）。
type Client interface {
	Platform() Platform
	Verify(ctx context.Context) (Identity, error)
	ListPRs(ctx context.Context, username string) ([]PRSummary, error)
	GetDetail(ctx context.Context, repo string, number int, includeDiff, includeComments bool) (PRDetail, error)
	SubmitReview(ctx context.Context, req ReviewRequest) error
}

// ClientOptions 配置构造平台客户端所需的账号实例地址、解密后的 PAT 与可选底层网络覆盖（仅供测试注入）。
type ClientOptions struct {
	Account   Account
	Token     string
	Transport httpRoundTripper // 仅测试注入 mock Transport；为空时使用受控系统代理网络栈
}
