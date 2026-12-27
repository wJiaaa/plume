// subsessions.go 承载协作子会话网关装配、父队列协调、会话启停同步与派生 Offer 审批入队/结案。
package collab

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/shell/turnhost"
	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/commands"
	"plume/internal/core/session"
	corescripts "plume/internal/core/workspace/project/scripts"
	"plume/internal/infra/locales"
	collabspawnsession "plume/internal/plugin/builtin/collab/spawnsession"
	"plume/internal/plugin/runtime/capext"
	"plume/internal/plugin/runtime/capext/subsessions"
)

// BindCapextDeps 将唯一 RolePolicyStore、子会话原子网关与父队列事务接入 capext.Deps。
func (h *Host) BindCapextDeps(deps *capext.Deps, store *session.Store) {
	if h == nil || deps == nil {
		return
	}
	cfg := subsessions.CollabSubsessionConfig{
		Store:             store,
		WorktreeCoord:     h.deps.WorktreeCoord,
		SessionOps:        deps.SessionOps,
		ApplyRolePolicy:   h.roles.ApplyForStore(store),
		ClearRolePolicy:   h.roles.Clear,
		HasRolePolicy:     h.roles.Has,
		StartTurn:         h.StartSubsessionTurn,
		SteerTurn:         h.SteerSubsessionTurn,
		IsWaitingApproval: h.IsSessionWaitingApprovalSync,
		StopSession:       h.StopSessionSync,
		OnOfferPending:    h.OnSpawnOfferPending,
		OnOfferResolved:   h.OnSpawnOfferResolved,
	}
	deps.WorktreeCoord = h.deps.WorktreeCoord
	deps.StopSessionSync = h.StopSessionExpectedTurnSync
	if h.rt != nil && h.rt.Collab != nil {
		c := h.rt.Collab
		cfg.TaskLedger = c.Tasks()
		cfg.SpawnedReports = c.SpawnedReports()
		cfg.CollabHub = c.Hub()
		cfg.CauseTracker = c.Causes()
		cfg.LetterLedger = c.Ledger()
		deps.TaskLedger = cfg.TaskLedger
		deps.SpawnedReports = cfg.SpawnedReports
		if deps.PeerOps != nil {
			peerOps := deps.PeerOps
			c.SetApprovalProbe(func(ctx context.Context, sessionIDs []string) map[string]bool {
				live := peerOps.LiveStatuses(ctx, sessionIDs)
				if len(live) == 0 {
					return nil
				}
				waiting := make(map[string]bool, len(live))
				for sid, info := range live {
					if info.WaitingApproval {
						waiting[sid] = true
					}
				}
				return waiting
			})
		}
	}
	rt := h.rt
	dispatchSessions := func(fn func()) {
		if rt != nil {
			rt.Dispatch(func() {
				fn()
				if h.app != nil {
					h.app.PanelSignals().BumpFrame()
					h.app.SidebarSignals().BumpSessions()
					h.app.SyncAnyRunning()
				}
			})
		}
	}
	if listToolsFn := deps.ListTools; listToolsFn != nil {
		cfg.ListTools = func(ctx context.Context, sessionID string) ([]pluginapi.SubsessionToolInfo, error) {
			metas, err := listToolsFn(ctx, sessionID)
			if err != nil {
				return nil, err
			}
			return capext.ToolMetasToSubsessionTools(metas), nil
		}
	}
	if h.turns != nil && h.turns.RunWorktreeInit != nil {
		runInit := h.turns.RunWorktreeInit
		cfg.RunWorktreeInit = func(ctx context.Context, sessionID, projectID, projectRoot, worktreePath string) error {
			_, err := runInit(ctx, corescripts.WorktreeInitRequest{
				SessionID:    sessionID,
				ProjectID:    projectID,
				ProjectRoot:  projectRoot,
				WorktreePath: worktreePath,
			})
			return err
		}
	}
	cfg.OnSessionCreated = func(ctx context.Context, sum session.Summary) {
		register := func() {
			h.onSubsessionCreatedUI(sum)
			if h.app != nil {
				h.app.PanelSignals().BumpFrame()
				h.app.SidebarSignals().BumpSessions()
				if sig := h.app.SessionSignal(sum.ParentSessionID); sig != nil {
					sig.BumpMeta()
				}
				h.app.SyncAnyRunning()
			}
		}
		if h.callUISync(ctx, register) != nil {
			dispatchSessions(register)
		}
	}
	cfg.OnSessionDeleted = func(_ context.Context, sessionID string) {
		if sid := strings.TrimSpace(sessionID); sid != "" {
			dispatchSessions(func() {
				h.onSubsessionDeletedUI(sid)
				if h.app != nil {
					h.app.ForgetSessionSignal(sid)
				}
			})
		}
	}
	cfg.OnSessionReconcile = func(_ context.Context, sessionID string, deleteErr error) {
		h.reconcileSubsessionDeleteFailure(sessionID, deleteErr)
	}
	deps.CollabSubsessionOps = subsessions.NewDefaultCollabSubsessionCoordinator(cfg)
	deps.ParentQueueOps = h.NewParentQueueOps(store, deps.SessionOps)
}

