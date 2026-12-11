// Package transport 实现 MCP（Model Context Protocol）纯 Go 双向 JSON-RPC 2.0 引擎与三大传输协议：
// stdio（登录 shell 环境、stderr 实时脱敏、跨平台进程树回收）、Streamable HTTP（兼容 2025-03-26/2025-06-18
// Mcp-Session-Id 与 JSON/SSE 双响应）以及 Legacy SSE（兼容 2024-11-05 endpoint 事件流）。
package transport
