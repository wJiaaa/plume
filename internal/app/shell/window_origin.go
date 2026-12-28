// window_origin.go 让主窗口启动后停在该在的位置：首次居中，之后停在上次关掉的地方。
// macOS 开着台前调度时，系统会在窗口显示的瞬间把它往右推，给左侧缩略图让位。
package shell

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/chat/composer/spawnbar"
	"plume/internal/app/chat/tools/spawncards"
	deskonboarding "plume/internal/app/desktop/onboarding"
	panelframe "plume/internal/app/panel/frame"
	panelsidechat "plume/internal/app/panel/sidechat"
	"plume/internal/app/shell/pluginops/capabilities"
	"plume/internal/app/shell/pluginops/collab"
	turncollab "plume/internal/app/shell/turnctl/collab"
	collabsessions "plume/internal/app/shell/turnctl/collab/sessions"
	collabsidechat "plume/internal/app/shell/turnctl/collab/sidechat"
	collabspawnsession "plume/internal/app/shell/turnctl/collab/spawnsession"
	"plume/internal/app/state"
	"plume/internal/app/state/extensions/collabdata"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit/modelpicker"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent/delivery/subagent"
	"plume/internal/core/commands"
	"plume/internal/infra/locales"
	"plume/internal/infra/platform"
	"plume/internal/ui/tokens/icons"
)

// windowPinPeriod 是显示后继续纠正位置的时长；系统的推移只发生在刚显示时，之后窗口归用户摆放。
const windowPinPeriod = 1500 * time.Millisecond

// savedWindowOrigin 返回 MyGo 为指定 StateKey 记下的窗口左上角；没有有效记录时返回 false。
func savedWindowOrigin(key string) (mygo.Point, bool) {
	dir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil || strings.TrimSpace(dir) == "" {
		return mygo.Point{}, false
	}
	raw, err := os.ReadFile(filepath.Join(dir, "window-state.json"))
	if err != nil {
		return mygo.Point{}, false
	}
	return parseSavedWindowOrigin(raw, key)
}

func parseSavedWindowOrigin(raw []byte, key string) (mygo.Point, bool) {
	var states map[string]struct {
		X          int  `json:"x"`
		Y          int  `json:"y"`
		Width      int  `json:"width"`
		Height     int  `json:"height"`
		Maximized  bool `json:"maximized"`
		FullScreen bool `json:"fullScreen"`
	}
	if err := json.Unmarshal(raw, &states); err != nil {
		return mygo.Point{}, false
	}
	st, ok := states[key]
	if !ok || st.Width <= 0 || st.Height <= 0 || st.Maximized || st.FullScreen {
		return mygo.Point{}, false
	}
	return mygo.Point{X: st.X, Y: st.Y}, true
}

// pushedAside 判断窗口是否被系统水平推开：高度位置没变、只往右移。用户拖动或换屏后的位置不符合，不去纠正。
func pushedAside(cur, want mygo.Point) bool {
	return cur.Y == want.Y && cur.X > want.X
}

// pinMainWindowOrigin 在窗口显示前后的一小段时间里，把被系统推开的窗口放回 want。
func pinMainWindowOrigin(win *mygo.Window, want mygo.Point) {
	var until time.Time
	restore := func() {
		if !until.IsZero() && time.Now().After(until) {
			return
		}
		b := win.Bounds()
		if pushedAside(mygo.Point{X: b.X, Y: b.Y}, want) {
			platform.SetWindowOriginUnconstrained(win.NativeHandle(), want.X, want.Y)
		}
	}
	restore()
	win.OnShow(func() {
		if until.IsZero() {
			until = time.Now().Add(windowPinPeriod)
		}
		restore()
	})
	win.OnMove(restore)
}

// prepareMainWindowPlacement 给主窗口填上首次启动的居中位置，返回建好窗口后要做的归位动作：
// 平时停回上次的位置，播放开场时改为居中并只保留上次的大小。
func prepareMainWindowPlacement(options *mygo.WindowOptions, playIntro bool) func(*mygo.Window) {
	center := deskonboarding.ComputeDefaultMainWindowBounds(options.Width, options.Height, deskonboarding.CollectDisplaySpecs())
	if !center.Empty() {
		options.Width, options.Height = center.Dx(), center.Dy()
		options.Position = &mygo.Point{X: center.Min.X, Y: center.Min.Y}
	}
	origin, ok := savedWindowOrigin(options.StateKey)
	if !ok && !center.Empty() {
		origin, ok = mygo.Point{X: center.Min.X, Y: center.Min.Y}, true
	}
	return func(win *mygo.Window) {
		if playIntro {
			// 开场的小窗口从正中放大成主窗口，所以不沿用上次的位置。
			if at, centered := centerMainWindow(win); centered {
				origin, ok = at, true
			}
		}
		if ok {
			pinMainWindowOrigin(win, origin)
		}
	}
}

