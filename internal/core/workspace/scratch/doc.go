// Package scratch 管理每个会话隔离的磁盘临时工作区（<dataDir>/scratch/<sessionID>/），
// 涵盖 spill 溢出产物缓存、tool-output 原始日志、plans 计划文档、mcp-images 图像缓存，
// 以及基于存活会话无向连通分量的同脉谱系（lineage）与启动期孤儿目录回收。
package scratch
