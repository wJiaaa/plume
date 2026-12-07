// child_hooks.go 定义子会话窗格（如 subagents）可选的输入框精简模式与消息流自定义槽位钩子。
package pane

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// ChildHooks 允许子会话宿主启用精简插话模式、禁用态输入框、只读模型徽章以及消息流内自定义任务简报/报告尾。
type ChildHooks struct {
	SteerMode          bool
	ComposerDisabled   bool
	ReadOnlyModelBadge bool
	ModelBadgeTip      string
	RenderFirstUserMsg func(c *ui.Context, p theme.Palette, msgText string, msgID int, maxW float32) bool
	RenderTurnFooter   func(c *ui.Context, p theme.Palette, maxW float32)
	FilterReplyText    func(msgID int, isLastReply bool, text string) string
}
