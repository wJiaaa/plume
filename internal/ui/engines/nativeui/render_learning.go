// render_learning.go 把学习类标签（测验、单词卡片、架构图与流程图、天气）换成由程序负责计分、排版与记忆位置的组件。
package nativeui

import (
	"fmt"
	"regexp"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/engines/nativeui/dsl"
	"plume/internal/ui/engines/nativeui/figure"
	"plume/internal/ui/engines/nativeui/quiz"
	"plume/internal/ui/tokens/theme"
)

// quizFromNode 汇总 <Quiz> 下的 <Question>，并收集题目内容问题；同一函数供渲染、复制与检查共用。
func quizFromNode(props map[string]any, children []*ResolvedNode, labels quiz.Labels) (quiz.Quiz, []Diagnostic) {
	z := quiz.Quiz{Title: dsl.PropString(props, "title"), Exam: strings.EqualFold(dsl.PropString(props, "mode"), "exam")}
	var diags []Diagnostic
	judge := [2]string{labels.True, labels.False}
	for _, kid := range children {
		if kid == nil || kid.Type != CompQuestion {
			continue
		}
		raw := quiz.RawQuestion{
			Prompt: dsl.PropString(kid.Props, "prompt", "title", "label"), Explain: dsl.PropString(kid.Props, "explain", "description"),
			Points: dsl.PropFloat(kid.Props, 0, "points"), Multi: dsl.PropBool(kid.Props, "multiple", "multi"),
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
				"%s: question %d %q, answer=%q", code, len(z.Questions), dsl.TruncateErrSnippet(q.Prompt), dsl.TruncateErrSnippet(strings.Join(raw.Answer, ",")))})
		}
	}
	return z, diags
}

func answerTexts(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		if text, isText := v.(string); isText && strings.HasPrefix(strings.TrimSpace(text), "[") {
			arr = dsl.ToSlice(text)
		}
	}
	if arr == nil {
		if text := dsl.FormatAny(v); text != "" {
			return []string{text}
		}
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, it := range arr {
		out = append(out, dsl.FormatAny(it))
	}
	return out
}

func quizName(n *ResolvedNode) string { return learningName(n, "quiz") }

// learningName 返回保存进度所用的名称：优先用模型给的名字，否则按种类和位置生成。
func learningName(n *ResolvedNode, kind string) string {
	if name := dsl.PropString(n.Props, "name", "id"); name != "" {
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
			Front: dsl.PropString(kid.Props, "front", "title", "label"), Sub: dsl.PropString(kid.Props, "sub", "subtitle"),
			Class: dsl.PropString(kid.Props, "pos"), Back: dsl.PropString(kid.Props, "back", "answer"),
			Example: dsl.PropString(kid.Props, "example", "note"), Translation: dsl.PropString(kid.Props, "translation"),
		}
		if c.Back == "" {
			c.Back = kid.Text
		}
		cards = append(cards, c)
	}
	deck, problems := quiz.NewDeck(dsl.PropString(props, "title"), cards)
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
	speechScope := r.opts.DeckSpeechScope
	if speechScope == "" {
		speechScope = r.nodeKey(n, "deck")
	} else {
		speechScope += "\x00" + name
	}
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
		Interactive:  r.isInteractive,
		Labels:       r.labels.Deck,
		RenderRich:   r.opts.RenderRich,
		Swap:         swapText,
		Speech:       r.opts.DeckSpeech,
		SpeechPrefix: quiz.SpeechPrefixFor(speechScope),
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
				ID: dsl.PropString(p, "id", "name"), Label: dsl.PropString(p, "label", "title"), Note: dsl.PropString(p, "note", "description"),
				Group: dsl.PropString(p, "group"), Kind: dsl.PropString(p, "kind", "type"), Color: dsl.PropString(p, "color"),
			}
			if b.Note == "" {
				b.Note = kid.Text
			}
			blocks = append(blocks, b)
		case CompEdge:
			links = append(links, figure.RawLink{
				From: dsl.PropString(p, "from"), To: dsl.PropString(p, "to"), Dash: dsl.PropBool(p, "dash"),
				Label: dsl.PropString(p, "label", "text"), Note: dsl.PropString(p, "note", "description"),
			})
		}
	}
	d, problems := figure.NewDiagram(blocks, links)
	d.Steps = dsl.PropBool(props, "steps")
	d.Down = strings.HasPrefix(strings.ToLower(dsl.PropString(props, "direction")), "d") || strings.EqualFold(dsl.PropString(props, "direction"), "tb")
	sequence := strings.HasPrefix(strings.ToLower(dsl.PropString(props, "kind", "type")), "seq")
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
	r.enter(figure.DiagramView(figure.DiagramSpec{
		Key:         r.nodeKey(n, "diagram"),
		Diagram:     diagram,
		Label:       func() string { return dsl.PropString(readNode().Props, "label", "title") },
		Labels:      labels,
		Interactive: r.isInteractive,
		Arriving:    r.arriving,
		Unfinished:  unfinished,
		Pending:     r.diagramPending(n),
		Spot:        r.spotReader(name),
		SetSpot: func(spot string) {
			r.state.SetSpot(name, spot)
			r.persist()
		},
		Press: pressArea,
	}), n, r.arriving())
}

