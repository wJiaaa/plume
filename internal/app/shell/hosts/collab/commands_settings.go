// commands_settings.go 实现原生协作斜杠命令、Cmd+K 条目、队列转侧聊、划词问侧聊及子智能体/衍生会话设置宿主装配。
package collabbridge

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	panelframe "plume/internal/app/panel/frame"
	panelsidechat "plume/internal/app/panel/sidechat"
	collabset "plume/internal/app/settings/dialog/collab"
	subagentset "plume/internal/app/settings/dialog/subagents"
	turncollab "plume/internal/app/shell/turnctl/collab"
	collabsidechat "plume/internal/app/shell/turnctl/collab/sidechat"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/core/agent/delivery/subagent"
	"plume/internal/core/commands"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
)

// SlashCommands 返回当前启用的原生协作斜杠命令列表。
func (b *Bridge) SlashCommands(sessionID string, m locales.Messages) []commands.Entry {
	if b == nil || b.deps.App == nil {
		return nil
	}
	app := b.deps.App
	sid := cmp.Or(strings.TrimSpace(sessionID), strings.TrimSpace(app.ActiveSessionID()))
	if sid == "" {
		return nil
	}
	if sum, ok := app.FindSession(sid); ok && sum.IsChild() {
		return nil
	}
	desc := m.SideChatSlashDesc()
	return []commands.Entry{
		{Name: "side", Description: desc, ArgumentHint: "[question]", Source: collabsidechat.ModuleID},
		{Name: "btw", Description: desc, ArgumentHint: "[question]", Source: collabsidechat.ModuleID},
		{Name: "subagents-panel", Description: m.SubagentsCmdToggleDesc(), Source: subagent.ModuleID},
	}
}

// HasSlashCommand 报告给定命令名是否命中常驻原生协作斜杠命令。
func (b *Bridge) HasSlashCommand(name string) bool {
	switch strings.ToLower(strings.TrimPrefix(strings.TrimSpace(name), "/")) {
	case "side", "btw", "subagents-panel":
		return true
	default:
		return false
	}
}

// ExecuteSlashCommand 执行原生协作斜杠命令并返回派发结果。
func (b *Bridge) ExecuteSlashCommand(sessionID, name, args string) stateplugins.CommandExecOutcome {
	if !b.HasSlashCommand(name) {
		return stateplugins.CommandExecNotFound
	}
	app := b.deps.App
	cmd := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(name), "/"))
	parentID := cmp.Or(strings.TrimSpace(sessionID), strings.TrimSpace(app.ActiveSessionID()))
	if cmd == "subagents-panel" {
		if parentID == "" {
			app.PushToast(ui.Toast{Title: locales.SubagentsRequiresActiveSession(), Type: "info"})
			return stateplugins.CommandExecBlocked
		}
		b.ToggleSubagentPanel()
		return stateplugins.CommandExecDispatched
	}
	rawParent := cmp.Or(strings.TrimSpace(sessionID), strings.TrimSpace(app.ActiveSessionID()))
	if rawParent == "" {
		app.PushToast(ui.Toast{Title: locales.SideChatRequiresActiveSession(), Type: "info"})
		return stateplugins.CommandExecBlocked
	}
	parentID, pErr := b.resolveSideChatTopParent(rawParent)
	if pErr != nil {
		app.PushToast(ui.Toast{Title: pErr.Error(), Type: "error"})
		return stateplugins.CommandExecBlocked
	}
	prompt := strings.TrimSpace(args)
	if prompt == "" {
		b.OpenSideChatSession(parentID, "")
		return stateplugins.CommandExecDispatched
	}
	app.RT.Spawn(func() {
		ctx, cancel := context.WithTimeout(b.lifeCtx(), 10*time.Second)
		defer cancel()
		sum, err := b.sideChat.CreateSideChatSession(ctx, parentID, prompt)
		app.RT.PostUI(func() {
			if err != nil {
				app.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
				return
			}
			b.OpenSideChatSession(parentID, sum.ID)
		})
	})
	return stateplugins.CommandExecDispatched
}

