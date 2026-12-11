// Package symbols 实现 Plume Phase 6（P6-06）多语言正则代码符号索引器、
// `.gitignore` 分层扫描、10 分钟工作区内存缓存、UI 试搜（≥ 2 字符）与 `symbol` 工具查询引擎。
//
// 规格要点：
//   - 内置 19 种语言正则规则（Go、TypeScript/TSX、JavaScript/JSX、Python、Rust、Java、Kotlin、
//     C、C++、C#、Swift、Ruby、PHP、Scala、Dart、Lua、Shell/Bash、SQL、Vue/Svelte）；
//   - 遵守 `.gitignore` 与默认忽略目录，跳过 > 800KB 文件与二进制文件，总符号硬上限 ≤ 40000；
//   - 按工作区路径缓存 10 分钟（可注入 Clock 确定性测试），支持手动强制重建与完整统计信息；
//   - 纯 Go 标准库实现：零 GUI 依赖、零 cgo、零第三方依赖。
package symbols
