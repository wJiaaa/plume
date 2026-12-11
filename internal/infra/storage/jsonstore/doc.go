// Package jsonstore 提供基于 atomicfile 与 actor.SerialQueue 的 L0 泛型原子 JSON 存储原语，
// 统一承担配置文件与本地状态文件的加载、边界单次升级、归一化、损坏留证隔离与保序异步落盘。
//
// 权限与原子性不变量：
//   - 保存前自动确保父目录具备 0700 私有权限，落盘统一经 atomicfile.WritePrivate 保证 0600、
//     文件 Sync 与跨平台 Windows 退避重命名替换，绝不直接调用 os.WriteFile 或 os.Rename；
//   - 遇到损坏 JSON 且开启 BackupCorrupt 时，经 atomicfile.RenameWithRetry 将损坏文件隔离为
//     <path>.corrupt-<unixms>.bak 并返回归一化默认值与包装的 ErrCorruptData。
//
// 并发与资源生命周期不变量：
//   - 后台 actor.SerialQueue 仅在首次显式调用 SubmitSave 时按需懒启动；纯同步 Load/Save（含触发 UpgradeRaw
//     边界升级回写但尚未启动异步队列的临时 Store）保持零后台协程开销，避免未调用 Close 导致协程驻留；
//   - SubmitSave 在调用线程完成归一化与 JSON 编码快照后再入队，消除外层切片/映射并发修改竞态；
//   - Flush 与 Close 均尊重 context.Context 取消，Close 排空在途快照后安全退出且可重复调用。
package jsonstore
