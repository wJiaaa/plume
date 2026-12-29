// Package update 定义桌面自动更新器与设置关于页共享的 OTA 更新状态模型、适配器接口与字节格式化函数。
//
// 职责边界与不变量：
//   - 本包隶属 internal/app/state/interaction 共享交互状态子树，无任何 internal/app/state 同域依赖。
//   - 零 *App/*WindowScope 依赖，零反向依赖 panel/settings/desktop/sidebar/chat。
package update
