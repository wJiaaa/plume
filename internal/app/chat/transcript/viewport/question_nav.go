// question_nav.go 负责对话列左侧历史提问波浪导航轨、提问预览卡与跨窗口跳转控制。
package viewport

import (
	"fmt"
	"sort"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

const (
	// QuestionNavLimit 为左侧提问导航轨单窗最多展示的波浪刻痕数量。
	QuestionNavLimit = 15
	// QuestionNavMinGutter 为左侧提问导航预留的最小单侧留白（Left 12 + PaddingLeft 6 + 悬停峰值 24 + 6dp 净空 = 48dp）；
	// 对称留白下净宽需满足 availW >= maxW + 2*48，不足时隐藏导航轨避免压字。
	QuestionNavMinGutter float32 = 48
)

// NavQuestion 描述单条历史人类提问在虚拟列表中的索引、回合号、展示标题与回复摘要。
type NavQuestion struct {
	ItemIdx  int
	MsgID    int
	RoundIdx int
	Text     string
	Answer   string
}

func paneUserText(cp *pane.ChatPane, m *statetranscript.ChatMessage) string {
	text := m.SpokenText()
	if cp != nil && cp.Child.UserText != nil {
		if shown := cp.Child.UserText(text); strings.TrimSpace(shown) != "" {
			return shown
		}
	}
	return text
}

// RewriteNavQuestionText 让问题导航与用户气泡显示同一段正文：宿主改写用户消息时同步改写预览。
func RewriteNavQuestionText(cp *pane.ChatPane, qs []NavQuestion, messages []*statetranscript.ChatMessage, msgs locales.Messages) {
	if cp == nil || cp.Child.UserText == nil {
		return
	}
	for i := range qs {
		for _, m := range messages {
			if m != nil && m.Id == qs[i].MsgID {
				qs[i].Text = kit.MessagePreviewFallback(paneUserText(cp, m), m.Images, m.FileRefs, msgs)
				break
			}
		}
	}
}

func truncateUTF8Runes(str string, maxRunes int) string {
	if len(str) <= maxRunes {
		return str
	}
	n := 0
	for i := range str {
		if n == maxRunes {
			return str[:i]
		}
		n++
	}
	return str
}

// CollectNavQuestionsSpec 描述从会话消息与当前窗口条目中采集历史提问列表的输入契约。
type CollectNavQuestionsSpec struct {
	LocaleMsgs     locales.Messages
	Items          []statetranscript.TranscriptItem
	Messages       []*statetranscript.ChatMessage
	ResolveSession kit.SessionRefResolver
	IsRegularUser  func(*statetranscript.ChatMessage) bool
	IsHumanUser    func(*statetranscript.ChatMessage) bool
}

// CollectNavQuestions 按回合采集所有人类提问并映射当前窗口内的列表下标（窗外项 ItemIdx 为 -1）。
func CollectNavQuestions(spec CollectNavQuestionsSpec) []NavQuestion {
	itemIdxByMsgID := make(map[int]int, len(spec.Items))
	for idx, it := range spec.Items {
		if it.Kind == statetranscript.ItemUser && it.Msg != nil && !it.Msg.Steered {
			itemIdxByMsgID[it.Msg.Id] = idx
		}
	}
	messages := spec.Messages
	var out []NavQuestion
	for roundStart, roundIdx := 0, 0; roundStart < len(messages); roundIdx++ {
		roundEnd := roundStart + 1
		for roundEnd < len(messages) && !spec.IsRegularUser(messages[roundEnd]) {
			roundEnd++
		}
		if u := messages[roundStart]; spec.IsHumanUser(u) {
			ans := ""
			for k := roundStart + 1; k < roundEnd; k++ {
				if !messages[k].Mine {
					if t := strings.TrimSpace(messages[k].Text); t != "" {
						ans = t
					}
				}
			}
			itemIdx, ok := itemIdxByMsgID[u.Id]
			if !ok {
				itemIdx = -1
			}
			out = append(out, NavQuestion{
				ItemIdx:  itemIdx,
				MsgID:    u.Id,
				RoundIdx: roundIdx,
				Text:     kit.MessagePreviewFallback(kit.ResolveReadableSpokenText(u.Text, u.DisplayText, spec.ResolveSession), u.Images, u.FileRefs, spec.LocaleMsgs),
				Answer:   truncateUTF8Runes(ans, 600),
			})
		}
		roundStart = roundEnd
	}
	return out
}

// JumpToNavQuestion 将视口跳转至目标提问行并触发外光环闪光；若目标位于窗外则先展开窗口并挂起跳转。
func JumpToNavQuestion(
	vp *statetranscript.TranscriptViewport,
	q NavQuestion,
	totalRounds int,
	roundWeights []int,
	bumpWindow func(),
) {
	vp.Returning = false
	FreezeTurnAnchorOnUserScroll(vp)
	if vp.ListEl != nil {
		vp.ListEl.HoldPlace()
	}
	if q.ItemIdx >= 0 {
		vp.PendingJumpMsgID = 0
		if vp.ListEl != nil {
			vp.ListEl.ScrollTo(q.ItemIdx, s.Start)
		}
		vp.TriggerJumpFlash(q.MsgID)
		return
	}
	if len(roundWeights) > 0 {
		vp.Window.RevealForWeights(q.RoundIdx, roundWeights)
	} else {
		vp.Window.Reveal(q.RoundIdx, totalRounds)
	}
	vp.PendingJumpMsgID = q.MsgID
	if bumpWindow != nil {
		bumpWindow()
	}
}

// QuestionWindowBounds 按中心下标计算提问导航轨最多 QuestionNavLimit 道刻痕的可见闭开区间 [start, end)。
func QuestionWindowBounds(total, center int) (start, end int) {
	size := min(QuestionNavLimit, total)
	start = max(0, min(total-size, center-size/2))
	return start, start + size
}

type qnavRangeKey struct{ start, end, total int }

// QuestionNavSnap 为提问导航轨提供当前视口快照所需的最小只读字段投影。
type QuestionNavSnap struct {
	Items        []statetranscript.TranscriptItem
	ListItems    []statetranscript.TranscriptItem
	Turns        []RowSpan
	StartRound   int
	TotalRounds  int
	RoundWeights []int
}

// QuestionNavSpec 描述左侧历史提问波浪导航轨所需的全部输入读取器与回调。
type QuestionNavSpec struct {
	App            *state.App
	View           *state.SessionView
	Pane           *pane.ChatPane
	ReadSnap       func() QuestionNavSnap
	ReadPaneW      func() float32
	ReadMaxW       func() float32
	ScrollState    *ui.ScrollState
	BumpWindow     func()
	BottomInset    func() float32
	Reduced        func() bool
	ResolveSession func(locales.Messages) kit.SessionRefResolver
	IsRegularUser  func(*statetranscript.ChatMessage) bool
	IsHumanUser    func(*statetranscript.ChatMessage) bool
}

// BuildQuestionNav 在对话列左侧净宽足够留出 >=48px 左留白时渲染最多 15 道波浪刻痕与悬停单问预览卡。
func BuildQuestionNav(spec QuestionNavSpec) {
	pal := theme.Reader()
	vp := spec.App.TranscriptViewportFor(spec.Pane, spec.View)
	readMsgs := localeMsgsReader()
	questionsMemo := ui.NewMemoFunc(func() []NavQuestion {
		sn := spec.ReadSnap()
		userCount := 0
		for _, msg := range spec.View.Messages {
			if spec.IsHumanUser(msg) {
				userCount++
				if userCount >= 2 {
					break
				}
			}
		}
		if userCount < 2 {
			return nil
		}
		msgs := readMsgs()
		qs := CollectNavQuestions(CollectNavQuestionsSpec{
			LocaleMsgs:     msgs,
			Items:          sn.Items,
			Messages:       spec.View.Messages,
			ResolveSession: spec.ResolveSession(msgs),
			IsRegularUser:  spec.IsRegularUser,
			IsHumanUser:    spec.IsHumanUser,
		})
		if len(qs) >= 2 {
			for i := range qs {
				if qs[i].ItemIdx >= 0 {
					qs[i].ItemIdx = RowOfItem(sn.Turns, qs[i].ItemIdx)
				}
			}
			RewriteNavQuestionText(spec.Pane, qs, spec.View.Messages, msgs)
			return qs
		}
		return nil
	}, nil)

	showNavMemo := ui.NewMemo(func() bool {
		return len(questionsMemo.Get()) >= 2 && spec.ReadPaneW() >= spec.ReadMaxW()+2*QuestionNavMinGutter
	})
	ui.Show(showNavMemo.Get, func() {
		buildQuestionNavRail(spec, vp, pal, readMsgs, questionsMemo)
	})
}

type qnavRailState struct {
	railHovered   *ui.Signal[bool]
	qnavHovered   *ui.Signal[int]
	qnavCenter    *ui.Signal[int]
	qnavEngaged   *ui.Signal[bool]
	qnavDismissed *ui.Signal[bool]
	qnavKeyboard  *ui.Signal[bool]
	activePosMemo *ui.Memo[int]
	rangeMemo     *ui.Memo[qnavRangeKey]
	setState      func(kb, eng, dis bool, hov, ctr int)
}

func newQnavRailState(
	spec QuestionNavSpec,
	vp *statetranscript.TranscriptViewport,
	questionsMemo *ui.Memo[[]NavQuestion],
) *qnavRailState {
	ui.OnCleanup(func() {
		vp.QnavKeyboard = false
		vp.QnavEngaged = false
		vp.QnavDismissed = false
		vp.QnavHovered = -1
	})
	st := &qnavRailState{
		railHovered:   ui.NewSignal(false),
		qnavHovered:   ui.NewSignal(-1),
		qnavCenter:    ui.NewSignal(vp.QnavCenter),
		qnavEngaged:   ui.NewSignal(vp.QnavEngaged),
		qnavDismissed: ui.NewSignal(vp.QnavDismissed),
		qnavKeyboard:  ui.NewSignal(vp.QnavKeyboard),
	}
	st.setState = func(kb, eng, dis bool, hov, ctr int) {
		vp.QnavKeyboard = kb
		vp.QnavEngaged = eng
		vp.QnavDismissed = dis
		vp.QnavHovered = hov
		vp.QnavCenter = ctr
		st.qnavKeyboard.Set(kb)
		st.qnavEngaged.Set(eng)
		st.qnavDismissed.Set(dis)
		st.qnavHovered.Set(hov)
		st.qnavCenter.Set(ctr)
	}
	st.activePosMemo = ui.NewMemo(func() int {
		qs := questionsMemo.Get()
		sn := spec.ReadSnap()
		_ = spec.ScrollState.Y()
		if len(qs) == 0 {
			return 0
		}
		firstVis := 0
		if vp.ListEl != nil {
			firstVis, _ = vp.ListEl.Visible()
		}
		listItems := sn.ListItems
		if len(listItems) == 0 {
			listItems = sn.Items
		}
		visRound := FirstVisibleRound(listItems, firstVis)
		if visRound < 0 {
			visRound = sn.StartRound
		}
		pos := sort.Search(len(qs), func(i int) bool { return qs[i].RoundIdx > visRound }) - 1
		if pos < 0 {
			pos = 0
		}
		return pos
	})
	ui.Watch(func() [2]int {
		return [2]int{len(questionsMemo.Get()), st.activePosMemo.Get()}
	}, func(v, _ [2]int) {
		vp.QnavLastCount = v[0]
		if !st.qnavEngaged.Peek() {
			vp.QnavCenter = v[1]
			st.qnavCenter.Set(v[1])
		}
	})
	st.rangeMemo = ui.NewMemo(func() qnavRangeKey {
		qs := questionsMemo.Get()
		start, end := QuestionWindowBounds(len(qs), st.qnavCenter.Get())
		return qnavRangeKey{start: start, end: end, total: len(qs)}
	})
	return st
}

func buildQuestionNavRail(
	spec QuestionNavSpec,
	vp *statetranscript.TranscriptViewport,
	pal ui.Reader[theme.Palette],
	readMsgs func() locales.Messages,
	questionsMemo *ui.Memo[[]NavQuestion],
) {
	cp := spec.Pane
	st := newQnavRailState(spec, vp, questionsMemo)

	nav := ui.Box().Key(paneScopedKey(cp, "question-nav-rail")).Style(
		s.Position(s.Absolute),
		s.Top(12),
		s.Bottom(func() s.Length { return s.Px(spec.BottomInset()) }),
		s.Left(12),
		s.Width(28),
		s.Justify(s.Center),
		s.ZIndex(20),
	).PassThrough(true).Role(ui.RoleGroup).Label(func() string { return readMsgs().ChatQuestionNavLabel() })

	nav.Children(func() {
		var rail ui.Element
		railVis := func() bool {
			return st.railHovered.Get() || (st.qnavKeyboard.Get() && rail.Valid() && rail.FocusWithin())
		}
		// 宽度不足已由外层 showNavMemo 卸载隐藏，挂载态下刻痕默认常驻可见，仅翻页箭头与预览卡按悬停/聚焦展开。
		rail = ui.Column().Key(paneScopedKey(cp, "qnav-rail")).Style(
			s.Width(s.Fill), s.Align(s.Start),
		).OnHover(func(in bool) {
			st.railHovered.Set(in)
			if !in && !(st.qnavKeyboard.Peek() && rail.FocusWithin()) {
				st.setState(false, false, false, -1, st.qnavCenter.Peek())
			}
		})

		jumpKey := func(delta int) {
			qs := ui.Untrack(questionsMemo.Get)
			if len(qs) == 0 {
				return
			}
			sn := ui.Untrack(spec.ReadSnap)
			next := min(len(qs)-1, max(0, st.qnavHovered.Peek())+1)
			if delta < 0 {
				next = max(0, max(st.qnavHovered.Peek(), st.qnavCenter.Peek())-1)
			}
			st.setState(true, true, false, next, next)
			JumpToNavQuestion(vp, qs[next], sn.TotalRounds, sn.RoundWeights, spec.BumpWindow)
		}
		rail.OnShortcut(0, ui.KeyUp, func() { jumpKey(-1) }).OnShortcut(0, ui.KeyDown, func() { jumpKey(+1) })

		rail.Children(func() {
			ui.Show(func() bool { return st.rangeMemo.Get().start > 0 && railVis() }, func() {
				buildQuestionNavStepBtn(cp, vp, pal, st, "qnav-prev-win", icons.ChevronUp, func() string { return readMsgs().ChatQuestionNavEarlier() }, -3)
			})
			buildQuestionNavMarks(spec, vp, pal, readMsgs, questionsMemo, st)
			ui.Show(func() bool {
				rk := st.rangeMemo.Get()
				return rk.end < rk.total && railVis()
			}, func() {
				buildQuestionNavStepBtn(cp, vp, pal, st, "qnav-next-win", icons.ChevronDown, func() string { return readMsgs().ChatQuestionNavLater() }, +3)
			})
			buildQuestionNavPreview(cp, pal, spec.ReadPaneW, questionsMemo, st)
		})
	})
}

func buildQuestionNavStepBtn(
	cp *pane.ChatPane,
	vp *statetranscript.TranscriptViewport,
	pal ui.Reader[theme.Palette],
	st *qnavRailState,
	key string,
	icon *ui.SVG,
	labelFn func() string,
	delta int,
) {
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:     paneScopedKey(cp, key),
		Label:   labelFn,
		Tone:    primitive.ToneBare,
		Width:   28,
		Height:  14,
		Padding: s.Padding(0, 0, 0, 6),
		Justify: s.Start,
		OnClick: func() {
			rk := st.rangeMemo.Peek()
			next := min(rk.total-1, max(0, st.qnavCenter.Peek()+delta))
			vp.QnavEngaged = true
			vp.QnavCenter = next
			st.qnavEngaged.Set(true)
			st.qnavCenter.Set(next)
		},
		Children: func(_ primitive.InteractiveState) {
			ui.Icon(icon).Style(s.Width(10), s.Height(10), s.TextColor(palFaint(pal)))
		},
	})
}

