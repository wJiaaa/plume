// Package telemetry 定义 Plume L1 纯内存脱敏遥测事件模型、Observer 观察器契约与零开销短路采集辅助。
// 本包严格保持零 GUI、零 SQLite、零磁盘存储与零 cgo，统一覆盖默认引擎与外置插件执行引擎；
// 无活跃订阅者时所有采集入口均在首行短路返回，避免无效字符串截断、脱敏扫描与堆分配。
package telemetry
