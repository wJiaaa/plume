// chat.go 负责对话主窗格装配、流式跟底平滑滚动状态机与回到底部控制。
package transcript

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/app/chat/composer"
	chatrun "plume/internal/app/chat/running"
	"plume/internal/app/chat/transcript/cards"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	backToLatestThreshold    float32 = 160 // 距底超过 160px 才显回到底部按钮
	transcriptBottomInset    float32 = 44  // 32px 按钮 + 12px 底距
	timeSeparatorPause               = 30 * time.Minute
	questionNavLimit                 = 15
	bubbleFoldAt                     = 14
	bubbleFoldTo                     = 10
	SelectionDoubleClickWait         = 320 * time.Millisecond
	selectionQuoteGap        float32 = 6
)

const (
	followFlowTauMs = 800.0
	followChaseLag  = 36.0
	followChaseMax  = 200.0
	followTauMinMs  = 12.0
	followTauMaxMs  = 60.0
	followBoost     = 1400.0
	FollowDurMin    = 120 * time.Millisecond
	FollowDurMax    = 440 * time.Millisecond
)

func updateSessionFollowAnimation(vp *state.TranscriptViewport, now time.Time) *ui.Animation {
	f := &vp.FollowFlow
	maxY := vp.ScrollState.MaxY
	grew := float64(maxY - f.LastMaxY)
	if f.At.IsZero() {
		f.At = now
		f.Since = now
	}
	dtMs := max(0.0, float64(now.Sub(f.At))/float64(time.Millisecond))
	kept := f.Amount * math.Exp(-dtMs/followFlowTauMs)
	added := 0.0
	if f.LastMaxY > 0 && grew >= 1 && grew <= followChaseMax {
		added = grew
	}
	if added > 0 && kept < 1 {
		f.Since = now
	}
	f.Amount = kept + added
	f.At = now
	f.LastMaxY = maxY

	elapsedMs := max(150.0, float64(now.Sub(f.Since))/float64(time.Millisecond))
	windowMs := followFlowTauMs * (1 - math.Exp(-elapsedMs/followFlowTauMs))
	rate := f.Amount / windowMs // px/ms
	lag := max(0.0, float64(vp.ScrollState.MaxY-vp.ScrollState.Y))

	omega := min(1.0/followTauMinMs, max(1.0/followTauMaxMs, (3.0*rate)/followChaseLag, (lag-followChaseLag)/followBoost))
	// Electron 为双级弹簧（omega + 2*omega），等效单级临界阻尼周期约为 2π * 1.15 / omega。
	durMs := (2 * math.Pi * 1.15) / omega
	dur := time.Duration(math.Round(durMs)) * time.Millisecond
	dur = min(FollowDurMax, max(FollowDurMin, dur))
	f.Anim = ui.Animation{Spring: ui.SpringOptions{Duration: dur}}
	// 回复正文自己在按第一级弹簧长高：列表这一级照 Electron 的 advance(view, ramp, 2ω) 直接给临界阻尼的刚度和阻尼
	// （MyGo 按秒积分），不再用单级周期近似两级。上一帧没记下（不在输出、刚停）就退回单级。
	if !f.ChaseAt.IsZero() && now.Sub(f.ChaseAt) <= 100*time.Millisecond {
		w := 2 * f.ChaseOmega * 1000
		f.Anim = ui.Animation{Spring: ui.SpringOptions{Stiffness: w * w, Damping: 2 * w}}
	}
	return &f.Anim
}

// 对话区：消息流（含时间分隔线、回合归并、顶部/底部渐隐、左侧放大镜问题导航、划词引用、
// 用户气泡 Markdown+折叠+原地编辑、无框思考流水行、工具组、连接重试/继续行、底部统一运行行）
// 和输入框（含无套娃排队条、多引文签、56px 图片/32px 文件附件条、拖放蒙版、上下文圆环、思考档位）。
// 欢迎页在 welcome.go，工具组与审批/权限在 chat_tools.go。

