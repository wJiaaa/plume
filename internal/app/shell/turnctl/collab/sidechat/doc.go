// Package sidechat 实现桌面壳原生侧边聊天协作模块（plume.side-chat）：
// 直调 L3 唯一协作服务 *collab.Service 与 *turnctl.Controller，提供 4 个仅侧聊子会话可见的
// 原生 agent.Tool、model.context/tool.execute/step.end 三阶段钩子、无 KV 会话生命周期管理与
// A003 两阶段父队列转交能力（零 pluginapi、零私有 UI RPC、零 sync.Mutex）。
package sidechat
