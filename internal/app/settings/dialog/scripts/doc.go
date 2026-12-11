// Package scripts 实现「设置 › 代码与版本控制 › 项目脚本」管理页、480px 新建/编辑弹窗与工作树初始化等待条。
//
// 职责边界与不变量：
//   - 本包位于 internal/app/settings/dialog/scripts，严格遵守 ADR-0005，零横向依赖 panel/desktop/sidebar/chat；
//   - 界面文案统一来自 internal/infra/locales，支持运行期零重建双语热切换。
package scripts
