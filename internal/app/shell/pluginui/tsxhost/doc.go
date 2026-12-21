// Package tsxhost 在主 UI 线程零锁编排外部插件的 presentation="tsx" 原生视图生命周期，
// 基于受控 staging 只读资产快照运行 mygo-tsx，并将 Plume 公共 internal/ui 组件与 ui.rpc 能力桥接给插件前端。
package tsxhost
