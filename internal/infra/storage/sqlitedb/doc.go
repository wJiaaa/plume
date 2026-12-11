// Package sqlitedb 是 Plume L0 统一 SQLite 持久化引擎底座，基于纯 Go 的 mygo/plugins/sqlite
// 提供零 GUI 依赖的双句柄 WAL 读写分离、声明式 Schema 生命周期管理、升级前热备份、
// WAL 体积自适应截断及强类型行扫描封装。
//
// 并发与锁序不变量：
//   - 生命周期锁 lifeMu 仅由 Close 获取写锁，所有读/写操作仅持有 lifeMu.RLock，互不阻塞；
//   - 写句柄 rw 由 writeMu 严格串行化，保证多步读-改-写与事务提交顺序一致；
//   - 非内存磁盘库额外维护独立只读 WAL 句柄 ro，QueryRO 绝不获取 writeMu，
//     允许任意并发读查询与写事务并行执行；内存库透明回退复用 rw。
//   - 锁序固定为 lifeMu -> writeMu，严禁反向加锁；所有 I/O 方法均尊重 context.Context 取消。
//
// 失败原子性与安全边界：
//   - 磁盘库默认确保父目录 0700、主库文件 0600 私有权限；
//   - 打开高于 CurrentVersion 的未来版本库时在零写前提下直接返回 ErrSchemaTooNew；
//   - 旧版本库升级前先通过 VacuumIntoBackup 生成 0600 热备，失败不留半成品临时文件。
package sqlitedb
