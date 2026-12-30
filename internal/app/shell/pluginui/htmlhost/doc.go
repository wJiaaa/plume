// Package htmlhost 管理外部插件隔离 HTML WebView（plume-plugin-ui://）的生命周期、双向页面鉴权、
// 桥接协议、一次性手势登记表、动态槽位元数据、原生轻槽位挂载退避、子弹层/模态守卫与 PTY 终端读泵复用。
// 本包严禁反向导入 pluginui、tsxhost 或 nativeslots，与 tsxhost、nativeslots 形成严格对称的三子包布局。
package htmlhost
