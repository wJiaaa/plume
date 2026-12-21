// mention.go 实现输入框里的 @ 候选：识别光标前正在输入的「@查询」，用基座命令菜单列出候选，
// 方向键挑选、回车或 Tab 插入「@名字 」。核心入口为 MentionQuery 与 mentionState。
package composer

import (
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/engines/richinput"
	"plume/internal/ui/molecules/overlay"
)

// maxMentionQuery 是「@查询」最多回看的字符数，再长就不当作在写提及。
const maxMentionQuery = 24

// MentionItem 是 @ 候选列表里的一行。
type MentionItem struct {
	// Key 在列表内唯一，用作行键。
	Key string
	// Name 会被插入为「@Name 」。
	Name string
	// Description 是名字后面的一行淡色说明，可空。
	Description string
	// Icon 是单色图标；RenderAvatar 非空时不画它。
	Icon *ui.SVG
	// AvatarKey 变化时重绘头像。
	AvatarKey string
	// RenderAvatar 在 16×16 槽位里画彩色头像，可空。
	RenderAvatar func(size float32)
}

// MentionQuery 在 text 的 caret（rune 偏移）之前找正在输入的「@查询」。
// @ 前紧挨英文字母、数字或下划线时不算（例如邮箱）；查询里出现空白也不算。
func MentionQuery(text string, caret int) (start int, query string, ok bool) {
	runes := []rune(text)
	caret = min(max(caret, 0), len(runes))
	for i := caret - 1; i >= 0 && caret-i <= maxMentionQuery+1; i-- {
		r := runes[i]
		if r == '@' || r == '＠' {
			if i > 0 && isASCIIWord(runes[i-1]) {
				return 0, "", false
			}
			return i, string(runes[i+1 : caret]), true
		}
		if unicode.IsSpace(r) {
			return 0, "", false
		}
	}
	return 0, "", false
}

func isASCIIWord(r rune) bool {
	return r == '_' || r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r))
}

// mentionPop 是候选列表的状态：start/end 是光标前「@查询」的 rune 区间，sel 是高亮行。
type mentionPop struct {
	open       bool
	start, end int
	query      string
	sel        int
}

type mentionState struct {
	key          string
	source       func(query string) []MentionItem
	st           *richinput.State
	value        *ui.Signal[string]
	focus        func()
	pop          *ui.Signal[mentionPop]
	scroll       *ui.ScrollState
	gate         *overlay.PointerHoverGate
	suppressNext bool
}

func newMentionState(key string, source func(string) []MentionItem, st *richinput.State, value *ui.Signal[string], focus func()) *mentionState {
	return &mentionState{
		key:    key,
		source: source,
		st:     st,
		value:  value,
		focus:  focus,
		pop:    ui.NewSignal(mentionPop{}),
		scroll: ui.NewScrollState(),
		gate:   overlay.NewPointerHoverGate(),
	}
}

// refresh 在每次文字变化后判断光标前是不是在写「@查询」，并开关候选列表。
func (m *mentionState) refresh() {
	anchor, caret := m.st.Selection()
	if anchor != caret {
		m.close()
		return
	}
	start, query, ok := MentionQuery(m.st.PlainText(), caret)
	if !ok || len(m.source(query)) == 0 {
		m.close()
		return
	}
	if cur := m.pop.Peek(); !cur.open || cur.query != query {
		// 查询变了就回到第一行，并让键盘重新接管高亮，避免鼠标停留处抢走选择。
		m.gate.LockKeyboard()
		m.scroll.ScrollTo(0, 0)
	}
	m.pop.Set(mentionPop{open: true, start: start, end: caret, query: query})
}

func (m *mentionState) close() {
	if m.pop.Peek().open {
		m.pop.Set(mentionPop{})
	}
}

