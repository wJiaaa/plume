// cards_wire.go 装配侧聊、子智能体、衍生会话与输入栏建议卡片宿主以及子智能体投递行构建。
package collabbridge

import (
	"cmp"
	"context"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/composer/spawnbar"
	"plume/internal/app/chat/tools/sidechatcards"
	"plume/internal/app/chat/tools/spawncards"
	"plume/internal/app/chat/tools/subagentcards"
	collabsidechat "plume/internal/app/shell/turnctl/collab/sidechat"
	collabspawnsession "plume/internal/app/shell/turnctl/collab/spawnsession"
	"plume/internal/app/state"
	"plume/internal/app/state/extensions/collabdata"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit/modelpicker"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/delivery/subagent"
)

func collabSideChatModuleID() string {
	return collabsidechat.ModuleID
}

// BuildSideChatCardHost 构造对话内嵌侧聊卡片宿主回调。
func (b *Bridge) BuildSideChatCardHost() sidechatcards.Host {
	app := b.deps.App
	return sidechatcards.Host{
		WatchLocal: func(c *ui.Context, fn func()) func() {
			if b.sideChat == nil || fn == nil {
				return func() {}
			}
			return b.sideChat.Subscribe(func(_ string) {
				if c != nil {
					c.Post(fn)
				}
			})
		},
		GetDispatch: func(taskID, callID string) (collabdata.SideChatDispatchItem, bool) {
			if b.sideChat == nil {
				return collabdata.SideChatDispatchItem{}, false
			}
			return b.sideChat.FindDispatch(taskID, callID)
		},
		ListPeers: func(parentID, childID string) []collabdata.SideChatPeerOption {
			if b.sideChat == nil {
				return nil
			}
			return b.sideChat.ListDispatchPeers(b.lifeCtx(), parentID, childID)
		},
		Models: func() []modelpicker.Option {
			_ = app.ModelCatalogRev()
			return state.ComposerModelPickerOptions(app.Models)
		},
		FallbackModelIDs: func(sessionID string) []string {
			models, _ := b.sessionThinkingContext(sessionID)
			return models
		},
		DefaultModelName: b.defaultModelDisplayName,
		DispatchAction: func(req collabdata.SideChatDispatchActionRequest, done func(collabdata.SideChatDispatchActionResult, error)) {
			app.RT.Spawn(func() {
				ctx, cancel := context.WithTimeout(b.lifeCtx(), 10*time.Second)
				defer cancel()
				res, err := b.sideChat.ExecuteDispatchAction(ctx, req)
				if done != nil {
					app.RT.PostUI(func() { done(res, err) })
				}
			})
		},
		OpenSession: func(sessionID string) { _ = b.deps.Collab.OpenSession(sessionID, false) },
	}
}

// BuildSubagentCardHost 构造对话内嵌子智能体任务卡片与投递行宿主回调。
func (b *Bridge) BuildSubagentCardHost() subagentcards.Host {
	app := b.deps.App
	return subagentcards.Host{
		GetTask: func(parentSessionID, taskID, toolCallID string) (collabdata.TaskSnapshot, bool) {
			if app.RT == nil || app.RT.Collab == nil || app.RT.Collab.Tasks() == nil {
				return collabdata.TaskSnapshot{}, false
			}
			tasks := app.RT.Collab.Tasks()
			var rec delivery.TaskRecord
			var ok bool
			if tid := strings.TrimSpace(taskID); tid != "" {
				rec, ok = tasks.Get(tid)
			}
			if !ok && strings.TrimSpace(toolCallID) != "" {
				for _, r := range tasks.ListForParent(parentSessionID) {
					if r.ToolCallID == strings.TrimSpace(toolCallID) {
						rec, ok = r, true
						break
					}
				}
			}
			if !ok {
				return collabdata.TaskSnapshot{}, false
			}
			sn := collabdata.TaskSnapshotFromRecord(rec)
			if cid := strings.TrimSpace(sn.ChildSessionID); cid != "" {
				sn.ApplyLiveMeta(b.subagentChildLiveMeta(cid))
			}
			return sn, true
		},
		WatchTasks: func(c *ui.Context, fn func()) func() {
			if app.RT == nil || app.RT.Collab == nil || app.RT.Collab.Tasks() == nil || fn == nil {
				return func() {}
			}
			return app.RT.Collab.Tasks().Subscribe(func(_ string) {
				if c != nil {
					c.Post(fn)
				}
			})
		},
		ChildLiveMeta: b.subagentChildLiveMeta,
		EngineMeta:    b.deps.Collab.EngineMeta,
		OpenTask: func(req subagentcards.OpenTaskReq) {
			b.deps.Collab.OpenSubagentTask(req.ParentSessionID, cmp.Or(req.TaskID, req.ChildSessionID, req.ToolCallID))
		},
		RoleAvatars: b.subagentRoleAvatars,
	}
}

