// Package scratch 管理每个会话隔离的磁盘临时工作区（<dataDir>/scratch/<sessionID>/），
// 涵盖 spill 溢出产物缓存、tool-output 原始日志、plans 计划文档、mcp-images 图像缓存，
// 以及基于存活会话无向连通分量的同脉谱系（lineage）与启动期孤儿目录回收。
package scratch

import "errors"

const (
	// SubdirSpill 存放超长工具输出溢出产物（<id>.txt 与 <id>.json）。
	SubdirSpill = "spill"
	// SubdirToolOutput 存放流式/长耗时工具执行原始日志（<uuid>.log）。
	SubdirToolOutput = "tool-output"
	// SubdirPlans 存放会话生成的计划文档（plan-YYYYMMDD-HHMMSS.md）。
	SubdirPlans = "plans"
	// SubdirMCPImages 存放 MCP 工具返回的图片二进制缓存（<sha1>.<ext>）。
	SubdirMCPImages = "mcp-images"

	// MaxArtifacts 为单个会话 spill/ 下保留的最大产物数量，超出按 .txt mtime 淘汰最旧条目。
	MaxArtifacts = 30
)

var (
	// ErrInvalidSessionID 表示会话 ID 为空、包含路径分隔符或非法控制字符。
	ErrInvalidSessionID = errors.New("scratch: invalid session id")
	// ErrInvalidPath 表示相对路径为空、越界或子目录名称不在白名单内。
	ErrInvalidPath = errors.New("scratch: invalid path")
	// ErrPathEscape 表示目标路径（含符号链接与悬空软链）逃逸出当前会话临时目录边界。
	ErrPathEscape = errors.New("scratch: path escapes session scratch boundary")
	// ErrInvalidArtifactID 表示溢出产物 ID 不符合 ^a[0-9a-f]{12}$ 规范。
	ErrInvalidArtifactID = errors.New("scratch: invalid artifact id")
	// ErrArtifactNotFound 表示指定会话下不存在该溢出产物。
	ErrArtifactNotFound = errors.New("scratch: artifact not found")
)
