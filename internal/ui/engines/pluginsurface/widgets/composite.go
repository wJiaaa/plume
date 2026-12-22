// composite.go 实现通用标题（heading）、指标卡（stat）、本地零 RPC 多页签（tabs）与可过滤排序原生表格（table）渲染。
package widgets

import (
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/wJiaaa/plume/pkg/uischema"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// BuildHeading 渲染 1..3 级声明式标题节点，支持可选语义色与图标。
func BuildHeading(key string, nodeFn func() uischema.Node) {
	r := theme.Reader()
	iconMemo := ui.NewMemo(func() string { return strings.TrimSpace(nodeFn().Icon) })
	row := ui.Row().Key(key).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6))
	row.Tooltip(func() string { return nodeFn().Tooltip })
	row.Children(func() {
		ui.DynamicOn(iconMemo.Get, func(iconName string) {
			if iconName == "" {
				return
			}
			ic := icons.ByName(iconName)
			if ic == nil {
				return
			}
			ui.Icon(ic).Style(
				s.Width(16), s.Height(16), s.NoShrink(true),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return toneTextColor(cur, nodeFn().Tone) })),
			)
		})
		ui.Text(func() string { return nodeFn().Text }).Style(
			s.FontWeight(theme.WeightSemibold),
			s.Grow(1), s.MinWidth(0),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				n := nodeFn()
				sz := headingFontSize(n.EffectiveLevel())
				return s.Of(s.FontSize(sz), s.TextColor(toneTextColor(cur, n.Tone)))
			}),
		)
	})
}

func headingFontSize(level int) float32 {
	switch level {
	case 1:
		return theme.FontH1
	case 3:
		return theme.FontH3
	default:
		return theme.FontH2
	}
}

// BuildStat 渲染通用指标卡片节点（含标签、主数值、可选变化量徽标与语义色阶）。
func BuildStat(key string, nodeFn func() uischema.Node) {
	r := theme.Reader()
	statOf := func() uischema.StatSpec {
		if sp := nodeFn().Stat; sp != nil {
			return *sp
		}
		return uischema.StatSpec{}
	}
	iconMemo := ui.NewMemo(func() string { return strings.TrimSpace(statOf().Icon) })
	deltaToneMemo := ui.NewMemo(func() uischema.Tone { return statOf().Tone })
	hasDelta := ui.NewMemo(func() bool { return strings.TrimSpace(statOf().Delta) != "" })

	card := ui.Column().Key(key).Style(
		s.Grow(1), s.MinWidth(120), s.Padding(theme.Space10, theme.Space12), s.Gap(theme.Space4), s.BorderWidth(1),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RCard), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
		}),
	)
	card.Tooltip(func() string { return nodeFn().Tooltip })
	card.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
			ui.DynamicOn(iconMemo.Get, func(iconName string) {
				if iconName == "" {
					return
				}
				ic := icons.ByName(iconName)
				if ic == nil {
					return
				}
				ui.Icon(ic).Style(
					s.Width(13), s.Height(13), s.NoShrink(true),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
				)
			})
			ui.Text(func() string { return statOf().Label }).Style(
				s.FontSize(theme.FontCaption), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
				s.SingleLine(true), s.Grow(1), s.MinWidth(0),
			)
		})
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
			ui.Text(func() string { return statOf().Value }).Style(
				s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold), s.FontFeatures("tnum"), s.SingleLine(true),
				theme.StyleOf(r, func(cur theme.Palette) s.Attr {
					sp := statOf()
					attrs := []s.Attr{s.TextColor(toneTextColor(cur, sp.Tone))}
					if sp.Mono {
						attrs = append(attrs, s.Font("monospace"))
					}
					return s.Of(attrs...)
				}),
			)
			ui.Show(hasDelta, func() {
				ui.DynamicOn(deltaToneMemo.Get, func(tone uischema.Tone) {
					display.Badge(display.BadgeSpec{
						Key:      key + "-delta",
						Text:     func() string { return statOf().Delta },
						Tone:     toneBadge(tone),
						FontSize: theme.FontMicro,
					})
				})
			})
		})
	})
}

