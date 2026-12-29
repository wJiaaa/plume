// Package collab 是面向外部插件的协作极薄协议门面：
// 所有协作核心状态机、角色策略、原子子会话、任务账本、同伴互通与热停用清理
// 均单一收敛于 internal/app/shell/turnctl/collab.Service，本包通过匿名内嵌直接复用并仅承载 capext 协议转换与原生协作面板调度。
package collab
