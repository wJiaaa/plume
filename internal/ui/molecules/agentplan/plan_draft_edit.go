// plan_draft_edit.go 实现 Draft 态原地标题编辑（Enter 保存不失焦、Esc 撤销、空行 Backspace 删步移焦、
// Alt+↑/↓ 键盘调序）、Suggested 步骤 34ms/chunk 轻柔流式浮现与 1.8s 浅光洗入、
// 以及列表尾部常驻 + Add step（260ms 临界阻尼弹簧原地滑入圆角描边输入框 + × 取消）。
package agentplan

import (
	"strings"
	"time"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	planSuggestedChunkInterval = 34 * time.Millisecond
	planSuggestedWashDuration  = 1800 * time.Millisecond
	draftAddInputHeight        = float32(32)
)

// splitRevealChunks 将标题切分为自然词块（英文按词/短段、CJK 每 2 字），供 Suggested 34ms/chunk 流式浮现。
func splitRevealChunks(text string) []string {
	runes := []rune(text)
	if len(runes) == 0 {
		return nil
	}
	var chunks []string
	var cur []rune
	cjk := 0
	flush := func() {
		if len(cur) > 0 {
			chunks = append(chunks, string(cur))
			cur, cjk = cur[:0], 0
		}
	}
	for _, r := range runes {
		if unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul) {
			if len(cur) > 0 && cjk == 0 {
				flush()
			}
			cur = append(cur, r)
			if cjk++; cjk >= 2 {
				flush()
			}
			continue
		}
		if cjk > 0 {
			flush()
		}
		cur = append(cur, r)
		if unicode.IsSpace(r) || r == '-' || r == '/' || len(cur) >= 7 {
			flush()
		}
	}
	flush()
	return chunks
}

// suggestedRevealer 驱动 AI 建议步骤 34ms/chunk 逐词轻柔流式浮现，完成后立即返回 false 停钟 0 CPU。
type suggestedRevealer struct {
	shownText func() string
	streaming func() bool
	finishNow func()
}

func newSuggestedRevealer(titleMemo *ui.Memo[string], active bool, readReduced func() bool) suggestedRevealer {
	if !active || (readReduced != nil && ui.Untrack(readReduced)) {
		return suggestedRevealer{
			shownText: titleMemo.Get,
			streaming: func() bool { return false },
			finishNow: func() {},
		}
	}
	initTitle := ui.Untrack(titleMemo.Get)
	chunks := splitRevealChunks(initTitle)
	if len(chunks) <= 1 {
		return suggestedRevealer{
			shownText: titleMemo.Get,
			streaming: func() bool { return false },
			finishNow: func() {},
		}
	}

	shownSig := ui.NewSignal(1)
	doneSig := ui.NewSignal(false)
	var accum time.Duration

	finish := func() {
		if !doneSig.Peek() {
			doneSig.Set(true)
			shownSig.Set(len(chunks))
		}
	}

	// 外部更新标题（区别于挂载初值）时立即落定全文并停钟。
	ui.Watch(titleMemo.Get, func(next, _ string) {
		if next != initTitle {
			finish()
		}
	})

	// 严格遵守 MyGo 1.0 OnFrame 契约：挂载期单次创建，全部块浮现后返回 false 立即停钟 0 CPU。
	ui.OnFrame(func(f ui.Frame) bool {
		if doneSig.Peek() || (readReduced != nil && readReduced()) {
			finish()
			return false
		}
		accum += f.Delta
		if accum < planSuggestedChunkInterval {
			return true
		}
		stepCount := int(accum / planSuggestedChunkInterval)
		accum -= time.Duration(stepCount) * planSuggestedChunkInterval
		nextShown := min(len(chunks), shownSig.Peek()+stepCount)
		shownSig.Set(nextShown)
		if nextShown >= len(chunks) {
			doneSig.Set(true)
			return false
		}
		return true
	})

	textMemo := ui.NewMemo(func() string {
		if doneSig.Get() {
			return titleMemo.Get()
		}
		n := min(len(chunks), max(1, shownSig.Get()))
		return strings.Join(chunks[:n], "")
	})
	return suggestedRevealer{
		shownText: textMemo.Get,
		streaming: func() bool { return !doneSig.Get() },
		finishNow: finish,
	}
}

