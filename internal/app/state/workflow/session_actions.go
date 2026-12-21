// session_actions.go 定义五大垂直业务域共享的主线程会话动作契约，核心入口为 SessionActions。
package workflow

// SessionActions 封装跨垂直业务域高频复用的主线程会话导航、标题查询、列表刷新与草稿丢弃动作。
// 生产环境由 internal/app/shell/sessionctl.Controller 原生实现，严禁在后台协程调用。
// 仅同时消费 >= 2 项会话动作的 Host 持有本接口，单动作消费者继续保留最小显式回调。
type SessionActions interface {
	OpenSession(sessionID string)
	ShowSession(sessionID string)
	SessionTitleByID(id string) string
	ReloadSessions()
	DiscardDraft() bool
}
