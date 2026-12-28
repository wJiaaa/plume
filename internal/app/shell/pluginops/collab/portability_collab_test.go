// portability_collab_test.go 验证 spawnsession / sidechat / subagents 三大协作纯契约插件在仓库外独立 Go 1.22.0 模块
// 零源码改写编译后，经唯一 L3 协作服务 turnctl/collab.Service + Host.BindCapextDeps 跑通内置 v1.0.0、
// 第三方未授权密钥 v3.0.0 冒充拒载、官方 Ed25519 签名 v2.0.0 三独立沙箱子进程接替及卸载无损回落闭环。
package collab

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	turncollab "plume/internal/app/shell/turnctl/collab"
	"plume/internal/app/state"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/guard"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	wt "plume/internal/core/workspace/gitutil/worktree"
	corescripts "plume/internal/core/workspace/project/scripts"
	"plume/internal/plugin/builtin/collab/sidechat"
	"plume/internal/plugin/builtin/collab/spawnsession"
	"plume/internal/plugin/builtin/collab/subagents"
	pluginhost "plume/internal/plugin/host"
	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/plugin/runtime/capext"
	"plume/internal/ui/engines/pluginsurface"
)

const (
	collabTriadOfficialKeyID   = "plume-official-collab-triad-k1"
	collabTriadThirdPartyKeyID = "third-party-collab-triad-k1"
	collabTriadSpoofID         = "plume.spoof-collab-triad"
)

type spawnApproveRPCResp struct {
	OK             bool   `json:"ok"`
	SessionID      string `json:"sessionId"`
	WorktreePath   string `json:"worktreePath"`
	WorktreeBranch string `json:"worktreeBranch"`
}

type collabTriadBinary struct {
	bytes []byte
	sha   string
}

type collabTriadBins struct {
	spawn collabTriadBinary
	side  collabTriadBinary
	sub   collabTriadBinary
}

type collabTriadHarness struct {
	repoDir        string
	dataDir        string
	pluginsDir     string
	stagingDir     string
	store          *session.Store
	app            *state.App
	appRT          *state.Runtime
	collabHost     *Host
	deliveryCoord  *delivery.Coordinator
	wtCoord        *wt.Coordinator
	rt             *pluginruntime.Runtime
	agentReg       *agent.Registry
	wokeCh         chan string
	failNextWTInit atomic.Bool

	mu               sync.Mutex
	rolledBackSID    string
	rolledBackWTPath string
	startedSessionID []string
	childViews       map[string]pluginapi.ChildSessionViewState
	composerViews    map[string]json.RawMessage
	cardViews        map[string]json.RawMessage
}

func collabTriadMainSrc(modPath, subPkg, pluginID string) string {
	return fmt.Sprintf(`package main

import (
	"context"
	"os"

	"%s/%s"
	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func main() {
	srv, _ := %s.NewServer(pluginapi.Identity{
		ID:      "%s",
		Version: "2.0.0",
		API:     pluginapi.V2_14Range,
	})
	if err := srv.Run(context.Background()); err != nil {
		os.Exit(1)
	}
}
`, modPath, subPkg, subPkg, pluginID)
}

func buildCollabTriadBinaries(t *testing.T, repoRoot string) collabTriadBins {
	t.Helper()
	spawnB, spawnSHA := buildOutOfRepoPortablePlugin(
		t, repoRoot, "example.com/portable-spawnsession", "spawnsession",
		"internal/plugin/builtin/collab/spawnsession",
		collabTriadMainSrc("example.com/portable-spawnsession", "spawnsession", spawnsession.PluginID),
	)
	sideB, sideSHA := buildOutOfRepoPortablePlugin(
		t, repoRoot, "example.com/portable-sidechat", "sidechat",
		"internal/plugin/builtin/collab/sidechat",
		collabTriadMainSrc("example.com/portable-sidechat", "sidechat", sidechat.PluginID),
	)
	subB, subSHA := buildOutOfRepoPortablePlugin(
		t, repoRoot, "example.com/portable-subagents", "subagents",
		"internal/plugin/builtin/collab/subagents",
		collabTriadMainSrc("example.com/portable-subagents", "subagents", subagents.PluginID),
	)
	return collabTriadBins{
		spawn: collabTriadBinary{bytes: spawnB, sha: spawnSHA},
		side:  collabTriadBinary{bytes: sideB, sha: sideSHA},
		sub:   collabTriadBinary{bytes: subB, sha: subSHA},
	}
}

func collabTriadHostTools() []capext.ToolMetaSummary {
	return []capext.ToolMetaSummary{
		{Name: "read"},
		{Name: "glob"},
		{Name: "grep"},
		{Name: "ls"},
		{Name: "yield", Plugin: subagents.PluginID},
		{Name: "write", Category: "write"},
		{Name: "edit", Category: "write"},
		{Name: "bash", Category: "shell"},
		{Name: "run_command", Category: "exec"},
		{Name: "task", Category: "delegate"},
	}
}

