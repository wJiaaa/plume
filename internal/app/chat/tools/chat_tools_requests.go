// chat_tools_requests.go 让插件页就地处理自己会话里等用户的请求，核心入口为 BuildSessionRequests：
// 审批、提问与计划确认都用主对话输入框上方的同一张卡，一次一条并标出还剩几条；挂载期间认领这些会话，别处不再重复提示。
package tools

import (
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit/pane"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// SessionRequestsSpec 描述一组会话的待处理请求卡。
type SessionRequestsSpec struct {
	// Key 区分同一窗口里的多组请求卡，也是卡片外层节点的键。
	Key string
	// SessionIDs 列出要承接的会话；响应式，在响应式上下文里调用。
	SessionIDs func() []string
	// Source 返回卡片上「来自 X」里的 X；为 nil 或返回空串时不标来源。Others 接过来的别处请求也先问它，空串时用会话标题。
	Source func(sessionID string) string
	// Prefer 返回优先显示哪个会话的请求；响应式，为 nil 或返回空串时按请求到达的先后。
	Prefer func() string
	// Focus 每变一次就把键盘焦点移到卡片上；响应式，为 nil 时不移。
	Focus func() int
	// Others 为真时，这组会话没有请求的时候在同一位置接着显示别处没人处理的请求（原本浮在非对话页底部的那条），
	// 样子不变，只是放进页面自己的输入框上方，不再浮着压住输入框。
	Others bool
}

// BuildSessionRequests 在当前容器里渲染这组会话的待处理请求卡，样子、入退场与按钮都和主对话输入框上方的卡一致。
// 挂载期间认领这些会话：主对话与非对话页底部的提示按认领跳过它们，卸载时释放。须在 UI 主线程调用。
func BuildSessionRequests(a *state.App, h *Host, spec SessionRequestsSpec) {
	if a == nil || spec.SessionIDs == nil {
		return
	}
	newView(a, h).buildSessionRequests(spec)
}

type sessionRequestsKey struct {
	reqID      string
	kind       statewf.HumanRequestKind
	pluginCard bool
	other      bool // 别处没人处理的请求，按非对话页底部那条的样子画
	framed     bool // 画成输入框上方的浮卡，外框由出入场容器来画
}

// readEffectiveReduced 按三态「减少动态效果」实时追踪偏好与系统设置，不让系统开启覆盖应用强制 off。
func (a *view) readEffectiveReduced() bool {
	return a.app.WatchReduceMotion()
}

func (a *view) buildSessionRequests(spec SessionRequestsSpec) {
	pal := theme.Reader()
	a.claimSessionRequests(spec)
	source := func(sid string) string {
		if spec.Source == nil {
			return ""
		}
		return strings.TrimSpace(spec.Source(sid))
	}
	pending := ui.NewMemoFunc(func() []*state.PendingApproval {
		_, _ = a.app.WatchApprovalsRev(), a.app.WatchStageNav()
		prefer := ""
		if spec.Prefer != nil {
			prefer = strings.TrimSpace(spec.Prefer())
		}
		return sessionRequestsOf(a.app.AgentRuntime.Approvals(), spec.SessionIDs(), prefer)
	}, slices.Equal[[]*state.PendingApproval])
	if spec.Others {
		a.holdOtherRequestSlot()
	}
	target := ui.NewMemo(func() sessionRequestsKey {
		list := pending.Get()
		if len(list) == 0 {
			if spec.Others {
				// 别处的请求不在 pending 里，它到达、被认领或处理掉都推 ApprovalsRev，这里也要订上，不然一直不刷新。
				_, _, _ = a.app.WatchApprovalsRev(), a.app.WatchStageNav(), a.app.SidebarSignals().WatchSessions()
				if pa := a.unclaimedApproval(); pa != nil {
					return sessionRequestsKey{reqID: pa.Req.ID, kind: pa.Kind, other: true, framed: a.unclaimedUsesComposerFrame(pa)}
				}
			}
			return sessionRequestsKey{}
		}
		pa := list[0]
		plugin := a.hasPluginRequestCardMatch(nil, pa)
		return sessionRequestsKey{reqID: pa.Req.ID, kind: pa.Kind, pluginCard: plugin, framed: usesComposerFrame(pa, plugin)}
	})
	// 请求还在、只是不归这里显示了（会话移出了这组）时立即撤下，真被处理掉时才播退场。
	instantExit := func(prev sessionRequestsKey) bool {
		return prev.reqID != "" && a.findPendingApproval(prev.reqID) != nil
	}
	holder := ui.Column().Key(spec.Key).Style(s.Width(s.Fill), theme.StyleOf(pal, func(cur theme.Palette) s.Attr { return s.Radius(cur.RCard) })).Focusable()
	size := holder.Size()
	// 和主对话输入框上方的卡一样，有卡时与输入框隔 8，没卡时不留空。
	holder.Style(s.Dynamic(func() s.Attr {
		if size.Get().Height > 0.5 {
			return s.Margin(0, 0, 8, 0)
		}
		return s.Attr{}
	}))
	holder.Children(func() {
		opts := composerFrameOptions[sessionRequestsKey]{
			framed: func(k sessionRequestsKey) bool { return k.framed },
			// 本群请求与别处提示条之间切换时瞬切；群聊主动点「等你确认」切换队首（other 均为 false）仍走换卡动画。
			instantSwap: func(prev, next sessionRequestsKey) bool { return prev.other != next.other },
		}
		frame, render := composerFrame(a, opts, func(k sessionRequestsKey) {
			pa := a.findPendingApproval(k.reqID)
			if pa == nil {
				return
			}
			reqSID := pa.Req.SessionID
			readSrc := func() string {
				_, _, _ = a.app.WatchApprovalsRev(), a.app.WatchStageNav(), a.app.SidebarSignals().WatchSessions()
				return source(reqSID)
			}
			if k.other {
				a.renderUnclaimedApproval(pa, "session-requests-other", readSrc, pal)
			} else {
				a.renderSessionRequest(pa, readSrc, func() int { return countOtherRequests(pending.Get(), pa.Req.ID) }, pal)
			}
		})
		anim.FloatCardPresence(spec.Key+"-presence", target, func(k sessionRequestsKey) bool { return k.reqID != "" },
			a.readEffectiveReduced, instantExit, nil, frame, render)
	})
	if spec.Focus != nil {
		c, mounted := ui.Current(), false
		ui.Watch(spec.Focus, func(int, int) {
			// 因为 Watch 挂载时也回调一次，而回到群页不该抢输入框的焦点，所以只认挂载之后的变化；
			// 换成另一条请求时卡片要等下一拍建好，焦点也放到下一拍给。
			if !mounted || c == nil {
				mounted = true
				return
			}
			c.Post(func() {
				if ui.Untrack(target.Get).reqID != "" {
					holder.Focus(ui.FocusOptions{FocusVisible: true})
				}
			})
		})
	}
}

// sessionRequestsOf 按到达先后挑出属于 ids 的待处理请求，prefer 会话的排在最前。
func sessionRequestsOf(all []*state.PendingApproval, ids []string, prefer string) []*state.PendingApproval {
	var out []*state.PendingApproval
	for _, pa := range all {
		if pa != nil && pa.Req.ID != "" && pa.Req.SessionID != "" && slices.Contains(ids, pa.Req.SessionID) {
			out = append(out, pa)
		}
	}
	if prefer != "" {
		slices.SortStableFunc(out, func(x, y *state.PendingApproval) int {
			return boolRank(x.Req.SessionID != prefer) - boolRank(y.Req.SessionID != prefer)
		})
	}
	return out
}

func boolRank(b bool) int {
	if b {
		return 1
	}
	return 0
}

type composerFrameOptions[K comparable] struct {
	framed       func(K) bool
	instantSwap  func(prev, next K) bool
	enterOnMount func(K) bool
}

// composerFrame 让出入场容器替审批卡、提问卡画外框，framed 说哪些请求用它。换下一条时外框留在容器上不动，
// 只换里面的内容。render 期间记下外框已由容器画好并绑定换卡防误触状态；容器不画时卡片照旧自己画。
func composerFrame[K comparable](a *view, opts composerFrameOptions[K], render func(K)) (*anim.FloatCardFrame[K], func(K)) {
	var curBlocked ui.Reader[bool]
	frame := &anim.FloatCardFrame[K]{
		Framed:       opts.framed,
		Style:        func(el ui.Element, on func() bool) { styleComposerFloatFrame(el, on, false) },
		Overlay:      renderComposerFloatBorder,
		InstantSwap:  opts.instantSwap,
		EnterOnMount: opts.enterOnMount,
		BindBlocked:  func(b ui.Reader[bool]) { curBlocked = b },
	}
	body := func(k K) {
		prevFramed, prevBlocked := a.framedByHost, a.swapBlocked
		a.framedByHost = opts.framed(k)
		a.swapBlocked = curBlocked
		defer func() {
			a.framedByHost = prevFramed
			a.swapBlocked = prevBlocked
		}()
		render(k)
	}
	return frame, body
}

// inlineRequestSurface 返回消息流内联卡片净面底色（浅色净白、深色相对画布温和抬升一阶，零毛玻璃与重投影）。
func inlineRequestSurface(cur theme.Palette) s.Color {
	return cur.Shell.MixOklab(cur.Ink, theme.Lerp(0, 0.036, cur.DarkMix))
}

// inlineRequestBorder 返回内联卡片细腻高对比外环边色，保证浅色纯白面与深色微抬面边界均清晰克制。
func inlineRequestBorder(cur theme.Palette) s.Color {
	return cur.Ink.Alpha(theme.Lerp(0.11, 0.11, cur.DarkMix))
}

// inlineHairline 返回卡片内部头/底区使用的极轻分隔细线色（替代沉重灰底头带）。
func inlineHairline(cur theme.Palette) s.Color {
	return cur.Ink.Alpha(theme.Lerp(0.065, 0.075, cur.DarkMix))
}

// renderInlineHairlineDivider 在请求卡片内部绘制与内容区左右齐平的 1px 内缩细线，保持外卡左右留白完整无横切。
func renderInlineHairlineDivider(pal ui.Reader[theme.Palette], insetX func() float32) {
	padAttr := s.Padding(0, 16)
	if insetX != nil {
		padAttr = s.Dynamic(func() s.Attr { return s.Padding(0, insetX()) })
	}
	ui.Box().Style(s.Width(s.Fill), s.NoShrink(true), padAttr).Children(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(theme.ColorOf(pal, inlineHairline)))
	})
}

