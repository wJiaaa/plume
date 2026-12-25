// offer_view.go 实现 V06（BuildOffer）及与 V08（BuildComposer）回退态共用的静默内联 OfferCard 渲染体，
// 对齐主对话 480px 左对齐两段式请求卡语言：微亮头带、任务正文、28px 配置行与 30px 分体决策栏。
package spawnsession

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

const offerCardMaxWidth float32 = 480

type offerViewState struct {
	offerSig       *ui.Signal[offerCardPayload]
	useWorktreeSig *ui.Signal[bool]
	modelSig       *ui.Signal[string]
	effortSig      *ui.Signal[string]
	busySig        *ui.Signal[bool]
	settledSig     *ui.Signal[bool]
	expiredSig     *ui.Signal[bool]
	statusSig      *ui.Signal[string]
	errSig         *ui.Signal[string]
	expiresAtSig   *ui.Signal[time.Time]
	wtDirty        bool
	modelDirty     bool
	effortDirty    bool
	claimID        uint64
	disposed       bool
}

// offerCardSpec 描述 V06 与 V08 回退态共用的静默内联 OfferCard 渲染输入。
type offerCardSpec struct {
	key               string
	sessionID         string
	hostManagedMotion bool
	extraCount        func() int
	titleFn           func() string
	useWorktreeSig    *ui.Signal[bool]
	worktreeAllowed   func() bool
	modelSig          *ui.Signal[string]
	effortSig         *ui.Signal[string]
	expiredSig        *ui.Signal[bool]
	errSig            *ui.Signal[string]
	expiryMemo        *ui.Memo[string]
	disabledFn        func() bool
	reducedFn         func() bool
	deps              Deps
	onWorktreeToggle  func(bool)
	onModelChoose     func(string)
	onEffortChoose    func(string)
	onDecision        func(method string)
}

