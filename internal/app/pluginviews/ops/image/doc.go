// Package image 提供内置 AI 生图插件（plume.image）的对话流生图工具卡原生 MyGo 视图实现（BuildCard / V18）。
//
// 本包属于视图叶子包，仅依赖 MyGo UI/style、internal/ui 组件体系、internal/infra/locales 与 pkg/pluginapi 安全引用校验；
// 全部卡片交互统一经窄受控回调 Deps 完成，不依赖私有画廊 RPC，严禁持有宿主状态、直接访问核心领域包或引入互斥锁。
package image
