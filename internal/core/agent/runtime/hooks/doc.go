// Package hooks 实现 Plume L1 Claude 兼容钩子引擎（零 GUI 依赖、纯 Go 无 cgo）。
// 完整覆盖 9 大生命周期事件、双命名（camelCase + snake_case）JSON 协议、退出码 0/2/非零语义、
// 提权与写 <dataDir> 不可被 hook allow 绕过的绝对安全闸门、项目钩子 SHA-256 内容指纹按工作树独立信任、
// 进程/Shell 双模式与后台异步执行、500 条内存环形记录以及 diagnostics.HookTraceEntry 诊断轨迹上报。
package hooks