func (b *Bridge) sessionThinkingContext(sessionID string) (fallbackModels []string, fallbackEfforts []string) {
	app := b.deps.App
	if sum, ok := app.FindSession(strings.TrimSpace(sessionID)); ok {
		if m := strings.TrimSpace(sum.Model); m != "" {
			fallbackModels = append(fallbackModels, m)
		}
		if e := strings.TrimSpace(sum.ThinkingEffort); e != "" {
			fallbackEfforts = append(fallbackEfforts, e)
		}
		if app.ProjectModelOverrideFor != nil && strings.TrimSpace(sum.CWD) != "" {
			ov := app.ProjectModelOverrideFor(sum.CWD)
			if m := strings.TrimSpace(ov.DefaultModel); m != "" {
				fallbackModels = append(fallbackModels, m)
			}
			if e := strings.TrimSpace(ov.Thinking); e != "" {
				fallbackEfforts = append(fallbackEfforts, e)
			}
		}
	}
	if m := strings.TrimSpace(ui.Untrack(app.Prefs.Model)); m != "" {
		fallbackModels = append(fallbackModels, m)
	}
	if e := strings.TrimSpace(ui.Untrack(app.Prefs.ThinkingEffort)); e != "" {
		fallbackEfforts = append(fallbackEfforts, e)
	}
	return fallbackModels, fallbackEfforts
}

func (b *Bridge) defaultModelDisplayName(sessionID string) string {
	models, _ := b.sessionThinkingContext(sessionID)
	for _, want := range models {
		for _, m := range b.deps.App.Models {
			if m.Id == want || m.ModelID == want {
				return cmp.Or(strings.TrimSpace(m.Name), strings.TrimSpace(m.ModelID), want)
			}
		}
	}
	return ""
}

