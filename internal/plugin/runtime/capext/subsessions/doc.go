// Package subsessions 实现协作子会话统一策略、原子派生事务（LIFO 回滚）、任务账本动作、
// 工具读写过滤以及派生会话汇报与 Offer 审批编排；本包仅依赖公共契约、核心领域层与 capimpl，不反向依赖 capext。
package subsessions