// inlineWellSurface 返回卡片内嵌代码/批注/输入槽的微凹底色，与外卡净面拉开稳定一阶层次防撞色。
func inlineWellSurface(cur theme.Palette) s.Color {
	return cur.CodeBg
}

// inlineWellBorder 返回卡片内嵌内容槽的细腻内描边色。
func inlineWellBorder(cur theme.Palette) s.Color {
	return cur.Ink.Alpha(theme.Lerp(0.075, 0.08, cur.DarkMix))
}

// styleRequestCard 按渲染位置统一配置请求卡外框与无障碍角色：
// 消息流内联模式采用左对齐定宽静默净面卡片（无毛玻璃与重投影）并登记 InlineRequestHandle 供回跳与键盘聚焦；
// 浮动模式沿用输入框上方浮卡容器（由 composerFrame 统一绘制外框）。
func (a *view) styleRequestCard(card ui.Element, cp *pane.ChatPane, maxWidth float32, label func() string) {
	if a.inlineMode {
		pal := theme.Reader()
		attrs := []s.Attr{
			s.Width(s.Fill),
			s.AlignSelf(s.Start),
			s.BorderWidth(1),
			s.Overflow(s.Clip),
			theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
				return s.Of(
					s.Radius(cur.RCard),
					s.Background(inlineRequestSurface(cur)),
					s.BorderColor(inlineRequestBorder(cur)),
				)
			}),
		}
		if maxWidth > 0 {
			attrs = append(attrs, s.MaxWidth(maxWidth))
		}
		card.Style(attrs...).Role(ui.RoleDialog).Label(label)
		if cp != nil {
			cp.InlineRequestHandle = card
			if cp.PendingFocusInlineRequest {
				cp.PendingFocusInlineRequest = false
				ui.Current().Post(func() {
					if card.Valid() {
						card.Focus(ui.FocusOptions{FocusVisible: true})
					}
				})
			}
			ui.OnCleanup(func() {
				if cp.InlineRequestHandle == card {
					cp.InlineRequestHandle = ui.Element{}
				}
			})
		}
		return
	}
	a.styleComposerFloatCard(card, label)
}

