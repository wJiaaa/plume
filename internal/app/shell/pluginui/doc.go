// Package pluginui 编排外部插件的双层 UI 槽位适配器（ExternalUIAdapter）与预编译无锁目录快照，
// 单向组合 htmlhost（隔离 HTML WebView）、tsxhost（受控原生 TSX 视图）与 nativeslots（声明式轻槽位），
// 通过窄 Host 契约向五大业务域与桌面主壳提供零反向依赖的槽位查询、挂载、关闭守卫与模态协同。
package pluginui
