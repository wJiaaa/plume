// panel_preview_state.go 定义文件预览器与交付审核面板的私有容量常量、模式枚举、图片交互态、TabState 与 ReviewTabState 运行态。
package preview

import (
	"context"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/audio"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/ui/engines/markdown"
)

const (
	// MaxPreviewFileBytes 限制默认全量加载的文本/代码/Markdown 上限（4 MiB）；超出后走流式窗口预览。
	MaxPreviewFileBytes = 4 * 1024 * 1024
	// PreviewLargeTextSliceBytes 大文本流式预览单次读取的开头/末尾窗口上限（512 KiB）。
	PreviewLargeTextSliceBytes = 512 * 1024
	// MaxPreviewForceFullTextBytes 允许用户手动点击「加载完整文件」的文本体积硬上限（16 MiB）。
	MaxPreviewForceFullTextBytes = 16 * 1024 * 1024
)

// Mode 标识文件预览标签页当前的渲染模式。
type Mode int

const (
	// ModeLoading 表示文件正在后台异步读取或解析中。
	ModeLoading Mode = iota
	// ModeCode 表示只读代码/纯文本编辑器预览模式。
	ModeCode
	// ModeMarkdown 表示 Markdown 渲染与源码双态预览模式。
	ModeMarkdown
	// ModeHTML 表示本地 HTML 网页 WebView 预览与源码双态模式。
	ModeHTML
	// ModeImage 表示可缩放平移的位图/SVG 图片预览模式。
	ModeImage
	// ModeVideo 表示原生硬件解码视频预览模式。
	ModeVideo
	// ModeAudio 表示流式音频播放预览模式。
	ModeAudio
	// ModePDF 表示多页 WebView / 首帧降级 PDF 预览模式。
	ModePDF
	// ModeDocument 表示办公文档/SQLite 只读网格或受限 WebView 预览模式。
	ModeDocument
	// ModeBlock 表示来自对话的智能界面内容。
	ModeBlock
	// ModeBinary 表示二进制或超限图片兜底提示卡模式。
	ModeBinary
	// ModeError 表示文件打开或解析失败错误卡模式。
	ModeError
)

// FallbackReason 细分 ModeBinary 兜底卡的具体原因，避免图片超限或损坏误报普通二进制提示。
type FallbackReason int

const (
	// FallbackBinary 表示常规不可文本预览的二进制文件。
	FallbackBinary FallbackReason = iota
	// FallbackImageTooLarge 表示图片体积或像素总数超出安全解码上限。
	FallbackImageTooLarge
	// FallbackImageDecodeFailed 表示图片头损坏或当前平台解码失败。
	FallbackImageDecodeFailed
)

// TextSlice 表示大文本流式预览当前展示的文件片段位置。
type TextSlice int

const (
	// SliceFull 表示文件已完整载入内存。
	SliceFull TextSlice = iota
	// SliceHead 表示仅载入大文件开头窗口。
	SliceHead
	// SliceTail 表示仅载入大文件末尾窗口。
	SliceTail
)

// ImageViewState 保存图片预览视口的缩放、平移、拖拽交互态及矢量/最近邻位图缓存。
type ImageViewState struct {
	HasCustomScale bool       // false 表示「适应面板」；true 表示用户显式设定倍数
	Scale          float32    // 目标缩放倍数（相对原图逻辑尺寸 ImgW×ImgH，范围 0.05..32.0）
	OffsetX        float32    // 相对视口中心的水平偏移（DIP）
	OffsetY        float32    // 相对视口中心的垂直偏移（DIP）
	FittedScale    float32    // 最近一帧按视口计算的适应倍数（只缩不放，≤ 1.0）
	LastViewW      float32    // 最近一帧视口宽度，供输入回调读取不捕获 Element
	LastViewH      float32    // 最近一帧视口高度，供输入回调读取不捕获 Element
	Gliding        bool       // 滚轮/按钮/双击缩放时启用短过渡，首次加载与拖拽时瞬切
	Dragging       bool       // 左键拖拽平移中
	DragStartX     float32    // 拖拽起点局部 X
	DragStartY     float32    // 拖拽起点局部 Y
	DragOrigOffX   float32    // 拖拽开始时的 OffsetX
	DragOrigOffY   float32    // 拖拽开始时的 OffsetY
	SVG            *ui.SVG    // .svg 原生矢量源（与 Bitmap 二选一）
	PixelatedBmp   *ui.Bitmap // 小图放大 ≥ 300% 时按需懒建的最近邻独立位图，避免污染主平滑 Bitmap
	PixelatedTried bool       // 避免重复触发最近邻位图解码
}

