// view.go 定义 transcript 包的内部视图上下文、入口构造、窗格顶部提示条与共享无边框文件拖入遮罩。
package transcript

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	chatmd "plume/internal/app/chat/markdown"
	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/chat/transcript/viewport"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	stateoverlay "plume/internal/app/state/interaction/overlay"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/molecules/overlay/videoplayer"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

type view struct {
	app  *state.App
	host *Host
}

func (a *view) matchToolCard(req stateplugins.ToolCardReq) bool {
	if a == nil {
		return false
	}
	if ch := a.host.Cards; ch != nil && ch.MatchToolCard != nil {
		return ch.MatchToolCard(req)
	}
	return false
}

func newView(a *state.App, h *Host) *view {
	return &view{app: a, host: h.orEmpty()}
}

func (a *view) paneCWD(cp *pane.ChatPane, sv *state.SessionView) string {
	return ui.Untrack(func() string {
		if sid := paneSessionID(cp, sv); sid != "" {
			return a.app.SessionCWD(sid)
		}
		return a.app.CurrentSessionCWD()
	})
}

func (a *view) resolveMessageModelUntracked(cp *pane.ChatPane, sv *state.SessionView, msgs ...*statetranscript.ChatMessage) (string, string) {
	pair := ui.Untrack(func() [2]string {
		id, name := a.app.ResolveMessageModel(cp, sv, msgs...)
		return [2]string{id, name}
	})
	return pair[0], pair[1]
}

func (a *view) reducedReader(r ui.Reader[theme.Palette]) func() bool {
	pr := theme.ReducedOf(r)
	return func() bool { return (a != nil && a.app.ReduceMotion()) || pr() }
}

func (a *view) getErrorText() string {
	if a == nil {
		return ""
	}
	return a.app.WatchErrorText()
}

func (a *view) clearErrorText() {
	if a != nil {
		a.app.SetErrorText("")
	}
}

func (a *view) setChatPaneHandle(el ui.Element) {
	if a != nil {
		a.app.ChatPaneHandle = el
	}
}

func (a *view) addQuoteForPane(cp *pane.ChatPane, rawText, from string) {
	if cp == nil {
		cp = a.app.ActivePane()
	}
	if cp == nil || (cp.IsPrimary() && !a.app.Composer.Panes.IsSplit()) {
		if a.host.AddQuote != nil {
			a.host.AddQuote(rawText, from)
			return
		}
		if cp == nil {
			return
		}
	}
	text := strings.TrimSpace(rawText)
	if text == "" {
		return
	}
	comp := cp.EnsureComposer()
	comp.Quotes = append(comp.Quotes, pane.DraftQuote{Id: comp.NextUniqueQuoteID(cp.ID + "-q"), Text: text, From: from, PendingInsert: true})
	if comp.InputHandle.Valid() {
		comp.InputHandle.Focus()
	}
	comp.ComposerSignals().BumpDraft()
	if cp.IsPopout() && cp.SessionID != "" && a.host.SyncSessionWindowDraft != nil {
		a.host.SyncSessionWindowDraft(cp.SessionID)
	}
}

func (cp *ChildPane) bindVisibilityAndClaim(
	a *state.App,
	entry *childPaneEntry,
	id string,
	chatPane *pane.ChatPane,
	opts ChildPaneOptions,
	canWrite bool,
) {
	entry.regGen++
	gen := entry.regGen
	compRef := &a.Composer
	c := ui.Current()
	applyVisible := func(vis bool) {
		effOpts := opts
		if !vis {
			effOpts.ClaimApprovals = false
		}
		cp.syncClaim(a, entry, id, effOpts)
		syncChildPaneStreamWatcher(a, entry, chatPane, vis, c)
		if vis && canWrite && !opts.Popout {
			a.RegisterVisibleChildPane(chatPane)
			return
		}
		unregisterVisibleChildPane(compRef, chatPane)
	}
	if opts.Visible == nil {
		applyVisible(true)
		// 因为重渲染会先建新节点再清理旧节点，所以按递增 regGen 守卫 OnCleanup 避免旧回调误删新注册项。
		ui.OnCleanup(func() {
			if entry.regGen == gen {
				syncChildPaneStreamWatcher(a, entry, chatPane, false, c)
				if canWrite && !opts.Popout {
					unregisterVisibleChildPane(compRef, chatPane)
				}
			}
		})
		return
	}
	applyVisible(ui.Untrack(opts.Visible))
	first := true
	ui.Watch(opts.Visible, func(next, _ bool) {
		if first {
			first = false
			return
		}
		if entry.regGen == gen {
			applyVisible(next)
		}
	})
	ui.OnCleanup(func() {
		if entry.regGen == gen {
			applyVisible(false)
		}
	})
}