// drawable 报告图是否已经能画：写完了，或是边写边画的时序图。
func drawable(n *ResolvedNode) bool {
	d, _ := diagramFromNode(n.Props, n.Children, !n.Complete)
	return len(d.Blocks) > 0 && (n.Complete || d.Sequence)
}

// diagramPending 在图还画不出来时补一行正在生成的提示；整块内容都还看不见时外层已有同样的提示，不重复。
func (r *renderCtx) diagramPending(n *ResolvedNode) func() {
	return func() {
		if r.live != nil {
			ui.Show(r.live.visible.Get, func() {
				RenderStreamingPlaceholder(r.nodeKey(n, "diagram"), r.labels, r.opts.ReducedMotion)
			})
		}
	}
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
	reading := func(p map[string]any, key string) figure.Reading { return figure.ParseDegrees(dsl.PropString(p, key)) }
	sky := func(p map[string]any) (figure.Sky, string) {
		text := dsl.PropString(p, "text", "label")
		kind := figure.ParseSky(dsl.PropString(p, "kind", "type"))
		if kind == figure.SkyUnknown {
			kind = figure.ParseSky(text)
		}
		return kind, text
	}
	w := figure.Weather{Place: dsl.PropString(props, "place", "title"), Tip: dsl.PropString(props, "tip"), Feels: reading(props, "feels")}
	kind, text := sky(props)
	w.Now = figure.Moment{Temp: reading(props, "temp"), Sky: kind, Text: text, Hour: figure.ParseClock(dsl.PropString(props, "time"))}
	if fact := dsl.PropString(props, "humidity"); strings.Trim(fact, "0123456789.% ") != "" {
		w.Facts = append(w.Facts, fact)
	} else if fact != "" {
		w.Humidity = strings.TrimRight(fact, "% ") + "%"
	}
	if fact := dsl.PropString(props, "wind"); fact != "" {
		w.Facts = append(w.Facts, fact)
	}
	for _, kid := range children {
		if kid == nil || kid.Type != CompDay {
			continue
		}
		day := figure.Day{Label: dsl.PropString(kid.Props, "label", "title"), Text: dsl.PropString(kid.Props, "text"), High: reading(kid.Props, "high"), Low: reading(kid.Props, "low")}
		if day.Sky = figure.ParseSky(dsl.PropString(kid.Props, "kind", "type")); day.Sky == figure.SkyUnknown {
			day.Sky = figure.ParseSky(day.Text)
		}
		for _, item := range dsl.ToSlice(kid.Props["hours"]) {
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
			return dsl.PropString(m, keys...)
		}
		if arr := dsl.ToSlice(item); i < len(arr) {
			return dsl.FormatAny(arr[i])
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
		if label := dsl.PropString(n.Props, "label", "title"); label != "" {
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

// formulaCall 匹配公式里要先算出数值的花括号，如 {round(T*100)/100}；LaTeX 自己的分组没有这类函数调用。
var formulaCall = regexp.MustCompile(`\{[^{}\\]*\b(?:round|num|floor|ceil|abs|sum|avg|pow)\([^{}\\]*\}`)

// fillFormula 把公式里的函数调用换成算出来的数；算不出时保留原文。
func (ec *evalContext) fillFormula(typ, src string, scope map[string]any) string {
	if typ != CompFormula {
		return src
	}
	return formulaCall.ReplaceAllStringFunc(src, func(call string) string {
		if v, err := dsl.EvalExprWithBudget(call[1:len(call)-1], scope, ec.budget, 0); err == nil && v != nil {
			return "{" + dsl.FormatAny(v) + "}"
		}
		return call
	})
}
