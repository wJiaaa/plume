// Package collabdata 提供协作域（派生会话、侧边聊天、子智能体）共用的纯值视图数据快照、
// 流式 JSON 增量预览提取、结构化 Yield 报告解析与复制文本生成、以及衔接 delivery.GroupTasksByRound 的回合分组投影。
// 本包零 GUI、零 pkg/pluginapi、零互斥锁，供各垂直业务域与状态层直接复用。
package collabdata
