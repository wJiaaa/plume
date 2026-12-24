// avatar.go 渲染圆形动物头像、4×4 头像选择浮层、群聊回复状态扫光短语（buildTurnStatus）及回合锚定视口重算辅助函数。
package bots

import (
	"math"
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

const (
	avatarGridCols   = 4
	avatarCellSize   = 44
	avatarCellImage  = 36
	avatarGridGap    = 6
	avatarGridPad    = 10
	avatarUsedOpaque = 0.4
)

// buildAvatar 渲染一个跟随 avatarKey 变化的头像。
func buildAvatar(key string, deps hostKit, avatarKey func() string, size float32) {
	ui.Image(func() ui.ImageSource { return deps.avatar(avatarKey()) }).
		Fit(ui.Contain).
		Key(key).
		Style(s.Width(size), s.Height(size), s.NoShrink(true))
}

// buildAvatarButton 渲染可点的圆形头像，点开小动物选择浮层；配置页和新建弹窗共用。
func buildAvatarButton(key string, deps hostKit, avatarKey func() string, size float32, open *ui.Signal[bool], anchor *ui.Element) {
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:         key,
		Label:       locales.BotsChooseAvatar,
		Tooltip:     locales.BotsChooseAvatar,
		Tone:        primitive.ToneGhost,
		Radius:      primitive.RadiusPill,
		Width:       size + 8,
		Height:      size + 8,
		Align:       s.Center,
		Justify:     s.Center,
		HasExpanded: true,
		Expanded:    open.Get,
		Ref:         anchor,
		OnClick:     func() { open.Set(!open.Peek()) },
		Children: func(primitive.InteractiveState) {
			buildAvatar(key+"-av", deps, avatarKey, size)
		},
	})
}

// avatarPickerSpec 描述一次头像选择浮层。
type avatarPickerSpec struct {
	key      string
	deps     hostKit
	open     *ui.Signal[bool]
	anchor   *ui.Element
	selected func() string
	used     func() map[string]bool
	onPick   func(key string)
}

// buildAvatarPicker 在 open 为真时弹出 4×4 小动物选择；被其他拍档用了的也能选，只是显示得淡一些。
func buildAvatarPicker(spec avatarPickerSpec) {
	r := theme.Reader()
	keys := spec.deps.Avatar.Keys
	overlay.PopoverHost(spec.open.Get, overlay.PopoverHostOptions{}, func() {
		used := spec.used()
		overlay.Popover(overlay.PopoverSpec{
			Key:       spec.key + "-pop",
			Anchor:    *spec.anchor,
			Placement: overlay.PlacementBottom,
			Align:     overlay.AlignStart,
			Width:     avatarGridCols*avatarCellSize + (avatarGridCols-1)*avatarGridGap + 2*avatarGridPad,
			Surface:   overlay.SurfaceMenu,
			Role:      ui.RoleMenu,
			Label:     locales.BotsChooseAvatar,
			OnClose:   func() { spec.open.Set(false) },
			Body: func(_ ui.Element) {
				ui.Column().Key(spec.key+"-grid").Style(s.Padding(avatarGridPad), s.Gap(avatarGridGap)).Children(func() {
					for row := 0; row*avatarGridCols < len(keys); row++ {
						end := min(len(keys), (row+1)*avatarGridCols)
						rowKeys := keys[row*avatarGridCols : end]
						ui.Row().Style(s.Gap(avatarGridGap)).Children(func() {
							for _, k := range rowKeys {
								buildAvatarChoice(spec, r, k, used[k])
							}
						})
					}
				})
			},
		})
	})
}

func buildAvatarChoice(spec avatarPickerSpec, r ui.Reader[theme.Palette], k string, used bool) {
	opacity := float32(1)
	if used {
		opacity = avatarUsedOpaque
	}
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:      spec.key + "-opt-" + k,
		Label:    func() string { return k },
		Tone:     primitive.ToneGhost,
		Radius:   primitive.RadiusBtn,
		Width:    avatarCellSize,
		Height:   avatarCellSize,
		Align:    s.Center,
		Justify:  s.Center,
		Role:     ui.RoleMenuItem,
		Selected: func() bool { return spec.selected() == k },
		ExtraStyle: []s.Attr{
			s.BorderWidth(1.5),
			s.Dynamic(func() s.Attr {
				cur := r.Get()
				if spec.selected() == k {
					return s.BorderColor(cur.Accent)
				}
				return s.BorderColor(s.Transparent)
			}),
		},
		OnClick: func() {
			spec.onPick(k)
			spec.open.Set(false)
		},
		Children: func(primitive.InteractiveState) {
			ui.Box().Style(s.Opacity(opacity)).Children(func() {
				buildAvatar(spec.key+"-img-"+k, spec.deps, func() string { return k }, avatarCellImage)
			})
		},
	})
}

