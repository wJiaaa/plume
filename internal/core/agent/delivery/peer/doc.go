// Package peer 提供 L1 同伴会话互通的纯内存领域规则，不依赖 session.Store 或 pkg/pluginapi。
// 覆盖会话属性驱动发现、顶层谱系双向 BFS、单跳 PeerGrants 可见性与治理隔离、目标解析、
// ReportBack 防双份循环判定、分页只读消息格式化以及跨工作区脱敏辅助。
package peer
