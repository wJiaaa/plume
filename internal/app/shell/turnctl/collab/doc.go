// Package collab 实现桌面应用 L3 唯一原生协作服务：
// 统一收口子会话原子派生与 LIFO 回滚、启停/插话/等待/汇报、任务账本与对话流投影、
// 父会话排队与截断/删除级联、基于 L1 delivery/rolepolicy 的角色策略、基于 L1 delivery/peer 的同伴互通，
// 以及模块热停用全链路清理（取消活跃子会话、撤下挂起 Offer、收敛任务账本、清理父队列并阻断自动唤醒）。
// 仅允许单向依赖 turnctl/sessionctl/turnhost/state/core/infra，严禁被 turnctl 反向导入，零 sync.Mutex。
package collab
