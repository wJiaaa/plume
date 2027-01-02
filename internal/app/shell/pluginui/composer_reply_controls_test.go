package pluginui

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/app/shell/pluginui/htmlhost"
	"plume/internal/ui/engines/pluginsurface"
)

func TestComposerPlacementSplitReplyStaticWakeAndShortcut(t *testing.T) {
	baseRT := newFakeRuntime()
	rpcCh := make(chan pluginapi.UIRPCRequest, 4)
	baseRT.rpcFn = func(_ string, req pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
		rpcCh <- req
		return pluginapi.UIRPCResponse{Result: json.RawMessage(`{"ok":true}`)}, nil
	}
	mgr := htmlhost.NewManager(htmlhost.ManagerConfig{Runtime: baseRT})
	t.Cleanup(mgr.Close)

	var actionEvents []uischema.ActionEvent
	var actionSessions []string
	surfaces := pluginsurface.NewState(func(_, _, _, sid string, ev uischema.ActionEvent) error {
		actionSessions = append(actionSessions, sid)
		actionEvents = append(actionEvents, ev)
		return nil
	})
	surfaces.SetGestureIssuer(func(_, _, _, _, _ string) (string, error) { return "g-shortcut", nil })

	slots := []ExternalSlotEntry{
		{
			PluginID: "com.plumeai.screenshot", DisplayName: "截图", Generation: "g1",
			Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotComposerItem, ID: "capture", Title: "截屏", Icon: "camera"},
		},
		{
			PluginID: "com.plumeai.voice", DisplayName: "语音助手", Generation: "g1",
			Slot: pluginapi.UISlotDecl{
				Kind: pluginapi.UISlotComposerItem, ID: "voice-input", Title: "语音输入", Icon: "mic",
				Placement: "trailing", Shortcut: "Ctrl+M",
			},
		},
		{
			PluginID: "com.plumeai.voice", DisplayName: "语音助手", Generation: "g1",
			Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotReplyAction, ID: "voice-tts", Title: "朗读回复", Icon: "volume-2"},
		},
	}
	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager:   mgr,
		Surfaces:  surfaces,
		CatalogFn: func() []ExternalSlotEntry { return slots },
	})

	// 1. 休眠态下左右分流严格隔离：leading 仅含截屏，trailing 仅含语音输入
	ttLead := ui.NewTester(func() { adapter.BuildComposerItems("s1") }, 240, 60)
	defer ttLead.Close()
	ttLead.Frame()
	if _, ok := ttLead.Find("截屏"); !ok {
		t.Fatal("leading composer_item 应渲染未声明 placement 的「截屏」按钮")
	}
	if _, ok := ttLead.Find("语音输入"); ok {
		t.Fatal("trailing 按钮不得泄露到左侧 BuildComposerItems")
	}

	ttTrail := ui.NewTester(func() { adapter.BuildTrailingComposerItems("s1") }, 240, 60)
	defer ttTrail.Close()
	ttTrail.Frame()
	_, _, wantHint, _ := resolvePanelShortcut("Ctrl+M", "darwin")
	if wantHint == "" {
		wantHint = "Ctrl+M"
	}
	trailLabel := "语音输入 " + wantHint
	if _, ok := ttTrail.Find(trailLabel); !ok {
		if _, okAlt := ttTrail.Find("语音输入 Ctrl+M"); !okAlt {
			t.Fatalf("BuildTrailingComposerItems 应渲染带快捷键提示的静态按钮，期望 %q", trailLabel)
		}
	}
	if _, ok := ttTrail.Find("截屏"); ok {
		t.Fatal("leading 按钮不得泄露到右侧 BuildTrailingComposerItems")
	}

	// 2. 休眠态点击回复底栏静态小喇叭，应通过 slot.invoke 唤醒插件并携带目标消息 seq:5
	ttReply := ui.NewTester(func() { adapter.BuildReplyActionsForTarget("s1", "seq:5") }, 240, 60)
	defer ttReply.Close()
	ttReply.Frame()
	if err := ttReply.Click("朗读回复"); err != nil {
		t.Fatalf("休眠态回复底栏应展示静态「朗读回复」按钮: %v", err)
	}
	select {
	case req := <-rpcCh:
		if req.Method != "slot.invoke" {
			t.Fatalf("期望 slot.invoke，got=%q", req.Method)
		}
		var args struct {
			SlotKind string         `json:"slotKind"`
			Payload  map[string]any `json:"payload"`
		}
		if err := json.Unmarshal(req.Args, &args); err != nil {
			t.Fatalf("decode slot.invoke args: %v", err)
		}
		if args.SlotKind != string(pluginapi.UISlotReplyAction) || args.Payload["target"] != "seq:5" {
			t.Fatalf("休眠态回复按钮点击未正确透传 target: %+v", args)
		}
	case <-time.After(time.Second):
		t.Fatal("点击休眠态回复按钮超时未触发 slot.invoke")
	}

	// 3. 快捷键列表解析出 Ctrl+M；在线态触发快捷键经真实手势提交 ActionEvent
	specs := adapter.ComposerShortcutSpecs()
	if len(specs) != 1 || specs[0].PluginID != "com.plumeai.voice" || specs[0].ShortcutKey != ui.KeyM || specs[0].ShortcutMods != ui.Ctrl {
		t.Fatalf("ComposerShortcutSpecs 解析结果不符: %+v", specs)
	}
	surfaces.SetSurfaces([]pluginsurface.Surface{{
		Owner: "com.plumeai.voice", Generation: "g1", SurfaceID: "composer:voice", Revision: 1,
		Document: uischema.Document{
			SchemaVersion: uischema.SchemaVersion,
			ID:            "voice-input",
			Slot:          uischema.SlotComposerItem,
			Icon:          "mic",
			Tooltip:       "语音输入 ⌃M",
			ComposerControl: &uischema.ComposerControlSpec{
				Placement: uischema.ComposerPlacementTrailing,
				Mode:      uischema.ComposerModeIcon,
				Shortcut:  "Ctrl+M",
			},
		},
	}})
	if !adapter.TriggerComposerItemShortcut("com.plumeai.voice", "voice-input", "s1") {
		t.Fatal("在线态 TriggerComposerItemShortcut 应返回 true")
	}
	if len(actionEvents) != 1 || actionEvents[0].ActionID != "voice-input" || actionEvents[0].GestureToken != "g-shortcut" {
		t.Fatalf("快捷键触发在线 composer_item 动作异常: %+v", actionEvents)
	}
	if len(actionSessions) != 1 || actionSessions[0] != "s1" {
		t.Fatalf("快捷键触发全局 composer_item 应透传当前会话 s1，got=%v", actionSessions)
	}
}