// buildDraftTitleArea 构建 Draft 态步骤标题区：
// 非编辑态点标题即同步选中并原地进入编辑；编辑态支持 Enter 保存不失焦、Esc 撤销、空行 Backspace 删步移焦与 Alt+↑/↓ 调序。
func buildDraftTitleArea(
	rowKey, stepID string, pal ui.Reader[theme.Palette], titleMemo *ui.Memo[string],
	revealer suggestedRevealer, ctrl *draftController, compactFn func() bool, labels labelSource,
) {
	isEditingMemo := ui.NewMemo(func() bool {
		return ctrl != nil && ctrl.editingID.Get() == stepID
	})
	firstEditWatch := true
	ui.Watch(isEditingMemo.Get, func(editing, _ bool) {
		if firstEditWatch {
			firstEditWatch = false
			return
		}
		if editing {
			revealer.finishNow()
		}
	})
	inkCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink })
	faintCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })

	ui.Show(isEditingMemo, func() {
		initVal := ui.Untrack(titleMemo.Get)
		draftSig := ui.NewSignal(initVal)
		committedTitle, canceled := initVal, false

		commitTitle := func() {
			if ctrl == nil {
				return
			}
			trimmed := strings.TrimSpace(draftSig.Peek())
			if trimmed == "" || trimmed == committedTitle {
				return
			}
			committedTitle = trimmed
			if ctrl.cb.OnEditStep != nil {
				ctrl.cb.OnEditStep(stepID, trimmed)
			}
		}

		if ctrl != nil {
			ctrl.commitActive = commitTitle
			ui.OnCleanup(func() {
				if ctrl.editingID.Peek() == stepID {
					ctrl.commitActive = nil
				}
			})
		}

		ui.Watch(titleMemo.Get, func(next, prev string) {
			if next != prev && next != committedTitle {
				committedTitle = next
				draftSig.Set(next)
			}
		})

		inputWrap := ui.Row().Key(rowKey+"-edit-wrap").Style(
			s.Width(s.Fill), s.MinHeight(24), s.Padding(2, 6), s.Align(s.Center), s.BorderWidth(1),
			s.Radius(func() float32 { return pal.Get().RXS }),
			s.Background(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Float })),
			s.BorderColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color {
				return cur.Accent.Alpha(theme.Lerp(0.55, 0.68, cur.DarkMix))
			})),
		)
		inputWrap.Children(func() {
			inp := labels.setPlaceholder(ui.TextInputBase(draftSig), func(l Labels) string { return l.AddStepPlaceholder }).OnTextKey(func(k ui.TextKey) bool {
				switch {
				case k.Key == ui.KeyEnter && k.Mods == 0:
					if trimmed := strings.TrimSpace(k.Text()); trimmed != "" {
						draftSig.Set(trimmed)
						commitTitle()
					}
					return true
				case k.Key == ui.KeyEscape && k.Mods == 0:
					canceled = true
					draftSig.Set(committedTitle)
					k.SetText(committedTitle)
					if ctrl != nil {
						ctrl.endEdit(stepID)
					}
					return true
				case k.Key == ui.KeyBackspace && k.Mods == 0 && k.Text() == "":
					canceled = true
					if ctrl != nil {
						ctrl.deleteStepAndMoveFocus(stepID)
					}
					return true
				case (k.Key == ui.KeyUp || k.Key == ui.KeyDown) && k.Mods == ui.Alt:
					draftSig.Set(k.Text())
					commitTitle()
					if ctrl != nil {
						delta := 1
						if k.Key == ui.KeyUp {
							delta = -1
						}
						return ctrl.moveStepByKeyboard(stepID, delta, "title")
					}
					return false
				default:
					return false
				}
			})
			labels.setLabel(inp.Key(rowKey+"-edit-in"), func(l Labels) string { return l.StepTitleLabel }).AutoFocus().Style(
				s.Width(s.Fill), s.FontSize(theme.FontControl), s.TextColor(inkCol), s.PlaceholderColor(faintCol),
			).OnFocus(func(focused bool) {
				if focused {
					return
				}
				if !canceled {
					if trimmed := strings.TrimSpace(draftSig.Peek()); trimmed != "" {
						commitTitle()
					} else {
						draftSig.Set(committedTitle)
					}
				}
				if ctrl != nil {
					ctrl.endEdit(stepID)
				}
			})
		})
	}, func() {
		// 静态展示态：严格左对齐紧贴文案自身宽度（零居中漂移），点标题原地编辑，点右侧空白或 › 仅选中看详情。
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Start), s.MinWidth(0)).PassThrough(true).Children(func() {
			primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key:     rowKey + "-title-btn",
				Label:   revealer.shownText,
				Tone:    primitive.ToneGhost,
				Radius:  primitive.RadiusXS,
				Padding: s.Padding(0, 2),
				Justify: s.Start,
				ExtraStyle: []s.Attr{
					s.MaxWidth(s.Fill),
					s.Shrink(1),
					s.MinWidth(0),
					s.Cursor(s.CursorText),
					theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
						return s.Hover(s.Background(cur.CardHover.Alpha(0.55)))
					}),
				},
				OnClick: func() {
					revealer.finishNow()
					if ctrl != nil {
						ctrl.beginEdit(stepID)
					}
				},
				Children: func(_ primitive.InteractiveState) {
					ui.Text(revealer.shownText).Key(rowKey+"-txt").Style(
						s.FontSize(theme.FontControl), s.FontWeight(theme.WeightRegular),
						s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink.Alpha(0.92) })),
						s.When(compactFn, s.SingleLine(true), s.Ellipsis("…")),
						theme.HoverOf(pal),
					)
				},
			})
		})
	})
}

