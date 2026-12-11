// Package extensions 定义活动栏多页面导航、「扩展 / 插件市场」中心页、
// MCP Elicitation 三出口表单卡、待审核项目钩子横幅与审查弹窗、500 条钩子运行记录弹窗
// 以及上下文记忆文件只读预览弹窗的共享 UI 状态机。
//
// 职责边界与不变量：
//   - 本包隶属 internal/app/state 共享内核，零反向依赖 panel/settings/desktop/sidebar/chat/shell。
package extensions