// onKey 处理列表打开时的方向键、回车、Tab 和 Esc；返回真表示按键已被消费。
func (m *mentionState) onKey(k ui.Key, mods ui.Modifiers) bool {
	pop := m.pop.Peek()
	if !pop.open {
		return false
	}
	items := m.source(pop.query)
	switch {
	case k == ui.KeyEscape:
		m.close()
		return true
	case mods != 0:
		return false
	case (k == ui.KeyUp || k == ui.KeyDown) && len(items) > 0:
		step := 1
		if k == ui.KeyUp {
			step = len(items) - 1
		}
		m.selectRow((min(pop.sel, len(items)-1)+step)%len(items), items)
		return true
	case (k == ui.KeyEnter || k == ui.KeyTab) && len(items) > 0:
		m.insert(items[min(pop.sel, len(items)-1)])
		return true
	case k == ui.KeyLeft || k == ui.KeyRight:
		m.close()
	}
	return false
}

func (m *mentionState) selectRow(idx int, items []MentionItem) {
	pop := m.pop.Peek()
	pop.sel = idx
	m.pop.Set(pop)
	m.gate.SyncExternalActive(idx)
	viewH := overlay.CommandMenuMaxHeight - overlay.CommandMenuPadY*2
	m.scroll.ScrollTo(0, overlay.CommandMenuActiveScrollY(menuItems(items), idx, false, false, "", viewH, m.scroll.Y()))
}

// insert 用「@名字 」替换光标前的「@查询」，光标落在空格之后，焦点留在输入框。
func (m *mentionState) insert(it MentionItem) {
	pop := m.pop.Peek()
	m.close()
	text := "@" + it.Name + " "
	md := m.value.Peek()
	m.st.ReplacePlainRange(pop.start, pop.end, text, pop.start+utf8.RuneCountInString(text), &md)
	m.value.Set(md)
	m.focus()
}

// build 在 anchor 上方挂常驻命令菜单；它不抢焦点，键盘仍留在输入框里。
func (m *mentionState) build(anchor ui.Element, label func() string) {
	items := ui.NewMemoFunc(func() []overlay.CommandMenuItem {
		pop := m.pop.Get()
		if !pop.open {
			return nil
		}
		return menuItems(m.source(pop.query))
	}, menuItemsEqual)
	overlay.CommandMenu(overlay.CommandMenuSpec{
		Key:          m.key,
		Open:         func() bool { return m.pop.Get().open },
		Anchor:       anchor,
		WidthMode:    overlay.WidthMatchAnchor,
		MaxHeight:    overlay.CommandMenuMaxHeight,
		Label:        label,
		Items:        items.Get,
		Query:        func() string { return m.pop.Get().query },
		Active:       func() int { return m.pop.Get().sel },
		ScrollState:  m.scroll,
		PointerGate:  m.gate,
		HandleEscape: true,
		OnClose:      m.close,
		OnHover: func(idx int) {
			if pop := m.pop.Peek(); pop.open && pop.sel != idx {
				m.gate.MarkPointerSelect(idx)
				pop.sel = idx
				m.pop.Set(pop)
			}
		},
		OnSelect: func(idx int) {
			if list := m.source(m.pop.Peek().query); idx >= 0 && idx < len(list) {
				m.insert(list[idx])
			}
		},
	})
}

func menuItems(items []MentionItem) []overlay.CommandMenuItem {
	out := make([]overlay.CommandMenuItem, len(items))
	for i, it := range items {
		out[i] = overlay.CommandMenuItem{
			Key:          it.Key,
			Prefix:       "@",
			Name:         it.Name,
			Title:        "@" + it.Name,
			Description:  it.Description,
			Icon:         it.Icon,
			AvatarKey:    it.AvatarKey,
			RenderAvatar: it.RenderAvatar,
		}
	}
	return out
}

// menuItemsEqual 只比较会改变画面的字段；回调字段无法比较，由 AvatarKey 代表头像是否变化。
func menuItemsEqual(a, b []overlay.CommandMenuItem) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := a[i], b[i]
		if x.Key != y.Key || x.Name != y.Name || x.Description != y.Description || x.Icon != y.Icon || x.AvatarKey != y.AvatarKey {
			return false
		}
	}
	return true
}