// centerMainWindow 把窗口按现有大小移到主屏正中，返回新的左上角；最大化或全屏的窗口不动。
func centerMainWindow(win *mygo.Window) (mygo.Point, bool) {
	if win.IsMaximized() || win.IsFullScreen() {
		return mygo.Point{}, false
	}
	b := win.Bounds()
	c := deskonboarding.ComputeDefaultMainWindowBounds(b.Width, b.Height, deskonboarding.CollectDisplaySpecs())
	if c.Empty() {
		return mygo.Point{}, false
	}
	win.SetBounds(mygo.Rectangle{X: c.Min.X, Y: c.Min.Y, Width: c.Dx(), Height: c.Dy()})
	platform.SetWindowOriginUnconstrained(win.NativeHandle(), c.Min.X, c.Min.Y)
	return mygo.Point{X: c.Min.X, Y: c.Min.Y}, true
}

func (a *app) nativeCollabSlashCommands(sessionID string, m locales.Messages) []commands.Entry {
	sid := cmp.Or(strings.TrimSpace(sessionID), strings.TrimSpace(a.ActiveSessionID()))
	if sid == "" {
		return nil
	}
	if sum, ok := a.FindSession(sid); ok && sum.IsChild() {
		return nil
	}
	var out []commands.Entry
	if a.isNativeCollabModuleEnabled(collabsidechat.ModuleID) {
		desc := m.SideChatSlashDesc()
		out = append(out,
			commands.Entry{Name: "side", Description: desc, ArgumentHint: "[question]", Source: collabsidechat.ModuleID},
			commands.Entry{Name: "btw", Description: desc, ArgumentHint: "[question]", Source: collabsidechat.ModuleID},
		)
	}
	if a.isNativeCollabModuleEnabled(subagent.ModuleID) {
		out = append(out, commands.Entry{
			Name: "subagents-panel", Description: m.SubagentsCmdToggleDesc(), Source: subagent.ModuleID,
		})
	}
	return out
}

func (a *app) hasNativeCollabSlashCommand(name string) bool {
	switch strings.ToLower(strings.TrimPrefix(strings.TrimSpace(name), "/")) {
	case "side", "btw":
		return a.isNativeCollabModuleEnabled(collabsidechat.ModuleID)
	case "subagents-panel":
		return a.isNativeCollabModuleEnabled(subagent.ModuleID)
	default:
		return false
	}
}

func (a *app) executeNativeCollabSlashCommand(sessionID, name, args string) stateplugins.CommandExecOutcome {
	if !a.hasNativeCollabSlashCommand(name) {
		return stateplugins.CommandExecNotFound
	}
	cmd := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(name), "/"))
	parentID := cmp.Or(strings.TrimSpace(sessionID), strings.TrimSpace(a.ActiveSessionID()))
	if cmd == "subagents-panel" {
		if parentID == "" {
			a.PushToast(ui.Toast{Title: locales.SubagentsRequiresActiveSession(), Type: "info"})
			return stateplugins.CommandExecBlocked
		}
		a.collab.ToggleSubagentPanel()
		return stateplugins.CommandExecDispatched
	}
	if parentID == "" {
		a.PushToast(ui.Toast{Title: locales.SideChatRequiresActiveSession(), Type: "info"})
		return stateplugins.CommandExecBlocked
	}
	prompt := strings.TrimSpace(args)
	if prompt == "" {
		a.collab.OpenSideChatSession(parentID, "")
		return stateplugins.CommandExecDispatched
	}
	a.RT.Spawn(func() {
		ctx, cancel := context.WithTimeout(a.lifecycleCtx(), 10*time.Second)
		defer cancel()
		sum, err := a.collabSideChat.CreateSideChatSession(ctx, parentID, prompt)
		a.RT.PostUI(func() {
			if err != nil {
				a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
				return
			}
			a.collab.OpenSideChatSession(parentID, sum.ID)
		})
	})
	return stateplugins.CommandExecDispatched
}

