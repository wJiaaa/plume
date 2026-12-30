// Package diagnostics 定义跨业务域共享的后台任务面板、工作树初始化等待条与上下文清单诊断投影状态。
//
// 职责边界与不变量：
//   - 本包隶属 internal/app/state/interaction 共享交互状态子树，无任何 internal/app/state 同域依赖。
//   - 零 *App/*WindowScope 依赖，零反向依赖 panel/settings/desktop/sidebar/chat。
package diagnostics
