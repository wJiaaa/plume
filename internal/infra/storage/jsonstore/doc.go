// Package jsonstore 提供基于 atomicfile 的 L0 泛型同步原子 JSON 存储原语，
// 统一承担配置文件与本地状态文件的加载、归一化、损坏留证隔离与同步原子落盘。
//
// 权限与原子性不变量：
//   - 保存前自动确保父目录具备 0700 私有权限，落盘统一经 atomicfile.WritePrivate 保证 0600、
//     文件 Sync 与跨平台 Windows 退避重命名替换，绝不直接调用 os.WriteFile 或 os.Rename；
//   - 遇到损坏 JSON 且开启 BackupCorrupt 时，经 atomicfile.RenameWithRetry 将损坏文件隔离为
//     <path>.corrupt-<unixms>.bak 并返回归一化默认值与包装的 ErrCorruptData。
package jsonstore
