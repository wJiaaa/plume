// projects_worktree_chip.go 实现工作区状态栏中的本体原生工作树芯片（分支与基线距离标、建树失败警告图标及原话浮层），
// 直接订阅工作区/运行态/会话信号并直连 *wt.Coordinator，每窗格每会话持有独立状态与菜单锚点。
package projects

import (
	"context"
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit/pane"
	wt "plume/internal/core/workspace/gitutil/worktree"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type wtChipMenuNote struct {
	tone    string // "ok" | "warn"
	text    string
	archive bool
}

type wtChipState struct {
	view      *view
	slotKey   string
	sessionID string

	// 主线程独占状态与响应式信号（严禁加锁）。
	disposed     bool
	statusReqGen uint64
	snap         wt.WorktreeRiskSnapshot
	hasSnap      bool
	probed       bool
	running      bool
	archived     bool
	failErrNote  string
	menuNote     *wtChipMenuNote
	menuAnchor   ui.Element
	failAnchor   ui.Element

	statusRev *ui.Signal[uint64]
	menuRev   *ui.Signal[uint64]
	menuOpen  *ui.Signal[bool]
	failOpen  *ui.Signal[bool]
	busyKind  *ui.Signal[string]
}

func (a *view) newWorktreeChipState(paneID, sid string) *wtChipState {
	slotKey := sid
	if paneID != "" {
		slotKey = paneID + ":" + sid
	}
	st := &wtChipState{
		view:      a,
		slotKey:   slotKey,
		sessionID: sid,
		running:   a.app.IsRunning(sid),
		statusRev: ui.NewSignal[uint64](0),
		menuRev:   ui.NewSignal[uint64](0),
		menuOpen:  ui.NewSignal(false),
		failOpen:  ui.NewSignal(false),
		busyKind:  ui.NewSignal(""),
	}
	if sum, ok := a.app.FindSession(sid); ok {
		st.archived = sum.Archived
	}
	st.syncFromCoordinatorCache()
	return st
}

type wtChipRenderKey struct {
	kind       uint8 // 0=hidden, 1=failed, 2=active
	branch     string
	detached   bool
	conflicted bool
	ahead      int
	behind     int
	uiSize     float32
}

// buildNativeWorktreeChip 在已有会话的工作区状态栏中渲染原生工作树芯片、建树失败 Popover 与下拉操作菜单。
func (a *view) buildNativeWorktreeChip(cp *pane.ChatPane, paneID, sid string) {
	if a.host.Worktree == nil || strings.TrimSpace(sid) == "" {
		return
	}
	r := theme.Reader()
	st := a.newWorktreeChipState(paneID, sid)
	st.bindSignals()

	ui.DynamicOn(st.currentRenderKey, func(ck wtChipRenderKey) {
		switch ck.kind {
		case 1:
			st.buildCreateFailedChip(cp, r)
		case 2:
			st.buildWorktreeChip(cp, r, ck.branch, ck.detached, ck.conflicted, ck.ahead, ck.behind, ck.uiSize)
		}
	})

	overlay.PopoverHost(func() bool {
		_ = st.statusRev.Get()
		return st.failOpen.Get() && st.hasSnap && strings.TrimSpace(st.snap.Record.Error) != "" && !st.snap.Record.HasActiveWorktree()
	}, func() {
		st.buildCreateFailedPopover(r)
	})

	overlay.PopoverHost(func() bool {
		_ = st.statusRev.Get()
		return st.menuOpen.Get() && st.hasSnap && st.snap.Record.HasActiveWorktree()
	}, func() {
		st.buildWorktreeMenuPopover(r)
	})
}

func (st *wtChipState) bindSignals() {
	a := st.view
	sid := st.sessionID
	ui.OnCleanup(func() {
		st.disposed = true
	})

	hasAsyncDispatch := a.app.RT != nil && a.app.RT.DispatchFn() != nil
	// 首次挂载先零 I/O 渲染缓存快照，并在具备异步派发器时立即后台探测一次实时分支与 ↑/↓ 基线计数
	// （无头同步测试无 DispatchFn 时跳过反应体内同步探测，避免在 ui.DynamicOn 构建帧里直接写信号）。
	if hasAsyncDispatch && st.hasSnap && st.snap.Record.HasActiveWorktree() {
		st.probeLiveStatus()
	}

	// 订阅工作区/工作树变更信号：纯内存同步最新快照，仅在尚未探测过且具备异步派发器时补发一次后台探测。
	firstWS := true
	ui.Watch(a.app.Workspace.WatchWorkspaceRev, func(_, _ uint64) {
		if firstWS {
			firstWS = false
			return
		}
		if st.disposed {
			return
		}
		st.refreshFromCacheAndBump()
		if hasAsyncDispatch && st.hasSnap && st.snap.Record.HasActiveWorktree() && !st.probed {
			st.probeLiveStatus()
		}
	})

	// 订阅回合运行态与会话归档态，即时刷新菜单禁用说明与归档按钮可见性。
	firstRun := true
	ui.Watch(func() [2]uint64 {
		return [2]uint64{a.app.SessionSignal(sid).WatchRunning(), a.app.SidebarSignals().WatchSessions()}
	}, func(_, _ [2]uint64) {
		if firstRun {
			firstRun = false
			return
		}
		if st.disposed {
			return
		}
		prevRunning := st.running
		prevArchived := st.archived
		nextRunning := a.app.IsRunning(sid)
		nextArchived := st.archived
		if sum, ok := a.app.FindSession(sid); ok {
			nextArchived = sum.Archived
		}
		if nextRunning != prevRunning || nextArchived != prevArchived {
			st.running = nextRunning
			st.archived = nextArchived
			if nextArchived != prevArchived {
				st.refreshFromCacheAndBump()
			} else {
				st.bumpMenu()
			}
			// 回合结束或归档态变化后异步刷新实时分支/脏树状态，保持 ↑/↓ 计数与合并可用性即时同步。
			if hasAsyncDispatch && st.hasSnap && st.snap.Record.HasActiveWorktree() &&
				((prevRunning && !nextRunning) || nextArchived != prevArchived) {
				st.probeLiveStatus()
			}
		}
	})
}

func (st *wtChipState) currentRenderKey() wtChipRenderKey {
	_ = st.statusRev.Get()
	uiSize := st.uiFontSize()
	if !st.hasSnap {
		return wtChipRenderKey{}
	}
	rec := st.snap.Record
	if strings.TrimSpace(rec.Error) != "" && !rec.HasActiveWorktree() {
		return wtChipRenderKey{kind: 1, uiSize: uiSize}
	}
	if !rec.HasActiveWorktree() {
		return wtChipRenderKey{}
	}
	detached := st.snap.Detached || (st.probed && !st.snap.Probe.Exists)
	conflicted := !detached && st.snap.Conflicted
	branch := wtFirstNonEmpty(rec.Branch, st.snap.Probe.CurrentBranch)
	return wtChipRenderKey{
		kind:       2,
		branch:     branch,
		detached:   detached,
		conflicted: conflicted,
		ahead:      st.snap.UnmergedCount,
		behind:     st.snap.BehindCount,
		uiSize:     uiSize,
	}
}

func (st *wtChipState) uiFontSize() float32 {
	if sz := st.view.app.Prefs.FontSizeValue(); sz > 0 {
		return sz
	}
	return theme.FontTitle
}

func (st *wtChipState) bumpStatus() {
	st.statusRev.Set(st.statusRev.Peek() + 1)
}

func (st *wtChipState) bumpMenu() {
	st.menuRev.Set(st.menuRev.Peek() + 1)
}

func (st *wtChipState) syncFromCoordinatorCache() {
	coord := st.view.host.Worktree
	if coord == nil || st.sessionID == "" {
		st.hasSnap = false
		st.snap = wt.WorktreeRiskSnapshot{}
		return
	}
	if snap, ok := coord.SnapshotOf(st.sessionID); ok {
		st.snap = snap
		st.hasSnap = true
		if !snap.ProbedAt.IsZero() || snap.Probe.Exists || snap.Detached || snap.Probe.BranchExists || snap.Probe.BaseExists {
			st.probed = true
		}
		return
	}
	if rec, ok := coord.LookupRecord(st.sessionID); ok {
		coord.SetRecordSnapshot(st.sessionID, rec, nil)
		if snap, exists := coord.SnapshotOf(st.sessionID); exists {
			st.snap = snap
			st.hasSnap = true
			return
		}
	}
	st.hasSnap = false
	st.snap = wt.WorktreeRiskSnapshot{}
}

func (st *wtChipState) refreshFromCacheAndBump() {
	st.syncFromCoordinatorCache()
	if (!st.hasSnap || !st.snap.Record.HasActiveWorktree()) && st.menuOpen.Peek() {
		st.menuOpen.Set(false)
	}
	if (!st.hasSnap || strings.TrimSpace(st.snap.Record.Error) == "") && st.failOpen.Peek() {
		st.failOpen.Set(false)
	}
	st.bumpStatus()
	st.bumpMenu()
}

func (st *wtChipState) runAsync(timeout time.Duration, work func(ctx context.Context) error, onDone func(error)) {
	if work == nil {
		return
	}
	baseCtx := context.Background()
	rt := st.view.app.RT
	if rt != nil && rt.LifeCtx != nil {
		baseCtx = rt.LifeCtx
	}
	if rt == nil || rt.DispatchFn() == nil {
		ctx, cancel := context.WithTimeout(baseCtx, timeout)
		err := work(ctx)
		cancel()
		if onDone != nil {
			onDone(err)
		}
		return
	}
	rt.Spawn(func() {
		ctx, cancel := context.WithTimeout(baseCtx, timeout)
		err := work(ctx)
		cancel()
		rt.Dispatch(func() {
			if onDone != nil {
				onDone(err)
			}
		})
	})
}

func (st *wtChipState) probeLiveStatus() {
	coord := st.view.host.Worktree
	if st.disposed || coord == nil || st.sessionID == "" {
		return
	}
	st.statusReqGen++
	gen := st.statusReqGen
	sid := st.sessionID
	var (
		snap wt.WorktreeRiskSnapshot
		ok   bool
	)
	st.runAsync(10*time.Second, func(ctx context.Context) error {
		var err error
		snap, ok, err = coord.ProbeAndCache(ctx, sid)
		if err != nil {
			return err
		}
		if !ok {
			snap, ok = coord.SnapshotOf(sid)
		}
		return nil
	}, func(err error) {
		if st.disposed || gen != st.statusReqGen || err != nil {
			return
		}
		st.snap = snap
		st.hasSnap = ok
		st.probed = true
		st.running = st.view.app.IsRunning(sid)
		if sum, found := st.view.app.FindSession(sid); found {
			st.archived = sum.Archived
		}
		if (!ok || !snap.Record.HasActiveWorktree()) && st.menuOpen.Peek() {
			st.menuOpen.Set(false)
		}
		if (!ok || strings.TrimSpace(snap.Record.Error) == "") && st.failOpen.Peek() {
			st.failOpen.Set(false)
		}
		st.bumpStatus()
		st.bumpMenu()
	})
}

func (st *wtChipState) buildCreateFailedChip(cp *pane.ChatPane, r ui.Reader[theme.Palette]) {
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:              paneScopedKey(cp, "wt-fail-chip-"+st.sessionID),
		Label:            locales.WtFailedTitle,
		Tooltip:          locales.WtFailedTitle,
		TooltipPlacement: theme.TooltipTop,
		Tone:             primitive.ToneBare,
		Radius:           primitive.RadiusBtn,
		Height:           24,
		Padding:          s.Padding(0, 7),
		Align:            s.Center,
		ShrinkZero:       true,
		Expanded:         st.failOpen.Get,
		Ref:              &st.failAnchor,
		ExtraStyle: []s.Attr{
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(
					s.Background(s.Transparent),
					s.TextColor(cur.Warning),
					s.Hover(s.Background(cur.CardHover)),
					s.When(st.failOpen, s.Background(cur.CardHover)),
					theme.HoverAttr(cur.Animating),
				)
			}),
		},
		OnClick: func() {
			next := !st.failOpen.Peek()
			if next {
				st.menuOpen.Set(false)
				st.failErrNote = ""
			}
			st.failOpen.Set(next)
			st.bumpMenu()
		},
		Children: func(_ primitive.InteractiveState) {
			action.AnimatedIconGroup("wt-fail-ico-"+st.slotKey, icons.CircleAlert, 14, s.Color{})
		},
	})
}

