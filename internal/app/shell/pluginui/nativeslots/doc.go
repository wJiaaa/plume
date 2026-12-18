// Package nativeslots 在主 UI 线程零锁编排 v2.5 声明式原生轻槽位（sidebar_footer_item 悬停浮层与 modal 两层原生模态窗），
// 并承载插件网页经 window.plume 请求的原生弹窗（WebPopups；桥接协程与 UI 线程两侧共享，用原子快照无锁协调），
// 以及独立页底部的基座共用输入框（page_composer，BuildPageComposer）。
// 本包绝不导入 pluginui 或 *state.App，仅通过窄回调契约 Host 接收静态清单目录快照并触发按需挂载/卸载与宿主模态协同。
package nativeslots