func TestReplySpeechPureContractAndStopGuard(t *testing.T) {
	baseRT := newFakeRuntime()
	rpcCh := make(chan pluginapi.UIRPCRequest, 4)
	baseRT.rpcFn = func(_ string, req pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
		rpcCh <- req
		return pluginapi.UIRPCResponse{Result: json.RawMessage(`{"ok":true}`)}, nil
	}
	mgr := htmlhost.NewManager(htmlhost.ManagerConfig{Runtime: baseRT})
	t.Cleanup(mgr.Close)

	surfaces := pluginsurface.NewState(nil)
	var slots []ExternalSlotEntry
	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager:   mgr,
		Surfaces:  surfaces,
		CatalogFn: func() []ExternalSlotEntry { return slots },
	})

	// 1. 仅有非音频 reply_action（如翻译插件 HasAudioIO=false）时，不得误判为具备发音能力。
	slots = []ExternalSlotEntry{
		{
			PluginID: "com.example.translate", DisplayName: "翻译", Generation: "g1", HasAudioIO: false,
			Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotReplyAction, ID: "translate-reply", Title: "翻译回复", Icon: "globe"},
		},
	}
	if adapter.HasReplySpeech() {
		t.Fatal("未声明 audio.io 能力的 reply_action 插件不应启用单词卡发音能力")
	}
	if adapter.SpeakReplyText("s1", "fc:abc:0:w", "undermine", "word") {
		t.Fatal("无音频能力插件时 SpeakReplyText 应返回 false")
	}

	// 2. 启用同时声明 reply_action 与 audio.io 的外置语音插件（任意插件 ID 均可，零硬编码）。
	slots = append(slots, ExternalSlotEntry{
		PluginID: "com.vendor.speech", DisplayName: "Speech", Generation: "g2", HasAudioIO: true,
		Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotReplyAction, ID: "speak-slot", Title: "朗读", Icon: "volume-2"},
	})
	if !adapter.HasReplySpeech() {
		t.Fatal("已启用且声明 reply_action + audio.io 的插件应启用发音能力")
	}
	if !adapter.SpeakReplyText("s1", "fc:abc:0:w", "undermine", "word") {
		t.Fatal("SpeakReplyText 应成功派发 slot.invoke")
	}
	select {
	case req := <-rpcCh:
		var args struct {
			SlotID   string         `json:"slotId"`
			SlotKind string         `json:"slotKind"`
			ActionID string         `json:"actionId"`
			Payload  map[string]any `json:"payload"`
		}
		if err := json.Unmarshal(req.Args, &args); err != nil {
			t.Fatalf("decode speak_text args: %v", err)
		}
		if args.SlotID != "speak-slot" || args.SlotKind != string(pluginapi.UISlotReplyAction) ||
			args.ActionID != "speak_text" || args.Payload["target"] != "fc:abc:0:w" ||
			args.Payload["text"] != "undermine" || args.Payload["kind"] != "word" {
			t.Fatalf("speak_text 契约载荷异常: %+v", args)
		}
	case <-time.After(time.Second):
		t.Fatal("等待 speak_text slot.invoke 超时")
	}

	// 3. 活跃态追踪：播放态返回 ActiveTarget，暂停态（KeepVisibleWhenActive=false）返回空串。
	surfaces.SetSurfaces([]pluginsurface.Surface{{
		Owner: "com.vendor.speech", Generation: "g2", SurfaceID: "speak-slot", Revision: 1,
		Document: uischema.Document{
			SchemaVersion: uischema.SchemaVersion,
			ID:            "speak-slot",
			Slot:          uischema.SlotReplyAction,
			Icon:          "volume-2",
			ReplyAction: &uischema.ReplyActionSpec{
				ActiveTarget:          "fc:abc:0:w",
				ActiveIcon:            "pause-outline",
				KeepVisibleWhenActive: true,
			},
		},
	}})
	if got := adapter.ActiveReplySpeechTarget("s1"); got != "fc:abc:0:w" {
		t.Fatalf("播放态应返回 fc:abc:0:w，got=%q", got)
	}

	// 4. 停止守卫：不匹配前缀（例如切另一张卡或正在播其他回复）绝不误发 stop_speak；命中前缀时精确发出。
	if adapter.StopReplySpeech("s1", "", "fc:other:") {
		t.Fatal("不匹配活跃前缀时 StopReplySpeech 不应发送停止")
	}
	if !adapter.StopReplySpeech("s1", "", "fc:abc:") {
		t.Fatal("命中活跃前缀时 StopReplySpeech 应发送 stop_speak")
	}
	select {
	case req := <-rpcCh:
		var args struct {
			ActionID string         `json:"actionId"`
			Payload  map[string]any `json:"payload"`
		}
		if err := json.Unmarshal(req.Args, &args); err != nil {
			t.Fatalf("decode stop_speak args: %v", err)
		}
		if args.ActionID != "stop_speak" || args.Payload["targetPrefix"] != "fc:abc:" {
			t.Fatalf("stop_speak 契约载荷异常: %+v", args)
		}
	case <-time.After(time.Second):
		t.Fatal("等待 stop_speak slot.invoke 超时")
	}

	// 5. 暂停态不应被视为正在播放，且此时 StopReplySpeech 不唤醒休眠插件。
	surfaces.SetSurfaces([]pluginsurface.Surface{{
		Owner: "com.vendor.speech", Generation: "g2", SurfaceID: "speak-slot", Revision: 2,
		Document: uischema.Document{
			SchemaVersion: uischema.SchemaVersion,
			ID:            "speak-slot",
			Slot:          uischema.SlotReplyAction,
			Icon:          "volume-2",
			ReplyAction: &uischema.ReplyActionSpec{
				ActiveTarget:          "seq:5",
				ActiveIcon:            "volume-2",
				KeepVisibleWhenActive: false,
			},
		},
	}})
	if got := adapter.ActiveReplySpeechTarget("s1"); got != "" {
		t.Fatalf("暂停态不应返回播放中目标，got=%q", got)
	}
}
