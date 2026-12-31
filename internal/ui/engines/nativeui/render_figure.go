// render_figure.go 把 <Figure> 及其图形子标签求值为画图工具的画面，并连接时间轴、拖动点与块级变量。
package nativeui

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"plume/internal/ui/engines/nativeui/dsl"
	"plume/internal/ui/engines/nativeui/figure"
)

const (
	figureTimeVar            = "t"
	solidFigureHeight        = float32(300)
	ownTimeVar               = "\x00t" // 记在变量表里：这张图的 t 是使用者自己定义的变量，不是播放时间
	figureCurveVar           = "x"
	defaultPlaySeconds       = 3.0
	maxPlaySeconds           = 60.0
	frameEvalSteps           = 80_000 // 播放时每帧的求值上限，约 4 毫秒；不播放的图只在内容变化时求值，用整块的上限
	curveEvalSteps           = 2_000
	curveMemoLimit           = 4_096
	maxCurveIndirectionDepth = 8
)

var figureShapeKinds = map[string]figure.Kind{
	CompCurve: figure.KindCurve, CompLine: figure.KindLine, CompArrow: figure.KindArrow, CompPoint: figure.KindPoint,
	CompCircle: figure.KindCircle, CompArc: figure.KindArc, CompPolygon: figure.KindPolygon, CompLabel: figure.KindLabel,
	CompBody: figure.KindBody,
}

// resolveFigure 求出首帧图形并保存按时间重算画面的闭包；闭包只持有当时的变量副本，绘制期可安全调用。
func (ec *evalContext) resolveFigure(n *Node, rn *ResolvedNode, scope map[string]any) error {
	base := cloneScopeMap(scope)
	if base == nil {
		base = map[string]any{}
	}
	timed := slices.Clone(ec.timed)
	settings := readFigureSettings(rn.Props, nil)
	// 滑块也叫 t 而图不播放时，图里的 t 就是那个滑块；否则拖动它图不会动。
	if _, own := base[figureTimeVar]; own && len(timed) == 0 && settings.duration == 0 {
		base[ownTimeVar] = true
	}
	expand := func(cur *evalContext, t float64) ([]*ResolvedNode, map[string]any, error) {
		frame := cloneScopeMap(base)
		if frame == nil {
			frame = map[string]any{}
		}
		if frame[ownTimeVar] == nil {
			frame[figureTimeVar] = t
		}
		cur.retime(timed, frame)
		count := 0
		cur.inFigure = true
		kids, err := cur.expandNodes(n.Children, frame, nil, nil, nil, &count, 1, rn.Path, "")
		cur.inFigure = false
		return kids, frame, err
	}
	before := ec.budget.Steps()
	kids, _, err := expand(ec, 0)
	if err != nil {
		return err
	}
	perFrame := ec.budget.Steps() - before
	rn.Children = kids
	settings = readFigureSettings(rn.Props, kids)
	if !animates(n.Children, timed) {
		settings.duration = 0 // 没有随时间变化的图形，播放键按了也没反应
	}
	sceneSteps := MaxEvalSteps
	if settings.duration > 0 {
		sceneSteps = frameEvalSteps
		if perFrame > frameEvalSteps {
			// 因为每帧求值用完上限就会停下，图会少画一截却不报错，所以在这里判出来，交给模型改轻。
			ec.recordDiag("figure_frame_steps", fmt.Sprintf(
				"figure_frame_steps: each animation frame needs %d evaluation steps, over the limit of %d; draw a continuous line as one <Curve>, or use fewer shapes",
				perFrame, frameEvalSteps))
		}
	}
	choices := ec.budget.Choices
	rn.Figure = &figure.Program{
		Height:   figureHeight(rn.Props, settings.scene),
		Duration: settings.duration,
		Loop:     dsl.PropBool(rn.Props, "loop"),
		Scene: func(t float64) figure.Scene {
			budget := newChoiceBudget(choices, sceneSteps)
			cur := &evalContext{budget: budget, lenient: true, defaults: map[string]any{}, stateVars: map[string]bool{}}
			sc := settings.scene
			nodes, frame, err := expand(cur, t)
			if err != nil {
				return sc
			}
			for _, kid := range nodes {
				if sh, ok := shapeFromNode(kid, frame); ok {
					sc.Shapes = append(sc.Shapes, sh)
				}
			}
			sc.Shapes = dropRepeatedLabels(sc.Shapes)
			return sc.Flatten()
		},
	}
	return nil
}

