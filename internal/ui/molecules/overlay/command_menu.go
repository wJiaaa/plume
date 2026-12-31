// command_menu.go 提供面向 /、@、$ 等前缀补全的 L2 极简原生命令菜单分子组件（零业务与 *app 依赖）。
// 核心入口为 CommandMenu 与 CommandMenuActiveScrollY：外层 Popover 与 NativeScroll 常驻挂载，
// 列表通过 ui.ForStore 稳定键原地更新行内容，悬停与键盘切项仅更新响应式 Active，零重建、零弹顶。
package overlay

import (
	"cmp"
	"slices"
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// 命令菜单布局常量：统一 34px 极简单行密度，上下 4px 轻盈边距与左右通栏贴边，最多展示约 8 条后平滑滚动。
const (
	CommandMenuMaxWidth     float32 = 580
	CommandMenuDefaultWidth float32 = 540
	CommandMenuMaxHeight    float32 = 280 // 8 * 34 + 2 * 4
	CommandMenuSingleRowH   float32 = 34
	CommandMenuPadY         float32 = 4 // 列表顶部与底部轻盈呼吸边距

	commandMenuRowPadX        float32 = 14 // 通栏行水平内边距（左右 0 缩进、无圆角套盒）
	commandMenuRowScrollPadR  float32 = 20
	commandMenuRowGap         float32 = 9
	commandMenuIconSlot       float32 = 16
	commandMenuIconSize       float32 = 15
	commandMenuNameMaxWithSub float32 = 240
)

// CommandMenuItem 描述命令菜单中的单条候选项（支持 `/` 命令、`@` 引用与 `$` 技能统一投影）。
type CommandMenuItem struct {
	Key          string
	Prefix       string // 例如 "/" 或 "$"；无前缀留空
	Name         string // 例如 "plan"、"git:commit" 或 "main.go"
	Title        string // 完整无障碍标签，例如 "/plan"
	Description  string
	Source       string             // 右对齐淡雅来源标签（内置命令留空）
	Icon         *ui.SVG            // 16×16 槽位内线性/微色图标
	IconColor    func() s.Color     // 可选图标语义微色读取器（nil 或返回零色时跟随中性图标色，零重建响应主题切换）
	AvatarKey    string             // 稳定彩绘头像内容键（变更时触发头像槽更新）
	RenderAvatar func(size float32) // 可选 16×16 彩绘头像槽位渲染器（非空时跳过单色 Icon 渲染并保留原彩）
}

// CommandMenuSpec 描述命令菜单浮层的定位、响应式数据源与交互回调。
// 所有可变数据源统一使用单入口读取函数，实现外层 Popover 常驻零重建；
// Active 为 nil 表示无选中，返回 0 明确选中首行。
type CommandMenuSpec struct {
	Key                  string
	Open                 func() bool
	Anchor               ui.Element
	Column               ui.Element
	WidthMode            WidthMode
	Width                float32
	MinWidth             float32
	MaxWidth             float32
	MaxHeight            float32
	Label                func() string // 可选无障碍标签读取器（支持语言切换原地零重建更新）
	Query                func() string
	EmptyText            func() string
	Items                func() []CommandMenuItem
	Active               func() int // 活动行索引读取器（nil 表示无选中；0 为有效首行）
	ScrollState          *ui.ScrollState
	PointerGate          *PointerHoverGate // 可选持久键鼠防抢焦门控；未传时由组件挂载作用域自动创建
	DisableDefaultEscape bool              // 为 true 时跳过默认 Esc 拦截，交由关联输入框/IME 处理
	OnEscape             func() bool       // 可选自定义 Esc 拦截钩子，返回 true 阻止默认关闭
	OnClose              func()
	OnCard               func(ui.Element)
	OnHover              func(idx int)
	OnSelect             func(idx int)
}

// CommandMenuActiveScrollY 按统一 34px 单行行高计算使 active 项完整落入视口的纵向滚动偏移。
func CommandMenuActiveScrollY(itemCount, active int, viewH, curY float32) float32 {
	curY = max(float32(0), curY)
	if itemCount <= 0 || active < 0 || active >= itemCount || viewH <= 0 {
		return curY
	}
	top := float32(active) * CommandMenuSingleRowH
	bot := top + CommandMenuSingleRowH
	if top < curY {
		return top
	}
	if bot > curY+viewH {
		return max(float32(0), bot-viewH)
	}
	return curY
}

// CommandMenu 渲染锚定于输入框上方的极简命令补全菜单（采用 MotionCrisp 极速动效预设，零重建响应主题与切项）。
func CommandMenu(spec CommandMenuSpec) {
	if spec.Open != nil {
		openFn := spec.Open
		spec.Open = nil
		PopoverHost(openFn, func() {
			renderCommandMenu(spec)
		})
		return
	}
	renderCommandMenu(spec)
}

func renderCommandMenu(spec CommandMenuSpec) {
	r := theme.Reader()
	gate := spec.PointerGate
	if gate == nil {
		gate = NewPointerHoverGate()
	}
	scrollState := spec.ScrollState
	if scrollState == nil {
		scrollState = ui.NewScrollState()
	}
	widthMode, width := spec.WidthMode, spec.Width
	if widthMode == WidthAuto {
		if width > 0 {
			widthMode = WidthFixed
		} else {
			widthMode = WidthMatchAnchor
			width = CommandMenuDefaultWidth
		}
	}
	maxH := cmp.Or(spec.MaxHeight, CommandMenuMaxHeight)
	cardChromeAttr := theme.StyleOf(r, func(cur theme.Palette) s.Attr {
		// 极细低对比度单层柔和外边框 + 极轻微阴影，去除厚重卡片感与盒套盒层次。
		borderCol := cur.Ink.Alpha(theme.Lerp(0.065, 0.085, cur.DarkMix))
		return s.Of(
			s.BorderWidth(1),
			s.BorderColor(borderCol),
			s.Shadow(
				s.BoxShadow{Y: 2, Blur: 10, Spread: -3, Color: s.RGBA(0, 0, 0, theme.Lerp(0.045, 0.22, cur.DarkMix))},
				s.BoxShadow{Y: 1, Blur: 3, Color: s.RGBA(0, 0, 0, theme.Lerp(0.025, 0.10, cur.DarkMix))},
			),
		)
	})

	Popover(PopoverSpec{
		Key:                  spec.Key,
		Anchor:               spec.Anchor,
		Column:               spec.Column,
		Placement:            PlacementTop,
		Align:                AlignStart,
		Surface:              SurfacePanel,
		WidthMode:            widthMode,
		Width:                width,
		MinWidth:             spec.MinWidth,
		MaxWidth:             spec.MaxWidth,
		MaxHeight:            maxH,
		Role:                 ui.RoleMenu,
		Label:                spec.Label,
		MotionPreset:         MotionCrisp,
		ScrollState:          scrollState,
		DisableDefaultEscape: spec.DisableDefaultEscape,
		OnEscape:             spec.OnEscape,
		CustomChrome:         true,
		OnClose:              spec.OnClose,
		OnCard: func(card ui.Element) {
			card.Style(cardChromeAttr)
			card.OnPointerMove(func(lx, ly float32) { gate.ObserveMove(card, lx, ly) })
			if spec.OnCard != nil {
				spec.OnCard(card)
			}
		},
		Body: func(ui.Element) {
			renderCommandMenuBodyHost(r, spec, gate, scrollState)
		},
	})
}

// commandMenuRowKey 以结构体对 (base, occ) 作为 ForStore 键，避免 "x"+"x"+"x#1" 等键名拼接碰撞。
type commandMenuRowKey struct {
	base string
	occ  int
}

// elementKey 使用长度前缀无歧义编码为 Element.Key，确保任意含 '#' 或 ':' 的基键永不冲突。
func (k commandMenuRowKey) elementKey() string {
	return strconv.Itoa(len(k.base)) + ":" + k.base + "#" + strconv.Itoa(k.occ)
}

type commandMenuRow struct {
	rowKey commandMenuRowKey
	idx    int
	item   CommandMenuItem
}

// Equal 按内容语义逐字段比对两条命令菜单候选项（IconColor 经 Untrack 采样，避免 Memo 建立多余订阅）。
func (a CommandMenuItem) Equal(b CommandMenuItem) bool {
	if a.Key != b.Key || a.Prefix != b.Prefix || a.Name != b.Name ||
		a.Title != b.Title || a.Description != b.Description || a.Source != b.Source ||
		a.Icon != b.Icon || a.AvatarKey != b.AvatarKey ||
		(a.RenderAvatar == nil) != (b.RenderAvatar == nil) ||
		(a.IconColor == nil) != (b.IconColor == nil) {
		return false
	}
	if a.IconColor != nil && ui.Untrack(a.IconColor) != ui.Untrack(b.IconColor) {
		return false
	}
	return true
}

// EqualCommandMenuItems 按展示顺序比较候选项，供补全和提及菜单共享。
func EqualCommandMenuItems(a, b []CommandMenuItem) bool {
	return slices.EqualFunc(a, b, CommandMenuItem.Equal)
}

func (a commandMenuRow) Equal(b commandMenuRow) bool {
	return a.rowKey == b.rowKey && a.idx == b.idx && a.item.Equal(b.item)
}

func commandMenuRowsEqual(a, b []commandMenuRow) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !a[i].Equal(b[i]) {
			return false
		}
	}
	return true
}

