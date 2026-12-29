// Package preview 承载 Plume 交互网页沙箱预览的快照持久化存储（PreviewStore）、
// 零互斥锁活跃 WebView 池与五元组 CallerPage 鉴权宿主（PreviewHost）、
// CSP/桥接脚本注入校验以及整页滚屏 PNG 拼接引擎。
//
// 本包仅允许单向依赖同级叶子包 internal/app/desktop/bridge/web/page，严禁反向导入父包
// bridge/web 或直接持有 Service / serviceState / surfaceKey。
package preview