// dropRepeatedLabels 去掉与图形自带名称相同的单独文字：模型常给同一处写两遍，画出来就是两个一样的字。
func dropRepeatedLabels(shapes []figure.Shape) []figure.Shape {
	named := map[string]bool{}
	for _, sh := range shapes {
		if sh.Kind != figure.KindLabel && sh.Label != "" {
			named[sh.Label] = true
		}
	}
	if len(named) == 0 {
		return shapes
	}
	return slices.DeleteFunc(shapes, func(sh figure.Shape) bool { return sh.Kind == figure.KindLabel && named[sh.Label] })
}

// animates 报告图中是否有随播放时间变化的图形。
func animates(nodes []*Node, timed []timedCalc) bool {
	moves := false
	walkNodes(nodes, func(n *Node) {
		if n.Type == CompCurve && timeAsAxis(propText(n.Props["fn"])) {
			return
		}
		if n.Type == CompBody && propText(n.Props["kind"]) == figure.BodyHole {
			moves = true // 吸积盘自己会转，不必写 t
		}
		for key, pv := range n.Props {
			if key == "label" || key == "text" {
				continue // 文字里写到 t 不算动
			}
			expr := pv.Expr + " " + propText(pv)
			moves = moves || dsl.HasWord(expr, figureTimeVar) || slices.ContainsFunc(timed, func(c timedCalc) bool { return dsl.HasWord(expr, c.name) })
		}
	})
	return moves
}

// timeAsAxis 报告函数是否把 t 当成横轴：「20*cos(2*t)」这类没有 x 的写法画的是随时间变化的曲线。
func timeAsAxis(fn string) bool {
	return dsl.HasWord(fn, figureTimeVar) && !dsl.HasWord(fn, figureCurveVar)
}

type figureSettings struct {
	scene    figure.Scene
	duration float64
}

func readFigureSettings(props map[string]any, kids []*ResolvedNode) figureSettings {
	out := figureSettings{scene: figure.Scene{
		X: rangeFrom(props["x"]), Y: rangeFrom(props["y"]),
		Axes: dsl.PropBool(props, "axes"), Grid: dsl.PropBool(props, "grid"), Equal: dsl.PropBool(props, "equal"),
		XLabel: dsl.PropString(props, "xlabel"), YLabel: dsl.PropString(props, "ylabel"),
	}}
	if view, ok := vecFrom(props["view"]); ok {
		out.scene.View, out.scene.ViewSet = [2]float64{view.X, view.Y}, true
	}
	if _, set := props["equal"]; !set {
		out.scene.Equal = needsEqualScale(kids, out.scene)
	}
	switch play := props["play"].(type) {
	case nil:
	case bool:
		if play {
			out.duration = defaultPlaySeconds
		}
	default:
		out.duration = dsl.ToFloat(play)
	}
	if math.IsNaN(out.duration) || out.duration < 0 {
		out.duration = 0
	}
	out.duration = min(maxPlaySeconds, out.duration)
	return out
}

