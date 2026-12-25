// composer_view_test.go 验证 V08（BuildComposer）隐藏来源/关联会话与工作树横幅、
// 按 v.SessionID 严格隔离、回退态共用静默内联 OfferCard（含倒计时、分体菜单与 ModelPicker）以及与 V06 的排他决策。
package spawnsession

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

func TestComposerHidesLinkChildrenWorktreeAndIsolatesOffers(t *testing.T) {
	resetOfferCoordinator()
	t.Cleanup(resetOfferCoordinator)

	bus := &viewEventBus{}
	var calls []recordedRPC

	v := pluginsurface.View{
		PluginID:  "plume.spawn-session",
		SlotID:    "spawn-composer-above",
		SurfaceID: "session:sess-child:spawn-composer-above",
		SessionID: "sess-child",
		PaneID:    "primary",
		Subscribe: bus.subscribe,
		Call: func(method string, args json.RawMessage, done func(json.RawMessage, error)) {
			calls = append(calls, recordedRPC{method: method, args: args})
			done(json.RawMessage(`{"ok":true}`), nil)
		},
	}

	var hostEl ui.Element
	tt := ui.NewTester(func() {
		theme.Bind(ui.NewSignal(testPalette(false, true)))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12)).Children(func() {
			hostEl = ui.Column().Key("composer-host").Style(s.Width(s.Fill))
			hostEl.Children(func() { BuildComposer(v, Deps{}) })
		})
	}, 720, 300)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()

	// 1. 初始无状态应完全隐藏（0px）。
	if hostEl.Bounds().H > 0.5 || len(tt.Texts()) > 0 {
		t.Fatalf("空状态应隐藏不占位，h=%.1f texts=%q", hostEl.Bounds().H, tt.Texts())
	}

	// 2. 派生子会话收到 link + worktree 时，输入框上方不得渲染「来源会话 / 回到来源会话 / 工作树」横幅。
	bus.emit(topicComposerUpdated, map[string]any{
		"sessionId": "sess-child",
		"link": map[string]any{
			"childSessionId":  "sess-child",
			"originSessionId": "sess-origin",
			"proposalId":      "prop-link-1",
			"title":           "子任务",
		},
		"worktree": map[string]any{
			"sessionId":         "sess-child",
			"hasActiveWorktree": true,
			"branch":            "plume/wt-clean",
			"exists":            true,
			"dirty":             true,
		},
	})
	tt.Frame()
	if hostEl.Bounds().H > 0.5 || len(tt.Texts()) > 0 {
		t.Fatalf("子会话收到 link/worktree 时不应在输入框上方渲染任何横幅，h=%.1f texts=%q", hostEl.Bounds().H, tt.Texts())
	}

	// 3. 源会话收到运行中与已完成 children 时，输入框上方同样完全隐藏（0px）。
	parentBus := &viewEventBus{}
	var parentHost ui.Element
	parentTT := ui.NewTester(func() {
		theme.Bind(ui.NewSignal(testPalette(false, true)))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12)).Children(func() {
			parentHost = ui.Column().Key("parent-composer-host").Style(s.Width(s.Fill))
			parentHost.Children(func() {
				BuildComposer(pluginsurface.View{
					SessionID: "sess-origin",
					Subscribe: parentBus.subscribe,
				}, Deps{})
			})
		})
	}, 720, 240)
	defer parentTT.Close()
	parentTT.SetLocale("zh-Hans")
	parentTT.Frame()
	parentBus.emit(topicComposerUpdated, map[string]any{
		"sessionId": "sess-origin",
		"children": []map[string]any{
			{
				"childSessionId":  "sess-sub-active",
				"originSessionId": "sess-origin",
				"title":           "运行中子任务",
				"status":          "running",
			},
			{
				"childSessionId":  "sess-sub-1",
				"originSessionId": "sess-origin",
				"title":           "重构测试夹具",
				"status":          "done",
			},
		},
	})
	parentTT.Frame()
	if parentHost.Bounds().H > 0.5 || len(parentTT.Texts()) > 0 {
		t.Fatalf("源会话收到 children 时不应在输入框上方渲染关联会话条，h=%.1f texts=%q", parentHost.Bounds().H, parentTT.Texts())
	}

	// 4. 其他会话的 offer 载荷必须被严格隔离忽略；本会话 offer 收到空对象 {} 后立即隐藏。
	bus.emit(topicComposerUpdated, composerStatePayload{
		SessionID: "sess-other",
		Offer: &offerCardPayload{
			OfferID: "offer-other", SessionID: "sess-other",
			Title: "其他会话询问卡", Pending: boolPtr(true),
		},
	})
	tt.Frame()
	if hostEl.Bounds().H > 0.5 || tt.HasText("其他会话询问卡") {
		t.Fatalf("跨会话 offer 应被严格忽略，h=%.1f texts=%q", hostEl.Bounds().H, tt.Texts())
	}

	bus.emit(topicComposerUpdated, composerStatePayload{
		SessionID: "sess-child",
		Offer: &offerCardPayload{
			OfferID: "offer-self", SessionID: "sess-child",
			Title: "本会话询问卡", Pending: boolPtr(true),
		},
	})
	tt.Frame()
	if !tt.HasText("本会话询问卡") {
		t.Fatalf("本会话回退 offer 应正常展示，texts=%q", tt.Texts())
	}

	// 缺少顶层 sessionId 但 offer.sessionId 属于其他会话的迟到包不得清掉本会话的活跃 offer。
	bus.emit(topicComposerUpdated, composerStatePayload{
		Offer: &offerCardPayload{
			OfferID: "offer-foreign", SessionID: "sess-other",
			Title: "异会话无顶层 ID 询问卡", Pending: boolPtr(true),
		},
	})
	tt.Frame()
	if !tt.HasText("本会话询问卡") || tt.HasText("异会话无顶层 ID 询问卡") {
		t.Fatalf("异会话 offer 不得覆盖或清空本会话活跃 offer，texts=%q", tt.Texts())
	}

	bus.emit(topicComposerUpdated, map[string]any{})
	tt.Frame()
	if hostEl.Bounds().H > 0.5 || tt.HasText("本会话询问卡") {
		t.Fatalf("空对象 composer.updated 应清理并隐藏，h=%.1f texts=%q", hostEl.Bounds().H, tt.Texts())
	}

	assertNoDeprecatedRPCs(t, calls)
	assertCleanReactive(t, tt)
	assertCleanReactive(t, parentTT)
}

