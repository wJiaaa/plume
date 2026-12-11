// Package diagnostics 定义运行诊断（后台任务/调用轨迹）、项目脚本设置与工作树初始化等待条的共享状态与布局常量。
//
// 职责边界与不变量：
//   - 本包隶属 internal/app/state 共享状态内核，零反向依赖 panel/settings/desktop/sidebar/chat。
package diagnostics