// buildAvatarPileWithCount 在 size×size 内叠放最多 3 个头像；超过 3 个时在右下角叠放 +N 数字角标，不撑宽头像列。
func buildAvatarPileWithCount(key string, deps hostKit, keys func() []string, size float32, ring func(theme.Palette) s.Color) {
	r := theme.Reader()
	ui.Box().Key(key+"-wrap").Style(s.Width(size), s.Height(size), s.NoShrink(true)).Children(func() {
		buildAvatarPile(key, deps, keys, size, ring)
		ui.Show(func() bool { return len(keys()) > 3 }, func() {
			ui.Box().Key(key+"-more").Style(
				s.Position(s.Absolute), s.Right(0), s.Bottom(0),
				s.Height(13), s.Padding(0, 3), s.Radius(6.5), s.BorderWidth(1),
				s.Align(s.Center), s.Justify(s.Center),
				s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Card })),
				s.BorderColor(theme.ColorOf(r, ring)),
			).Children(func() {
				ui.Text(func() string {
					if extra := len(keys()) - 3; extra > 0 {
						return "+" + strconv.Itoa(extra)
					}
					return ""
				}).Style(
					s.FontSize(9), s.FontWeight(theme.WeightSemibold), s.SingleLine(true),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })),
				)
			})
		})
	})
}

const (
	turnStatusExitDur  = 70 * time.Millisecond
	turnStatusEnterDur = 140 * time.Millisecond
)

// buildTurnStatus 渲染状态短语：「回复中 / 当前动作」使用主对话同款扫光，「等着接话」保持静止淡色。
// 切换时旧字在非无障碍叠层 70ms 淡出上移，新字同拍从 0.45 透明度 140ms 落位，保证任一帧都有字；减少动效时直切且不扫光。
func buildTurnStatus(key string, isWaiting func() bool, runningText func() string) {
	r := theme.Reader()
	readReduced := theme.ReducedOf(r)
	readText := func() string {
		if isWaiting() {
			return locales.BotsWaitingToReply()
		}
		return runningText()
	}
	readKey := func() string {
		if isWaiting() {
			return "w"
		}
		return "r:" + runningText()
	}
	c := ui.Current()
	fontStyle := s.Of(s.FontSize(theme.FontLabel))
	boxH := float32(theme.FontLabel) * 1.45
	if c != nil {
		boxH = max(boxH, c.ShapeText(locales.BotsJobRunning(), fontStyle, 0).Height)
	}
	oldText := ui.NewSignal("")
	oldW := ui.NewSignal(float32(0))
	oldAlpha := ui.NewSignal(float32(0))
	newAlpha := ui.NewSignal(float32(1))
	oldPose := ui.NewSignal(s.Transform{})
	newPose := ui.NewSignal(s.Transform{})
	var stopLoop func()
	var ghostEl ui.Element
	clearGhost := func() {
		oldText.Set("")
		oldW.Set(0)
		oldAlpha.Set(0)
		oldPose.Set(s.Transform{})
		if ghostEl.Valid() {
			ghostEl.Repaint()
		}
	}
	reset := func() {
		clearGhost()
		newAlpha.Set(1)
		newPose.Set(s.Transform{})
	}
	cancelSwap := func() {
		if stopLoop != nil {
			stopLoop()
			stopLoop = nil
		}
	}
	ui.OnCleanup(cancelSwap)

	host := ui.Box().Key(key+"-st").Style(s.Position(s.Relative), s.Height(boxH), s.MinWidth(0), s.Shrink(1), s.Align(s.Center))
	host.Children(func() {
		// 主显示节点使用 primitive.Text 托管单行扫光；等待态或减少动效时 Glide 返回 false，底层不申请逐帧循环。
		primitive.Text(primitive.TextSpec{
			Key: key + "-st-text", Value: readText, FontSize: theme.FontLabel, SingleLine: true,
			Color:         theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint }),
			GlideLitColor: theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink }),
			Glide:         func() bool { return !isWaiting() && !readReduced() },
			ExtraStyle:    []s.Attr{ui.LiveOpacity(newAlpha), ui.LivePose(newPose)},
		})
		// 旧文字叠层刻意不设 Role/Label，避免退场期间污染无障碍查询并被误判为仍在「等着接话」。
		ghostEl = ui.Box().Style(
			s.Position(s.Absolute), s.Top(0), s.Left(0), s.Height(boxH),
			s.Width(func() s.Length { return s.Px(oldW.Get()) }), ui.LiveOpacity(oldAlpha), ui.LivePose(oldPose),
		)
		ghostEl.Draw(func(painter *ui.Painter, rect ui.Rect) {
			if txt := oldText.Peek(); txt != "" && rect.W > 0.5 {
				if lay := painter.ShapeText(txt, fontStyle, 0); lay != nil {
					painter.Text(lay, rect.X, rect.Y+(rect.H-lay.Height)/2, r.Peek().InkFaint)
				}
			}
		})
	})

	prevText, first := ui.Untrack(readText), true
	ui.Watch(readKey, func(_, _ string) {
		if first {
			first = false
			return
		}
		nextText := ui.Untrack(readText)
		if nextText == prevText {
			return
		}
		leaving := prevText
		prevText = nextText
		cancelSwap()
		if ui.Untrack(readReduced) || leaving == "" || nextText == "" {
			reset()
			return
		}
		w := float32(len([]rune(leaving))) * float32(theme.FontLabel)
		if c != nil {
			w = c.ShapeText(leaving, fontStyle, 0).Width + 2
		}
		oldW.Set(w)
		oldText.Set(leaving)
		oldAlpha.Set(1)
		oldPose.Set(s.Transform{})
		// 新字从 0.45 透明度切入并同步淡出旧字，确保切换当帧任一区域都有清晰墨水、不出现空帧。
		newAlpha.Set(0.45)
		newPose.Set(s.Transform{Y: 3})
		if ghostEl.Valid() {
			ghostEl.Repaint()
		}
		startAt := time.Now()
		if cur := ui.Current(); cur != nil {
			startAt = cur.Now()
		}
		loop := ui.OnFrame(func(f ui.Frame) bool {
			if ui.Untrack(readReduced) {
				reset()
				stopLoop = nil
				return false
			}
			elapsed := f.Now.Sub(startAt)
			if elapsed < turnStatusExitDur {
				p := motion.EaseIn(float32(elapsed) / float32(turnStatusExitDur))
				oldAlpha.Set(1 - p)
				oldPose.Set(s.Transform{Y: -3 * p})
			} else if oldText.Peek() != "" {
				clearGhost()
			}
			if elapsed < turnStatusEnterDur {
				p := motion.EaseOut(float32(elapsed) / float32(turnStatusEnterDur))
				newAlpha.Set(0.45 + 0.55*p)
				newPose.Set(s.Transform{Y: 3 * (1 - p)})
				return true
			}
			newAlpha.Set(1)
			newPose.Set(s.Transform{})
			stopLoop = nil
			return false
		})
		stopLoop = loop.Stop
	})
}