// previewMountedEditor 记录单个挂载预览窗格独占的编辑器实例与其输入元素句柄。
type previewMountedEditor struct {
	ed     *editor.State
	handle ui.Element
}

// TabState 持有单个文件预览标签页的完整主线程独占运行态（含整合后的只读文档状态，零锁）。
type TabState struct {
	Owner   statewf.PanelOwnerKey
	Visible bool
	TreeKey string

	Path                   string
	RelPath                string
	Mode                   Mode
	ShowSource             bool // Markdown / HTML / 插件文档预览模式下切换渲染与源码
	Wrap                   bool
	SizeBytes              int64
	Text                   string
	Buf                    *editor.Buffer // 多窗格共享的底层只读文档缓冲区，各窗格独占独立 *editor.State
	mountedEds             []*previewMountedEditor
	Bitmap                 *ui.Bitmap
	ImgW, ImgH             int
	ImgScaled              bool           // 图片位图是否已按预览上限降采样
	ImgView                ImageViewState // 图片缩放/平移/矢量/最近邻交互状态
	ImgViewportHandle      ui.Element
	FallbackReason         FallbackReason // ModeBinary 模式下的细分原因
	TextTruncated          bool           // 大文本是否仅加载部分窗口
	TextSlice              TextSlice      // 大文本当前展示片段（开头/末尾/完整）
	TextShownBytes         int64          // 大文本当前窗口实际载入的字节数
	TextForceFull          bool           // 用户是否显式请求全量加载（仅 ≤ MaxPreviewForceFullTextBytes 生效）
	VideoPlayer            *ui.VideoPlayer
	MediaErr               string        // 音视频同步打开失败时的错误摘要，随 ClearMediaResources 清零
	PendingVideoSeek       time.Duration // 从对话内联/全屏交接过来时待消费的起始进度
	PendingVideoAutoplay   bool          // 从对话内联/全屏交接过来时就绪后是否自动播放
	AudioPlayer            *audio.Player
	AudioFile              *os.File
	PdfWebView             *mygo.WebView
	PdfWebViewFailed       bool
	PdfFallbackTried       bool
	HTMLWebView            *mygo.WebView
	HTMLWebViewFailed      bool
	DocWebView             *mygo.WebView
	DocWebViewFailed       bool
	Doc                    *docPreviewRuntimeState
	DocMemoryID            string // 非空表示来自 MCP 内存只读文档源而非磁盘文件
	DocMemoryName          string
	DocMemoryBytes         []byte
	Block                  *blockContent // 非空表示来自对话的智能界面内容
	NewWebView             func(mygo.WebViewOptions) (*mygo.WebView, error)
	PluginDocViewerMounted bool
	ErrText                string
	LoadGen                int
	ContentGen             int // 已提交到视图的内容代号，仅在内容真正清空或替换时递增，避免无闪刷新途中误重建控件
	Loading                bool
	LoadCtx                context.Context
	LoadCancel             context.CancelFunc
	TargetLine             int
	JumpLine               int       // 最近一次跳行目标（1-based），配合 JumpGen 驱动各已挂载窗格就地跳行
	JumpGen                uint64    // 每次跳行请求递增，使多窗格各自消费而不互相吞掉
	RevealLine             int       // 跳行后待强调高亮的 1-based 行号（0 表示无高亮）
	RevealAt               time.Time // 跳行高亮开始计时点（零值在首次渲染时以 c.Now() 初始化，适配虚拟时钟）
	ModTime                time.Time // 最近一次成功加载时磁盘文件的 ModTime，用于零 FD 外部改动检测
	PendingScrollY         float32
	ScrollState            *ui.ScrollState
	// Md 按预览标签页持久保留 Markdown 选项与图片缓存，避免每帧新建触发重复读盘重绘死循环。
	Md         markdown.Options
	MdPrepared *markdown.PreparedDocument

	// 顶栏文件名旁的快捷文件树下拉浮层锚点与开关态（底层文件树状态按 TreeKey 交由宿主解耦托管）。
	TreePopoverOpen       bool
	TreeAnchorHandle      ui.Element
	TreeSearchInputHandle ui.Element

	// Find 维护 Markdown 渲染态与 HTML/Doc WebView 态共用的预览内容查找状态。
	Find                  previewFindState
	webViewFinderOverride previewWebViewFinder
}

