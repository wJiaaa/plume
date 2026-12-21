// render_select.go 实现声明式 NodeSelect 节点的芯片组（chips）与边框连通分段条（segmented）零重建原生渲染。
package pluginsurface

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/wJiaaa/plume/pkg/uischema"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/theme"
)

func (st *State) renderSelectNodeReactive(key string, ms *mountedSurface, initNode uischema.Node, nodeFn func() uischema.Node, mode nodeRenderMode) {
	fieldKey := draftFieldKey{id: initNode.ID, kind: uischema.NodeSelect}
	valSig := ms.draft.selectSignal(initNode)
	errSig := ms.draft.errorSignal(fieldKey)
	disabledFn := func() bool { return ms.surf().Document.Disabled || nodeFn().Disabled }
	var errFn func() string
	if errSig != nil {
		errFn = errSig.Get
	}

	commitField := st.fieldChangeCommitter(ms, fieldKey, nodeFn)
	if initNode.Presentation == "segmented" {
		st.renderSegmentedSelectNode(key, ms, initNode, nodeFn, valSig, errFn, disabledFn, commitField, mode)
		return
	}
	if initNode.Presentation == "dropdown" {
		st.renderDropdownSelectNode(key, ms, initNode, nodeFn, valSig, errFn, disabledFn, commitField, mode)
		return
	}

	optIDs := ui.NewMemoFunc(func() []string {
		opts := nodeFn().Options
		if len(opts) == 0 {
			return nil
		}
		out := make([]string, len(opts))
		for i, opt := range opts {
			out[i] = opt.ID
		}
		return out
	}, slices.Equal)

	renderChips := func(inline bool) {
		attrs := []s.Attr{s.Wrap(true), s.Align(s.Center)}
		if inline {
			attrs = append(attrs, s.Gap(theme.Space4))
		} else {
			attrs = append(attrs, s.Width(s.Fill), s.Gap(theme.Space6))
		}
		ui.Row().Key(key + "-opts-" + initNode.ID).Style(attrs...).Children(func() {
			ui.For(optIDs, func(id string) string { return id }, func(optID string) {
				labelFn := func() string { return findOptionLabel(nodeFn().Options, optID) }
				renderReactiveOptionChip(
					key+"-opt-"+initNode.ID+"-"+optID,
					labelFn,
					func() bool { return valSig.Get() == optID },
					disabledFn,
					func() {
						if disabledFn() || ms.draft == nil {
							return
						}
						valSig.Set(optID)
						commitField()
					},
				)
			})
		})
	}

	if mode.inRow && ui.Untrack(func() bool { return nodeFn().Label == "" }) {
		if errFn == nil {
			renderChips(true)
			return
		}
		ui.Column().Key(key+"-fld-"+initNode.ID).Style(s.Gap(theme.Space4), s.Shrink(1), s.MinWidth(0)).Children(func() {
			renderChips(true)
			ui.Show(func() bool { return errFn() != "" }, func() {
				ui.Text(errFn).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(s.Palette.Danger))
			})
		})
		return
	}

	renderReactiveField(
		key+"-fld-"+initNode.ID,
		func() string { return nodeFn().Label },
		func() bool { return nodeFn().Required },
		func() string { return nodeFn().Tooltip },
		errFn,
		func() { renderChips(false) },
	)
}

