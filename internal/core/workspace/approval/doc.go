// Package approval 实现 Plume 统一权限审批规则引擎：
// 包含三档权限矩阵（ask / auto / bypass）与五层求值、多方言（POSIX + PowerShell）命令拆解与包装器递归展开、
// Bash/PowerShell 双语法高危规则、写目标解析、权威只读命令判定以及按提出方隔离的授权主题计算。
package approval
