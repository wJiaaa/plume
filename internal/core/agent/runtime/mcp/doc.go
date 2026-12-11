// Package mcp 实现 Plume 的 MCP（Model Context Protocol）全栈连接器运行时：
//  1. 双传输协议（stdio + Streamable HTTP / SSE）、指数退避重连（0.5s→30s 最多 8 次、30s 稳定清零、15s 保留工具清单）、
//     5min 无动静超时与每会话独立进程（per-session）；
//  2. 确定性哈希工具命名、>3000 token 自动切换按需代理（mcp_search + mcp_call，常驻服务直曝）与审批元信息；
//  3. resources.Handler 兼容的 mcp:// 资源路由与 /mcp:<srv>:<prompt> 命令解析；
//  4. Elicitation 三出口契约（accept/decline/cancel）及多会话共享归属不明自动拒答；
//  5. 多模态图片分级（200KiB 内联 / 5MB 落盘 mcp-images）、超长结果落盘 spill 与嵌入文档（≤16 份/≤64MiB、禁外链）及 DocumentPreviewOpener；
//  6. 远程 OAuth 2.0 + PKCE（S256）、恒定时间 state 校验、单飞刷新与 vault 加密持久化；
//  7. 用户/项目配置无损持久化（预留 plugins 段）与 Magpie 资源库连接器接管接口。
package mcp