func (st *State) renderSegmentedSelectNode(
	key string,
	ms *mountedSurface,
	initNode uischema.Node,
	nodeFn func() uischema.Node,
	valSig *ui.Signal[string],
	errFn func() string,
	disabledFn func() bool,
	commitField func(),
	mode nodeRenderMode,
) {
	initOpts := ui.Untrack(nodeFn).Options
	findIdx := func(id string) int {
		opts := ui.Untrack(nodeFn).Options
		for i, opt := range opts {
			if opt.ID == id {
				return i
			}
		}
		return -1
	}
	segSig := ui.NewSignal(findIdx(valSig.Peek()))
	firstWatch := true
	ui.Watch(valSig.Get, func(next, _ string) {
		if firstWatch {
			firstWatch = false
			return
		}
		if want := findIdx(next); segSig.Peek() != want {
			segSig.Set(want)
		}
	})

	segOpts := make([]form.SegmentedOption, len(initOpts))
	for i := range initOpts {
		idx := i
		segOpts[i] = form.SegmentedOption{
			Label: func() string {
				opts := nodeFn().Options
				if idx < len(opts) {
					return opts[idx].Label
				}
				return ""
			},
		}
	}

	renderBar := func() {
		wrapAttrs := []s.Attr{
			s.Dynamic(func() s.Attr {
				if disabledFn() {
					return s.Opacity(0.45)
				}
				return s.Of()
			}),
		}
		if mode.popover {
			wrapAttrs = append(wrapAttrs, s.Width(s.Fill))
		} else {
			wrapAttrs = append(wrapAttrs, s.NoShrink(true))
		}
		ui.Box().Key(key + "-seg-wrap-" + initNode.ID).Style(wrapAttrs...).Children(func() {
			form.SegmentedWithSpec(form.SegmentedSpec{
				Key:           key + "-seg-" + initNode.ID,
				Label:         func() string { return nodeFn().Label },
				ItemKeyPrefix: key + "-seg-" + initNode.ID + "-",
				Selected:      segSig,
				Options:       segOpts,
				// 因为浮层内满宽分段条是主切换栏而非 24px 工具栏小开关，仅在显式 compact 模式才启用紧凑档。
				Compact:   mode.compact,
				FillWidth: mode.popover,
				OnChange: func(idx int) {
					if ui.Untrack(disabledFn) || ms.draft == nil {
						if prev := findIdx(valSig.Peek()); segSig.Peek() != prev {
							segSig.Set(prev)
						}
						return
					}
					opts := ui.Untrack(nodeFn).Options
					if idx < 0 || idx >= len(opts) {
						return
					}
					valSig.Set(opts[idx].ID)
					commitField()
				},
			})
		})
	}

	if mode.inRow && ui.Untrack(func() bool { return nodeFn().Label == "" }) {
		if errFn == nil {
			renderBar()
			return
		}
		ui.Column().Key(key+"-fld-"+initNode.ID).Style(s.Gap(theme.Space4), s.NoShrink(true)).Children(func() {
			renderBar()
			ui.Show(func() bool { return errFn() != "" }, func() {
				ui.Text(errFn).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(s.Palette.Danger))
			})
		})
		return
	}

	renderReactiveField(
		key+"-fld-"+initNode.ID,
		func() string { return nodeFn().Label },
		func() bool { return nodeFn().Required },
		func() string { return nodeFn().Tooltip },
		errFn,
		func() {
			if mode.popover {
				renderBar()
				return
			}
			// 非浮层独立展示时包一层满宽 Row，使分段条沿主轴按内容贴合宽度，不向右拉出大片空白。
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(renderBar)
		},
	)
}

func findOptionLabel(opts []uischema.Option, id string) string {
	for _, opt := range opts {
		if opt.ID == id {
			return opt.Label
		}
	}
	return id
}

type dropdownSelectMeta struct {
	label    string
	disabled bool
	mono     bool
}

func (st *State) renderDropdownSelectNode(
	key string,
	ms *mountedSurface,
	initNode uischema.Node,
	nodeFn func() uischema.Node,
	valSig *ui.Signal[string],
	errFn func() string,
	disabledFn func() bool,
	commitField func(),
	mode nodeRenderMode,
) {
	metaMemo := ui.NewMemo(func() dropdownSelectMeta {
		n := nodeFn()
		return dropdownSelectMeta{
			label:    n.Label,
			disabled: disabledFn(),
			mono:     n.Mono,
		}
	})

	renderMenu := func() {
		ui.DynamicOn(metaMemo.Get, func(m dropdownSelectMeta) {
			selSpec := form.SelectSpec{
				Key:       key + "-dd-" + initNode.ID,
				Label:     m.label,
				Value:     func() string { return findOptionLabel(nodeFn().Options, valSig.Get()) },
				Height:    theme.HeightDefault,
				Monospace: m.mono,
				Disabled:  m.disabled,
			}
			var menuWidth, minWidth float32
			if mode.inRow {
				if m.mono {
					selSpec.Width = 68
					menuWidth = 96
				} else {
					minWidth = 112
				}
			} else {
				selSpec.FillWidth = true
			}
			form.SelectMenu(form.SelectMenuSpec{
				Select:    selSpec,
				MenuWidth: menuWidth,
				MinWidth:  minWidth,
				Options: func() []form.SelectOption {
					curVal := valSig.Peek()
					opts := ui.Untrack(nodeFn).Options
					out := make([]form.SelectOption, len(opts))
					for i, opt := range opts {
						optID := opt.ID
						out[i] = form.SelectOption{
							Key:       key + "-dd-" + initNode.ID + "-" + optID,
							Title:     opt.Label,
							Monospace: m.mono,
							Selected:  optID == curVal,
							Disabled:  m.disabled,
							OnClick: func() {
								if ui.Untrack(disabledFn) || ms.draft == nil {
									return
								}
								if valSig.Peek() != optID {
									valSig.Set(optID)
								}
								commitField()
							},
						}
					}
					return out
				},
			})
		})
	}

	if mode.inRow {
		if errFn == nil {
			renderMenu()
			return
		}
		ui.Column().Key(key+"-fld-"+initNode.ID).Style(s.Gap(theme.Space4), s.NoShrink(true)).Children(func() {
			renderMenu()
			ui.Show(func() bool { return errFn() != "" }, func() {
				ui.Text(errFn).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(s.Palette.Danger))
			})
		})
		return
	}

	renderReactiveField(
		key+"-fld-"+initNode.ID,
		func() string { return nodeFn().Label },
		func() bool { return nodeFn().Required },
		func() string { return nodeFn().Tooltip },
		errFn,
		renderMenu,
	)
}

