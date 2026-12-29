// view.go 渲染右侧面板「开始」页的居中主界面：胶囊搜索/网址框 + ⋮ 按钮、快捷入口与插件扩展行。
package startpane

import (
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	statewf "plume/internal/app/state/workflow"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	startPaneMaxWidth float32 = 480
	omniboxHeight     float32 = 36
	omniboxRadius     float32 = 18
	sectionRowHeight  float32 = 30
	quickRowHeight    float32 = theme.HeightLG
)

func resolveStartPaneRev(host Host) (func() uint64, func()) {
	localRev := ui.NewSignal[uint64](0)
	watchRev := func() uint64 {
		v := localRev.Get()
		if host.Revision != nil {
			v += host.Revision.Get()
		}
		return v
	}
	notify := func() {
		if host.OnNotify != nil {
			host.OnNotify()
			if host.Revision == nil {
				localRev.Set(localRev.Peek() + 1)
			}
			return
		}
		if sig, ok := host.Revision.(*ui.Signal[uint64]); ok && sig != nil {
			sig.Set(sig.Peek() + 1)
			return
		}
		localRev.Set(localRev.Peek() + 1)
	}
	return watchRev, notify
}

// Build 渲染水平居中的右侧面板「开始」页内容区。
func Build(st *statewf.StartPaneState, data ViewData, host Host) {
	if st == nil {
		return
	}
	c := ui.Current()
	lblFn := func() Labels { return LabelsFor(c.Locale()) }
	rev, notify := resolveStartPaneRev(host)
	querySig := ui.NewSignal(st.Query)

	firstWatch := true
	ui.Watch(rev, func(_, _ uint64) {
		if firstWatch {
			firstWatch = false
			return
		}
		if st.Query != querySig.Peek() {
			querySig.Set(st.Query)
		}
	})

	scrollSt := data.Scroll
	if scrollSt == nil {
		scrollSt = ui.NewScrollState()
	}

	resolveData := func(locale string) ViewData {
		if data.DataForLocale != nil {
			return data.DataForLocale(locale)
		}
		return data
	}

	layout.NativeScroll(data.ScrollKey, scrollSt, layout.NativeScrollOptions{
		TopInset:    6,
		BottomInset: func() float32 { return 10 },
	}, func() {
		ui.Column().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
			ui.Column().Key(data.KeyPrefix+"panel-start-inner").Style(
				s.Width(s.Fill), s.MaxWidth(startPaneMaxWidth),
				s.Padding(theme.Space16, theme.Space16, theme.Space24, theme.Space16),
				s.Gap(theme.Space2),
			).Children(func() {
				buildSearchHeader(st, data, resolveData, lblFn, querySig, rev, notify, host)

				ui.Box().Style(s.Height(theme.Space6), s.NoShrink(true))

				quickMemo := ui.NewMemoFunc(func() []QuickEntry {
					_ = rev()
					curData := resolveData(c.Locale())
					return FilterQuickEntries(curData.Quick, curData.PluginItems, querySig.Get())
				}, func(a, b []QuickEntry) bool {
					return slices.EqualFunc(a, b, QuickEntry.Equal)
				})
				ui.For(quickMemo.Get, func(item QuickEntry) string {
					return item.Key + "\x00" + item.Title
				}, func(item QuickEntry) {
					buildQuickEntries(data.KeyPrefix, []QuickEntry{item}, data.Reduced)
				})

				ui.Show(func() bool { return strings.TrimSpace(querySig.Get()) == "" }, func() {
					buildPluginsRow(st, data.KeyPrefix, lblFn, rev, notify, data.Reduced)
				})

				type startSectionsKey struct {
					query       string
					locale      string
					sectionsSig uint64
				}
				ui.DynamicOn(func() startSectionsKey {
					_ = rev()
					query := querySig.Get()
					loc := c.Locale()
					lbl := LabelsFor(loc)
					curData := resolveData(loc)
					filteredQuick := FilterQuickEntries(curData.Quick, curData.PluginItems, query)
					filteredSec := BuildFilteredSections(curData.Sections, host.IsSectionHidden, query, lbl)
					return startSectionsKey{
						query:       query,
						locale:      loc,
						sectionsSig: startSectionsSignature(st, filteredQuick, filteredSec, strings.TrimSpace(query) != ""),
					}
				}, func(k startSectionsKey) {
					lbl := LabelsFor(k.locale)
					// 上游 keyFn 已完整追踪 DataForLocale 与 host.IsSectionHidden 信号，此处构建体快照读取显式 Untrack。
					type filteredSnap struct {
						quick []QuickEntry
						sec   FilteredResult
					}
					snap := ui.Untrack(func() filteredSnap {
						curData := resolveData(k.locale)
						return filteredSnap{
							quick: FilterQuickEntries(curData.Quick, curData.PluginItems, k.query),
							sec:   BuildFilteredSections(curData.Sections, host.IsSectionHidden, k.query, lbl),
						}
					})
					filteredQuick, filteredSec := snap.quick, snap.sec
					searching := strings.TrimSpace(k.query) != ""

					for _, sec := range filteredSec.Sections {
						buildDynamicSection(st, data.KeyPrefix, sec, lbl, searching, notify, data.Reduced)
					}

					if searching && len(filteredQuick) == 0 && len(filteredSec.Sections) == 0 {
						buildBrowserFallbackRow(data.KeyPrefix, k.query, lbl, host, data.Reduced)
					} else if !searching && filteredSec.HasAnyNonEmpty && len(filteredSec.Sections) == 0 && filteredSec.HiddenNonEmpty > 0 {
						buildAllHiddenBanner(data.KeyPrefix, lbl, host, notify)
					}
				})
			})
		})
	})
}

