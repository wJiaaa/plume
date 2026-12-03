// Package commands 实现 Plume 斜杠命令的纯领域逻辑，零 UI 与桌面框架依赖。
//
// 核心职责：
//   - 按四层目录优先级（项目 Plume > 个人 Plume > 项目 Claude > 个人 Claude）扫描磁盘 Markdown 命令；
//   - 解析 frontmatter、生成可读诊断（未闭合、坏名称、重名遮蔽、不可读、无效投递模式）；
//   - 按 shell 风格切分参数并单遍展开 `$ARGUMENTS` / `$@` / `$1` 等占位符；
//   - 解析输入框中的 `/` 与 `$` 调用、提供 5 档相关性排序与唯一末段解析；
//   - 提供命令目录准备、互斥新建与删除前路径白名单核验。
package commands