func (b *Bridge) subscribeSpawnOnUI(fn func()) func() {
	if b.spawn == nil || fn == nil {
		return func() {}
	}
	app := b.deps.App
	var closed atomic.Bool
	unsub := b.spawn.Subscribe(func() {
		app.RT.PostUI(func() {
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

// BuildSpawnCardHost 构造衍生会话建议与审批卡片宿主回调。
func (b *Bridge) BuildSpawnCardHost() spawncards.Host {
	app := b.deps.App
	return spawncards.Host{
		ProposalView: func(sessionID, proposalID string) (collabdata.SpawnProposalView, bool) {
			if b.spawn == nil {
				return collabdata.SpawnProposalView{}, false
			}
			return b.spawn.ProposalView(b.lifeCtx(), sessionID, proposalID)
		},
		PendingOffer: func(sessionID string) (collabdata.OfferView, bool) {
			if b.spawn == nil {
				return collabdata.OfferView{}, false
			}
			return b.spawn.PendingOfferForSession(sessionID)
		},
		Subscribe: b.subscribeSpawnOnUI,
		ApproveProposal: func(sessionID, proposalID string, opts collabdata.SpawnProposalUpdate, done func(spawncards.ApproveResult, error)) {
			app.RT.Spawn(func() {
				ctx, cancel := context.WithTimeout(b.lifeCtx(), 15*time.Second)
				defer cancel()
				res, _, err := b.spawn.ApproveProposal(ctx, sessionID, proposalID, opts)
				if done != nil {
					app.RT.PostUI(func() {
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
			app.RT.Spawn(func() {
				ctx, cancel := context.WithTimeout(b.lifeCtx(), 5*time.Second)
				defer cancel()
				err := b.spawn.DismissProposal(ctx, sessionID, proposalID)
				if done != nil {
					app.RT.PostUI(func() { done(err) })
				}
			})
		},
		UpdateProposalOptions: func(sessionID, proposalID string, opts collabdata.SpawnProposalUpdate, done func(error)) {
			app.RT.Spawn(func() {
				ctx, cancel := context.WithTimeout(b.lifeCtx(), 5*time.Second)
				defer cancel()
				_, err := b.spawn.UpdateProposalOptions(ctx, sessionID, proposalID, opts)
				if done != nil {
					app.RT.PostUI(func() { done(err) })
				}
			})
		},
		ResolveOffer: func(_, offerID string, dec collabdata.SpawnOfferDecision, done func(error)) {
			app.RT.Spawn(func() {
				_, _ = b.spawn.ResolveOffer(offerID, dec)
				if done != nil {
					app.RT.PostUI(func() { done(nil) })
				}
			})
		},
		OpenSession: func(sessionID string) error { return b.deps.Collab.OpenSession(sessionID, false) },
		Models: func() []modelpicker.Option {
			_ = app.ModelCatalogRev()
			return state.ComposerModelPickerOptions(app.Models)
		},
		ThinkingContext: b.sessionThinkingContext,
	}
}

// BuildSpawnBarHost 构造输入栏上方衍生会话建议条宿主回调。
func (b *Bridge) BuildSpawnBarHost() spawnbar.Host {
	return spawnbar.Host{
		Enabled: func() bool { return b.IsModuleEnabled(collabspawnsession.ModuleID) },
		PendingOffer: func(sessionID string) (collabdata.OfferView, bool) {
			if b.spawn == nil {
				return collabdata.OfferView{}, false
			}
			return b.spawn.PendingOfferForSession(sessionID)
		},
		Subscribe: b.subscribeSpawnOnUI,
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
				Coordinator:          b.spawnOfferCoord,
				SkipCoordinatorClaim: true,
				OnBusyChange:         mount.OnBusyChange,
			}, b.BuildSpawnCardHost())
		},
		IsHostedByOfferView:  b.spawnOfferCoord.IsHostedByOfferView,
		IsOfferBusyOrSettled: b.spawnOfferCoord.IsBusyOrSettled,
		MarkSettled:          b.spawnOfferCoord.MarkSettled,
		SubscribeCoordinator: b.spawnOfferCoord.Subscribe,
	}
}

func toSubagentDeliverySpec(req stateplugins.DeliveryRowReq) subagentcards.DeliverySpec {
	return subagentcards.DeliverySpec{
		DeliveryRowSnapshot: collabdata.DeliveryRowSnapshot{
			SessionID:     req.SessionID,
			DeliveryKind:  req.DeliveryKind,
			SourceSession: req.SourceSession,
			ToolCallID:    req.ToolCallID,
			Status:        req.Status,
			Summary:       req.Summary,
			Body:          req.Body,
		},
		PaneID:     req.PaneID,
		MessageSeq: req.MessageSeq,
		Details:    req.Details,
		Width:      req.Width,
	}
}

// MatchChatDeliveryRow 报告投递行是否由原生子智能体模块承接渲染。
func (b *Bridge) MatchChatDeliveryRow(req stateplugins.DeliveryRowReq) bool {
	return b.IsModuleEnabled(subagent.ModuleID) &&
		subagentcards.ParseDeliveryRowSnapshot(toSubagentDeliverySpec(req)).IsSubagentDelivery()
}

// BuildChatDeliveryRow 构建子智能体任务结果投递行 UI。
func (b *Bridge) BuildChatDeliveryRow(req stateplugins.DeliveryRowReq) {
	spec := toSubagentDeliverySpec(req)
	if b.IsModuleEnabled(subagent.ModuleID) &&
		subagentcards.ParseDeliveryRowSnapshot(spec).IsSubagentDelivery() {
		subagentcards.BuildDeliveryRow(spec, b.BuildSubagentCardHost())
	}
}