// styleComposerFloatCard 给输入框上方的审批/问答卡定宽、标成对话框；外框见 composerFrame。
func (a *view) styleComposerFloatCard(card ui.Element, label func() string) {
	card.Style(s.Width(s.Fill)).Role(ui.RoleDialog).Label(label)
	if !a.framedByHost {
		styleComposerFloatFrame(card, func() bool { return true }, true)
	}
}

// styleComposerFloatFrame 是输入框上方浮卡的外框：圆角、轻投影与毛玻璃底；withBorder 为真时附带布局 1px 描边。
func styleComposerFloatFrame(el ui.Element, on func() bool, withBorder bool) {
	pal := theme.Reader()
	el.Style(s.Dynamic(func() s.Attr {
		if !on() {
			return s.Attr{}
		}
		cur := pal.Get()
		d := cur.DarkMix
		attrs := []s.Attr{
			s.Overflow(s.Clip), s.Radius(cur.RCard), s.Shadow(
				s.BoxShadow{Y: 2, Blur: 8, Spread: -2, Color: s.RGBA(0, 0, 0, theme.Lerp(0.06, 0.28, d))},
				s.BoxShadow{Y: 8, Blur: 24, Spread: -8, Color: s.RGBA(0, 0, 0, theme.Lerp(0.09, 0.40, d))}),
		}
		if withBorder {
			attrs = append(attrs, s.BorderWidth(1), s.BorderColor(cur.Ink.Alpha(theme.Lerp(0.11, 0.15, d))))
		}
		return s.Of(attrs...)
	}))
	theme.RepaintOn(el, pal)
	el.Draw(func(painter *ui.Painter, r ui.Rect) {
		if !ui.Untrack(on) {
			return
		}
		cur := pal.Peek()
		theme.DrawFrostedSurface(painter, r, 14, cur.Float.Alpha(0.96), cur.Float, cur.RCard)
	})
}