// ResetImageView 重置图片预览的缩放、平移、拖拽与矢量/最近邻位图缓存。
func (st *TabState) ResetImageView() {
	if st == nil {
		return
	}
	st.ImgView = ImageViewState{}
}

// StopLoad 递增加载世代号并取消当前在途后台加载上下文。
func (st *TabState) StopLoad() {
	if st == nil {
		return
	}
	st.LoadGen++
	st.Loading = false
	if st.LoadCancel != nil {
		st.LoadCancel()
		st.LoadCancel = nil
	}
	st.LoadCtx = nil
}

// ClearMediaResources 仅释放当前预览占用的位图、音视频播放器与 PDF/HTML/Doc WebView，不触碰顶栏下拉文件树开关。
func (st *TabState) ClearMediaResources() {
	if st == nil {
		return
	}
	st.Bitmap = nil
	st.ResetImageView()
	if st.VideoPlayer != nil {
		st.VideoPlayer.Close()
		st.VideoPlayer = nil
	}
	st.MediaErr = ""
	if st.AudioPlayer != nil {
		st.AudioPlayer.Close()
		st.AudioPlayer = nil
	}
	if st.AudioFile != nil {
		_ = st.AudioFile.Close() // 关闭预览音频流时释放只读文件描述符，无写盘风险
		st.AudioFile = nil
	}
	if st.PdfWebView != nil {
		if !st.PdfWebView.IsDestroyed() {
			st.PdfWebView.Destroy()
		}
		st.PdfWebView = nil
	}
	if st.HTMLWebView != nil {
		if !st.HTMLWebView.IsDestroyed() {
			st.HTMLWebView.Destroy()
		}
		st.HTMLWebView = nil
	}
	if st.DocWebView != nil {
		if !st.DocWebView.IsDestroyed() {
			st.DocWebView.Destroy()
		}
		st.DocWebView = nil
	}
}

// CleanupMedia 关闭下拉文件树弹层、释放所有媒体/WebView/文档缓存与内存字节并复位插件文档挂载标记。
func (st *TabState) CleanupMedia() {
	if st == nil {
		return
	}
	st.TreePopoverOpen = false
	st.ClearMediaResources()
	st.Doc = nil
	st.DocMemoryBytes = nil
	st.PluginDocViewerMounted = false
	st.MdPrepared = nil
	st.Md.ClearImages()
}

func (st *TabState) isPopout() bool {
	if st == nil {
		return false
	}
	return st.Owner.WindowID != "" && st.Owner.WindowID != state.MainWindowID
}

func (st *TabState) ownerSession() string {
	if st == nil {
		return ""
	}
	if sid := strings.TrimSpace(st.Owner.SessionID); sid != "" {
		return sid
	}
	if st.Doc != nil {
		return strings.TrimSpace(st.Doc.SessionID)
	}
	return ""
}

func (st *TabState) attachEditor(ed *editor.State) *previewMountedEditor {
	slot := &previewMountedEditor{ed: ed}
	if st != nil {
		st.mountedEds = append(st.mountedEds, slot)
	}
	return slot
}

func (st *TabState) detachEditor(slot *previewMountedEditor) {
	if st == nil || slot == nil || len(st.mountedEds) == 0 {
		return
	}
	st.mountedEds = slices.DeleteFunc(st.mountedEds, func(cur *previewMountedEditor) bool { return cur == slot })
}

func (st *TabState) activeEditor() *editor.State {
	if st == nil || len(st.mountedEds) == 0 {
		return nil
	}
	return st.mountedEds[len(st.mountedEds)-1].ed
}

func (st *TabState) activeEditorHandle() ui.Element {
	if st == nil || len(st.mountedEds) == 0 {
		return ui.Element{}
	}
	return st.mountedEds[len(st.mountedEds)-1].handle
}