func (a *app) nativeCollabCmdKEntries(sessionID string) []stateplugins.PluginCmdKEntry {
	sid := cmp.Or(strings.TrimSpace(sessionID), strings.TrimSpace(a.ActiveSessionID()))
	m := locales.In(locales.ActiveLocale())
	actGroup, panelGroup := m.CmdKGroupAction(), m.CmdKGroupPanel()
	var out []stateplugins.PluginCmdKEntry
	if a.collabSessions != nil && a.isNativeCollabModuleEnabled(collabsessions.ModuleID) {
		for _, decl := range a.collabSessions.Commands() {
			cmdName := decl.Name
			out = append(out, stateplugins.PluginCmdKEntry{
				ID: decl.Name, Group: actGroup, Title: decl.Title, Subtitle: decl.Description, Icon: icons.MessagesSquare,
				Run: func() {
					a.RT.Spawn(func() {
						ctx, cancel := context.WithTimeout(a.lifecycleCtx(), 5*time.Second)
						defer cancel()
						res, err := a.collabSessions.ExecuteCommand(ctx, turncollab.CommandRequest{Command: cmdName, SessionID: sid})
						a.RT.PostUI(func() {
							if err != nil {
								a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
							} else if msg := strings.TrimSpace(res.Output); msg != "" {
								a.PushToast(ui.Toast{Title: msg, Type: "info"})
							}
						})
					})
				},
			})
		}
	}
	if a.collabSpawn != nil && a.isNativeCollabModuleEnabled(collabspawnsession.ModuleID) {
		for _, decl := range a.collabSpawn.Commands() {
			cmdName := decl.Name
			out = append(out, stateplugins.PluginCmdKEntry{
				ID: decl.Name, Group: actGroup, Title: decl.Title, Subtitle: decl.Description, Icon: icons.MessageSquarePlus,
				Run: func() {
					a.RT.Spawn(func() {
						ctx, cancel := context.WithTimeout(a.lifecycleCtx(), 5*time.Second)
						defer cancel()
						res, err := a.collabSpawn.ExecuteCommand(ctx, turncollab.CommandRequest{Command: cmdName, SessionID: sid})
						a.RT.PostUI(func() {
							if err != nil {
								a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
								return
							}
							var act struct {
								Action    string `json:"action"`
								SessionID string `json:"sessionId"`
							}
							if len(res.Data) > 0 && json.Unmarshal(res.Data, &act) == nil && act.Action == "open_session" && strings.TrimSpace(act.SessionID) != "" {
								a.sessions.OpenSession(strings.TrimSpace(act.SessionID))
								return
							}
							if msg := strings.TrimSpace(res.Output); msg != "" {
								a.PushToast(ui.Toast{Title: msg, Type: "info"})
							}
						})
					})
				},
			})
		}
	}
	if a.isNativeCollabModuleEnabled(collabsidechat.ModuleID) && sid != "" {
		out = append(out,
			stateplugins.PluginCmdKEntry{
				ID: "sidechat-toggle", Group: panelGroup, Title: m.SideChatCmdToggleTitle(), Subtitle: m.SideChatCmdToggleDesc(), Icon: icons.MessagesSquare,
				Run: func() { panelframe.TogglePanelKindShortcut(&a.panels.frame, state.PanelSideChat) },
			},
			stateplugins.PluginCmdKEntry{
				ID: "sidechat-new-tab", Group: actGroup, Title: m.SideChatCmdNewTabTitle(), Subtitle: m.SideChatCmdNewTabDesc(), Icon: icons.MessagesSquare,
				Run: func() {
					_, _ = a.collab.OpenSideChatTab(collab.SideChatOpenTabRequest{ParentSessionID: sid, NewTab: true})
				},
			},
		)
	}
	if a.isNativeCollabModuleEnabled(subagent.ModuleID) && sid != "" {
		out = append(out,
			stateplugins.PluginCmdKEntry{
				ID: "subagents-panel", Group: panelGroup, Title: m.SubagentsCmdToggleTitle(), Subtitle: m.SubagentsCmdToggleDesc(), Icon: icons.Bot,
				Run: a.collab.ToggleSubagentPanel,
			},
			stateplugins.PluginCmdKEntry{
				ID: "subagents-stop-all", Group: actGroup, Title: m.SubagentsCmdStopAllTitle(), Subtitle: m.SubagentsCmdStopAllDesc(), Icon: icons.Square,
				Run: func() {
					if a.collabSubagents == nil {
						return
					}
					a.RT.Spawn(func() {
						ctx, cancel := context.WithTimeout(a.lifecycleCtx(), 5*time.Second)
						defer cancel()
						n, err := a.collabSubagents.StopAllForParent(ctx, sid, "user_cancelled")
						a.RT.PostUI(func() {
							if err != nil {
								a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
							} else if n > 0 {
								a.PushToast(ui.Toast{Title: locales.SubagentsCmdStoppedAll(n), Type: "info"})
							} else {
								a.PushToast(ui.Toast{Title: locales.SubagentsCmdNoActiveToStop(), Type: "info"})
							}
						})
					})
				},
			},
		)
	}
	return out
}

