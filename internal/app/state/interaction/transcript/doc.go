// Package transcript 定义跨业务域共享的对话流消息模型、工具调用流式解析条目、
// 流式缓冲与播尾交接门控、虚拟列表渲染项、单视口滚动锚定及划词引用状态。
//
// 职责边界与不变量：
//   - 本包隶属 internal/app/state/interaction 共享交互层，同域仅允许依赖 anim、kit 与 workflow；
//   - 严禁依赖 kit/pane、extensions 或反向依赖 state 根包，零 *App / *WindowScope / *SessionView 依赖；
//   - 全部状态字段与响应式信号均由 UI 主线程独占读写，禁止在后台 goroutine 直接读写。
package transcript
