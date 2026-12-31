// panel.go 实现原生子智能体右侧面板入口 BuildSubagentsPane：
// 直连 collabdata.SubagentPanelSnapshot 与 WatchTasks，渲染单智能体 AI Mascot 详情头、
// 1 秒条件节拍器、错误横幅、140ms 切换淡入与本地子会话/只读详情主区域。
package subagents

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/core/agent/delivery"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/edgefade"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/mascot"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type panelBodyKey struct {
	Empty    bool
	ReadOnly bool
	TaskID   string
	ChildID  string
	State    delivery.TaskState
}

type panelHeaderSnap struct {
	TaskID, ParentID, Agent, Title, Badge    string
	MetaText, LiveAct, ColorName             string
	Variant                                  mascot.Variant
	State                                    delivery.TaskState
	MascotSt                                 mascot.State
	Waiting, Reconnecting, CanStop, Stopping bool
}

type detailRenderKey struct {
	id                 string
	state              delivery.TaskState
	provider           string
	promptLen          int
	activityDigest     string
	resultLen          int
	errorLen           int
	yieldedCount       int
	yieldWarningsCount int
	resumable          bool
	resumedCount       int
	stopReason         string
	incomplete         bool
}

type panelController struct {
	opts               PaneOptions
	host               *Host
	r                  ui.Reader[theme.Palette]
	c                  *ui.Context
	alive              bool
	viewKey            string
	stateSig           *ui.Signal[*collabdata.SubagentPanelSnapshot]
	stateMemo          *ui.Memo[*collabdata.SubagentPanelSnapshot]
	stoppingSig        *ui.Signal[string]
	resumingSig        *ui.Signal[string]
	errorSig           *ui.Signal[string]
	scroll             *ui.ScrollState
	briefOpen          map[string]bool
	copiedUntil        map[string]time.Time
	wayBackDrafted     map[string]bool
	lastSelected       string
	lastNotifiedParent string
	lastNotifiedTask   string
}

// BuildSubagentsPane 渲染原生子智能体右侧面板（须在 UI 主线程调用，零 RPC、零 pkg/pluginapi）。
func BuildSubagentsPane(opts PaneOptions, host *Host) {
	h := host.orEmpty()
	if opts.TabRef.Valid() {
		h.ensureTab(opts.TabRef)
	}
	parentID := strings.TrimSpace(opts.TabRef.Owner.SessionID)
	boundID := h.boundTaskID(opts.TabRef.ID)
	initSnap := loadPanelSnapshot(h, parentID, boundID)

	ctrl := &panelController{
		opts:           opts,
		host:           h,
		r:              theme.Reader(),
		c:              ui.Current(),
		alive:          true,
		viewKey:        fmt.Sprintf("subagents-panel-%s-%d", collabdata.SanitizeKey(cmp.Or(opts.PaneID, "main")), opts.TabRef.ID),
		stateSig:       ui.NewSignal(&initSnap),
		stoppingSig:    ui.NewSignal(""),
		resumingSig:    ui.NewSignal(""),
		errorSig:       ui.NewSignal(""),
		scroll:         ui.NewScrollState(),
		briefOpen:      map[string]bool{},
		copiedUntil:    map[string]time.Time{},
		wayBackDrafted: map[string]bool{},
	}
	ctrl.stateMemo = ui.NewMemoFunc(func() *collabdata.SubagentPanelSnapshot { return ctrl.stateSig.Get() }, func(a, b *collabdata.SubagentPanelSnapshot) bool {
		return (a == nil && b == nil) || (a != nil && b != nil && a.Equal(*b))
	})
	if pid := cmp.Or(initSnap.ParentSessionID, parentID); pid != "" {
		h.tracker().ObserveBaseline(pid, initSnap.Tasks)
	}
	ctrl.bindLifecycle()
	ctrl.buildRoot()
}