// NewParentQueueOps 构造父队列协调器，直接对接 turnctl.Controller 的立即派发与两阶段转交入口。
func (h *Host) NewParentQueueOps(store *session.Store, sessOps capext.SessionOps) capext.ParentQueueOps {
	var ledger *delivery.TaskLedger
	if h != nil && h.rt != nil && h.rt.Collab != nil {
		ledger = h.rt.Collab.Tasks()
	}
	notifyQueue := func() {
		if h != nil && h.turns != nil {
			h.turns.NotifyQueueChanged()
		}
	}
	var sendNowFn func(context.Context, string, string) error
	var transferFn func(context.Context, string, string, string) error
	if h != nil && h.turns != nil {
		sendNowFn = h.turns.SendCollabQueueItemNow
		transferFn = h.turns.TransferCollabQueueItem
	}
	return capext.NewDefaultParentQueueOps(capext.ParentQueueConfig{
		Store:             store,
		TaskLedger:        ledger,
		SessionOps:        sessOps,
		StopSession:       h.StopSessionSync,
		SendQueueItemNow:  sendNowFn,
		TransferQueueItem: transferFn,
		SyncQueueAppend: func(ctx context.Context, parentID string, item session.QueueItem) error {
			return h.callUISync(ctx, func() {
				if h.app == nil {
					return
				}
				v := h.app.Views[parentID]
				if v == nil || slices.ContainsFunc(v.Queue, func(cur session.QueueItem) bool { return cur.ID == item.ID }) {
					return
				}
				if item.Steered {
					v.Queue = delivery.InsertSteeredInSlice(v.Queue, item)
				} else {
					v.Queue = append(v.Queue, item)
				}
				v.QueueOpGen++
				notifyQueue()
			})
		},
		SyncQueueRemove: func(ctx context.Context, parentID string, removedIDs []string) error {
			if len(removedIDs) == 0 {
				return nil
			}
			return h.callUISync(ctx, func() {
				if h.app == nil {
					return
				}
				if v := h.app.Views[parentID]; v != nil {
					before := len(v.Queue)
					v.Queue = slices.DeleteFunc(v.Queue, func(cur session.QueueItem) bool {
						return slices.Contains(removedIDs, cur.ID)
					})
					if len(v.Queue) != before {
						v.QueueOpGen++
						notifyQueue()
					}
				}
			})
		},
		IsParentIdle: func(ctx context.Context, parentID string) bool {
			var idle bool
			return h.callUISync(ctx, func() {
				if h.app == nil {
					idle = true
					return
				}
				v := h.app.Views[parentID]
				idle = v == nil || (v.Cancel == nil && !v.Loading && !v.Truncating && !v.Compacting)
			}) == nil && idle
		},
		PumpIdleQueueHead: func(ctx context.Context, parentID string) (string, bool) {
			itemID, pumped := "", false
			if h != nil && h.turns != nil {
				// 推泵失败仅视为本轮未启动，交由上层保持排队状态。
				_ = h.callUISync(ctx, func() {
					if h.app != nil {
						if v := h.app.Views[parentID]; v != nil {
							itemID, pumped = h.turns.PumpIdleQueueHead(v)
						}
					}
				})
			}
			return itemID, pumped
		},
		SendSession: func(ctx context.Context, parentID, text string) (string, error) {
			return h.SendParentSync(ctx, parentID, text, commands.DeliveryFollowUp)
		},
		SteerSession: func(ctx context.Context, parentID, text string) error {
			_, err := h.SendParentSync(ctx, parentID, text, commands.DeliverySteer)
			return err
		},
	})
}