// CmdKEntries 返回原生协作模块注入 Cmd+K 命令面板的条目列表。
func (b *Bridge) CmdKEntries(sessionID string) []stateplugins.PluginCmdKEntry {
	if b == nil || b.deps.App == nil {
		return nil
	}
	app := b.deps.App
	sid := cmp.Or(strings.TrimSpace(sessionID), strings.TrimSpace(app.ActiveSessionID()))
	m := locales.In(locales.ActiveLocale())
	actGroup, panelGroup := m.CmdKGroupAction(), m.CmdKGroupPanel()
	var out []stateplugins.PluginCmdKEntry
	if b.sessions != nil {
		for _, decl := range b.sessions.Commands() {
			cmdName := decl.Name
			out = append(out, stateplugins.PluginCmdKEntry{
				ID: decl.Name, Group: actGroup, Title: decl.Title, Subtitle: decl.Description, Icon: icons.MessagesSquare,
				Run: func() {
					app.RT.Spawn(func() {
						ctx, cancel := context.WithTimeout(b.lifeCtx(), 5*time.Second)
						defer cancel()
						res, err := b.sessions.ExecuteCommand(ctx, turncollab.CommandRequest{Command: cmdName, SessionID: sid})
						app.RT.PostUI(func() {
							if err != nil {
								app.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
							} else if msg := strings.TrimSpace(res.Output); msg != "" {
								app.PushToast(ui.Toast{Title: msg, Type: "info"})
							}
						})
					})
				},
			})
		}
	}
	if b.spawn != nil {
		for _, decl := range b.spawn.Commands() {
			cmdName := decl.Name
			out = append(out, stateplugins.PluginCmdKEntry{
				ID: decl.Name, Group: actGroup, Title: decl.Title, Subtitle: decl.Description, Icon: icons.MessageSquarePlus,
				Run: func() {
					app.RT.Spawn(func() {
						ctx, cancel := context.WithTimeout(b.lifeCtx(), 5*time.Second)
						defer cancel()
						res, err := b.spawn.ExecuteCommand(ctx, turncollab.CommandRequest{Command: cmdName, SessionID: sid})
						app.RT.PostUI(func() {
							if err != nil {
								app.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
								return
							}
							var act struct {
								Action    string `json:"action"`
								SessionID string `json:"sessionId"`
							}
							if len(res.Data) > 0 && json.Unmarshal(res.Data, &act) == nil && act.Action == "open_session" && strings.TrimSpace(act.SessionID) != "" {
								b.deps.Sessions.OpenSession(strings.TrimSpace(act.SessionID))
								return
							}
							if msg := strings.TrimSpace(res.Output); msg != "" {
								app.PushToast(ui.Toast{Title: msg, Type: "info"})
							}
						})
					})
				},
			})
		}
	}
	if sid != "" {
		out = append(out,
			stateplugins.PluginCmdKEntry{
				ID: "sidechat-toggle", Group: panelGroup, Title: m.SideChatCmdToggleTitle(), Subtitle: m.SideChatCmdToggleDesc(), Icon: icons.MessagesSquare,
				Run: func() { panelframe.TogglePanelKindShortcut(b.deps.FrameHost, statewf.PanelSideChat) },
			},
			stateplugins.PluginCmdKEntry{
				ID: "sidechat-new-tab", Group: actGroup, Title: m.SideChatCmdNewTabTitle(), Subtitle: m.SideChatCmdNewTabDesc(), Icon: icons.MessagesSquare,
				Run: func() {
					topID, pErr := b.resolveSideChatTopParent(sid)
					if pErr != nil {
						app.PushToast(ui.Toast{Title: pErr.Error(), Type: "error"})
						return
					}
					_, _ = b.OpenSideChatTab(SideChatOpenTabRequest{ParentSessionID: topID, NewTab: true})
				},
			},
			stateplugins.PluginCmdKEntry{
				ID: "subagents-panel", Group: panelGroup, Title: m.SubagentsCmdToggleTitle(), Subtitle: m.SubagentsCmdToggleDesc(), Icon: icons.Bot,
				Run: b.ToggleSubagentPanel,
			},
			stateplugins.PluginCmdKEntry{
				ID: "subagents-stop-all", Group: actGroup, Title: m.SubagentsCmdStopAllTitle(), Subtitle: m.SubagentsCmdStopAllDesc(), Icon: icons.Square,
				Run: func() {
					if b.subagents == nil {
						return
					}
					app.RT.Spawn(func() {
						ctx, cancel := context.WithTimeout(b.lifeCtx(), 5*time.Second)
						defer cancel()
						n, err := b.subagents.StopAllForParent(ctx, sid, "user_cancelled")
						app.RT.PostUI(func() {
							if err != nil {
								app.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
							} else if n > 0 {
								app.PushToast(ui.Toast{Title: locales.SubagentsCmdStoppedAll(n), Type: "info"})
							} else {
								app.PushToast(ui.Toast{Title: locales.SubagentsCmdNoActiveToStop(), Type: "info"})
							}
						})
					})
				},
			},
		)
	}
	return out
}