func loadPanelSnapshot(h *Host, parentID, boundTaskID string) collabdata.SubagentPanelSnapshot {
	if h != nil && h.LoadSnapshot != nil {
		snap := h.LoadSnapshot(parentID, boundTaskID)
		if snap.ParentSessionID == "" {
			snap.ParentSessionID = parentID
		}
		if snap.SelectedTaskID == "" && boundTaskID != "" {
			snap.SelectedTaskID = boundTaskID
		}
		return snap
	}
	return collabdata.SubagentPanelSnapshot{ParentSessionID: parentID, SelectedTaskID: boundTaskID}
}

func (p *panelController) bindLifecycle() {
	var unsub func()
	if p.host.WatchTasks != nil {
		unsub = p.host.WatchTasks(p.c, func() {
			postToUI(p.c, &p.alive, p.refreshFromHost)
		})
	}
	if tabRev := p.host.tabRevSignal(); tabRev != nil {
		firstTabRev := true
		ui.Watch(tabRev.Get, func(_, _ uint64) {
			if firstTabRev {
				firstTabRev = false
				return
			}
			postToUI(p.c, &p.alive, p.refreshFromHost)
		})
	}
	if p.opts.Shown != nil {
		first := true
		// ui.Watch 挂载期同步触发一次，用 first 守卫跳过首帧并仅在面板从可见切为隐藏时登记手动关闭。
		ui.Watch(p.opts.Shown.Get, func(cur, prev bool) {
			if first {
				first = false
				return
			}
			if prev && !cur {
				if pid := p.liveParentID(); pid != "" {
					p.host.tracker().MarkManualClosed(pid)
				}
			}
		})
	}
	ui.OnCleanup(func() {
		p.alive = false
		if unsub != nil {
			unsub()
		}
	})
	postToUI(p.c, &p.alive, func() {
		p.notifySelectedTask(*p.stateSig.Peek())
	})
}

func (p *panelController) liveParentID() string {
	if st := p.host.tab(p.opts.TabRef.ID); st != nil {
		if sid := strings.TrimSpace(st.Owner.SessionID); sid != "" {
			return sid
		}
	}
	if sid := strings.TrimSpace(p.opts.TabRef.Owner.SessionID); sid != "" {
		return sid
	}
	if p.stateSig != nil {
		if cur := p.stateSig.Peek(); cur != nil {
			return strings.TrimSpace(cur.ParentSessionID)
		}
	}
	return ""
}

func (p *panelController) refreshFromHost() {
	parentID := p.liveParentID()
	boundID := p.host.boundTaskID(p.opts.TabRef.ID)
	next := loadPanelSnapshot(p.host, parentID, boundID)
	p.applyIncomingState(next)
}

func (p *panelController) applyIncomingState(next collabdata.SubagentPanelSnapshot) {
	prevParent := cmp.Or(p.stateSig.Peek().ParentSessionID, p.liveParentID())
	nextParent := cmp.Or(next.ParentSessionID, p.liveParentID())
	if prevParent != "" && nextParent != "" && prevParent != nextParent {
		p.errorSig.Set("")
		p.host.tracker().ObserveBaseline(nextParent, next.Tasks)
	} else if nextParent != "" {
		_, _ = p.host.tracker().Evaluate(nextParent, next.Tasks)
	}
	if stopID := p.stoppingSig.Peek(); stopID != "" && !isTaskActiveInSnap(next, stopID) {
		p.stoppingSig.Set("")
	}
	if resumeID := p.resumingSig.Peek(); resumeID != "" && isTaskActiveInSnap(next, resumeID) {
		p.resumingSig.Set("")
	}
	copyVal := next
	p.stateSig.Set(&copyVal)
	p.notifySelectedTask(copyVal)
}

func (p *panelController) notifySelectedTask(snap collabdata.SubagentPanelSnapshot) {
	if p.host.OnSelectedTask == nil {
		return
	}
	det, ok := snap.SelectedTask()
	parentID := cmp.Or(det.ParentSessionID, snap.ParentSessionID, p.liveParentID())
	taskID := ""
	if ok {
		taskID = strings.TrimSpace(det.ID)
	}
	if parentID == p.lastNotifiedParent && taskID == p.lastNotifiedTask {
		return
	}
	p.lastNotifiedParent = parentID
	p.lastNotifiedTask = taskID
	p.host.OnSelectedTask(parentID, taskID)
}

