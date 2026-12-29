// find_overlay.go 实现会话内查找浮条宿主挂载、跨窗格匹配跳转与列表行定位。
package viewport

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/form"
)

// FindSnap 为会话内查找跳转提供虚拟列表行与窗口边界的最小只读投影。
type FindSnap struct {
	ListItems       []statetranscript.TranscriptItem
	AnchoredItems   []statetranscript.TranscriptItem
	TurnAnchorIdx   int
	TurnAnchorMsgID int
	TotalRounds     int
	RoundWeights    []int
}

// FindTranscriptRowIndex 在当前虚拟列表行（含锚定回合子项）中定位匹配项所在列表下标。
func FindTranscriptRowIndex(sn FindSnap, match pane.ChatFindMatch) int {
	for idx, it := range sn.ListItems {
		if it.Key == match.ItemKey {
			return idx
		}
	}
	if sn.TurnAnchorMsgID > 0 && sn.TurnAnchorIdx >= 0 && sn.TurnAnchorIdx < len(sn.ListItems) {
		for _, it := range sn.AnchoredItems {
			if it.Key == match.ItemKey {
				return sn.TurnAnchorIdx
			}
		}
	}
	for idx, it := range sn.ListItems {
		if it.Msg != nil && it.Msg.Id == match.MsgID && ((match.IsUser && it.Kind == statetranscript.ItemUser) || (!match.IsUser && it.Kind == statetranscript.ItemReply)) {
			return idx
		}
	}
	return -1
}

// JumpToFindMatch 将视口定位至当前命中的查找结果；命中位于窗外时先展开对应回合窗口并挂起锚点滚动。
func JumpToFindMatch(
	view *state.SessionView,
	vp *statetranscript.TranscriptViewport,
	match pane.ChatFindMatch,
	sn FindSnap,
	bumpWindow func(),
) {
	if vp == nil {
		return
	}
	if match.IsUser && view != nil {
		for _, m := range view.Messages {
			if m != nil && m.Id == match.MsgID {
				m.BubbleExpanded = true
				break
			}
		}
	}
	vp.Returning = false
	FreezeTurnAnchorOnUserScroll(vp)
	if vp.ListEl != nil {
		vp.ListEl.HoldPlace()
	}
	if idx := FindTranscriptRowIndex(sn, match); idx >= 0 {
		vp.PendingJumpMsgID = 0
		vp.PendingAnchorKey = ""
		if vp.ListEl != nil {
			vp.ListEl.ScrollTo(idx, s.Center)
		}
		return
	}
	if len(sn.RoundWeights) > 0 {
		vp.Window.RevealForWeights(match.RoundIdx, sn.RoundWeights)
	} else {
		vp.Window.Reveal(match.RoundIdx, sn.TotalRounds)
	}
	vp.PendingJumpMsgID = 0
	vp.PendingAnchorKey = match.ItemKey
	if bumpWindow != nil {
		bumpWindow()
	}
}

// ChatFindOverlaySpec 描述会话内查找浮条宿主所需的窗格、视口、快照读取与消息扫描回调。
type ChatFindOverlaySpec struct {
	App         *state.App
	View        *state.SessionView
	Pane        *pane.ChatPane
	Viewport    *statetranscript.TranscriptViewport
	ReadSnap    func() FindSnap
	ReadDockW   func() float32
	ReadListW   func() float32
	BumpWindow  func()
	ReadMsgs    func() locales.Messages
	ScanMatches func(query string, msgs locales.Messages) []pane.ChatFindMatch
	MessagesSig func() uint64
}

// BuildChatFindOverlay 按窗格查找开启态条件挂载顶部右上角查找浮条。
func BuildChatFindOverlay(spec ChatFindOverlaySpec) {
	if spec.Pane == nil {
		return
	}
	find := spec.Pane.EnsureFind()
	ui.Show(func() bool {
		_ = find.WatchRev()
		return find.IsOpen()
	}, func() {
		buildChatFindBarMounted(spec, find)
	})
}