func startFnvMixU64(h, v uint64) uint64 {
	const prime = 1099511628211
	h ^= v
	return h * prime
}

func startFnvMixStr(h uint64, s string) uint64 {
	const prime = 1099511628211
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= prime
	}
	return startFnvMixU64(h, 0xff)
}

func startSectionsSignature(st *statewf.StartPaneState, filteredQuick []QuickEntry, filteredSec FilteredResult, searching bool) uint64 {
	h := uint64(14695981039346656037)
	if len(filteredQuick) == 0 {
		h = startFnvMixU64(h, 1)
	}
	if filteredSec.HasAnyNonEmpty {
		h = startFnvMixU64(h, 2)
	}
	h = startFnvMixU64(h, uint64(filteredSec.HiddenNonEmpty))
	h = startFnvMixU64(h, uint64(len(filteredSec.Sections)))
	for _, sec := range filteredSec.Sections {
		expanded := searching || st.IsExpanded(string(sec.ID))
		h = startFnvMixStr(h, string(sec.ID))
		h = startFnvMixU64(h, uint64(sec.Count()))
		if sec.Running {
			h = startFnvMixU64(h, 3)
		}
		if expanded {
			h = startFnvMixU64(h, 4)
		}
		h = startFnvMixStr(h, sec.ViewAllLabel)
		if sec.OnViewAll != nil {
			h = startFnvMixU64(h, 5)
		}
		visible := sec.Items
		if !expanded && len(visible) > DefaultPreviewLimit {
			visible = visible[:DefaultPreviewLimit]
		} else if len(visible) > MaxExpandedItems {
			visible = visible[:MaxExpandedItems]
		}
		h = startFnvMixU64(h, uint64(len(visible)))
		for _, item := range visible {
			h = startFnvMixStr(h, item.Key)
			h = startFnvMixStr(h, item.Title)
			h = startFnvMixStr(h, item.Subtitle)
			h = startFnvMixStr(h, item.Trailing)
			h = startFnvMixStr(h, item.Tooltip)
			h = startFnvMixU64(h, uint64(item.Tone))
			if item.Running {
				h = startFnvMixU64(h, 6)
			}
		}
	}
	return h
}