func (p *panelController) buildRoot() {
	rootAttrs := []s.Attr{s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Background(s.Palette.Background), s.Overflow(s.Clip)}
	if p.opts.Width != nil {
		rootAttrs = append(rootAttrs, dynamicDimAttr(p.opts.Width, func(v float32) s.Attr { return s.Width(v) }))
	}
	if p.opts.Height != nil {
		rootAttrs = append(rootAttrs, dynamicDimAttr(p.opts.Height, func(v float32) s.Attr { return s.Height(v) }))
	}
	hasTasksMemo := ui.NewMemo(func() bool { return len(p.stateMemo.Get().Tasks) > 0 })

	ui.Column().Key(p.viewKey).Style(rootAttrs...).Children(func() {
		ui.Show(hasTasksMemo, func() {
			p.buildSingleAgentHeader()
		})
		p.buildErrorBanner()
		p.buildBodyRegion()
	})
}

func (p *panelController) buildSingleAgentHeader() {
	hdrKey, hdrHover := p.viewKey+"-hdr", ui.NewSignal(false)
	runningMemo := ui.NewMemo(func() bool {
		det, ok := p.stateMemo.Get().SelectedTask()
		return ok && det.State == delivery.TaskRunning
	})
	tickSig := mountSecondTicker(runningMemo.Get)
	snapMemo := ui.NewMemo(func() panelHeaderSnap {
		snap := *p.stateMemo.Get()
		if runningMemo.Get() {
			_ = tickSig.Get()
		}
		return p.computeHeaderSnap(snap, p.stoppingSig.Get(), p.c.Now())
	})

	row := ui.Row().Key(hdrKey).Style(
		s.Width(s.Fill), s.NoShrink(true), s.Padding(theme.Space8, theme.Space10),
		s.Gap(theme.Space10), s.Align(s.Center), s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border),
	)
	row.OnHover(hdrHover.Set)
	row.Children(func() {
		ui.DynamicOn(func() [2]string {
			sn := snapMemo.Get()
			return [2]string{sn.ColorName, string(sn.Variant)}
		}, func(mk [2]string) {
			if mk[0] == "" {
				return
			}
			mascot.View(func() mascot.State { return snapMemo.Get().MascotSt }, mascot.Options{
				Key: hdrKey + "-mascot-" + mk[1] + "-" + mk[0], Variant: mascot.Variant(mk[1]),
				Size: 26, ColorName: mk[0], HostHovered: hdrHover.Get,
				Label: func() string {
					sn := snapMemo.Get()
					return "@" + sn.Agent + " " + sn.Title
				},
			})
		})

		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
				ui.Text(func() string { return snapMemo.Get().Title }).Key(hdrKey+"-title").Style(
					s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightSemibold),
					s.TextColor(s.Palette.Text), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
				)
				buildTintedPill(p.r, hdrKey+"-badge", nil, theme.FontMicro, func() string { return snapMemo.Get().Badge },
					func(cur theme.Palette) (s.Color, s.Color) {
						sn := snapMemo.Get()
						return headerBadgeColors(sn.State, sn.Stopping, sn.Waiting, sn.Reconnecting, cur)
					})
			})
			p.buildHeaderSubline(snapMemo)
		})

		ui.Show(func() bool { return snapMemo.Get().CanStop }, func() {
			action.IconButton(action.IconSpec{
				Key: hdrKey + "-stop", Icon: icons.CircleStop, Size: theme.HeightSM, IconSize: 15,
				Tone: action.IconToneDangerHover, ShrinkZero: true, Disabled: func() bool { return snapMemo.Get().Stopping },
				Label: locales.CommonStop, Tooltip: locales.SubagentsStopTooltip,
				OnClick: func() {
					if sn := snapMemo.Peek(); sn.TaskID != "" && sn.CanStop && !sn.Stopping {
						p.stopTask(sn.TaskID, sn.ParentID)
					}
				},
			})
		})
	})
}