// ReviewTabState 持有隐藏交付审核面板（基于 DiffStream）的完整主线程独占运行态（零锁）。
type ReviewTabState struct {
	Owner          statewf.PanelOwnerKey
	Visible        bool
	SessionID      string
	CWD            string
	Title          string
	SingleFile     string // 非空时仅展示该单个文件
	TurnKey        string
	Summary        filechanges.Summary
	OpenFiles      map[string]bool
	DiffDocs       map[string]*statewf.DiffDocument
	mountedDiffs   map[string][]*editor.DiffState
	ImageDiffs     map[string]*statewf.ReviewImageDiff
	imageDecoding  map[string]bool
	imageDecodeGen uint64
	rev            *ui.Signal[uint64]
	Scroll         *ui.ScrollState
	Undoing        bool
	disposed       bool
}

func (s *ReviewTabState) watchRev() uint64 {
	if s == nil {
		return 0
	}
	return kit.EnsureRevSignal(&s.rev).Get()
}

func (s *ReviewTabState) bumpRev() {
	if s == nil {
		return
	}
	kit.BumpRevSignal(&s.rev)
}

func (s *ReviewTabState) attachDiff(path string, ds *editor.DiffState) {
	if s == nil || ds == nil {
		return
	}
	if s.mountedDiffs == nil {
		s.mountedDiffs = map[string][]*editor.DiffState{}
	}
	s.mountedDiffs[path] = append(s.mountedDiffs[path], ds)
}

func (s *ReviewTabState) detachDiff(path string, ds *editor.DiffState) {
	if s == nil || ds == nil || len(s.mountedDiffs) == 0 {
		return
	}
	list := slices.DeleteFunc(s.mountedDiffs[path], func(cur *editor.DiffState) bool { return cur == ds })
	if len(list) == 0 {
		delete(s.mountedDiffs, path)
		return
	}
	s.mountedDiffs[path] = list
}

func (s *ReviewTabState) activeDiff(path string) *editor.DiffState {
	if s == nil {
		return nil
	}
	list := s.mountedDiffs[path]
	if len(list) == 0 {
		return nil
	}
	return list[len(list)-1]
}

// ScrollState 返回审核面板的非空滚动状态（首次访问时惰性创建）。
func (s *ReviewTabState) ScrollState() *ui.ScrollState {
	if s == nil {
		return ui.NewScrollState()
	}
	return kit.EnsureScroll(&s.Scroll)
}

// ResetScroll 将审核面板滚动位置安全复位至顶部。
func (s *ReviewTabState) ResetScroll() {
	if s == nil {
		return
	}
	s.ScrollState().ScrollTo(0, 0)
}

// LineHighlightSnapshot 描述代码预览单条行背景高亮的纯值只读快照（不含底层指针）。
type LineHighlightSnapshot struct {
	First int
	Last  int
	Alpha uint8
}

// TabInspectSnapshot 描述单个预览标签页的纯值只读运行态快照，专供跨包只读诊断与回归校验，不泄露活指针或底层资源句柄。
type TabInspectSnapshot struct {
	LoadGen            int
	Mode               Mode
	FallbackReason     FallbackReason
	ShowSource         bool
	Wrap               bool
	Text               string
	TextTruncated      bool
	TextSlice          TextSlice
	ScrollY            float32
	HasEditor          bool
	RevealLine         int
	LineHighlights     []LineHighlightSnapshot
	ImgW               int
	ImgH               int
	ImgScaled          bool
	HasBitmap          bool
	BitmapW            int
	BitmapH            int
	HasPixelatedBitmap bool
	PixelatedDistinct  bool
	HasSVG             bool
	ImgScale           float32
	HasCustomScale     bool
	ImgFittedScale     float32
	ImgDragging        bool
	ImgOffsetX         float32
	ImgOffsetY         float32
	HasVideoPlayer     bool
	HasAudioPlayer     bool
	HasAudioFile       bool
	HasHTMLWebView     bool
	HTMLWebViewFailed  bool
	HasCodeLink        bool
	HasLinkIcon        bool
}

func (st *TabState) usesEditorMode() bool {
	if st == nil {
		return false
	}
	return st.Mode == ModeCode || ((st.Mode == ModeMarkdown || st.Mode == ModeHTML) && st.ShowSource)
}

