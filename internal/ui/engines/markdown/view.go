// view.go 定义 Markdown 1.0 Retained Mode 视图选项、公开渲染入口（View/Stream/ViewElement）与核心视图状态容器。
package markdown

import (
	"context"
	"reflect"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/ui/engines/markdown/spans"
	"plume/internal/ui/engines/markdown/syntax"
	"plume/internal/ui/tokens/theme"
)

// Options 配置 Markdown 视图的主题、链接与图片行为、块级自定义钩子与流式揭示节奏。
// 在视图构建前配置并复用同一个 *Options；函数型字段可在内部读取 ui.Signal 自动触发响应。
type Options struct {
	Theme      func() *Theme // 可选主题源（nil 或返回 nil 时使用 DefaultTheme；支持静态闭包与换肤热刷新）
	Extensions parser.Extensions

	// 链接点击、右键菜单、悬停预览、图标与配色扩展。
	OnLink           func(url string)
	LinkMenu         func(m *ui.Menu, url string)
	Preview          func(dest string) func(tip ui.Element)
	LinkIcon         func(dest string, size float32) (InlineObject, bool)
	LinkIconRevision func() uint64
	LinkColor        func(dest string) (Color, bool)
	LinkTransition   *ui.Transition
	HardBreaks       bool // 开启时将段落内单个软换行直接渲染为硬换行，对齐 Electron 排版语义

	// 锚点滚动、任务清单、引用/代码链接解析与 O(1) 修订号门控。
	Anchor          func() string
	AnchorBlock     func(d *parser.Document, name string) int
	OnTask          func(line int, checked bool)
	Resolve         func(in parser.Inline) (dest string, ok bool)
	CodeLink        func(code string) (dest string, ok bool)
	ResolveRevision func() uint64
	ResolveScope    func() string

	// 文件签（短标题、重名选择菜单、悬停出口条）。
	FileLink       func(dest, label string) (FileLink, bool)
	FileChoiceMenu func(link ui.Element, choices func() []FileLinkChoice)
	FileActionBar  func(link ui.Element, actions []FileLinkAction, start int, lineH float32) FileActionPlacement

	// 图片异步加载、作用域缓存隔离与点击/灯箱回调。
	LoadImage    func(ctx context.Context, url string) (ui.ImageSource, error)
	OnImageClick func(dest, alt string)
	ImageScope   string
	OpenImage    func(info ImageInfo)
	Images       *ImageCache // 可选共享图片解码缓存；nil 时在渲染或开启远程图前按需初始化

	// 块级本地视频渲染钩子（命中 ![alt](video.mp4) 或独立行 [label](video.mp4)）；
	// 返回 false 时自动回退为普通链接渲染。
	RenderVideo func(info VideoBlockInfo) bool

	// 代码块、数学公式、HTML 与通用块级接管钩子（代码块钩子每块仅运行一次）。
	CodeBlock    func(b *CodeBlockView)
	Code         map[string]func(b *CodeBlockView)
	WrapCode     bool
	Math         func(tex string)
	InlineMath   func(tex string, size float32) (InlineObject, bool)
	InlineTokens func(text string, docOffset int) []InlineToken
	HTML         func(html string)
	Block        func(d *parser.Document, i int) bool
	BlockKinds   uint32

	// 流式揭示节奏、文本查找高亮、朗读实时高亮/拖拽跳转与跨视图选区共享。
	Reveal         *Reveal
	Search         func() SearchHighlight
	ReadHighlight  func() ReadHighlight
	ReadScrub      *ReadScrubHub
	ShareSelection bool
}

// FileLink 描述单个文件或会话内联链接的可见标题、行号后缀、悬停提示、重名候选与悬停操作。
type FileLink struct {
	Label, Line, Tooltip string
	SuppressTooltip      bool // 为真且 Tooltip 为空时不回退展示原始 URL 悬停提示
	Inert                bool // 为真时退化为普通正文纯文本（无链接配色、下划线、点击与悬停态）
	Choices              []FileLinkChoice
	Actions              []FileLinkAction
	OnClick              func()
}

// FileLinkChoice 表示重名文件候选菜单中的一条具体路径项。
type FileLinkChoice struct {
	Label   string
	Path    string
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
	return buildWithShown(stringReader(src), func() bool { return false }, 0, o)
}