func (p *panelController) buildHeaderSubline(snapMemo *ui.Memo[panelHeaderSnap]) {
	ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.Space6), s.Overflow(s.Clip)).Children(func() {
		buildFaintLabel(p.r, func() string { return "@" + snapMemo.Get().Agent }, s.Font("monospace"), s.NoShrink(true))
		ui.Show(func() bool { return snapMemo.Get().MetaText != "" }, func() {
			ui.Text(func() string { return snapMemo.Get().MetaText }).Style(
				s.FontSize(theme.FontLabel), s.FontFeatures("tnum"), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
				s.TextColor(func() s.Color {
					cur, sn := p.r.Get(), snapMemo.Get()
					if sn.State == delivery.TaskFailed {
						return cur.Danger
					}
					if sn.Waiting {
						return cur.Accent
					}
					return cur.InkFaint
				}),
			)
		})
		ui.Show(func() bool { return snapMemo.Get().LiveAct != "" }, func() {
			buildFaintLabel(p.r, func() string { return snapMemo.Get().LiveAct }, s.Ellipsis("…"), s.Shrink(2), s.MinWidth(0))
		})
	})
}

func (p *panelController) computeHeaderSnap(snap collabdata.SubagentPanelSnapshot, stopID string, now time.Time) panelHeaderSnap {
	detail, ok := snap.SelectedTask()
	if !ok {
		return panelHeaderSnap{}
	}
	agent := collabdata.CleanNativeAgentDisplay(detail.Agent, detail.Provider, p.host.EngineMeta)
	var avatars map[string]display.Avatar
	if p.host.RoleAvatars != nil {
		avatars = p.host.RoleAvatars()
	}
	av := TaskAvatarFor(snap.Tasks, detail.ID, agent, avatars)

	var liveMeta collabdata.ChildLiveMeta
	if p.host.ChildLiveMeta != nil && !detail.IsReadOnly() && strings.TrimSpace(detail.ChildSessionID) != "" {
		liveMeta = p.host.ChildLiveMeta(strings.TrimSpace(detail.ChildSessionID))
	}
	waiting := detail.WaitingApproval || liveMeta.WaitingApproval
	reconnecting := detail.State.IsActive() && (detail.Reconnecting || liveMeta.Reconnecting)
	isStopping := detail.State.IsActive() && (detail.Stopping || (stopID != "" && stopID == detail.ID))

	badge := collabdata.TaskStateLabel(detail.State)
	switch {
	case isStopping:
		badge = locales.BgJobStatusStopping()
	case waiting:
		badge = locales.NotifyStatusApproval()
	case reconnecting:
		badge = locales.SubagentsStateReconnecting()
	}
	liveAct := ""
	if detail.State == delivery.TaskRunning && !isStopping && !waiting && !reconnecting {
		liveAct = cleanNativeActivityPreview(cmp.Or(strings.TrimSpace(liveMeta.CurrentActivity), strings.TrimSpace(detail.CurrentActivity)))
	}
	writing := detail.Writing || liveMeta.Writing
	return panelHeaderSnap{
		TaskID:       detail.ID,
		ParentID:     cmp.Or(detail.ParentSessionID, snap.ParentSessionID, p.liveParentID()),
		Agent:        agent,
		Title:        cmp.Or(strings.TrimSpace(detail.Description), "@"+agent, locales.SubagentsSubtaskFallback()),
		Badge:        badge,
		MetaText:     headerMetaText(detail, now),
		LiveAct:      liveAct,
		ColorName:    cmp.Or(string(av.Color), "blue"),
		Variant:      display.MascotVariantForAvatar(av),
		State:        detail.State,
		MascotSt:     MascotStateForTask(detail.State, waiting, writing, liveAct),
		Waiting:      waiting,
		Reconnecting: reconnecting,
		CanStop:      detail.CanStop() && !isStopping,
		Stopping:     isStopping,
	}
}

