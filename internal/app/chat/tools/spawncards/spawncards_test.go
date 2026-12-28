// spawncards_test.go 验证 spawncards 的匹配器、Offer 询问卡（480px、倒计时、分体菜单、modelpicker 联动、协调器排他）
// 与 spawn_session/hand_off_to_session 工具卡片（流式标题、420px 提案卡、启动/忽略、全部终态与响应式零违规）。
package spawncards

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/extensions/collabdata"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit/modelpicker"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/llm"
	"plume/internal/ui/tokens/theme"
)

func testPalette(dark, reduced bool) theme.Palette {
	p := theme.Compute(dark, theme.AccentBlue, 0.6)
	p.Reduced = reduced
	return p
}

func assertCleanReactive(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked signal reads: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("unexpected owned signal writes: %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected static effects: %v", se)
	}
}

func testModelOptions() []modelpicker.Option {
	return []modelpicker.Option{
		{
			ID:               "openai/gpt-5",
			ModelID:          "gpt-5",
			Name:             "GPT-5",
			Provider:         "OpenAI",
			SupportsThinking: true,
			ThinkingOptions: []llm.ThinkingOption{
				{ID: llm.ThinkingLow},
				{ID: llm.ThinkingMedium, IsDefault: true},
				{ID: llm.ThinkingHigh},
			},
		},
		{
			ID:               "openai/gpt-4o-mini",
			ModelID:          "gpt-4o-mini",
			Name:             "GPT-4o Mini",
			Provider:         "OpenAI",
			SupportsThinking: false,
		},
	}
}

func TestSpawnCardsMatchers(t *testing.T) {
	if !MatchToolCard(stateplugins.ToolCardReq{ToolName: ToolSpawnSession}, true) {
		t.Fatal("expected spawn_session matched when enabled")
	}
	if !MatchToolCard(stateplugins.ToolCardReq{ToolName: "plume.spawn-session/hand_off_to_session"}, true) {
		t.Fatal("expected qualified hand_off_to_session matched when enabled")
	}
	if MatchToolCard(stateplugins.ToolCardReq{ToolName: ToolSpawnSession}, false) {
		t.Fatal("expected spawn_session unmatched when disabled")
	}
	if MatchToolCard(stateplugins.ToolCardReq{ToolName: "bash"}, true) {
		t.Fatal("expected unrelated tool unmatched")
	}
	if !MatchOfferCard(stateplugins.RequestCardReq{Kind: string(statewf.RequestKindOffer)}, true) {
		t.Fatal("expected RequestKindOffer matched when enabled")
	}
	if MatchOfferCard(stateplugins.RequestCardReq{Kind: string(statewf.RequestKindOffer)}, false) {
		t.Fatal("expected offer unmatched when disabled")
	}
}

