// live.go 实现原生界面块的活节点树（RenderLive）：按 Path 保存节点信号与子槽列表、
// 64KB 流式延后解析、致命错误保旧帧、AST 缓存复用以及不动高度的节点出现淡入。
package nativeui

import (
	"math"
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

const (
	nodeEnterDuration = 260 * time.Millisecond
	nodeEnterOffsetY  = float32(6)
	arrivalTail       = 300 * time.Millisecond // 写完后这段时间内仍算正在到达，最后一批内容才来得及过渡
)

// nodeBuildHook 仅用于包内单测统计控件与节点构建/重建次数，生产态恒为 nil。
var nodeBuildHook func(kind, path string)

// SetNodeBuildObserverForTest 注册节点构建计数观察器并返回还原函数，仅用于跨包单测。
func SetNodeBuildObserverForTest(fn func(kind, path string)) func() {
	prev := nodeBuildHook
	nodeBuildHook = fn
	return func() { nodeBuildHook = prev }
}

func recordNodeBuild(kind, path string) {
	if nodeBuildHook != nil {
		nodeBuildHook(kind, path)
	}
}

// nodeSlot 是传给 ui.For 的可比较纯值槽位，确保路径与类型不变时节点行元素永不重建。
type nodeSlot struct {
	path string
	typ  string
}

func (n nodeSlot) key() string {
	return n.path + "\x00" + n.typ
}

type liveWatchKey struct {
	src  string
	open bool
	rev  uint64
}

type liveTree struct {
	nodes      map[string]*ui.Signal[*ResolvedNode]
	kids       map[string]*ui.Signal[[]nodeSlot]
	errorSig   *ui.Signal[string]
	visible    *ui.Signal[bool] // 已经有看得见的内容；在此之前保留占位提示，不留一段空白
	parseDiags []Diagnostic
	diags      []Diagnostic
	lastSrc    string
	lastOpen   bool
	lastBlk    *Block
	hasValid   bool
	state      *BlockState
	clock      *ui.Context
	fresh      time.Time // 在此之前，刚写完的内容仍按正在到达处理
	still      bool      // 首批节点挂载时内容早已写完，直接显示成品
}

func newLiveTree(initialSrc string, initialOpen bool, state *BlockState) *liveTree {
	lt := &liveTree{
		nodes:    map[string]*ui.Signal[*ResolvedNode]{},
		kids:     map[string]*ui.Signal[[]nodeSlot]{},
		errorSig: ui.NewSignal(""),
		visible:  ui.NewSignal(false),
		state:    state,
	}
	lt.apply(initialSrc, initialOpen, false)
	return lt
}

func (lt *liveTree) rootSlotsSig() *ui.Signal[[]nodeSlot] {
	return lt.kidsSig("")
}

func (lt *liveTree) nodeSig(path string) *ui.Signal[*ResolvedNode] {
	sig, ok := lt.nodes[path]
	if !ok {
		sig = ui.NewSignalFunc[*ResolvedNode](nil, equalResolvedNode)
		lt.nodes[path] = sig
	}
	return sig
}

func (lt *liveTree) kidsSig(path string) *ui.Signal[[]nodeSlot] {
	sig, ok := lt.kids[path]
	if !ok {
		sig = ui.NewSignalFunc([]nodeSlot(nil), equalNodeSlots)
		lt.kids[path] = sig
	}
	return sig
}

func (lt *liveTree) apply(src string, isOpen bool, inWatch bool) {
	needParse := !lt.hasValid && lt.lastBlk == nil || src != lt.lastSrc || isOpen != lt.lastOpen
	if needParse {
		// 源码超过 64KB 时流式阶段延后解析，保留上一版已渲染画面直至闭合。
		if isOpen && len(src) > LiveParseMaxBytes {
			return
		}
		blk, pDiags, err := ParseLenient(src, isOpen)
		lt.lastSrc = src
		lt.lastOpen = isOpen
		if err != nil {
			lt.lastBlk = nil
			lt.parseDiags = appendErrDiag(pDiags, "parse_error", err.Error())
			lt.diags = lt.parseDiags
			if isOpen {
				return
			}
			if inWatch {
				lt.errorSig.Set(err.Error())
				lt.clearTree()
			} else {
				lt.errorSig = ui.NewSignal(err.Error())
				lt.syncTree(nil, false)
			}
			return
		}
		lt.lastBlk = blk
		lt.state.choices = blk.Choices
		lt.parseDiags = pDiags
		lt.diags = pDiags
	}
	if lt.lastBlk == nil {
		return
	}
	roots, defs, evalDiags, err := ResolveBlockLenientSelected(lt.lastBlk, lt.state.Values, lt.state.SelectedPoints, isOpen)
	if len(evalDiags) == 0 {
		lt.diags = lt.parseDiags
	} else {
		// 每次从 parseDiags 新建切片拼接 evalDiags，避免状态更新时重复追加或污染底层数组。
		combined := make([]Diagnostic, 0, len(lt.parseDiags)+len(evalDiags))
		combined = append(combined, lt.parseDiags...)
		combined = append(combined, evalDiags...)
		lt.diags = combined
	}
	if err != nil {
		lt.diags = appendErrDiag(lt.diags, "eval_error", err.Error())
		if isOpen {
			return
		}
		if inWatch {
			lt.errorSig.Set(err.Error())
			lt.clearTree()
		} else {
			lt.errorSig = ui.NewSignal(err.Error())
			lt.syncTree(nil, false)
		}
		return
	}
	lt.hasValid = true
	lt.state.SetDefaults(defs)
	if inWatch {
		lt.errorSig.Set("")
	}
	lt.syncTree(roots, inWatch)
}

func appendErrDiag(diags []Diagnostic, code, msg string) []Diagnostic {
	if msg == "" {
		return diags
	}
	for _, d := range diags {
		if d.Message == msg {
			return diags
		}
	}
	out := make([]Diagnostic, len(diags)+1)
	copy(out, diags)
	out[len(diags)] = Diagnostic{Code: code, Message: msg}
	return out
}

func (lt *liveTree) clearTree() {
	lt.hasValid = false
	if sig, ok := lt.kids[""]; ok {
		sig.Set(nil)
	}
	clear(lt.nodes)
	for k := range lt.kids {
		if k != "" {
			delete(lt.kids, k)
		}
	}
}

// showsSomething 报告节点是否已有看得见的内容：还没写到图形的空画布、没有模块的流程图和空容器都不算。
func showsSomething(n *ResolvedNode) bool {
	if n == nil {
		return false
	}
	inside := func() bool { return slices.ContainsFunc(n.Children, showsSomething) }
	switch n.Type {
	case CompStack, CompGrid, CompRow:
		return inside()
	case CompCard:
		return propString(n.Props, "title") != "" || inside()
	case CompFigure:
		return len(n.Children) > 0 || propBool(n.Props, "axes")
	case CompDiagram:
		return len(n.Children) > 0
	}
	return true
}

func (lt *liveTree) syncTree(roots []*ResolvedNode, inWatch bool) {
	present := make(map[string]bool, len(lt.nodes)+len(roots))
	present[""] = true

	var walk func(parentPath string, list []*ResolvedNode)
	walk = func(parentPath string, list []*ResolvedNode) {
		var slots []nodeSlot
		if len(list) > 0 {
			slots = make([]nodeSlot, 0, len(list))
		}
		for _, rn := range list {
			if rn == nil {
				continue
			}
			present[rn.Path] = true
			slots = append(slots, nodeSlot{path: rn.Path, typ: rn.Type})
			if sig, ok := lt.nodes[rn.Path]; ok {
				if inWatch {
					// 相等判定忽略按钮作用域以免重复比较大派生表，因此在 Set 前原地刷新旧节点作用域，
					// 保证未重建的按钮点击时仍能读取最新 DataScope/LocalScope/CalcScope。
					if prev := sig.Peek(); prev != nil && prev.Type == CompButton && rn.Type == CompButton {
						prev.DataScope = rn.DataScope
						prev.LocalScope = rn.LocalScope
						prev.CalcScope = rn.CalcScope
					}
					sig.Set(rn)
				} else {
					lt.nodes[rn.Path] = ui.NewSignalFunc(rn, equalResolvedNode)
				}
			} else {
				lt.nodes[rn.Path] = ui.NewSignalFunc(rn, equalResolvedNode)
			}
			walk(rn.Path, rn.Children)
		}
		if sig, ok := lt.kids[parentPath]; ok {
			if inWatch {
				sig.Set(slots)
			} else {
				lt.kids[parentPath] = ui.NewSignalFunc(slots, equalNodeSlots)
			}
		} else {
			lt.kids[parentPath] = ui.NewSignalFunc(slots, equalNodeSlots)
		}
	}
	walk("", roots)
	if seen := slices.ContainsFunc(roots, showsSomething); inWatch {
		lt.visible.Set(seen)
	} else {
		lt.visible = ui.NewSignal(seen)
	}

	for p := range lt.nodes {
		if !present[p] {
			delete(lt.nodes, p)
		}
	}
	for p := range lt.kids {
		if !present[p] {
			delete(lt.kids, p)
		}
	}
}

// RenderLive 以活节点树渲染可变源码的 ```ui 块：按 Path 保存节点信号，
// 用 ui.For 按路径与类型保活子节点，并支持 64KB 延迟解析与流式报错保留上一版画面。
func RenderLive(
	source func() string,
	open func() bool,
	state *BlockState,
	opts RenderOptions,
) ui.Element {
	if state == nil {
		state = NewBlockState()
	}
	state.ensureMaps()
	if opts.Key == "" {
		opts.Key = "nativeui"
	}
	readSrc := func() string {
		if source == nil {
			return ""
		}
		return source()
	}
	readOpen := func() bool {
		if open == nil {
			return false
		}
		return open()
	}

	pal := theme.Reader()
	labels := opts.Labels.withDefaults()
	initSrc := ui.Untrack(readSrc)
	initOpen := ui.Untrack(readOpen)
	lt := newLiveTree(initSrc, initOpen, state)
	lt.clock, lt.still = ui.Current(), opts.Settled
	if !opts.Settled {
		lt.fresh = lt.clock.Now().Add(arrivalTail)
	}
	notifyDiags := func(isOpen bool) {
		if opts.OnDiagnostics != nil && !isOpen {
			opts.OnDiagnostics(lt.diags, lt.errorSig.Peek() != "")
		}
	}
	notifyDiags(initOpen)

	// 因为 ui.Watch 在挂载期会以 (init, zero) 同步触发一次，所以用 first 守卫跳过首帧写入。
	first := true
	ui.Watch(func() liveWatchKey {
		return liveWatchKey{
			src:  readSrc(),
			open: readOpen(),
			rev:  state.Rev(),
		}
	}, func(cur, prev liveWatchKey) {
		if first {
			first = false
			return
		}
		lt.still = false
		if !cur.open && (prev.open || cur.src != prev.src) {
			lt.fresh = lt.clock.Now().Add(arrivalTail)
		}
		lt.apply(cur.src, cur.open, true)
		notifyDiags(cur.open)
	})

	outer := ui.Column().Key(opts.Key+"-outer").Style(s.Width(s.Fill), s.MaxWidth(blockMaxWidth))
	rc := &renderCtx{
		pal:    pal,
		state:  state,
		opts:   opts,
		labels: labels,
	}
	if opts.Interactive != nil {
		rc.interactive = ui.Untrack(opts.Interactive)
	}
	outer.Children(func() {
		ui.Show(func() bool {
			return readOpen() && !lt.visible.Get() && lt.errorSig.Get() == ""
		}, func() {
			RenderStreamingPlaceholder(opts.Key, labels, opts.ReducedMotion)
		})
		ui.Show(func() bool {
			return lt.visible.Get() || !readOpen() && len(lt.rootSlotsSig().Get()) > 0 || lt.errorSig.Get() != ""
		}, func() {
			wrap := ui.Column().Key(opts.Key+"-root").Style(
				s.Width(s.Fill),
				s.MaxWidth(blockMaxWidth),
				s.Margin(0, 0, theme.Space8, 0),
				s.Gap(theme.Space10),
			)
			wrap.Children(func() {
				ui.DynamicOn(lt.errorSig.Get, func(errStr string) {
					if errStr != "" {
						RenderFallback(opts.Key, lt.lastSrc, labels, opts.ReducedMotion)
					}
				})
				mountLiveChildren(rc, lt, "", nil)
			})
		})
	})
	return outer
}

func mountLiveChildren(
	rc *renderCtx,
	lt *liveTree,
	parentPath string,
	wrapCell func(slot nodeSlot, render func()),
) {
	sig := lt.kidsSig(parentPath)
	childRC := &renderCtx{
		pal:     rc.pal,
		state:   rc.state,
		opts:    rc.opts,
		labels:  rc.labels,
		live:    lt,
		inRow:   rc.inRow,
		inGrid:  rc.inGrid,
		statFit: rc.statFit,
	}
	ui.For(sig.Get, nodeSlot.key, func(slot nodeSlot) {
		nodeSig := lt.nodeSig(slot.path)
		rn := ui.Untrack(nodeSig.Get)
		if rn == nil {
			return
		}
		if wrapCell != nil {
			wrapCell(slot, func() { childRC.renderNode(rn) })
			return
		}
		childRC.renderNode(rn)
	})
}

// arriving 报告这块内容是否正在生成；为真时图形依次画出、位置平滑移动，历史内容与减少动效时直接到位。
func (r *renderCtx) arriving() bool {
	lt := r.live
	if lt == nil || lt.clock == nil || r.opts.ReducedMotion || !lt.lastOpen && !lt.clock.Now().Before(lt.fresh) {
		return false
	}
	return !ui.Untrack(theme.ReducedOf(r.reader()))
}

// attachNodeEnterMotion 为新出现的节点附加淡入与位移（只动透明度和 Y 位移，不动高度）；
// 已在当前窗格出现过的节点直接静止，开启减少动效时零 OnFrame 瞬切。
func attachNodeEnterMotion(
	el ui.Element,
	path string,
	tr *PaneTransient,
	pal ui.Reader[theme.Palette],
	reducedOpt bool,
) {
	if !el.Valid() {
		return
	}
	if tr.MarkSeen(path) {
		return
	}
	if reducedOpt || (!theme.IsBound() && pal.Peek().Reduced) {
		return
	}
	themeReduced := theme.ReducedOf(pal)
	if ui.Untrack(themeReduced) {
		return
	}
	progress := ui.NewSignal(float32(0))
	var elapsed time.Duration
	el.Style(
		ui.LiveOpacity(progress.Get),
		ui.LivePose(func() s.Transform {
			return s.Transform{Y: (1 - progress.Get()) * nodeEnterOffsetY}
		}),
	)
	// MyGo 1.0 OnFrame 返回 false 后永久停钟，避免稳态持续出帧。
	ui.OnFrame(func(f ui.Frame) bool {
		if ui.Untrack(themeReduced) {
			progress.Set(1)
			return false
		}
		if f.Delta > 0 {
			elapsed += f.Delta
		}
		u := float32(elapsed.Seconds() / nodeEnterDuration.Seconds())
		if u >= 1 {
			progress.Set(1)
			return false
		}
		progress.Set(chartEaseOut(u))
		return true
	})
}

func equalNodeSlots(a, b []nodeSlot) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func equalResolvedNode(a, b *ResolvedNode) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.Type != b.Type || a.Text != b.Text || a.Path != b.Path || a.EachPath != b.EachPath {
		return false
	}
	if a.Complete != b.Complete || a.OpenComplete != b.OpenComplete ||
		a.PartialData != b.PartialData || a.Synthetic != b.Synthetic || a.Error != b.Error {
		return false
	}
	// 画面在任意时刻按最新变量求值，变量变化未必体现在属性上，因此按指针区分。
	return a.Figure == b.Figure && equalAnyMap(a.Props, b.Props)
}

func equalAnyMap(a, b map[string]any) bool {
	if len(a) != len(b) {
		return false
	}
	for k, va := range a {
		vb, ok := b[k]
		if !ok || !equalAny(va, vb) {
			return false
		}
	}
	return true
}

func equalAny(a, b any) bool {
	switch x := a.(type) {
	case nil:
		return b == nil
	case string:
		y, ok := b.(string)
		return ok && x == y
	case bool:
		y, ok := b.(bool)
		return ok && x == y
	case float64:
		y, ok := b.(float64)
		if !ok {
			return false
		}
		if math.IsNaN(x) && math.IsNaN(y) {
			return true
		}
		return x == y
	case int:
		y, ok := b.(int)
		return ok && x == y
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !equalAny(x[i], y[i]) {
				return false
			}
		}
		return true
	case map[string]any:
		y, ok := b.(map[string]any)
		return ok && equalAnyMap(x, y)
	default:
		return formatAny(a) == formatAny(b)
	}
}