// buildChatPaneFor 为目标 ChatPane 渲染对话卡片：单/双屏空态进欢迎页，子会话模式跳过欢迎大卡直接进对话与输入框。
func (a *view) buildChatPaneFor(c *ui.Context, p theme.Palette, cp *pane.ChatPane) {
	if cp == nil {
		cp = a.ActivePane()
	}
	if cp == nil {
		cp = pane.NewChatPane(pane.PrimaryID, pane.ModeFull)
	}
	m := locales.In(c.Locale())
	isLegacy := a.IsLegacyPrimaryPane(cp)
	isChild := cp.Mode == pane.ModeChild
	isPopout := cp.IsPopout()
	sv := a.ViewForPane(cp)

	paneEl := ui.Column(paneKey(cp, c, "chat-pane")).Grow(1).MinWidth(0).FillHeight().Background(p.Shell).Bind(&cp.PaneHandle)
	if isLegacy {
		paneEl.Bind(&a.ChatPaneHandle)
	}
	cp.PaneRect = paneEl.Bounds()
	modalOpen := false
	if isPopout {
		modalOpen = a.HasPopoutModalOpen(cp.ID)
	} else if a.host.HasModalBackdropOpen != nil {
		modalOpen = a.host.HasModalBackdropOpen()
	}
	if !modalOpen {
		if files := paneEl.DroppedFiles(); len(files) > 0 {
			if !isChild && !cp.IsPopout() && a.Composer.Panes.PaneByID(cp.ID) != nil {
				a.Composer.Panes.SetActive(cp.ID)
			}
			if a.host.AttachFilePathsFor != nil {
				a.host.AttachFilePathsFor(cp, files)
			} else if a.host.AttachFilePaths != nil {
				a.host.AttachFilePaths(files)
			}
		}
	}
	dragOver := !modalOpen && paneEl.FileDragOver()

	paneEl.Children(func() {
		if !isChild && a.host.BuildBackdropLayer != nil {
			scope := "new_chat"
			if sv != nil && len(sv.Messages) > 0 {
				scope = "in_chat"
			}
			// 用 ZIndex(-1) 独立层叠上下文把 Absolute 背景层严格锚定在所有常规流与浮层前景之下、paneEl 底色之上。
			ui.Box(paneKey(cp, c, "backdrop-host-"+scope)).Absolute().Fill().ZIndex(-1).IgnoreInput(true).Children(func() {
				a.host.BuildBackdropLayer(c, p, scope)
			})
		}
		if a.ErrorText != "" && !isChild {
			p.Motion(
				ui.Row(paneKey(cp, c, "error-banner")).FillWidth().Padding(8, 16).Gap(8).AlignItems(ui.Center).Background(p.Danger.Alpha(0.10)),
				motion.Collapse(),
			).Children(func() {
				ui.Text(c, a.ErrorText).FontSize(12.5).TextColor(p.Danger).Selectable().Grow(1).MinWidth(0)
				dismiss := ui.ButtonBase(paneKey(cp, c, "error-dismiss")).Size(22, 22).Radius(p.RSM).Center().Cursor(ui.CursorPointer).Label(m.CommonDismissToast())
				dismiss.Children(func() {
					ui.Icon(c, icons.Close).Size(12, 12).TextColor(p.Danger)
				})
				dismiss.OnClick(func() { a.ErrorText = "" })
			})
		}
		if a.AgentRuntime.Steward.Active && !isChild {
			notice := a.AgentRuntime.Steward.RelayNotice
			if notice == "" {
				notice = "当前会话由插件「" + a.AgentRuntime.Steward.DisplayName + "」代管/代答（已禁用「以后不再问」）"
			}
			p.Motion(
				ui.Row(paneKey(cp, c, "steward-active-banner")).FillWidth().Padding(8, 16).Gap(8).
					AlignItems(ui.Center).Background(p.Accent.Alpha(0.11)).BorderWidth(0, 0, 1, 0).BorderColor(p.Accent.Alpha(0.28)),
				motion.Collapse(),
			).Children(func() {
				ui.Icon(c, icons.ShieldCheck).Size(14, 14).TextColor(p.Accent).Shrink(0)
				ui.Text(c, notice).FontSize(12.5).TextColor(p.Ink).Grow(1).MinWidth(0)
				stopBtn := ui.ButtonBase(paneKey(cp, c, "steward-stop-btn")).Height(24).Padding(0, 10).Radius(p.RSM).
					Cursor(ui.CursorPointer).Label("停止代管")
				stopBg := p.Card
				if stopBtn.Hovered() {
					stopBg = p.CardHover
				}
				p.Hover(stopBtn.Background(stopBg).Border(1, p.Line))
				stopBtn.OnClick(func() {
					if a.host.StopSteward != nil {
						a.host.StopSteward()
					}
				})
				stopBtn.Children(func() {
					ui.Text(c, "停止代管").FontSize(12).FontWeight(theme.WeightMedium).TextColor(p.Ink)
				})
			})
		}
		switch {
		case (sv != nil && sv.Loading) || (isPopout && sv == nil):
			// 冷会话加载记录期间保留消息区占位与底部输入框，避免从欢迎页切入时整页空白闪一下。
			ui.Box(paneKey(cp, c, "transcript-wrap")).Grow(1).MinHeight(0).FillWidth().Children(func() {
				if isPopout {
					ui.Box(c).Padding(16, 20).Children(func() {
						ui.Text(c, m.WindowLoadingSession()).FontSize(13).TextColor(p.InkFaint)
					})
				}
			})
			composer.BuildComposerFor(a.App, a.host.Composer, c, p, cp)
		case sv == nil || len(sv.Messages) == 0:
			if isChild || isPopout {
				ui.Box(paneKey(cp, c, "transcript-wrap")).Grow(1).MinHeight(0).FillWidth().Children(func() {
					if isPopout {
						ui.Box(c).Padding(16, 20).Children(func() {
							ui.Text(c, m.WindowNoMessages()).FontSize(13).TextColor(p.InkFaint)
						})
					}
				})
				composer.BuildComposerFor(a.App, a.host.Composer, c, p, cp)
			} else {
				chatrun.BuildWelcomeFor(a.App, a.host.Running, c, p, cp, func() {
					composer.BuildComposerCenteredFor(a.App, a.host.Composer, c, p, true, cp)
				})
			}
		default:
			rawPaneW := cp.StageW
			if rawPaneW <= 0 && isLegacy {
				rawPaneW = a.ChatSplit.StageW
			}
			if rawPaneW <= 0 {
				rawPaneW = cp.PaneRect.W
			}
			if rawPaneW <= 0 && isLegacy {
				rawPaneW = a.ChatPaneHandle.Bounds(c).W
			}
			envState := a.EnvCardStateFor(cp)
			activePane := a.ActivePane()
			ownsEnvCard := !isChild && envState != nil && (isPopout || !a.Composer.Panes.IsSplit() || activePane == nil || activePane.ID == cp.ID)
			canDock, dockWant := false, false
			if ownsEnvCard {
				canDock = envState.SyncStageWidth(rawPaneW)
				dockWant = canDock && a.Prefs.EnvironmentCardPrefs().Open
			}
			// 始终保留稳定的 chat-stage-row -> chat-main-col 容器树，避免切换并排态时消息流与输入框重挂载丢焦点；
			// 通过与侧栏/面板一致的平滑弹簧驱动右栏宽度，让中间会话窗与输入框随右栏顺滑推开/舒展。
			stageRow := ui.Row(paneKey(cp, c, "chat-stage-row")).Grow(1).MinHeight(0).FillWidth().AlignItems(ui.Stretch)
			dockTarget := float32(0)
			if dockWant {
				dockTarget = 1
			}
			// 窄屏下用户主动弹开悬浮卡片时立即收清右栏残余进度，避免悬浮卡与正在退场的右栏同帧重叠。
			instantDock := a.ReduceMotion(c) || !ownsEnvCard || (!canDock && envState != nil && envState.OverlayOpen)
			dockSlideAnim := ui.Animation{Spring: ui.SpringOptions{Duration: 280 * time.Millisecond, Bounce: 0.04}}
			dockProgress := anim.AnimateToOrJump(stageRow, "env-dock-open", dockTarget, dockSlideAnim, instantDock)
			if dockWant && dockProgress > 0.995 {
				dockProgress = 1
			} else if !dockWant && dockProgress < 0.005 {
				dockProgress = 0
			}
			var fullDockW float32
			if envState != nil {
				fullDockW = envState.DockLaneWidth()
			}
			curDockW := kit.SplitShellWidth(fullDockW, dockProgress)
			dockShown := ownsEnvCard && (dockWant || curDockW >= 0.5)
			if ownsEnvCard {
				envState.DockedActive = dockShown
			}
			stageRow.Children(func() {
				ui.Column(paneKey(cp, c, "chat-main-col")).Grow(1).MinWidth(0).FillHeight().Children(func() {
					prevPaneW, prevSplitW := cp.StageW, a.ChatSplit.StageW
					if curDockW > 0 && rawPaneW > 0 {
						mainW := max(float32(240), rawPaneW-curDockW)
						cp.StageW = mainW
						if isLegacy {
							a.ChatSplit.StageW = mainW
						}
					}
					a.buildTranscriptFor(c, sv, cp, p)
					composer.BuildComposerFor(a.App, a.host.Composer, c, p, cp)
					cp.StageW = prevPaneW
					a.ChatSplit.StageW = prevSplitW
				})
				if dockShown {
					stageH := cp.PaneRect.H
					if stageH <= 0 && isLegacy {
						stageH = a.ChatPaneHandle.Bounds(c).H
					}
					dockShell := ui.Row(paneKey(cp, c, "env-dock-shell")).Width(curDockW).Shrink(0).FillHeight().AlignItems(ui.Stretch)
					// 滑行过渡期裁切超出当前宽度的右半侧，完全落定稳态释放 Clip 让卡片柔和阴影完整铺展。
					if dockProgress < 0.999 {
						dockShell.Clip()
					}
					dockShell.Children(func() {
						dockBody := ui.Column(paneKey(cp, c, "env-dock-col")).Width(fullDockW).Shrink(0).FillHeight().
							Padding(12, 12, 12, 0).Gap(12)
						if dockProgress < 0.999 {
							scrim := p.Shell.Alpha(1 - dockProgress)
							dockBody.DrawOver(func(painter *ui.Painter, r ui.Rect) {
								painter.Fill(r, scrim, 0)
							})
						}
						if !dockWant {
							dockBody.IgnoreInput(true)
						}
						dockBody.Children(func() {
							if a.host.BuildEnvironmentCard != nil {
								prev := a.Overlays.RenderPane
								a.Overlays.RenderPane = cp
								a.host.BuildEnvironmentCard(c, sv, rawPaneW, p)
								a.Overlays.RenderPane = prev
							}
							cards.BuildDockedTodoCard(a.App, a.host.Cards, c, sv, stageH, p)
						})
					})
				}
			})
		}

		// 拖放文件悬停在整个对话区上时的柔和蒙版（对齐旧 Plume .plume-drop-overlay）。
		if dragOver {
			BuildFileDropOverlay(c, paneKey(cp, c, "chat-drop-overlay"), p)
		}
	})
}