func buildQuestionNavMarks(
	spec QuestionNavSpec,
	vp *statetranscript.TranscriptViewport,
	pal ui.Reader[theme.Palette],
	readMsgs func() locales.Messages,
	questionsMemo *ui.Memo[[]NavQuestion],
	st *qnavRailState,
) {
	cp := spec.Pane
	ui.DynamicOn(st.rangeMemo.Get, func(rk qnavRangeKey) {
		qs := ui.Untrack(questionsMemo.Get)
		for slot := 0; slot < rk.end-rk.start && rk.start+slot < len(qs); slot++ {
			at := rk.start + slot
			q := qs[at]
			barW := theme.AnimateToOrJump(func() float32 {
				hov := st.qnavHovered.Get()
				if hov >= 0 {
					if d := max(at-hov, hov-at); d < 4 {
						return float32(24 - d*5)
					}
				} else if at == st.activePosMemo.Get() {
					return 12
				}
				return 6
			}, ui.Animation{Duration: 150 * time.Millisecond, Ease: anim.EasePlumeOut}, func() bool {
				return spec.Reduced() || st.qnavDismissed.Get()
			})
			primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key:     paneScopedKey(cp, fmt.Sprintf("qnav-mark-%d", q.MsgID)),
				Label:   func() string { return readMsgs().ChatQuestionNavJump(at+1, q.Text) },
				Tone:    primitive.ToneBare,
				Width:   28,
				Height:  12,
				Padding: s.Padding(0, 0, 0, 6),
				Justify: s.Start,
				OnHover: func(in bool) {
					if !in {
						return
					}
					dis := st.qnavDismissed.Peek()
					if at != st.qnavHovered.Peek() {
						dis = false
					}
					st.setState(false, true, dis, at, st.qnavCenter.Peek())
				},
				OnClick: func() {
					sn := ui.Untrack(spec.ReadSnap)
					curQs := ui.Untrack(questionsMemo.Get)
					targetQ := q
					if at < len(curQs) {
						targetQ = curQs[at]
					}
					st.setState(false, true, true, st.qnavHovered.Peek(), st.qnavCenter.Peek())
					JumpToNavQuestion(vp, targetQ, sn.TotalRounds, sn.RoundWeights, spec.BumpWindow)
				},
				Children: func(_ primitive.InteractiveState) {
					ui.Box().Key(paneScopedKey(cp, fmt.Sprintf("qnav-bar-%d", q.MsgID))).Style(
						s.Height(2), s.Radius(1), s.NoShrink(true),
						s.Width(func() s.Length { return s.Px(barW.Get()) }),
						s.Background(func() s.Color {
							cur := pal.Get()
							if st.qnavHovered.Get() == at {
								return cur.Ink
							}
							if at == st.activePosMemo.Get() {
								return cur.InkMuted
							}
							return cur.InkFaint.Alpha(0.40)
						}),
					)
				},
			})
		}
	})
}

