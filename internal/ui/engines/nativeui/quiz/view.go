// view.go 渲染测验：题干、纵向选项、判分反馈与底部成绩行；练习模式点选即判分，考试模式交卷后统一判分。
package quiz

import (
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// Labels 是测验自带的文案；{n}、{count}、{answer}、{score}、{full} 为占位符。
type Labels struct {
	True, False string // 判断题缺省选项
	Multiple    string // 接在多选题题干后的提示
	Confirm     string
	Correct     string
	Wrong       string // 含 {answer}
	Partial     string // 选中的都对但没选全，含 {answer}
	Unscored    string
	Progress    string // 含 {n} 与 {count}
	Submit      string
	Score       string // 百分制，含 {score}
	Points      string // 分值制，含 {score} 与 {full}
	Summary     string // 含 {n} 与 {count}
	Retry       string
	Joiner      string // 多个正确选项之间的分隔
}

// WithDefaults 用中性英文缺省文案补齐空白项，供脱离宿主语言包的渲染使用。
func (l Labels) WithDefaults() Labels {
	fill := func(dst *string, def string) {
		if *dst == "" {
			*dst = def
		}
	}
	fill(&l.True, "True")
	fill(&l.False, "False")
	fill(&l.Multiple, " (choose all that apply)")
	fill(&l.Confirm, "Check")
	fill(&l.Correct, "Correct")
	fill(&l.Wrong, "Not quite. The answer is {answer}")
	fill(&l.Partial, "Not all of them. The answer is {answer}")
	fill(&l.Unscored, "No set answer, so this one isn't scored")
	fill(&l.Progress, "{n} of {count} answered")
	fill(&l.Submit, "Submit")
	fill(&l.Score, "{score} points")
	fill(&l.Points, "{score} / {full} points")
	fill(&l.Summary, "{n} of {count} correct")
	fill(&l.Retry, "Try again")
	fill(&l.Joiner, ", ")
	return l
}

// Spec 描述测验渲染所需的数据读取器与写回回调。
type Spec struct {
	Key         string
	Quiz        func() Quiz     // 响应式读取当前题目
	Progress    func() Progress // 响应式读取作答进度
	SetProgress func(Progress)
	Interactive func() bool
	Labels      Labels
	RenderRich  func(key, markdown string)           // 渲染含代码或公式的文字；nil 时按纯文本显示
	Swap        func(key string, text func() string) // 渲染一段会平滑换字的次要小字；为空时直接换
}

const (
	questionGap    = theme.Space24
	numberWidth    = float32(22)
	letterWidth    = float32(16)
	optionHeight   = float32(36)
	twoColumnWidth = float32(480)
	shortOption    = 24 // 半角宽度不超过此值的选项在宽窗口中排成两列
	riseDuration   = 280 * time.Millisecond
	riseDelay      = 70 * time.Millisecond // 等下方内容先让开，免得叠在一起
	riseDistance   = float32(6)
)

type view struct {
	spec  Spec
	pal   ui.Reader[theme.Palette]
	acted *ui.Signal[bool] // 用户在这份测验上点过；此后出现的反馈才需要过渡
}

// View 渲染一份测验。
func View(spec Spec) ui.Element {
	spec.Labels = spec.Labels.WithDefaults()
	v := &view{spec: spec, pal: theme.Reader(), acted: ui.NewSignal(false)}
	root := ui.Column().Key(spec.Key).Style(s.Width(s.Fill), s.Gap(questionGap))
	root.Children(func() {
		title := func() string { return spec.Quiz().Title }
		ui.Show(func() bool { return title() != "" }, func() {
			ui.Text(title).Style(s.FontSize(theme.FontH3), s.FontWeight(theme.WeightSemibold), s.TextColor(s.Palette.Text), s.MinWidth(0))
		})
		rows := func() []int {
			out := make([]int, len(spec.Quiz().Questions))
			for i := range out {
				out[i] = i
			}
			return out
		}
		ui.For(rows, strconv.Itoa, v.question)
		ui.Show(func() bool { return len(spec.Quiz().Questions) > 0 }, v.footer)
	})
	return root
}

func (v *view) at(idx int) Question {
	if qs := v.spec.Quiz().Questions; idx < len(qs) {
		return qs[idx]
	}
	return Question{}
}

func (v *view) commit(next Progress) {
	v.acted.Set(true)
	if v.spec.SetProgress != nil {
		v.spec.SetProgress(next)
	}
}

// rising 让刚作答才出现的反馈柔和浮现；重新打开对话时已有的反馈直接就在那里。
func (v *view) rising() s.Attr {
	return risingIn(ui.Untrack(v.acted.Get) && !ui.Untrack(theme.ReducedOf(v.pal)))
}

// gliding 让后面的题目平滑让出反馈的位置，而不是一下子被推下去；用户作答之前不介入。
func (v *view) gliding() s.Attr {
	reduced := theme.ReducedOf(v.pal)
	return s.Dynamic(func() s.Attr {
		if !v.acted.Get() || reduced() {
			return s.Attr{}
		}
		return ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: riseDuration, Ease: ui.EaseOut}, Position: true})
	})
}

