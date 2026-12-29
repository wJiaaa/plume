// Package subagents 实现原生子智能体（plume.subagents）角色配置设置页：
// 覆盖用户/内置/工作区三类作用域筛选与实时搜索、角色新建/编辑/复制/恢复/删除模态表单、
// 基于 L1 delivery/rolepolicy 的只读工具安全锁定、Mascot 形象选择及复用 kit/modelpicker 的模型与思考深度配置。
//
// 职责边界与不变量：
//   - 直接复用 L1 delivery/subagent.RoleSpec / RoleDraft / RoleChoice 与 state/kit/modelpicker，零镜像 DTO、零私有 RPC；
//   - 所有持久化经窄 Host 回调委托给原子存储，主线程独占、零 sync.Mutex，全部固定文案走 internal/infra/locales。
package subagents
