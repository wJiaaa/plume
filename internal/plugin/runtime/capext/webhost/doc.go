// Package webhost 提供 web.preview（CapWebPreview）与 web.browser（CapBrowser）受控能力网关、
// 租约准入/清理回滚与哨兵错误码脱敏映射；本包仅依赖 capimpl、plugin/host/capgate 与公共契约，严禁反向依赖 capext 或 GUI 层。
package webhost
