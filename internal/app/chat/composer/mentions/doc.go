// Package mentions 实现聊天输入框 @ 提及补全的原生 + 外部 UISlotMentions 共存聚合器、
// 按目录序分节排序、防抖与世代陈旧丢弃以及跨分区统一键盘导航状态机。
// 仅依赖 state、state/extensions/plugins、state/kit、infra/locales 与 L2 ui 原语，零同域 app/chat 横向导入、零 pkg/pluginapi、零 sync.Mutex。
package mentions
