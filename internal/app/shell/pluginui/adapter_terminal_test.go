// adapter_terminal_test.go 验证 ExternalUIAdapter 的 terminal_opener/terminal_runner RPC 路由、错误透传、未接管回退及多张 conversation_card 渲染。
package pluginui

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/ui/tokens/theme"
)

func TestExternalUIAdapterTerminalOpenerAndRunnerRPC(t *testing.T) {
	mgr, rt, _ := newTestHarness(t)

	var calls []pluginapi.UIRPCRequest
	var openResp json.RawMessage = json.RawMessage(`{"handled":true}`)
	var runResp json.RawMessage = json.RawMessage(`{"handled":true}`)
	var rpcErr error

	rt.rpcFn = func(_ string, req pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
		calls = append(calls, req)
		if rpcErr != nil {
			return pluginapi.UIRPCResponse{}, rpcErr
		}
		if req.Method == "terminal.open" {
			return pluginapi.UIRPCResponse{Result: openResp}, nil
		}
		if req.Method == "terminal.run" {
			return pluginapi.UIRPCResponse{Result: runResp}, nil
		}
		return pluginapi.UIRPCResponse{}, nil
	}

	slots := []ExternalSlotEntry{
		{PluginID: "com.acme.term", DisplayName: "Acme Term", Generation: "g1", Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotTerminalOpener, ID: "open-iterm"}},
		{PluginID: "com.acme.term", DisplayName: "Acme Term", Generation: "g1", Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotTerminalRunner, ID: "run-iterm"}},
		{PluginID: "com.acme.cards", DisplayName: "Cards", Generation: "g1", Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotConversationCard, ID: "c1", Entry: "ui/card.html"}},
	}
	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager:   mgr,
		CatalogFn: func() []ExternalSlotEntry { return slots },
	})

	// 1. terminal.open 成功接管并透传 sessionId/cwd/title。
	if handled, err := adapter.OpenTerminal(stateplugins.TerminalOpenReq{SessionID: "s1", CWD: "/work", Title: "Shell"}); !handled || err != nil {
		t.Fatalf("expected OpenTerminal handled=true err=nil, got handled=%v err=%v", handled, err)
	}
	if len(calls) != 1 || calls[0].Method != "terminal.open" || calls[0].SurfaceID != "open-iterm" {
		t.Fatalf("unexpected terminal.open RPC call: %+v", calls)
	}
	var openArgs map[string]string
	if err := json.Unmarshal(calls[0].Args, &openArgs); err != nil || openArgs["cwd"] != "/work" || openArgs["sessionId"] != "s1" {
		t.Fatalf("unexpected terminal.open args: %s err=%v", string(calls[0].Args), err)
	}

	// 2. terminal.run 接管并透传 command。
	if handled, err := adapter.RunInTerminal(stateplugins.TerminalRunReq{SessionID: "s1", CWD: "/work", Command: "go test ./..."}); !handled || err != nil {
		t.Fatalf("expected RunInTerminal handled=true err=nil, got handled=%v err=%v", handled, err)
	}
	var runArgs map[string]string
	if err := json.Unmarshal(calls[1].Args, &runArgs); err != nil || runArgs["command"] != "go test ./..." {
		t.Fatalf("unexpected terminal.run args: %s err=%v", string(calls[1].Args), err)
	}

	// 3. handled=true 且携带 error 时返回 (true, err) 以提示 Toast 而不再重复打开内置终端。
	runResp = json.RawMessage(`{"handled":true,"error":"tmux session missing"}`)
	if handled, err := adapter.RunInTerminal(stateplugins.TerminalRunReq{SessionID: "s1", Command: "ls"}); !handled || err == nil || err.Error() != "tmux session missing" {
		t.Fatalf("expected handled error returned, got handled=%v err=%v", handled, err)
	}

	// 4. handled=false 或 RPC 错误时返回 (false, nil) 回退内置终端。
	openResp = json.RawMessage(`{"handled":false}`)
	if handled, err := adapter.OpenTerminal(stateplugins.TerminalOpenReq{SessionID: "s1"}); handled || err != nil {
		t.Fatalf("expected handled=false fallback, got handled=%v err=%v", handled, err)
	}
	rpcErr = errors.New("rpc timeout")
	if handled, err := adapter.RunInTerminal(stateplugins.TerminalRunReq{SessionID: "s1", Command: "ls"}); handled || err != nil {
		t.Fatalf("expected RPC error fallback to built-in terminal, got handled=%v err=%v", handled, err)
	}

	// 5. HasConversationCards & BuildConversationCards 失败回退。
	if !adapter.HasConversationCards("s1") {
		t.Fatal("expected HasConversationCards true")
	}
	fbCalled := false
	if adapter.BuildConversationCards(nil, theme.Palette{}, stateplugins.ConversationCardReq{SessionID: "s1", BuildFallback: func() { fbCalled = true }}) {
		t.Fatal("expected BuildConversationCards false when ui.Context is nil")
	}
	if !fbCalled {
		t.Fatal("expected BuildConversationCards to call BuildFallback when unable to render")
	}
}