func buildChatFindBarMounted(spec ChatFindOverlaySpec, find *pane.ChatFindState) {
	c := ui.Current()
	cp := spec.Pane
	view := spec.View
	vp := spec.Viewport
	sid := paneSessionID(cp, view)
	querySig := ui.NewSignal(find.Query)
	lastQuery := ""
	lastMsgSig := uint64(0)
	scanned := false

	focusInput := func() {
		find.FocusPending = false
		find.SelectAllPending = false
		c.Post(func() {
			if find.IsOpen() && find.InputHandle.Valid() {
				find.InputHandle.Focus()
			}
		})
	}
	syncMatches := func(q string, scrollToActive bool) {
		matches := spec.ScanMatches(q, ui.Untrack(spec.ReadMsgs))
		find.SetMatches(matches, scrollToActive)
		if scrollToActive {
			if act, ok := find.ActiveMatch(); ok {
				JumpToFindMatch(view, vp, act, ui.Untrack(spec.ReadSnap), spec.BumpWindow)
			}
		}
	}
	stepMatch := func(delta int) {
		if act, ok := find.Step(delta); ok {
			JumpToFindMatch(view, vp, act, ui.Untrack(spec.ReadSnap), spec.BumpWindow)
		}
	}
	// 挂载首帧经 c.Post 延迟聚焦与初始扫描，避免在构建体内直接写信号触发 OwnedWrites。
	c.Post(func() {
		if !find.IsOpen() {
			return
		}
		if find.FocusPending {
			focusInput()
		}
		if !scanned {
			scanned = true
			lastQuery = find.Query
			lastMsgSig = spec.MessagesSig()
			if find.Query != "" {
				syncMatches(find.Query, true)
			}
		}
	})

	firstWatch := true
	ui.Watch(func() [2]uint64 {
		var msgRev uint64
		if sig := spec.App.ViewSignal(sid, view); sig != nil {
			msgRev = sig.WatchMessages()
		}
		return [2]uint64{find.WatchRev(), msgRev}
	}, func(_, _ [2]uint64) {
		if firstWatch {
			firstWatch = false
			return
		}
		if !find.IsOpen() {
			return
		}
		if find.Query != querySig.Peek() {
			querySig.Set(find.Query)
		}
		if find.FocusPending {
			focusInput()
		}
		curMsgSig := spec.MessagesSig()
		if !scanned || find.Query != lastQuery || curMsgSig != lastMsgSig {
			queryChanged := !scanned || find.Query != lastQuery
			scanned = true
			lastQuery = find.Query
			lastMsgSig = curMsgSig
			syncMatches(find.Query, queryChanged)
		}
	})

	ui.Box().Key(paneScopedKey(cp, "chat-find-host")).Style(
		s.Position(s.Absolute),
		s.Top(10),
		s.Right(func() s.Length { return s.Px(SafeDockWidth(spec.ReadDockW) + 14) }),
		s.Width(func() s.Length {
			avail := max(float32(220), spec.ReadListW()-SafeDockWidth(spec.ReadDockW)-28)
			return s.Px(min(float32(332), avail))
		}),
		s.ZIndex(36),
	).Children(func() {
		form.FindBar(form.FindBarSpec{
			BarKey:      paneScopedKey(cp, "chat-find-bar"),
			InputKey:    paneScopedKey(cp, "chat-find-input"),
			PrevKey:     paneScopedKey(cp, "chat-find-prev"),
			NextKey:     paneScopedKey(cp, "chat-find-next"),
			CloseKey:    paneScopedKey(cp, "chat-find-close"),
			Query:       querySig,
			Ref:         &find.InputHandle,
			Placeholder: locales.ChatFindPlaceholder,
			PrevLabel:   locales.ChatFindPrev,
			NextLabel:   locales.ChatFindNext,
			CloseLabel:  locales.ChatFindClose,
			AutoFocus:   true,
			Count: func() (int, int) {
				_ = find.WatchRev()
				total := len(find.Matches)
				if total == 0 {
					return 0, 0
				}
				return find.ActiveIdx + 1, total
			},
			ShiftHeld: func() bool {
				if win := spec.App.CurrentWindow(); win != nil {
					return win.ShiftHeld
				}
				return false
			},
			OnChange: func(v string) { find.SetQuery(v) },
			OnPrev:   func() { stepMatch(-1) },
			OnNext:   func() { stepMatch(+1) },
			OnClose:  func() { find.Close() },
		})
	})
}