// risingIn 返回从略低处浮现的样式；play 为假时直接到位。
func risingIn(play bool) s.Attr {
	rise := ui.NewAnimated(1, ui.Animation{Duration: riseDuration, Ease: ui.EaseOut, Delay: riseDelay})
	if play {
		rise.Jump(0)
		rise.Set(1)
	}
	return s.Of(ui.LiveOpacity(rise), ui.LivePose(func() s.Transform { return s.Transform{Y: (1 - rise.Get()) * riseDistance} }))
}

func (v *view) locked() bool { return v.spec.Interactive == nil || !v.spec.Interactive() }

func (q Question) fingerprint() string {
	return strings.Join(append([]string{q.Prompt, q.Explain, strconv.FormatBool(q.Multi)}, q.Options...), "\x00")
}

func (v *view) question(idx int) {
	key := v.spec.Key + "-q" + strconv.Itoa(idx)
	ui.DynamicOn(func() string { return v.at(idx).fingerprint() }, func(string) {
		q := ui.Untrack(func() Question { return v.at(idx) })
		ui.Row().Key(key).Style(s.Width(s.Fill), s.Align(s.Start), v.gliding()).Children(func() {
			ui.Text(strconv.Itoa(idx+1)+".").Style(
				s.Width(numberWidth), s.NoShrink(true), s.FontSize(theme.FontBody), s.LineHeight(1.55),
				s.FontFeatures("tnum"), s.TextColor(s.Palette.TextMuted),
			)
			ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(theme.Space10)).Children(func() {
				prompt := q.Prompt
				if q.Multi && !strings.HasSuffix(prompt, "```") {
					prompt += v.spec.Labels.Multiple
				}
				v.text(key+"-prompt", prompt, theme.FontBody, s.Palette.Text)
				v.options(key, idx, q)
				v.feedback(key, idx, q)
			})
		})
	})
}

// needsRich 判断文字是否含代码、公式或多段内容，纯文字走轻量渲染。
func needsRich(text string) bool {
	return strings.ContainsAny(text, "`$\n") || strings.Contains(text, "**")
}

func (v *view) text(key, text string, size float32, col s.Color) {
	if v.spec.RenderRich != nil && needsRich(text) {
		v.spec.RenderRich(key, text)
		return
	}
	ui.Text(text).Key(key).Style(s.FontSize(size), s.LineHeight(1.55), s.TextColor(col), s.MinWidth(0)).Selectable()
}

func displayWidth(text string) int {
	w := 0
	for _, r := range text {
		w++
		if utf8.RuneLen(r) > 2 {
			w++
		}
	}
	return w
}

