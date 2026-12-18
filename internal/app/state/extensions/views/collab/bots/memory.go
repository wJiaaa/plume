// memory.go 渲染配置页的「记忆」区：一个开关决定它记不记，下面一行一条列出它记住的事，可修改、删除和手动添加。
// 记忆存在插件里、只属于这个智能体，经 bots.memory.* 读写；配置页第一次显示时才读取。
package bots

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

// maxMemoryRunes 与插件里单条记忆的上限一致，输入框不让写得更长。
const maxMemoryRunes = 500

// noEdit 表示没有正在修改的记忆。
const noEdit = -1

const (
	memoryAdd    = "add"
	memoryEdit   = "edit"
	memoryDelete = "delete"
)

type memoryRow struct {
	Index int
	Text  string
}

// memoryState 对应 bots.memory.* 的返回值。
type memoryState struct {
	Enabled bool     `json:"enabled"`
	Entries []string `json:"entries"`
}

// memoryArgs 是 bots.memory.set 的请求体；Index 与 Old 一起指定要改或删的那一条。
type memoryArgs struct {
	ID    string `json:"id"`
	Op    string `json:"op"`
	Index int    `json:"index"`
	Old   string `json:"old,omitempty"`
	Text  string `json:"text,omitempty"`
}

type memorySection struct {
	p     *pageCtrl
	botID string

	entries               *ui.Signal[[]string]
	enabled, loaded, busy *ui.Signal[bool]
	adding                *ui.Signal[bool]
	errText, draft        *ui.Signal[string]
	// editing 是正在修改的那一条的序号，noEdit 表示没有。
	editing *ui.Signal[int]

	seq      uint64
	disposed bool
}

func newMemorySection(p *pageCtrl, botID string) *memorySection {
	return &memorySection{
		p:       p,
		botID:   botID,
		entries: ui.NewSignalFunc[[]string](nil, slices.Equal),
		enabled: ui.NewSignal(true),
		loaded:  ui.NewSignal(false),
		busy:    ui.NewSignal(false),
		adding:  ui.NewSignal(false),
		errText: ui.NewSignal(""),
		draft:   ui.NewSignal(""),
		editing: ui.NewSignal(noEdit),
	}
}

// load 读取记忆；op 非空时先执行这次增删改。结果回来时整体替换显示状态，更晚发起的操作会盖掉较早的结果。
func (m *memorySection) run(op string, args memoryArgs, after func()) {
	if m.disposed {
		return
	}
	m.seq++
	seq := m.seq
	method := rpcMemory
	if op != "" {
		m.busy.Set(true)
		method = rpcMemorySet
	}
	args.ID, args.Op = m.botID, op
	callRPC(m.p.ws.rpcView(), method, args, func(raw json.RawMessage, err error) {
		if m.disposed || seq != m.seq {
			return
		}
		m.busy.Set(false)
		var st memoryState
		if err == nil {
			err = decodeResult(raw, &st)
		}
		if err != nil {
			m.errText.Set(locales.BotsMemoryFailed(err.Error()))
			return
		}
		m.errText.Set("")
		m.loaded.Set(true)
		m.enabled.Set(st.Enabled)
		m.entries.Set(st.Entries)
		if after != nil {
			after()
		}
	})
}

// setEnabled 打开或关掉它的记忆，立即生效；失败时开关退回原位。
func (m *memorySection) setEnabled(on bool) {
	if m.disposed {
		return
	}
	off := !on
	m.busy.Set(true)
	callRPC(m.p.ws.rpcView(), rpcUpdate, botPatch{ID: m.botID, MemoryOff: &off}, func(_ json.RawMessage, err error) {
		if m.disposed {
			return
		}
		m.busy.Set(false)
		if err != nil {
			m.enabled.Set(!on)
			m.errText.Set(locales.BotsMemoryFailed(err.Error()))
			return
		}
		m.cancel()
		m.run("", memoryArgs{}, nil)
	})
}

func (m *memorySection) rows() []memoryRow {
	entries := m.entries.Get()
	out := make([]memoryRow, len(entries))
	for i, e := range entries {
		out[i] = memoryRow{Index: i, Text: e}
	}
	return out
}

func (m *memorySection) startEdit(row memoryRow) {
	m.adding.Set(false)
	m.draft.Set(row.Text)
	m.editing.Set(row.Index)
}

func (m *memorySection) startAdd() {
	m.editing.Set(noEdit)
	m.draft.Set("")
	m.adding.Set(true)
}

func (m *memorySection) cancel() {
	m.editing.Set(noEdit)
	m.adding.Set(false)
	m.draft.Set("")
}

