// Package diagnostics 实现右侧「后台任务（⌘J）」与「调用轨迹（⌘L）」诊断面板及其浮层。
//
// 职责边界与不变量：
//   - 本包位于 internal/app/panel/frame/diagnostics，严格遵循 ADR-0005，零横向依赖 settings/desktop/sidebar/chat；
//   - 界面文案统一来自 internal/infra/locales，支持运行期零重建双语热切换。
package diagnostics