// BuildFileDropOverlay 绘制文件拖放悬停时的无边框全幅毛玻璃遮罩与居中错峰上浮图标提示（主窗格与子会话窗格共用）。
func BuildFileDropOverlay(key string) {
	pal := theme.Reader()
	reduced := ui.Untrack(theme.ReducedOf(pal))

	scrim := ui.Box().Key(key).Style(
		absFillStyles(
			s.ZIndex(50),
			s.Align(s.Center),
			s.Justify(s.Center),
			theme.MotionAttr(motion.BackdropFadeSpec()),
		)...,
	).IgnoreInput(true)

	primitive.AttachBackdropBlur(scrim, primitive.BackdropBlurSpec{
		Level: primitive.BlurSubtle,
		Tint: func(cur theme.Palette) s.Color {
			alpha := theme.Lerp(0.16, 0.10, cur.DarkMix)
			return cur.Shell.Alpha(alpha)
		},
		Fallback: func(cur theme.Palette) s.Color {
			return cur.Shell.Alpha(theme.Lerp(0.42, 0.36, cur.DarkMix))
		},
	})

	scrim.Children(func() {
		cluster := ui.Column().Style(
			s.Align(s.Center), s.Justify(s.Center), s.Gap(14),
		)
		applyDropClusterEntrance(cluster, reduced)
		cluster.Children(func() {
			buildDropIconCluster(pal, reduced)
			ui.Text(locales.ChatDropToAttach).Style(
				s.FontSize(14.5), s.FontWeight(theme.WeightMedium),
				s.TextColor(s.Palette.Text),
			)
		})
	})
}

func applyDropClusterEntrance(el ui.Element, reduced bool) {
	if reduced {
		return
	}
	prog := ui.Keyframes([]ui.Keyframe{
		{At: 0, Value: 0},
		{At: motion.DurationDropRingIn, Value: 1, Ease: motion.EaseCubicOut},
	})
	el.Style(
		ui.LiveOpacity(prog),
		ui.LivePose(func() s.Transform {
			k := prog.Get()
			return s.Transform{
				Scale:   1.02 - 0.02*k,
				OriginX: s.Frac(0.5),
				OriginY: s.Frac(0.5),
			}
		}),
	)
}

func buildDropIconCluster(pal ui.Reader[theme.Palette], reduced bool) {
	items := [3]struct {
		icon   *ui.SVG
		accent bool
		angle  float32
		restY  float32
	}{
		{icon: icons.FileText, angle: -6, restY: 2},
		{icon: icons.Image, accent: true, angle: 0, restY: -3},
		{icon: icons.FileCode, angle: 6, restY: 2},
	}
	ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
		for idx, item := range items {
			useAccent := item.accent
			tile := ui.Box().Style(
				s.Width(42), s.Height(42), s.BorderWidth(1),
				s.Align(s.Center), s.Justify(s.Center),
				theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
					bg := cur.Float
					border := cur.LineSoft
					if useAccent {
						bg = cur.Float.MixOklab(cur.Accent, theme.Lerp(0.08, 0.14, cur.DarkMix))
						border = cur.Accent.Alpha(theme.Lerp(0.28, 0.36, cur.DarkMix))
					}
					shadowCol := s.RGBA(0, 0, 0, theme.Lerp(0.08, 0.30, cur.DarkMix))
					return s.Of(
						s.Radius(cur.RBtn+2),
						s.Background(bg),
						s.BorderColor(border),
						s.Shadow(s.BoxShadow{Y: 6, Blur: 18, Spread: -2, Color: shadowCol}),
					)
				}),
			)
			applyDropIconRise(tile, idx, item.angle, item.restY, reduced)
			tile.Children(func() {
				ui.Icon(item.icon).Style(
					s.Width(19), s.Height(19), s.NoShrink(true),
					s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color {
						if useAccent {
							return cur.Accent
						}
						return cur.InkMuted
					})),
				)
			})
		}
	})
}