func (a *groupTurnAnchor) bindEditRow(seq int64, el ui.Element) {
	a.editRowSeq, a.editRowEl = seq, el
}

func (a *groupTurnAnchor) editRowTopInContent(seq int64) (float32, bool) {
	if !a.contentEl.Valid() || !a.editRowEl.Valid() || a.editRowSeq != seq {
		return 0, false
	}
	return max(0, a.editRowEl.Bounds().Y-a.contentEl.Bounds().Y), true
}

func (a *groupTurnAnchor) bindUserRow(seq int64, el ui.Element) {
	if seq <= 0 {
		return
	}
	if a.userRows == nil {
		a.userRows = make(map[int64]ui.Element)
	}
	a.userRows[seq] = el
	ui.OnCleanup(func() {
		if a.userRows[seq] == el {
			delete(a.userRows, seq)
		}
	})
}

func (a *groupTurnAnchor) userRowTopInContent(seq int64) (float32, bool) {
	if !a.contentEl.Valid() || seq <= 0 {
		return 0, false
	}
	el, ok := a.userRows[seq]
	if !ok || !el.Valid() {
		return 0, false
	}
	if el.LayoutBounds().H <= 0 {
		return 0, false
	}
	return max(0, el.LayoutBounds().Y-a.contentEl.LayoutBounds().Y), true
}

func (a *groupTurnAnchor) realContentH() float32 {
	if !a.contentEl.Valid() {
		return 0
	}
	return a.contentEl.Bounds().H
}

func (a *groupTurnAnchor) viewH() float32 {
	if a.listEl == nil || !a.listEl.Valid() {
		return 0
	}
	return a.listEl.Bounds().H
}

// retargetMinHeight 按当前列表视口高度重算锚定最小高；非滑行期若内容已填满新目标空间则立即收掉留白并恢复跟随。
func (a *groupTurnAnchor) retargetMinHeight(curMin, realH float32) (float32, bool) {
	viewH := a.viewH()
	if viewH <= 0.5 {
		return curMin, false
	}
	targetSpace := layout.ComputeTurnAnchorTargetSpace(viewH, composerGap)
	if targetSpace <= 0.5 {
		if !a.gliding {
			a.clear()
			if a.follow != nil && !a.follow.Peek() {
				a.follow.Set(true)
			}
			return 0, true
		}
		return curMin, false
	}
	if top, ok := a.userRowTopInContent(a.seq); ok && math.Abs(float64(top-a.bubbleTopY)) > 0.5 {
		// 异步刷新期间 startForMessage 读取的 realContentH 可能已含新增高度，用已布局行顶边校准。
		a.bubbleTopY = top
	}
	wantMin := a.bubbleTopY + targetSpace
	if !a.gliding && realH >= wantMin-0.5 {
		a.clear()
		if a.follow != nil && !a.follow.Peek() {
			a.follow.Set(true)
		}
		return 0, true
	}
	if math.Abs(float64(wantMin-curMin)) > 0.5 {
		a.minHeight.Set(wantMin)
		return wantMin, false
	}
	return curMin, false
}
