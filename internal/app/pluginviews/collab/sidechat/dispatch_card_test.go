// dispatch_card_test.go 验证 V10（BuildDispatch）的四种派单去向、派生目标筛选、
// 模型与思考档位透传、card.updated 按 TaskID 精确过滤（零 SummaryCard 依赖）、
// 重复点击忙碌保护、open_session 跳转与失败恢复。
package sidechat

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

func makeDispatchToolCtx(callID, taskID, title, inst string, peers []dispatchPeer) json.RawMessage {
	det := marshalJSON(map[string]any{
		"mode":        "card",
		"callId":      callID,
		"taskId":      taskID,
		"parentId":    "parent-1",
		"childId":     "side-1",
		"title":       title,
		"instruction": inst,
		"status":      "pending",
		"peers":       peers,
	})
	return marshalJSON(map[string]any{
		"paneId":    "pane-main",
		"sessionId": "side-1",
		"callId":    callID,
		"toolName":  "dispatch_task",
		"done":      true,
		"details":   det,
	})
}

func TestDispatchCardFourDestinationsPeersModelEffortAndOpenSessionJump(t *testing.T) {
	palSig := ui.NewSignal(testLightPalette())
	peers := []dispatchPeer{
		{ID: "peer-ok", Title: "派生会话A", CallIn: "side-1"},
		{ID: "peer-archived", Title: "已归档会话", Archived: true, CallIn: "side-1"},
		{ID: "peer-child", Title: "子会话", IsChild: true, CallIn: "side-1"},
		{ID: "peer-unrelated", Title: "无关兄弟会话", CallIn: "side-other"},
	}

	// 去向 1：交给主会话（enqueue）。
	h1 := newMockViewHarness()
	h1.callHandler = func(method string, _ json.RawMessage, done func(json.RawMessage, error)) {
		if method == rpcDispatchAction {
			done(marshalJSON(map[string]any{
				"ok": true, "action": "enqueue", "taskId": "tk-main", "status": "queued",
				"destination": "main", "targetSessionId": "parent-1",
			}), nil)
		}
	}
	v1 := h1.makeView(pluginsurface.View{
		SurfaceID:      "card-main",
		SessionID:      "side-1",
		OwnerSessionID: "parent-1",
		InitialContext: makeDispatchToolCtx("call-1", "tk-main", "任务一：改主会话", "给缓存加上界", peers),
	})
	tt1 := ui.NewTester(func() {
		theme.Bind(palSig)
		BuildDispatch(v1, Deps{})
	}, 460, 420)
	tt1.SetLocale("zh-Hans")
	tt1.Frame()

	// 仅保留本侧聊派生的未归档顶层会话，排除已归档、子会话与无关兄弟会话。
	if !tt1.HasText("交给「派生会话A」接着做") {
		t.Fatalf("应展示合资格派生会话，texts=%q", tt1.Texts())
	}
	if tt1.HasText("已归档会话") || tt1.HasText("子会话") || tt1.HasText("无关兄弟会话") {
		t.Fatalf("不得展示已归档/子会话/无关兄弟会话，texts=%q", tt1.Texts())
	}
	if err := tt1.Click("交给主会话"); err != nil {
		t.Fatalf("点击交给主会话失败: %v", err)
	}
	tt1.Frame()
	if !tt1.HasText("已交给主会话") {
		t.Fatalf("选择交给主会话后应收束为单行过程行，texts=%q", tt1.Texts())
	}
	if len(h1.calls) != 1 || h1.calls[0].Method != rpcDispatchAction || h1.calls[0].Args["action"] != "enqueue" {
		t.Fatalf("交给主会话 RPC 参数异常: %+v", h1.calls)
	}
	assertCleanReactive(t, tt1)

	// 去向 2：交给派生会话接着做（peer）+ open_main_session 跳转（绝不误调 sidechat.open_session）。
	h2 := newMockViewHarness()
	h2.callHandler = func(method string, _ json.RawMessage, done func(json.RawMessage, error)) {
		switch method {
		case rpcDispatchAction:
			done(marshalJSON(map[string]any{
				"ok": true, "action": "peer", "taskId": "tk-peer", "status": "sent",
				"destination": "existing", "targetSessionId": "peer-ok", "targetTitle": "派生会话A",
			}), nil)
		case rpcOpenMainSession:
			done(json.RawMessage(`{"ok":true}`), nil)
		}
	}
	v2 := h2.makeView(pluginsurface.View{
		SurfaceID:      "card-peer",
		SessionID:      "side-1",
		OwnerSessionID: "parent-1",
		InitialContext: makeDispatchToolCtx("call-2", "tk-peer", "任务二：继续派生", "补充单测", peers),
	})
	tt2 := ui.NewTester(func() {
		theme.Bind(palSig)
		BuildDispatch(v2, Deps{})
	}, 460, 420)
	tt2.SetLocale("zh-Hans")
	tt2.Frame()

	if err := tt2.Click("交给「派生会话A」接着做"); err != nil {
		t.Fatalf("点击派生会话去向失败: %v", err)
	}
	tt2.Frame()
	if !tt2.HasText("已交给「派生会话A」") {
		t.Fatalf("应展示已交给派生会话过程行，texts=%q", tt2.Texts())
	}
	if err := tt2.Click("打开目标会话: 派生会话A"); err != nil {
		t.Fatalf("点击过程行跳转失败: %v", err)
	}
	tt2.Frame()
	if len(h2.calls) != 2 || h2.calls[1].Method != rpcOpenMainSession || h2.calls[1].Args["sessionId"] != "peer-ok" {
		t.Fatalf("点击跳转应调用 sidechat.open_main_session(peer-ok)，got=%+v", h2.calls)
	}
	if len(h2.gestures) == 0 || h2.gestures[len(h2.gestures)-1] != "openSession:peer-ok" {
		t.Fatalf("点击跳转应申请 openSession:peer-ok 手势令牌，got=%v", h2.gestures)
	}
	assertCleanReactive(t, tt2)

	// 去向 3：开新会话（new）— 验证 ModelPickerOptions（Compact+OnBeforeOpen 互斥）+ 思考档位 + 做完送回开关 + 运行态无「运行中」字样 + 失败「没跑完」跳转。
	h3 := newMockViewHarness()
	h3.callHandler = func(method string, _ json.RawMessage, done func(json.RawMessage, error)) {
		switch method {
		case rpcDispatchAction:
			done(marshalJSON(map[string]any{
				"ok": true, "action": "new", "taskId": "tk-new", "status": "running",
				"destination": "new", "targetSessionId": "spawn-99", "targetTitle": "任务三：开新会话",
			}), nil)
		case rpcOpenMainSession:
			done(json.RawMessage(`{"ok":true}`), nil)
		}
	}
	var seenPickerOpts ModelPickerOptions
	popOpen3 := ui.NewSignal(false)
	var popAnchor3 ui.Element
	v3 := h3.makeView(pluginsurface.View{
		SurfaceID:      "card-new",
		PaneID:         "pane-left",
		SessionID:      "side-1",
		OwnerSessionID: "parent-1",
		InitialContext: makeDispatchToolCtx("call-3", "tk-new", "任务三：开新会话", "独立完成重构", nil),
	})
	tt3 := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Column().Style(s.Width(s.Fill), s.Padding(12)).Children(func() {
			BuildDispatch(v3, Deps{
				ModelPicker: func(opts ModelPickerOptions) {
					seenPickerOpts = opts
					lbl := "默认模型"
					if opts.Selected != "" {
						lbl = opts.Selected
					}
					primitive.ClickableBox(primitive.ClickableBoxSpec{
						Key:   opts.Key + "-btn",
						Label: func() string { return lbl },
						Tone:  primitive.ToneGhost,
						Ref:   &popAnchor3,
						OnClick: func() {
							next := !popOpen3.Peek()
							popOpen3.Set(next)
							if opts.OnOpenChange != nil {
								opts.OnOpenChange(next)
							}
						},
						Children: func(_ primitive.InteractiveState) {
							ui.Text(lbl).Style(s.FontSize(theme.FontControl))
						},
					})
					overlay.PopoverHost(popOpen3.Get, overlay.PopoverHostOptions{}, func() {
						overlay.Popover(overlay.PopoverSpec{
							Key:             opts.Key + "-pop",
							Anchor:          popAnchor3,
							Width:           272,
							NoFooterDivider: true,
							OnClose: func() {
								popOpen3.Set(false)
								if opts.OnOpenChange != nil {
									opts.OnOpenChange(false)
								}
							},
							Body: func(_ ui.Element) {
								overlay.MenuItem(overlay.MenuItemSpec{
									Key:   opts.Key + "-pick-gpt5",
									Title: func() string { return "gpt-5" },
									OnClick: func() {
										popOpen3.Set(false)
										if opts.OnOpenChange != nil {
											opts.OnOpenChange(false)
										}
										if opts.OnSelect != nil {
											opts.OnSelect("gpt-5")
										}
									},
								})
							},
							Footer: func() {
								ui.Dynamic(func() {
									var stops []overlay.EffortStop
									if opts.ThinkingOptions != nil {
										for _, to := range opts.ThinkingOptions() {
											id, tLbl := to.ID, to.Label
											stops = append(stops, overlay.EffortStop{
												ID:    id,
												Label: func() string { return tLbl },
												IsOff: strings.EqualFold(id, "off"),
											})
										}
									}
									overlay.BuildEffortFooter(overlay.EffortFooterSpec{
										Key:         opts.Key + "-eff",
										Title:       func() string { return "推理强度" },
										SliderLabel: func() string { return "调整推理强度" },
										Stops:       stops,
										CurrentIndex: func() int {
											cur := ""
											if opts.SelectedThinking != nil {
												cur = opts.SelectedThinking()
											}
											for i, st := range stops {
												if strings.EqualFold(st.ID, cur) {
													return i
												}
											}
											return 0
										},
										Reduced: func() bool { return true },
										OnSelect: func(_ int, id string) {
											if opts.OnSelectThinking != nil {
												opts.OnSelectThinking(id)
											}
										},
									})
								})
							},
						})
					})
				},
			})
		})
	}, 460, 460)
	tt3.SetLocale("zh-Hans")
	tt3.Frame()

	if seenPickerOpts.Key == "" || !seenPickerOpts.Compact || seenPickerOpts.ThinkingOptions == nil || seenPickerOpts.OnOpenChange == nil {
		t.Fatalf("开新会话行合体 ModelPickerOptions 须声明 Key/Compact=true/ThinkingOptions/OnOpenChange，got=%+v", seenPickerOpts)
	}
	// 打开合体模型与推理强度弹层，先在底部点阵滑杆选「高」，再选模型 gpt-5 收起弹层。
	if err := tt3.Click("默认模型"); err != nil {
		t.Fatalf("打开合体模型弹层失败: %v", err)
	}
	tt3.Frame()
	if !tt3.HasText("高") {
		t.Fatalf("合体模型弹层底部应展示推理强度刻度，texts=%q", tt3.Texts())
	}
	if err := tt3.Click("高"); err != nil {
		t.Fatalf("选择思考档位「高」失败: %v", err)
	}
	tt3.Frame()
	if err := tt3.Click("gpt-5"); err != nil {
		t.Fatalf("选择模型 gpt-5 失败: %v", err)
	}
	tt3.Frame()
	if !tt3.HasText("gpt-5") || tt3.HasExactText("高") {
		t.Fatalf("选择模型后应显示 gpt-5 且收起合体弹层，texts=%q", tt3.Texts())
	}
	// 切换做完送回开关（关 -> 再开，保持 true 透传）。
	if err := tt3.Click("做完送回"); err != nil {
		t.Fatalf("关闭做完送回失败: %v", err)
	}
	tt3.Frame()
	if err := tt3.Click("做完送回"); err != nil {
		t.Fatalf("重新开启做完送回失败: %v", err)
	}
	tt3.Frame()
	// 点击开新会话。
	if err := tt3.Click("开新会话"); err != nil {
		t.Fatalf("点击开新会话失败: %v", err)
	}
	tt3.Frame()

	var dispatchCalls3 []recordedRPC
	var overlayEvents3 []bool
	for _, call := range h3.calls {
		if call.Method == rpcHostOverlayState {
			if open, ok := call.Args["open"].(bool); ok {
				overlayEvents3 = append(overlayEvents3, open)
			}
			continue
		}
		dispatchCalls3 = append(dispatchCalls3, call)
	}
	if len(dispatchCalls3) != 1 {
		t.Fatalf("应发出 1 次派单 RPC，got=%+v", dispatchCalls3)
	}
	if len(overlayEvents3) < 2 || !overlayEvents3[0] || overlayEvents3[len(overlayEvents3)-1] {
		t.Fatalf("思考档位弹层开关应同步上报 host.overlay_state(true -> false)，got=%v", overlayEvents3)
	}
	args3 := dispatchCalls3[0].Args
	if args3["action"] != "new" || args3["model"] != "gpt-5" || args3["thinkingEffort"] != "high" || args3["reportBack"] != true {
		t.Fatalf("开新会话参数不符预期: %+v", args3)
	}
	if !tt3.HasText("新会话") || !tt3.HasText("任务三：开新会话") || tt3.HasText("运行中") {
		t.Fatalf("运行中过程行应使用流光而非冗余「运行中」字样，texts=%q", tt3.Texts())
	}

	// 推送 card.updated 失败态：展示「没跑完」且点击行仍可跳转目标会话查看失败原因。
	h3.emit(topicCardUpdated, map[string]any{
		"taskId": "tk-new", "status": "failed", "destination": "new",
		"targetSessionId": "spawn-99", "errorText": "network timeout",
	})
	tt3.Frame()
	if !tt3.HasText("没跑完") {
		t.Fatalf("失败态过程行应展示「没跑完」，texts=%q", tt3.Texts())
	}
	if err := tt3.Click("打开目标会话: 任务三：开新会话"); err != nil {
		t.Fatalf("点击失败过程行跳转失败: %v", err)
	}
	tt3.Frame()
	var openMainCall3 *recordedRPC
	for i := range h3.calls {
		if h3.calls[i].Method == rpcOpenMainSession {
			openMainCall3 = &h3.calls[i]
		}
	}
	if openMainCall3 == nil || openMainCall3.Args["sessionId"] != "spawn-99" {
		t.Fatalf("失败态跳转应调用 sidechat.open_main_session(spawn-99)，got=%+v", h3.calls)
	}
	if len(h3.gestures) == 0 || h3.gestures[len(h3.gestures)-1] != "openSession:spawn-99" {
		t.Fatalf("失败态跳转应申请 openSession:spawn-99 手势令牌，got=%v", h3.gestures)
	}
	assertCleanReactive(t, tt3)

	// 去向 4：在这里做（here）。
	h4 := newMockViewHarness()
	h4.callHandler = func(method string, _ json.RawMessage, done func(json.RawMessage, error)) {
		if method == rpcDispatchAction {
			done(marshalJSON(map[string]any{
				"ok": true, "action": "here", "taskId": "tk-here", "status": "running",
				"destination": "here", "targetSessionId": "side-1",
			}), nil)
		}
	}
	v4 := h4.makeView(pluginsurface.View{
		SurfaceID:      "card-here",
		SessionID:      "side-1",
		OwnerSessionID: "parent-1",
		InitialContext: makeDispatchToolCtx("call-4", "tk-here", "任务四：本地执行", "直接在本侧聊分析", nil),
	})
	tt4 := ui.NewTester(func() {
		theme.Bind(palSig)
		BuildDispatch(v4, Deps{})
	}, 460, 420)
	tt4.SetLocale("zh-Hans")
	tt4.Frame()

	if err := tt4.Click("在这里做"); err != nil {
		t.Fatalf("点击在这里做失败: %v", err)
	}
	tt4.Frame()
	if len(h4.calls) != 1 || h4.calls[0].Args["action"] != "here" {
		t.Fatalf("在这里做 RPC 参数异常: %+v", h4.calls)
	}
	if !tt4.HasText("在这里做") || tt4.HasText("交给主会话") {
		t.Fatalf("在这里做后应收束为单行过程行，texts=%q", tt4.Texts())
	}
	assertCleanReactive(t, tt4)
}

