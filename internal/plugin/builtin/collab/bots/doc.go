// Package bots 实现 plume.bots 拍档纯契约插件：管理拍档记录、每个拍档的独立目录与私聊会话。
// 本包零 plume/internal/ 与零第三方依赖，仅使用 Go 标准库与 github.com/wJiaaa/plume/pkg/{pluginapi,pluginsdk}。
// 记录存插件 KV，指令写入拍档目录的 PLUME.md，权限写入 .plume/config.json；
// 私聊会话经 sessions.subsession launch 创建为无父会话、Owner=plume.bots 的独立会话。
package bots
