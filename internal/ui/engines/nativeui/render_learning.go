// render_learning.go 把学习类标签（测验、单词卡片、架构图与流程图、天气）换成由程序负责计分、排版与记忆位置的组件。
package nativeui

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/engines/nativeui/figure"
	"plume/internal/ui/engines/nativeui/quiz"
	"plume/internal/ui/tokens/theme"
)

// quizFromNode 汇总 <Quiz> 下的 <Question>，并收集题目内容问题；同一函数供渲染、复制与检查共用。
func quizFromNode(props map[string]any, children []*ResolvedNode, labels quiz.Labels) (quiz.Quiz, []Diagnostic) {
	z := quiz.Quiz{Title: propString(props, "title"), Exam: strings.EqualFold(propString(props, "mode"), "exam")}
	var diags []Diagnostic
	judge := [2]string{labels.True, labels.False}
	for _, kid := range children {
		if kid == nil || kid.Type != CompQuestion {
			continue
		}
		raw := quiz.RawQuestion{
			Prompt: propString(kid.Props, "prompt", "title", "label"), Explain: propString(kid.Props, "explain", "description"),
			Points: propFloat(kid.Props, 0, "points"), Multi: propBool(kid.Props, "multiple", "multi"),
		}
		if raw.Prompt == "" {
			raw.Prompt = kid.Text
		}
		for _, o := range extractOptions(kid.Props["options"]) {
			raw.Options = append(raw.Options, o.Label)
		}
		raw.Prompt = quiz.TrimOrdinal(raw.Prompt, len(z.Questions)+1)
		raw.Prompt, raw.Explain = restoreInlineTeX(raw.Prompt), restoreInlineTeX(raw.Explain)
		for i := range raw.Options {
			raw.Options[i] = restoreInlineTeX(raw.Options[i])
		}
		raw.Answer = answerTexts(kid.Props["answer"])
		q, problems := quiz.NewQuestion(raw, judge)
		z.Questions = append(z.Questions, q)
		for _, code := range problems {
			diags = append(diags, Diagnostic{Code: code, Message: fmt.Sprintf(
				"%s: question %d %q, answer=%q", code, len(z.Questions), truncateErrSnippet(q.Prompt), truncateErrSnippet(strings.Join(raw.Answer, ",")))})
		}
	}
	return z, diags
}

func answerTexts(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		if text, isText := v.(string); isText && strings.HasPrefix(strings.TrimSpace(text), "[") {
			arr = toSlice(text)
		}
	}
	if arr == nil {
		if text := formatAny(v); text != "" {
			return []string{text}
		}
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, it := range arr {
		out = append(out, formatAny(it))
	}
	return out
}

func quizName(n *ResolvedNode) string { return learningName(n, "quiz") }

// learningName 返回保存进度所用的名称：优先用模型给的名字，否则按种类和位置生成。
func learningName(n *ResolvedNode, kind string) string {
	if name := propString(n.Props, "name", "id"); name != "" {
		return name
	}
	return kind + "@" + n.Path
}

// childrenReader 返回响应式读取子节点的函数：流式写入中新增或改动的子标签会立刻反映出来。
func (r *renderCtx) childrenReader(n *ResolvedNode) func() []*ResolvedNode {
	return func() []*ResolvedNode {
		if r.live == nil || n.Path == "" {
			return n.Children
		}
		slots := r.live.kidsSig(n.Path).Get()
		out := make([]*ResolvedNode, 0, len(slots))
		for _, sl := range slots {
			out = append(out, r.live.nodeSig(sl.path).Get())
		}
		return out
	}
}

func (r *renderCtx) renderQuiz(n *ResolvedNode) {
	recordNodeBuild("quiz", n.Path)
	readNode := r.nodeReader(n)
	name := quizName(n)
	labels := r.labels.Quiz.WithDefaults()
	readChildren := r.childrenReader(n)
	el := quiz.View(quiz.Spec{
		Key: r.nodeKey(n, "quiz"),
		Quiz: func() quiz.Quiz {
			z, _ := quizFromNode(readNode().Props, readChildren(), labels)
			return z
		},
		Progress: func() quiz.Progress {
			_ = r.state.Rev()
			return r.state.Quiz[name]
		},
		SetProgress: func(p quiz.Progress) {
			r.state.SetQuiz(name, p)
			r.persist()
		},
		Interactive: r.isInteractive,
		Labels:      labels,
		RenderRich:  r.opts.RenderRich,
		Swap:        swapText,
	})
	r.applyEnter(el, n)
}