func applyDropIconRise(el ui.Element, idx int, angle, restY float32, reduced bool) {
	if reduced {
		el.Style(s.Pose(s.Transform{
			Y:       restY,
			Rotate:  angle,
			OriginX: s.Frac(0.5),
			OriginY: s.Frac(0.5),
		}))
		return
	}
	delay := time.Duration(max(0, idx)) * motion.DurationDropIconStagger
	frames := make([]ui.Keyframe, 0, 3)
	frames = append(frames, ui.Keyframe{At: 0, Value: 0})
	if delay > 0 {
		frames = append(frames, ui.Keyframe{At: delay, Value: 0})
	}
	frames = append(frames, ui.Keyframe{
		At:    delay + motion.DurationDropIconRise,
		Value: 1,
		Ease:  motion.EaseCubicOut,
	})
	prog := ui.Keyframes(frames)
	el.Style(
		ui.LiveOpacity(prog),
		ui.LivePose(func() s.Transform {
			k := prog.Get()
			return s.Transform{
				Y:       restY + 12*(1-k),
				Rotate:  angle * k,
				OriginX: s.Frac(0.5),
				OriginY: s.Frac(0.5),
			}
		}),
	)
}

// buildInlineRequestRow 在消息流底部（ItemInlineRequest）内联挂载当前会话审批/提问/计划/MCP 表单卡。
func (a *view) buildInlineRequestRow(cp *pane.ChatPane) {
	toolsHost := a.host.Tools
	if toolsHost == nil && a.host.Composer != nil {
		toolsHost = a.host.Composer.Tools
	}
	ui.Column().Key(paneScopedKey(cp, "inline-request-row")).Style(s.Width(s.Fill), s.Padding(0, 0, 6, 0)).Children(func() {
		chattools.BuildInlineRequestFor(a.app, toolsHost, cp)
	})
}

func (a *view) chatFindOverlaySpec(
	view *state.SessionView,
	cp *pane.ChatPane,
	vp *statetranscript.TranscriptViewport,
	readSnap func() transcriptSnap,
	readDockW, readListW func() float32,
	bumpWindow func(),
	readMsgs func() locales.Messages,
) viewport.ChatFindOverlaySpec {
	return viewport.ChatFindOverlaySpec{
		App:      a.app,
		View:     view,
		Pane:     cp,
		Viewport: vp,
		ReadSnap: func() viewport.FindSnap {
			sn := readSnap()
			return viewport.FindSnap{
				Items:        sn.items,
				Turns:        sn.turns,
				TotalRounds:  sn.totalRounds,
				RoundWeights: sn.roundWeights,
			}
		},
		ReadDockW:  readDockW,
		ReadListW:  readListW,
		BumpWindow: bumpWindow,
		ReadMsgs:   readMsgs,
		ScanMatches: func(q string, msgs locales.Messages) []pane.ChatFindMatch {
			return a.scanChatFindMatches(view, cp, q, msgs)
		},
		MessagesSig: func() uint64 { return chatmd.ChatFindMessagesSig(view) },
	}
}

