// plan_step_parts.go 提供步骤行的可组合子部件：
// Draft 6 点拖拽手柄（⋮⋮，指针拖拽 + 键盘 ↑/↓ 调序）、Draft 行尾详情与悬停删步按钮、
// Running 标题与扫光、历史轨迹计数旋转芯片、[模型图标] Suggested/Added 徽标与失败态内联 Retry/Skip。
package agentplan

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// buildRowSelectBackdrop 挂载步骤行顶部的点击选中与子项展开底层热区。
func buildRowSelectBackdrop(
	rowKey string,
	args stepRowArgs,
	titleMemo *ui.Memo[string],
	allSubsMemo *ui.Memo[[]Substep],
	hasSubstepsMemo *ui.Memo[bool],
	subsExpandedSig *ui.Signal[bool],
) {
	needBackdrop := ui.NewMemo(func() bool {
		if args.isDraftMemo.Get() {
			return args.callbacks.OnSelectStep != nil
		}
		return hasSubstepsMemo.Get() || args.callbacks.OnSelectStep != nil
	})
	ui.Show(needBackdrop, func() {
		btn := ui.ButtonBase().Key(rowKey+"-row-btn").Style(
			s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0), s.ZIndex(0),
			s.Cursor(s.CursorPointer),
		).Label(func() string {
			l := args.labels.read()
			if args.isDraftMemo.Get() {
				return titleMemo.Get() + " (" + l.InspectStep + ")"
			}
			if hasSubstepsMemo.Get() {
				return titleMemo.Get() + " · " + l.SubstepCount(len(allSubsMemo.Get()))
			}
			return titleMemo.Get()
		})
		btn.OnClick(func() {
			if args.isDraftMemo.Peek() {
				if args.ctrl != nil {
					args.ctrl.flushPendingEdits()
					args.ctrl.endEdit(args.ctrl.editingID.Peek())
				}
				if args.callbacks.OnSelectStep != nil {
					args.callbacks.OnSelectStep(args.stepID)
				}
				return
			}
			if hasSubstepsMemo.Peek() {
				subsExpandedSig.Set(!subsExpandedSig.Peek())
			}
			if args.callbacks.OnSelectStep != nil {
				args.callbacks.OnSelectStep(args.stepID)
			}
		})
	})
}

// buildDraftDragHandle 构建左侧 16×16 6 点拖拽手柄（⋮⋮），支持指针拖拽与聚焦后 ↑/↓ 键盘调序。
func buildDraftDragHandle(
	rowKey, stepID string,
	pal ui.Reader[theme.Palette],
	titleMemo *ui.Memo[string],
	ctrl *draftController,
	isDraftFn func() bool,
	rowHovered *ui.Signal[bool],
	labels labelSource,
) ui.Element {
	focusedSig := ui.NewSignal(false)
	var handleEl ui.Element
	handle := ui.Box().Key(rowKey+"-drag-handle").Ref(&handleEl).TabStop(true).Role(ui.RoleButton).
		Label(func() string { return labels.read().DragToReorder + ": " + titleMemo.Get() }).
		Style(
			s.Width(planGlyphSize), s.Height(planGlyphSize),
			s.Radius(func() float32 { return pal.Get().RXS }),
			s.Align(s.Center), s.Justify(s.Center), s.Shrink(0),
			s.Cursor(func() s.CursorShape {
				if ctrl != nil && ctrl.activeID.Get() == stepID {
					return s.CursorGrabbing
				}
				return s.CursorGrab
			}),
			s.Background(func() s.Color {
				if focusedSig.Get() {
					cur := pal.Get()
					return cur.Accent.Alpha(theme.Lerp(0.14, 0.22, cur.DarkMix))
				}
				return s.Transparent
			}),
			theme.HoverOf(pal),
		)
	if ctrl != nil {
		ctrl.registerHandle(stepID, handleEl)
		ui.OnCleanup(func() { ctrl.unregisterHandle(stepID) })
	}
	handle.OnFocus(focusedSig.Set)
	handle.OnPointer(func(ev ui.PointerEvent) {
		if ctrl != nil {
			ctrl.handlePointer(stepID, isDraftFn(), ev)
		}
	})
	handle.OnKey(func(k ui.KeyEvent) bool {
		if ctrl == nil || !isDraftFn() {
			return false
		}
		if k.Mods != 0 && k.Mods != ui.Alt {
			return false
		}
		switch k.Key {
		case ui.KeyUp:
			return ctrl.moveStepByKeyboard(stepID, -1, "handle")
		case ui.KeyDown:
			return ctrl.moveStepByKeyboard(stepID, 1, "handle")
		default:
			return false
		}
	})
	handle.Children(func() {
		ui.Icon(icons.GripVertical).Style(
			s.Width(13), s.Height(13), s.Shrink(0),
			s.TextColor(func() s.Color {
				cur := pal.Get()
				if ctrl != nil && ctrl.activeID.Get() == stepID {
					return cur.Accent
				}
				if focusedSig.Get() || (rowHovered != nil && rowHovered.Get()) {
					return cur.InkMuted
				}
				return cur.InkFaint
			}),
			theme.HoverOf(pal),
		)
	})
	return handle
}