// BuildTabs 渲染通用多页签容器：复用 form.TabStrip，默认在宿主本地零 RPC 切换页签；仅在 SubmitOnChange 为真时回传切换事件。
func BuildTabs(key string, initNode uischema.Node, nodeFn func() uischema.Node, host RenderHost) {
	if initNode.Tabs == nil || len(initNode.Tabs.Items) == 0 {
		return
	}
	initSpec := initNode.Tabs
	defaultActive := resolveActiveTabID(initSpec, initSpec.Active)
	var activeSig *ui.Signal[string]
	if initSpec.BindState != "" && host.LocalState != nil {
		activeSig = host.LocalState(initSpec.BindState, defaultActive)
	} else {
		activeSig = ui.NewSignal(defaultActive)
	}

	// 仅当文档发布的 Active 字段本身发生变化时同步覆盖本地页签，避免无关数据刷新打断用户正在浏览的本地页签。
	lastPublishedActive := initSpec.Active
	firstWatch := true
	ui.Watch(func() string {
		if t := nodeFn().Tabs; t != nil {
			return t.Active
		}
		return ""
	}, func(nextActive, _ string) {
		if firstWatch {
			firstWatch = false
			return
		}
		if nextActive != "" && nextActive != lastPublishedActive {
			lastPublishedActive = nextActive
			if activeSig.Peek() != nextActive {
				activeSig.Set(nextActive)
			}
		}
	})

	tabIDsMemo := ui.NewMemo(func() string {
		t := nodeFn().Tabs
		if t == nil || len(t.Items) == 0 {
			return ""
		}
		var b strings.Builder
		for i, it := range t.Items {
			if i > 0 {
				b.WriteByte('\x00')
			}
			b.WriteString(it.ID)
		}
		return b.String()
	})

	effectiveActive := func() string {
		t := nodeFn().Tabs
		return resolveActiveTabID(t, activeSig.Get())
	}

	ui.Column().Key(key).Style(s.Width(s.Fill), s.Gap(theme.Space10)).Children(func() {
		ui.DynamicOn(tabIDsMemo.Get, func(tabKey string) {
			if tabKey == "" {
				return
			}
			curSpec := ui.Untrack(func() *uischema.TabsSpec { return nodeFn().Tabs })
			if curSpec == nil {
				return
			}
			items := make([]form.TabItem, len(curSpec.Items))
			for i, it := range curSpec.Items {
				tabID := it.ID
				var icon *ui.SVG
				if it.Icon != "" {
					icon = icons.ByName(it.Icon)
				}
				items[i] = form.TabItem{
					ID:   tabID,
					Icon: icon,
					Label: func() string {
						if tab, ok := findTabSpec(nodeFn().Tabs, tabID); ok {
							if strings.TrimSpace(tab.Badge) != "" {
								return tab.Label + " " + tab.Badge
							}
							return tab.Label
						}
						return tabID
					},
				}
			}
			form.TabStrip(form.TabStripSpec{
				Key:      key + "-strip",
				Variant:  form.TabVariantTrack,
				Items:    items,
				ActiveID: effectiveActive,
				OnSelect: func(id string) {
					if ui.Untrack(func() bool { return hostDisabled(host) }) {
						return
					}
					if activeSig.Peek() != id {
						activeSig.Set(id)
					}
					specNow := ui.Untrack(func() *uischema.TabsSpec { return nodeFn().Tabs })
					if specNow != nil && specNow.SubmitOnChange && specNow.ID != "" && host.DispatchPayloadAction != nil {
						host.DispatchPayloadAction(specNow.ID, map[string]string{uischema.TabsFieldActive: id})
					}
				},
			})
		})

		ui.DynamicOn(effectiveActive, func(activeID string) {
			if activeID == "" || host.RenderChildren == nil {
				return
			}
			ui.Column().Key(key+"-pane-"+activeID).Style(s.Width(s.Fill), s.Gap(theme.Space8)).Children(func() {
				host.RenderChildren(key+"-tab-"+activeID, func() []uischema.Node {
					if tab, ok := findTabSpec(nodeFn().Tabs, activeID); ok {
						return tab.Children
					}
					return nil
				})
			})
		})
	})
}