func (st *wtChipState) buildCreateFailedPopover(r ui.Reader[theme.Palette]) {
	if !st.failOpen.Peek() {
		return
	}
	closeFail := func() {
		st.failOpen.Set(false)
		st.bumpMenu()
	}
	overlay.Popover(overlay.PopoverSpec{
		Key:       "wt-fail-popover-" + st.slotKey,
		Anchor:    st.failAnchor,
		Placement: overlay.PlacementTop,
		Align:     overlay.AlignStart,
		Width:     overlay.PopoverWidthWide,
		Surface:   overlay.SurfacePanel,
		NoScroll:  true,
		Role:      ui.RoleDialog,
		Label:     locales.WtFailedTitle,
		OnClose:   closeFail,
		Body: func(ui.Element) {
			type failBodyKey struct {
				errText string
				errNote string
				busy    string
				uiSize  float32
			}
			ui.DynamicOn(func() failBodyKey {
				_ = st.statusRev.Get()
				_ = st.menuRev.Get()
				return failBodyKey{
					errText: strings.TrimSpace(st.snap.Record.Error),
					errNote: st.failErrNote,
					busy:    st.busyKind.Get(),
					uiSize:  st.uiFontSize(),
				}
			}, func(k failBodyKey) {
				if k.errText == "" {
					return
				}
				inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })

				ui.Column().Style(s.Width(s.Fill), s.Padding(10, 12), s.Gap(6)).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
						ui.Icon(icons.CircleAlert).Style(s.Width(13), s.Height(13), s.TextColor(s.Palette.Warning), s.NoShrink(true))
						ui.Text(locales.WtFailedTitle).Style(
							s.FontSize(k.uiSize), s.TextColor(s.Palette.Text), s.SingleLine(true),
						)
					})
					ui.Text(locales.WtFailedDetail).Style(
						s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(s.Palette.TextMuted),
					)
					ui.Box().Style(s.Width(s.Fill), s.MaxHeight(68), s.Overflow(s.Clip)).Children(func() {
						ui.Text(k.errText).Style(
							s.Font("monospace"), s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(inkFaint),
						)
					})
					if k.errNote != "" {
						ui.Text(k.errNote).Style(
							s.FontSize(theme.FontCaption), s.LineHeight(1.35), s.TextColor(s.Palette.Danger),
						)
					}
					ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Padding(2, 0, 0, 0)).Children(func() {
						action.Button(action.ButtonSpec{
							Key:      "wt-fail-clear-" + st.slotKey,
							Label:    locales.WtCreateFailedDismiss,
							Tone:     action.ToneGhost,
							Size:     action.SizeXS,
							Disabled: func() bool { return st.busyKind.Get() != "" },
							OnClick:  st.runClearError,
						})
					})
				})
			})
		},
	})
}