func (a *app) nativeCollabQueueActions(req stateplugins.QueueActionReq) []stateplugins.QueueActionItem {
	if req.IsChild || !a.isNativeCollabModuleEnabled(collabsidechat.ModuleID) || a.collabSideChat == nil {
		return nil
	}
	parentID := strings.TrimSpace(req.SessionID)
	itemID := strings.TrimSpace(req.ItemID)
	if parentID == "" || itemID == "" {
		return nil
	}
	return []stateplugins.QueueActionItem{{
		Key: "native-sidechat-transfer", Label: locales.SideChatQueueAction(), Icon: icons.MessagesSquare,
		OnClick: func() {
			a.RT.Spawn(func() {
				ctx, cancel := context.WithTimeout(a.lifecycleCtx(), 10*time.Second)
				defer cancel()
				childID, err := a.collabSideChat.TransferParentQueueItemToSideChat(ctx, parentID, "", itemID)
				a.RT.PostUI(func() {
					if err != nil {
						a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
						return
					}
					if childID != "" {
						a.collab.OpenSideChatSession(parentID, childID)
					}
				})
			})
		},
	}}
}

func (a *app) askInSideChatFromSelection(sessionID, rawText, fromLabel string) {
	if !a.isNativeCollabModuleEnabled(collabsidechat.ModuleID) || a.collabSideChat == nil || a.panelCtrl == nil {
		return
	}
	parentID := cmp.Or(strings.TrimSpace(sessionID), strings.TrimSpace(a.ActiveSessionID()))
	if parentID == "" {
		return
	}
	clipped := strings.TrimSpace(rawText)
	if clipped == "" {
		return
	}
	if utf8.RuneCountInString(clipped) > collabsidechat.MaxQuoteRunes {
		clipped = string([]rune(clipped)[:collabsidechat.MaxQuoteRunes]) + "…"
	}
	quote := collabdata.SideChatQuote{
		QuoteID:  fmt.Sprintf("sel-%d", time.Now().UnixNano()),
		Text:     clipped,
		FromRole: fromLabel,
	}
	var targetTabID int
	if a.panelCtrl.IsPanelOpen() {
		if cur, ok := a.panelCtrl.ActiveTab(); ok && cur.Kind == string(state.PanelSideChat) {
			targetTabID = cur.ID
		}
	}
	if targetTabID > 0 {
		if childID := panelsidechat.BoundChildSessionID(&a.panels.sidechat, targetTabID); childID != "" {
			quote.SessionID = childID
		}
		panelsidechat.DeliverQuote(&a.panels.sidechat, targetTabID, quote)
		return
	}
	a.RT.Spawn(func() {
		ctx, cancel := context.WithTimeout(a.lifecycleCtx(), 10*time.Second)
		defer cancel()
		sum, err := a.collabSideChat.CreateSideChatSession(ctx, parentID, "")
		a.RT.PostUI(func() {
			if err != nil {
				a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
				return
			}
			tabID, ok := a.collab.OpenSideChatTab(collab.SideChatOpenTabRequest{
				ParentSessionID: parentID,
				SideSessionID:   sum.ID,
			})
			if !ok || tabID <= 0 {
				return
			}
			if a.panels.sidechat.AddChildQuote != nil {
				a.panels.sidechat.AddChildQuote(tabID, sum.ID, quote.Text, quote.FromRole)
			}
		})
	})
}

func (a *app) syncNativeCollabTurnStarted(sid, tid string) {
	if a.collabSpawn != nil {
		a.collabSpawn.OnTurnStarted(sid, tid)
	}
}

