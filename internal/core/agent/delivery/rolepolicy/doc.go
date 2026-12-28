// Package rolepolicy 提供 L1 协作角色策略的纯领域规则、全仓唯一工具安全分类表与原子落盘存储，
// 不依赖 session.Store 或 pkg/pluginapi。
// 拆分为两层职责：纯策略计算（工具安全分类、三态允许名单交集、拒绝名单并集、只读单向收紧、
// 工具归属隔离与 RoleBinding 投影）与经 atomicfile.WritePrivate 落盘且对损坏文件 fail-closed 的 Store。
package rolepolicy
