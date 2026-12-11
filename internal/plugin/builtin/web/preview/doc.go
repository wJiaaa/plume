// Package preview 实现 Plume 回复内交互网页（plume.preview）的纯领域核心：
// 快照存储（html/files/本地单 .html）、plume.state（≤16KB JSON）持久化与删会话级联清理、
// plume.tweak（12×12×12）与 plume.send（≤2000字+真交互+只读禁发）校验、
// preview 工具（check:true 离屏预检门禁 + 发布）、下轮人发消息自动注入状态变更钩子与整页 PNG 拼接引擎。
// 本包零 GUI 依赖，隶属 DOMAIN_OR_BASE。
package preview
