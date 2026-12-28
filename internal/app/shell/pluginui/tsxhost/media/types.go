// types.go 定义媒体与文件拖放组件的 DTO、宿主窄回调契约与统一注册入口。
package media

import (
	"fmt"
	"sync/atomic"

	tsx "github.com/egoist/mygo-tsx"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
)

var keySeq atomic.Uint64

// FileImportResult 表示宿主受控图片导入完成后的不透明结果（仅暴露宿主签发的 ImageRef 与基本文件名，绝不暴露本地绝对路径）。
type FileImportResult struct {
	Status   string `json:"status"`
	ImageRef string `json:"imageRef,omitempty"`
	FileName string `json:"fileName,omitempty"`
	Error    string `json:"error,omitempty"`
}

// PathPickOptions 描述外部 TSX 视图经宿主系统对话框请求选择本地常规文件或目录的参数。
type PathPickOptions struct {
	Title      string   `json:"title,omitempty"`
	Multiple   bool     `json:"multiple,omitempty"`
	Extensions []string `json:"extensions,omitempty"`
	FilterName string   `json:"filterName,omitempty"`
	Directory  bool     `json:"-"`
}

// PathPickResult 表示宿主完成本地文件/目录选择或拖放核验后的结果集合。
type PathPickResult struct {
	Status string   `json:"status"`
	Paths  []string `json:"paths,omitempty"`
	Error  string   `json:"error,omitempty"`
}

// Hooks 封装媒体预览、受控附件条、文件拖放、飞图与全屏灯箱组件回调宿主所需的最小窄钩子集合。
type Hooks struct {
	PluginID              string
	SurfaceID             string
	IsClosed              func() bool
	MarkTrustedInput      func()
	EnterOverlay          func()
	LeaveOverlay          func()
	EnterModal            func()
	LeaveModal            func()
	Locale                func() string
	ReducedMotion         func() bool
	ResolveImageRef       func(pluginID, imageRef string, maxSide int) (*ui.Bitmap, bool)
	ImageReadyRev         func() uint64
	ImportImage           func(paths []string, deliver func(FileImportResult))
	PickPaths             func(opts PathPickOptions, deliver func(PathPickResult))
	AuthorizeDroppedFiles func(paths []string, deliver func(PathPickResult))
	FilterAuthorizedPaths func(paths []string) []string
	BuildAttachmentStrip  func(pluginID, surfaceID, key string, paths func() []string, onRemove func(string)) bool
	BuildSentAttachments  func(pluginID, surfaceID, key, sessionID string, paths []string) bool
}

func (h Hooks) isClosed() bool {
	return h.IsClosed != nil && h.IsClosed()
}

func (h Hooks) markTrustedInput() {
	if h.MarkTrustedInput != nil {
		h.MarkTrustedInput()
	}
}

func (h Hooks) enterOverlay() {
	if h.EnterOverlay != nil {
		h.EnterOverlay()
	}
}

func (h Hooks) leaveOverlay() {
	if h.LeaveOverlay != nil {
		h.LeaveOverlay()
	}
}

func (h Hooks) enterModal() {
	if h.EnterModal != nil {
		h.EnterModal()
	}
}

func (h Hooks) leaveModal() {
	if h.LeaveModal != nil {
		h.LeaveModal()
	}
}

func (h Hooks) messages() locales.Messages {
	if h.Locale != nil {
		return locales.In(h.Locale())
	}
	return locales.In(locales.ActiveLocale())
}

func (h Hooks) reducedMotion() bool {
	return h.ReducedMotion != nil && h.ReducedMotion()
}

func nextKey(prefix string) string {
	return fmt.Sprintf("%s-%d", prefix, keySeq.Add(1))
}

// Register 向指定 tsx.App 注册 PlumeImageRef、PlumeFileDrop、PlumeFileDropZone、PlumeImageFlight、PlumeLightbox、
// PlumeAttachmentStrip 与 PlumeAttachments 组件。
func Register(app *tsx.App, h Hooks) {
	tsx.TypedComponent[plumeImageRefProps](app, "PlumeImageRef", func(p tsx.Props) { mountPlumeImageRef(p, h) })
	tsx.TypedComponent[plumeFileDropProps](app, "PlumeFileDrop", func(p tsx.Props) { mountPlumeFileDrop(p, h) })
	tsx.TypedComponent[plumeFileDropZoneProps](app, "PlumeFileDropZone", func(p tsx.Props) { mountPlumeFileDropZone(p, h) })
	tsx.TypedComponent[plumeImageFlightProps](app, "PlumeImageFlight", func(p tsx.Props) { mountPlumeImageFlight(p, h) })
	tsx.TypedComponent[plumeLightboxProps](app, "PlumeLightbox", func(p tsx.Props) { mountPlumeLightbox(p, h) })
	tsx.TypedComponent[plumeAttachmentStripProps](app, "PlumeAttachmentStrip", func(p tsx.Props) { mountPlumeAttachmentStrip(p, h) })
	tsx.TypedComponent[plumeAttachmentsProps](app, "PlumeAttachments", func(p tsx.Props) { mountPlumeAttachments(p, h) })
}