// deckFromNode 汇总 <Flashcards> 下的 <Flashcard>，并收集内容问题。
func deckFromNode(props map[string]any, children []*ResolvedNode) (quiz.Deck, []Diagnostic) {
	var cards []quiz.Card
	for _, kid := range children {
		if kid == nil || kid.Type != CompCardFace {
			continue
		}
		c := quiz.Card{
			Front: propString(kid.Props, "front", "title", "label"), Sub: propString(kid.Props, "sub", "subtitle"),
			Class: propString(kid.Props, "pos"), Back: propString(kid.Props, "back", "answer"),
			Example: propString(kid.Props, "example", "note"), Translation: propString(kid.Props, "translation"),
		}
		if c.Back == "" {
			c.Back = kid.Text
		}
		cards = append(cards, c)
	}
	deck, problems := quiz.NewDeck(propString(props, "title"), cards)
	var diags []Diagnostic
	for _, code := range problems {
		msg := code + ": every <Flashcard> needs its own front and a back"
		if code == quiz.ProblemCardSound {
			msg = code + ": every word card needs its pronunciation in `sub`, such as sub=\"/θraɪv/\""
		}
		diags = append(diags, Diagnostic{Code: code, Message: msg})
	}
	return deck, diags
}

func (r *renderCtx) renderDeck(n *ResolvedNode) {
	recordNodeBuild("deck", n.Path)
	readNode, readChildren, name := r.nodeReader(n), r.childrenReader(n), learningName(n, "deck")
	r.applyEnter(quiz.DeckView(quiz.DeckSpec{
		Key: r.nodeKey(n, "deck"),
		Deck: func() quiz.Deck {
			d, _ := deckFromNode(readNode().Props, readChildren())
			return d
		},
		Progress: func() quiz.DeckProgress {
			_ = r.state.Rev()
			return r.state.Decks[name]
		},
		SetProgress: func(p quiz.DeckProgress) {
			r.state.SetDeck(name, p)
			r.persist()
		},
		Interactive: r.isInteractive,
		Labels:      r.labels.Deck,
		RenderRich:  r.opts.RenderRich,
		Swap:        swapText,
	}), n)
}

// swapText 渲染一段会平滑换字的次要小字，如卡片的当前位置、已答几题。
func swapText(key string, text func() string) {
	figure.Morph(figure.MorphSpec{
		Key: key, Text: text, Size: theme.FontSmall, Font: []s.Attr{s.FontFeatures("tnum")},
		Ink: func(cur theme.Palette) s.Color { return cur.InkMuted },
	}).Style(s.NoShrink(true))
}

// diagramFromNode 汇总 <Diagram> 下的 <Node> 与 <Edge>，并收集内容问题；unfinished 表示标签还没写完，此时只定得下时序图的排法。
func diagramFromNode(props map[string]any, children []*ResolvedNode, unfinished bool) (figure.Diagram, []Diagnostic) {
	var blocks []figure.Block
	var links []figure.RawLink
	for _, kid := range children {
		if kid == nil {
			continue
		}
		p := kid.Props
		switch kid.Type {
		case CompNode:
			b := figure.Block{
				ID: propString(p, "id", "name"), Label: propString(p, "label", "title"), Note: propString(p, "note", "description"),
				Group: propString(p, "group"), Kind: propString(p, "kind", "type"), Color: propString(p, "color"),
			}
			if b.Note == "" {
				b.Note = kid.Text
			}
			blocks = append(blocks, b)
		case CompEdge:
			links = append(links, figure.RawLink{
				From: propString(p, "from"), To: propString(p, "to"), Dash: propBool(p, "dash"),
				Label: propString(p, "label", "text"), Note: propString(p, "note", "description"),
			})
		}
	}
	d, problems := figure.NewDiagram(blocks, links)
	d.Steps = propBool(props, "steps")
	d.Down = strings.HasPrefix(strings.ToLower(propString(props, "direction")), "d") || strings.EqualFold(propString(props, "direction"), "tb")
	sequence := strings.HasPrefix(strings.ToLower(propString(props, "kind", "type")), "seq")
	if unfinished {
		return d.Unfold(sequence), codedDiagnostics(problems)
	}
	return d.Settle(sequence), codedDiagnostics(problems)
}

