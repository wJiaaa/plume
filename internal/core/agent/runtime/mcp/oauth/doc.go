// Package oauth 实现远程 MCP 服务的 OAuth 2.0 + PKCE（S256）全流程：
// 元数据自动发现（RFC 9728 / RFC 8414）、可选动态客户端注册（RFC 7591）、
// 恒定时间 state 校验、本机环回临时端口回调、单飞并发自动刷新与经 vault 加密的凭据持久化。
package oauth