// BuildOffer 渲染另开会话询问卡（V06：request_card / offer-request）。
// 消费 v.InitialContext 与 card.updated 订阅、v.ExtraCount 排队计数、v.ExpiresAt 倒计时与 v.HostManagedMotion 单驱契约；
// 新会话参数（模型/思考档位/工作树）与最终决策分两层排版，所有决策经 offer.accept / offer.decline / offer.never_ask 提交并与 V08 排他防重。
func BuildOffer(v pluginsurface.View, deps Deps) {
	r := theme.Reader()
	uiCtx := currentUIContext()
	reducedFn := theme.ReducedOf(r)

	initOffer := parseInitialOffer(v.InitialContext, v.SessionID)
	initExpires := resolveOfferExpiry(v.ExpiresAt, initOffer.ExpiresAt)
	initExpired := isTimestampExpiredFor(uiCtx, initExpires)
	initSettled := !initOffer.isPending() || offerCoord.isOfferSettled(initOffer.SessionID, initOffer.id())
	initWT := initOffer.UseWorktree
	if initOffer.WorktreeSupported != nil && !*initOffer.WorktreeSupported {
		initWT = false
	}

	st := &offerViewState{
		offerSig:       ui.NewSignal(initOffer),
		useWorktreeSig: ui.NewSignal(initWT),
		modelSig:       ui.NewSignal(strings.TrimSpace(initOffer.Model)),
		effortSig:      ui.NewSignal(normalizeEffort(initOffer.ThinkingEffort)),
		busySig:        ui.NewSignal(false),
		settledSig:     ui.NewSignal(initSettled),
		expiredSig:     ui.NewSignal(initExpired),
		statusSig:      ui.NewSignal(initialOfferStatus(initOffer)),
		errSig:         ui.NewSignal(""),
		expiresAtSig:   ui.NewSignal(initExpires),
	}

	if !initSettled && !initExpired && initOffer.id() != "" {
		st.claimID = offerCoord.registerClaim(v.WindowID, v.PaneID, initOffer.SessionID, initOffer.id())
		offerCoord.scheduleNotify()
	}

	unsubCoord := offerCoord.subscribe(func() {
		if st.disposed {
			return
		}
		cur := st.offerSig.Peek()
		if cur.id() != "" && offerCoord.isOfferSettled(cur.SessionID, cur.id()) {
			st.settledSig.Set(true)
		}
	})

	var unsubEvents func()
	if v.Subscribe != nil {
		unsubEvents = v.Subscribe(func(topic string, payload json.RawMessage) {
			if st.disposed || strings.TrimSpace(topic) != topicCardUpdated {
				return
			}
			applyOfferCardUpdate(v, uiCtx, st, payload)
		})
	}

	ui.OnCleanup(func() {
		st.disposed = true
		if unsubEvents != nil {
			unsubEvents()
		}
		unsubCoord()
		offerCoord.releaseClaim(st.claimID)
		st.claimID = 0
	})

	onOfferExpired := func() {
		if st.disposed {
			return
		}
		cur := st.offerSig.Peek()
		offerCoord.markSettled(firstNonEmpty(cur.SessionID, v.SessionID), cur.id())
		offerCoord.releaseClaim(st.claimID)
		st.claimID = 0
	}
	expiryMemo := mountOfferExpiryMemo(st.expiresAtSig, st.expiredSig, &st.disposed, onOfferExpired)

	panePfx := ""
	if pid := strings.TrimSpace(v.PaneID); pid != "" {
		panePfx = pid + "-"
	}
	barKey := "spawn-offer-bar-" + panePfx + firstNonEmpty(initOffer.id(), v.SurfaceID, "offer")

	controlsDisabled := func() bool {
		return st.busySig.Get() || st.settledSig.Get() || st.expiredSig.Get()
	}

	submitDecision := func(method string) {
		if st.disposed || st.busySig.Peek() || st.settledSig.Peek() || st.expiredSig.Peek() || v.Call == nil {
			return
		}
		cur := st.offerSig.Peek()
		oid := firstNonEmpty(cur.id(), v.SurfaceID)
		sid := firstNonEmpty(cur.SessionID, v.SessionID)

		st.busySig.Set(true)
		st.errSig.Set("")
		if !offerCoord.beginDecision(sid, oid) {
			st.busySig.Set(false)
			if offerCoord.isOfferSettled(sid, oid) {
				st.settledSig.Set(true)
			}
			return
		}

		meta := cardActionMeta{
			OfferID:    oid,
			ProposalID: firstNonEmpty(cur.ProposalID, oid),
			SessionID:  sid,
		}
		if method == rpcOfferAccept {
			sup := cur.WorktreeSupported
			wt := st.useWorktreeSig.Peek() && (sup == nil || *sup)
			meta.UseWorktree = &wt
			meta.Model = strPtr(strings.TrimSpace(st.modelSig.Peek()))
			meta.ThinkingEffort = strPtr(normalizeEffort(st.effortSig.Peek()))
		}

		v.Call(method, marshalArgs(meta), func(_ json.RawMessage, err error) {
			if err != nil {
				offerCoord.finishDecision(sid, oid, false)
				if !st.disposed {
					st.busySig.Set(false)
					st.errSig.Set(err.Error())
				}
				return
			}
			offerCoord.finishDecision(sid, oid, true)
			offerCoord.releaseClaim(st.claimID)
			st.claimID = 0
			if !st.disposed {
				st.busySig.Set(false)
				st.settledSig.Set(true)
				st.statusSig.Set(settledStatusForMethod(method))
			}
		})
	}

	renderCard := func() {
		renderOfferCard(r, offerCardSpec{
			key:               barKey,
			sessionID:         firstNonEmpty(initOffer.SessionID, v.SessionID),
			hostManagedMotion: v.HostManagedMotion,
			extraCount:        v.ExtraCount,
			titleFn:           func() string { return strings.TrimSpace(st.offerSig.Get().Title) },
			useWorktreeSig:    st.useWorktreeSig,
			worktreeAllowed: func() bool {
				sup := st.offerSig.Get().WorktreeSupported
				return sup == nil || *sup
			},
			modelSig:   st.modelSig,
			effortSig:  st.effortSig,
			expiredSig: st.expiredSig,
			errSig:     st.errSig,
			expiryMemo: expiryMemo,
			disabledFn: controlsDisabled,
			reducedFn:  reducedFn,
			deps:       deps,
			onWorktreeToggle: func(next bool) {
				if st.disposed || st.busySig.Peek() || st.settledSig.Peek() || st.expiredSig.Peek() {
					return
				}
				st.wtDirty = true
				st.useWorktreeSig.Set(next)
			},
			onModelChoose: func(chosen string) {
				if st.disposed || st.busySig.Peek() || st.settledSig.Peek() || st.expiredSig.Peek() {
					return
				}
				next := strings.TrimSpace(chosen)
				st.modelDirty = true
				st.modelSig.Set(next)
				if clamped, changed := clampEffortForModel(st.effortSig.Peek(), deps.ResolveThinking, firstNonEmpty(st.offerSig.Peek().SessionID, v.SessionID), next); changed {
					st.effortDirty = true
					st.effortSig.Set(clamped)
				}
			},
			onEffortChoose: func(_ string) {
				if st.disposed || st.busySig.Peek() || st.settledSig.Peek() || st.expiredSig.Peek() {
					return
				}
				st.effortDirty = true
			},
			onDecision: submitDecision,
		})
	}

	// 当 HostManagedMotion 为真时由宿主 FloatCardPresence 唯一驱动出入场，严禁内部重复挂过渡或提前卸载坍塌父槽高度。
	if v.HostManagedMotion {
		renderCard()
		return
	}
	ui.Show(func() bool { return !st.settledSig.Get() }, renderCard)
}

