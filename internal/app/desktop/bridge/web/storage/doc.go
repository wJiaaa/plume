// Package storage 提供内置浏览器的零互斥锁原子持久化存储：
// 包含 browser.json 配置与起始页孤儿资产清理（BrowserSettingsStore），
// 以及 tabs.json 多会话休眠标签快照写盘、关停冻结排空与重启安全复核（BrowserTabsStore）。
package storage
