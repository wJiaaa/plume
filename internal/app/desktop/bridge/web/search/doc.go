// Package search 提供内置浏览器的后台隐藏 WebView 执行器 Runner（零互斥锁，同时最多 2 个页面）：
// 搜索复用共用会话的槽位，网页抓取用一次性的临时会话，
// 实现 websearch.BrowserSearchBackend 与 websearch.BrowserPageRenderer 契约。
package search