func (p *panelController) buildErrorBanner() {
	ui.Show(func() bool { return strings.TrimSpace(p.errorSig.Get()) != "" }, func() {
		ui.Row().Key(p.viewKey+"-err-banner").Style(
			s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center), s.Padding(theme.Space6, theme.Space10),
			s.Gap(theme.Space6), s.BorderWidth(0, 0, 1, 0),
			theme.StyleOf(p.r, func(cur theme.Palette) s.Attr {
				return s.Of(s.Background(cur.Danger.Alpha(0.10)), s.BorderColor(cur.Danger.Alpha(0.35)))
			}),
		).Children(func() {
			buildSmallIcon(icons.TriangleAlert, 13, palDanger(p.r))
			ui.Text(func() string { return p.errorSig.Get() }).Style(s.FontSize(theme.FontLabel), s.TextColor(s.Palette.Danger), s.Grow(1), s.MinWidth(0))
			action.IconButton(action.IconSpec{
				Key: p.viewKey + "-err-dismiss", Icon: icons.Close, Size: 20, IconSize: 11, ShrinkZero: true,
				Label: locales.CommonDismissToast, Tooltip: locales.CommonDismissToast, OnClick: func() { p.errorSig.Set("") },
			})
		})
	})
}

func (p *panelController) buildBodyRegion() {
	reducedFn := theme.ReducedOf(p.r)
	ui.DynamicOn(func() panelBodyKey {
		snap := *p.stateMemo.Get()
		det, ok := snap.SelectedTask()
		if !ok {
			return panelBodyKey{Empty: true}
		}
		return panelBodyKey{ReadOnly: det.IsReadOnly(), TaskID: det.ID, ChildID: strings.TrimSpace(det.ChildSessionID), State: det.State}
	}, func(bk panelBodyKey) {
		if bk.Empty {
			p.buildEmptyState()
			return
		}
		animate := p.lastSelected != "" && p.lastSelected != bk.TaskID
		p.lastSelected = bk.TaskID
		wrap := ui.Column().Key(fmt.Sprintf("%s-body-%s", p.viewKey, collabdata.SanitizeKey(bk.TaskID))).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
		if animate && !ui.Untrack(reducedFn) {
			fadeSpec := ui.Animation{Duration: 140 * time.Millisecond, Ease: theme.EasePlumeOut}
			op := ui.NewAnimated(0, fadeSpec)
			wrap.Style(ui.LiveOpacity(op))
			postToUI(p.c, &p.alive, func() { op.Animate(1, fadeSpec) })
		}
		wrap.Children(func() {
			if !bk.ReadOnly && bk.ChildID != "" && p.host.BuildChild != nil {
				p.host.BuildChild(bk.ChildID, p.buildChildPaneConfig(bk.TaskID))
				return
			}
			p.buildScrollableDetail(bk.TaskID)
		})
	})
}

