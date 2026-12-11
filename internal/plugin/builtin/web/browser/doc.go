// Package browser 实现 Plume 内置浏览器（plume.browser）的纯领域核心：配置存储、URL 与本地 HTML 安全策略、
// 每会话 20 页与 3 会话 LRU 保活驱动管理、登录/验证墙检测、5 个 browser_* 原生工具以及 macOS Chrome Cookie 单向同步。
// 本包零 GUI 依赖，隶属 DOMAIN_OR_BASE。
package browser