func (a *app) syncNativeCollabTurnFinished(sid, tid string, normOutcome pluginapi.HookOutcome, stopReason, errMsg string) {
	if a.collabSpawn != nil {
		a.RT.Spawn(func() {
			ctx, cancel := context.WithTimeout(a.lifecycleCtx(), 10*time.Second)
			defer cancel()
			a.collabSpawn.OnTurnFinished(ctx, sid, tid, string(normOutcome))
		})
	}
	if a.collabSideChat != nil {
		a.RT.Spawn(func() {
			ctx, cancel := context.WithTimeout(a.lifecycleCtx(), 10*time.Second)
			defer cancel()
			a.collabSideChat.OnTurnFinished(ctx, sid, string(normOutcome))
		})
	}
	if a.collabSubagents != nil {
		a.RT.Spawn(func() {
			ctx, cancel := context.WithTimeout(a.lifecycleCtx(), 10*time.Second)
			defer cancel()
			a.collabSubagents.HandleTurnFinished(ctx, sid, string(normOutcome), stopReason, errMsg)
		})
	}
}

func (a *app) syncNativeCollabSessionArchived(sid string, archived bool) {
	if a.collabSpawn != nil {
		a.collabSpawn.OnSessionArchived(sid, archived)
	}
}

func (a *app) syncNativeCollabSessionDeleted(sid string) {
	if a.collabSpawn != nil {
		a.collabSpawn.OnSessionDeleted(sid)
	}
	if a.collabSideChat != nil {
		a.collabSideChat.OnSessionDeleted(a.lifecycleCtx(), sid)
	}
}

func (a *app) mountNativeCollabWatchers() {
	if a.collabSpawn == nil {
		return
	}
	first := true
	ui.Watch(func() [3]uint64 {
		return [3]uint64{a.WatchApprovalsRev(), a.WatchViewsRev(), a.SidebarSignals().WatchSessions()}
	}, func(_, _ [3]uint64) {
		if first {
			first = false
			return
		}
		snaps := capabilities.CollectSessionStatusSnaps(&a.App)
		seq := a.spawnLiveSeq.Add(1)
		for sid, st := range snaps {
			a.collabSpawn.OnSessionLive(sid, a.activeTurnID(sid), seq, st.Running, st.WaitingCount, st.Done)
		}
	})
}

func (a *app) sessionThinkingContext(sessionID string) (fallbackModels []string, fallbackEfforts []string) {
	if sum, ok := a.FindSession(strings.TrimSpace(sessionID)); ok {
		if m := strings.TrimSpace(sum.Model); m != "" {
			fallbackModels = append(fallbackModels, m)
		}
		if e := strings.TrimSpace(sum.ThinkingEffort); e != "" {
			fallbackEfforts = append(fallbackEfforts, e)
		}
		if a.ProjectModelOverrideFor != nil && strings.TrimSpace(sum.CWD) != "" {
			ov := a.ProjectModelOverrideFor(sum.CWD)
			if m := strings.TrimSpace(ov.DefaultModel); m != "" {
				fallbackModels = append(fallbackModels, m)
			}
			if e := strings.TrimSpace(ov.Thinking); e != "" {
				fallbackEfforts = append(fallbackEfforts, e)
			}
		}
	}
	if m := strings.TrimSpace(ui.Untrack(a.Prefs.Model)); m != "" {
		fallbackModels = append(fallbackModels, m)
	}
	if e := strings.TrimSpace(ui.Untrack(a.Prefs.ThinkingEffort)); e != "" {
		fallbackEfforts = append(fallbackEfforts, e)
	}
	return fallbackModels, fallbackEfforts
}

func (a *app) defaultModelDisplayName(sessionID string) string {
	models, _ := a.sessionThinkingContext(sessionID)
	for _, want := range models {
		for _, m := range a.Models {
			if m.Id == want || m.ModelID == want {
				return cmp.Or(strings.TrimSpace(m.Name), strings.TrimSpace(m.ModelID), want)
			}
		}
	}
	return ""
}

func (a *app) subscribeSpawnOnUI(fn func()) func() {
	if a.collabSpawn == nil || fn == nil {
		return func() {}
	}
	var closed atomic.Bool
	unsub := a.collabSpawn.Subscribe(func() {
		a.RT.PostUI(func() {
			if !closed.Load() {
				fn()
			}
		})
	})
	return func() {
		closed.Store(true)
		unsub()
	}
}