// commit 保存正在编辑的内容：清空等于删除，没改动直接收起。
func (m *memorySection) commit() {
	text := strings.TrimSpace(m.draft.Peek())
	if m.adding.Peek() {
		if text == "" {
			m.cancel()
			return
		}
		m.run(memoryAdd, memoryArgs{Text: text}, m.cancel)
		return
	}
	idx := m.editing.Peek()
	entries := m.entries.Peek()
	if idx < 0 || idx >= len(entries) {
		m.cancel()
		return
	}
	switch old := entries[idx]; {
	case text == old:
		m.cancel()
	case text == "":
		m.run(memoryDelete, memoryArgs{Index: idx, Old: old}, m.cancel)
	default:
		m.run(memoryEdit, memoryArgs{Index: idx, Old: old, Text: text}, m.cancel)
	}
}

func (m *memorySection) build() {
	r := theme.Reader()
	ws := m.p.ws
	c := ui.Current()
	ui.OnCleanup(func() { m.disposed = true })
	// 配置页和对话同时挂载，切到配置页时才读取，之后每次切回来都刷新一次（它可能在对话里新记了几条）。
	ui.Watch(ws.tab.Get, func(tab, prev int) {
		if tab != tabConfig || (prev == tabConfig && m.loaded.Peek()) {
			return
		}
		load := func() { m.run("", memoryArgs{}, nil) }
		if c != nil {
			c.Post(load)
		} else {
			load()
		}
	})
	editable := func() bool { return m.enabled.Get() && !m.busy.Get() }
	ui.Column().Key("bots-mem-"+m.botID).Style(s.Width(s.Fill), s.Gap(theme.Space8)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space12), s.Align(s.Center)).Children(func() {
			ui.Text(locales.BotsMemoryTitle).Style(
				s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.Grow(1), s.MinWidth(0), s.SingleLine(true),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
			)
			ui.Show(func() bool { return m.enabled.Get() && len(m.entries.Get()) > 0 }, func() {
				ui.Text(func() string { return locales.BotsMemoryCount(len(m.entries.Get())) }).Style(
					s.FontSize(theme.FontCaption), s.NoShrink(true), s.FontFeatures("tnum"),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
				)
			})
			ui.DynamicOn(func() bool { return m.loaded.Get() && !m.busy.Get() }, func(ready bool) {
				form.SwitchDisabled("bots-mem-switch-"+m.botID, locales.BotsMemoryToggle, m.enabled, !ready, m.setEnabled)
			})
		})
		ui.DynamicOn(m.enabled.Get, func(on bool) {
			if !on {
				sectionNote(r, func() string {
					if n := len(m.entries.Get()); n > 0 {
						return locales.BotsMemoryOffKept(n)
					}
					return locales.BotsMemoryOff()
				}, false)
				return
			}
			sectionNote(r, locales.BotsMemoryHint, false)
			m.buildList(r, editable)
		})
		ui.Show(func() bool { return m.errText.Get() != "" }, func() {
			ui.Text(m.errText).Style(
				s.FontSize(theme.FontCaption), s.Width(s.Fill),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger })),
			)
		})
	})
}

// buildList 渲染记忆列表与「添加记忆」按钮，只在记忆开着时显示。
func (m *memorySection) buildList(r ui.Reader[theme.Palette], editable func() bool) {
	ui.Column().Key("bots-mem-list-"+m.botID).Style(
		s.Width(s.Fill), s.Padding(theme.Space4), s.BorderWidth(1),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RBtn), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
		}),
	).Children(func() {
		ui.Show(func() bool { return m.loaded.Get() && len(m.entries.Get()) == 0 && !m.adding.Get() }, func() {
			ui.Text(locales.BotsMemoryEmpty).Style(
				s.Padding(theme.Space8), s.FontSize(theme.FontControl),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
			)
		})
		ui.For(m.rows, func(row memoryRow) string { return strconv.Itoa(row.Index) + "\x00" + row.Text }, func(row memoryRow) {
			m.buildRow(r, row, editable)
		})
		ui.Show(m.adding.Get, func() { m.buildEditor(r, "bots-mem-add-"+m.botID) })
	})
	action.Button(action.ButtonSpec{
		Key:      "bots-mem-addbtn-" + m.botID,
		Label:    locales.BotsMemoryAdd,
		Icon:     icons.Plus,
		Tone:     action.ToneOutline,
		Size:     action.SizeSM,
		Disabled: func() bool { return !editable() || m.adding.Get() },
		OnClick:  m.startAdd,
	})
}