func (a *view) backToLatestSpec(
	cp *pane.ChatPane,
	vp *statetranscript.TranscriptViewport,
	listEl *ui.ListElement[statetranscript.TranscriptItem, string],
	readContentBelow func() float32,
	readSnap func() transcriptSnap,
	bumpWindow func(),
	readRed func() bool,
	readMsgs func() locales.Messages,
	pal ui.Reader[theme.Palette],
	readDockW func() float32,
	bottom s.Attr,
) viewport.BackToLatestSpec {
	boundSID := paneSessionID(cp, nil)
	return viewport.BackToLatestSpec{
		App:               a.app,
		Pane:              cp,
		Viewport:          vp,
		ListEl:            listEl,
		ReadContentBelow:  readContentBelow,
		ReadHasLater:      func() bool { return readSnap().hasLater },
		BumpWindow:        bumpWindow,
		Reduced:           readRed,
		ReadMsgs:          readMsgs,
		Palette:           pal,
		ReadDockW:         readDockW,
		Bottom:            bottom,
		HasFloatingBanner: func() bool { return chattools.HasVisibleFloatingBannerFor(a.app, cp) },
		HasInlineRequest:  func() bool { return chattools.HasInlineRequestFor(a.app, cp) },
		AwayPillLabel: func(m locales.Messages) string {
			switch chattools.ActiveHumanRequestKindForSession(a.app, boundSID) {
			case statewf.RequestKindQuestion:
				return m.AskUserAwayPill()
			case statewf.RequestKindPlan:
				return m.PlanAwayPill()
			default:
				return m.ApprovalAwayPill()
			}
		},
	}
}

// buildMemoryUpdateHintBanner 在最近被后台整理进项目记忆的顶层会话顶部渲染可一键预览、可关闭的轻提示条。
func (a *view) buildMemoryUpdateHintBanner(cp *pane.ChatPane, readMsgs func() locales.Messages) {
	if cp != nil && cp.IsChild() {
		return
	}
	type memHintSnap struct {
		sid, summaryPath, fileName string
		ok                         bool
	}
	hintMemo := ui.NewMemo(func() memHintSnap {
		_, _ = a.app.WatchStageNav(), a.app.WatchChatBannerRev()
		_ = a.app.AgentRuntime.MemoryPreview.WatchHintRev()
		sid := paneSessionID(cp, a.app.CurrentView())
		if sid == "" {
			return memHintSnap{}
		}
		hint, ok := a.app.AgentRuntime.MemoryPreview.SessionHint(sid)
		return memHintSnap{sid: sid, summaryPath: hint.SummaryPath, fileName: hint.FileName, ok: ok}
	})
	ui.Show(func() bool { return hintMemo.Get().ok }, func() {
		pal := theme.Reader()
		ui.Box().Key(paneScopedKey(cp, "memory-updated-banner")).Style(
			s.Width(s.Fill),
			s.Padding(8, 16, 0, 16),
			theme.MotionAttr(motion.CollapseSpec()),
		).Children(func() {
			feedback.NoticeBar(feedback.NoticeBarSpec{
				Key:     paneScopedKey(cp, "memory-updated-notice"),
				Tone:    feedback.NoticeInfo,
				Icon:    icons.Brain,
				Compact: true,
				Text: func() string {
					sn := hintMemo.Get()
					return readMsgs().MemoryUpdatedBanner(sn.fileName)
				},
				Actions: func() {
					curP := pal.Peek()
					ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space4), s.NoShrink(true)).Children(func() {
						if a.host.OpenMemoryPreview != nil {
							action.Button(action.ButtonSpec{
								Key:   paneScopedKey(cp, "memory-updated-view"),
								Label: func() string { return readMsgs().MemoryUpdatedViewAction() },
								Tone:  action.ToneSecondary,
								Size:  action.SizeSM,
								OnClick: func() {
									sn := hintMemo.Peek()
									if sn.ok && a.host.OpenMemoryPreview != nil {
										a.host.OpenMemoryPreview(sn.summaryPath, sn.fileName)
									}
								},
							})
						}
						action.IconButton(action.IconSpec{
							Key:      paneScopedKey(cp, "memory-updated-dismiss"),
							Icon:     icons.Close,
							Label:    func() string { return readMsgs().CommonDismissToast() },
							Size:     24,
							IconSize: 12,
							Radius:   curP.RSM,
							OnClick: func() {
								sn := hintMemo.Peek()
								if sn.sid != "" {
									a.app.AgentRuntime.MemoryPreview.DismissSessionHint(sn.sid)
								}
							},
						})
					})
				},
			})
		})
	})
}

