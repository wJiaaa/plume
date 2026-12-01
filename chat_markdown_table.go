// Markdown 原生表格渲染、行内节点转 Span 与纯文本摘要提取。
package main

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// buildMarkdownTable 对齐旧 Plume MarkdownTable.tsx + markdown.css：
// - 外框 1px solid line + 6px 圆角画在撑满栏宽的外层容器上，仅表头底边有横线与行间轻分隔线；
// - 默认不换行，未溢出时按比例铺满外框，溢出时在框内横向滚动，仅溢出悬停或已换行时在表头右上角浮出渐变遮罩与切换按钮；
// - 单元格保留加粗、斜体、删除线、行内代码与链接高亮，数值用 tabular-nums。
func (a *app) buildMarkdownTable(c *ui.Context, d *parser.Document, tableIdx int, p palette, msgID int) {
	b := d.Block(tableIdx)
	cols := len(b.Align)
	if cols == 0 {
		return
	}
	th := a.replyMarkdownTheme(p)
	tableKey := fmt.Sprintf("%d:%d", msgID, b.Start)
	wrapped := a.mdTableWrap[tableKey]

	type cellData struct {
		spans []ui.Span
		width float32
	}
	type rowData struct {
		header bool
		cells  []cellData
	}

	colWidths := make([]float32, cols)
	var rows []rowData
	const padX, padY float32 = 11, 6
	for r := tableIdx + 1; r < b.Next; r = d.Block(r).Next {
		rb := d.Block(r)
		rd := rowData{header: rb.Header, cells: make([]cellData, cols)}
		k := 0
		for cell := r + 1; cell < rb.Next && k < cols; cell = d.Block(cell).Next {
			spans := markdownInlinesToSpans(d.Inlines(cell), th, p, rb.Header)
			w, _ := c.MeasureText(0, spans...)
			rd.cells[k] = cellData{spans: spans, width: w}
			colWidths[k] = max(colWidths[k], w+2*padX+2)
			k++
		}
		rows = append(rows, rd)
	}
	if len(rows) == 0 {
		return
	}
	var naturalW float32
	for _, w := range colWidths {
		naturalW += w
	}

	wrapBox := ui.Box(c.Key("mdtbl-wrap-"+tableKey)).FillWidth().Margin(2, 0).
		Radius(p.rSM).Border(1, p.line).Clip()
	hovered := wrapBox.Hovered()
	// 扣除左右各 1px 边框，得到表格内容区的实际可用宽度。
	availW := max(float32(0), wrapBox.LayoutBounds().W-2)
	if availW <= 0 {
		// 首次挂载尚未提交几何宽，只补请求一次帧以读取真实可用宽度，避免隐藏节点空转。
		if probed := ui.Local(wrapBox, "mdtbl-probed", func() bool { return false }); probed != nil && !*probed {
			*probed = true
			c.AnimationFrame()
		}
	}
	overflow := availW > 0 && naturalW > availW+1
	// 仅在真的横向溢出时悬停显示切换按钮；已进入换行态则常驻，方便随时切回横滚。
	showActions := (overflow && hovered) || wrapped

	wrapBox.Children(func() {
		var headRowH float32
		renderGrid := func(fillParent, wrapCells bool) {
			grid := ui.Column(c.Key("mdtbl-grid-" + tableKey)).Role(ui.RoleTable)
			if fillParent {
				grid.FillWidth()
			} else {
				grid.Shrink(0)
			}
			grid.Children(func() {
				for ri, rd := range rows {
					var rowEl ui.Element
					if rd.header {
						rowEl = ui.Row(c.Key("mdtbl-head-" + tableKey)).AlignItems(ui.Stretch).Role(ui.RoleRow)
						if h := rowEl.LayoutBounds().H; h > 1 {
							// 扣除表头底部的 1px 分隔线，避免右上角遮罩压住分隔线。
							headRowH = h - 1
						}
					} else {
						rowEl = ui.Row(c).AlignItems(ui.Stretch).Role(ui.RoleRow)
					}
					if fillParent {
						rowEl.FillWidth()
					}
					if rd.header {
						rowEl.Background(p.card).BorderWidth(0, 0, 1, 0).BorderColor(p.line)
					} else if ri > 1 {
						rowEl.BorderWidth(1, 0, 0, 0).BorderColor(p.lineSoft.Alpha(0.55))
					}
					rowEl.Children(func() {
						for k := 0; k < cols; k++ {
							role := ui.RoleCell
							if rd.header {
								role = ui.RoleColumnHeader
							}
							rightPad := padX
							if rd.header && wrapCells && k == cols-1 {
								// 换行态按钮常驻表头右上角，为末列表头文字留出避让空间。
								rightPad = 44
							}
							cellEl := ui.Column(c).Padding(padY, rightPad, padY, padX).Role(role)
							switch {
							case wrapCells:
								minW := min(float32(84), colWidths[k])
								if k == cols-1 {
									// 各行对末列用相同的最小宽且大于表头右侧避让内边距，避免 Basis 被 pad 抬高导致表头与正文错列。
									minW = max(minW, padX+44+12)
								}
								cellEl.Basis(minW).Grow(max(float32(1), colWidths[k])).MinWidth(minW)
							case fillParent:
								// 未溢出时按自然列宽起步并按比例分配剩余空间，既不折行又铺满整栏外框。
								cellEl.Basis(colWidths[k]).MinWidth(colWidths[k]).Grow(max(float32(1), colWidths[k]))
							default:
								cellEl.Width(colWidths[k]).Shrink(0)
							}
							align := ui.Start
							switch b.Align[k] {
							case parser.AlignCenter:
								align = ui.Center
							case parser.AlignRight:
								align = ui.End
							}
							spans := rd.cells[k].spans
							cellEl.Children(func() {
								rt := ui.RichText(c, spans...).TextAlign(align).FontFeatures("tnum")
								if !wrapCells {
									rt.NoWrap()
								}
							})
						}
					})
				}
			})
		}

		if wrapped {
			renderGrid(true, true)
		} else if !overflow {
			renderGrid(true, false)
		} else {
			ui.ScrollHorizontal(c.Key("mdtbl-scroll-" + tableKey)).FillWidth().
				ScrollbarStyle(plumeSubtleScrollbarStyle(p, 6)).Children(func() {
				renderGrid(false, false)
			})
		}

		// 溢出悬停或已开启换行时，在表格外框右上角表头内浮现渐变遮罩 + 切换按钮（对齐 MarkdownTable.tsx）。
		if showActions {
			actionsH := headRowH
			if actionsH <= 0 {
				actionsH = th.FontSize*th.LineHeight + 2*padY
			}
			ui.Row(c.Key("mdtbl-actions-"+tableKey)).Absolute().Top(0).Right(0).Height(actionsH).Width(44).
				Justify(ui.End).AlignItems(ui.Center).Padding(0, 6, 0, 0).PassThrough().
				Draw(func(painter *ui.Painter, r ui.Rect) {
					bg := p.card
					painter.FillGradient(r, ui.LinearGradient{
						From:  bg.Alpha(0),
						To:    bg,
						Angle: 90,
						End:   16.0 / 44.0,
					}, 0)
				}).Children(func() {
				ic := iconWrapText
				tip := "自动换行"
				if wrapped {
					ic = iconMoveHorizontal
					tip = "横向滚动"
				}
				iconButton(c, p, iconButtonSpec{
					key:      "mdtbl-wrapbtn-" + tableKey,
					icon:     ic,
					label:    tip,
					size:     24,
					iconSize: 13,
					radius:   p.rSM,
					tone:     iconToneMuted,
					active:   wrapped,
					onClick: func() {
						if a.mdTableWrap == nil {
							a.mdTableWrap = map[string]bool{}
						}
						a.mdTableWrap[tableKey] = !wrapped
					},
				})
			})
		}
	})
}

