// Package prefs 提供 L0 层偏好配置文件（preferences.json）的原子落盘与顺序持久化队列。
//
// 职责边界与不变量：
//   - 仅负责数据目录内 preferences.json 的路径拼接、0700 目录保障、0600 私有原子写盘
//     （经 atomicfile.WritePrivate 落盘，失败时保持原有目标文件不被破坏且不留临时文件）
//     以及经 actor.SerialQueue 串行化的 FIFO 后台落盘队列；
//   - 不持有具体 Preferences 结构定义、字段归一化或旧版本迁移逻辑（由上层应用状态域负责），
//     保持零 GUI 依赖与纯 Go 实现。
package prefs