// QueueActions 返回主会话消息队列项上的「转入侧聊」动作。
func (b *Bridge) QueueActions(req stateplugins.QueueActionReq) []stateplugins.QueueActionItem {
	if req.IsChild || b.sideChat == nil {
		return nil
	}
	parentID := strings.TrimSpace(req.SessionID)
	itemID := strings.TrimSpace(req.ItemID)
	if parentID == "" || itemID == "" {
		return nil
	}
	app := b.deps.App
	return []stateplugins.QueueActionItem{{
		Key: "native-sidechat-transfer", Label: locales.SideChatQueueAction(), Icon: icons.MessagesSquare,
		OnClick: func() {
			app.RT.Spawn(func() {
				ctx, cancel := context.WithTimeout(b.lifeCtx(), 10*time.Second)
				defer cancel()
				childID, err := b.sideChat.TransferParentQueueItemToSideChat(ctx, parentID, "", itemID)
				app.RT.PostUI(func() {
					if err != nil {
						app.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
						return
					}
					if childID != "" {
						b.OpenSideChatSession(parentID, childID)
					}
				})
			})
		},
	}}
}

// resolveSideChatTopParent 将子会话折叠至顶层祖先并拒绝已归档父会话，保证所有新建侧聊入口语义一致。
func (b *Bridge) resolveSideChatTopParent(rawSessionID string) (string, error) {
	sid := strings.TrimSpace(rawSessionID)
	if sid == "" {
		return "", errors.New(locales.SideChatRequiresActiveSession())
	}
	app := b.deps.App
	if app == nil {
		return sid, nil
	}
	seen := make(map[string]bool)
	curID := sid
	for {
		if seen[curID] {
			return "", errors.New(locales.SideChatParentCycle())
		}
		seen[curID] = true
		sum, ok := app.FindSession(curID)
		if !ok {
			return curID, nil
		}
		if sum.Archived {
			return "", errors.New(locales.SideChatArchivedParentForbidden())
		}
		if !sum.IsChild() {
			return sum.ID, nil
		}
		nextParent := strings.TrimSpace(sum.ParentID())
		if nextParent == "" {
			return sum.ID, nil
		}
		curID = nextParent
	}
}

func (b *Bridge) findAskInSideChatTargetTab(fc *panelframe.Controller, parentID string) int {
	kindStr := string(statewf.PanelSideChat)
	if fc.IsPanelOpen() {
		if cur, ok := fc.ActiveTab(); ok && cur.Kind == kindStr {
			return cur.ID
		}
	}
	snap := fc.LayoutSnapshot(parentID)
	for _, ref := range snap.Detached {
		if ref.Kind == kindStr {
			return ref.ID
		}
	}
	return 0
}

// AskInSideChatFromSelection 将主对话选区内容作为引用投递至活跃（含 Popout 独立窗）或新建的侧聊标签页。
func (b *Bridge) AskInSideChatFromSelection(sessionID, rawText, fromLabel string) {
	fc := b.frameCtrl()
	if b.sideChat == nil || fc == nil {
		return
	}
	app := b.deps.App
	rawParent := cmp.Or(strings.TrimSpace(sessionID), strings.TrimSpace(app.ActiveSessionID()))
	if rawParent == "" {
		return
	}
	parentID, pErr := b.resolveSideChatTopParent(rawParent)
	if pErr != nil {
		app.PushToast(ui.Toast{Title: pErr.Error(), Type: "error"})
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
	if targetTabID := b.findAskInSideChatTargetTab(fc, parentID); targetTabID > 0 {
		if childID := panelsidechat.BoundChildSessionID(b.deps.SideChatHost, targetTabID); childID != "" {
			quote.SessionID = childID
		}
		panelsidechat.DeliverQuote(b.deps.SideChatHost, targetTabID, quote)
		return
	}
	app.RT.Spawn(func() {
		ctx, cancel := context.WithTimeout(b.lifeCtx(), 10*time.Second)
		defer cancel()
		sum, err := b.sideChat.CreateSideChatSession(ctx, parentID, "")
		app.RT.PostUI(func() {
			if err != nil {
				app.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
				return
			}
			tabID, ok := b.OpenSideChatTab(SideChatOpenTabRequest{
				ParentSessionID: parentID,
				SideSessionID:   sum.ID,
			})
			if !ok || tabID <= 0 {
				return
			}
			quote.SessionID = sum.ID
			panelsidechat.DeliverQuote(b.deps.SideChatHost, tabID, quote)
		})
	})
}

// BuildSpawnSettingsHost 构造「设置 › 衍生会话」宿主。
func (b *Bridge) BuildSpawnSettingsHost() collabset.SpawnSessionHost {
	app := b.deps.App
	return collabset.SpawnSessionHost{
		OffersEnabled: app.Prefs.SpawnOffersEnabled,
		SetOffersEnabled: func(on bool) {
			b.spawn.SetOffersEnabled(on)
			app.PluginsSignals().BumpLightSlots()
		},
		Stats: b.spawn.Stats,
		ClearDismissed: func() bool {
			ok := b.spawn.ClearDismissed()
			if ok {
				app.PluginsSignals().BumpLightSlots()
			}
			return ok
		},
		WatchRev: func() uint64 { return app.PluginsSignals().WatchLightSlots() },
	}
}

func (b *Bridge) subagentRoleStore() *subagent.RoleStore {
	if b == nil || b.subagents == nil {
		return nil
	}
	return b.subagents.Roles()
}

func (b *Bridge) subagentProjectOptions() []subagentset.ProjectOption {
	app := b.deps.App
	projects := app.Projects()
	projs := make([]subagentset.ProjectOption, 0, len(projects))
	for _, p := range projects {
		projs = append(projs, subagentset.ProjectOption{ID: p.ID, Name: p.Name, Path: p.Path})
	}
	return projs
}

func (b *Bridge) subagentAuthorizedRootsAsync(ctx context.Context) ([]string, error) {
	app := b.deps.App
	var roots []string
	if !app.RT.CallUI(ctx, func() {
		roots = subagentset.AuthorizedRoots(b.subagentProjectOptions(), ui.Untrack(app.CurrentSessionCWD))
	}) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return nil, errors.New("ui dispatch unavailable")
	}
	return roots, nil
}