func (v *view) options(key string, idx int, q Question) {
	cols := 2
	for _, o := range q.Options {
		if displayWidth(o) > shortOption {
			cols = 1
		}
	}
	grid := ui.Box().Style(s.Width(s.Fill), s.Gap(theme.Space8))
	size := grid.Size()
	grid.Style(s.Dynamic(func() s.Attr {
		n := cols
		if w := size.Get().Width; w > 0 && w < twoColumnWidth {
			n = 1
		}
		return s.Columns(s.Repeat(n, s.Fr(1)))
	}))
	role := ui.RoleRadioGroup
	if q.Multi {
		role = ui.RoleGroup
	}
	grid.Role(role).Children(func() {
		for i, text := range q.Options {
			v.option(key+"-o"+strconv.Itoa(i), idx, i, text, q)
		}
	})
}

type optionState uint8

const (
	optionIdle optionState = iota
	optionPicked
	optionRight
	optionWrong
	optionMissed // 正确但没选
	optionRest   // 判分后未涉及的选项
)

// chosen 报告该选项是否由用户选中。
func (st optionState) chosen() bool {
	return st == optionPicked || st == optionRight || st == optionWrong
}

func (v *view) optionState(idx, option int) optionState {
	z, p := v.spec.Quiz(), v.spec.Progress()
	picked := slices.Contains(p.Picked(idx), option)
	if !z.Revealed(p, idx) || idx >= len(z.Questions) {
		if picked {
			return optionPicked
		}
		return optionIdle
	}
	q := z.Questions[idx]
	switch {
	case picked && slices.Contains(q.Answer, option):
		return optionRight
	case slices.Contains(q.Answer, option):
		return optionMissed
	case picked && q.Scored():
		return optionWrong
	case picked:
		return optionPicked
	}
	return optionRest
}

func (v *view) option(key string, idx, option int, text string, q Question) {
	state := ui.NewMemo(func() optionState { return v.optionState(idx, option) })
	revealed := func() bool { return state.Get() >= optionRight || v.spec.Quiz().Revealed(v.spec.Progress(), idx) }
	role := ui.RoleRadio
	if q.Multi {
		role = ui.RoleCheckBox
	}
	letter := Letter(option)
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:       key,
		Label:     func() string { return letter + ". " + text },
		Tone:      primitive.ToneOutline,
		Radius:    primitive.RadiusBtn,
		MinHeight: optionHeight,
		FillWidth: true,
		Padding:   s.Padding(theme.Space6, theme.Space12),
		Gap:       theme.Space8,
		Align:     s.Center,
		Justify:   s.Start,
		Role:      role,
		Selected:  func() bool { return state.Get().chosen() },
		Disabled:  func() bool { return v.locked() || revealed() },
		ExtraStyle: []s.Attr{
			s.Opacity(1),
			theme.StyleOf(v.pal, func(cur theme.Palette) s.Attr { return optionStyle(cur, state.Get()) }),
		},
		OnClick: func() {
			z, p := ui.Untrack(v.spec.Quiz), ui.Untrack(v.spec.Progress)
			v.commit(z.Pick(p, idx, option))
		},
		Children: func(primitive.InteractiveState) {
			ink := theme.ColorOf(v.pal, func(cur theme.Palette) s.Color {
				if state.Get() == optionRest {
					return cur.InkMuted
				}
				return cur.Ink
			})
			ui.Text(letter).Style(s.Width(letterWidth), s.NoShrink(true), s.FontSize(theme.FontSmall), s.TextColor(s.Palette.TextMuted))
			ui.Box().Style(s.Grow(1), s.Basis(0), s.MinWidth(0)).Children(func() {
				if v.spec.RenderRich != nil && strings.Contains(text, "$") {
					v.spec.RenderRich(key+"-text", text)
					return
				}
				attrs := []s.Attr{s.FontSize(theme.FontControl), s.LineHeight(1.45), s.TextColor(ink), s.MinWidth(0)}
				if bare, ok := codeOption(text); ok {
					ui.Text(bare).Style(append(attrs, s.Font("monospace"))...)
					return
				}
				ui.Text(text).Style(attrs...)
			})
			ui.DynamicOn(state.Get, func(st optionState) {
				icon := icons.Check
				switch st {
				case optionRight, optionMissed:
				case optionWrong:
					icon = icons.Close
				default:
					return
				}
				ui.Icon(icon).Style(s.Width(15), s.Height(15), s.NoShrink(true), s.TextColor(theme.ColorOf(v.pal, func(cur theme.Palette) s.Color {
					return verdictInk(cur, st != optionWrong)
				})))
			})
		},
	})
}

