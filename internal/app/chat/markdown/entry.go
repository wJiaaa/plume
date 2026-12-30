// entry.go 定义 markdown 原子业务包的控制器视图壳、最小 Host 契约与对外公开入口。
package markdown

import (
	"encoding/json"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/app/chat/filelink"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent/workflow"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/theme"
)

// Host 定义 Markdown 渲染、选择卡、灯箱与命令执行所需的最小跨大域回调契约。
type Host struct {
	FileLink *filelink.Host

	DismissChoiceCard                 func(sessionID, cardKey string)
	HandlesOwnedSessionLinks          func(ownerPluginID string) bool
	IsPluginEnabled                   func(pluginID string) bool
	MatchCodeBlock                    func(stateplugins.CodeBlockReq) bool
	BuildCodeBlock                    func(stateplugins.CodeBlockReq) bool
	OpenFilePreviewAtLine             func(filePath string, line int)
	OpenFilePreviewAtTime             func(filePath string, startPos time.Duration, autoplay bool)
	VideoThumbState                   func(absPath string, maxSide int) (pane.VideoThumbMeta, bool)
	OnPluginCodeBlockRendered         func(paneID, blockID string)
	OpenMarkdownImageLightbox         func(sessionID, paneID, cwd string, msgID int, clickedDest, clickedAlt string)
	OpenDocumentMarkdownImageLightbox func(root, docText, clickedDest, clickedAlt string)
	OpenSingleMarkdownImageLightbox   func(root, path, title string)
	OpenMediaRef                      func(sessionID, paneID, mediaRef string) bool
	OpenSession                       func(sessionID string)
	OpenSplitSession                  func(sessionID string) bool
	OpenBlockInPanel                  func(sessionID, blockID, title string, build func())
	OpenURL                           func(rawURL, sessionID string, forceExternal bool) error
	RecordNativeUIDiagnostic          func(sessionID, blockKey, message string)
	RunCommandInTerminal              func(raw string)
	SaveNativeUIState                 func(sessionID, blockKey string, stateJSON json.RawMessage)
	SendChoiceCardMessage             func(sessionID, cardKey, text string, reply workflow.OutcomeReply)
	SendNativeUIMessage               func(sessionID, blockKey, displayText, modelText string, proposalEpoch uint64) bool

	inlineVideos *InlineVideoManager
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

type view struct {
	app  *state.App
	host *Host
}

func newView(a *state.App, h *Host) *view {
	return &view{app: a, host: h.orEmpty()}
}

func BubbleMarkdownTheme(a *state.App, p theme.Palette) *markdown.Theme {
	return newView(a, nil).bubbleMarkdownTheme(p)
}

func BuildDocumentMarkdown(a *state.App, h *Host, key, text, docDir string) {
	newView(a, h).buildDocumentMarkdown(key, text, docDir)
}

func ConfigureDocumentMarkdownOptions(a *state.App, h *Host, opts *markdown.Options, p theme.Palette, docDir, docText string) {
	newView(a, h).configureDocumentMarkdownOptions(opts, p, docDir, docText)
}

// OptionsForPane 返回绑定到目标 ChatPane 独占槽位的 *markdown.Options，双分屏同帧互不串位。
func OptionsForPane(a *state.App, h *Host, target *pane.ChatPane, p theme.Palette, cwd string, msgID int, kind OptionKind) *markdown.Options {
	return newView(a, h).optionsForPane(target, p, cwd, msgID, kind)
}

// OptionsForSession 按显式 (cwd, sessionID, msgID, kind) 返回完全隔离的 *markdown.Options。
func OptionsForSession(a *state.App, h *Host, p theme.Palette, cwd, sessionID string, msgID int, kind OptionKind) *markdown.Options {
	return newView(a, h).optionsForSession(p, cwd, sessionID, msgID, kind)
}

// MeasureMarkdownTable 测量指定 Markdown 表格各列自然宽度并按多维版本键复用缓存（cache 为 nil 时返回新缓存）。
func MeasureMarkdownTable(
	a *state.App,
	h *Host,
	cache *TableMeasureCache,
	d *parser.Document,
	tableIdx int,
	th *markdown.Theme,
	padX, minCellW float32,
	cwd string,
	imageRev uint64,
) *TableMeasureCache {
	return newView(a, h).measureMarkdownTable(cache, d, tableIdx, th, padX, minCellW, cwd, imageRev)
}

func PlumeEditorTheme(a *state.App, p theme.Palette, bg s.Color) *editor.Theme {
	return newView(a, nil).plumeEditorTheme(p, bg)
}

// DocumentMarkdownTheme 返回计划面板与文档卡片使用的文档模式 Markdown 主题（对齐 .markdown-document）。
func DocumentMarkdownTheme(a *state.App, p theme.Palette) *markdown.Theme {
	return newView(a, nil).documentMarkdownTheme(p)
}

// PreviewMarkdownTheme 供文件面板独立预览，避免套用助手回复的章节与代码间距。
func PreviewMarkdownTheme(a *state.App, p theme.Palette) *markdown.Theme {
	return newView(a, nil).baseMarkdownTheme(p)
}

func ReplyMarkdownTheme(a *state.App, p theme.Palette) *markdown.Theme {
	return newView(a, nil).replyMarkdownTheme(p)
}

// ResolveWorkspaceFileRefFor 委托 filelink 解析当前工作区内的文件或目录引用（供气泡内联 @文件芯片复用）。
func ResolveWorkspaceFileRefFor(a *state.App, cwd, sessionID, raw string, ctx *ui.Context) pane.WorkspaceFileRef {
	return filelink.ResolveWorkspaceFileRefFor(a, cwd, sessionID, raw, ctx)
}