type numberFieldMeta struct {
	label        string
	unit         string
	min          float64
	max          float64
	step         float64
	width        int
	hideSteppers bool
	disabled     bool
}

func (st *State) renderNumberNodeReactive(key string, ms *mountedSurface, initNode uischema.Node, nodeFn func() uischema.Node, mode nodeRenderMode) {
	fieldKey := draftFieldKey{id: initNode.ID, kind: uischema.NodeNumber}
	valSig := ms.draft.numberSignal(initNode)
	errSig := ms.draft.errorSignal(fieldKey)
	disabledFn := func() bool { return ms.surf().Document.Disabled || nodeFn().Disabled }
	var errFn func() string
	if errSig != nil {
		errFn = errSig.Get
	}
	commitField := st.fieldChangeCommitter(ms, fieldKey, nodeFn)

	metaMemo := ui.NewMemo(func() numberFieldMeta {
		n := nodeFn()
		m := numberFieldMeta{
			label:    n.Label,
			disabled: disabledFn(),
		}
		if n.Number != nil {
			m.min = n.Number.Min
			m.max = n.Number.Max
			m.step = n.Number.Step
			m.unit = n.Number.Unit
			m.width = n.Number.Width
			m.hideSteppers = n.Number.HideSteppers
		}
		return m
	})

	renderControl := func() {
		ui.DynamicOn(metaMemo.Get, func(m numberFieldMeta) {
			form.NumberField(form.NumberFieldSpec{
				Key:          key + "-num-" + initNode.ID,
				Label:        m.label,
				Value:        valSig,
				Min:          m.min,
				Max:          m.max,
				Step:         m.step,
				Width:        float32(m.width),
				Height:       theme.HeightDefault,
				Unit:         m.unit,
				HideSteppers: m.hideSteppers,
				Disabled:     m.disabled,
				OnChange: func(_ float64) {
					commitField()
				},
			})
		})
	}

	if mode.inRow {
		if errFn == nil {
			renderControl()
			return
		}
		ui.Column().Key(key+"-fld-"+initNode.ID).Style(s.Gap(theme.Space4), s.NoShrink(true)).Children(func() {
			renderControl()
			ui.Show(func() bool { return errFn() != "" }, func() {
				ui.Text(errFn).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(s.Palette.Danger))
			})
		})
		return
	}

	renderReactiveField(
		key+"-fld-"+initNode.ID,
		func() string { return nodeFn().Label },
		func() bool { return nodeFn().Required },
		func() string { return nodeFn().Tooltip },
		errFn,
		renderControl,
	)
}

func renderReactiveOptionChip(
	key string,
	labelFn func() string,
	selectedFn func() bool,
	disabledFn func() bool,
	onClick func(),
) {
	r := theme.Reader()
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:      key,
		Label:    labelFn,
		Tone:     primitive.ToneBare,
		Radius:   primitive.RadiusBtn,
		Height:   theme.HeightCompact,
		Padding:  s.Padding(0, 9),
		Align:    s.Center,
		Justify:  s.Center,
		Selected: selectedFn,
		Disabled: disabledFn,
		ExtraStyle: []s.Attr{
			s.BorderWidth(1),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				var attrs []s.Attr
				if selectedFn() {
					attrs = []s.Attr{
						s.Radius(cur.RBtn),
						s.Background(cur.AccentDim),
						s.BorderColor(cur.Accent),
						theme.HoverAttr(cur.Animating),
					}
				} else {
					attrs = []s.Attr{
						s.Radius(cur.RBtn),
						s.Background(s.Transparent),
						s.BorderColor(cur.Line),
						s.Hover(s.Background(cur.CardHover)),
						theme.HoverAttr(cur.Animating),
					}
				}
				if disabledFn() {
					attrs = append(attrs, s.Opacity(0.45))
				}
				return s.Of(attrs...)
			}),
		},
		OnClick: onClick,
		Children: func(_ primitive.InteractiveState) {
			ui.Text(labelFn).Style(
				s.FontSize(theme.FontCaption),
				s.SingleLine(true),
				theme.StyleOf(r, func(cur theme.Palette) s.Attr {
					if selectedFn() {
						return s.Of(s.FontWeight(theme.WeightSemibold), s.TextColor(cur.Accent))
					}
					return s.Of(
						s.FontWeight(theme.WeightRegular),
						s.TextColor(cur.InkMuted),
						s.GroupHover(s.TextColor(cur.Ink)),
					)
				}),
			)
		},
	})
}
