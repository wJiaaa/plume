// virtual_list.go 实现虚拟化长列表原语 <PlumeVirtualList> 与内置 BackToBottom 锚点浮钮：
// 列表仅接收行键序列（强制按行键局部订阅信号，避免 QuickJS 整树重算），复用原生滚动物理与边缘渐隐。
package basic

import (
	"encoding/json"
	"math"
	"slices"
	"strings"

	tsx "github.com/egoist/mygo-tsx"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	defaultVirtualRowHeight   float32 = 84
	defaultVirtualOverscan    int     = 2
	virtualBackToBottomThresh float32 = 80
)

// VirtualRowInfo 描述 <PlumeVirtualList> 当前正在挂载的单行身份（行键与下标），
// 经 PlumeHost.virtualRow() 同步暴露给行渲染函数，促使每行独立订阅自身局部信号。
type VirtualRowInfo struct {
	Key   string `json:"key"`
	Index int    `json:"index"`
}

type plumeVirtualListProps struct {
	Key                string    `json:"key,omitempty"`
	Label              string    `json:"label,omitempty"`
	RowKeys            string    `json:"rowKeys,omitempty"`
	Items              string    `json:"items,omitempty"`
	RowHeight          float64   `json:"rowHeight,omitempty"`
	EstimatedRowHeight float64   `json:"estimatedRowHeight,omitempty"`
	Overscan           int       `json:"overscan,omitempty"`
	FollowBottom       bool      `json:"followBottom,omitempty"`
	Unread             bool      `json:"unread,omitempty"`
	ShowBackToBottom   bool      `json:"showBackToBottom,omitempty"`
	EdgeFade           bool      `json:"edgeFade,omitempty"`
	TopPadding         float64   `json:"topPadding,omitempty"`
	BottomPadding      float64   `json:"bottomPadding,omitempty"`
	ScrollToEndSeq     int       `json:"scrollToEndSeq,omitempty"`
	ScrollToTopSeq     int       `json:"scrollToTopSeq,omitempty"`
	ScrollToKey        string    `json:"scrollToKey,omitempty"`
	ScrollToKeySeq     int       `json:"scrollToKeySeq,omitempty"`
	OnFollowChange     func(any) `json:"onFollowChange,omitempty"`
	OnReturnBottom     func()    `json:"onReturnBottom,omitempty"`
	OnScroll           func(any) `json:"onScroll,omitempty"`
}

type virtualScrollEvent struct {
	DX       float64 `json:"dx"`
	DY       float64 `json:"dy"`
	Y        float64 `json:"y"`
	MaxY     float64 `json:"maxY"`
	AtBottom bool    `json:"atBottom"`
}

type virtualKeyScrollSnap struct {
	seq int
	key string
}

func parseVirtualRowKeys(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	var src []string
	if strings.HasPrefix(trimmed, "[") {
		if json.Unmarshal([]byte(trimmed), &src) != nil {
			src = nil
		}
	}
	if src == nil {
		src = strings.Split(trimmed, "\n")
	}
	out := make([]string, 0, len(src))
	seen := make(map[string]struct{}, len(src))
	for _, item := range src {
		k := strings.TrimSpace(item)
		if k == "" {
			continue
		}
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, k)
	}
	return out
}

