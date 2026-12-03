// view.go 定义本地 Markdown 视图选项、公开渲染入口（View/Stream/Revealed）与视图状态容器。
package markdown

import (
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// Options are how views show Markdown: their theme, what links and images
// do, how blocks render, and how text being written comes in. Keep one in
// the app's state and give it to every view of a kind, as the messages of
// a chat.
type Options struct {
	// Theme is the look: DefaultTheme of the window's theme when nil,
	// whose values those the theme leaves zero take.
	Theme *Theme
	// Extensions is the syntax read beyond CommonMark: Default when zero.
	Extensions parser.Extensions

	// LinkMenu, when set, builds the context menu of a link, given its
	// destination, as a chat's Copy Path and Reveal in Finder for a link
	// to a file. The link's menu replaces the one around the view, as its
	// Selectable container's, since the innermost element with a context
	// menu gets the click; m.EditItems adds the text's Copy and Select
	// All to it. Links to #a-heading, footnote references and a link
	// whose destination is still coming keep the menu around them.
	LinkMenu func(m *ui.Menu, url string)
	// OnLink, when set, handles a click on a link, given its destination.
	// Without it, links to http, https and mailto addresses open as a
	// ui.Link opens them, a path without a scheme goes there in the
	// router around the view, a link to #a-heading scrolls to that
	// heading, and links of other schemes do nothing.
	OnLink func(url string)
	// LinkIcon, when set, makes an object at the start of a link's text,
	// from its destination and the size of the text around it in DIPs:
	// one on the baseline, inside the link, which stays on the line of
	// the link's first word and copies as nothing. When it returns false,
	// the link has none; a link still being written has none yet. It is
	// asked again whenever the paragraph changes: keep what it makes.
	LinkIcon func(dest string, size float32) (InlineObject, bool)
	// LinkIconRevision 在异步索引发布后变化，允许未改动的链接重新取得图标。
	LinkIconRevision uint64
	// AnimateColor, when set, eases colors changed by interaction, such as
	// a link underline becoming solid on hover. The app should pass its
	// theme-aware color animation wrapper here.
	AnimateColor func(el ui.Element, key any, target ui.Color) ui.Color
	// StripEmoji leaves emoji pictographs and their following horizontal
	// space out of ordinary text. Code, destinations and code blocks keep
	// their source, while typographic symbols such as → and ✓ remain.
	StripEmoji bool
	// Anchor scrolls to the heading of this slug, with or without its "#",
	// or to the block AnchorBlock finds for it, when the document first
	// shows, when another document replaces it, and when Anchor changes:
	// a docs reader opens guide.md#install at its heading. An OnLink that
	// takes #a-heading links sets it.
	Anchor string
	// AnchorVersion scrolls to Anchor again when it changes, for the same
	// heading asked for twice.
	AnchorVersion uint64
	// AnchorBlock, when set, finds the block an anchor names, given the
	// view's document and the anchor without its "#", for Anchor and for
	// the links to #an-anchor the view follows itself: a notes app finds
	// the paragraph that ends in ^block-id. It returns the block's index,
	// or -1 to look for the heading of that slug, as without it. A row or
	// a cell of a table scrolls the table into view. The document is the
	// view's: read it, never change it.
	AnchorBlock func(d *parser.Document, name string) int
	// OnTask, when set, makes the check boxes of task list items controls
	// of the app's: a click on one, or Space or Enter while it has the
	// focus, calls it with the item's line in the view's source, from 1,
	// and the state asked for, the other one. The box keeps showing what
	// the source says, so the app writes the change into its Markdown,
	// which the view then shows. Without it, the boxes only show whether
	// their tasks are done.
	OnTask func(line int, checked bool)
	// Resolve, when set, makes mentions (@octocat) and references to
	// issues and pull requests (#123) links: it returns where one goes,
	// which OnLink, or else the router or a ui.Link, opens, as a path of
	// the app's to open it in place, or false to leave it text, as
	// GitHub does for a person or an issue it does not know. Without it,
	// they show as text. It is asked for each one shown whenever the view
	// builds, so it looks up what the app has at hand, as in a map, and
	// paragraphs follow when its answers change.
	Resolve func(in parser.Inline) (dest string, ok bool)
	// CodeLink, when set, makes code within text a link where it returns
	// one: a chat links `src/app.go:12` to the file it names. It is asked
	// for each piece of code shown whenever the view builds, as Resolve
	// is, and paragraphs follow when its answers change. The code keeps
	// its look; its source is untouched, so a document streaming in
	// parses as it would without.
	CodeLink func(code string) (dest string, ok bool)
	// ResolveRevision 与 ResolveScope 在配置了工作区索引版本与目录作用域时，
	// 允许稳定帧以 O(1) 跳过每段落的 sameResolved 重复查询；两者均为零值时维持逐帧检查。
	ResolveRevision uint64
	ResolveScope    string
	// FileLink, when set, supplies the visible caption and native actions for
	// a file destination. A non-empty Label replaces only path-like link text;
	// explanatory Markdown labels remain unchanged. Choices make a repeated
	// basename choose a concrete path from a native menu.
	FileLink func(c *ui.Context, dest, label string) (FileLink, bool)
	// FileActionBar 在文件签旁构建宿主提供的可交互出口条，并返回其所在侧、纵向占用高度与命中的行带。
	FileActionBar func(c *ui.Context, link ui.Element, actions []FileLinkAction, start int, lineH float32) FileActionPlacement
	// Preview, when set, returns what shows while the pointer rests on a
	// link to dest, a mention's or a reference's included: a function
	// filling the tip, as ui.TooltipBase does, or nil for the address
	// alone. It runs as the view builds, so it shows what the app has at
	// hand, fetching the rest in the background.
	Preview func(c *ui.Context, dest string) func(tip ui.Element)
	// LoadImage loads the image at url, on a goroutine of its own, for the
	// views to show; until it has, they show its description. Without
	// it, images show as their descriptions. FileImages loads files.
	LoadImage func(url string) (ui.ImageSource, error)
	// OnImageClick, when set, runs when a standalone loaded image is clicked
	// (images nested inside links follow the enclosing link instead).
	OnImageClick func(dest, alt string)
	// ImageScope identifies the workspace/document owning relative image URLs.
	// It is part of the image cache key so reused Options cannot alias workspaces.
	ImageScope string
	// OpenImage opens a ready Markdown image in the app's image viewer. The
	// callback must revalidate info.URL before reading it from disk.
	OpenImage     func(info ImageInfo)
	imageRevision atomic.Uint64

	// CodeBlock, when set, builds code blocks in place of DefaultCodeBlock,
	// which it can call to wrap it; Code builds the code blocks of the
	// languages it lists, as "mermaid", in place of either.
	CodeBlock func(c *ui.Context, b *CodeBlockView)
	Code      map[string]func(c *ui.Context, b *CodeBlockView)
	// WrapCode wraps the lines of code blocks rather than scrolling them
	// sideways.
	WrapCode bool
	// Math, when set, builds blocks of display math from their TeX, which
	// show as their TeX without it; math within text shows as its TeX.
	Math func(c *ui.Context, tex string)
	// InlineMath, when set, makes math within text an object of the
	// text, from its TeX and the size of the text around it in DIPs: one
	// on the baseline, which wraps with the words and copies as its
	// source, as $x_i$. When it returns false, the math shows as its
	// TeX. It is asked again whenever the paragraph changes, as every
	// frame of a paragraph streaming in: keep what it makes.
	InlineMath func(tex string, size float32) (InlineObject, bool)
	// HTML, when set, builds HTML blocks from their HTML, which show as
	// their HTML without it; within text, the tags of formatting (<b>,
	// <i>, <code>, <br>, <mark>, <sub>, …) apply, and other tags show as
	// text.
	HTML func(c *ui.Context, html string)
	// Block, when set, is asked first for each block, and builds it in
	// its place when it returns true.
	Block func(c *ui.Context, d *parser.Document, i int) bool
	// BlockKinds 非零时限制仅对位掩码命中的 parser.Kind 调用 Block 回调，
	// 其余普通块跳过外层 ui.Column 包装以减少节点数与布局开销。
	BlockKinds uint32

	// Reveal is how Stream shows text as it comes: DefaultReveal when nil.
	Reveal *Reveal
	// ShareSelection leaves the selection to a Selectable container around
	// the view, as one across a chat's messages, rather than giving the
	// view one of its own. Within another view, as a block Block builds,
	// it shares that view's, whose Copy as Markdown copies its text as
	// the Markdown of its own source.
	ShareSelection bool

	images     sync.Map // ImageScope + URL → *imageEntry
	imageCount atomic.Int32
	imageClock atomic.Int64
}

// ClearImages 清空已缓存的解码图片条目，在切换工作区或重载预览文件时释放内存并允许重试。
func (o *Options) ClearImages() {
	if o == nil {
		return
	}
	o.images.Clear()
	o.imageCount.Store(0)
	o.imageRevision.Add(1)
}

// FileLink is the renderer-owned visual and interaction data for one file link.
// Callbacks run on the UI thread when their link or action is activated.
type FileLink struct {
	Label   string
	Line    string
	Tooltip string
	Choices []FileLinkChoice
	Actions []FileLinkAction
	OnClick func()
}

// FileLinkChoice is one concrete path selected from duplicate file matches.
type FileLinkChoice struct {
	Label   string
	OnClick func()
}

// FileLinkAction is a button in a file link's hover action bar.
type FileLinkAction struct {
	Label   string
	Icon    *ui.SVG
	OnClick func()
}

// FileActionPlacement describes the side, vertical clearance, and active row
// band of a host file action bar so the link tooltip stays aligned and clear.
type FileActionPlacement struct {
	Below     bool
	Clearance float32
	Wrapped   bool
	RowTop    float32
	RowBottom float32
	AnchorX   float32
}

// InlineObject is math within text, as Options.InlineMath makes it, or a
// link's icon, as Options.LinkIcon does: a box Width wide, Height above the baseline and Depth below it, in DIPs,
// which Draw paints in r, its box in the window. Draw only paints: it
// may run more than once a frame.
type InlineObject struct {
	Width, Height, Depth float32
	Draw                 func(p *ui.Painter, r ui.Rect)
}

// View shows src, finished Markdown, as it reads: CommonMark and what
// Options.Extensions add, parsed again only where src changed since the
// last frame. Its text is selectable, copied as text, as HTML, which
// keeps its formatting where it is pasted (a rich text editor, mail, a
// word processor), and as Markdown (transfer.Markdown), or, with the
// context menu's Copy as Markdown (Shift+Cmd+C, Shift+Ctrl+C on Linux and
// Windows), as Markdown's text. o may be nil.
//
//	markdown.View(c, app.readme, &app.md)
func View(c *ui.Context, src string, o *Options) ui.Element {
	return build(c, src, o, false)
}

// Stream shows src, Markdown still being written, as a language model's
// reply: text appended to src since the last frame is parsed alone, the
// end shows what its half-written syntax will most likely become (see
// Document.SetStreaming), and text comes in as Options.Reveal says,
// smoothly, fading in. Show the message with View once it is complete,
// in the same place, so that its parse carries on; what is still being
// revealed then still comes in.
//
//	if msg.done {
//		markdown.View(c, msg.text, &app.md)
//	} else {
//		markdown.Stream(c, msg.text, &app.md)
//	}
func Stream(c *ui.Context, src string, o *Options) ui.Element {
	return build(c, src, o, true)
}

// Revealed reports whether el, a view View or Stream returned this frame,
// shows all of its source, done fading in. A chat shows a reply's time
// and actions once its reply is complete and Revealed, not as its last
// bytes arrive, while words still come in:
//
//	var md ui.Element
//	if msg.done {
//		md = markdown.View(c, msg.text, &app.md)
//	} else {
//		md = markdown.Stream(c, msg.text, &app.md)
//	}
//	if msg.done && markdown.Revealed(md) {
//		ui.Text(c, msg.time)
//	}
//
// It tells what this frame shows, so call it after View or Stream, and
// build what it decides after them. The view asks for a frame each
// refresh while it reveals or fades, so a caller that reads it every
// frame sees it turn true without other input, once the last unit shows
// and its fade ends. Text that shows at once (AtOnce, a View given text
// no Stream left to reveal, an edit) is revealed in the frame it comes;
// without a fade (Reveal.Fade negative, or the desktop's Reduce Motion),
// text is revealed once its last unit shows. It turns false again when
// more text comes. Of a Stream, it tells only that the text that came so
// far shows: whether more is coming is the caller's to know, and text
// held back for a sentence, a line or a paragraph to end keeps it false
// until View shows it. It is false for an element neither returned.
func Revealed(el ui.Element) bool {
	st := ui.Local(el, stateKey{}, func() *viewState { return nil })
	return st != nil && *st != nil && (*st).reveal.revealed()
}

// stateKey keys a view's state among its root's.
type stateKey struct{}

// viewState is what a view keeps from frame to frame.
type viewState struct {
	o     *Options
	doc   *parser.Document
	ext   parser.Extensions
	uiTh  ui.Theme
	def   *Theme
	th    Theme
	paras []paraCache
	// tasks name the check boxes of tasks, by their items' blocks, while
	// Options.OnTask makes them controls.
	tasks []taskLabel
	// elems notes, for copying, the block each paragraph's element shows,
	// and, for a code block's, its first line.
	elems   []elemInfo
	reveal  revealState
	lastRaw string
	// 上游停顿期间，同一原文的淡入和滚动重画沿用已经修整过的文档。
	tailCached bool
	tailEnd    int
	codes      map[int]*codeState
	tables     map[int]*tableState
	// scrollTo is a block to scroll into view, -1 for none.
	scrollTo      int
	anchor        string
	anchorVersion uint64
	notes         map[string]int
	docVersion    uint64
	notesVersion  uint64
	sb            spanBuilder
	fade          func(src int) float32
	// nested are the views with ShareSelection built within this one's
	// blocks, whose text this one's selection holds, for copying it as
	// Markdown; cur is the block being built, which a nested view is
	// noted in.
	nested    []nestedView
	cur       int
	listDepth int
	services  ui.Services
}

// nestedView is a view sharing the selection of the view around it,
// built in its block.
type nestedView struct {
	st    *viewState
	block int
}

// building maps a window's services to the view whose blocks are being
// built in it, for the views within it that share its selection to note
// themselves in it.
// A plain map under a lock rather than a sync.Map, whose stores
// allocate, so a steady frame stays free of allocations.
var building struct {
	sync.Mutex
	m map[ui.Services]*viewState
}

// outerView returns the view whose blocks are being built in c.
func outerView(c *ui.Context) *viewState {
	building.Lock()
	defer building.Unlock()
	return building.m[c.Services()]
}

// setBuilding notes st as the view whose blocks are being built in c,
// or that none is when st is nil.
func setBuilding(c *ui.Context, st *viewState) {
	building.Lock()
	defer building.Unlock()
	key := c.Services()
	if st == nil {
		delete(building.m, key)
		return
	}
	if building.m == nil {
		building.m = map[ui.Services]*viewState{}
	}
	building.m[key] = st
}

type paraCache struct {
	start, end            int
	imageRev, linkIconRev uint64
	resolveRev            uint64
	resolveScope          string
	kind                  parser.Kind
	rev                   uint32
	base                  spanStyle
	ok                    bool
	p                     para
}

type elemInfo struct {
	id    uint64
	block int
	line  int
}

func newState() *viewState { return &viewState{scrollTo: -1} }