// buildChatPaneBanners 在不可压缩容器内挂载报错、管家与记忆更新提示条，并把实高读取器绑定到当前 ChatPane。
func (a *view) buildChatPaneBanners(cp *pane.ChatPane, readMsgs func() locales.Messages, pal ui.Reader[theme.Palette]) {
	bannerHost := ui.Column().Key(paneScopedKey(cp, "pane-banners")).Style(s.Width(s.Fill), s.NoShrink(true))
	bannerSize := bannerHost.Size()
	// 因为欢迎页通过同帧响应式的 LiveStageH 计算居中高度（不再优先读滞后一帧的 scSize），
	// 所以记录提示条容器的实高读取器供欢迎页扣减，并用世代号避免重挂载时旧清理覆盖新绑定。
	cp.BannerHGen++
	bannerHGen := cp.BannerHGen
	prevBannerH := cp.BannerH
	cp.BannerH = func() float32 { return bannerSize.Get().Height }
	ui.OnCleanup(func() {
		if cp.BannerHGen == bannerHGen {
			cp.BannerH = prevBannerH
		}
	})
	bannerHost.Children(func() {
		errMemo := ui.NewMemo(func() string {
			_ = a.app.WatchChatBannerRev()
			return a.getErrorText()
		})
		ui.Show(func() bool { return errMemo.Get() != "" }, func() {
			ui.Row().Key(paneScopedKey(cp, "error-banner")).Style(
				s.Width(s.Fill), s.Padding(8, 16), s.Gap(8), s.Align(s.Center),
				s.Background(s.Palette.Danger.Alpha(0.10)),
				theme.MotionAttr(motion.CollapseSpec()),
			).Children(func() {
				ui.Text(errMemo.Get).Style(s.FontSize(12.5), s.TextColor(s.Palette.Danger), s.Grow(1), s.MinWidth(0)).Selectable()
				primitive.ClickableBox(primitive.ClickableBoxSpec{
					Key: paneScopedKey(cp, "error-dismiss"), Tone: primitive.ToneBare,
					Radius: primitive.RadiusSM, Width: 22, Height: 22, Justify: s.Center,
					Label: func() string { return readMsgs().CommonDismissToast() },
					OnClick: func() {
						a.clearErrorText()
					},
					Children: func(_ primitive.InteractiveState) {
						ui.Icon(icons.Close).Style(s.Width(12), s.Height(12), s.TextColor(s.Palette.Danger))
					},
				})
			})
		})
		stewardMemo := ui.NewMemo(func() string {
			_, _, _ = a.app.WatchStageNav(), a.app.WatchChatBannerRev(), a.app.SidebarSignals().WatchSessions()
			_ = a.app.PluginsSignals().WatchSteward()
			if st := a.app.AgentRuntime.Steward; st.Active {
				if st.RelayNotice != "" {
					return st.RelayNotice
				}
				return readMsgs().StewardActiveNotice(st.DisplayName)
			}
			if summary, ok := a.app.FindSession(paneSessionID(cp, a.app.CurrentView())); ok && summary.Steward != "" {
				return readMsgs().SessionStewardActiveNotice(summary.Steward)
			}
			return ""
		})
		ui.Show(func() bool { return stewardMemo.Get() != "" }, func() {
			ui.Row().Key(paneScopedKey(cp, "steward-active-banner")).Style(
				s.Width(s.Fill), s.Padding(8, 16), s.Gap(8), s.Align(s.Center), s.BorderWidth(0, 0, 1, 0),
				theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
					return s.Of(s.Background(cur.Accent.Alpha(0.11)), s.BorderColor(cur.Accent.Alpha(0.28)))
				}),
				theme.MotionAttr(motion.CollapseSpec()),
			).Children(func() {
				ui.Icon(icons.ShieldCheck).Style(s.Width(14), s.Height(14), s.TextColor(palAccent(pal)), s.NoShrink(true))
				ui.Text(stewardMemo.Get).Style(s.FontSize(12.5), s.TextColor(s.Palette.Text), s.Grow(1), s.MinWidth(0))
				primitive.ClickableBox(primitive.ClickableBoxSpec{
					Key: paneScopedKey(cp, "steward-stop-btn"), Tone: primitive.ToneCard,
					Radius: primitive.RadiusSM, Height: 24, Padding: s.Padding(0, 10), Justify: s.Center,
					Label: func() string { return readMsgs().StewardStopButton() },
					OnClick: func() {
						if a.app.AgentRuntime.Steward.Active && a.host.StopSteward != nil {
							a.host.StopSteward()
						} else if summary, ok := a.app.FindSession(paneSessionID(cp, a.app.CurrentView())); ok && summary.Steward != "" && a.host.StopSessionSteward != nil {
							a.host.StopSessionSteward(summary.ID)
						}
					},
					Children: func(_ primitive.InteractiveState) {
						ui.Text(func() string { return readMsgs().StewardStopButton() }).Style(s.FontSize(12), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text))
					},
				})
			})
		})
		a.buildMemoryUpdateHintBanner(cp, readMsgs)
	})
}

