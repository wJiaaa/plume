// types.go 定义 plume.pull-requests 内置插件的保留标识、工具名、Vault 键前缀与业务哨兵错误。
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
