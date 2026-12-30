// Package page 提供内置浏览器与交互网页预览共享的纯页面身份、插件租约、五元组绑定、
// 截图并发闸门、会话分区标识、WebView 工厂抽象，以及本地单 .html 与外链协议安全策略。
//
// 本包是 internal/app/desktop/bridge/web 下的零反向依赖叶子包，严禁持有 Service、
// 管理器或任何业务控制器，也严禁反向导入 bridge/web 及其其他子包。
package page
