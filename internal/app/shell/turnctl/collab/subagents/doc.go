// Package subagents 实现原生子智能体协作模块（plume.subagents）的 L3 编排层：
// 直调 *collab.Service 的 task / stop_subagent / yield 三个原生 agent.Tool、
// model.context / tool.execute / 分段步数钩子、单父 4 并发 FIFO 队列、
// 四态续跑、检查点与 Salvage 回合收尾及 agent:// 只读资源处理器。
//
// 职责边界与不变量：
//   - 角色预设、单向收紧合并、原子落盘存储与 JSON Schema 校验完全复用 L1 delivery/subagent；
//   - 声明式角色经 svc.RolePolicies().SetNativeDeclaredRoles 注册，与外部插件目录物理隔离；
//   - 所有并发状态经 actor.SerialQueue 串行化，零 sync.Mutex / sync.RWMutex / sync.Cond。
package subagents