func buildSearchHeader(
	st *statewf.StartPaneState,
	data ViewData,
	resolveData func(string) ViewData,
	lblFn func() Labels,
	querySig *ui.Signal[string],
	rev func() uint64,
	notify func(),
	host Host,
) {
	c := ui.Current()
	keyPrefix := data.KeyPrefix
	ui.Row().Key(keyPrefix+"panel-start-search-row").Style(
		s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6),
	).Children(func() {
		ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
			_, _ = form.TextField(form.TextFieldSpec{
				BoxKey:      keyPrefix + "panel-start-search-box",
				InputKey:    keyPrefix + "panel-start-search-input",
				ClearKey:    keyPrefix + "panel-start-search-clear",
				Value:       querySig,
				Label:       func() string { return lblFn().SearchPlaceholder },
				Placeholder: func() string { return lblFn().SearchPlaceholder },
				ClearLabel:  func() string { return lblFn().ClearSearch },
				PrefixIcon:  icons.Search,
				Height:      omniboxHeight,
				FontSize:    theme.FontBody,
				PadX:        theme.Space12,
				Radius:      omniboxRadius,
				CardBg:      true,
				FocusAccent: true,
				Clearable:   true,
				Ref:         &st.QueryHandle,
				OnChange: func(v string) {
					st.Query = v
					notify()
				},
				OnTextKey: func(k ui.TextKey) bool {
					switch k.Key {
					case ui.KeyEnter:
						curQ := k.Text()
						st.Query = curQ
						curLoc := ui.Untrack(c.Locale)
						curData := ui.Untrack(func() ViewData { return resolveData(curLoc) })
						fq := FilterQuickEntries(curData.Quick, curData.PluginItems, curQ)
						fs := BuildFilteredSections(curData.Sections, host.IsSectionHidden, curQ, LabelsFor(curLoc))
						return HandleOmniboxSubmit(curQ, fq, fs.Sections, host)
					case ui.KeyEscape:
						if strings.TrimSpace(querySig.Peek()) != "" {
							st.Query = ""
							querySig.Set("")
							notify()
							return true
						}
					}
					return false
				},
			})
		})

		custLabelFn := func() string { return lblFn().CustomizeSections }
		custOpen := func() bool {
			_ = rev()
			return st.CustomizeMenuOpen
		}
		action.IconButton(action.IconSpec{
			Key:         keyPrefix + "panel-start-customize-btn",
			Icon:        icons.MoreVertical,
			Label:       custLabelFn,
			Tooltip:     custLabelFn,
			Size:        30,
			IconSize:    15,
			Radius:      15,
			Active:      custOpen,
			Expanded:    custOpen,
			HasExpanded: true,
			ShrinkZero:  true,
			Ref:         &st.CustomizeBtnHandle,
			OnClick: func() {
				next := !st.CustomizeMenuOpen
				st.CloseMenus()
				st.CustomizeMenuOpen = next
				notify()
			},
		})
	})
}