func mountPlumeVirtualList(p tsx.Props, h Hooks) {
	baseKey := strings.TrimSpace(p.String("key"))
	if baseKey == "" {
		baseKey = nextKey("plume-vlist")
	}
	keysProp := "rowKeys"
	if !p.Has("rowKeys") && p.Has("items") {
		keysProp = "items"
	}
	keysFn := p.StringFunc(keysProp)
	idsMemo := ui.NewMemoFunc(func() []string {
		return parseVirtualRowKeys(keysFn())
	}, slices.Equal)

	followProp := p.Has("followBottom")
	followPropFn := p.BoolFunc("followBottom", false)
	unreadFn := p.BoolFunc("unread", false)
	showBack := p.Bool("showBackToBottom", true)
	edgeFade := p.Bool("edgeFade", true)
	topPad := float32(p.Float("topPadding", 8))
	bottomPad := float32(p.Float("bottomPadding", 24))
	fixedRowH := float32(p.Float("rowHeight", 0))
	estRowH := float32(p.Float("estimatedRowHeight", float64(defaultVirtualRowHeight)))
	if estRowH <= 0 {
		estRowH = defaultVirtualRowHeight
	}
	overscan := p.Int("overscan", defaultVirtualOverscan)
	if overscan < 1 {
		overscan = defaultVirtualOverscan
	}

	onFollowChange := p.Callback("onFollowChange")
	onReturnBottom := p.Callback("onReturnBottom")
	onScroll := p.Callback("onScroll")

	scrollSt := ui.NewScrollState()
	localFollow := ui.NewSignal(followProp && ui.Untrack(followPropFn))
	setFollow := func(next bool) {
		if localFollow.Peek() == next {
			return
		}
		localFollow.Set(next)
		if onFollowChange != nil {
			onFollowChange(next)
		}
	}

	var listEl *ui.ListElement[string, string]
	frame := ui.Column().Key(baseKey+"-frame").Style(
		s.Width(s.Fill), s.Grow(1), s.Shrink(1), s.MinHeight(0),
	)
	p.ApplyStyle(frame)

	frame.Children(func() {
		listWrap := ui.Column().Key(baseKey+"-wrap").Style(
			s.Width(s.Fill), s.Grow(1), s.Shrink(1), s.MinHeight(0), s.Overflow(s.Clip),
		)
		listWrap.Children(func() {
			listEl = ui.List(idsMemo, func(id string) string { return id }, func(id string, row ui.ListRow) {
				info := VirtualRowInfo{Key: id, Index: ui.Untrack(row.Index)}
				if h.PushVirtualRow != nil {
					h.PushVirtualRow(info, p.MountChildren)
					return
				}
				p.MountChildren()
			}).RowStyle(s.Of(s.Radius(0), s.Padding(0))).Overscan(overscan)
			if fixedRowH > 0 {
				listEl.RowHeight(fixedRowH)
			} else {
				listEl.EstimatedRowHeight(estRowH)
			}
			if followProp && ui.Untrack(followPropFn) {
				listEl.FollowEnd()
			}
			if lbl := strings.TrimSpace(p.String("label")); lbl != "" {
				listEl.Label(lbl)
			}
			listEl.Key(baseKey).TrackScroll(scrollSt).Scrollbars(false).Style(
				s.Width(s.Fill), s.Grow(1), s.Shrink(1), s.MinHeight(0),
				s.Padding(topPad, 0, bottomPad, 0),
			)
		})

		attachVirtualListChrome(
			baseKey, listWrap, listEl, scrollSt, localFollow,
			edgeFade, showBack, unreadFn, setFollow, onScroll, onReturnBottom, h,
		)
	})

	bindVirtualListScrollControls(p, listEl, scrollSt, idsMemo, followProp, followPropFn, localFollow)
}

func attachVirtualListChrome(
	baseKey string,
	listWrap ui.Element,
	listEl *ui.ListElement[string, string],
	scrollSt *ui.ScrollState,
	localFollow *ui.Signal[bool],
	edgeFade, showBack bool,
	unreadFn func() bool,
	setFollow func(bool),
	onScroll, onReturnBottom func(...any),
	h Hooks,
) {
	layout.AttachNativeListPhysics(baseKey, listWrap, listEl.Element, scrollSt, layout.NativeScrollOptions{
		ShowBarOnHover: true,
		OnScrollEvent: func(ev ui.ScrollEvent) {
			y := ui.Untrack(scrollSt.Y)
			maxY := ui.Untrack(scrollSt.MaxY)
			atBottom := maxY <= 0 || maxY-y <= 4
			if ev.DY < 0 && !atBottom {
				setFollow(false)
			} else if ev.DY > 0 && atBottom {
				setFollow(true)
			}
			if onScroll != nil {
				onScroll(virtualScrollEvent{
					DX:       float64(ev.DX),
					DY:       float64(ev.DY),
					Y:        float64(y),
					MaxY:     float64(maxY),
					AtBottom: atBottom,
				})
			}
		},
		OnUserDrag: func() { setFollow(false) },
	})

	if edgeFade {
		layout.BuildScrollEdgeFades(layout.ScrollEdgeFadeSpec{
			Key:          baseKey,
			ScrollOffset: scrollSt.Y,
			ContentBelow: func() float32 { return max(0, scrollSt.MaxY()-scrollSt.Y()) },
			AtEnd:        func() bool { return localFollow.Get() || scrollSt.MaxY()-scrollSt.Y() <= 1 },
			BottomMode:   func() layout.BottomEdgeFadeMode { return layout.BottomEdgeFadeDeep },
		})
	}

	if showBack {
		handleReturn := func() {
			h.markTrustedInput()
			setFollow(true)
			if listEl != nil {
				listEl.ScrollToEnd()
			}
			if onReturnBottom != nil {
				onReturnBottom()
			}
		}
		if h.BuildBackToBottom == nil || !h.BuildBackToBottom(baseKey+"-bottom", scrollSt, unreadFn, handleReturn) {
			buildFallbackBackToBottom(baseKey+"-bottom", scrollSt, unreadFn, h.Locale, handleReturn)
		}
	}
}

