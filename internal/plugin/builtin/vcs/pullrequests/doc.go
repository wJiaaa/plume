// Package pullrequests 实现 plume.pull-requests 多平台拉取请求与代码托管的 L1 纯领域内核（零 GUI）。
// 涵盖 Vault 加密账号存储（"forge:" 前缀、零回显、防 vault.key 不可读误清空、停用暂停读取、退出删令牌）、
// 三分组 PR 聚合与筛选、审查提交校验、read_pull_request 只读 Agent 工具与 PR.md 临时目录生成。
package pullrequests

import "errors"

const (
	// PluginID 为多平台拉取请求内置插件的保留插件标识。
	PluginID = "plume.pull-requests"
	// RailPageID 为活动栏「拉取请求」独立页面的唯一路由标识。
	RailPageID = "pull-requests"
	// ToolReadPullRequest 为注册给 Agent 的只读拉取请求详情工具名。
	ToolReadPullRequest = "read_pull_request"
	// VaultKeyPrefix 为代码托管账号个人访问令牌在 Vault 中的键名前缀。
	VaultKeyPrefix = "forge:"
)

var (
	// ErrAccountNotFound 表示请求的托管账号不存在。
	ErrAccountNotFound = errors.New("pullrequests: account not found")
	// ErrAccountDisabled 表示账号处于停用状态，已暂停令牌读取与远程拉取。
	ErrAccountDisabled = errors.New("pullrequests: account disabled")
	// ErrTokenUnavailable 表示未找到可用个人访问令牌或 Vault 密钥不可读。
	ErrTokenUnavailable = errors.New("pullrequests: token unavailable")
	// ErrReasonRequired 表示请求修改操作缺少必填理由。
	ErrReasonRequired = errors.New("pullrequests: review reason required")
	// ErrCommentRequired 表示评论操作缺少必填正文。
	ErrCommentRequired = errors.New("pullrequests: comment body required")
)
