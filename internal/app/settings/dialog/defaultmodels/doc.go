// Package defaultmodels 实现「设置 › 默认模型」独立设置页，
// 集中管理默认对话模型、默认生图模型、自动标题模型、记忆整理模型与侧边聊天默认模型。
//
// 职责边界与不变量：
//   - 统一复用共享 modelpicker 弹层，零 *state.App 与业务壳层耦合；
//   - 所有宿主读源均为响应式单轨函数字段，状态刷新通过 MyGo 1.0 信号驱动。
package defaultmodels
