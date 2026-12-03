// Package providers 管理 Plume 模型供应商的加密持久化、托管源合并/写回、
// ChatGPT 订阅 OAuth 通道（plume.chatgpt）以及旧版 Electron (~/.plume) 只读单向重加密导入。
//
// 本包属于纯领域层（零 UI 依赖），由 internal/app 经依赖白名单装配。
package providers

import "errors"

const (
	// ChatGPTPluginID 是内置 ChatGPT 订阅通道在 Vault 插件密钥命名空间中的标识。
	ChatGPTPluginID = "plume.chatgpt"
	// ChatGPTProviderID 是 ChatGPT 订阅通道对外暴露的供应商 ID。
	ChatGPTProviderID = "chatgpt"
	// ChatGPTBaseURL 是 chatgpt-plan 通道唯一允许的上游 Responses 端点，防止 OAuth 令牌泄漏。
	ChatGPTBaseURL = "https://api.openai.com/v1"
	// ChatGPTUsageURL 是 ChatGPT 订阅用量查看外链。
	ChatGPTUsageURL = "https://chatgpt.com/settings/usage"

	// MagpieSourceID / MagpieProviderID 是本地 Magpie 网关托管源与供应商标识。
	MagpieSourceID   = "magpie"
	MagpieProviderID = "magpie"
)

var (
	// ErrSourceNotFound 表示请求的托管源未注册。
	ErrSourceNotFound = errors.New("provider source not found")
	// ErrReadOnlyConnection 表示试图修改只读连接通道（如 chatgpt-plan）的 URL、API 或路由字段。
	ErrReadOnlyConnection = errors.New("provider connection settings are read-only")
	// ErrInvalidChatGPTPlan 表示托管源声明 chatgpt-plan 但违反端点、协议或暂停回调安全约束。
	ErrInvalidChatGPTPlan = errors.New("invalid chatgpt-plan provider configuration")
	// ErrOAuthStateMismatch 表示 OAuth 回调中的 state 与发起时不一致。
	ErrOAuthStateMismatch = errors.New("oauth state mismatch")
	// ErrOAuthInvalidToken 表示 OAuth 令牌响应或 id_token 校验失败。
	ErrOAuthInvalidToken = errors.New("invalid oauth token or id_token")
	// ErrLegacyHomeNotFound 表示指定的旧版 Electron 数据目录（~/.plume）不存在。
	ErrLegacyHomeNotFound = errors.New("legacy plume home directory not found")
)
