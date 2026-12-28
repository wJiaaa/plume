// Package worktree 实现「设置 › 工作树」与「设置 › 插件 › 内置 › Worktree」共享的本体原生管理页。
// 直接消费 L1 internal/core/workspace/gitutil/worktree 协调器，零插件协议与跨进程 RPC 胶水。
package worktree