func newCollabTriadHarness(
	t *testing.T,
	ctx context.Context,
	policy pluginhost.TrustPolicy,
) *collabTriadHarness {
	t.Helper()
	repoDir := initPortabilityGitRepo(t)
	dataDir := e2eEvalDir(t.TempDir())
	pluginsDir := filepath.Join(dataDir, "plugins")
	stagingDir := filepath.Join(dataDir, ".plugin-staging")

	store, err := session.Open(ctx, filepath.Join(dataDir, "sessions.db"))
	e2eMust(t, err, "open collab triad session store")
	t.Cleanup(func() { _ = store.Close() })

	wokeCh := make(chan string, 16)
	deliveryCoord := delivery.NewCoordinator(delivery.CoordinatorOptions{
		Hub: delivery.CollabHubOptions{
			Window: 5 * time.Millisecond,
			OnWake: func(sessionID string, _ delivery.ReadyKind) {
				select {
				case wokeCh <- sessionID:
				default:
				}
			},
		},
	})
	t.Cleanup(deliveryCoord.Close)

	var uiMu sync.Mutex
	appRT := state.NewRuntime(state.RuntimeOptions{
		DataDir: dataDir,
		Store:   store,
		Dispatch: func(fn func()) {
			uiMu.Lock()
			defer uiMu.Unlock()
			fn()
		},
	})
	t.Cleanup(func() { appRT.Close(time.Second, nil, nil) })
	appRT.Collab.Coordinator = deliveryCoord
	appRT.Collab.Waiters = deliveryCoord
	agentReg := agent.NewRegistry()
	appRT.Agent = agent.NewKernel(store, agentReg)

	app := &state.App{
		RT:       appRT,
		DataDir:  dataDir,
		Views:    map[string]*state.SessionView{},
		Models:   []state.ComposerModel{{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5", Name: "GPT-5"}},
		ModelIdx: 0,
	}

	wtCoord := wt.NewCoordinator(dataDir)
	h := &collabTriadHarness{
		repoDir:       repoDir,
		dataDir:       dataDir,
		pluginsDir:    pluginsDir,
		stagingDir:    stagingDir,
		store:         store,
		app:           app,
		appRT:         appRT,
		deliveryCoord: deliveryCoord,
		wtCoord:       wtCoord,
		agentReg:      agentReg,
		wokeCh:        wokeCh,
		childViews:    make(map[string]pluginapi.ChildSessionViewState),
		composerViews: make(map[string]json.RawMessage),
		cardViews:     make(map[string]json.RawMessage),
	}

	collabHost := New(Deps{
		App:           app,
		Runtime:       appRT,
		DataDir:       dataDir,
		WorktreeCoord: wtCoord,
	})
	// 注入测试可控的 RunWorktreeInit 故障点与 StartTurn 捕获回调至唯一 L3 原生协作服务。
	collabHost.Service = turncollab.New(turncollab.Deps{
		App:           app,
		Runtime:       appRT,
		Store:         store,
		DataDir:       dataDir,
		WorktreeCoord: wtCoord,
		IsSideChatOwner: func(owner string) bool {
			return strings.EqualFold(strings.TrimSpace(owner), sidechat.PluginID)
		},
		RunWorktreeInit: func(_ context.Context, req corescripts.WorktreeInitRequest) error {
			if !h.failNextWTInit.Load() {
				return nil
			}
			if _, statErr := os.Stat(req.WorktreePath); statErr != nil {
				return fmt.Errorf("expected worktree %q to exist before rollback: %w", req.WorktreePath, statErr)
			}
			h.mu.Lock()
			h.rolledBackSID = req.SessionID
			h.rolledBackWTPath = req.WorktreePath
			h.mu.Unlock()
			return errors.New("simulated worktree init failure")
		},
		StartTurn: func(view *state.SessionView, _ string, _ []llm.Content, _ bool, _ state.ComposerModel, cause delivery.TurnCause, _ ...llm.FileAttachment) bool {
			turnID := "turn-sub-" + view.Id
			h.deliveryCoord.BeginTurn(view.Id, turnID, cause)
			h.mu.Lock()
			h.startedSessionID = append(h.startedSessionID, view.Id)
			h.mu.Unlock()
			return true
		},
	})
	t.Cleanup(collabHost.Close)
	detachRuntime := collabHost.AttachRuntime(nil, store)
	t.Cleanup(detachRuntime)
	h.collabHost = collabHost

	sandboxLauncher := newRealSandboxLauncher(t)
	surfState := pluginsurface.NewState(nil)
	rt := pluginruntime.NewWithConfig(pluginhost.Config{
		DataDir:    dataDir,
		StagingDir: stagingDir,
		PluginRoots: []pluginhost.PluginRoot{
			{Origin: pluginhost.OriginMarket, Dir: pluginsDir},
		},
		Launcher:    sandboxLauncher,
		TrustPolicy: policy,
	}, appRT.Dispatch)
	t.Cleanup(func() {
		_ = rt.Close(context.Background())
		sandboxLauncher.assertZeroResidual(t)
	})
	rt.Attach(surfState.SetSurfaces)
	rt.SetUIHTMLPublishCallback(func(pluginID, _ string, body pluginapi.UIPublishBody) {
		if len(body.Payload) == 0 {
			return
		}
		switch body.Event {
		case "child_session.state", "child_session.updated":
			var view pluginapi.ChildSessionViewState
			if json.Unmarshal(body.Payload, &view) != nil {
				return
			}
			h.mu.Lock()
			h.childViews[pluginID+"|"+body.SurfaceID] = view
			h.mu.Unlock()
		case "composer.updated":
			h.mu.Lock()
			h.composerViews[pluginID+"|"+body.SurfaceID] = append(json.RawMessage(nil), body.Payload...)
			h.mu.Unlock()
		case "card.updated":
			h.mu.Lock()
			h.cardViews[pluginID+"|"+body.SurfaceID] = append(json.RawMessage(nil), body.Payload...)
			h.mu.Unlock()
		}
	})

	rt.BindAgent(agentReg)
	capDeps := capext.Deps{
		Store:        store,
		PeerOps:      &portabilityPeerOps{live: map[string]capext.PeerLiveInfo{}},
		CollabHub:    deliveryCoord.Hub(),
		LetterLedger: deliveryCoord.Ledger(),
		CauseTracker: deliveryCoord.Causes(),
		PeerPacer:    guard.NewPeerPacer(),
		ListTools: func(context.Context, string) ([]capext.ToolMetaSummary, error) {
			return collabTriadHostTools(), nil
		},
		DataDir: dataDir,
	}
	collabHost.BindCapextDeps(&capDeps, store)
	rt.BindExtendedCapabilities(capDeps)

	h.rt = rt
	return h
}

func (h *collabTriadHarness) getChildView(pluginID, surfaceID string) (pluginapi.ChildSessionViewState, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	v, ok := h.childViews[pluginID+"|"+surfaceID]
	return v, ok
}

func (h *collabTriadHarness) getComposerView(pluginID, surfaceID string) (json.RawMessage, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	v, ok := h.composerViews[pluginID+"|"+surfaceID]
	return v, ok
}

func (h *collabTriadHarness) hasStartedTurn(sessionID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Contains(h.startedSessionID, sessionID)
}

func (h *collabTriadHarness) registerBuiltinCollabTriad(t *testing.T) {
	t.Helper()
	spawnM, spawnRun := spawnsession.ContractSpec(pluginapi.Identity{
		ID: spawnsession.PluginID, Version: "1.0.0", API: pluginapi.V2_14Range,
	})
	e2eMust(t, h.rt.RegisterBuiltinContractPlugin(pluginruntime.BuiltinContractSpec{
		Manifest: spawnM, RunStream: spawnRun,
	}), "register builtin plume.spawn-session@1.0.0")

	sideM, sideRun := sidechat.ContractSpec(pluginapi.Identity{
		ID: sidechat.PluginID, Version: "1.0.0", API: pluginapi.V2_14Range,
	})
	e2eMust(t, h.rt.RegisterBuiltinContractPlugin(pluginruntime.BuiltinContractSpec{
		Manifest: sideM, RunStream: sideRun,
	}), "register builtin plume.side-chat@1.0.0")

	subM, subRun := subagents.ContractSpec(pluginapi.Identity{
		ID: subagents.PluginID, Version: "1.0.0", API: pluginapi.V2_14Range,
	})
	e2eMust(t, h.rt.RegisterBuiltinContractPlugin(pluginruntime.BuiltinContractSpec{
		Manifest: subM, RunStream: subRun,
	}), "register builtin plume.subagents@1.0.0")
}

func installCollabTriadMarketPackages(
	t *testing.T,
	pluginsDir string,
	bins collabTriadBins,
	version, keyID string,
	priv ed25519.PrivateKey,
) {
	t.Helper()
	_, rawSpawnM := spawnsession.NewServer(pluginapi.Identity{
		ID: spawnsession.PluginID, Version: version, API: pluginapi.V2_14Range,
	})
	assertExternalEmptyMountableRejected(t, rawSpawnM)
	spawnM, spawnUI := attachPortableStubHTMLSlots(rawSpawnM)
	installOfficialSignedPlumePlugin(t, pluginsDir, spawnM, bins.spawn.bytes, bins.spawn.sha, spawnUI, keyID, priv)

	_, rawSideM := sidechat.NewServer(pluginapi.Identity{
		ID: sidechat.PluginID, Version: version, API: pluginapi.V2_14Range,
	})
	var sideMulti bool
	for _, sl := range rawSideM.UISlots {
		if sl.ID == sidechat.PanelSlotID {
			sideMulti = sl.MultiInstance
		}
	}
	if !sideMulti {
		t.Fatalf("sidechat %q slot must declare MultiInstance=true", sidechat.PanelSlotID)
	}
	assertExternalEmptyMountableRejected(t, rawSideM)
	sideM, sideUI := attachPortableStubHTMLSlots(rawSideM)
	installOfficialSignedPlumePlugin(t, pluginsDir, sideM, bins.side.bytes, bins.side.sha, sideUI, keyID, priv)

	_, rawSubM := subagents.NewServer(pluginapi.Identity{
		ID: subagents.PluginID, Version: version, API: pluginapi.V2_14Range,
	})
	assertExternalEmptyMountableRejected(t, rawSubM)
	subM, subUI := attachPortableStubHTMLSlots(rawSubM)
	installOfficialSignedPlumePlugin(t, pluginsDir, subM, bins.sub.bytes, bins.sub.sha, subUI, keyID, priv)
}

func verifySpawnSessionFlow(
	t *testing.T,
	ctx context.Context,
	h *collabTriadHarness,
	parentSID, phaseTag string,
) {
	t.Helper()
	toolName := spawnsession.PluginID + "/" + spawnsession.ToolSpawnSession
	tool, ok := h.agentReg.LookupFor(parentSID, toolName, h.rt.ToolFilter())
	if !ok {
		t.Fatalf("[%s] expected %s registered in agent.Registry", phaseTag, toolName)
	}

	spawnIn, err := json.Marshal(map[string]any{
		"initiation":   "own_initiative",
		"title":        "Isolate collab worktree " + phaseTag,
		"name":         "wt-" + phaseTag,
		"summary":      "Run isolated git worktree work for " + phaseTag + " without blocking the origin chat.",
		"prompt":       "Apply isolated worktree verification for " + phaseTag + " and report back.",
		"context":      "fresh",
		"background":   "This session verifies end-to-end atomic subsession launch, isolated Git worktree creation, LIFO rollback on init failure, and automatic turn-finished report back.",
		"use_worktree": true,
	})
	e2eMust(t, err, "marshal spawn_session input")

	spawnCallID := "call-spawn-" + phaseTag
	e2eMust(t, h.store.Append(ctx, parentSID, llm.Message{
		Role: llm.RoleAssistant,
		Content: []llm.Content{{
			Type:  "tool_use",
			ID:    spawnCallID,
			Name:  toolName,
			Input: spawnIn,
		}},
	}), "append parent spawn_session tool_use")

	out := tool.Execute(ctx, &agent.ToolContext{
		CallID:     spawnCallID,
		SessionID:  parentSID,
		IsTopLevel: true,
		Scope:      workspace.Scope{CWD: h.repoDir},
	}, spawnIn)
	if out.IsError {
		t.Fatalf("[%s] spawn_session proposal failed: %+v", phaseTag, out)
	}

	var propDet spawnsession.SpawnToolDetails
	e2eMust(t, json.Unmarshal(out.Details, &propDet), "decode SpawnToolDetails")
	if strings.Contains(string(out.Details), `"summaryCard"`) {
		t.Fatalf("[%s] spawn_session details must not contain legacy summaryCard: %s", phaseTag, string(out.Details))
	}
	if propDet.ProposalID == "" || propDet.Status != string(spawnsession.ProposalPending) || !propDet.UseWorktree {
		t.Fatalf("[%s] unexpected pending proposal details: %+v", phaseTag, propDet)
	}

	composerSurf := "composer-spawn-" + phaseTag
	_, compGen, err := h.rt.MountUI(ctx, spawnsession.PluginID, pluginapi.UIMountRequest{
		SurfaceID: composerSurf, SlotID: spawnsession.ComposerAboveSlotID,
		Kind: pluginapi.UISlotComposerAbove, SessionID: parentSID, MountSeq: 1,
	})
	e2eMust(t, err, "mount spawnsession composer_above")
	recordTestSurfaceMount(h.rt, spawnsession.PluginID, composerSurf, compGen, 1)
	e2eWaitUntil(t, 5*time.Second, phaseTag+" spawnsession composer.updated published", func() bool {
		_, ok := h.getComposerView(spawnsession.PluginID, composerSurf)
		return ok
	})

	approveArgs, err := json.Marshal(map[string]any{"proposalId": propDet.ProposalID, "sessionId": parentSID})
	e2eMust(t, err, "marshal proposal.approve args")

	h.mu.Lock()
	h.rolledBackSID = ""
	h.rolledBackWTPath = ""
	h.mu.Unlock()
	h.failNextWTInit.Store(true)
	spawnGen, spawnSeq := ensureTestSurfaceMounted(t, ctx, h.rt, spawnsession.PluginID, spawnsession.OfferRequestSlotID, parentSID, "proposal.approve")
	_, failErr := h.rt.InvokeUIRPC(ctx, spawnsession.PluginID, spawnGen, spawnSeq, pluginapi.UIRPCRequest{
		SurfaceID: spawnsession.OfferRequestSlotID, SessionID: parentSID, Method: "proposal.approve", Args: approveArgs,
	})
	h.failNextWTInit.Store(false)
	if failErr == nil {
		t.Fatalf("[%s] expected proposal.approve to fail when worktree init errors", phaseTag)
	}

	h.mu.Lock()
	rbSID, rbPath := h.rolledBackSID, h.rolledBackWTPath
	h.mu.Unlock()
	if rbSID == "" || rbPath == "" {
		t.Fatalf("[%s] expected RunWorktreeInit failure hook to capture rolled-back session & worktree", phaseTag)
	}
	if _, getErr := h.store.Get(ctx, rbSID); getErr == nil {
		t.Fatalf("[%s] rollback leaked orphan session %s in SQLite", phaseTag, rbSID)
	}
	if _, statErr := os.Stat(rbPath); !os.IsNotExist(statErr) {
		t.Fatalf("[%s] rollback leaked orphan worktree directory %s (err=%v)", phaseTag, rbPath, statErr)
	}
	if _, hasWT, wtErr := h.wtCoord.Engine().Store().GetSession(rbSID); wtErr == nil && hasWT {
		t.Fatalf("[%s] rollback leaked worktree store record for %s", phaseTag, rbSID)
	}

	approveResp := invokeUIRPCResult[spawnApproveRPCResp](t, ctx, h.rt, spawnsession.PluginID, pluginapi.UIRPCRequest{
		SurfaceID: spawnsession.OfferRequestSlotID, SessionID: parentSID, Method: "proposal.approve", Args: approveArgs,
	})
	childSID := approveResp.SessionID
	if !approveResp.OK || childSID == "" || approveResp.WorktreePath == "" || approveResp.WorktreeBranch == "" {
		t.Fatalf("[%s] proposal.approve response incomplete: %+v", phaseTag, approveResp)
	}
	if !h.hasStartedTurn(childSID) {
		t.Fatalf("[%s] expected StartTurn invoked for spawned session %s", phaseTag, childSID)
	}

	childSum, err := h.store.Get(ctx, childSID)
	e2eMust(t, err, "load spawned child session")
	if childSum.SpawnedFromMeta == nil || childSum.SpawnedFromMeta.SessionID != parentSID ||
		!childSum.SpawnedFromMeta.ReportBack || childSum.CWD == h.repoDir {
		t.Fatalf("[%s] unexpected spawned session metadata: %+v", phaseTag, childSum)
	}
	if _, statErr := os.Stat(approveResp.WorktreePath); statErr != nil {
		t.Fatalf("[%s] spawned worktree directory missing on disk: %v", phaseTag, statErr)
	}
	wtRec, hasWT, err := h.wtCoord.Engine().Store().GetSession(childSID)
	e2eMust(t, err, "query worktree record")
	if !hasWT || wtRec.Branch != approveResp.WorktreeBranch {
		t.Fatalf("[%s] worktree store mismatch: hasWT=%v rec=%+v wantBranch=%s", phaseTag, hasWT, wtRec, approveResp.WorktreeBranch)
	}

	marker := "spawn-report-marker-" + phaseTag
	replyText := "Isolated worktree finished cleanly: " + marker
	e2eMust(t, h.store.Append(ctx, childSID, llm.Message{
		Role:    llm.RoleAssistant,
		Content: []llm.Content{{Type: "text", Text: replyText}},
	}), "append spawned assistant message")

	spawnTurnID := "turn-sub-" + childSID
	repRes := h.deliveryCoord.FinishTurn(ctx, delivery.FinishedTurn{
		SessionID: childSID, TurnID: spawnTurnID, Outcome: "completed", ReplyText: replyText, Store: h.store,
	})
	if !repRes.Reported || repRes.DestSessionID != parentSID || !repRes.Wake {
		t.Fatalf("[%s] host FinishTurn did not dispatch spawned report: %+v", phaseTag, repRes)
	}
	h.rt.PublishLifecycle(ctx, pluginapi.HookEvent{
		Name: pluginapi.EventTurnFinished, SessionID: childSID, TurnID: spawnTurnID, Outcome: pluginapi.OutcomeCompleted,
	})

	wakeTimer := time.NewTimer(8 * time.Second)
	defer wakeTimer.Stop()
	for woke := false; !woke; {
		select {
		case wokeSID := <-h.wokeCh:
			if wokeSID == parentSID {
				woke = true
			}
		case <-wakeTimer.C:
			t.Fatalf("[%s] timed out waiting for CollabHub OnWake for %s", phaseTag, parentSID)
		}
	}
	batch, hasBatch := h.deliveryCoord.Hub().Claim(parentSID, delivery.ClaimWake, delivery.InboundPolicyModeParity, "auto")
	if !hasBatch || len(batch.Items) == 0 || batch.Items[0].Spawned == nil {
		t.Fatalf("[%s] expected spawned report item in CollabHub, got ok=%v batch=%+v", phaseTag, hasBatch, batch)
	}
	h.deliveryCoord.Hub().Ack(batch)
	rep := batch.Items[0].Spawned
	if rep.SpawnedID != childSID || rep.OriginID != parentSID || rep.Status != "done" ||
		rep.Incomplete || !rep.Wake || !strings.Contains(rep.Body, marker) {
		t.Fatalf("[%s] unexpected spawned report item: %+v", phaseTag, rep)
	}
}

func verifySideChatFlow(
	t *testing.T,
	ctx context.Context,
	h *collabTriadHarness,
	parentSID, phaseTag string,
) {
	t.Helper()
	surfaceID := "panel-sidechat-" + phaseTag
	_, sideGen, err := h.rt.MountUI(ctx, sidechat.PluginID, pluginapi.UIMountRequest{
		SurfaceID: surfaceID, SlotID: sidechat.PanelSlotID, Kind: pluginapi.UISlotPanel, SessionID: parentSID, MountSeq: 1,
	})
	e2eMust(t, err, "mount sidechat panel")
	recordTestSurfaceMount(h.rt, sidechat.PluginID, surfaceID, sideGen, 1)

	cmdResp, found, err := h.rt.CommandHub().Execute(ctx, "/side", "Inspect parent queue flow for "+phaseTag, parentSID, h.repoDir)
	e2eMust(t, err, "execute /side command")
	if !found || !cmdResp.Handled {
		t.Fatalf("[%s] /side command not handled: found=%v resp=%+v", phaseTag, found, cmdResp)
	}
	var cmdData struct {
		ParentSessionID string `json:"parentSessionId"`
		TabID           string `json:"tabId"`
		SessionID       string `json:"sessionId"`
	}
	e2eMust(t, json.Unmarshal(cmdResp.Data, &cmdData), "decode /side command response data")
	sideSID := cmdData.SessionID
	if sideSID == "" || cmdData.ParentSessionID != parentSID {
		t.Fatalf("[%s] unexpected /side child session payload: %+v", phaseTag, cmdData)
	}

	sideSum, err := h.store.Get(ctx, sideSID)
	e2eMust(t, err, "load sidechat child session")
	if sideSum.ParentSessionID != parentSID || sideSum.Owner != sidechat.PluginID {
		t.Fatalf("[%s] sidechat session linkage mismatch: %+v", phaseTag, sideSum)
	}

	dispatchToolName := sidechat.PluginID + "/" + sidechat.ToolDispatchTask
	dispatchTool, ok := h.agentReg.LookupFor(sideSID, dispatchToolName, h.rt.ToolFilter())
	if !ok {
		t.Fatalf("[%s] expected %s registered in agent.Registry", phaseTag, dispatchToolName)
	}
	taskTitle := "Sidechat queued task " + phaseTag
	taskInstruction := "Run parent SQLite queue check for " + phaseTag
	dispatchIn, err := json.Marshal(map[string]any{
		"title": taskTitle, "instruction": taskInstruction, "direct": true,
	})
	e2eMust(t, err, "marshal dispatch_task input")

	out := dispatchTool.Execute(ctx, &agent.ToolContext{
		CallID: "call-sidechat-dispatch-" + phaseTag, SessionID: sideSID, IsTopLevel: false, Scope: workspace.Scope{CWD: h.repoDir},
	}, dispatchIn)
	if out.IsError {
		t.Fatalf("[%s] dispatch_task returned error: %+v", phaseTag, out)
	}

	var det sidechat.DispatchCardDetails
	e2eMust(t, json.Unmarshal(out.Details, &det), "decode DispatchCardDetails")
	if strings.Contains(string(out.Details), `"summaryCard"`) {
		t.Fatalf("[%s] dispatch_task details must not contain legacy summaryCard: %s", phaseTag, string(out.Details))
	}
	if det.QueueItemID == "" || det.ParentID != parentSID || det.ChildID != sideSID || det.Status != "queued" {
		t.Fatalf("[%s] unexpected dispatch_task details: %+v", phaseTag, det)
	}

	listResp, err := h.collabHost.ListParentQueue(ctx, turncollab.ParentListRequest{
		ParentSessionID: parentSID, ChildID: sideSID,
	})
	e2eMust(t, err, "ListParentQueue")
	foundQueued := slices.ContainsFunc(listResp.Items, func(it session.QueueItem) bool {
		return it.ID == det.QueueItemID && it.ChildID == sideSID && it.Origin == "child" && it.Text == taskInstruction
	})
	if !foundQueued {
		t.Fatalf("[%s] ListParentQueue missing dispatched queue item %s: %+v", phaseTag, det.QueueItemID, listResp.Items)
	}
	sqliteItems, err := h.store.ListQueue(ctx, parentSID)
	e2eMust(t, err, "store.ListQueue")
	if !slices.ContainsFunc(sqliteItems, func(it session.QueueItem) bool { return it.ID == det.QueueItemID }) {
		t.Fatalf("[%s] SQLite parent queue missing item %s: %+v", phaseTag, det.QueueItemID, sqliteItems)
	}
	var hasUIQueueItem bool
	h.appRT.CallUI(ctx, func() {
		if pv := h.app.Views[parentSID]; pv != nil {
			hasUIQueueItem = slices.ContainsFunc(pv.Queue, func(it session.QueueItem) bool { return it.ID == det.QueueItemID })
		}
	})
	if !hasUIQueueItem {
		t.Fatalf("[%s] UI parent view queue missing synced item %s", phaseTag, det.QueueItemID)
	}

	wantBannerID := "dispatch-" + det.TaskID
	e2eWaitUntil(t, 6*time.Second, phaseTag+" sidechat single-session ChildSessionViewState published with dispatch banner", func() bool {
		view, exists := h.getChildView(sidechat.PluginID, surfaceID)
		if !exists || view.ParentSessionID != parentSID || view.SessionID != sideSID ||
			view.Mode != pluginapi.ChildSessionModeSingle || view.Origin != pluginapi.CollabTaskOriginSideChat ||
			len(view.Tabs) != 0 || view.AllowAddTab || len(view.HeaderActions) != 0 {
			return false
		}
		return slices.ContainsFunc(view.AboveComposerBanners, func(b pluginapi.ChildSessionBanner) bool {
			return b.ID == wantBannerID && b.Title == taskTitle
		})
	})

	stateResp := invokeUIRPCResult[pluginapi.ChildSessionViewState](t, ctx, h.rt, sidechat.PluginID, pluginapi.UIRPCRequest{
		SurfaceID: surfaceID, SessionID: parentSID, Method: "child_session.state",
		Args: json.RawMessage(`{"surfaceId":"` + surfaceID + `","sessionId":"` + parentSID + `"}`),
	})
	if stateResp.SessionID != sideSID || stateResp.Mode != pluginapi.ChildSessionModeSingle || len(stateResp.Tabs) != 0 {
		t.Fatalf("[%s] unexpected sidechat child_session.state response: %+v", phaseTag, stateResp)
	}
}

func assertSubagentReadOnlyToolInterception(
	t *testing.T,
	ctx context.Context,
	agentReg *agent.Registry,
	childSID, repoDir, phaseTag string,
) {
	t.Helper()
	runBeforeHooks := func(toolName string) (*agent.ToolOutput, *agent.ToolContext) {
		tc := &agent.ToolContext{
			CallID: "intercept-" + toolName + "-" + phaseTag, SessionID: childSID, IsTopLevel: false, Scope: workspace.Scope{CWD: repoDir},
		}
		call := llm.Content{ID: tc.CallID, Name: toolName, Input: json.RawMessage(`{}`)}
		for _, hook := range agentReg.Hooks() {
			if hook.BeforeTool == nil {
				continue
			}
			if denied := hook.BeforeTool(ctx, tc, call); denied != nil {
				return denied, tc
			}
		}
		return nil, tc
	}

	for _, forbidden := range []string{"write", "bash", "task"} {
		out, _ := runBeforeHooks(forbidden)
		if out == nil || !out.IsError || out.Status != "denied" {
			t.Fatalf("[%s] read-only subagent must deny tool %q via BeforeTool interceptor, got %+v", phaseTag, forbidden, out)
		}
	}
	readOut, readTC := runBeforeHooks("read")
	if readOut != nil || !readTC.EffectiveReadOnly {
		t.Fatalf("[%s] read-only subagent must allow read and enforce EffectiveReadOnly=true, got out=%+v ro=%v",
			phaseTag, readOut, readTC.EffectiveReadOnly)
	}
}

func verifySubagentsFlow(
	t *testing.T,
	ctx context.Context,
	h *collabTriadHarness,
	parentSID, phaseTag string,
) {
	t.Helper()
	nativeInput, err := json.Marshal(map[string]any{
		"agent": "codex-auditor", "description": "Provider native audit " + phaseTag, "prompt": "Inspect provider native task visibility",
	})
	e2eMust(t, err, "marshal provider_native input")
	nativeRec, nativeOK := h.deliveryCoord.Tasks().ApplyEngineEvent(delivery.EngineTaskEvent{
		ParentSessionID: parentSID, TurnID: "turn-native-" + phaseTag, Kind: "tool_use_start",
		ToolCallID: "native-call-" + phaseTag, Provider: "codex", ToolInput: nativeInput,
	})
	if !nativeOK || nativeRec.ChildSessionID != "" || nativeRec.Origin != delivery.TaskOriginProviderNative {
		t.Fatalf("[%s] failed to inject provider_native task: ok=%v rec=%+v", phaseTag, nativeOK, nativeRec)
	}

	surfaceID := "panel-subagents-" + phaseTag
	_, subGen, err := h.rt.MountUI(ctx, subagents.PluginID, pluginapi.UIMountRequest{
		SurfaceID: surfaceID, SlotID: subagents.PanelSlotID, Kind: pluginapi.UISlotPanel, SessionID: parentSID, MountSeq: 1,
	})
	e2eMust(t, err, "mount subagents panel")
	recordTestSurfaceMount(h.rt, subagents.PluginID, surfaceID, subGen, 1)

	taskToolName := subagents.PluginID + "/" + subagents.ToolTask
	taskTool, ok := h.agentReg.LookupFor(parentSID, taskToolName, h.rt.ToolFilter())
	if !ok {
		t.Fatalf("[%s] expected %s registered in agent.Registry", phaseTag, taskToolName)
	}
	taskIn, err := json.Marshal(map[string]any{
		"agent": "review", "description": "Read-only audit " + phaseTag,
		"prompt": "Review portability flow for " + phaseTag + " and yield structured findings.",
	})
	e2eMust(t, err, "marshal task input")

	taskOut := taskTool.Execute(ctx, &agent.ToolContext{
		CallID: "call-subagent-task-" + phaseTag, SessionID: parentSID, IsTopLevel: true, Scope: workspace.Scope{CWD: h.repoDir},
	}, taskIn)
	if taskOut.IsError {
		t.Fatalf("[%s] subagents task dispatch failed: %+v", phaseTag, taskOut)
	}

	var taskDet subagents.TaskToolDetails
	e2eMust(t, json.Unmarshal(taskOut.Details, &taskDet), "decode TaskToolDetails")
	if strings.Contains(string(taskOut.Details), `"summaryCard"`) {
		t.Fatalf("[%s] subagents task details must not contain legacy summaryCard: %s", phaseTag, string(taskOut.Details))
	}
	taskID, childSID := taskDet.TaskID, taskDet.SessionID
	if taskID == "" || childSID == "" || taskDet.ChildSessionID != childSID || taskDet.Agent != "review" {
		t.Fatalf("[%s] unexpected task details: %+v", phaseTag, taskDet)
	}

	// 验证经唯一 L3 RolePolicyHost 持久化的只读角色策略不含任何写/执行工具且保留 read/yield。
	pol, hasPol := h.collabHost.RolePolicies().Lookup(childSID)
	if !hasPol || !pol.ReadOnly || pol.AllowTools == nil {
		t.Fatalf("[%s] expected strict ReadOnly RoleSpec applied for %s, got ok=%v pol=%+v", phaseTag, childSID, hasPol, pol)
	}
	allow := *pol.AllowTools
	for _, banned := range []string{"write", "edit", "bash", "run_command", "task"} {
		if slices.Contains(allow, banned) {
			t.Fatalf("[%s] read-only allowlist leaked mutating/nested tool %q: %v", phaseTag, banned, allow)
		}
		if !slices.Contains(pol.DenyTools, banned) {
			t.Fatalf("[%s] read-only denylist missing %q: %v", phaseTag, banned, pol.DenyTools)
		}
	}
	if !slices.Contains(allow, "read") || !slices.Contains(allow, subagents.ToolYield) {
		t.Fatalf("[%s] read-only allowlist missing read/yield: %v", phaseTag, allow)
	}
	assertSubagentReadOnlyToolInterception(t, ctx, h.agentReg, childSID, h.repoDir, phaseTag)

	yieldToolName := subagents.PluginID + "/" + subagents.ToolYield
	yieldTool, ok := h.agentReg.LookupFor(childSID, yieldToolName, h.rt.ToolFilter())
	if !ok {
		t.Fatalf("[%s] expected %s registered in agent.Registry", phaseTag, yieldToolName)
	}
	yieldSummary := "Structured review complete for " + phaseTag
	yieldIn, err := json.Marshal(map[string]any{
		"summary": yieldSummary,
		"findings": []map[string]any{{
			"file": "internal/app/shell/pluginops/collab/portability_collab_test.go:1", "severity": "low",
			"problem": "Synthetic portability finding for " + phaseTag,
			"failure": "Used to assert structured yield propagation into TaskLedger and panel snapshot.",
		}},
	})
	e2eMust(t, err, "marshal yield input")

	yieldOut := yieldTool.Execute(ctx, &agent.ToolContext{
		CallID: "call-subagent-yield-" + phaseTag, SessionID: childSID, IsTopLevel: false, Scope: workspace.Scope{CWD: h.repoDir},
	}, yieldIn)
	if yieldOut.IsError || !strings.Contains(yieldOut.Content, "Structured yield accepted") {
		t.Fatalf("[%s] subagent yield failed: %+v", phaseTag, yieldOut)
	}

	h.rt.PublishLifecycle(ctx, pluginapi.HookEvent{
		Name: pluginapi.EventTurnFinished, SessionID: childSID, TurnID: "turn-subagent-" + phaseTag, Outcome: pluginapi.OutcomeCompleted,
	})

	e2eWaitUntil(t, 8*time.Second, phaseTag+" TaskLedger updated with yielded payload and done state", func() bool {
		rec, exists := h.deliveryCoord.Tasks().Get(taskID)
		return exists && rec.State == delivery.TaskDone && rec.ChildSessionID == childSID &&
			strings.Contains(string(rec.Yielded), yieldSummary) && strings.Contains(rec.ResultText, yieldSummary)
	})

	e2eWaitUntil(t, 6*time.Second, phaseTag+" subagents panel snapshot shows both local yielded task and provider_native task", func() bool {
		view, exists := h.getChildView(subagents.PluginID, surfaceID)
		if !exists || view.ParentSessionID != parentSID {
			return false
		}
		hasLocal := slices.ContainsFunc(view.Tabs, func(tab pluginapi.ChildSessionTabItem) bool {
			return tab.TaskID == taskID && tab.SessionID == childSID && tab.State == pluginapi.CollabTaskStateDone
		})
		hasNative := slices.ContainsFunc(view.Tabs, func(tab pluginapi.ChildSessionTabItem) bool {
			return tab.TaskID == nativeRec.ID && tab.SessionID == ""
		})
		return hasLocal && hasNative && view.TaskID == taskID && strings.Contains(string(view.Yielded), yieldSummary)
	})

	selectArgs, err := json.Marshal(map[string]any{"parentSessionId": parentSID, "taskId": nativeRec.ID})
	e2eMust(t, err, "marshal subagents.select_task args")
	selectResp := invokeUIRPCResult[struct {
		OK        bool   `json:"ok"`
		TaskID    string `json:"taskId"`
		SessionID string `json:"sessionId"`
		Mode      string `json:"mode"`
	}](t, ctx, h.rt, subagents.PluginID, pluginapi.UIRPCRequest{
		SurfaceID: surfaceID, SessionID: parentSID, Method: subagents.RPCSelectTask, Args: selectArgs,
	})
	if !selectResp.OK || selectResp.TaskID != nativeRec.ID || selectResp.SessionID != "" ||
		selectResp.Mode != pluginapi.ChildSessionModeReadOnlyDetail {
		t.Fatalf("[%s] unexpected select_task response for provider_native: %+v", phaseTag, selectResp)
	}

	e2eWaitUntil(t, 6*time.Second, phaseTag+" subagents panel renders provider_native task in read_only_detail mode", func() bool {
		view, exists := h.getChildView(subagents.PluginID, surfaceID)
		return exists && view.TaskID == nativeRec.ID && view.SessionID == "" &&
			view.Origin == pluginapi.CollabTaskOriginProviderNative &&
			view.Mode == pluginapi.ChildSessionModeReadOnlyDetail && view.ReadOnly && view.ComposerDisabled
	})
}

func runCollabTriadFlows(t *testing.T, ctx context.Context, h *collabTriadHarness, phaseTag string) {
	t.Helper()
	parentSess, err := h.store.CreateWithOptions(ctx, session.CreateOptions{
		ProjectID: "proj-collab-" + phaseTag, CWD: h.repoDir, Title: "Collab Parent " + phaseTag,
	})
	e2eMust(t, err, "create parent session "+phaseTag)
	h.appRT.CallUI(ctx, func() {
		h.app.InsertSessionSummary(parentSess, 0)
		_, _ = h.app.EnsureSessionView(parentSess.ID)
	})

	verifySpawnSessionFlow(t, ctx, h, parentSess.ID, phaseTag)
	verifySideChatFlow(t, ctx, h, parentSess.ID, phaseTag)
	verifySubagentsFlow(t, ctx, h, parentSess.ID, phaseTag)
}

func TestPortabilityCollab(t *testing.T) {
	t.Setenv(pluginapi.EnvPluginLocale, "")
	ctx := context.Background()
	repoRoot := portabilityRepoRoot(t)

	bins := buildCollabTriadBinaries(t, repoRoot)

	policy, officialPriv := newOfficialPlumeTrustPolicy(t, collabTriadOfficialKeyID, []string{"plume.", "com.plumeai."})
	thirdPartyPriv := addThirdPartyTrustKey(t, &policy, collabTriadThirdPartyKeyID, []string{"plume.", "thirdparty."})

	h := newCollabTriadHarness(t, ctx, policy)
	h.registerBuiltinCollabTriad(t)
	e2eMust(t, h.rt.RefreshAndSync(ctx), "initial RefreshAndSync for builtin collab triad")

	triadIDs := []string{spawnsession.PluginID, sidechat.PluginID, subagents.PluginID}
	for _, pid := range triadIDs {
		assertCatalogPhaseReady(t, h.rt, pid, pluginhost.OriginBuiltin)
		if runningPID, running := h.rt.Host().RunningPID(pid); !running || runningPID != 0 {
			t.Fatalf("builtin %q must run in-process with pid=0, got running=%v pid=%d", pid, running, runningPID)
		}
	}
	if stats := h.rt.Host().Stats(); stats.RunningProcs != 0 {
		t.Fatalf("builtin v1.0.0 collab triad must spawn 0 external procs, got %+v", stats)
	}

	runCollabTriadFlows(t, ctx, h, "builtin-v1")

	installCollabTriadMarketPackages(t, h.pluginsDir, bins, "3.0.0", collabTriadThirdPartyKeyID, thirdPartyPriv)
	_, spoofManifest := spawnsession.NewServer(pluginapi.Identity{
		ID: collabTriadSpoofID, Version: "3.0.0", API: pluginapi.V2_14Range,
	})
	spoofManifest, spoofUI := attachPortableStubHTMLSlots(spoofManifest)
	installOfficialSignedPlumePlugin(t, h.pluginsDir, spoofManifest, bins.spawn.bytes, bins.spawn.sha, spoofUI, collabTriadThirdPartyKeyID, thirdPartyPriv)
	e2eMust(t, h.rt.RefreshAndSync(ctx), "RefreshAndSync after third-party v3.0.0 spoof")
	assertForgedBuiltinNamespaceRejected(t, h.rt, collabTriadSpoofID)
	for _, pid := range triadIDs {
		assertFallbackToBuiltinInProcess(t, h.rt, pid, "1.0.0")
		assertCatalogPhaseReady(t, h.rt, pid, pluginhost.OriginBuiltin)
	}
	if stats := h.rt.Host().Stats(); stats.RunningProcs != 0 {
		t.Fatalf("third-party v3.0.0 spoof must launch 0 external processes, got %+v", stats)
	}

	installCollabTriadMarketPackages(t, h.pluginsDir, bins, "2.0.0", collabTriadOfficialKeyID, officialPriv)
	e2eMust(t, h.rt.RefreshAndSync(ctx), "RefreshAndSync for official v2.0.0 supersede")

	pids := make(map[int]string, len(triadIDs))
	for _, pid := range triadIDs {
		extPID := assertOfficialMarketSupersedesBuiltin(t, h.rt, pid, "2.0.0")
		if extPID <= 0 || extPID == os.Getpid() {
			t.Fatalf("expected isolated external SandboxLauncher PID for %s, got %d (host=%d)", pid, extPID, os.Getpid())
		}
		if other, dup := pids[extPID]; dup {
			t.Fatalf("expected distinct sandbox subprocess PIDs for %s and %s, both=%d", pid, other, extPID)
		}
		pids[extPID] = pid
	}
	if stats := h.rt.Host().Stats(); stats.RunningProcs != 3 {
		t.Fatalf("expected 3 isolated sandbox RunningProcs for collab triad v2.0.0, got %+v", stats)
	}
	runCollabTriadFlows(t, ctx, h, "market-v2")

	for _, pid := range append(slices.Clone(triadIDs), collabTriadSpoofID) {
		e2eMust(t, os.RemoveAll(filepath.Join(h.pluginsDir, pid)), "uninstall market "+pid)
	}
	e2eMust(t, h.rt.RefreshAndSync(ctx), "RefreshAndSync after uninstalling market collab triad")

	for _, pid := range triadIDs {
		assertFallbackToBuiltinInProcess(t, h.rt, pid, "1.0.0")
		assertCatalogPhaseReady(t, h.rt, pid, pluginhost.OriginBuiltin)
		if entry, found := e2eFindEntry(h.rt, pid); !found || len(entry.Shadows) != 0 {
			t.Fatalf("expected %s Shadows cleared after uninstall, found=%v shadows=%v", pid, found, entry.Shadows)
		}
	}
	if stats := h.rt.Host().Stats(); stats.RunningProcs != 0 {
		t.Fatalf("expected 0 external RunningProcs after builtin fallback, got %+v", stats)
	}
	runCollabTriadFlows(t, ctx, h, "fallback-v1")
}
