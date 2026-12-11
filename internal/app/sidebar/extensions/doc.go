// Package extensions 实现活动栏多页面导航项、「扩展 / 插件市场」中心页
// （技能、连接器、v2 插件与全套弹窗）以及对话区 4 个扩展原生交互组件
// （MCP Elicitation 三出口表单卡、待审核项目钩子横幅与审查弹窗、500 条钩子运行记录弹窗、
// 上下文记忆文件只读预览弹窗）。
//
// 职责边界与不变量：
//   - 全包通过独立 Host 结构体解耦 *state.App，严禁跨 L3 垂直域互引；
//   - 全部界面文案统一来自 internal/infra/locales，支持运行期零重建双语热切换。
package extensions
