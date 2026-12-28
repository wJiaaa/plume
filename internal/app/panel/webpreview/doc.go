// Package webpreview 实现 Plume 右侧原生交互网页预览叶子面板（workflow.LeafPanel），
// 严格区分于内置文件预览面板 panel/preview。本包通过窄 Host 回调直连宿主 PreviewHost 状态与
// 受控视口，采用单一 Tweak 事实源并在失败时显式回滚与提示，零插件 RPC 与跨域依赖。
package webpreview