// needsEqualScale 圆、角与物体出现时两轴必须等比，否则形状和角度会变形；
// 没有曲线的多边形也是在画实物，两轴范围相近时同样等比（扁长的多半是分段标尺，悬殊的是两种量）。
func needsEqualScale(kids []*ResolvedNode, scene figure.Scene) bool {
	solid := false
	for _, kid := range kids {
		switch kid.Type {
		case CompCircle, CompArc, CompBody:
			return true
		case CompCurve:
			return false
		case CompPolygon:
			// 有坐标轴时，横平竖直的方块多半是时间条或区间，拉宽才看得清。
			solid = solid || !scene.Axes || slanted(vecsFrom(dsl.ToSlice(kid.Props["points"])...))
		}
	}
	wide, tall := scene.X.Max-scene.X.Min, scene.Y.Max-scene.Y.Min
	ratio := 4.0
	if scene.Axes {
		ratio = 2
	}
	return solid && scene.X.Set && scene.Y.Set && wide < tall*ratio && tall < wide*ratio
}

// slanted 报告多边形有没有斜边。
func slanted(pts []figure.Vec) bool {
	for i, p := range pts {
		q := pts[(i+1)%len(pts)]
		if p.X != q.X && p.Y != q.Y {
			return true
		}
	}
	return false
}

func rangeFrom(v any) figure.Range {
	arr := dsl.ToSlice(v)
	if len(arr) < 2 {
		return figure.Range{}
	}
	lo, hi := dsl.ToFloat(arr[0]), dsl.ToFloat(arr[1])
	if math.IsNaN(lo) || math.IsNaN(hi) || math.IsInf(lo, 0) || math.IsInf(hi, 0) {
		return figure.Range{}
	}
	return figure.Range{Min: min(lo, hi), Max: max(lo, hi), Set: true}
}

func vecFrom(v any) (figure.Vec, bool) {
	if m, ok := v.(map[string]any); ok {
		return figure.Vec{X: dsl.ToFloat(m["x"]), Y: dsl.ToFloat(m["y"])}, m["x"] != nil && m["y"] != nil
	}
	arr := dsl.ToSlice(v)
	if len(arr) < 2 {
		return figure.Vec{}, false
	}
	return figure.Vec{X: dsl.ToFloat(arr[0]), Y: dsl.ToFloat(arr[1])}, true
}

func vecsFrom(values ...any) []figure.Vec {
	out := make([]figure.Vec, 0, len(values))
	for _, v := range values {
		if at, ok := vecFrom(v); ok {
			out = append(out, at)
		}
	}
	return out
}

// depthsFrom 取出三维坐标的第三个数；只要有一点写了三个数就算三维，没写的按 0。
func depthsFrom(values ...any) []float64 {
	var out []float64
	deep := false
	for _, v := range values {
		if _, ok := vecFrom(v); !ok {
			continue
		}
		z := 0.0
		if arr := dsl.ToSlice(v); len(arr) > 2 {
			z, deep = dsl.ToFloat(arr[2]), true
		}
		out = append(out, z)
	}
	if !deep {
		return nil
	}
	return out
}

// plainCoordinates 把画图常见的 x1/y1/x2/y2、cx/cy 与 points="0,0 5,3" 换成 from/to、at 与坐标列表；已写的不动。
func plainCoordinates(p map[string]any) map[string]any {
	out := maps.Clone(p)
	for _, c := range [][3]string{{"from", "x1", "y1"}, {"to", "x2", "y2"}, {"at", "cx", "cy"}, {"at", "x", "y"}} {
		if out[c[0]] == nil && p[c[1]] != nil && p[c[2]] != nil {
			out[c[0]] = []any{p[c[1]], p[c[2]]}
		}
	}
	for _, key := range []string{"at", "from", "to", "center"} {
		if text, ok := p[key].(string); ok {
			if nums := numberWords(text); len(nums) == 2 {
				out[key] = nums
			}
		}
	}
	if text, ok := p["points"].(string); ok {
		var pts []any
		nums := numberWords(text)
		for i := 0; i+1 < len(nums); i += 2 {
			pts = append(pts, []any{nums[i], nums[i+1]})
		}
		out["points"] = pts
	}
	return out
}