// codeOption 识别整段由反引号包裹的选项，以等宽字体显示。
func codeOption(text string) (string, bool) {
	if len(text) > 2 && text[0] == '`' && text[len(text)-1] == '`' && strings.Count(text, "`") == 2 {
		return text[1 : len(text)-1], true
	}
	return text, false
}

func optionStyle(cur theme.Palette, st optionState) s.Attr {
	paint := func(col s.Color) s.Attr {
		bg := col.Alpha(theme.Lerp(0.09, 0.16, cur.DarkMix))
		return s.Of(s.Background(bg), s.BorderColor(col.Alpha(0.75)), s.Hover(s.Background(bg), s.BorderColor(col.Alpha(0.75))))
	}
	switch st {
	case optionPicked:
		return paint(cur.Accent)
	case optionRight:
		return paint(cur.Ok)
	case optionWrong:
		return paint(cur.Danger)
	case optionMissed: // 只有用户自己选的才有底色，没选的正确项只描边
		edge := s.BorderColor(cur.Ok.Alpha(0.75))
		return s.Of(edge, s.Hover(s.Background(cur.Ink.Alpha(0)), edge))
	case optionRest:
		return s.Of(s.BorderColor(cur.LineSoft), s.Hover(s.Background(cur.Ink.Alpha(0)), s.BorderColor(cur.LineSoft)))
	}
	return s.Of(s.BorderColor(cur.Ink.Alpha(theme.Lerp(0.14, 0.22, cur.DarkMix))))
}

// verdictInk 返回对错文字与图标颜色，对比不足时靠向正文墨色。
func verdictInk(cur theme.Palette, right bool) s.Color {
	if right {
		return readable(cur, cur.Ok)
	}
	return readable(cur, cur.Danger)
}

// readable 在对比不足时把颜色逐步靠向正文墨色。
func readable(cur theme.Palette, base s.Color) s.Color {
	col := base
	for step := 1; step <= 10 && theme.ContrastRatio(col, cur.Shell) < 4.5; step++ {
		col = base.Mix(cur.Ink, float32(step)/10)
	}
	return col
}

func answerLetters(answer []int, joiner string) string {
	letters := make([]string, len(answer))
	for i, a := range answer {
		letters[i] = Letter(a)
	}
	return strings.Join(letters, joiner)
}

func (v *view) feedback(key string, idx int, q Question) {
	labels := v.spec.Labels
	revealed := func() bool { return v.spec.Quiz().Revealed(v.spec.Progress(), idx) }
	needsConfirm := func() bool {
		return q.Multi && !v.spec.Quiz().Exam && !revealed() && len(v.spec.Progress().Picked(idx)) > 0
	}
	ui.Show(needsConfirm, func() {
		ui.Row().Children(func() {
			action.Button(action.ButtonSpec{
				Key: key + "-confirm", Label: func() string { return labels.Confirm }, Tone: action.ToneOutline, Size: action.SizeMD,
				Disabled: v.locked,
				OnClick: func() {
					z, p := ui.Untrack(v.spec.Quiz), ui.Untrack(v.spec.Progress)
					v.commit(z.Confirm(p, idx))
				},
			})
		})
	})
	ui.Show(revealed, func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space4), v.rising()).Children(func() {
			right := func() bool { return v.spec.Quiz().Correct(v.spec.Progress(), idx) }
			verdict := func() string {
				switch {
				case !q.Scored():
					return labels.Unscored
				case right():
					return labels.Correct
				}
				tpl := labels.Wrong
				if partlyRight(q.Answer, v.spec.Progress().Picked(idx)) {
					tpl = labels.Partial
				}
				return strings.ReplaceAll(tpl, "{answer}", answerLetters(q.Answer, labels.Joiner))
			}
			ui.Text(verdict).Style(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.LineHeight(1.55),
				s.TextColor(theme.ColorOf(v.pal, func(cur theme.Palette) s.Color {
					if !q.Scored() {
						return cur.InkMuted
					}
					return verdictInk(cur, right())
				})))
			if q.Explain != "" {
				v.text(key+"-explain", q.Explain, theme.FontSmall, s.Palette.TextMuted)
			}
		})
	})
}