func renderCommandMenuBodyHost(r ui.Reader[theme.Palette], spec CommandMenuSpec, gate *PointerHoverGate, scrollState *ui.ScrollState) {
	overflowing := ui.NewMemo(func() bool { return scrollState.MaxY() > 0.5 })
	readQuery := func() string {
		if spec.Query != nil {
			return spec.Query()
		}
		return ""
	}
	readEmpty := func() string {
		if spec.EmptyText != nil {
			return spec.EmptyText()
		}
		return ""
	}
	rowsMemo := ui.NewMemoFunc(func() []commandMenuRow {
		if spec.Items == nil {
			return nil
		}
		items := spec.Items()
		if len(items) == 0 {
			return nil
		}
		out := make([]commandMenuRow, len(items))
		seen := make(map[string]int, len(items))
		for i, it := range items {
			baseKey := cmp.Or(it.Key, spec.Key+"-item-"+strconv.Itoa(i))
			occ := seen[baseKey]
			seen[baseKey] = occ + 1
			out[i] = commandMenuRow{
				rowKey: commandMenuRowKey{base: baseKey, occ: occ},
				idx:    i,
				item:   it,
			}
		}
		return out
	}, commandMenuRowsEqual)
	emptyMemo := ui.NewMemo(func() bool { return len(rowsMemo.Get()) == 0 })

	currentActive := func() int {
		if spec.Active != nil {
			return ui.Untrack(spec.Active)
		}
		return -1
	}
	notifyHover := func(hoverIdx int) {
		if spec.OnHover == nil || hoverIdx == currentActive() {
			return
		}
		spec.OnHover(hoverIdx)
	}

	ui.Column().Key(spec.Key+"-list").Style(s.Width(s.Fill), s.Padding(CommandMenuPadY, 0)).Children(func() {
		ui.Show(emptyMemo.Get, func() {
			MenuEmpty(readEmpty)
		})
		ui.ForStore(rowsMemo, func(row commandMenuRow) commandMenuRowKey { return row.rowKey }, func(rowStore *ui.Store[commandMenuRow]) {
			renderCommandMenuRow(r, spec, rowStore, readQuery, gate, overflowing, notifyHover)
		})
	})
}

