// Package rules 提供零 GUI、纯计算的插件零 IPC 声明式规则存储与求值引擎，
// 承载工具行摘要规则（ToolLineRule）与助手回复展示副本正则改写规则（ReplyTransformRule）的主线程无锁索引与求值。
// 本包仅依赖 Go 标准库与 github.com/wJiaaa/plume/pkg/uischema，严禁引入任何 GUI、基础设施或业务领域包。
package rules