// partlyRight 报告是否只是没选全：选中的都对，但漏了至少一项。
func partlyRight(answer, picked []int) bool {
	return len(picked) > 0 && len(picked) < len(answer) &&
		!slices.ContainsFunc(picked, func(o int) bool { return !slices.Contains(answer, o) })
}

func fill(tpl string, pairs ...string) string { return strings.NewReplacer(pairs...).Replace(tpl) }

func number(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func (v *view) footer() {
	labels := v.spec.Labels
	result := func() Result { return v.spec.Quiz().Grade(v.spec.Progress()) }
	finished := func() bool { return result().Finished }
	ui.Row().Key(v.spec.Key+"-footer").Style(
		s.Width(s.Fill), s.MinHeight(theme.HeightLG), s.Gap(theme.Space10), s.Align(s.Center), s.Wrap(true), v.gliding(),
	).Children(func() {
		ui.Show(func() bool { return !finished() }, func() {
			answered := func() string {
				return fill(labels.Progress, "{n}", strconv.Itoa(result().Answered), "{count}", strconv.Itoa(len(v.spec.Quiz().Questions)))
			}
			if v.spec.Swap != nil {
				v.spec.Swap(v.spec.Key+"-answered", answered)
			} else {
				ui.Text(answered).Style(s.FontSize(theme.FontSmall), s.FontFeatures("tnum"), s.TextColor(s.Palette.TextMuted))
			}
			ui.Show(func() bool { return v.spec.Quiz().Exam }, func() {
				ui.Box().Style(s.Grow(1))
				action.Button(action.ButtonSpec{
					Key: v.spec.Key + "-submit", Label: func() string { return labels.Submit }, Tone: action.TonePrimary, Size: action.SizeMD,
					Disabled: func() bool { return v.locked() || result().Answered == 0 },
					OnClick: func() {
						next := ui.Untrack(v.spec.Progress).clone()
						next.Submitted = true
						v.commit(next)
					},
				})
			})
		})
		ui.Show(finished, func() {
			ui.Show(func() bool { return result().Count > 0 }, func() {
				ui.Text(func() string {
					res := result()
					tpl := labels.Points
					if res.Full == 100 {
						tpl = labels.Score
					}
					return fill(tpl, "{score}", number(res.Score), "{full}", number(res.Full))
				}).Style(s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold), s.FontFeatures("tnum"), s.TextColor(s.Palette.Text), v.rising())
				ui.Text(func() string {
					res := result()
					return fill(labels.Summary, "{n}", strconv.Itoa(res.Correct), "{count}", strconv.Itoa(res.Count))
				}).Style(s.FontSize(theme.FontSmall), s.FontFeatures("tnum"), s.TextColor(s.Palette.TextMuted), v.rising())
			})
			ui.Box().Style(s.Grow(1))
			action.Button(action.ButtonSpec{
				Key: v.spec.Key + "-retry", Label: func() string { return labels.Retry }, Tone: action.ToneOutline, Size: action.SizeMD,
				Disabled: v.locked, OnClick: func() { v.commit(Progress{}) },
			})
		})
	})
}