func TestOfferCardRenderExpiryAndDecisions(t *testing.T) {
	coord := NewOfferCoordinator()
	extraSig := ui.NewSignal(2)
	palSig := ui.NewSignal(testPalette(false, true))
	wtSupported := true

	var gotAction collabdata.SpawnOfferAction
	var gotDec collabdata.SpawnOfferDecision
	failOnce := true

	offer := collabdata.OfferView{
		OfferID:           "offer-ui-1",
		ProposalID:        "offer-ui-1",
		SessionID:         "sess-1",
		Title:             "Split analytics migration",
		UseWorktree:       false,
		WorktreeSupported: &wtSupported,
		Model:             "openai/gpt-5",
		ThinkingEffort:    "high",
		Status:            collabdata.ProposalPending,
	}

	var cardEl ui.Element
	var tt *ui.Tester
	tt = ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16)).Children(func() {
			ui.Column().Style(s.AlignSelf(s.Start)).Ref(&cardEl).Children(func() {
				BuildOffer(OfferCardSpec{
					RequestCardReq: stateplugins.RequestCardReq{
						WindowID:          "win-1",
						PaneID:            "primary",
						SessionID:         "sess-1",
						RequestID:         "offer-ui-1",
						Kind:              string(statewf.RequestKindOffer),
						Title:             offer.Title,
						ExtraCount:        extraSig.Get,
						ExpiresAt:         ui.Current().Now().Add(90 * time.Second),
						HostManagedMotion: true,
					},
					Offer:       offer,
					Coordinator: coord,
				}, Host{
					Models: testModelOptions,
					ThinkingContext: func(string) ([]string, []string) {
						return []string{"openai/gpt-5"}, []string{"medium"}
					},
					ResolveOffer: func(_, _ string, dec collabdata.SpawnOfferDecision, done func(error)) {
						if failOnce {
							failOnce = false
							done(errors.New("temporary failure"))
							return
						}
						gotAction = dec.Action
						gotDec = dec
						done(nil)
					},
				})
			})
		})
	}, 720, 480)
	tt.SetLocale("en")
	tt.Frame()
	tt.Frame()

	if !coord.IsHostedByOfferView("win-1", "primary", "sess-1", "offer-ui-1") {
		t.Fatal("expected OfferCoordinator claim registered on mount")
	}
	if !tt.HasText("Split analytics migration") || !tt.HasText("+2") {
		t.Fatal("expected offer title and +2 extra count rendered")
	}
	if cardEl.Bounds().W > offerCardMaxWidth+1 {
		t.Fatalf("expected offer card <= %vpx, got W=%v", offerCardMaxWidth, cardEl.Bounds().W)
	}

	// 切换工作树开关并点击开新会话：首次失败显示错误并允许重试，第二次成功结案。
	if err := tt.Click("Worktree"); err != nil {
		t.Fatalf("click Worktree toggle: %v", err)
	}
	tt.Frame()
	if err := tt.Click("New chat"); err != nil {
		t.Fatalf("click New chat (first): %v", err)
	}
	tt.Frame()
	if !tt.HasText("temporary failure") {
		t.Fatal("expected inline error rendered after failed decision")
	}
	if err := tt.Click("New chat"); err != nil {
		t.Fatalf("click New chat (retry): %v", err)
	}
	tt.Frame()
	if gotAction != collabdata.SpawnOfferAccept || gotDec.UseWorktree == nil || !*gotDec.UseWorktree || gotDec.Model != "openai/gpt-5" {
		t.Fatalf("unexpected accepted decision: action=%s dec=%+v", gotAction, gotDec)
	}
	if !coord.IsSettled("sess-1", "offer-ui-1") {
		t.Fatal("expected offer marked settled after successful decision")
	}
	assertCleanReactive(t, tt)
}

func TestOfferCardSplitMenuNeverAskAndExpiry(t *testing.T) {
	coord := NewOfferCoordinator()
	palSig := ui.NewSignal(testPalette(true, true))
	var gotAction collabdata.SpawnOfferAction

	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16)).Children(func() {
			BuildOffer(OfferCardSpec{
				RequestCardReq: stateplugins.RequestCardReq{
					SessionID: "sess-menu",
					RequestID: "offer-menu",
					ExpiresAt: ui.Current().Now().Add(5 * time.Second),
				},
				Offer: collabdata.OfferView{
					OfferID:   "offer-menu",
					SessionID: "sess-menu",
					Title:     "Extract telemetry",
					Status:    collabdata.ProposalPending,
				},
				Coordinator: coord,
			}, Host{
				ResolveOffer: func(_, _ string, dec collabdata.SpawnOfferDecision, done func(error)) {
					gotAction = dec.Action
					done(nil)
				},
			})
		})
	}, 720, 480)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	// 打开分体菜单并点击「以后不再问」。
	if err := tt.Click("更多选项"); err != nil {
		t.Fatalf("click 更多选项: %v", err)
	}
	tt.Frame()
	if err := tt.Click("以后不再问"); err != nil {
		t.Fatalf("click 以后不再问: %v", err)
	}
	tt.Frame()
	if gotAction != collabdata.SpawnOfferNeverAsk {
		t.Fatalf("expected OfferNeverAsk from split popover, got %q", gotAction)
	}
	assertCleanReactive(t, tt)

	// 超时自动失效测试。
	coordExp := NewOfferCoordinator()
	ttExp := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16)).Children(func() {
			BuildOffer(OfferCardSpec{
				RequestCardReq: stateplugins.RequestCardReq{
					SessionID:         "sess-exp",
					RequestID:         "offer-exp",
					ExpiresAt:         ui.Current().Now().Add(2 * time.Second),
					HostManagedMotion: true,
				},
				Offer: collabdata.OfferView{
					OfferID:   "offer-exp",
					SessionID: "sess-exp",
					Title:     "Expiring offer",
					Status:    collabdata.ProposalPending,
				},
				Coordinator: coordExp,
			}, Host{})
		})
	}, 720, 480)
	ttExp.SetLocale("en")
	ttExp.Frame()
	ttExp.Advance(3 * time.Second)
	ttExp.Frame()
	if !ttExp.HasText("Expired") || !coordExp.IsSettled("sess-exp", "offer-exp") {
		t.Fatal("expected offer expired and settled after countdown elapsed")
	}
	assertCleanReactive(t, ttExp)
}