// renderOfferCard 渲染对齐新版内联审批卡语言的两段式静默询问卡（供 V06 与 V08 回退态复用）：
// 左对齐 480px 上限、无毛玻璃与阴影、微亮头带、28px 参数行与 30px 分体决策栏。
func renderOfferCard(r ui.Reader[theme.Palette], spec offerCardSpec) {
	inkCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	dangerCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger })

	card := ui.Column().Key(spec.key).Style(
		s.Width(s.Fill),
		s.MaxWidth(offerCardMaxWidth),
		s.AlignSelf(s.Start),
		s.BorderWidth(1),
		s.Overflow(s.Clip),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(
				s.Radius(cur.RCard),
				s.Background(cur.Card),
				s.BorderColor(cur.Line),
			)
		}),
	).Role(ui.RoleDialog).Label(textOfferHeadline)

	if !spec.hostManagedMotion {
		theme.ApplyMotion(card, floatCardTransition(ui.Untrack(spec.reducedFn)))
	}

	card.Children(func() {
		buildOfferCardHeader(r, spec)

		ui.Column().Style(
			s.Width(s.Fill),
			s.Padding(theme.Space12, theme.Space16, 14, theme.Space16),
			s.Gap(theme.Space10),
		).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space8)).Children(func() {
				ui.Show(func() bool { return spec.titleFn != nil && spec.titleFn() != "" }, func() {
					ui.Text(spec.titleFn).Style(
						s.FontSize(theme.FontBody), s.LineHeight(1.48), s.TextColor(inkCol),
					)
				})

				buildOfferConfigRow(r, spec)
			})

			ui.Show(func() bool { return spec.errSig != nil && spec.errSig.Get() != "" }, func() {
				ui.Text(spec.errSig.Get).Style(
					s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(dangerCol),
				)
			})

			buildOfferDecisionBar(r, spec)
		})
	})
}

func buildOfferCardHeader(r ui.Reader[theme.Palette], spec offerCardSpec) {
	inkCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	faintCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	metaAttr := s.Of(
		s.FontSize(theme.FontLabel),
		s.TextColor(faintCol),
		s.FontFeatures("tnum"),
		s.SingleLine(true),
		s.NoShrink(true),
	)

	ui.Row().Key(spec.key+"-head").Style(
		s.Width(s.Fill),
		s.NoShrink(true),
		s.Padding(11, theme.Space16),
		s.Gap(theme.Space8),
		s.Align(s.Center),
		s.BorderWidth(0, 0, 1, 0),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(
				s.Background(cur.Ink.Alpha(theme.Lerp(0.032, 0.04, cur.DarkMix))),
				s.BorderColor(cur.LineSoft),
			)
		}),
	).Children(func() {
		ui.Text(textOfferHeadline).Style(
			s.FontSize(theme.FontTitle),
			s.FontWeight(theme.WeightMedium),
			s.LineHeight(1.38),
			s.TextColor(inkCol),
			s.MaxLines(2),
			s.Grow(1),
			s.MinWidth(0),
		)
		ui.Show(func() bool { return spec.expiredSig != nil && spec.expiredSig.Get() }, func() {
			ui.Text(textCardExpired).Style(metaAttr)
		})
		ui.Show(func() bool {
			if spec.expiredSig != nil && spec.expiredSig.Get() {
				return false
			}
			return spec.expiryMemo != nil && spec.expiryMemo.Get() != ""
		}, func() {
			ui.Text(func() string { return spec.expiryMemo.Get() }).Style(metaAttr)
		})
		ui.Show(func() bool { return spec.extraCount != nil && spec.extraCount() > 0 }, func() {
			ui.Text(func() string { return fmt.Sprintf("+%d", spec.extraCount()) }).Style(metaAttr)
		})
	})
}