// codedDiagnostics 把「诊断码: 说明」拆成诊断记录。
func codedDiagnostics(problems []string) []Diagnostic {
	var out []Diagnostic
	for _, msg := range problems {
		code, _, _ := strings.Cut(msg, ":")
		out = append(out, Diagnostic{Code: code, Message: msg})
	}
	return out
}

func (r *renderCtx) spotReader(name string) func() string {
	return func() string {
		_ = r.state.Rev()
		return r.state.Spots[name]
	}
}

func (r *renderCtx) renderDiagram(n *ResolvedNode) {
	recordNodeBuild("diagram", n.Path)
	readNode, readChildren, name := r.nodeReader(n), r.childrenReader(n), learningName(n, "diagram")
	labels := r.labels.Diagram.WithDefaults()
	unfinished := func() bool { return !readNode().Complete }
	diagram := func() figure.Diagram {
		d, _ := diagramFromNode(readNode().Props, readChildren(), unfinished())
		return d
	}
	r.applyEnter(figure.DiagramView(figure.DiagramSpec{
		Key:         r.nodeKey(n, "diagram"),
		Diagram:     diagram,
		Label:       func() string { return propString(readNode().Props, "label", "title") },
		Labels:      labels,
		Interactive: r.isInteractive,
		Arriving:    r.arriving,
		Unfinished:  unfinished,
		Spot:        r.spotReader(name),
		SetSpot: func(spot string) {
			r.state.SetSpot(name, spot)
			r.persist()
		},
		Press: pressArea,
	}), n)
}

// pressArea 用统一的点击控件承接图上可点的区域。
func pressArea(a figure.PressArea) ui.Element {
	spec := primitive.ClickableBoxSpec{
		Key: a.Key, Label: a.Label, Tone: primitive.ToneBare, CustomRadius: a.Radius,
		Disabled: a.Disabled, ExtraStyle: a.Style, OnClick: a.OnClick, OnHover: a.OnHover,
	}
	if a.Children != nil {
		spec.Children = func(primitive.InteractiveState) { a.Children() }
	}
	return primitive.ClickableBox(spec)
}

// weatherFromNode 汇总 <Weather> 与其下的 <Day>，并收集内容问题。
func weatherFromNode(props map[string]any, children []*ResolvedNode) (figure.Weather, []Diagnostic) {
	reading := func(p map[string]any, key string) figure.Reading { return figure.ParseDegrees(propString(p, key)) }
	sky := func(p map[string]any) (figure.Sky, string) {
		text := propString(p, "text", "label")
		kind := figure.ParseSky(propString(p, "kind", "type"))
		if kind == figure.SkyUnknown {
			kind = figure.ParseSky(text)
		}
		return kind, text
	}
	w := figure.Weather{Place: propString(props, "place", "title"), Tip: propString(props, "tip"), Feels: reading(props, "feels")}
	kind, text := sky(props)
	w.Now = figure.Moment{Temp: reading(props, "temp"), Sky: kind, Text: text, Hour: figure.ParseClock(propString(props, "time"))}
	if fact := propString(props, "humidity"); strings.Trim(fact, "0123456789.% ") != "" {
		w.Facts = append(w.Facts, fact)
	} else if fact != "" {
		w.Humidity = strings.TrimRight(fact, "% ") + "%"
	}
	if fact := propString(props, "wind"); fact != "" {
		w.Facts = append(w.Facts, fact)
	}
	for _, kid := range children {
		if kid == nil || kid.Type != CompDay {
			continue
		}
		day := figure.Day{Label: propString(kid.Props, "label", "title"), Text: propString(kid.Props, "text"), High: reading(kid.Props, "high"), Low: reading(kid.Props, "low")}
		if day.Sky = figure.ParseSky(propString(kid.Props, "kind", "type")); day.Sky == figure.SkyUnknown {
			day.Sky = figure.ParseSky(day.Text)
		}
		for _, item := range toSlice(kid.Props["hours"]) {
			day.Hours = append(day.Hours, weatherHour(item))
		}
		w.Days = append(w.Days, day)
	}
	w, problems := w.Normalize()
	return w, codedDiagnostics(problems)
}