// currentScrollY 统一读取预览标签当前有效纵向滚动偏移，供 Snapshot、InspectTab 与重载捕获共用。
// 源码编辑器模式优先读活体编辑器，否则在 Untrack 下优先读 ScrollState 待落位 Target，再回读 Y 与 PendingScrollY。
func currentScrollY(st *TabState) float32 {
	if st == nil {
		return 0
	}
	if st.usesEditorMode() {
		if ed := st.activeEditor(); ed != nil {
			return float32(ui.Untrack(ed.ScrollY))
		}
		return st.PendingScrollY
	}
	if st.ScrollState != nil {
		type scrollSample struct {
			y       float32
			pending bool
		}
		got := ui.Untrack(func() scrollSample {
			_, ty, ok := st.ScrollState.Target()
			if ok {
				return scrollSample{y: ty, pending: true}
			}
			return scrollSample{y: st.ScrollState.Y()}
		})
		if got.pending || got.y > 0 || st.PendingScrollY <= 0 {
			return got.y
		}
	}
	return st.PendingScrollY
}

// InspectTab 返回指定预览标签页的纯值只读运行态快照；标签不存在时返回 false。
func InspectTab(h *Host, tabID int) (TabInspectSnapshot, bool) {
	st := h.tabState(tabID)
	if st == nil {
		return TabInspectSnapshot{}, false
	}
	scrollY := currentScrollY(st)
	activeEd := st.activeEditor()
	var highlights []LineHighlightSnapshot
	if activeEd != nil && len(activeEd.LineBackgrounds) > 0 {
		highlights = make([]LineHighlightSnapshot, len(activeEd.LineBackgrounds))
		for i, bg := range activeEd.LineBackgrounds {
			highlights[i] = LineHighlightSnapshot{
				First: bg.First,
				Last:  bg.Last,
				Alpha: bg.Color.A,
			}
		}
	}
	var bw, bh int
	if st.Bitmap != nil {
		bw, bh = st.Bitmap.Size()
	}
	return TabInspectSnapshot{
		LoadGen:            st.LoadGen,
		Mode:               st.Mode,
		FallbackReason:     st.FallbackReason,
		ShowSource:         st.ShowSource,
		Wrap:               st.Wrap,
		Text:               st.Text,
		TextTruncated:      st.TextTruncated,
		TextSlice:          st.TextSlice,
		ScrollY:            scrollY,
		HasEditor:          st.Buf != nil,
		RevealLine:         st.RevealLine,
		LineHighlights:     highlights,
		ImgW:               st.ImgW,
		ImgH:               st.ImgH,
		ImgScaled:          st.ImgScaled,
		HasBitmap:          st.Bitmap != nil,
		BitmapW:            bw,
		BitmapH:            bh,
		HasPixelatedBitmap: st.ImgView.PixelatedBmp != nil,
		PixelatedDistinct:  st.ImgView.PixelatedBmp != nil && st.ImgView.PixelatedBmp != st.Bitmap,
		HasSVG:             st.ImgView.SVG != nil,
		ImgScale:           st.ImgView.Scale,
		HasCustomScale:     st.ImgView.HasCustomScale,
		ImgFittedScale:     st.ImgView.FittedScale,
		ImgDragging:        st.ImgView.Dragging,
		ImgOffsetX:         st.ImgView.OffsetX,
		ImgOffsetY:         st.ImgView.OffsetY,
		HasVideoPlayer:     st.VideoPlayer != nil,
		HasAudioPlayer:     st.AudioPlayer != nil,
		HasAudioFile:       st.AudioFile != nil,
		HasHTMLWebView:     st.HTMLWebView != nil && !st.HTMLWebView.IsDestroyed(),
		HTMLWebViewFailed:  st.HTMLWebViewFailed,
		HasCodeLink:        st.Md.CodeLink != nil,
		HasLinkIcon:        st.Md.LinkIcon != nil,
	}, true
}

// InspectContext 返回指定预览标签页的只读上下文摘要（文件路径与预览模式名）。
func InspectContext(h *Host, tabID int) (path, mode string, ok bool) {
	st := h.tabState(tabID)
	if st == nil {
		return "", "", false
	}
	return st.Path, previewModeName(st.Mode), true
}

func previewModeName(mode Mode) string {
	switch mode {
	case ModeMarkdown:
		return "markdown"
	case ModeHTML:
		return "html"
	case ModeCode:
		return "code"
	case ModeImage:
		return "image"
	case ModeVideo:
		return "video"
	case ModeAudio:
		return "audio"
	case ModePDF:
		return "pdf"
	case ModeDocument:
		return "document"
	case ModeBlock:
		return "block"
	case ModeBinary:
		return "binary"
	default:
		return ""
	}
}