// BuildFileDropOverlay 绘制文件拖放悬停时的柔和蒙版与居中提示胶囊（供主对话窗格与子会话窗格复用）。
func BuildFileDropOverlay(c, keyCtx *ui.Context, p theme.Palette) {
	m := locales.In(c.Locale())
	overlayBg := ui.RGBA(0, 0, 0, 0.36).Mix(p.Accent.Alpha(0.28), 0.22)
	pillBg := p.Accent.Mix(ui.RGB(0, 0, 0), 0.28)
	p.Motion(
		ui.Box(keyCtx).Absolute().Fill().ZIndex(50).Center().
			Background(overlayBg).IgnoreInput(true),
		motion.BackdropFade(),
	).Children(func() {
		ui.Box(c).Padding(7, 16).Radius(p.RBtn).Background(pillBg).
			Border(1, p.Accent.Alpha(0.60)).Shadow(0, 8, 32, 0, ui.RGBA(0, 0, 0, 0.35)).Children(func() {
			ui.Text(c, m.ChatDropToAttach()).FontSize(14).FontWeight(500).TextColor(ui.RGB(255, 255, 255))
		})
	})
}

// transcriptHoldDuration 对齐旧 Plume useFollowBottom HOLD_MS：盖住 300ms 的展开动画再加上图片落位，
// 又不长到把后面一次无关的长高也按住。
const TranscriptHoldDuration = 900 * time.Millisecond