// weatherHour 读取 [时刻, 气温, 天气] 或同名字段的对象写法。
func weatherHour(item any) figure.Moment {
	cell := func(i int, keys ...string) string {
		if m, ok := item.(map[string]any); ok {
			return propString(m, keys...)
		}
		if arr := toSlice(item); i < len(arr) {
			return formatAny(arr[i])
		}
		return ""
	}
	return figure.Moment{
		Hour: figure.ParseClock(cell(0, "hour", "h", "time")), Temp: figure.ParseDegrees(cell(1, "temp", "t")), Sky: figure.ParseSky(cell(2, "kind", "text")),
	}
}

func (r *renderCtx) renderWeather(n *ResolvedNode) {
	recordNodeBuild("weather", n.Path)
	readNode, readChildren, name := r.nodeReader(n), r.childrenReader(n), learningName(n, "weather")
	r.applyEnter(figure.WeatherView(figure.WeatherSpec{
		Key: r.nodeKey(n, "weather"),
		Weather: func() figure.Weather {
			w, _ := weatherFromNode(readNode().Props, readChildren())
			return w
		},
		Labels:      r.labels.Weather.WithDefaults(),
		Interactive: r.isInteractive,
		Spot:        r.spotReader(name),
		SetSpot: func(spot string, done bool) {
			r.state.SetSpot(name, spot)
			if done {
				r.persist()
			}
		},
		Press: pressArea,
	}), n)
}

// learningDiagnostics 检查卡片、架构图和天气的内容问题，供当场要求模型更正。
func learningDiagnostics(n *ResolvedNode) []Diagnostic {
	var diags []Diagnostic
	switch n.Type {
	case CompDeck:
		_, diags = deckFromNode(n.Props, n.Children)
	case CompDiagram:
		_, diags = diagramFromNode(n.Props, n.Children, false)
	case CompWeather:
		_, diags = weatherFromNode(n.Props, n.Children)
	}
	return diags
}

// copyLearningText 把卡片、架构图和天气转成可读的清单，供复制回答与导出使用。
func copyLearningText(n *ResolvedNode) []string {
	var head string
	var lines []string
	join := func(sep string, parts ...string) string {
		kept := parts[:0:0]
		for _, p := range parts {
			if p != "" {
				kept = append(kept, p)
			}
		}
		return strings.Join(kept, sep)
	}
	switch n.Type {
	case CompDeck:
		d, _ := deckFromNode(n.Props, n.Children)
		if d.Title != "" {
			head = "### " + d.Title
		}
		for _, c := range d.Cards {
			lines = append(lines, "- "+join(" ", "**"+c.Front+"**", c.Sub)+"："+join("。", strings.TrimRight(c.Meaning(), "。"), join(" ", c.Example, c.Translation)))
		}
	case CompDiagram:
		d, _ := diagramFromNode(n.Props, n.Children, false)
		if label := propString(n.Props, "label", "title"); label != "" {
			head = "*" + label + "*"
		}
		for _, b := range d.Blocks {
			lines = append(lines, "- "+join("：", "**"+b.Label+"**", b.Note))
		}
		for _, l := range d.Links {
			lines = append(lines, "- "+d.Blocks[l.From].Label+" → "+join("：", d.Blocks[l.To].Label, l.Label))
		}
	case CompWeather:
		w, _ := weatherFromNode(n.Props, n.Children)
		head = join(" ", "**"+w.Place+"**", w.Now.Text, w.Now.Temp.Degrees(), w.Humidity, strings.Join(w.Facts, " "))
		if w.Tip != "" {
			head += "\n\n" + w.Tip
		}
		for _, d := range w.Days {
			lines = append(lines, "- "+join(" ", d.Label, d.Text, temperatureRange(d)))
		}
	}
	return []string{head, strings.Join(lines, "\n")}
}

func temperatureRange(d figure.Day) string {
	low, high := d.Low.Degrees(), d.High.Degrees()
	if low == "" || high == "" {
		return low + high
	}
	return low + " ~ " + high
}

// strayHome 是只能放在特定容器里的标签；模型有时提前结束容器，把它们写到了外面。
var strayHome = map[string]string{
	CompQuestion: CompQuiz, CompCardFace: CompDeck, CompStep: CompSteps, CompTab: CompTabs,
	CompNode: CompDiagram, CompEdge: CompDiagram, CompDay: CompWeather,
}