func TestToolCardStreamingPendingAndStatuses(t *testing.T) {
	palSig := ui.NewSignal(testPalette(false, true))

	// 1. 流式参数增量标题提取（经 collabdata.ExtractStreamedPreview）。
	ttStream := ui.NewTester(func() {
		theme.Bind(palSig)
		BuildToolCard(ToolCardSpec{
			ToolCardReq: stateplugins.ToolCardReq{
				SessionID: "sess-1",
				CallID:    "call-stream",
				ToolName:  ToolSpawnSession,
				Partial:   `{"initiation":"own_initiative","title":"Audit token ref`,
				Done:      false,
				Pending:   true,
			},
		}, Host{})
	}, 640, 200)
	ttStream.SetLocale("en")
	ttStream.Frame()
	if !ttStream.HasText("Audit token ref") {
		t.Fatal("expected streamed title extracted via collabdata.ExtractStreamedPreview")
	}
	assertCleanReactive(t, ttStream)

	// 2. 待开启提案卡（<= 420px）、批准后切为已启动可点击过程行并触发 OpenSession。
	wtAllowed := true
	detRaw, _ := json.Marshal(collabdata.SpawnProposalView{
		ProposalID:        "prop-ui-1",
		CallID:            "prop-ui-1",
		OriginSessionID:   "sess-1",
		Initiation:        "own_initiative",
		Title:             "Build report pipeline",
		Summary:           "Runs independently and reports back.",
		UseWorktree:       false,
		WorktreeSupported: &wtAllowed,
		Model:             "openai/gpt-5",
		Status:            collabdata.ProposalPending,
	})
	var openedSID string
	var approvedOpts collabdata.SpawnProposalUpdate

	var pendEl ui.Element
	ttPend := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16)).Children(func() {
			ui.Column().Style(s.AlignSelf(s.Start)).Ref(&pendEl).Children(func() {
				BuildToolCard(ToolCardSpec{
					ToolCardReq: stateplugins.ToolCardReq{
						SessionID: "sess-1",
						CallID:    "prop-ui-1",
						ToolName:  ToolSpawnSession,
						Details:   detRaw,
						Done:      true,
					},
				}, Host{
					Models: testModelOptions,
					ApproveProposal: func(_, _ string, opts collabdata.SpawnProposalUpdate, done func(ApproveResult, error)) {
						approvedOpts = opts
						done(ApproveResult{SessionID: "sess-child-99"}, nil)
					},
					OpenSession: func(sid string) error {
						openedSID = sid
						return nil
					},
				})
			})
		})
	}, 640, 300)
	ttPend.SetLocale("en")
	ttPend.Frame()
	if pendEl.Bounds().W > 421 {
		t.Fatalf("expected pending card width <= 420px, got W=%v", pendEl.Bounds().W)
	}
	if err := ttPend.Click("Worktree"); err != nil {
		t.Fatalf("click Worktree: %v", err)
	}
	ttPend.Frame()
	if err := ttPend.Click("Start"); err != nil {
		t.Fatalf("click Start: %v", err)
	}
	ttPend.Frame()
	if approvedOpts.UseWorktree == nil || !*approvedOpts.UseWorktree {
		t.Fatalf("expected UseWorktree=true passed to ApproveProposal, got %+v", approvedOpts)
	}
	if err := ttPend.Click("Build report pipeline"); err != nil {
		t.Fatalf("click started row: %v", err)
	}
	ttPend.Frame()
	if openedSID != "sess-child-99" {
		t.Fatalf("expected OpenSession(sess-child-99), got %q", openedSID)
	}
	assertCleanReactive(t, ttPend)

	// 3. 移交卡片 hand_off_to_session + 终态过程行渲染。
	hoRaw, _ := json.Marshal(collabdata.SpawnProposalView{
		ProposalID:       "ho-1",
		Title:            "Finish schema backfill",
		OriginSessionID:  "sess-1",
		StartedSessionID: "sess-ho-1",
		Status:           collabdata.ProposalStarted,
		StartedStatus:    "running",
		IsHandOff:        true,
	})
	inhRaw, _ := json.Marshal(collabdata.SpawnProposalView{
		ProposalID:      "prop-inh",
		Title:           "Inherited suggestion",
		OriginSessionID: "sess-other",
		Status:          collabdata.ProposalPending,
	})
	ttMisc := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			BuildToolCard(ToolCardSpec{
				ToolCardReq: stateplugins.ToolCardReq{
					SessionID: "sess-1",
					CallID:    "ho-1",
					ToolName:  ToolHandOffToSession,
					Details:   hoRaw,
					Done:      true,
				},
			}, Host{})
			BuildToolCard(ToolCardSpec{
				ToolCardReq: stateplugins.ToolCardReq{
					SessionID: "sess-1",
					CallID:    "prop-inh",
					ToolName:  ToolSpawnSession,
					Details:   inhRaw,
					Done:      true,
				},
			}, Host{})
		})
	}, 640, 240)
	ttMisc.SetLocale("en")
	ttMisc.Frame()
	if !ttMisc.HasText("Finish schema backfill") || !ttMisc.HasText("Made in the original chat") {
		t.Fatal("expected hand-off row and inherited status row rendered")
	}
	assertCleanReactive(t, ttMisc)

	// 4. 移交卡片在流式挂载期间预读到相同权威快照后，订阅通知必须清除 streamingSig 并切到可点击行。
	var subFn func()
	var openedHandOff string
	liveHandOff := collabdata.SpawnProposalView{
		ProposalID:       "ho-live",
		CallID:           "ho-live",
		OriginSessionID:  "sess-1",
		Title:            "Migrate metrics store",
		StartedSessionID: "sess-ho-live",
		Status:           collabdata.ProposalStarted,
		StartedStatus:    "done",
		IsHandOff:        true,
	}
	ttHO := ui.NewTester(func() {
		theme.Bind(palSig)
		BuildToolCard(ToolCardSpec{
			ToolCardReq: stateplugins.ToolCardReq{
				SessionID: "sess-1",
				CallID:    "ho-live",
				ToolName:  ToolHandOffToSession,
				Done:      false,
				Pending:   true,
			},
		}, Host{
			ProposalView: func(_, pid string) (collabdata.SpawnProposalView, bool) {
				if pid == "ho-live" {
					return liveHandOff, true
				}
				return collabdata.SpawnProposalView{}, false
			},
			Subscribe: func(fn func()) func() {
				subFn = fn
				return func() { subFn = nil }
			},
			OpenSession: func(sid string) error {
				openedHandOff = sid
				return nil
			},
		})
	}, 640, 160)
	ttHO.SetLocale("en")
	ttHO.Frame()
	if subFn != nil {
		subFn()
	}
	ttHO.Frame()
	if err := ttHO.Click("Migrate metrics store"); err != nil {
		t.Fatalf("expected streaming hand-off card transitioned to clickable row: %v", err)
	}
	if openedHandOff != "sess-ho-live" {
		t.Fatalf("expected OpenSession(sess-ho-live), got %q", openedHandOff)
	}
	assertCleanReactive(t, ttHO)
}
