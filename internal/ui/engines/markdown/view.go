// view.go 定义 Markdown 1.0 Retained Mode 视图选项、公开渲染入口（View/Stream/ViewElement）与核心视图状态容器。
package markdown

import (
	"reflect"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// Options 配置 Markdown 视图的主题、链接与图片行为、块级自定义钩子与流式揭示节奏。
// 在视图构建前配置并复用同一个 *Options；函数型字段可在内部读取 ui.Signal 自动触发响应。
type Options struct {
	Theme      *Theme
	Extensions parser.Extensions

	// 链接点击、右键菜单、悬停预览、图标与配色扩展。
	OnLink           func(url string)
	LinkMenu         func(m *ui.Menu, url string)
	Preview          func(dest string) func(tip ui.Element)
	LinkIcon         func(dest string, size float32) (InlineObject, bool)
	LinkIconRevision func() uint64
	LinkColor        func(dest string) (Color, bool)
	LinkTransition   *ui.Transition
	StripEmoji       bool

	// 锚点滚动、任务清单、引用/代码链接解析与 O(1) 修订号门控。
	Anchor          func() string
	AnchorBlock     func(d *parser.Document, name string) int
	OnTask          func(line int, checked bool)
	Resolve         func(in parser.Inline) (dest string, ok bool)
	CodeLink        func(code string) (dest string, ok bool)
	ResolveRevision func() uint64
	ResolveScope    func() string

	// 文件签（短标题、重名选择菜单、悬停出口条）。
	FileLink      func(dest, label string) (FileLink, bool)
	FileActionBar func(link ui.Element, actions []FileLinkAction, start int, lineH float32) FileActionPlacement

	// 图片异步加载、作用域缓存隔离与点击/灯箱回调。
	LoadImage     func(url string) (ui.ImageSource, error)
	OnImageClick  func(dest, alt string)
	ImageScope    string
	OpenImage     func(info ImageInfo)
	imageRevision atomic.Uint64

	// 代码块、数学公式、HTML 与通用块级接管钩子（代码块钩子每块仅运行一次）。
	CodeBlock  func(b *CodeBlockView)
	Code       map[string]func(b *CodeBlockView)
	WrapCode   bool
	Math       func(tex string)
	InlineMath func(tex string, size float32) (InlineObject, bool)
	HTML       func(html string)
	Block      func(d *parser.Document, i int) bool
	BlockKinds uint32

	// 流式揭示节奏与跨视图选区共享。
	Reveal         *Reveal
	ShareSelection bool

	images     sync.Map // ImageScope + URL → *imageEntry
	imageCount atomic.Int32
	imageBytes atomic.Int64
	imageClock atomic.Int64
	imgSubsMu  sync.Mutex
	imgSubs    map[*viewState]func()
}

// ClearImages 清空已缓存的解码图片条目，释放内存并唤醒关联视图重新加载。
func (o *Options) ClearImages() {
	if o == nil {
		return
	}
	o.images.Clear()
	o.imageCount.Store(0)
	o.imageBytes.Store(0)
	o.imageRevision.Add(1)
	o.notifyImageChange()
}

func (o *Options) subscribeImageChange(st *viewState, fn func()) func() {
	o.imgSubsMu.Lock()
	if o.imgSubs == nil {
		o.imgSubs = map[*viewState]func(){}
	}
	o.imgSubs[st] = fn
	o.imgSubsMu.Unlock()
	return func() {
		o.imgSubsMu.Lock()
		delete(o.imgSubs, st)
		o.imgSubsMu.Unlock()
	}
}

func (o *Options) notifyImageChange() {
	o.imgSubsMu.Lock()
	if len(o.imgSubs) == 0 {
		o.imgSubsMu.Unlock()
		return
	}
	fns := make([]func(), 0, len(o.imgSubs))
	for _, fn := range o.imgSubs {
		fns = append(fns, fn)
	}
	o.imgSubsMu.Unlock()
	for _, fn := range fns {
		fn()
	}
}

// FileLink 描述单个文件链接的可见标题、行号后缀、悬停提示、重名候选与悬停操作。
type FileLink struct {
	Label, Line, Tooltip string
	Choices              []FileLinkChoice
	Actions              []FileLinkAction
	OnClick              func()
}

// FileLinkChoice 表示重名文件候选菜单中的一条具体路径项。
type FileLinkChoice struct {
	Label   string
	OnClick func()
}

// FileLinkAction 表示文件链接悬停出口条中的一个图标操作按钮。
type FileLinkAction struct {
	Label   string
	Icon    *ui.SVG
	OnClick func()
}

// FileActionPlacement 描述宿主文件出口条的方位、垂直避让高度与命中行带，供链接提示定位避让。
type FileActionPlacement struct {
	Below, Wrapped               bool
	Clearance, RowTop, RowBottom float32
	AnchorX                      float32
	Resolve                      func() FileActionPlacement
}

// ViewElement 是 View、Stream 或 ViewChunk 返回的 Retained Markdown 视图句柄。
type ViewElement struct {
	ui.Element
	revealed *ui.Signal[bool]
	st       *viewState
}

// Revealed 返回响应式信号，报告视图是否已将当前全部源文本释出且完成淡入。
func (v *ViewElement) Revealed() ui.Reader[bool] {
	if v == nil || v.revealed == nil {
		return nil
	}
	return v.revealed
}

// ScrollToAnchor 将外层滚动容器滚至指定锚点，返回当前文档是否已存在该锚点。
func (v *ViewElement) ScrollToAnchor(name string) bool {
	if v == nil || v.st == nil {
		return false
	}
	return v.st.scrollToAnchor(name)
}

// View 渲染静态或随信号更新的已完成 Markdown 文本 src。
func View[V ui.StringValue](src V, o *Options) *ViewElement {
	return buildWithShown(ui.Current(), stringReader(src), func() bool { return false }, 0, o)
}

// Stream 渲染持续流入的 Markdown 文本 src，直到 done 为 true；整个回复生命周期保持同一视图实例。
func Stream[V ui.StringValue, D ui.BoolValue](src V, done D, o *Options) *ViewElement {
	return StreamFrom(src, done, 0, o)
}

// StreamFrom 与 Stream 相同，并将前 initialShown 字节预标记为已稳定展示前缀，避免重挂或阶段切换时整段从 At=0 归零重淡。
func StreamFrom[V ui.StringValue, D ui.BoolValue](src V, done D, initialShown int, o *Options) *ViewElement {
	d := boolReader(done)
	return buildWithShown(ui.Current(), stringReader(src), func() bool { return !d() }, initialShown, o)
}

func stringReader[V ui.StringValue](v V) func() string {
	switch x := any(v).(type) {
	case func() string:
		return x
	case *ui.Signal[string]:
		return x.Get
	case *ui.Memo[string]:
		return x.Get
	case *ui.Async[string]:
		return x.Get
	}
	s := reflect.ValueOf(v).String()
	return func() string { return s }
}

func boolReader[V ui.BoolValue](v V) func() bool {
	switch x := any(v).(type) {
	case func() bool:
		return x
	case *ui.Signal[bool]:
		return x.Get
	case *ui.Memo[bool]:
		return x.Get
	case *ui.Async[bool]:
		return x.Get
	}
	b := reflect.ValueOf(v).Bool()
	return func() bool { return b }
}

var defaultOptions Options

type viewInput struct {
	text      string
	streaming bool
	tick      int
	imgTick   uint64
	anchor    string
}

type viewState struct {
	c                                *ui.Context
	o                                *Options
	doc                              *parser.Document
	ext                              parser.Extensions
	th                               Theme
	gen, pass, tailEnd, initialShown int
	docVersion, notesVersion         uint64
	reveal                           revealState
	lastRaw, anchor                  string
	lastAnchor                       string
	tailCached, ticking              bool
	sb                               spanBuilder
	fade                             func(src int) float32
	notes                            map[string]int
	root, footnotes, cur             *blockRow
	revealed                         *ui.Signal[bool]
	tick, synced                     *ui.Signal[int]
	imgTick                          *ui.Signal[uint64]
	stopTick                         func()
	elems                            map[uint64]elemNote
	nested                           []*nestedView
	texts                            []textRow
	lastResolveRev                   uint64
	lastResolveScope                 string
	lastResolvers                    uint8
	lastLinkIconRev, lastImageRev    uint64
}

type textRow struct {
	r *blockRow
	j int
}

type nestedView struct {
	st  *viewState
	row *blockRow
}

// building 指向当前正在主线程构建子块的视图，供 ShareSelection 子视图与 MeasureCell/RenderCell 归属定位。
var building *viewState

func (st *viewState) making(r *blockRow, fn func()) {
	prev, cur := building, st.cur
	building, st.cur = st, r
	defer func() { building, st.cur = prev, cur }()
	fn()
}

func (st *viewState) mountRoot(c *ui.Context, root ui.Element) {
	th := &st.th
	root.BaseStyle(style.Of(
		style.FontSize(th.FontSize), style.LineHeight(th.LineHeight), style.TextColor(th.Text),
		optAttr(th.Font != "", style.Font(th.Font)),
		optAttr(th.LetterSpacing != 0, style.LetterSpacing(th.Em(th.LetterSpacing))),
	))
	alive := true
	unsubImg := st.o.subscribeImageChange(st, func() {
		c.Post(func() {
			if alive {
				st.imgTick.Set(st.o.imageRevision.Load())
			}
		})
	})
	ui.OnCleanup(func() {
		alive = false
		unsubImg()
		if st.ticking && st.stopTick != nil {
			st.stopTick()
			st.ticking = false
		}
	})
	if st.o.ShareSelection {
		if outer := building; outer != nil && outer.cur != nil {
			n := &nestedView{st, outer.cur}
			outer.nested = append(outer.nested, n)
			ui.OnCleanup(func() {
				if i := slices.Index(outer.nested, n); i >= 0 {
					outer.nested = slices.Delete(outer.nested, i, i+1)
				}
			})
		}
		return
	}
	copyMarkdown := func() {
		c.Clipboard().SetData(markdownData(st.copyMarkdown(root.SelectedTexts())))
	}
	root.OnKey(func(k ui.KeyEvent) bool {
		if k.Mods == ui.Cmd|ui.Shift && k.Key == ui.KeyC {
			copyMarkdown()
			return true
		}
		return false
	})
	root.ContextMenu(func(m *ui.Menu) {
		m.EditItems()
		m.Item(stringsForLocale(c.Locale()).CopyAsMarkdown()).OnClick(copyMarkdown)
	})
	root.Selectable().CopyData(st.copyData)
}

func (st *viewState) mountChildren(c *ui.Context, root ui.Element) {
	th := &st.th
	root.Children(func() {
		st.blocks(c, st.root)
		ui.Show(func() bool { return len(st.footnotes.kids.Get()) > 0 }, func() {
			ui.Column().Style(style.Padding(th.Em(1.2), 0, th.Em(0.6), 0)).Children(func() {
				ui.Box().Style(style.Height(1), style.Background(th.Rule))
			})
			ui.For(st.footnotes.kids, rowKey, func(r *blockRow) { st.footnote(c, r) })
		})
	})
}

func buildWithShown(c *ui.Context, src func() string, streaming func() bool, initialShown int, o *Options) *ViewElement {
	if o == nil {
		o = &defaultOptions
	}
	ext := o.Extensions
	if ext == 0 {
		ext = parser.Default
	}
	st := &viewState{
		c: c, o: o, doc: parser.New(ext), ext: ext, th: resolve(o.Theme, DefaultTheme(ui.Untrack(c.Theme))),
		initialShown: initialShown, root: newRow(blockKey{kind: parser.Root}), footnotes: newRow(blockKey{kind: parser.Root}),
		revealed: ui.NewSignal(false), tick: ui.NewSignal(0).OwnedWrite(), imgTick: ui.NewSignal(o.imageRevision.Load()),
	}
	st.sb.Doc, st.sb.Theme = st.doc, &st.th
	root := ui.Column()
	st.mountRoot(c, root)
	st.mountChildren(c, root)
	st.followResolvers()

	firstRun := true
	ui.Watch(func() viewInput {
		anchor := ""
		if o.Anchor != nil {
			anchor = o.Anchor()
		}
		return viewInput{text: src(), streaming: streaming(), tick: st.tick.Get(), imgTick: st.imgTick.Get(), anchor: anchor}
	}, func(in, prev viewInput) {
		onlyAnchor := !firstRun && in.text == prev.text && in.streaming == prev.streaming && in.tick == prev.tick && in.imgTick == prev.imgTick
		firstRun = false
		if onlyAnchor {
			if in.anchor != "" {
				st.scrollToAnchor(in.anchor)
			}
			st.lastAnchor = in.anchor
			return
		}
		if in.anchor != "" && in.anchor != st.lastAnchor {
			st.anchor = in.anchor
		}
		st.lastAnchor = in.anchor
		st.update(in.text, in.streaming)
	})
	return &ViewElement{Element: root, revealed: st.revealed, st: st}
}

func optAttr(ok bool, a style.Attr) style.Attr {
	if ok {
		return a
	}
	return style.Attr{}
}