// gatherStrays 把写在外面的题目、卡片、步骤等收回紧挨着的前一个容器；前面没有容器时补一个。
func gatherStrays(nodes []*Node, within []string) []*Node {
	out := make([]*Node, 0, len(nodes))
	var last *Node
	for _, n := range nodes {
		n.Children = gatherStrays(n.Children, append(slices.Clip(within), n.Type))
		home := strayHome[n.Type]
		if home == "" || slices.Contains(within, home) {
			out, last = append(out, n), n
			continue
		}
		if last == nil || last.Type != home {
			last = &Node{Type: home, Props: map[string]PropValue{}, OpenComplete: true, Complete: n.Complete}
			out = append(out, last)
		}
		last.Children = append(last.Children, n)
	}
	return out
}

// formulaCall 匹配公式里要先算出数值的花括号，如 {round(T*100)/100}；LaTeX 自己的分组没有这类函数调用。
var formulaCall = regexp.MustCompile(`\{[^{}\\]*\b(?:round|num|floor|ceil|abs|sum|avg|pow)\([^{}\\]*\}`)

// fillFormula 把公式里的函数调用换成算出来的数；算不出时保留原文。
func (ec *evalContext) fillFormula(typ, src string, scope map[string]any) string {
	if typ != CompFormula {
		return src
	}
	return formulaCall.ReplaceAllStringFunc(src, func(call string) string {
		if v, err := evalExprWithBudget(call[1:len(call)-1], scope, ec.budget, 0); err == nil && v != nil {
			return "{" + formatAny(v) + "}"
		}
		return call
	})
}

// parseTemplate 求值反引号文字：${算式} 换成算出来的数，其余反斜杠保留，\frac 这类公式命令不会丢；raw 为 String.raw 写法。
func (e *exprParser) parseTemplate(raw bool) (any, error) {
	if err := e.enter(); err != nil {
		return nil, err
	}
	defer func() { e.depth-- }()
	var out strings.Builder
	for e.pos++; e.pos < len(e.src); e.pos++ {
		ch, next := e.src[e.pos], e.src[min(e.pos+1, len(e.src)-1)]
		switch {
		case ch == '`':
			e.pos++
			return out.String(), e.budget.spendBytes(out.Len())
		case ch == '\\' && strings.IndexByte("`$\\", next) >= 0:
			if raw && next == ch {
				out.WriteByte(ch)
			}
			out.WriteByte(next)
			e.pos++
		case ch == '$' && next == '{':
			inner, end, err := scanBalanced(e.src, e.pos+1, '{', '}')
			if err != nil {
				return nil, err
			}
			val, err := evalExprWithBudget(strings.TrimSpace(inner), e.scope, e.budget, e.depth)
			if err != nil {
				return nil, err
			}
			text, err := formatAnyWithBudget(tidyNumber(val), e.budget)
			if err != nil {
				return nil, err
			}
			out.WriteString(text)
			e.pos = end - 1
		default:
			out.WriteByte(ch)
		}
	}
	return nil, errors.New("unclosed string literal")
}

// bracketState 报告算式里有没有不在括号和引号内的逗号，以及列表末尾漏写的方括号（points={[[0,0],[1,2]}）。
func bracketState(expr string) (comma bool, missing string) {
	var stack []byte
	quote := byte(0)
	for i := range len(expr) {
		switch c := expr[i]; {
		case quote != 0:
			if c == quote && expr[i-1] != '\\' {
				quote = 0
			}
		case c == '"' || c == '\'' || c == '`':
			quote = c
		case strings.IndexByte("([{", c) >= 0:
			stack = append(stack, c)
		case strings.IndexByte(")]}", c) >= 0:
			stack = stack[:max(0, len(stack)-1)]
		case c == ',' && len(stack) == 0:
			return true, ""
		}
	}
	if quote != 0 || strings.Trim(string(stack), "[") != "" {
		return false, ""
	}
	return false, strings.Repeat("]", len(stack))
}

// innerQuotes 接着读引号里又用了同种引号的文字，如 label="把旋转"摊平"：高度"；s 与 next 是读到第一个闭引号时的内容和位置。
func innerQuotes(src, s string, next int, quote byte) (string, int) {
	mark := string(quote)
	for next < len(src) && src[next] >= utf8.RuneSelf {
		more, end, err := scanQuoted(src, next-1, quote)
		if err != nil || strings.ContainsAny(more, "<>\n") {
			break
		}
		s, next = s+mark+more, end
	}
	if next < len(src) && src[next] == quote && strings.Count(s, mark)%2 == 1 {
		return s + mark, next + 1
	}
	return s, next
}
