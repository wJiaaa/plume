// Package subagentcards 实现对话流内原生子智能体任务卡（task / subagent / Agent）
// 与后台回报交付行（V13b）视图组件，直接消费 collabdata 单一真源并匿名嵌入 stateplugins.ToolCardReq 与 DeliveryRowReq。
// 仅依赖 state/extensions/{collabdata,plugins}、infra/locales 与 L2 ui 原语，零 pkg/pluginapi、零同域 app/chat 横向导入、零锁。
package subagentcards