// Stream 渲染持续流入的 Markdown 文本 src，直到 done 为 true；整个回复生命周期保持同一视图实例。
func Stream[V ui.StringValue, D ui.BoolValue](src V, done D, o *Options) *ViewElement {
	return StreamFrom(src, done, 0, o)
}

// StreamFrom 与 Stream 相同，并将前 initialShown 字节预标记为已稳定展示前缀，避免重挂或阶段切换时整段从 At=0 归零重淡。
func StreamFrom[V ui.StringValue, D ui.BoolValue](src V, done D, initialShown int, o *Options) *ViewElement {
	d := boolReader(done)
	return buildWithShown(stringReader(src), func() bool { return !d() }, initialShown, o)
}

// HasVisibleStreamText 判断流式前缀经尾部语法修整后是否已具备可显示的字符内容，
// 用于避免模型首帧仅吐出裸围栏/标题/表头标记被暂缓隐藏时提前撤走等待指示器。
func HasVisibleStreamText(src string) bool {
	display, _ := completeStreamTail(src)
	for i := 0; i < len(display); i++ {
		switch display[i] {
		case ' ', '\t', '\r', '\n':
		default:
			return true
		}
	}
	return false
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

var defaultOptions = Options{Images: &ImageCache{}}

type viewInput struct {
	text      string
	streaming bool
	tick      int
	imgTick   uint64
	anchor    string
}

type viewState struct {
	c                                     *ui.Context
	o                                     *Options
	doc                                   *parser.Document
	ext                                   parser.Extensions
	th                                    Theme
	gen, pass, tailEnd, initialShown      int
	docVersion, notesVersion              uint64
	reveal                                revealState
	lastRaw, anchor                       string
	lastAnchor                            string
	tailCached, lastTailModified, ticking bool
	active                                bool // 正文还在生成，或还没放完
	sb                                    spanBuilder
	fade                                  func(src int) float32
	streamEffect                          func(src int, base style.Color, fontSize float32) syntax.StreamSpanEffect
	streamOverlayActive                   bool
	streamOverlayCfg                      syntax.StreamTextConfig
	streamOverlayDark                     float32
	settledBefore                         int
	notes                                 map[string]int
	root, footnotes, cur                  *blockRow
	revealed                              *ui.Signal[bool]
	tick, synced                          *ui.Signal[int]
	imgTick, themeTick, searchTick        *ui.Signal[uint64]
	readTick                              *ui.Signal[uint64]
	search                                SearchHighlight
	readHL                                ReadHighlight
	readTarget                            resolvedReadTarget
	searchStyleCache                      map[searchHighlightStyleKey]style.Attr
	stopTick                              func()
	elems                                 map[uint64]elemNote
	nested                                []*nestedView
	texts                                 []textRow
	curResolveRev                         uint64
	curResolveScope                       string
	curResolveTracked                     bool
	curResolvers                          uint8
	curLinkIconRev, curImageRev           uint64
	lastResolveRev                        uint64
	lastResolveScope                      string
	lastResolvers                         uint8
	lastLinkIconRev, lastImageRev         uint64
	hasLifecycle                          bool
	inlineImgs                            map[string]*imageEntry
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

func (st *viewState) mountRoot(root ui.Element) {
	c := st.c
	root.Style(style.Dynamic(func() style.Attr {
		st.watchTheme()
		th := &st.th
		return style.Of(
			style.FontSize(th.FontSize), style.LineHeight(th.LineHeight), style.TextColor(th.Text),
			optAttr(th.Font != "", style.Font(th.Font)),
			optAttr(th.LetterSpacing != 0, style.LetterSpacing(th.Em(th.LetterSpacing))),
		)
	}))
	ic := st.o.imageCache(true)
	st.hasLifecycle = true
	alive := true
	unsubImg := ic.subscribeImageChange(st, func() {
		c.Post(func() {
			if alive {
				st.imgTick.Set(ic.Revision())
			}
		})
	})
	ui.OnCleanup(func() {
		alive = false
		unsubImg()
		st.releaseAllInlineImages()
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
		theme.StylePopoverMenu(m)
		m.EditItems()
		m.Item(stringsForLocale(c.Locale()).CopyAsMarkdown()).OnClick(copyMarkdown)
	})
	root.Selectable().CopyData(st.copyData)
}

func (st *viewState) mountChildren(root ui.Element) {
	th := &st.th
	fnKids := kidsSignal(st.footnotes)
	root.Children(func() {
		st.blocks(st.root)
		ui.Show(func() bool { return len(fnKids.Get()) > 0 }, func() {
			ui.Column().Style(style.Padding(th.Em(1.2), 0, th.Em(0.6), 0)).Children(func() {
				ui.Box().Style(style.Height(1), style.Background(st.themeColor(func(t *Theme) style.Color { return t.Rule })))
			})
			ui.For(fnKids, rowKey, func(r *blockRow) { st.footnote(r) })
		})
	})
}

func buildWithShown(src func() string, streaming func() bool, initialShown int, o *Options) *ViewElement {
	c := ui.Current()
	if o == nil {
		o = &defaultOptions
	}
	ic := o.imageCache(true)
	ext := o.Extensions
	if ext == 0 {
		ext = parser.Default
	}
	// 启用自定义行内词元扫描时关闭 GitHub 风格 ExtMentions，避免 @session:id 或 @path/file 被拆成零散节点。
	if o.InlineTokens != nil {
		ext &^= parser.ExtMentions
	}
	st := &viewState{
		c: c, o: o, doc: parser.New(ext), ext: ext, th: ui.Untrack(func() Theme { return resolveViewTheme(c, o) }),
		initialShown: initialShown, root: newRow(blockKey{kind: parser.Root}), footnotes: newRow(blockKey{kind: parser.Root}),
		revealed: ui.NewSignal(false), tick: ui.NewSignal(0).OwnedWrite(), imgTick: ui.NewSignal(ic.Revision()), themeTick: ui.NewSignal[uint64](0),
	}
	kidsSignal(st.root)
	kidsSignal(st.footnotes)
	st.sb.Doc, st.sb.Theme = st.doc, &st.th
	root := ui.Column()
	st.mountRoot(root)
	st.mountChildren(root)
	st.refreshResolverSnapshot()
	st.snapshotResolvers()
	st.followResolvers()
	st.bindThemeUpdates()
	st.bindSearchUpdates()
	st.bindReadHighlightUpdates()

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

// headingText 提取标题可见纯文本，剥离被渲染器消费的格式化与 HTML 锚点标签，保留未识别标签原文。
func headingText(in []parser.Inline) string {
	var b strings.Builder
	var anchors int
	for k := range in {
		switch n := &in[k]; n.Kind {
		case parser.Text, parser.Code, parser.Math, parser.Mention, parser.Reference:
			b.WriteString(n.Text)
		case parser.SoftBreak, parser.LineBreak:
			b.WriteByte(' ')
		case parser.FootnoteRef:
			b.WriteString("[^" + n.Text + "]")
		case parser.HTML:
			appendHeadingHTML(&b, n.Text, &anchors)
		}
	}
	return strings.TrimSpace(b.String())
}

func appendHeadingHTML(b *strings.Builder, tag string, anchors *int) {
	t, closing, selfClosing := spans.HTMLTagName(tag)
	switch t {
	case "br":
		b.WriteByte(' ')
	case "img":
		if !closing {
			alt := spans.HTMLAttr(tag, "alt")
			if alt == "" {
				alt = "image"
			}
			b.WriteString("[" + alt + "]")
		}
	case "picture", "source":
	case "a":
		if closing {
			if *anchors > 0 {
				*anchors--
				return
			}
			b.WriteString(tag)
			return
		}
		if _, _, ok := spans.HTMLAnchorNames(tag); ok {
			if !selfClosing {
				*anchors++
			}
			return
		}
		b.WriteString(tag)
	case "b", "strong", "i", "em", "u", "ins", "s", "del", "strike", "code", "kbd", "samp", "mark", "sub", "sup", "small":
	default:
		b.WriteString(tag)
	}
}

func (st *viewState) htmlAnchorNamed(name string) int {
	if name == "" {
		return -1
	}
	d := st.doc
	src := d.Source()
	for i := 1; i < d.Len(); i++ {
		b := d.Block(i)
		switch b.Kind {
		case parser.Heading, parser.Paragraph, parser.TableCell:
			if strings.IndexByte(src[b.Start:b.End], '<') < 0 {
				continue
			}
			if inlinesHaveHTMLAnchor(d.Inlines(i), name) {
				return st.visibleAnchorTarget(i)
			}
		case parser.HTMLBlock:
			if htmlBlockHasAnchor(d.Lines(i), name) {
				return st.visibleAnchorTarget(i)
			}
		}
	}
	return -1
}

func inlinesHaveHTMLAnchor(in []parser.Inline, target string) bool {
	for _, n := range in {
		if n.Kind != parser.HTML {
			continue
		}
		if id, aname, ok := spans.HTMLAnchorNames(n.Text); ok &&
			(strings.EqualFold(id, target) || strings.EqualFold(aname, target)) {
			return true
		}
	}
	return false
}

func (st *viewState) visibleAnchorTarget(i int) int {
	if st.shows(i) {
		return i
	}
	d := st.doc
	parent := d.Block(i).Parent
	for j := d.Block(i).Next; j < d.Block(parent).Next; j = d.Block(j).Next {
		if st.shows(j) {
			return j
		}
	}
	if d.Streaming() {
		return -1
	}
	prev := -1
	for j := parent + 1; j < i; j = d.Block(j).Next {
		if st.shows(j) {
			prev = j
		}
	}
	if prev >= 0 {
		return prev
	}
	if parent > 0 && st.shows(parent) {
		return parent
	}
	return -1
}

func scanHTMLTagEnd(s string, start int) int {
	var quote byte
	for i := start + 1; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
		} else if c == '>' {
			return i + 1
		}
	}
	return -1
}

func isEmptyHTMLAnchorBlock(s string) bool {
	found := false
	openAnchor := false
	for i := 0; i < len(s); {
		for i < len(s) && strings.ContainsRune(" \t\n\r", rune(s[i])) {
			i++
		}
		if i >= len(s) {
			break
		}
		if s[i] != '<' {
			return false
		}
		end := scanHTMLTagEnd(s, i)
		if end < 0 {
			return false
		}
		tag := s[i:end]
		i = end
		if !stepEmptyHTMLAnchor(tag, &found, &openAnchor) {
			return false
		}
	}
	return found && !openAnchor
}

func isEmptyHTMLAnchorPara(in []parser.Inline) bool {
	found := false
	openAnchor := false
	for k := range in {
		switch n := &in[k]; n.Kind {
		case parser.SoftBreak, parser.LineBreak:
		case parser.Text:
			if strings.TrimSpace(n.Text) != "" {
				return false
			}
		case parser.HTML:
			if !stepEmptyHTMLAnchor(n.Text, &found, &openAnchor) {
				return false
			}
		default:
			return false
		}
	}
	return found && !openAnchor
}

func stepEmptyHTMLAnchor(tag string, found, openAnchor *bool) bool {
	if *openAnchor {
		t, closing, _ := spans.HTMLTagName(tag)
		if t != "a" || !closing {
			return false
		}
		*openAnchor = false
		return true
	}
	if _, _, ok := spans.HTMLAnchorNames(tag); !ok {
		return false
	}
	*found = true
	if _, _, selfClosing := spans.HTMLTagName(tag); !selfClosing {
		*openAnchor = true
	}
	return true
}

func htmlBlockHasAnchor(s, target string) bool {
	for i := 0; i < len(s); {
		k := strings.IndexByte(s[i:], '<')
		if k < 0 {
			return false
		}
		i += k
		if strings.HasPrefix(s[i:], "<!--") {
			end := strings.Index(s[i+4:], "-->")
			if end < 0 {
				return false
			}
			i += 4 + end + 3
			continue
		}
		end := scanHTMLTagEnd(s, i)
		if end < 0 {
			return false
		}
		if id, aname, ok := spans.HTMLAnchorNames(s[i:end]); ok &&
			(strings.EqualFold(id, target) || strings.EqualFold(aname, target)) {
			return true
		}
		i = end
	}
	return false
}