func TestDispatchCardCardUpdatedStrictTaskIDFilterAndNoSummaryCard(t *testing.T) {
	palSig := ui.NewSignal(testLightPalette())
	h := newMockViewHarness()
	v := h.makeView(pluginsurface.View{
		SurfaceID:      "card-filter",
		SessionID:      "side-1",
		OwnerSessionID: "parent-1",
		InitialContext: makeDispatchToolCtx("call-f", "tk-target", "目标任务", "仅响应匹配 TaskID", nil),
	})
	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		BuildDispatch(v, Deps{})
	}, 460, 420)
	tt.SetLocale("zh-Hans")
	tt.Frame()

	// 1. 错误主题（summary_card.updated）必须拒绝。
	h.emit("summary_card.updated", map[string]any{
		"taskId": "tk-target", "destination": "main", "status": "done",
	})
	tt.Frame()
	if !tt.HasText("交给主会话") {
		t.Fatalf("非 card.updated 主题不应改变卡片状态，texts=%q", tt.Texts())
	}

	// 2. 不匹配的 TaskID 必须拒绝。
	h.emit(topicCardUpdated, map[string]any{
		"taskId": "tk-other", "destination": "main", "status": "done",
	})
	tt.Frame()
	if !tt.HasText("交给主会话") {
		t.Fatalf("其他 TaskID 事件不应污染本卡片，texts=%q", tt.Texts())
	}

	// 3. 精确匹配的 TaskID（不含 SummaryCard）立即生效。
	h.emit(topicCardUpdated, map[string]any{
		"taskId": "tk-target", "destination": "main", "status": "done", "targetSessionId": "parent-1",
	})
	tt.Frame()
	if !tt.HasText("已交给主会话") || tt.HasExactText("交给主会话") {
		t.Fatalf("匹配 TaskID 的 card.updated 应立即收束卡片，texts=%q", tt.Texts())
	}
	assertCleanReactive(t, tt)
}

