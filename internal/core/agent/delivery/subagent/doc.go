// Package subagent 提供原生子智能体（plume.subagents）的 L1 纯领域原语：
// 8 类内置角色预设与多语展示辅助、单向收紧合并算法、原子落盘角色存储（subagent-roles.json）
// 与工作区 .plume/agents/*.md 安全读写、yield JSON Schema 3 次重试裁决及无锁分段检查点状态机。
//
// 职责边界与不变量：
//   - 零 GUI、零 pkg/pluginapi 与零应用壳层依赖，供 L3 编排层与各 UI 包共享单一类型真源；
//   - 所有只读角色与工作区覆写严格遵循 L1 delivery/rolepolicy 的单向收紧不变量；
//   - 用户级配置原子写盘统一走 atomicfile.WritePrivate，工作区文件读写经 os.OpenRoot 防逃逸。
package subagent