type commandMenuIconSlotKey struct {
	hasAvatar bool
	avatarKey string
}

func renderCommandMenuRow(
	r ui.Reader[theme.Palette],
	spec CommandMenuSpec,
	rowStore *ui.Store[commandMenuRow],
	readQuery func() string,
	gate *PointerHoverGate,
	overflowing *ui.Memo[bool],
	notifyHover func(int),
) {
	rowKey := ui.Untrack(rowStore.Get).rowKey.elementKey()
	labelFn := func() string {
		it := rowStore.Get().item
		return cmp.Or(it.Title, it.Prefix+it.Name)
	}

	extraAttrs := []s.Attr{
		s.When(overflowing, s.Padding(0, commandMenuRowScrollPadR, 0, commandMenuRowPadX)),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			// 通栏满宽轻选中条（零圆角套盒），按压态微幅加深。
			return s.Pressed(s.Background(cur.Ink.Alpha(theme.Lerp(0.075, 0.11, cur.DarkMix))))
		}),
	}
	var activeMemo *ui.Memo[bool]
	if spec.Active != nil {
		activeMemo = ui.NewMemo(func() bool { return spec.Active() == rowStore.Get().idx })
		extraAttrs = append(extraAttrs, s.Background(func() s.Color {
			if activeMemo.Get() {
				cur := r.Get()
				return cur.Ink.Alpha(theme.Lerp(0.048, 0.075, cur.DarkMix))
			}
			return s.Transparent
		}))
	}

	var onHover func(bool)
	if spec.OnHover != nil {
		onHover = func(in bool) {
			if in && gate.CanHoverSelect() {
				notifyHover(rowStore.Peek().idx)
			}
		}
	}
	var onClick func()
	if spec.OnSelect != nil {
		onClick = func() { spec.OnSelect(rowStore.Peek().idx) }
	}

	iconSlotKey := ui.NewMemo(func() commandMenuIconSlotKey {
		it := rowStore.Get().item
		return commandMenuIconSlotKey{
			hasAvatar: it.RenderAvatar != nil,
			avatarKey: it.AvatarKey,
		}
	})
	iconColorAttr := commandMenuIconColorAttr(r, rowStore, activeMemo)
	descColorAttr := commandMenuDescColorAttr(r, activeMemo)
	sourceColor := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint.Alpha(0.85) })

	nameKey := ui.NewMemo(func() commandMenuNameKey {
		it := rowStore.Get().item
		return commandMenuNameKey{
			prefix:  it.Prefix,
			name:    it.Name,
			query:   readQuery(),
			hasDesc: it.Description != "",
		}
	})
	descKey := ui.NewMemo(func() commandMenuDescKey {
		return commandMenuDescKey{
			desc:  rowStore.Get().item.Description,
			query: readQuery(),
		}
	})

	// 键盘上下切项与鼠标跟随走 ToneBare 零过渡，保证通栏高亮零延迟秒切且零悬停双亮。
	row := primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:        rowKey,
		Label:      labelFn,
		Tone:       primitive.ToneBare,
		Radius:     primitive.RadiusNone,
		Height:     CommandMenuSingleRowH,
		FillWidth:  true,
		Padding:    s.Padding(0, commandMenuRowPadX),
		Role:       ui.RoleMenuItem,
		ExtraStyle: extraAttrs,
		OnHover:    onHover,
		OnClick:    onClick,
		Children: func(primitive.InteractiveState) {
			ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Gap(commandMenuRowGap)).Children(func() {
				ui.Box().Style(
					s.Width(commandMenuIconSlot), s.Height(commandMenuIconSlot),
					s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center),
				).Children(func() {
					ui.DynamicOn(iconSlotKey.Get, func(k commandMenuIconSlotKey) {
						if k.hasAvatar {
							if fn := rowStore.Peek().item.RenderAvatar; fn != nil {
								fn(commandMenuIconSlot)
							}
							return
						}
						ui.Icon(func() *ui.SVG {
							return cmp.Or(rowStore.Get().item.Icon, icons.Terminal)
						}).Style(s.Width(commandMenuIconSize), s.Height(commandMenuIconSize), iconColorAttr)
					})
				})
				ui.DynamicOn(nameKey.Get, func(k commandMenuNameKey) {
					renderCommandMenuName(r, k)
				})
				ui.DynamicOn(descKey.Get, func(k commandMenuDescKey) {
					if k.desc != "" {
						renderCommandMenuDescription(r, k.desc, k.query, descColorAttr)
					}
				})
				ui.Show(func() bool { return rowStore.Get().item.Source != "" }, func() {
					ui.Text(func() string { return rowStore.Get().item.Source }).Style(
						s.FontSize(theme.FontMicro), s.TextColor(sourceColor),
						s.SingleLine(true), s.NoShrink(true),
					)
				})
			})
		},
	})
	if spec.OnHover != nil {
		row.OnPointerMove(func(lx, ly float32) {
			if gate.OnPointerMove(row, lx, ly) {
				notifyHover(rowStore.Peek().idx)
			}
		})
	}
}
