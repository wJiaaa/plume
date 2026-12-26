// avatar.go 渲染圆形动物头像、4×4 头像选择浮层、群聊回复状态扫光短语（buildTurnStatus）以及群聊虚拟列表行分发与活跃回合锚定。
package bots

import (
	"math"
	"slices"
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
	overlay.PopoverHost(spec.open.Get, func() {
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
				s.Background(s.Palette.Surface),
				s.BorderColor(theme.ColorOf(r, ring)),
			).Children(func() {
				ui.Text(func() string {
					if extra := len(keys()) - 3; extra > 0 {
						return "+" + strconv.Itoa(extra)
					}
					return ""
				}).Style(
					s.FontSize(9), s.FontWeight(theme.WeightSemibold), s.SingleLine(true),
					s.TextColor(s.Palette.TextMuted),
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

func (a *groupTurnAnchor) bindTurnMetrics(segID uint64) {
	a.turnSegID = segID
	a.turnRowH, a.turnContentH = 0, 0
}

func (a *groupTurnAnchor) unbindTurnMetrics(segID uint64) {
	if a.turnSegID == segID {
		a.turnSegID = 0
		a.turnRowH, a.turnContentH = 0, 0
	}
}

func (a *groupTurnAnchor) setTurnRowH(segID uint64, h float32) {
	if a.turnSegID == segID {
		a.turnRowH = h
	}
}

func (a *groupTurnAnchor) setTurnContentH(segID uint64, h float32) {
	if a.turnSegID == segID {
		a.turnContentH = h
	}
}

func (a *groupTurnAnchor) viewH() float32 {
	if a.listEl == nil || !a.listEl.Valid() {
		return 0
	}
	return a.listEl.Bounds().H
}

// columnWidth 返回群聊正文列可用宽度（与虚拟列表行的水平内边距与最大宽约束一致），供原地编辑框测宽复用。
func (a *groupTurnAnchor) columnWidth() float32 {
	if a.listEl == nil || !a.listEl.Valid() {
		return 0
	}
	w := a.listEl.Bounds().W - 2*theme.Space24
	if w <= 0 {
		return 0
	}
	return min(w, timelineMaxWidth)
}

// retargetMinHeight 按当前列表视口高度重算活跃回合最小高；非滑行期若活跃回合内容已填满目标空间则收掉留白并恢复跟随。
func (a *groupTurnAnchor) retargetMinHeight(curMin float32, live bool) (float32, bool) {
	viewH := a.viewH()
	if viewH <= 0.5 {
		return curMin, false
	}
	targetSpace := layout.ComputeTurnAnchorTargetSpace(viewH, composerGap)
	if targetSpace <= 0.5 || (!a.gliding && a.turnContentH >= targetSpace-0.5) {
		if !a.gliding {
			if !live {
				a.clear()
			} else if curMin != 0 {
				a.minHeight.Set(0)
			}
			if a.follow != nil && !a.follow.Peek() {
				a.follow.Set(true)
			}
			return 0, true
		}
		return curMin, false
	}
	if math.Abs(float64(targetSpace-curMin)) > 0.5 {
		a.minHeight.Set(targetSpace)
		return targetSpace, false
	}
	return curMin, false
}

// syncGlide 跟随视口高度/maxY 变化重设终点，滑行结束后恢复 FollowEnd，并在冻结上滚与活跃回合填满时回收最小高。
func (a *groupTurnAnchor) syncGlide(now time.Time) {
	if a.seq <= 0 || a.listEl == nil || !a.listEl.Valid() || a.scroll == nil {
		return
	}
	curY, curMax := ui.Untrack(a.scroll.Y), ui.Untrack(a.scroll.MaxY)
	// Target 在布局尚未应用 ScrollTo 时即返回 true，防止首帧布局测量误把刚启动的滑行判停。
	targetActive := ui.Untrack(func() bool {
		_, _, ok := a.scroll.Target()
		return ok
	})
	scrolling := ui.Untrack(a.scroll.Scrolling) || targetActive
	live := a.isTurnLive != nil && ui.Untrack(a.isTurnLive)
	curMin := a.minHeight.Peek()

	if a.gliding {
		curMin, _ = a.retargetMinHeight(curMin, live)
		if !scrolling {
			dist := curMax - curY
			atEnd := ui.Untrack(a.listEl.AtEnd)
			if !now.Before(a.glideEndAt) || atEnd || dist <= 1 {
				a.gliding = false
				if !a.frozen && (dist > 1 || !atEnd) {
					a.listEl.ScrollToEnd()
				}
				if !a.frozen && curMin > 0.5 {
					a.retargetMinHeight(curMin, live)
				}
			}
			return
		}
		if a.glideGoal < 0 {
			a.glideGoal = curMax
			return
		}
		if math.Abs(float64(curMax-a.glideGoal)) > float64(layout.TurnAnchorRetargetDelta) {
			if rem := a.glideEndAt.Sub(now); rem > 16*time.Millisecond {
				a.glideGoal = curMax
				a.scroll.ScrollTo(0, math.MaxFloat32, ui.Animation{Duration: rem, Ease: theme.EasePlumeOut})
			}
		}
		return
	}

	if a.frozen {
		if curMin <= 0.5 {
			if !live {
				a.clear()
			}
		} else if curMax > 0.5 {
			rowH := a.turnRowH
			if rowH <= 0.5 {
				rowH = curMin
			}
			visibleH := max(0, rowH-max(0, curMax-curY))
			nextMin := min(curMin, visibleH)
			if nextMin <= 0.5 || (a.turnContentH > 0.5 && nextMin <= a.turnContentH+0.5) {
				if !live {
					a.clear()
				} else {
					a.minHeight.Set(0)
				}
			} else if math.Abs(float64(nextMin-curMin)) > 0.5 {
				a.minHeight.Set(nextMin)
			}
		}
		return
	}
	if curMin > 0.5 {
		if _, cleared := a.retargetMinHeight(curMin, live); cleared {
			return
		}
	} else if !live {
		a.clear()
	}
}

func (c *groupConv) anchorSegIndex(segs []timelineSeg, anchorSeq int64) int {
	for i := len(segs) - 1; i >= 0; i-- {
		if e, ok := c.rowEntryByID(segs[i].id); ok && e.hasMsg && e.msg.Author == authorUser && e.msg.Seq == anchorSeq {
			return i
		}
	}
	return -1
}

// timelineListIDs 返回供原生虚拟 ui.List 消费的稳定段 ID 切片：历史段独立虚拟化，仅当前活跃回合聚合成末尾锚定行。
func (t *timeline) timelineListIDs(anc *groupTurnAnchor, mergeQueued func() string) []uint64 {
	c := t.c
	_ = c.rev.Get()
	segs := c.timelineSegs()
	if len(segs) == 0 {
		if c.loaded && len(c.msgs) == 0 {
			return []uint64{timelineRowEmpty}
		}
		return nil
	}
	if anchorSeq := anc.seqSig.Get(); anchorSeq > 0 {
		if anchorIdx := c.anchorSegIndex(segs, anchorSeq); anchorIdx > 0 {
			out := make([]uint64, anchorIdx+1)
			for i := range anchorIdx {
				out[i] = segs[i].id
			}
			out[anchorIdx] = segs[anchorIdx].id | timelineRowAnchorBit
			return out
		}
	}
	hasQueued := mergeQueued() != ""
	out := make([]uint64, len(segs), len(segs)+1)
	for i, sg := range segs {
		out[i] = sg.id
	}
	if hasQueued {
		out = append(out, timelineRowQueued)
	}
	return out
}

func (t *timeline) buildRowFrame(children func()) {
	ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(0, theme.Space24)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.MaxWidth(timelineMaxWidth)).Children(children)
	})
}

func (t *timeline) buildVirtualRow(id uint64, anc *groupTurnAnchor, mergeQueued func() string) {
	switch {
	case id == timelineRowEmpty:
		t.buildRowFrame(t.buildEmpty)
	case id == timelineRowQueued:
		t.buildRowFrame(func() { t.buildQueued(mergeQueued) })
	case id&timelineRowAnchorBit != 0:
		t.buildAnchoredTurn(id&^timelineRowAnchorBit, anc, mergeQueued)
	default:
		t.buildRowFrame(func() { t.buildTimelineSegByID(id) })
	}
}

// buildAnchoredTurn 仅对当前活跃回合保留单一最小高度聚合容器，避免历史消息流退出虚拟化。
func (t *timeline) buildAnchoredTurn(anchorSegID uint64, anc *groupTurnAnchor, mergeQueued func() string) {
	c := t.c
	anc.bindTurnMetrics(anchorSegID)
	ui.OnCleanup(func() { anc.unbindTurnMetrics(anchorSegID) })
	turnIDs := ui.NewMemoFunc(func() []uint64 {
		_ = c.rev.Get()
		anchorSeq := anc.seqSig.Get()
		if anchorSeq <= 0 {
			return nil
		}
		// 仅在锚定仍属于本段时透出子段，防止切到下一轮锚定时将要卸载的旧容器幽灵挂载新气泡。
		if e, ok := c.rowEntryByID(anchorSegID); !ok || !e.hasMsg || e.msg.Seq != anchorSeq {
			return nil
		}
		segs := c.timelineSegs()
		_, idx, ok := c.segByID(anchorSegID)
		if !ok {
			return nil
		}
		out := make([]uint64, len(segs)-idx)
		for i, sg := range segs[idx:] {
			out[i] = sg.id
		}
		return out
	}, slices.Equal)
	t.buildRowFrame(func() {
		outer := ui.Column().Key("bots-tl-anchor-"+c.gid).Style(
			s.Width(s.Fill),
			s.MinHeight(func() s.Length { return s.Px(anc.minHeight.Get()) }),
		)
		outerSz := outer.Size()
		firstOuter := true
		ui.Watch(func() float32 { return outerSz.Get().Height }, func(h, _ float32) {
			if firstOuter {
				firstOuter = false
				return
			}
			anc.setTurnRowH(anchorSegID, h)
		})
		outer.Children(func() {
			inner := ui.Column().Key("bots-tl-turn-" + c.gid).Style(s.Width(s.Fill))
			innerSz := inner.Size()
			firstInner := true
			ui.Watch(func() float32 { return innerSz.Get().Height }, func(h, _ float32) {
				if firstInner {
					firstInner = false
					return
				}
				anc.setTurnContentH(anchorSegID, h)
				if ctx := ui.Current(); ctx != nil {
					anc.syncGlide(ctx.Now())
				}
			})
			inner.Children(func() {
				ui.For(turnIDs, func(id uint64) uint64 { return id }, t.buildTimelineSegByID)
				ui.Show(func() bool { return mergeQueued() != "" }, func() { t.buildQueued(mergeQueued) })
			})
		})
	})
}

// releaseUnmountedItems 在流式段因上翻离开底部或卸载离屏时放行 settled/heightSettled，
// 避免停表旧段占住 activeSpeakerID 阻塞后续成员；已落库项同步转静态防止重挂重放。
func (c *groupConv) releaseUnmountedItems(items []uint64) {
	released := false
	for _, id := range items {
		e, ok := c.rowEntryByID(id)
		if !ok || !e.liveAtMount {
			continue
		}
		changed := false
		if e.settled != nil && !e.settled.Peek() {
			e.settled.Set(true)
			changed = true
		}
		if e.heightSettled != nil && !e.heightSettled.Peek() {
			e.heightSettled.Set(true)
			changed = true
		}
		if !e.displayStarted {
			e.displayStarted = true
			changed = true
		}
		if e.hasMsg && e.doneInDisplay() {
			e.liveAtMount = false
			changed = true
		}
		if changed {
			released = true
		}
	}
	if released {
		c.invalidateSegs()
	}
}

// releaseDetachedLiveItems 在群聊时间线整体卸载后释放遗留流式段状态，避免切回上滚残显「回复中」。
func (c *groupConv) releaseDetachedLiveItems() {
	if c.rows == nil || (c.anchor != nil && c.anchor.listEl != nil) {
		return
	}
	ids := make([]uint64, 0, len(c.rows.entries))
	for id, e := range c.rows.entries {
		if e.liveAtMount {
			ids = append(ids, id)
		}
	}
	c.releaseUnmountedItems(ids)
}

// demoteDoneLiveSeg 将段内已完成展示的已落库项转为静态渲染态，避免虚拟列表重挂时重入流式节拍器。
func (c *groupConv) demoteDoneLiveSeg(segID uint64) {
	sg, _, ok := c.segByID(segID)
	if !ok {
		return
	}
	for _, id := range sg.items {
		if e, exists := c.rowEntryByID(id); exists && e.liveAtMount && e.hasMsg && e.doneInDisplay() {
			e.liveAtMount = false
		}
	}
}
