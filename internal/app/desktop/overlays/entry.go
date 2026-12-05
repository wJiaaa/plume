// entry.go 定义 overlays 原子业务包的控制器视图壳与对外公开入口。
package overlays

import (
	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

type view struct {
	*state.App
}

// BuildEnvironmentCard 渲染当前会话右上角的环境卡片浮层。
func BuildEnvironmentCard(a *state.App, c *ui.Context, sv *state.SessionView, width float32, p theme.Palette) {
	(&view{App: a}).buildEnvironmentCard(c, sv, width, p)
}

// BuildEnvironmentOverlays 渲染环境卡片关联的确认框与弹出浮层。
func BuildEnvironmentOverlays(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildEnvironmentOverlays(c, p)
}

// BuildEnvironmentToggle 渲染会话顶栏右侧的环境卡片开关按钮。
func BuildEnvironmentToggle(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildEnvironmentToggle(c, p)
}

// BuildEnvironmentToggleFor 为指定分屏会话渲染带窗格键隔离的环境卡片开关按钮。
func BuildEnvironmentToggleFor(a *state.App, c *ui.Context, p theme.Palette, sessionID, keyPrefix string, focused bool) {
	(&view{App: a}).buildEnvironmentToggleFor(c, p, sessionID, keyPrefix, focused)
}

// BuildEnvironmentToggleForPane 为独立会话窗或指定窗格渲染使用独立 EnvCard 状态的环境卡片开关按钮。
func BuildEnvironmentToggleForPane(a *state.App, c *ui.Context, p theme.Palette, cp *state.ChatPane) {
	(&view{App: a}).buildEnvironmentToggleForPane(c, p, cp)
}

func BuildGlobalOverlays(a *state.App, c *ui.Context, p theme.Palette, drawerTop float32) {
	(&view{App: a}).buildGlobalOverlays(c, p, drawerTop)
}

// BuildSessionWindowOverlays 为独立会话弹出窗口挂载归属该窗格的输入弹层、确认框与看图灯箱。
func BuildSessionWindowOverlays(a *state.App, c *ui.Context, p theme.Palette, cp *state.ChatPane) {
	(&view{App: a}).buildSessionWindowOverlays(c, p, cp)
}

func BuildToastViewportAt(a *state.App, c *ui.Context, p theme.Palette, topPad float32) {
	(&view{App: a}).buildToastViewportAt(c, p, topPad)
}

func CmdKEntries(a *state.App, m locales.Messages, query string) []CmdKEntry {
	return (&view{App: a}).cmdKEntries(m, query)
}

func NotificationEntries(a *state.App, m locales.Messages, p theme.Palette) []NotificationEntry {
	return (&view{App: a}).notificationEntries(m, p)
}

func OpenSingleMarkdownImageLightbox(a *state.App, root, path, title string) {
	(&view{App: a}).openSingleMarkdownImageLightbox(root, path, title)
}

// OpenContentImagesLightbox 以灯箱预览消息内容块中的图片集合。
func OpenContentImagesLightbox(a *state.App, c *ui.Context, imgs []llm.Content, index int) {
	(&view{App: a}).openContentImagesLightbox(c, imgs, index)
}

// InlineImageBitmapState 查询或异步解码内联 Base64 图片位图状态。
func InlineImageBitmapState(a *state.App, data string) (*ui.Bitmap, bool) {
	return (&view{App: a}).inlineImageBitmapState(data)
}

func ToggleCmdK(a *state.App, c *ui.Context) {
	(&view{App: a}).toggleCmdK(c)
}

func UnreadNotificationCount(a *state.App) int {
	return (&view{App: a}).unreadNotificationCount()
}