const userBubbleVideoThumbMaxSide = 256

func collectBubbleVideoFiles(a *view, sentFiles []kit.SentAttachment) []kit.SentAttachment {
	if a == nil || a.host == nil || a.host.Markdown == nil || a.host.Markdown.VideoThumbState == nil {
		return nil
	}
	var out []kit.SentAttachment
	for _, f := range sentFiles {
		if f.IsImage || f.IsFolder || f.Kind != kit.AttachmentKindVideo || strings.TrimSpace(f.Path) == "" {
			continue
		}
		out = append(out, f)
	}
	return out
}

func (a *view) buildUserBubbleVideoTile(
	cp *pane.ChatPane,
	msgID int,
	idx int,
	file kit.SentAttachment,
	_ ui.Reader[theme.Palette],
	attCtxMenu *overlay.PointMenuController[userBubbleAttMenuPayload],
) {
	if a == nil || a.host == nil || a.host.Markdown == nil || a.host.Markdown.VideoThumbState == nil {
		return
	}
	title := strings.TrimSpace(file.Name)
	if title == "" {
		title = filepath.Base(file.Path)
	}
	var tileEl ui.Element
	metaMemo := ui.NewMemo(func() pane.VideoThumbMeta {
		_ = a.app.Composer.VideoThumbs.EnsureVersion().Get()
		m, _ := a.host.Markdown.VideoThumbState(file.Path, userBubbleVideoThumbMaxSide)
		return m
	})
	tile := videoplayer.ThumbTile(videoplayer.ThumbTileSpec{
		Key:      paneScopedKey(cp, fmt.Sprintf("uvid-%d-%d", msgID, idx)),
		Size:     80,
		Label:    func() string { return locales.PreviewVideoPlayerLabel() + " " + title },
		Tooltip:  func() string { return title },
		Bitmap:   func() *ui.Bitmap { return metaMemo.Get().Bitmap },
		Duration: func() time.Duration { return metaMemo.Get().Duration },
		Ref:      &tileEl,
		OnClick: func() {
			pid := paneID(cp)
			chatmd.ReleaseInlineVideosForPane(a.host.Markdown, pid)
			origin := ui.Rect{}
			valid := false
			if tileEl.Valid() {
				origin = tileEl.Bounds()
				valid = origin.W > 4 && origin.H > 4
			}
			meta := ui.Untrack(metaMemo.Get)
			a.app.OpenVideoLightboxFor(pid, stateoverlay.VideoLightboxState{
				Path:          file.Path,
				Title:         title,
				OriginRect:    origin,
				OriginValid:   valid,
				Poster:        meta.Bitmap,
				NaturalWidth:  meta.Width,
				NaturalHeight: meta.Height,
			})
		},
	})
	if attCtxMenu != nil {
		overlay.BindRightClick(tile, func(pt ui.Point) {
			attCtxMenu.Open(pt, file.Label, userBubbleAttMenuPayload{target: file})
		})
	}
}