// returnToBottom 启动点「回到底部」后的 420ms 平滑滑行；减少动态效果或已在底部时一步到位。
func (a *view) returnToBottom(vp *state.TranscriptViewport, now time.Time, reduced bool) {
	// 贴底收起留下的空白垫先撤掉：回去要落在真正的末尾，不然刚发的话停在视口中间、下面一块空。
	vp.Slack = 0
	vp.HoldUntil = time.Time{}
	if reduced || vp.ListState.AtEnd() || vp.ScrollState.MaxY-vp.ScrollState.Y <= 1 {
		vp.Returning = false
		vp.ListState.ScrollToEnd()
		return
	}
	vp.Returning = true
	vp.ReturnEndAt = now.Add(anim.ReturnGlideDuration)
	vp.ReturnGoal = vp.ScrollState.MaxY
	vp.ScrollState.ScrollTo(0, math.MaxFloat32, ui.Animation{
		Duration: anim.ReturnGlideDuration,
		Ease:     anim.EaseOutCubic,
	})
}

// syncReturnToBottom 在每帧构建列表前同步回底滑行。
func (a *view) syncReturnToBottom(vp *state.TranscriptViewport, now time.Time) {
	if !vp.Returning {
		return
	}
	if !vp.ScrollState.Scrolling() {
		if !now.Before(vp.ReturnEndAt) || vp.ListState.AtEnd() {
			vp.ListState.ScrollToEnd()
		}
		vp.Returning = false
		return
	}
	if math.Abs(float64(vp.ScrollState.MaxY-vp.ReturnGoal)) <= 1 {
		return
	}
	remaining := vp.ReturnEndAt.Sub(now)
	if remaining <= 16*time.Millisecond {
		return
	}
	vp.ReturnGoal = vp.ScrollState.MaxY
	vp.ScrollState.ScrollTo(0, math.MaxFloat32, ui.Animation{
		Duration: remaining,
		Ease:     anim.EaseOutCubic,
	})
}

// BuildTranscriptItems 按回合规则组织消息流（时间分隔、连续工作归并、重试留痕、收尾页脚、最末已结算回合交付卡与末尾状态槽）。
func BuildTranscriptItems(messages []*state.ChatMessage, running, showThinking bool) []state.TranscriptItem {
	return buildTranscriptItemsInternal(messages, nil, transcriptBuildOpts{Running: running, ShowThinking: showThinking, WinEnd: -1})
}

// BuildTranscriptItemsForView 在保留原分组规则的同时感知会话持久化的停机状态与压缩分隔行。
func BuildTranscriptItemsForView(view *state.SessionView, running, showThinking bool) []state.TranscriptItem {
	return BuildTranscriptItemsForViewWithOptions(view, running, showThinking, false)
}

// BuildTranscriptItemsForViewWithOptions 额外感知阻塞性后台任务以控制末轮交付卡延后挂出。
func BuildTranscriptItemsForViewWithOptions(view *state.SessionView, running, showThinking, blockingBg bool) []state.TranscriptItem {
	return buildTranscriptItemsForViewEx(view, transcriptBuildOpts{Running: running, ShowThinking: showThinking, BlockingBg: blockingBg, WinEnd: -1})
}
