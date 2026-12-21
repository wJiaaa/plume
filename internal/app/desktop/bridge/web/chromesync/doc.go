// Package chromesync 提供 macOS Chrome 登录态 Cookie 的零互斥锁单向差量同步引擎、
// 本地配置文件（Local State / Cookies）发现与脱敏工具，以及跨平台读取器抽象。
//
// 本包是 internal/app/desktop/bridge/web 下的零反向依赖叶子包，严禁反向导入父包 bridge/web，
// 也不直接依赖 mygo GUI；所有清理索引经 internal/infra/storage/jsonstore 持久化，
// 只读 SQLite 临时副本经 internal/infra/storage/sqlitedb 访问。
package chromesync
