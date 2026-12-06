// entry.go 定义 transcript/cards 原子业务包的最小 Host 契约。
package cards

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/core/workspace/filechanges"
	"plume/internal/ui/tokens/theme"
)

// Host 定义交付卡片、工具媒体条、协作跳转与待办卡片所需的最小跨大域回调契约。
type Host struct {
	BuildMarkdown         func(c *ui.Context, key, text, docDir string, p theme.Palette)
	CarryOnSession        func(sessionID, prompt string)
	ContinueCurrent       func()
	ContinueSession       func(sessionID string)
	MediaThumbBitmapState func(relPath string, maxSide int) (bmp *ui.Bitmap, loading bool)
	OpenFilePreview       func(c *ui.Context, filePath string)
	OpenReviewPanel       func(c *ui.Context, sessionID, cwd, turnKey, title, singleFile string, sum filechanges.Summary)
	OpenSession           func(sessionID string)
	PlumeEditorTheme      func(p theme.Palette, bg ui.Color) *editor.Theme
	RequestDeliveryUndo   func(sessionID, cwd, turnKey, singlePath string, changeIDs []string)
	RetryTurnFromTodo     func(c *ui.Context)
	StopCurrent           func()
	StopSession           func(sessionID string)
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}
