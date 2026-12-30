// Package overlay 定义跨窗口与多垂直业务域共享的浮层状态模型，包含窗口级二次确认与重命名弹窗
// （ConfirmDialogsUIState）、Cmd+K 快速命令面板（CmdKUIState）以及全屏图片/视频灯箱（LightboxUIState）。
//
// 职责边界与不变量：
//   - 本包隶属 internal/app/state/interaction 共享交互层，零 *App / *WindowScope 依赖，
//     同域仅依赖 internal/app/state/kit 信号原语，零反向依赖 state 根包或业务垂直域。
//   - 所有状态均由主线程独占读写；Reset 原地清空字段并保持底层信号指针稳定，严防切断既有响应式订阅。
package overlay