func numberWords(text string) []any {
	var out []any
	for _, w := range strings.FieldsFunc(text, func(r rune) bool { return r == ',' || unicode.IsSpace(r) }) {
		out = append(out, w)
	}
	return out
}

// shapeFromNode 把求值后的图形标签转为画图描述；缺少必要坐标时返回 false。
func shapeFromNode(n *ResolvedNode, scope map[string]any) (figure.Shape, bool) {
	kind, ok := figureShapeKinds[n.Type]
	if !ok {
		return figure.Shape{}, false
	}
	p := plainCoordinates(n.Props)
	sh := figure.Shape{
		Kind: kind, Color: dsl.PropString(p, "color", "tone"), Label: dsl.PropString(p, "label", "text"),
		Width: float32(dsl.PropFloat(p, 0, "width")), Dash: dsl.PropBool(p, "dash"), Fill: dsl.PropBool(p, "fill"),
		R: dsl.PropFloat(p, 0, "r"), W: dsl.PropFloat(p, 0, "w"), H: dsl.PropFloat(p, 0, "h"),
		Rotate: dsl.PropFloat(p, 0, "rotate"), Power: dsl.PropFloat(p, 0, "power"), Flip: dsl.PropBool(p, "flip"),
		Order: int(dsl.PropFloat(p, 1, "order")),
	}
	switch kind {
	case figure.KindCurve:
		if pts := dsl.ToSlice(p["points"]); len(pts) > 1 {
			sh.Points, sh.Depth = vecsFrom(pts...), depthsFrom(pts...)
			return sh, len(sh.Points) > 1
		}
		if p["from"] != nil && p["to"] != nil {
			sh.Domain = rangeFrom([]any{p["from"], p["to"]})
		}
		fn, _ := compileCurve(dsl.PropString(p, "fn"), scope)
		sh.Fn = fn
		return sh, fn != nil
	case figure.KindLine, figure.KindArrow:
		sh.Points, sh.Depth = vecsFrom(p["from"], p["to"]), depthsFrom(p["from"], p["to"])
		if kind == figure.KindLine && len(sh.Points) < 2 {
			sh.Points = vecsFrom(dsl.ToSlice(p["points"])...)
		}
		return sh, len(sh.Points) >= 2
	case figure.KindPolygon:
		if _, set := p["fill"]; !set {
			sh.Fill = true // 面默认铺一层淡色，只有描边时看不出是一块区域
		}
		sh.Points, sh.Depth = vecsFrom(dsl.ToSlice(p["points"])...), depthsFrom(dsl.ToSlice(p["points"])...)
		return sh, len(sh.Points) >= 3
	case figure.KindArc:
		sh.From, sh.To = dsl.PropFloat(p, 0, "from"), dsl.PropFloat(p, 0, "to")
	case figure.KindBody:
		sh.Body = strings.ToLower(dsl.PropString(p, "kind", "type"))
	case figure.KindLabel:
		if sh.Label == "" {
			sh.Label = n.Text
		}
	case figure.KindPoint:
		sh.Drag = figure.Drag{X: dsl.PropString(p, "dragX"), Y: dsl.PropString(p, "dragY"), Angle: dsl.PropString(p, "dragAngle")}
		sh.Drag.Center, _ = vecFrom(p["center"])
	}
	at, found := vecFrom(p["at"])
	if !found && (kind == figure.KindCircle || kind == figure.KindArc || sh.Body == figure.BodyStars || sh.Body == figure.BodyHole) {
		found = true
	}
	sh.Points, sh.Depth = []figure.Vec{at}, depthsFrom(p["at"])
	return sh, found
}

// compileCurve 把 fn 文本变为可逐点求值的函数；返回的错误说明表达式为何无法计算。
func compileCurve(src string, scope map[string]any) (func(float64) float64, error) {
	return compileCurveWithLimit(src, scope, 0, nil)
}

