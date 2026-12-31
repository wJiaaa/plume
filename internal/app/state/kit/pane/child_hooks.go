// child_hooks.go 定义子会话窗格（如 subagents）可选的输入框精简模式与消息流自定义槽位钩子。
package pane

// ChildHooks 允许子会话宿主启用精简插话模式、禁用态输入框、只读模型徽章、隐藏权限切换以及消息流内自定义任务简报/报告尾。
type ChildHooks struct {
	// ReadOnly 为真时窗格只供查看：回复下面只留复制，出错或停下时也不放继续、重试，要接着干回宿主自己的界面里说。
	ReadOnly           bool
	SteerMode          bool
	ComposerDisabled   bool
	ReadOnlyModelBadge bool
	ModelBadgeTip      string
	// HidePermission 为真时输入框不显示权限切换，会话权限由宿主自己管理。
	HidePermission     bool
	RenderFirstUserMsg func(msgText string, msgID int, maxW float32) bool
	RenderTurnFooter   func(maxW float32)
	FilterReplyText    func(msgID int, isLastReply bool, text string) string
	// UserText 非 nil 时改写用户消息显示的正文，返回空串时照原文；插件代用户转述时用它只留用户原话。
	UserText func(text string) string
	// WaitingText 非 nil 时，等用户批准、回答或确认计划期间运行行显示它给的话（请求放在别处处理时说清去哪里处理）；跟着界面语言现取。
	WaitingText func() string
}

// CanStartOwnTurn 报告该窗格是否允许经通用「继续 / 重新生成 / 编辑重发」入口以 CauseHuman 自行发起新一轮对话。
// ReadOnly 与 SteerMode（如 subagents 托管子窗格）返回 false，须通过宿主专属受控通道续跑。
func (h ChildHooks) CanStartOwnTurn() bool {
	return !h.ReadOnly && !h.SteerMode
}