func buildOfferConfigRow(r ui.Reader[theme.Palette], spec offerCardSpec) {
	hasModel := (spec.deps.ModelPicker != nil || spec.deps.ResolveThinking != nil) && spec.modelSig != nil
	hasWorktree := func() bool {
		return spec.useWorktreeSig != nil && (spec.worktreeAllowed == nil || spec.worktreeAllowed())
	}
	ui.Show(func() bool { return hasModel || hasWorktree() }, func() {
		ui.Row().Style(
			s.Width(s.Fill),
			s.Align(s.Center),
			s.Gap(theme.Space6),
			s.Wrap(true),
		).Children(func() {
			if hasModel {
				ui.Box().Style(
					s.Overflow(s.Clip),
					s.NoShrink(true),
					theme.StyleOf(r, func(cur theme.Palette) s.Attr {
						return s.Of(
							s.Radius(cur.RBtn),
							s.Background(cur.Ink.Alpha(theme.Lerp(0.04, 0.06, cur.DarkMix))),
						)
					}),
				).Children(func() {
					ui.DynamicOn(spec.modelSig.Get, func(sel string) {
						buildSpawnModelPicker(
							spec.deps,
							spec.key+"-model",
							spec.sessionID,
							sel,
							spec.modelSig,
							spec.effortSig,
							spec.disabledFn,
							true,
							func(chosen string) {
								if spec.onModelChoose != nil {
									spec.onModelChoose(chosen)
								}
							},
							spec.onEffortChoose,
						)
					})
				})
			}
			ui.Show(hasWorktree, func() {
				buildWorktreeToggle(r, spec.key+"-wt", spec.useWorktreeSig.Get, spec.disabledFn, func(next bool) {
					if spec.onWorktreeToggle != nil {
						spec.onWorktreeToggle(next)
					}
				})
			})
		})
	})
}

func applyOfferCardUpdate(v pluginsurface.View, uiCtx *ui.Context, st *offerViewState, raw json.RawMessage) {
	var incoming offerCardPayload
	if !decodeJSON(raw, &incoming) {
		return
	}
	cur := st.offerSig.Peek()
	curID := cur.id()
	incID := incoming.id()
	if curID != "" && incID != "" && curID != incID {
		return
	}
	curSID := firstNonEmpty(cur.SessionID, v.SessionID)
	if curSID != "" && incoming.SessionID != "" && curSID != incoming.SessionID {
		return
	}

	merged := mergeOfferPayload(cur, incoming)
	st.offerSig.Set(merged)
	if merged.WorktreeSupported != nil && !*merged.WorktreeSupported {
		st.useWorktreeSig.Set(false)
	} else if !st.wtDirty {
		st.useWorktreeSig.Set(merged.UseWorktree)
	}
	if !st.modelDirty && strings.TrimSpace(incoming.Model) != "" {
		st.modelSig.Set(strings.TrimSpace(incoming.Model))
	}
	if !st.effortDirty && strings.TrimSpace(incoming.ThinkingEffort) != "" {
		st.effortSig.Set(normalizeEffort(incoming.ThinkingEffort))
	}
	if incoming.ExpiresAt > 0 {
		exp := time.UnixMilli(incoming.ExpiresAt)
		st.expiresAtSig.Set(exp)
		if isTimestampExpiredFor(uiCtx, exp) {
			st.expiredSig.Set(true)
		}
	}

	if st.claimID == 0 && merged.isPending() && !st.settledSig.Peek() && !st.expiredSig.Peek() && merged.id() != "" {
		st.claimID = offerCoord.registerClaim(v.WindowID, v.PaneID, firstNonEmpty(merged.SessionID, v.SessionID), merged.id())
		offerCoord.scheduleNotify()
	}

	if !merged.isPending() {
		st.busySig.Set(false)
		st.settledSig.Set(true)
		if strings.EqualFold(strings.TrimSpace(incoming.Status), statusExpired) {
			st.expiredSig.Set(true)
		}
		st.statusSig.Set(initialOfferStatus(merged))
		offerCoord.markSettled(firstNonEmpty(merged.SessionID, v.SessionID), merged.id())
		offerCoord.releaseClaim(st.claimID)
		st.claimID = 0
	}
}

func initialOfferStatus(o offerCardPayload) string {
	st := normalizeProposalStatus(o.Status)
	if st != "" && st != statusPending {
		return st
	}
	if o.Pending != nil && !*o.Pending {
		return statusWithdrawn
	}
	return ""
}

func settledStatusForMethod(method string) string {
	switch method {
	case rpcOfferAccept:
		return statusOfferAccepted
	case rpcOfferDecline, rpcOfferNeverAsk:
		return statusOfferDeclined
	default:
		return statusWithdrawn
	}
}