func buildDraftRowTrailingActions(
	rowKey, stepID string,
	pal ui.Reader[theme.Palette],
	titleMemo *ui.Memo[string],
	hasDetailMemo, isSelectedMemo *ui.Memo[bool],
	hoveredSig *ui.Signal[bool],
	rowEl ui.Element,
	ctrl *draftController,
	labels labelSource,
	cb Callbacks,
) {
	showDelete := ui.NewMemo(func() bool {
		if hoveredSig.Get() || isSelectedMemo.Get() {
			return true
		}
		if ctrl != nil && ctrl.editingID.Get() == stepID {
			return true
		}
		return rowEl.Valid() && rowEl.FocusWithin()
	})
	ui.Show(func() bool {
		return cb.OnSelectStep != nil && (hasDetailMemo.Get() || isSelectedMemo.Get() || hoveredSig.Get())
	}, func() {
		inspectBtn := ui.ButtonBase().Key(rowKey+"-inspect").Style(
			s.Width(20), s.Height(20), s.Shrink(0),
			s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
			theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
				return s.Of(
					s.Radius(cur.RXS), s.Background(s.Transparent),
					s.Hover(s.Background(cur.CardHover)),
					theme.HoverAttr(cur.Animating),
				)
			}),
		).Label(func() string { return labels.read().InspectStep + ": " + titleMemo.Get() })
		inspectBtn.Children(func() {
			ui.Icon(icons.Chevron).Style(
				s.Width(11.5), s.Height(11.5), s.Shrink(0),
				s.TextColor(func() s.Color {
					cur := pal.Get()
					if isSelectedMemo.Get() {
						return cur.Ink
					}
					return cur.InkFaint
				}),
			)
		})
		inspectBtn.OnClick(func() {
			if ctrl != nil {
				ctrl.flushPendingEdits()
				ctrl.endEdit(ctrl.editingID.Peek())
			}
			cb.OnSelectStep(stepID)
		})
	})

	ui.Show(showDelete, func() {
		delBtn := ui.ButtonBase().Key(rowKey+"-del").Style(
			s.Width(20), s.Height(20), s.Shrink(0),
			s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
			theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
				return s.Of(
					s.Radius(cur.RXS), s.Background(s.Transparent), s.TextColor(cur.InkFaint),
					s.Hover(s.Background(cur.Danger.Alpha(theme.Lerp(0.10, 0.16, cur.DarkMix))), s.TextColor(cur.Danger)),
					s.Pressed(s.Background(cur.Danger.Alpha(theme.Lerp(0.16, 0.22, cur.DarkMix))), s.TextColor(cur.Danger)),
					theme.HoverAttr(cur.Animating),
				)
			}),
		).Label(func() string { return labels.read().DeleteStep + ": " + titleMemo.Get() })
		delBtn.Children(func() {
			ui.Icon(icons.Close).Style(s.Width(11.5), s.Height(11.5), s.Shrink(0))
		})
		delBtn.OnClick(func() {
			if ctrl != nil {
				ctrl.endEdit(stepID)
			}
			if cb.OnDeleteStep != nil {
				cb.OnDeleteStep(stepID)
			}
		})
	})
}

func buildStepHistoryChip(
	key string,
	pal ui.Reader[theme.Palette],
	allSubsMemo *ui.Memo[[]Substep],
	expandedSig, hoveredSig *ui.Signal[bool],
	readReduced func() bool,
	labels labelSource,
) {
	colFn := func() s.Color {
		cur := pal.Get()
		if hoveredSig.Get() || expandedSig.Get() {
			return cur.InkMuted
		}
		return cur.InkFaint
	}
	ui.Row().Key(key).Style(s.Align(s.Center), s.Gap(2), s.Shrink(0)).Children(func() {
		ui.Text(func() string {
			return labels.read().SubstepCount(len(allSubsMemo.Get()))
		}).Style(
			s.FontSize(theme.FontMicro), s.FontFeatures("tnum"),
			s.TextColor(colFn), s.SingleLine(true), s.Shrink(0),
			theme.HoverOf(pal),
		)
		ic := ui.Icon(icons.ChevronDown).Style(
			s.Width(10.5), s.Height(10.5), s.TextColor(colFn), s.NoShrink(true),
			theme.HoverOf(pal),
		)
		rot := theme.AnimateToOrJump(func() float32 {
			if expandedSig.Get() {
				return 180
			}
			return 0
		}, ui.Animation{Duration: planChevronRotateDur, Ease: theme.EasePlumeOut}, readReduced)
		ic.Style(ui.LivePose(func() s.Transform {
			return s.Transform{Rotate: rot.Get(), OriginX: s.Frac(0.5), OriginY: s.Frac(0.5)}
		}))
	})
}