func (st *wtChipState) buildWorktreeChip(
	cp *pane.ChatPane,
	r ui.Reader[theme.Palette],
	branch string,
	detached, conflicted bool,
	ahead, behind int,
	baseFontSize float32,
) {
	chipSize := max(float32(12), baseFontSize-1)
	markSize := max(float32(11), chipSize-1.5)
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })

	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:              paneScopedKey(cp, "wt-chip-"+st.sessionID),
		Label:            func() string { return branch },
		Tooltip:          func() string { return locales.WtChipTip(branch) },
		TooltipPlacement: theme.TooltipTop,
		Tone:             primitive.ToneBare,
		Radius:           primitive.RadiusBtn,
		Height:           24,
		Padding:          s.Padding(0, 8),
		Align:            s.Center,
		Expanded:         st.menuOpen.Get,
		Ref:              &st.menuAnchor,
		ExtraStyle: []s.Attr{
			s.MinWidth(0),
			s.Shrink(1),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(
					s.Background(s.Transparent),
					s.TextColor(cur.InkMuted),
					s.Hover(s.Background(cur.CardHover), s.TextColor(cur.Ink)),
					s.When(st.menuOpen, s.Background(cur.CardHover), s.TextColor(cur.Ink)),
					theme.HoverAttr(cur.Animating),
				)
			}),
		},
		OnClick: func() {
			next := !st.menuOpen.Peek()
			if next {
				st.failOpen.Set(false)
				st.menuNote = nil
				st.menuOpen.Set(true)
				st.bumpMenu()
				st.probeLiveStatus()
				return
			}
			st.menuOpen.Set(false)
			st.bumpMenu()
		},
		Children: func(_ primitive.InteractiveState) {
			ui.Row().Style(s.Align(s.Center), s.Gap(5), s.MinWidth(0)).Children(func() {
				action.AnimatedIconGroup("wt-chip-ico-"+st.slotKey, icons.GitFork, 14, s.Color{})
				nameAttrs := []s.Attr{
					s.FontSize(chipSize),
					s.FontWeight(theme.WeightRegular),
					s.MaxWidth(180),
					s.SingleLine(true),
					s.MinWidth(0),
				}
				if detached {
					nameAttrs = append(nameAttrs, s.TextColor(inkFaint))
				}
				ui.Text(branch).Style(nameAttrs...)
				if ahead > 0 || behind > 0 || conflicted {
					ui.Row().Style(s.Align(s.Center), s.Gap(4), s.NoShrink(true)).Children(func() {
						if ahead > 0 {
							ui.Text(fmt.Sprintf("↑%d", ahead)).Style(
								s.FontSize(markSize),
								s.TextColor(inkFaint),
								s.FontFeatures("tnum"),
								s.SingleLine(true),
							)
						}
						if behind > 0 {
							ui.Text(fmt.Sprintf("↓%d", behind)).Style(
								s.FontSize(markSize),
								s.TextColor(inkFaint),
								s.FontFeatures("tnum"),
								s.SingleLine(true),
							)
						}
						if conflicted {
							ui.Icon(icons.CircleAlert).Style(
								s.Width(12), s.Height(12), s.TextColor(s.Palette.Warning), s.NoShrink(true),
							)
						}
					})
				}
				action.DropdownChevron("wt-chip-chev-"+st.slotKey, st.menuOpen, 12, inkFaint)
			})
		},
	})
}

func wtFirstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
