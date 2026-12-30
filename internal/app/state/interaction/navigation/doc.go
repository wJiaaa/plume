// Package navigation 定义跨业务域共享的舞台导航纯标量快照、窗口布局信号、侧栏响应式信号、
// 侧栏菜单/弹窗/分组/拖拽/悬停/快捷导航状态以及设置导航分组元数据。
//
// 职责边界与不变量：
//   - 本包隶属 internal/app/state/interaction 共享交互层，同域仅依赖 internal/app/state/kit；
//   - 零 *state.App / *state.WindowScope 依赖，零反向依赖 state 根包或任何业务域包；
//   - 全部响应式信号归主线程独占读写，禁止在后台 goroutine 直接读写信号。
package navigation