func (a *app) buildSpawnCardHost() spawncards.Host {
	return spawncards.Host{
		ProposalView: func(sessionID, proposalID string) (collabdata.SpawnProposalView, bool) {
			if a.collabSpawn == nil {
				return collabdata.SpawnProposalView{}, false
			}
			return a.collabSpawn.ProposalView(a.lifecycleCtx(), sessionID, proposalID)
		},
		PendingOffer: func(sessionID string) (collabdata.OfferView, bool) {
			if a.collabSpawn == nil {
				return collabdata.OfferView{}, false
			}
			return a.collabSpawn.PendingOfferForSession(sessionID)
		},
		Subscribe: a.subscribeSpawnOnUI,
		ApproveProposal: func(sessionID, proposalID string, opts collabdata.SpawnProposalUpdate, done func(spawncards.ApproveResult, error)) {
			a.RT.Spawn(func() {
				ctx, cancel := context.WithTimeout(a.lifecycleCtx(), 15*time.Second)
				defer cancel()
				res, _, err := a.collabSpawn.ApproveProposal(ctx, sessionID, proposalID, opts)
				if done != nil {
					a.RT.PostUI(func() {
						done(spawncards.ApproveResult{
							SessionID:      res.SessionID,
							WorktreePath:   res.WorktreePath,
							WorktreeBranch: res.WorktreeBranch,
						}, err)
					})
				}
			})
		},
		DismissProposal: func(sessionID, proposalID string, done func(error)) {
			a.RT.Spawn(func() {
				ctx, cancel := context.WithTimeout(a.lifecycleCtx(), 5*time.Second)
				defer cancel()
				err := a.collabSpawn.DismissProposal(ctx, sessionID, proposalID)
				if done != nil {
					a.RT.PostUI(func() { done(err) })
				}
			})
		},
		UpdateProposalOptions: func(sessionID, proposalID string, opts collabdata.SpawnProposalUpdate, done func(error)) {
			a.RT.Spawn(func() {
				ctx, cancel := context.WithTimeout(a.lifecycleCtx(), 5*time.Second)
				defer cancel()
				_, err := a.collabSpawn.UpdateProposalOptions(ctx, sessionID, proposalID, opts)
				if done != nil {
					a.RT.PostUI(func() { done(err) })
				}
			})
		},
		ResolveOffer: func(_, offerID string, dec collabdata.SpawnOfferDecision, done func(error)) {
			a.RT.Spawn(func() {
				_, _ = a.collabSpawn.ResolveOffer(offerID, dec)
				if done != nil {
					a.RT.PostUI(func() { done(nil) })
				}
			})
		},
		OpenSession: func(sessionID string) error { return a.collab.OpenSession(sessionID, false) },
		Models: func() []modelpicker.Option {
			_ = a.ModelCatalogRev()
			return state.ComposerModelPickerOptions(a.Models)
		},
		ThinkingContext: a.sessionThinkingContext,
	}
}

func (a *app) buildSpawnBarHost() spawnbar.Host {
	return spawnbar.Host{
		Enabled: func() bool { return a.isNativeCollabModuleEnabled(collabspawnsession.ModuleID) },
		PendingOffer: func(sessionID string) (collabdata.OfferView, bool) {
			if a.collabSpawn == nil {
				return collabdata.OfferView{}, false
			}
			return a.collabSpawn.PendingOfferForSession(sessionID)
		},
		Subscribe: a.subscribeSpawnOnUI,
		BuildOfferCard: func(mount spawnbar.OfferMount) {
			var exp time.Time
			if mount.Offer.ExpiresAt > 0 {
				exp = time.UnixMilli(mount.Offer.ExpiresAt)
			}
			spawncards.BuildOffer(spawncards.OfferCardSpec{
				RequestCardReq: stateplugins.RequestCardReq{
					RequestID: mount.Offer.ID(),
					SessionID: mount.SessionID,
					ToolName:  collabspawnsession.ToolSpawnSession,
					Kind:      string(statewf.RequestKindOffer),
					WindowID:  mount.WindowID,
					PaneID:    mount.PaneID,
					Title:     mount.Offer.Title,
					ExpiresAt: exp,
				},
				Offer:                mount.Offer,
				Coordinator:          a.spawnOfferCoord,
				SkipCoordinatorClaim: true,
				OnBusyChange:         mount.OnBusyChange,
			}, a.buildSpawnCardHost())
		},
		IsHostedByOfferView:  a.spawnOfferCoord.IsHostedByOfferView,
		IsOfferBusyOrSettled: a.spawnOfferCoord.IsBusyOrSettled,
		MarkSettled:          a.spawnOfferCoord.MarkSettled,
		SubscribeCoordinator: a.spawnOfferCoord.Subscribe,
	}
}