// StopSessionSync 经受控 UI 同步停止目标会话当前运行中的轮次。
func (h *Host) StopSessionSync(ctx context.Context, sessionID string) error {
	if h != nil && h.turns != nil {
		return h.callUISync(ctx, func() { h.turns.StopSession(sessionID) })
	}
	return nil
}

// SendParentSync 经受控 UI 同步调用 turnctl.Controller.SendToSession 向父会话投递消息。
func (h *Host) SendParentSync(ctx context.Context, parentID, text string, deliver commands.Delivery) (string, error) {
	if h == nil || h.turns == nil {
		return "", errors.New("turn controller unavailable")
	}
	if err := h.ensureHydratedSession(ctx, parentID); err != nil {
		return "", err
	}
	var (
		turnID  string
		sendErr error
	)
	if err := h.callUISync(ctx, func() {
		turnID, sendErr = h.turns.SendToSession(parentID, text, deliver)
	}); err != nil {
		return "", err
	}
	return turnID, sendErr
}

// OnSpawnOfferPending 将 spawnsession 发起的另开会话 Offer 推入统一审批队列并触发桌面提醒。
func (h *Host) OnSpawnOfferPending(ctx context.Context, req subsessions.SubsessionOfferPendingRequest) error {
	if h != nil && h.rt != nil && h.rt.HasDispatch() {
		if err := turnhost.WaitForTrailingReplyReveal(ctx, h.app, h.rt.Dispatch, req.SessionID); err != nil {
			return err
		}
	}
	return h.callUISync(ctx, func() {
		if h.app == nil {
			return
		}
		var expiresAt time.Time
		if req.ExpiresAtUnixMs > 0 {
			expiresAt = time.UnixMilli(req.ExpiresAtUnixMs)
		}
		offerID, sid := req.OfferID, req.SessionID
		pa := &state.PendingApproval{
			Kind:        statewf.RequestKindOffer,
			WaitingText: req.WaitingText,
			ExpiresAt:   expiresAt,
			Req: agent.ApprovalRequest{
				ID:        offerID,
				CallID:    req.ToolCallID,
				SessionID: sid,
				ToolName:  collabspawnsession.ToolSpawnSession,
				Title:     req.Title,
				Summary:   req.Title,
			},
			OnDismiss: func() {
				h.InvokeUIRPCAsync(
					collabspawnsession.PluginID,
					collabspawnsession.OfferRequestSlotID,
					sid,
					"offer.dismiss",
					map[string]any{"offerId": offerID},
				)
			},
		}
		h.app.AgentRuntime.Approvals = slices.DeleteFunc(h.app.AgentRuntime.Approvals, func(cur *state.PendingApproval) bool {
			return cur != nil && cur.Req.ID == offerID
		})
		h.app.AgentRuntime.Approvals = append(h.app.AgentRuntime.Approvals, pa)
		h.app.SyncHumanWaitMetrics(sid, time.Now())
		h.app.NotifyApprovalDesktop(sid, offerID, locales.NotifyDesktopApprovalTitle(), cmp.Or(req.Title, req.WaitingText))
		h.app.SidebarSignals().BumpSessions()
		h.app.BumpApprovals()
		if sig := h.app.SessionSignal(sid); sig != nil {
			sig.BumpMeta()
		}
	})
}

// OnSpawnOfferResolved 在 Offer 结案、超时或撤回时将其从审批队列移除并清理折叠态。
func (h *Host) OnSpawnOfferResolved(ctx context.Context, req subsessions.SubsessionOfferResolvedRequest) error {
	oid := strings.TrimSpace(req.OfferID)
	if oid == "" {
		return nil
	}
	return h.callUISync(ctx, func() {
		if h.app == nil {
			return
		}
		removedSID := ""
		h.app.AgentRuntime.Approvals = slices.DeleteFunc(h.app.AgentRuntime.Approvals, func(pa *state.PendingApproval) bool {
			if pa != nil && pa.Req.ID == oid {
				removedSID = pa.Req.SessionID
				h.app.ClearCollapsedApprovalID(oid)
				return true
			}
			return false
		})
		if removedSID != "" {
			h.app.SyncHumanWaitMetrics(removedSID, time.Now())
			if sig := h.app.SessionSignal(removedSID); sig != nil {
				sig.BumpMeta()
			}
		}
		h.app.SidebarSignals().BumpSessions()
		h.app.BumpApprovals()
	})
}