func buildQuestionNavPreview(
	cp *pane.ChatPane,
	pal ui.Reader[theme.Palette],
	readPaneW func() float32,
	questionsMemo *ui.Memo[[]NavQuestion],
	st *qnavRailState,
) {
	type qnavPrev struct {
		ok      bool
		text    string
		excerpt string
		topY    float32
		cardW   float32
	}
	previewMemo := ui.NewMemo(func() qnavPrev {
		rk := st.rangeMemo.Get()
		hov := st.qnavHovered.Get()
		qs := questionsMemo.Get()
		if st.qnavDismissed.Get() || hov < rk.start || hov >= rk.end || hov >= len(qs) {
			return qnavPrev{}
		}
		pq := qs[hov]
		slot := hov - rk.start
		topY := max(float32(-24), min(float32((rk.end-rk.start)*12-80), float32(slot*12-24)))
		cardW := min(float32(320), max(float32(180), readPaneW()-60))
		return qnavPrev{
			ok:      true,
			text:    pq.Text,
			excerpt: markdownExcerpt(pq.Answer),
			topY:    topY,
			cardW:   cardW,
		}
	})
	ui.Show(func() bool { return previewMemo.Get().ok }, func() {
		card := theme.ApplyMotion(ui.Column().Key(paneScopedKey(cp, "qnav-preview")).Style(
			s.Position(s.Absolute), s.Left(36), s.Padding(12), s.Gap(4), s.BorderWidth(1), s.ZIndex(30),
			s.Top(func() s.Length { return s.Offset(previewMemo.Get().topY) }),
			s.Width(func() s.Length { return s.Px(previewMemo.Get().cardW) }),
			theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
				return s.Of(s.Radius(cur.RCard), s.Background(cur.Float), s.BorderColor(cur.Line), theme.DialogShadowAttr(cur.DarkMix))
			}),
		), motion.PopoverSpec()).IgnoreInput(true)
		card.Children(func() {
			ui.Text(func() string { return previewMemo.Get().text }).Style(
				s.FontSize(13.5),
				s.FontWeight(theme.WeightMedium),
				s.LineHeight(1.45),
				s.TextColor(s.Palette.Text),
				s.MaxLines(2),
			)
			ui.Show(func() bool { return previewMemo.Get().excerpt != "" }, func() {
				ui.Text(func() string { return previewMemo.Get().excerpt }).Style(
					s.FontSize(13), s.LineHeight(1.5), s.TextColor(s.Palette.TextMuted), s.MaxLines(3),
				)
			})
		})
	})
}

func markdownExcerpt(src string) string {
	if src == "" {
		return ""
	}
	var out []string
	inFence := false
	for _, rawLine := range strings.Split(src, "\n") {
		line := strings.TrimSpace(rawLine)
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			inFence = !inFence
			continue
		}
		if line == "" || inFence {
			continue
		}
		if strings.HasPrefix(line, "|") {
			if strings.Trim(line, "|:- \t") == "" {
				continue
			}
			line = strings.Join(strings.Fields(strings.ReplaceAll(line, "|", " ")), " ")
		}
		for strings.HasPrefix(line, "#") || strings.HasPrefix(line, ">") {
			line = strings.TrimSpace(line[1:])
		}
		for _, prefix := range []string{"- [ ] ", "- [x] ", "- [X] ", "- ", "* ", "+ "} {
			if strings.HasPrefix(line, prefix) {
				line = strings.TrimSpace(line[len(prefix):])
				break
			}
		}
		if line = strings.TrimSpace(strings.NewReplacer("**", "", "__", "", "~~", "", "`", "").Replace(line)); line != "" {
			out = append(out, line)
			if len(out) >= 4 {
				break
			}
		}
	}
	return strings.Join(out, " ")
}