// renderComposerFloatBorder 在浮卡内容上层绘制不占布局宽度的 1px 圆角描边，避免内缩内部卡片。
func renderComposerFloatBorder(on func() bool) {
	pal := theme.Reader()
	ui.Show(on, func() {
		ui.Box().Style(
			s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0), s.ZIndex(10),
			theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
				return s.Of(s.BorderWidth(1), s.Radius(cur.RCard), s.BorderColor(cur.Ink.Alpha(theme.Lerp(0.11, 0.15, cur.DarkMix))))
			}),
		).IgnoreInput(true)
	})
}

func (a *view) findPendingApproval(reqID string) *state.PendingApproval {
	for _, pa := range a.app.AgentRuntime.Approvals() {
		if pa != nil && pa.Req.ID == reqID {
			return pa
		}
	}
	return nil
}

// renderSessionRequest 画一条请求：计划卡标题直接写「X提出了一个计划」，几位拍档同时等确认时分得清是谁的。
func (a *view) renderSessionRequest(pa *state.PendingApproval, readSrc func() string, readExtra func() int, pal ui.Reader[theme.Palette]) {
	src := ""
	if readSrc != nil {
		src = ui.Untrack(readSrc)
	}
	if pa.Kind != statewf.RequestKindPlan || pa.PlanPayload == nil || src == "" {
		a.renderApprovalHeadCard(nil, pa, readSrc, readExtra, "", pal)
		return
	}
	if a.tryBuildPluginRequestCard(nil, pa, readSrc, readExtra, true) {
		return
	}
	a.buildPlanApprovalCardFor(nil, pa, readExtra, false, requestBy(src))
}