func (m *memorySection) buildRow(r ui.Reader[theme.Palette], row memoryRow, editable func() bool) {
	key := "bots-mem-row-" + m.botID + "-" + strconv.Itoa(row.Index)
	ui.DynamicOn(func() bool { return m.editing.Get() == row.Index }, func(editing bool) {
		if editing {
			m.buildEditor(r, key+"-edit")
			return
		}
		hovered := ui.NewSignal(false)
		ui.Row().Key(key).Style(
			s.Width(s.Fill), s.Padding(theme.Space6, theme.Space8), s.Gap(theme.Space8), s.Align(s.Start),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(s.Radius(cur.RBtn), s.Hover(s.Background(cur.CardHover)))
			}),
		).Children(func() {
			ui.Text(row.Text).Style(
				s.Grow(1), s.MinWidth(0), s.FontSize(theme.FontControl), s.LineHeight(1.5), s.Padding(2, 0),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
			)
			ui.Row().Key(key+"-acts").Style(
				s.Gap(2), s.Align(s.Center), s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					if hovered.Get() {
						return s.Opacity(1)
					}
					return s.Of(s.Opacity(0), s.FocusWithin(s.Opacity(1)))
				}),
			).Children(func() {
				action.IconButton(action.IconSpec{
					Key: key + "-edit-btn", Icon: icons.Pencil, Label: locales.BotsMemoryEdit, Size: 24, IconSize: 13,
					Disabled: func() bool { return !editable() },
					OnClick:  func() { m.startEdit(row) },
				})
				action.IconButton(action.IconSpec{
					Key: key + "-del-btn", Icon: icons.Trash2, Label: locales.CommonDelete, Size: 24, IconSize: 13,
					Tone:     action.IconToneDangerHover,
					Disabled: func() bool { return !editable() },
					OnClick: func() {
						m.run(memoryDelete, memoryArgs{Index: row.Index, Old: row.Text}, nil)
					},
				})
			})
		}).OnHover(hovered.Set)
	})
}

// buildEditor 渲染修改或新增用的输入框：回车保存，Esc 放弃，失去焦点也保存。
func (m *memorySection) buildEditor(r ui.Reader[theme.Palette], key string) {
	ui.Box().Key(key).Style(
		s.Width(s.Fill), s.Padding(theme.Space6, theme.Space8), s.BorderWidth(1),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(
				s.Radius(cur.RBtn), s.Background(cur.Input), s.BorderColor(cur.Accent.Alpha(0.55)),
				theme.HoverWithAttr(motion.FieldFocusSpec(), cur.Animating),
			)
		}),
	).Children(func() {
		area := ui.TextAreaBase(m.draft).
			Lines(1, 6).
			MaxLength(maxMemoryRunes).
			Placeholder(locales.BotsMemoryPlaceholder).
			OnTextKey(func(k ui.TextKey) bool {
				switch {
				case k.Key == ui.KeyEscape && k.Mods == 0:
					m.cancel()
					return true
				case k.Key == ui.KeyEnter:
					// 记忆一条一行，换行会被压平，所以 Shift+回车也不换行。
					if k.Mods == 0 {
						m.commit()
					}
					return true
				}
				return false
			})
		area.Key(key+"-in").
			Label(locales.BotsMemoryTitle).
			Style(
				s.Width(s.Fill), s.MinHeight(0), s.FontSize(theme.FontControl), s.LineHeight(1.5),
				s.PlaceholderColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
			).
			ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
		area.OnFocus(func(focused bool) {
			if !focused && (m.adding.Peek() || m.editing.Peek() != noEdit) && !m.busy.Peek() {
				m.commit()
			}
		})
		if c := ui.Current(); c != nil {
			c.Post(func() {
				if !m.disposed && area.Valid() {
					area.Focus()
				}
			})
		}
	})
}

// sectionHeader 渲染配置页一节的标题行，右侧可带一段淡色说明（为空时不占位）。
func sectionHeader(r ui.Reader[theme.Palette], title, aside func() string) {
	ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space12), s.Align(s.Center)).Children(func() {
		ui.Text(title).Style(
			s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.Grow(1), s.MinWidth(0), s.SingleLine(true),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
		)
		ui.Text(aside).Style(
			s.FontSize(theme.FontCaption), s.NoShrink(true), s.FontFeatures("tnum"),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
		)
	})
}

// sectionNote 渲染一行说明；warn 为真时用提醒色。
func sectionNote(r ui.Reader[theme.Palette], text func() string, warn bool) {
	ui.Text(text).Style(
		s.FontSize(theme.FontCaption), s.LineHeight(1.5),
		s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color {
			if warn {
				return cur.Warning
			}
			return cur.InkFaint
		})),
	)
}