func (p *panelController) buildScrollableDetail(taskID string) {
	detailKey := fmt.Sprintf("%s-detail-%s", p.viewKey, collabdata.SanitizeKey(taskID))
	ui.Column().Key(detailKey).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
		layout.NativeScroll(detailKey+"-scroll", p.scroll, layout.NativeScrollOptions{
			OnScrollElement: func(sc ui.Element) { edgefade.AttachVerticalScroll(sc, p.scroll, 14, 24) },
		}, func() {
			ui.DynamicOn(func() detailRenderKey {
				det, _ := p.stateMemo.Get().SelectedTask()
				return detailRenderKey{
					id:                 det.ID,
					state:              det.State,
					provider:           det.Provider,
					promptLen:          len(det.Prompt),
					activityDigest:     nativeActivityFingerprint(det.ActivityLog, det.CurrentActivity),
					resultLen:          len(det.ResultText),
					errorLen:           len(det.Error),
					yieldedCount:       len(det.Yielded),
					yieldWarningsCount: len(det.YieldWarnings),
					resumable:          det.Resumable,
					resumedCount:       det.ResumedCount,
					stopReason:         det.StopReason,
					incomplete:         det.IsIncomplete(),
				}
			}, func(_ detailRenderKey) {
				snap := *p.stateMemo.Peek()
				det, ok := snap.SelectedTask()
				if !ok {
					return
				}
				showWB := det.ShowWayBack()
				if strings.TrimSpace(det.Prompt) == "" && !det.State.IsActive() && !det.HasReportOutput() && !hasNativeActivity(det) && !showWB {
					ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
						feedback.EmptyState(feedback.EmptySpec{
							Key: detailKey + "-noout", Icon: icons.Bot,
							Title: locales.SubagentsNoFinalOutput,
						})
					})
					return
				}
				ui.Column().Key(detailKey+"-content").Style(s.Width(s.Fill), s.Padding(theme.Space12, theme.Space16), s.Gap(theme.Space10)).Children(func() {
					if strings.TrimSpace(det.Prompt) != "" {
						buildTaskBrief(p.r, detailKey, det.Prompt, p.briefOpen)
					}
					if hasNativeActivity(det) {
						buildNativeActivityCard(p.r, detailKey+"-activity", det, p.host)
					}
					if det.HasReportOutput() {
						buildReportSection(p.r, detailKey+"-report", det, p.copiedUntil)
					}
					if showWB {
						parentID := cmp.Or(det.ParentSessionID, snap.ParentSessionID, p.liveParentID())
						buildWayBackRow(p.r, p.host, detailKey+"-wb", parentID, det, p.wayBackDrafted, p.resumingSig, p.resumeTask)
					}
				})
			})
		})
		ui.Show(func() bool {
			det, ok := p.stateMemo.Get().SelectedTask()
			return ok && det.IsReadOnly()
		}, func() {
			ui.DynamicOn(func() string {
				det, _ := p.stateMemo.Get().SelectedTask()
				return det.Provider
			}, func(prov string) {
				buildReadOnlyFooterNotice(p.r, detailKey+"-ro-footer", p.host, prov)
			})
		})
	})
}

func (p *panelController) stopTask(taskID, parentID string) {
	if p.host.StopTask == nil || strings.TrimSpace(taskID) == "" {
		return
	}
	p.errorSig.Set("")
	p.stoppingSig.Set(taskID)
	if err := p.host.StopTask(cmp.Or(parentID, p.liveParentID()), taskID); err != nil {
		if p.stoppingSig.Peek() == taskID {
			p.stoppingSig.Set("")
		}
		p.errorSig.Set(err.Error())
		return
	}
	postToUI(p.c, &p.alive, p.refreshFromHost)
}

func (p *panelController) resumeTask(taskID, parentID string) {
	if p.host.ResumeTask == nil || strings.TrimSpace(taskID) == "" {
		return
	}
	p.errorSig.Set("")
	p.resumingSig.Set(taskID)
	p.host.ResumeTask(cmp.Or(parentID, p.liveParentID()), taskID, func(err error) {
		postToUI(p.c, &p.alive, func() {
			if p.resumingSig.Peek() == taskID {
				p.resumingSig.Set("")
			}
			if err != nil {
				p.errorSig.Set(err.Error())
				return
			}
			p.refreshFromHost()
		})
	})
}

func isTaskActiveInSnap(snap collabdata.SubagentPanelSnapshot, taskID string) bool {
	for _, t := range snap.Tasks {
		if t.ID == taskID {
			return t.State.IsActive()
		}
	}
	return false
}

func dynamicDimAttr(rd ui.Reader[float32], apply func(float32) s.Attr) s.Attr {
	return s.Dynamic(func() s.Attr {
		if v := rd.Get(); v > 0 {
			return apply(v)
		}
		return s.Attr{}
	})
}
