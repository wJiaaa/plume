// workspace_actions.go 定义五大垂直业务域高频复用的工作区导航与浮层遮罩状态查询契约，核心入口为 WorkspaceNavigator 与 OverlayStateReader。
package workflow

// WorkspaceNavigator 封装跨垂直业务域高频复用的主线程工作区导航动作（文件预览、计划面板与受控外链打开）。
// 生产环境由 internal/app/shell 组合根统一实现，严禁在后台协程调用。
// 仅同时消费 >= 2 项导航动作的 Host 持有本接口，单动作消费者与存在语义分叉的 OpenFilePreviewAtLine 继续保留最小显式回调。
type WorkspaceNavigator interface {
	OpenFilePreview(filePath string)
	OpenPlanPanel(sessionID, reqID, title, filePath, md string)
	OpenURL(rawURL, sessionID string, forceExternal bool) error
}

// OverlayStateReader 封装跨垂直业务域高频复用的主窗口浮层与模态暗幕状态查询契约。
// 生产环境由 internal/app/shell 组合根统一实现，严禁在后台协程调用。
// 仅同时消费 >= 2 项查询的 Host 持有本接口；方法前缀严格区分响应性：
// Has* 为非追踪瞬时读（零信号订阅），Watch* 为响应式订阅读，严禁混用。
type OverlayStateReader interface {
	HasModalBackdropOpen() bool
	WatchModalBackdropOpen() bool
	WatchAnyOverlayOpen() bool
}
