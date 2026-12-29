// Package viewport 承载对话流（transcript）纯视口滚动控制、跟底释高、活跃回合推顶锚定、
// 会话内查找浮条、右侧停靠栏单调交接、跨会话入场显影、历史提问导航与回底浮钮等几何状态机。
//
// 本包仅依赖 L0/L1/L2 与 internal/app/state/** 共享底座，严禁反向导入 internal/app/chat/transcript
// 或横向导入 app/chat 下其他兄弟业务包。
package viewport