// buildDraftAddStepSection 构建 Draft 态列表尾部常驻 "+ Add step" 入口与 260ms 临界阻尼弹簧滑入输入框。
func buildDraftAddStepSection(
	cardKey string, pal ui.Reader[theme.Palette], isDraftMemo *ui.Memo[bool],
	ctrl *draftController, readReduced func() bool, labels labelSource, cb Callbacks,
) {
	if ctrl == nil {
		return
	}
	inkCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink })
	faintCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })
	floatCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Float })

	springCollapse(cardKey+"-add-step-section", pal, isDraftMemo.Get, readReduced, nil, func() {
		ui.Column().Key(cardKey+"-add-step-wrap").Style(s.Width(s.Fill), s.Padding(2, 0, 0, 0)).Children(func() {
			// 默认常驻 "+ Add step" 按钮（严格左对齐与步骤图标列同轴）。
			ui.Show(func() bool { return !ctrl.addingStep.Get() }, func() {
				primitive.ClickableBox(primitive.ClickableBoxSpec{
					Key:       cardKey + "-add-step-btn",
					Label:     func() string { return labels.read().AddStep },
					Tone:      primitive.ToneSubtle,
					Radius:    primitive.RadiusSM,
					FillWidth: true,
					Height:    30,
					Padding:   s.Padding(0, 6),
					Justify:   s.Start,
					Gap:       10,
					ExtraStyle: []s.Attr{
						theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
							return s.Hover(s.Background(cur.CardHover.Alpha(0.65)), s.TextColor(cur.Ink))
						}),
					},
					OnClick: func() {
						ctrl.flushPendingEdits()
						ctrl.endEdit(ctrl.editingID.Peek())
						ctrl.addDraft.Set("")
						ctrl.addingStep.Set(true)
					},
					Children: func(_ primitive.InteractiveState) {
						ui.Box().Style(s.Width(planGlyphSize), s.Height(planGlyphSize), s.Align(s.Center), s.Justify(s.Center), s.Shrink(0)).Children(func() {
							ui.Icon(icons.Plus).Style(s.Width(13), s.Height(13), s.Shrink(0))
						})
						labels.text(func(l Labels) string { return l.AddStep }).Style(
							s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.SingleLine(true),
						)
					},
				})
			})

			// 260ms 临界阻尼弹簧原地滑入圆角描边输入框 + 右侧 × 取消按钮。
			springCollapse(cardKey+"-add-input-collapse", pal, ctrl.addingStep.Get, readReduced, nil, func() {
				submitNewStep := func(raw string) {
					trimmed := strings.TrimSpace(raw)
					if trimmed == "" {
						ctrl.addDraft.Set("")
						ctrl.addingStep.Set(false)
						return
					}
					if cb.OnAddStep != nil {
						cb.OnAddStep(trimmed)
					}
					ctrl.addDraft.Set("")
				}
				cancelAdd := func() {
					ctrl.addDraft.Set("")
					ctrl.addingStep.Set(false)
				}

				ui.Row().Key(cardKey+"-add-input-row").Style(
					s.Width(s.Fill), s.Height(draftAddInputHeight), s.Padding(0, 6, 0, 8),
					s.Radius(func() float32 { return pal.Get().RSM }), s.Align(s.Center), s.Gap(8),
					s.Background(floatCol), s.BorderWidth(1),
					s.BorderColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color {
						return cur.Accent.Alpha(theme.Lerp(0.45, 0.58, cur.DarkMix))
					})),
				).Children(func() {
					ui.Icon(icons.Plus).Style(s.Width(13), s.Height(13), s.TextColor(faintCol), s.Shrink(0))
					inp := labels.setPlaceholder(ui.TextInputBase(ctrl.addDraft), func(l Labels) string { return l.AddStepPlaceholder }).OnTextKey(func(k ui.TextKey) bool {
						switch {
						case k.Key == ui.KeyEnter && k.Mods == 0:
							txt := k.Text()
							k.SetText("")
							submitNewStep(txt)
							return true
						case k.Key == ui.KeyEscape && k.Mods == 0:
							k.SetText("")
							cancelAdd()
							return true
						default:
							return false
						}
					})
					inp.Key(cardKey+"-add-input").AutoFocus().Style(
						s.Grow(1), s.MinWidth(0), s.FontSize(theme.FontControl),
						s.TextColor(inkCol), s.PlaceholderColor(faintCol),
					)

					primitive.ClickableBox(primitive.ClickableBoxSpec{
						Key:        cardKey + "-add-cancel",
						Label:      func() string { return labels.read().CancelAddStep },
						Tone:       primitive.ToneSubtle,
						Radius:     primitive.RadiusXS,
						Width:      22,
						Height:     22,
						Justify:    s.Center,
						ShrinkZero: true,
						OnClick:    cancelAdd,
						Children: func(st primitive.InteractiveState) {
							ui.Icon(icons.Close).Style(
								s.Width(12), s.Height(12), s.Shrink(0),
								s.TextColor(func() s.Color {
									cur := st.Palette.Get()
									if st.Hovered() {
										return cur.Ink
									}
									return cur.InkFaint
								}),
							)
						},
					})
				})
			})
		})
	})
}