// requestBy 取来源里的拍档名（「小狐 · 审批群」取「小狐」），用在「小狐提出了一个计划」「超时后小狐会自己决定」这类句子里。
func requestBy(source string) string {
	by, _, _ := strings.Cut(source, " · ")
	return strings.TrimSpace(by)
}

// holdOtherRequestSlot 记下这里会顺带显示别处的请求，卸载时撤销；非对话页底部的浮条据此让位。
func (a *view) holdOtherRequestSlot() {
	// 挂载和卸载都在构建期间发生，通知挪到帧后，不在反应体里写信号。
	c := ui.Current()
	notify := func() {
		if c != nil {
			c.Post(func() { a.app.BumpApprovals() })
		}
	}
	a.host.otherRequestSlots++
	notify()
	ui.OnCleanup(func() {
		a.host.otherRequestSlots--
		notify()
	})
}

// claimSessionRequests 挂载期间认领这组会话，会话增减时跟着认领或释放；认领变了让非对话页底部的提示条重挑，
// 免得同一条请求在这里和底部各出现一次。
func (a *view) claimSessionRequests(spec SessionRequestsSpec) {
	rt := a.app.RT
	if rt == nil || rt.Collab == nil || rt.Collab.ApprovalClaims == nil {
		return
	}
	claims, owner, c := rt.Collab.ApprovalClaims, "session-requests|"+spec.Key, ui.Current()
	held := map[string]func(){}
	notify := func() {
		if c != nil {
			c.Post(func() { a.app.BumpApprovals() })
		}
	}
	ui.WatchFunc(func() []string {
		ids := slices.DeleteFunc(slices.Clone(spec.SessionIDs()), func(id string) bool { return strings.TrimSpace(id) == "" })
		slices.Sort(ids)
		return slices.Compact(ids)
	}, func(ids, _ []string) {
		changed := false
		// 先认领新会话再释放旧的：认领按引用计数判定归属，反过来会在切换瞬间归零，底部提示条闪一下。
		for _, id := range ids {
			if held[id] == nil {
				held[id], changed = claims.Claim(id, owner), true
			}
		}
		for id, release := range held {
			if !slices.Contains(ids, id) {
				release()
				delete(held, id)
				changed = true
			}
		}
		if changed {
			notify()
		}
	}, slices.Equal[[]string])
	ui.OnCleanup(func() {
		for _, release := range held {
			release()
		}
		clear(held)
		notify()
	})
}

// renderQueuedMoreMeta 在卡片头部写「还有 N 条」：前后的字不动，条数变了只滚中间的数字，减弱动效时数字直接换。
// 三段用同一套单行字形盒，高低对齐，等宽数字让同样位数时后面的字也不挪。
func (a *view) renderQueuedMoreMeta(key string, readExtra func() int, pal ui.Reader[theme.Palette]) {
	ui.Show(func() bool { return readExtra != nil && readExtra() > 0 }, func() {
		parts := ui.NewMemo(func() [3]string { return splitCountText(locales.ApprovalQueuedMore(readExtra()), readExtra()) })
		part := func(i int) func() string { return func() string { return parts.Get()[i] } }
		reduced := a.app.ReduceMotion() || pal.Peek().Reduced
		fixed := func(i int, k string) {
			ui.Show(func() bool { return parts.Get()[i] != "" }, func() {
				anim.PlumeRollText(k, "", part(i), theme.FontLabel, palFaint(pal), palFaint(pal), false, reduced)
			})
		}
		ui.Row().Style(s.NoShrink(true), s.Align(s.Center)).Children(func() {
			fixed(0, key+"-pre")
			anim.PlumeRollText(key, part(1), part(1), theme.FontLabel, palFaint(pal), palFaint(pal), false, reduced)
			fixed(2, key+"-suf")
		})
	})
}

// splitCountText 把「还有 3 条」这类带条数的文案按数字拆成前、数字、后三段，字序照各语言的文案；
// 文案里找不到这个数字时整句放在前段，只是不滚。
func splitCountText(text string, n int) [3]string {
	num := strconv.Itoa(n)
	i := strings.Index(text, num)
	if i < 0 {
		return [3]string{text, "", ""}
	}
	return [3]string{text[:i], num, text[i+len(num):]}
}