// compileCurveWithLimit 在有界间接层数与环检测保护下编译曲线表达式，防止互引变量（如 a="b", b="a"）触发栈溢出。
func compileCurveWithLimit(src string, scope map[string]any, depth int, seen map[string]bool) (func(float64) float64, error) {
	if depth > maxCurveIndirectionDepth {
		return nil, fmt.Errorf("curve fn indirection exceeds limit %d", maxCurveIndirectionDepth)
	}
	expr := normalizeCurveExpr(src)
	if expr == "" {
		return nil, fmt.Errorf("fn is empty")
	}
	if seen[expr] {
		return nil, fmt.Errorf("curve fn contains cyclic reference %q", dsl.TruncateErrSnippet(expr))
	}
	local := cloneScopeMap(scope)
	if local == nil {
		local = map[string]any{}
	}
	timeAxis := local[ownTimeVar] == nil && timeAsAxis(expr)
	eval := func(x float64) (any, error) {
		local[figureCurveVar] = x
		if timeAxis {
			local[figureTimeVar] = x
		}
		budget := dsl.NewEvalBudget(curveEvalSteps)
		budget.Exact = true
		return dsl.EvalExprWithBudget(expr, local, budget, 0)
	}
	v, err := eval(1)
	if err != nil {
		return nil, err
	}
	if text, ok := v.(string); ok {
		nextExpr := normalizeCurveExpr(text)
		if nextExpr == "" {
			return nil, fmt.Errorf("fn evaluates to empty expression")
		}
		if nextExpr == expr {
			return nil, fmt.Errorf("curve fn contains cyclic reference %q", dsl.TruncateErrSnippet(expr))
		}
		if seen == nil {
			seen = map[string]bool{}
		}
		seen[expr] = true
		return compileCurveWithLimit(text, scope, depth+1, seen)
	}
	// 滚动与悬停会反复重画同一条曲线，取样位置不变，因此记住算过的点。
	known := map[float64]float64{}
	return func(x float64) float64 {
		if y, ok := known[x]; ok {
			return y
		}
		y := math.NaN()
		if v, err := eval(x); err == nil && v != nil {
			y = dsl.ToFloat(v)
		}
		if len(known) >= curveMemoLimit {
			clear(known)
		}
		known[x] = y
		return y
	}, nil
}

// normalizeCurveExpr 接受 y = …、f(x) = …、x => … 与 2x、3sin(x) 等常见数学写法。
func normalizeCurveExpr(src string) string {
	expr := strings.TrimSpace(src)
	for _, prefix := range []string{"x =>", "(x) =>", "x=>", "(x)=>", "f(x) =", "f(x)=", "y =", "y="} {
		if rest, ok := strings.CutPrefix(expr, prefix); ok && !strings.HasPrefix(rest, "=") {
			expr = strings.TrimSpace(rest)
			break
		}
	}
	var b strings.Builder
	inIdent := false
	for i := 0; i < len(expr); i++ {
		ch := expr[i]
		b.WriteByte(ch)
		digit := ch >= '0' && ch <= '9'
		if !digit {
			inIdent = dsl.IsASCIIAlpha(ch) || ch == '_' || ch >= utf8.RuneSelf
			continue
		}
		if !inIdent && i+1 < len(expr) && (dsl.IsASCIIAlpha(expr[i+1]) || expr[i+1] == '(') {
			b.WriteByte('*')
		}
	}
	return b.String()
}