func markdownInlinesToSpans(in []parser.Inline, th *markdown.Theme, p palette, header bool) []ui.Span {
	if len(in) == 0 {
		return []ui.Span{{Text: " ", Size: th.FontSize, Color: th.Text}}
	}
	baseColor := th.Text
	baseWeight := 0
	if header {
		baseColor = p.ink
		baseWeight = 600
	}
	var out []ui.Span
	var walk func(from, to int, weight int, italic, strike bool, col ui.Color)
	walk = func(from, to int, weight int, italic, strike bool, col ui.Color) {
		for k := from; k < to; k = in[k].Next {
			n := &in[k]
			switch n.Kind {
			case parser.Text:
				out = append(out, ui.Span{
					Text:          n.Text,
					Size:          th.FontSize,
					Weight:        weight,
					Italic:        italic,
					Strikethrough: strike,
					Color:         col,
				})
			case parser.SoftBreak, parser.LineBreak:
				out = append(out, ui.Span{Text: " ", Size: th.FontSize, Color: col})
			case parser.Code:
				out = append(out, ui.Span{
					Text:       n.Text,
					Font:       "monospace",
					Size:       th.FontSize * th.CodeSize,
					Color:      th.Code,
					Background: th.CodeBackground,
				})
			case parser.Strong:
				w := th.StrongWeight
				if header {
					w = 600
				}
				walk(k+1, n.Next, w, italic, strike, th.Strong)
			case parser.Emphasis:
				walk(k+1, n.Next, weight, true, strike, col)
			case parser.Strikethrough:
				walk(k+1, n.Next, weight, italic, true, p.inkMuted)
			case parser.Link:
				walk(k+1, n.Next, max(weight, 500), italic, strike, th.Link)
			default:
				if txt := parser.PlainText(in[k:n.Next]); txt != "" {
					out = append(out, ui.Span{Text: txt, Size: th.FontSize, Weight: weight, Color: col})
				}
			}
		}
	}
	walk(0, len(in), baseWeight, false, false, baseColor)
	if len(out) == 0 {
		out = append(out, ui.Span{Text: " ", Size: th.FontSize, Color: baseColor})
	}
	return out
}

// markdownExcerpt 剥离常见 Markdown 语法符号，供左侧问题导航预览卡显示干净的回答前几行（对齐旧 Plume markdownExcerpt）。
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
		// 跳过 Markdown 表格分隔线（如 | --- | --- |）并把表格单元格竖线转为空格。
		if strings.HasPrefix(line, "|") {
			trimmedCols := strings.Trim(line, "|:- \t")
			if trimmedCols == "" {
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
		line = strings.NewReplacer("**", "", "__", "", "~~", "", "`", "").Replace(line)
		line = strings.TrimSpace(line)
		if line != "" {
			out = append(out, line)
			if len(out) >= 4 {
				break
			}
		}
	}
	return strings.Join(out, " ")
}