func TestComposerOfferFallbackCardCleanupAndV06Exclusivity(t *testing.T) {
	resetOfferCoordinator()
	t.Cleanup(resetOfferCoordinator)

	// 场景 A：V06 与 V08 同屏挂载同一 offer-excl-1 -> V08 必须抑制重复提示条且不渲染来源链接条；
	// V06 决策后即便 V06 卸载且收到迟到 composer.updated，V08 也绝不重新展示或重复决策同一请求。
	showV06 := ui.NewSignal(true)
	v06Bus := &viewEventBus{}
	v08Bus := &viewEventBus{}
	var v06Calls, v08Calls []recordedRPC

	v06 := pluginsurface.View{
		WindowID:          "win-main",
		PaneID:            "primary",
		SessionID:         "sess-excl",
		SurfaceID:         "offer-excl-1",
		HostManagedMotion: true,
		InitialContext:    marshalArgs(offerCardPayload{OfferID: "offer-excl-1", SessionID: "sess-excl", Title: "排他验证任务"}),
		Subscribe:         v06Bus.subscribe,
		Call: func(method string, args json.RawMessage, done func(json.RawMessage, error)) {
			v06Calls = append(v06Calls, recordedRPC{method: method, args: args})
			done(json.RawMessage(`{"ok":true}`), nil)
		},
	}
	v08 := pluginsurface.View{
		WindowID:  "win-main",
		PaneID:    "primary",
		SessionID: "sess-excl",
		SurfaceID: "session:sess-excl:spawn-composer-above",
		Subscribe: v08Bus.subscribe,
		Call: func(method string, args json.RawMessage, done func(json.RawMessage, error)) {
			v08Calls = append(v08Calls, recordedRPC{method: method, args: args})
			done(json.RawMessage(`{"ok":true}`), nil)
		},
	}

	tt := ui.NewTester(func() {
		theme.Bind(ui.NewSignal(testPalette(false, true)))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12), s.Gap(8)).Children(func() {
			ui.Show(showV06.Get, func() { BuildOffer(v06, Deps{}) })
			BuildComposer(v08, Deps{})
		})
	}, 720, 420)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()

	v08Bus.emit(topicComposerUpdated, map[string]any{
		"sessionId": "sess-excl",
		"offer":     offerCardPayload{OfferID: "offer-excl-1", SessionID: "sess-excl", Title: "排他验证任务", Pending: boolPtr(true)},
		"link":      map[string]any{"childSessionId": "sess-excl", "originSessionId": "sess-root"},
	})
	tt.Frame()
	if tt.HasText("回到来源会话") || tt.HasText("来源会话") {
		t.Fatalf("V08 不应再渲染来源会话链接条，texts=%q", tt.Texts())
	}
	openBtnCount := 0
	for _, txt := range tt.Texts() {
		if txt == "开新会话" {
			openBtnCount++
		}
	}
	if openBtnCount != 1 {
		t.Fatalf("V06 承载期间 V08 不得重复渲染同一 offer，期望「开新会话」出现 1 次，实际 %d 次 (%q)", openBtnCount, tt.Texts())
	}

	if err := tt.Click("开新会话"); err != nil {
		t.Fatalf("点击 V06 开新会话失败: %v", err)
	}
	tt.Frame()
	if len(v06Calls) != 1 || len(v08Calls) != 0 {
		t.Fatalf("仅 V06 应发起一次决策，got v06=%d v08=%d", len(v06Calls), len(v08Calls))
	}

	showV06.Set(false)
	tt.Frame()
	v08Bus.emit(topicComposerUpdated, composerStatePayload{
		SessionID: "sess-excl",
		Offer:     &offerCardPayload{OfferID: "offer-excl-1", SessionID: "sess-excl", Title: "排他验证任务", Pending: boolPtr(true)},
	})
	tt.Frame()
	if tt.HasText("排他验证任务") || tt.HasText("开新会话") {
		t.Fatalf("已被 V06 决策的 offer-excl-1 绝不可在 V08 复活，texts=%q", tt.Texts())
	}
	assertCleanReactive(t, tt)

	// 场景 B：无 V06 时 V08 回退态复用同一张 480px 静默内联 OfferCard（含倒计时、ModelPicker、分体「以后不再问」菜单、无多余 X 钮），
	// 操作带显式 offerId/proposalId/model，失败可重试，确认后立即清理；随后挂载 V06 亦不可重复决策。
	soloBus := &viewEventBus{}
	var soloCalls []recordedRPC
	var soloDone func(json.RawMessage, error)
	var testerNow time.Time
	soloTT := ui.NewTester(func() {
		theme.Bind(ui.NewSignal(testPalette(false, true)))
		testerNow = ui.Current().Now()
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12)).Children(func() {
			BuildComposer(pluginsurface.View{
				SessionID: "sess-solo",
				Subscribe: soloBus.subscribe,
				Call: func(method string, args json.RawMessage, done func(json.RawMessage, error)) {
					soloCalls = append(soloCalls, recordedRPC{method: method, args: args})
					soloDone = done
				},
			}, makeStubModelPicker("p/delta", "Model Delta"))
		})
	}, 720, 320)
	defer soloTT.Close()
	soloTT.SetLocale("zh-Hans")
	soloTT.Frame()

	soloBus.emit(topicComposerUpdated, composerStatePayload{
		SessionID: "sess-solo",
		Offer: &offerCardPayload{
			OfferID: "offer-solo-2", ProposalID: "prop-solo-2",
			SessionID: "sess-solo", Title: "回退态内联询问卡",
			ExpiresAt: testerNow.Add(15 * time.Second).UnixMilli(),
			Pending:   boolPtr(true),
		},
	})
	soloTT.Frame()
	for _, want := range []string{"要另开一个会话吗？", "回退态内联询问卡", "就在这里做", "开新会话"} {
		if !soloTT.HasText(want) {
			t.Fatalf("V08 回退态应复用静默 OfferCard 展示 %q，texts=%q", want, soloTT.Texts())
		}
	}
	if !strings.Contains(strings.Join(soloTT.Texts(), " "), "后失效") {
		t.Fatalf("V08 回退态 OfferCard 应展示倒计时，texts=%q", soloTT.Texts())
	}
	if err := soloTT.Click("忽略"); err == nil {
		t.Fatalf("V08 回退态 OfferCard 顶栏严禁出现多余「忽略」X 钮，texts=%q", soloTT.Texts())
	}
	if acc, ok := soloTT.AccessByRole(ui.RoleDialog, "要另开一个会话吗？"); !ok || acc.Bounds.W > offerCardMaxWidth+2 {
		t.Fatalf("V08 回退态 OfferCard 宽度应受限于 %.0fpx，ok=%v bounds=%+v", offerCardMaxWidth, ok, acc.Bounds)
	}

	// 验证分体菜单可展开「以后不再问」并按 Esc 关闭。
	if err := soloTT.Click("更多选项"); err != nil {
		t.Fatalf("V08 回退态展开「更多选项」失败: %v", err)
	}
	soloTT.Frame()
	if !soloTT.HasText("以后不再问") {
		t.Fatalf("V08 回退态展开分体菜单后应展示「以后不再问」，texts=%q", soloTT.Texts())
	}
	soloTT.Key(0, ui.KeyEscape)
	soloTT.Frame()

	// 选择模型 p/delta 并点击「开新会话」，在途连点防重。
	if err := soloTT.Click("选择模型"); err != nil {
		t.Fatalf("V08 回退态点击 ModelPicker 失败: %v", err)
	}
	soloTT.Frame()
	if err := soloTT.Click("Model Delta"); err != nil {
		t.Fatalf("V08 回退态选择 Model Delta 失败: %v", err)
	}
	soloTT.Frame()
	if err := soloTT.Click("开新会话"); err != nil {
		t.Fatalf("V08 回退态点击开新会话失败: %v", err)
	}
	soloTT.Frame()
	_ = soloTT.Click("开新会话")
	_ = soloTT.Click("就在这里做")
	soloTT.Frame()
	if len(soloCalls) != 1 || soloCalls[0].method != rpcOfferAccept {
		t.Fatalf("V08 忙碌期连点应仅发 1 次 %s，got=%+v", rpcOfferAccept, soloCalls)
	}
	var meta cardActionMeta
	_ = json.Unmarshal(soloCalls[0].args, &meta)
	if meta.OfferID != "offer-solo-2" || meta.ProposalID != "prop-solo-2" || meta.SessionID != "sess-solo" ||
		meta.Model == nil || *meta.Model != "p/delta" {
		t.Fatalf("V08 offer.accept 必须带显式 offerId/proposalId/sessionId/model，got=%+v", meta)
	}

	// 首次失败后重试点击「就在这里做」，成功后立即清理隐藏。
	soloDone(nil, errors.New("temporary rpc error"))
	soloTT.Frame()
	if !soloTT.HasText("temporary rpc error") {
		t.Fatalf("V08 RPC 失败应展示错误，texts=%q", soloTT.Texts())
	}
	if err := soloTT.Click("就在这里做"); err != nil {
		t.Fatalf("V08 点击「就在这里做」失败: %v", err)
	}
	soloTT.Frame()
	soloDone(json.RawMessage(`{"ok":true}`), nil)
	soloTT.Frame()
	if soloTT.HasText("回退态内联询问卡") || soloTT.HasText("开新会话") {
		t.Fatalf("V08 决策成功后应立即清理隐藏，texts=%q", soloTT.Texts())
	}
	if len(soloCalls) != 2 || soloCalls[1].method != rpcOfferDecline {
		t.Fatalf("期望第 2 次调用 %s，got=%+v", rpcOfferDecline, soloCalls)
	}

	// 反向排他验证：此时挂载针对已结算 offer-solo-2 的 V06，绝不可再发起重复决策。
	var dupV06Calls []recordedRPC
	dupTT := ui.NewTester(func() {
		theme.Bind(ui.NewSignal(testPalette(false, true)))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12)).Children(func() {
			BuildOffer(pluginsurface.View{
				SessionID:         "sess-solo",
				HostManagedMotion: true,
				InitialContext:    marshalArgs(offerCardPayload{OfferID: "offer-solo-2", SessionID: "sess-solo", Title: "已决策任务"}),
				Call: func(method string, args json.RawMessage, done func(json.RawMessage, error)) {
					dupV06Calls = append(dupV06Calls, recordedRPC{method: method, args: args})
					done(json.RawMessage(`{"ok":true}`), nil)
				},
			}, Deps{})
		})
	}, 640, 260)
	defer dupTT.Close()
	dupTT.SetLocale("zh-Hans")
	dupTT.Frame()
	_ = dupTT.Click("开新会话")
	dupTT.Frame()
	if len(dupV06Calls) != 0 {
		t.Fatalf("V08 已决策的 offer-solo-2 严禁在 V06 重复决策，got=%+v", dupV06Calls)
	}

	assertNoDeprecatedRPCs(t, v06Calls)
	assertNoDeprecatedRPCs(t, v08Calls)
	assertNoDeprecatedRPCs(t, soloCalls)
	assertCleanReactive(t, soloTT)
	assertCleanReactive(t, dupTT)
}