// figureDiagnostics 检查一张图的内容问题：无图形、坐标缺失、函数无法计算、物体种类未知、变量未声明与动画越界。
func figureDiagnostics(n *ResolvedNode, declared map[string]any) []Diagnostic {
	if n.Figure == nil {
		return nil
	}
	var out []Diagnostic
	report := func(code, format string, args ...any) {
		out = append(out, Diagnostic{Code: code, Message: code + ": " + fmt.Sprintf(format, args...)})
	}
	drawn := 0
	for _, kid := range n.Children {
		if _, ok := figureShapeKinds[kid.Type]; !ok {
			report("figure_child", "<%s> cannot be drawn inside <Figure>", kid.Type)
			continue
		}
		sh, ok := shapeFromNode(kid, nil)
		if kid.Type == CompCurve && kid.Props["points"] == nil {
			// 变量在闭包中，此处仅检查写法，缺失变量按 0 处理。
			if _, err := compileCurve(dsl.PropString(kid.Props, "fn"), nil); err != nil {
				report("figure_curve", "fn=%q: %v", dsl.TruncateErrSnippet(dsl.PropString(kid.Props, "fn")), err)
				continue
			}
			ok = true
		}
		if !ok {
			report("figure_shape", "<%s> is missing coordinates (at, from/to or points)", kid.Type)
			continue
		}
		if sh.Kind == figure.KindBody && !figure.KnownBody(sh.Body) {
			report("figure_body", "unknown Body kind %q", dsl.TruncateErrSnippet(sh.Body))
		}
		for _, name := range []string{sh.Drag.X, sh.Drag.Y, sh.Drag.Angle} {
			if _, known := declared[name]; name != "" && !known {
				report("figure_drag", "drag variable %q is not declared by <State> or <Slider>", dsl.TruncateErrSnippet(name))
			}
		}
		drawn++
	}
	if drawn == 0 {
		report("figure_empty", "<Figure> has nothing to draw")
		return out
	}
	if _, _, overflow := figure.FitRanges(figure.SampleFrames(n.Figure)); overflow {
		report("figure_out_of_view", "a shape leaves the x/y range during play; keep positions inside the range or widen it")
	}
	return out
}

func (r *renderCtx) renderFigure(n *ResolvedNode) {
	readNode := r.nodeReader(n)
	recordNodeBuild("figure", n.Path)
	key := r.nodeKey(n, "figure")
	el := figure.View(figure.Spec{
		Key:         key,
		Program:     func() *figure.Program { return readNode().Figure },
		Width:       float32(dsl.PropFloat(n.Props, 0, "width")),
		InRow:       r.inRow,
		Label:       func() string { return dsl.PropString(readNode().Props, "label", "title") },
		Labels:      r.labels.Figure,
		Interactive: r.isInteractive,
		Arriving:    r.arriving,
		InitialTime: r.state.FigureTime(n.Path),
		OnTime:      func(t float64) { r.state.SetFigureTime(n.Path, t) },
		OnDrag: func(values map[string]float64, done bool) {
			for name, v := range values {
				r.state.SetValue(name, r.snapToSlider(name, v))
			}
			if done {
				r.persist()
			}
		},
		OnGrab: r.state.SetHeld,
		Held:   r.state.Held,
	})
	r.applyEnter(el, n)
}

// figureHeight 返回图的高度；等比例的图大小由高度决定，没写高度时给高一些，图形和名称才不会挤成一小团。
func figureHeight(props map[string]any, scene figure.Scene) float32 {
	usual := figure.DefaultHeight
	if scene.Equal {
		usual = solidFigureHeight
	}
	return float32(dsl.PropFloat(props, float64(usual), "height"))
}

// snapToSlider 让拖动写回的值遵守同名滑杆的范围和步长；没有同名滑杆时仅保留四位小数。
func (r *renderCtx) snapToSlider(name string, v float64) float64 {
	if r.live != nil {
		for _, sig := range r.live.nodes {
			cur := sig.Peek()
			if cur == nil || cur.Type != CompSlider || dsl.PropString(cur.Props, "name", "id") != name {
				continue
			}
			return clampStep(v, dsl.PropFloat(cur.Props, 0, "min"), dsl.PropFloat(cur.Props, 100, "max"), dsl.PropFloat(cur.Props, 1, "step"))
		}
	}
	return math.Round(v*1e4) / 1e4
}