func (b *Bridge) currentSessionCWDAsync(ctx context.Context) string {
	app := b.deps.App
	var cwd string
	app.RT.CallUI(ctx, func() { cwd = ui.Untrack(app.CurrentSessionCWD) })
	return cwd
}

// BuildSubagentSettingsHost 构造「设置 › 子智能体」宿主，仅保留主线程快照与提及缓存失效刷新。
func (b *Bridge) BuildSubagentSettingsHost() subagentset.Host {
	app := b.deps.App
	return subagentset.Host{
		BaseCtx: b.lifeCtx,
		RunAsync: func(work func() error, onDone func(error)) {
			app.RT.Spawn(func() {
				err := work()
				if onDone != nil {
					app.RT.PostUI(func() { onDone(err) })
				}
			})
		},
		ReadCatalog: func() subagentset.Catalog {
			var rawTools []subagentset.ToolOption
			if app.RT != nil && app.RT.Agent != nil && app.RT.Agent.Registry() != nil {
				for _, tm := range app.RT.Agent.Registry().ToolMetas() {
					rawTools = append(rawTools, subagentset.ToolOption{Name: tm.Name, Kind: string(tm.Kind)})
				}
			}
			return subagentset.BuildCatalog(
				ui.Untrack(app.CurrentSessionCWD),
				b.subagentProjectOptions(),
				state.ComposerModelPickerOptions(app.Models()),
				ui.Untrack(app.Prefs.Model),
				ui.Untrack(app.Prefs.ThinkingEffort),
				rawTools,
			)
		},
		LoadRoles: func(_ context.Context, cwd string) (subagentset.RolesSnapshot, error) {
			return subagentset.SnapshotFromStore(b.subagentRoleStore(), cwd), nil
		},
		SaveRole: func(ctx context.Context, req subagentset.SaveRoleRequest) (subagentset.RolesSnapshot, error) {
			return subagentset.SaveRole(b.subagentRoleStore(), req, func() ([]string, error) {
				return b.subagentAuthorizedRootsAsync(ctx)
			})
		},
		DeleteRole: func(ctx context.Context, req subagentset.DeleteRoleRequest) (subagentset.RolesSnapshot, error) {
			return subagentset.DeleteRole(b.subagentRoleStore(), req, func() ([]string, error) {
				return b.subagentAuthorizedRootsAsync(ctx)
			})
		},
		SetChoice: func(ctx context.Context, agentName, model, thinking string) (subagentset.RolesSnapshot, error) {
			return subagentset.SetChoice(b.subagentRoleStore(), agentName, model, thinking, func() string {
				return b.currentSessionCWDAsync(ctx)
			})
		},
		SetDisabled: func(ctx context.Context, agentName string, disabled bool) (subagentset.RolesSnapshot, error) {
			return subagentset.SetDisabled(b.subagentRoleStore(), agentName, disabled, func() string {
				return b.currentSessionCWDAsync(ctx)
			})
		},
		EngineMeta: b.EngineMeta,
		OnMutated: func() {
			b.InvalidateMentions()
			app.PluginsSignals().BumpCatalog()
		},
	}
}