func TestExternalUIAdapterTerminalLatestEnabledWinsAndFallback(t *testing.T) {
	mgr, rt, _ := newTestHarness(t)
	var calledPlugins []string
	rt.rpcFn = func(pluginID string, _ pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
		calledPlugins = append(calledPlugins, pluginID)
		return pluginapi.UIRPCResponse{Result: json.RawMessage(`{"handled":true}`)}, nil
	}

	slots := []ExternalSlotEntry{
		{PluginID: "com.alpha.term", DisplayName: "Alpha", Generation: "g1", EnabledOrder: 1, Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotTerminalOpener, ID: "open"}},
		{PluginID: "com.zeta.term", DisplayName: "Zeta", Generation: "g1", EnabledOrder: 2, Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotTerminalOpener, ID: "open"}},
	}
	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager:   mgr,
		CatalogFn: func() []ExternalSlotEntry { return slots },
	})

	if handled, err := adapter.OpenTerminal(stateplugins.TerminalOpenReq{SessionID: "s1"}); !handled || err != nil {
		t.Fatalf("expected OpenTerminal handled, got handled=%v err=%v", handled, err)
	}
	if len(calledPlugins) != 1 || calledPlugins[0] != "com.zeta.term" {
		t.Fatalf("expected latest-enabled plugin com.zeta.term to win over alphabetically earlier com.alpha.term, got %v", calledPlugins)
	}

	// 停用/移除后注册插件后，自动回落到先前注册的插件。
	calledPlugins = nil
	slots = slots[:1]
	adapter.InvalidateCatalogCache()
	if handled, err := adapter.OpenTerminal(stateplugins.TerminalOpenReq{SessionID: "s1"}); !handled || err != nil {
		t.Fatalf("expected fallback OpenTerminal handled, got handled=%v err=%v", handled, err)
	}
	if len(calledPlugins) != 1 || calledPlugins[0] != "com.alpha.term" {
		t.Fatalf("expected fallback to com.alpha.term after disabling com.zeta.term, got %v", calledPlugins)
	}
}

func TestExternalUIAdapterCleanupRequestCardAndDocumentViewer(t *testing.T) {
	mgr, _, _ := newTestHarness(t)
	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{Manager: mgr})

	reqSID := "ext:com.acme.req:card:req-42"
	docSID := "ext:com.acme.doc:viewer:tab-7"
	if _, err := mgr.EnsureMounted(nil, SurfaceDescriptor{
		PluginID: "com.acme.req", Generation: "g1", SurfaceID: reqSID, SlotID: "card", Slot: uischema.SlotRequestCard, Entry: "ui/index.html",
	}); err != nil {
		t.Fatalf("mount request_card failed: %v", err)
	}
	if _, err := mgr.EnsureMounted(nil, SurfaceDescriptor{
		PluginID: "com.acme.doc", Generation: "g1", SurfaceID: docSID, SlotID: "viewer", Slot: uischema.SlotDocumentViewer, Entry: "ui/index.html", DocumentPath: "/tmp/a.csv",
	}); err != nil {
		t.Fatalf("mount document_viewer failed: %v", err)
	}

	adapter.CleanupRequestCard("req-42")
	if _, ok := mgr.Instance(reqSID); ok {
		t.Fatalf("expected request_card %q unmounted by CleanupRequestCard", reqSID)
	}
	if _, ok := mgr.Instance(docSID); !ok {
		t.Fatalf("CleanupRequestCard must not unmount unrelated document_viewer %q", docSID)
	}

	adapter.CleanupDocumentViewer("tab-7")
	if _, ok := mgr.Instance(docSID); ok {
		t.Fatalf("expected document_viewer %q unmounted by CleanupDocumentViewer", docSID)
	}
}
