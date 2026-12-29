// Package welcome 定义跨引导页、对话输入框、侧栏与主壳共享的首页像素狐狸状态、开场交接信号与全窗口指针广播中枢。
//
// 职责边界与不变量：
//   - 本包隶属 internal/app/state/interaction 共享交互状态子树，同域仅依赖 internal/app/state/kit。
//   - 零 *App/*WindowScope 依赖，零反向依赖 panel/settings/desktop/sidebar/chat。
package welcome