func buildStepTitleLine(
	rowKey string,
	pal ui.Reader[theme.Palette],
	titleMemo *ui.Memo[string],
	stateMemo *ui.Memo[StepState],
	openSig *ui.Signal[bool],
	compactFn, readReduced func() bool,
	labels labelSource,
	hooks Hooks,
) {
	inkCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink })
	mutedCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })
	faintCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })

	useGlideMemo := ui.NewMemo(func() bool {
		if hooks.ActiveTitle == nil || readReduced() || (openSig != nil && !openSig.Get()) {
			return false
		}
		return stateMemo.Get() == StepActive
	})

	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.MinWidth(0)).Children(func() {
		ui.Show(useGlideMemo, func() {
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center)).Children(func() {
				hooks.ActiveTitle(titleMemo.Get, theme.FontControl, mutedCol, inkCol)
			})
		}, func() {
			ui.Text(titleMemo).Key(rowKey+"-txt").Style(
				s.FontSize(theme.FontControl),
				s.FontWeight(func() s.Weight {
					switch stateMemo.Get() {
					case StepActive, StepFailed:
						return theme.WeightSemibold
					case StepPaused:
						return theme.WeightMedium
					default:
						return theme.WeightRegular
					}
				}),
				s.TextColor(func() s.Color {
					cur := pal.Get()
					switch stateMemo.Get() {
					case StepDone:
						return cur.Ink.Alpha(0.82).MixOklab(cur.InkMuted, cur.DarkMix)
					case StepActive, StepPaused, StepFailed:
						return cur.Ink
					case StepSkipped:
						return cur.InkFaint
					default:
						return cur.Ink.Alpha(0.88)
					}
				}),
				s.Grow(1), s.MinWidth(0),
				s.When(compactFn, s.SingleLine(true), s.Ellipsis("…")),
				theme.HoverOf(pal),
			)
		})

		ui.Show(func() bool { return stateMemo.Get() == StepSkipped }, func() {
			labels.text(func(l Labels) string { return l.SkippedBadge }).Key(rowKey+"-skipped-tag").Style(
				s.FontSize(theme.FontLabel), s.TextColor(faintCol), s.SingleLine(true), s.Shrink(0),
			)
		})
	})
}

func buildAgentAddedBadge(
	rowKey string,
	pal ui.Reader[theme.Palette],
	badgeMemo *ui.Memo[string],
	suggestedMemo, isDraftMemo *ui.Memo[bool],
	hooks Hooks,
) {
	ui.Row().Key(rowKey+"-added").Style(s.Align(s.Center), s.Gap(5), s.MinWidth(0)).IgnoreInput(true).Children(func() {
		if hooks.BrandMark != nil {
			hooks.BrandMark(12, nil, nil)
		} else {
			defaultBrandMark(12, pal)
		}
		ui.Text(badgeMemo).Style(
			s.FontSize(theme.FontLabel),
			s.TextColor(func() s.Color {
				cur := pal.Get()
				if suggestedMemo.Get() && isDraftMemo.Get() {
					return cur.Accent.MixOklab(cur.InkMuted, theme.Lerp(0.32, 0.24, cur.DarkMix))
				}
				return cur.InkMuted
			}),
			s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
		)
	})
}

func buildFailedDetailBlock(
	rowKey, stepID string,
	pal ui.Reader[theme.Palette],
	errMemo *ui.Memo[string],
	labels labelSource,
	cb Callbacks,
) {
	dangerCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Danger })
	mutedCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })
	ui.Column().Style(s.Width(s.Fill), s.Gap(6), s.Padding(3, 0, 2, 0)).Children(func() {
		ui.Show(func() bool { return errMemo.Get() != "" }, func() {
			ui.Row().Key(rowKey+"-err").Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(5), s.MinWidth(0)).Children(func() {
				labels.text(func(l Labels) string { return l.FailedBadge }).Style(
					s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightSemibold),
					s.TextColor(dangerCol), s.SingleLine(true), s.Shrink(0),
				)
				ui.Text(errMemo).Style(s.FontSize(theme.FontCaption), s.TextColor(mutedCol), s.Grow(1), s.MinWidth(0))
			})
		})

		ui.Row().Key(rowKey+"-fail-actions").Style(s.Align(s.Center), s.Gap(8), s.Padding(2, 0, 0, 0)).Children(func() {
			buildInlinePlanActionBtn(
				rowKey+"-retry",
				pal,
				icons.RotateCw,
				labels,
				func(l Labels) string { return l.Retry },
				func(l Labels) string { return l.RetryTip },
				true,
				func() {
					if cb.OnRetryStep != nil {
						cb.OnRetryStep(stepID)
					}
				},
			)
			buildInlinePlanActionBtn(
				rowKey+"-skip",
				pal,
				icons.SkipForward,
				labels,
				func(l Labels) string { return l.Skip },
				nil,
				false,
				func() {
					if cb.OnSkipStep != nil {
						cb.OnSkipStep(stepID)
					}
				},
			)
		})
	})
}