func bindVirtualListScrollControls(
	p tsx.Props,
	listEl *ui.ListElement[string, string],
	scrollSt *ui.ScrollState,
	idsMemo *ui.Memo[[]string],
	followProp bool,
	followPropFn func() bool,
	localFollow *ui.Signal[bool],
) {
	if followProp {
		first := true
		ui.Watch(followPropFn, func(want, _ bool) {
			if first {
				first = false
				if want && listEl != nil {
					listEl.ScrollToEnd()
				}
				return
			}
			localFollow.Set(want)
			if want && listEl != nil {
				listEl.ScrollToEnd()
			}
		})
	}
	if p.Has("scrollToEndSeq") {
		endSeqFn := p.FloatFunc("scrollToEndSeq", 0)
		appliedEnd := 0
		ui.Watch(func() int { return int(endSeqFn()) }, func(seq, _ int) {
			if seq <= 0 || seq == appliedEnd {
				return
			}
			appliedEnd = seq
			localFollow.Set(true)
			if listEl != nil {
				listEl.ScrollToEnd()
			} else {
				scrollSt.ScrollTo(0, math.MaxFloat32)
			}
		})
	}
	if p.Has("scrollToTopSeq") {
		topSeqFn := p.FloatFunc("scrollToTopSeq", 0)
		appliedTop := 0
		ui.Watch(func() int { return int(topSeqFn()) }, func(seq, _ int) {
			if seq <= 0 || seq == appliedTop {
				return
			}
			appliedTop = seq
			localFollow.Set(false)
			scrollSt.ScrollTo(0, 0)
		})
	}
	if p.Has("scrollToKeySeq") {
		keySeqFn := p.FloatFunc("scrollToKeySeq", 0)
		targetKeyFn := p.StringFunc("scrollToKey")
		appliedKeySeq := 0
		ui.Watch(func() virtualKeyScrollSnap {
			return virtualKeyScrollSnap{seq: int(keySeqFn()), key: strings.TrimSpace(targetKeyFn())}
		}, func(cur, _ virtualKeyScrollSnap) {
			if cur.seq <= 0 || cur.seq == appliedKeySeq || cur.key == "" || listEl == nil {
				return
			}
			ids := ui.Untrack(idsMemo.Get)
			if idx := slices.Index(ids, cur.key); idx >= 0 {
				appliedKeySeq = cur.seq
				localFollow.Set(false)
				listEl.ScrollTo(idx, s.Start)
			}
		})
	}
}

func buildFallbackBackToBottom(key string, scroll *ui.ScrollState, unread func() bool, localeFn func() string, onReturn func()) {
	pal := theme.Reader()
	away := func() bool { return scroll.MaxY()-scroll.Y() > virtualBackToBottomThresh }
	readMsgs := func() locales.Messages {
		if localeFn != nil {
			return locales.In(localeFn())
		}
		return locales.In(locales.ActiveLocale())
	}
	ui.Row().Key(key+"-wrap").Style(
		s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(theme.Space12),
		s.Height(32), s.Justify(s.Center), s.ZIndex(30),
	).PassThrough(true).Children(func() {
		ui.Show(away, func() {
			ui.Box().Style(s.Position(s.Relative)).Children(func() {
				action.IconButton(action.IconSpec{
					Key:      key,
					Icon:     icons.ArrowDown,
					Label:    func() string { return readMsgs().ChatScrollBottomLabel() },
					Tooltip:  func() string { return readMsgs().ChatScrollLatest() },
					Size:     32,
					IconSize: 15,
					OnClick: func() {
						scroll.ScrollTo(0, math.MaxFloat32)
						if onReturn != nil {
							onReturn()
						}
					},
				})
				ui.Show(unread, func() {
					ui.Box().Style(
						s.Position(s.Absolute), s.Top(5), s.Right(5),
						s.Width(6), s.Height(6), s.Radius(3),
						s.Background(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Accent })),
					).IgnoreInput(true)
				})
			})
		})
	})
}