func TestDispatchCardBusyGuardAndFailureRecovery(t *testing.T) {
	palSig := ui.NewSignal(testLightPalette())
	h := newMockViewHarness()
	var pendingDone func(json.RawMessage, error)
	attempts := 0
	h.callHandler = func(method string, _ json.RawMessage, done func(json.RawMessage, error)) {
		if method == rpcDispatchAction {
			attempts++
			if attempts == 1 {
				pendingDone = done
				return
			}
			done(marshalJSON(map[string]any{
				"ok": true, "action": "enqueue", "taskId": "tk-busy", "status": "queued",
				"destination": "main", "targetSessionId": "parent-1",
			}), nil)
		}
	}

	v := h.makeView(pluginsurface.View{
		SurfaceID:      "card-busy",
		SessionID:      "side-1",
		OwnerSessionID: "parent-1",
		InitialContext: makeDispatchToolCtx("call-b", "tk-busy", "忙碌守卫任务", "防重复派单", nil),
	})
	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		BuildDispatch(v, Deps{})
	}, 460, 440)
	tt.SetLocale("zh-Hans")
	tt.Frame()

	// 首次点击进入 busy 态（绘制旋转 spinner），验证正常动效与减弱动效两帧渲染干净且重复点击被忽略。
	if err := tt.Click("交给主会话"); err != nil {
		t.Fatalf("首次点击交给主会话失败: %v", err)
	}
	tt.Frame()
	animPal := testLightPalette()
	animPal.Reduced = false
	palSig.Set(animPal)
	tt.Frame()
	palSig.Set(testLightPalette())
	tt.Frame()
	_ = tt.Click("在这里做")
	_ = tt.Click("开新会话")
	tt.Frame()
	if attempts != 1 {
		t.Fatalf("忙碌态重复点击必须忽略，期望 1 次 RPC，got=%d", attempts)
	}

	// 首次 RPC 失败：释放忙碌态、保持待选卡片可交互并展示错误提示与重试按钮。
	pendingDone(nil, errors.New("external engine removed"))
	tt.Frame()
	if !tt.HasText("external engine removed") || !tt.HasText("交给主会话") {
		t.Fatalf("派单失败后应保留交互并展示错误提示，texts=%q", tt.Texts())
	}

	// 点击重试：成功恢复并收束为过程行。
	if err := tt.Click("重试"); err != nil {
		t.Fatalf("点击失败重试按钮失败: %v", err)
	}
	tt.Frame()
	if attempts != 2 || !tt.HasText("已交给主会话") {
		t.Fatalf("重试成功后应收束过程行，attempts=%d texts=%q", attempts, tt.Texts())
	}
	assertCleanReactive(t, tt)
}
