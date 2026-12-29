// Package subagents 实现原生子智能体右侧叶子面板（plume.subagents）：
// 完整实现 state/workflow.LeafPanel 生命周期（Restore/Snapshot/SetVisible/Dispose）、
// 单智能体 AI Mascot 详情头、嵌入式本地子会话 6 钩子、外部引擎只读活动流卡片、
// 结构化 yield 回报渲染及 WayBack 续跑/重派入口。
//
// 职责边界与不变量：
//   - 全部消费 collabdata 单一真源（SubagentPanelSnapshot / TaskSnapshot / ParseStructuredReport / AutoOpenTracker），
//     零 pkg/pluginapi 依赖、零 17 个私有插件 UI RPC、零重复报告解析器；
//   - 主线程独占、零 sync.Mutex，TabState 严禁持有 ui.Memo，全部固定文案走 internal/infra/locales。
package subagents
