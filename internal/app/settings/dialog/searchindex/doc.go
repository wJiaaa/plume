// Package searchindex 实现「设置 › 网页搜索」与「设置 › 语言服务（LSP）」设置页。
//
// 职责边界与不变量：
//   - 本包位于 internal/app/settings/dialog/searchindex，严格遵守 ADR-0005，零横向依赖 panel/desktop/sidebar/chat；
//   - 界面文案与搜索源元数据统一来自 internal/infra/locales，支持运行期零重建双语热切换。
package searchindex