func resolveActiveTabID(spec *uischema.TabsSpec, candidate string) string {
	if spec == nil || len(spec.Items) == 0 {
		return ""
	}
	if candidate != "" {
		for _, it := range spec.Items {
			if it.ID == candidate {
				return candidate
			}
		}
	}
	if spec.Active != "" {
		for _, it := range spec.Items {
			if it.ID == spec.Active {
				return spec.Active
			}
		}
	}
	return spec.Items[0].ID
}

func findTabSpec(spec *uischema.TabsSpec, id string) (uischema.TabSpec, bool) {
	if spec == nil {
		return uischema.TabSpec{}, false
	}
	for _, it := range spec.Items {
		if it.ID == id {
			return it, true
		}
	}
	return uischema.TabSpec{}, false
}

// BuildTable 渲染通用原生数据表格：复用 molecules/table.Table，支持 FilterBy 本地零 RPC 实时过滤与本地列排序。
func BuildTable(key string, initNode uischema.Node, nodeFn func() uischema.Node, host RenderHost) {
	if initNode.Table == nil || len(initNode.Table.Columns) == 0 {
		return
	}
	r := theme.Reader()
	initSpec := initNode.Table
	var filterSig *ui.Signal[string]
	if initSpec.FilterBy != "" && host.LocalState != nil {
		filterSig = host.LocalState(initSpec.FilterBy, "")
	}
	sortCol := ui.NewSignal(-1)
	sortAsc := ui.NewSignal(true)

	filteredRows := ui.NewMemoFunc(func() []uischema.TableRow {
		tb := nodeFn().Table
		if tb == nil || len(tb.Rows) == 0 {
			return nil
		}
		query := ""
		if filterSig != nil {
			query = strings.ToLower(strings.TrimSpace(filterSig.Get()))
		}
		out := make([]uischema.TableRow, 0, len(tb.Rows))
		for _, row := range tb.Rows {
			if query != "" && !tableRowMatchesQuery(row, query) {
				continue
			}
			out = append(out, row)
		}
		colIdx := sortCol.Get()
		asc := sortAsc.Get()
		if colIdx >= 0 && colIdx < len(tb.Columns) && len(out) > 1 {
			slices.SortStableFunc(out, func(a, b uischema.TableRow) int {
				va, vb := "", ""
				if colIdx < len(a.Cells) {
					va = strings.ToLower(a.Cells[colIdx])
				}
				if colIdx < len(b.Cells) {
					vb = strings.ToLower(b.Cells[colIdx])
				}
				cmpRes := strings.Compare(va, vb)
				if !asc {
					return -cmpRes
				}
				return cmpRes
			})
		}
		return out
	}, tableRowsEqual)

	hasSortable := false
	for _, col := range initSpec.Columns {
		if col.Sortable {
			hasSortable = true
			break
		}
	}

	cols := make([]table.TableColumn, len(initSpec.Columns))
	for i, col := range initSpec.Columns {
		cols[i] = table.TableColumn{
			Title:   col.Title,
			Width:   float32(col.Width),
			Align:   mapTableAlign(col.Align),
			Numeric: col.Mono,
		}
	}

	hasRowAction := false
	for _, row := range initSpec.Rows {
		if row.ActionID != "" {
			hasRowAction = true
			break
		}
	}

	var onRowClick func(int)
	if hasRowAction && host.DispatchAction != nil {
		onRowClick = func(rowIdx int) {
			if ui.Untrack(func() bool { return hostDisabled(host) }) {
				return
			}
			rows := filteredRows.Peek()
			if rowIdx >= 0 && rowIdx < len(rows) && rows[rowIdx].ActionID != "" {
				host.DispatchAction(rows[rowIdx].ActionID)
			}
		}
	}

	emptyTextMemo := ui.NewMemo(func() string {
		if initSpec.EmptyText != "" {
			return initSpec.EmptyText
		}
		return host.ResolveText(TextEmptyData, "")
	})

	ui.Column().Key(key).Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
		if hasSortable {
			ui.Row().Key(key+"-sortbar").Style(s.Width(s.Fill), s.Align(s.Center), s.Wrap(true), s.Gap(theme.Space6)).Children(func() {
				ui.Text(func() string {
					return host.ResolveText(TextSort, "")
				}).Style(
					s.FontSize(theme.FontCaption),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
				)
				for idx, col := range initSpec.Columns {
					if !col.Sortable {
						continue
					}
					ci := idx
					title := col.Title
					action.Button(action.ButtonSpec{
						Key: fmt.Sprintf("%s-sort-%d", key, ci),
						Label: func() string {
							if sortCol.Get() != ci {
								return title
							}
							if sortAsc.Get() {
								return title + " ↑"
							}
							return title + " ↓"
						},
						Tone: action.ToneGhost,
						Size: action.SizeXS,
						OnClick: func() {
							if sortCol.Peek() == ci {
								sortAsc.Set(!sortAsc.Peek())
								return
							}
							sortCol.Set(ci)
							sortAsc.Set(true)
						},
					})
				}
			})
		}

		ui.DynamicOn(emptyTextMemo.Get, func(emptyText string) {
			table.Table(table.TableSpec{
				Key:       key + "-tbl",
				Label:     key,
				Columns:   cols,
				Compact:   initSpec.Compact,
				EmptyText: emptyText,
				RowCount:  func() int { return len(filteredRows.Get()) },
				RowKey: func(rowIdx int) string {
					rows := filteredRows.Peek()
					if rowIdx >= 0 && rowIdx < len(rows) {
						return rows[rowIdx].ID
					}
					return fmt.Sprintf("r-%d", rowIdx)
				},
				OnRowClick: onRowClick,
				RenderCell: func(rowIdx, colIdx int) {
					cellText := func() string {
						rows := filteredRows.Get()
						if rowIdx >= 0 && rowIdx < len(rows) && colIdx < len(rows[rowIdx].Cells) {
							return rows[rowIdx].Cells[colIdx]
						}
						return ""
					}
					mono := colIdx < len(initSpec.Columns) && initSpec.Columns[colIdx].Mono
					ui.Text(cellText).Style(
						s.FontSize(theme.FontSmall), s.SingleLine(true),
						theme.StyleOf(r, func(cur theme.Palette) s.Attr {
							tone := uischema.ToneNeutral
							rows := filteredRows.Get()
							if rowIdx >= 0 && rowIdx < len(rows) {
								tone = rows[rowIdx].Tone
							}
							attrs := []s.Attr{s.TextColor(toneTextColor(cur, tone))}
							if mono {
								attrs = append(attrs, s.Font("monospace"), s.FontFeatures("tnum"))
							}
							return s.Of(attrs...)
						}),
					)
				},
			})
		})
	})
}

func tableRowMatchesQuery(row uischema.TableRow, lowerQuery string) bool {
	for _, cell := range row.Cells {
		if strings.Contains(strings.ToLower(cell), lowerQuery) {
			return true
		}
	}
	return false
}

func tableRowsEqual(a, b []uischema.TableRow) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID || a[i].Tone != b[i].Tone || a[i].ActionID != b[i].ActionID ||
			a[i].RequiresGesture != b[i].RequiresGesture || !slices.Equal(a[i].Cells, b[i].Cells) {
			return false
		}
	}
	return true
}

func mapTableAlign(align string) table.ColumnAlign {
	switch align {
	case "center":
		return table.AlignCenter
	case "right":
		return table.AlignRight
	default:
		return table.AlignLeft
	}
}