func buildQuickEntries(
	keyPrefix string,
	entries []QuickEntry,
	reduced bool,
) {
	pal := theme.Reader()
	for _, item := range entries {
		entry := item
		rowKey := keyPrefix + "panel-start-item-" + entry.Key
		var tipFn func() string
		if entry.Description != "" {
			desc := entry.Description
			tipFn = func() string { return desc }
		}
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:              rowKey,
			Label:            func() string { return entry.Title },
			Tooltip:          tipFn,
			TooltipPlacement: theme.TooltipLeft,
			Tone:             primitive.ToneGhost,
			Radius:           primitive.RadiusBtn,
			FillWidth:        true,
			Align:            s.Center,
			Height:           quickRowHeight,
			Padding:          s.Padding(0, theme.Space10),
			PressScale:       theme.PressScaleDown,
			OnClick: func() {
				if entry.OnClick != nil {
					entry.OnClick()
				}
			},
			Children: func(primitive.InteractiveState) {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space10)).Children(func() {
					ui.Box().Style(
						s.Width(18), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center),
						theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
							return s.Of(
								s.TextColor(cur.Icon), s.GroupHover(s.TextColor(cur.Ink)), s.GroupPressed(s.TextColor(cur.Ink)),
								theme.HoverAttr(cur.Animating),
							)
						}),
					).Children(func() {
						action.AnimatedIconGroup(keyPrefix+"panel-start-ic-"+entry.Key, entry.Icon, 15, s.Color{})
					})
					ui.Text(entry.Title).Style(
						s.FontSize(theme.FontBody), s.FontWeight(theme.WeightRegular),
						s.TextColor(s.Palette.Text), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
					)
					if entry.ShortcutHint != "" {
						ui.Text(entry.ShortcutHint).Style(
							s.FontSize(theme.FontLabel), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true),
							theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
								return s.Of(
									s.TextColor(cur.InkFaint), s.GroupHover(s.TextColor(cur.InkMuted)), s.GroupPressed(s.TextColor(cur.InkMuted)),
									theme.HoverAttr(cur.Animating),
								)
							}),
						)
					}
				})
			},
		})
	}
}

func buildPluginsRow(
	st *statewf.StartPaneState,
	keyPrefix string,
	lblFn func() Labels,
	rev func() uint64,
	notify func(),
	reduced bool,
) {
	pal := theme.Reader()
	pluginsOpen := ui.NewMemo(func() bool {
		_ = rev()
		return st.PluginsMenuOpen
	})
	entryLabelFn := func() string { return lblFn().PluginsEntry }

	// 保留原生弹性按压手感；因同时声明 HasExpanded/Expanded，底层 ClickableBox 会自动隔离外层静止锚点壳与内层缩放视觉层，确保插件弹层零抖动。
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:         keyPrefix + "panel-start-plugins-btn",
		Label:       entryLabelFn,
		Tone:        primitive.ToneSubtle,
		Radius:      primitive.RadiusBtn,
		FillWidth:   true,
		Align:       s.Center,
		Height:      quickRowHeight,
		Padding:     s.Padding(0, theme.Space10),
		PressScale:  theme.PressScaleDown,
		Active:      pluginsOpen.Get,
		Expanded:    pluginsOpen.Get,
		HasExpanded: true,
		Ref:         &st.PluginsBtnHandle,
		OnClick: func() {
			next := !st.PluginsMenuOpen
			st.CloseMenus()
			st.PluginsMenuOpen = next
			notify()
		},
		Children: func(primitive.InteractiveState) {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space10)).Children(func() {
				ui.Box().Style(
					s.Width(18), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center),
					theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
						col := cur.Icon
						if pluginsOpen.Get() {
							col = cur.Ink
						}
						return s.Of(s.TextColor(col), s.GroupHover(s.TextColor(cur.Ink)), s.GroupPressed(s.TextColor(cur.Ink)), theme.HoverAttr(cur.Animating))
					}),
				).Children(func() {
					action.AnimatedIconGroup(keyPrefix+"panel-start-ic-plugins", icons.Puzzle, 15, s.Color{})
				})
				ui.Text(entryLabelFn).Style(
					s.FontSize(theme.FontBody), s.FontWeight(theme.WeightRegular),
					s.TextColor(s.Palette.Text),
					s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				)
				ui.Icon(icons.Chevron).Style(
					s.Width(13), s.Height(13), s.NoShrink(true),
					theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
						col := cur.InkFaint
						if pluginsOpen.Get() {
							col = cur.InkMuted
						}
						return s.Of(s.TextColor(col), s.GroupHover(s.TextColor(cur.InkMuted)), s.GroupPressed(s.TextColor(cur.InkMuted)), theme.HoverAttr(cur.Animating))
					}),
				)
			})
		},
	})
}
