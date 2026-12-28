// spawnbar_integration_test.go 验证 spawnbar 通过 BuildOfferCard 挂载真实 spawncards.BuildOffer
// 与共享 *spawncards.OfferCoordinator 时的异步提交不卸载、报错保留现场与重试结案闭环。
package spawnbar_test

import (
	"errors"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/composer/spawnbar"
	"plume/internal/app/chat/tools/spawncards"
	"plume/internal/app/state/extensions/collabdata"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/core/llm"
	"plume/internal/ui/tokens/theme"
)

func TestSpawnBarWithRealOfferCardAsyncInFlightAndRetry(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.6)
	p.Reduced = true
	palSig := ui.NewSignal(p)

	coord := spawncards.NewOfferCoordinator()
	wtAllowed := true
	curOffer := collabdata.OfferView{
		OfferID:           "offer-async-1",
		ProposalID:        "offer-async-1",
		SessionID:         "sess-async",
		Title:             "Separate worker for billing",
		UseWorktree:       false,
		WorktreeSupported: &wtAllowed,
		Model:             "openai/gpt-5",
		ThinkingEffort:    "high",
		Status:            collabdata.ProposalPending,
	}

	var hostSubs []func()
	notifyHost := func() {
		for _, fn := range hostSubs {
			if fn != nil {
				fn()
			}
		}
	}
	subscribeHost := func(fn func()) func() {
		idx := len(hostSubs)
		hostSubs = append(hostSubs, fn)
		return func() { hostSubs[idx] = nil }
	}

	var pendingDone func(error)
	var decisions []collabdata.SpawnOfferDecision

	models := func() []modelpicker.Option {
		return []modelpicker.Option{
			{
				ID:               "openai/gpt-5",
				ModelID:          "gpt-5",
				Name:             "GPT-5",
				Provider:         "OpenAI",
				SupportsThinking: true,
				ThinkingOptions: []llm.ThinkingOption{
					{ID: llm.ThinkingMedium, IsDefault: true},
					{ID: llm.ThinkingHigh},
				},
			},
		}
	}

	// 先由审批请求卡占位，验证 spawnbar 严格退让；随后释放占位，验证 spawnbar 挂载真实 OfferCard。
	claimID := coord.RegisterClaim("win-1", "primary", "sess-async", "offer-async-1")

	var tt *ui.Tester
	tt = ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Column().Style(s.Width(s.Fill), s.Padding(12)).Children(func() {
			spawnbar.Build(spawnbar.Spec{
				ComposerAboveReq: stateplugins.ComposerAboveReq{
					WindowID:  "win-1",
					PaneID:    "primary",
					SessionID: "sess-async",
				},
			}, spawnbar.Host{
				PendingOffer: func(sid string) (collabdata.OfferView, bool) {
					if sid == "sess-async" && curOffer.ID() != "" {
						return curOffer, true
					}
					return collabdata.OfferView{}, false
				},
				Subscribe:            subscribeHost,
				IsHostedByOfferView:  coord.IsHostedByOfferView,
				IsOfferBusyOrSettled: coord.IsBusyOrSettled,
				MarkSettled:          coord.MarkSettled,
				SubscribeCoordinator: coord.Subscribe,
				BuildOfferCard: func(m spawnbar.OfferMount) {
					spawncards.BuildOffer(spawncards.OfferCardSpec{
						RequestCardReq: stateplugins.RequestCardReq{
							WindowID:  m.WindowID,
							PaneID:    m.PaneID,
							SessionID: m.SessionID,
							RequestID: m.Offer.ID(),
							Title:     m.Offer.Title,
							ExpiresAt: ui.Current().Now().Add(2 * time.Minute),
						},
						Offer:                m.Offer,
						Coordinator:          coord,
						SkipCoordinatorClaim: true,
						OnBusyChange:         m.OnBusyChange,
					}, spawncards.Host{
						PendingOffer: func(sid string) (collabdata.OfferView, bool) {
							if sid == "sess-async" && curOffer.ID() != "" {
								return curOffer, true
							}
							return collabdata.OfferView{}, false
						},
						Subscribe: subscribeHost,
						Models:    models,
						ResolveOffer: func(_, _ string, dec collabdata.SpawnOfferDecision, done func(error)) {
							decisions = append(decisions, dec)
							pendingDone = done
						},
					})
				},
			})
		})
	}, 720, 420)
	tt.SetLocale("en")
	tt.Frame()

	// 1. 主槽认领期间 spawnbar 保持 0px 隐藏。
	if tt.HasText("Separate worker for billing") {
		t.Fatal("spawnbar must stay hidden while OfferView holds claim")
	}

	// 2. 释放主槽认领后，spawnbar 挂载真实 OfferCard。
	coord.ReleaseClaim(claimID, nil)
	// 手动触发协调器订阅刷新并重绘。
	coord.FinishDecision("sess-async", "noop", false)
	tt.Frame()
	if !tt.HasText("Separate worker for billing") {
		t.Fatal("spawnbar should surface real OfferCard after OfferView releases claim")
	}

	// 3. 勾选 Worktree 并异步提交：在途期间绝不能卸载卡片！
	if err := tt.Click("Worktree"); err != nil {
		t.Fatalf("click Worktree: %v", err)
	}
	tt.Frame()
	if err := tt.Click("New chat"); err != nil {
		t.Fatalf("click New chat: %v", err)
	}
	tt.Frame()
	if pendingDone == nil {
		t.Fatal("expected async ResolveOffer callback captured")
	}
	if !tt.HasText("Separate worker for billing") {
		t.Fatal("spawnbar must NOT unmount delegated OfferCard while async ResolveOffer is in flight")
	}

	// 4. 异步报错：错误提示原地可见，且用户之前勾选的 Worktree/模型/思考档位未丢失。
	failCb := pendingDone
	pendingDone = nil
	failCb(errors.New("backend busy"))
	tt.Frame()
	if !tt.HasText("backend busy") || !tt.HasText("Separate worker for billing") {
		t.Fatal("expected inline error preserved in-place after async ResolveOffer failure")
	}

	// 5. 直接重试（不重新勾选 Worktree）：应沿用之前的 Worktree=true + GPT-5 + high，成功后干净卸载。
	if err := tt.Click("New chat"); err != nil {
		t.Fatalf("click retry New chat: %v", err)
	}
	tt.Frame()
	if len(decisions) != 2 {
		t.Fatalf("expected 2 ResolveOffer attempts, got %d", len(decisions))
	}
	retryDec := decisions[1]
	if retryDec.Action != collabdata.SpawnOfferAccept || retryDec.UseWorktree == nil || !*retryDec.UseWorktree ||
		retryDec.Model != "openai/gpt-5" || retryDec.ThinkingEffort != "high" {
		t.Fatalf("retry lost user selections after async error: %+v", retryDec)
	}

	okCb := pendingDone
	pendingDone = nil
	curOffer = collabdata.OfferView{}
	okCb(nil)
	notifyHost()
	tt.Frame()
	if tt.HasText("Separate worker for billing") || !coord.IsSettled("sess-async", "offer-async-1") {
		t.Fatal("expected OfferCard unmounted and marked settled after successful retry")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked reads: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("unexpected owned writes: %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected static effects: %v", se)
	}
}
