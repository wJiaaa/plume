// native_and_peer_test.go 验证视图槽位呈现形态校验、I21 外置空入口拒载、start_pane_item 槽位与 sessions.peer 能力契约的正反例及编解码往返。
package pluginapi

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/internal/strictjson"
)

func TestUISlotPresentationAndExternalEntryValidation(t *testing.T) {
	if !ValidUISlotPresentation(PresentationHTML) || !ValidUISlotPresentation(PresentationTSX) {
		t.Fatal("expected html and tsx presentation valid")
	}
	for _, bad := range []UISlotPresentation{"", "declarative", "host_native", "native", "webview"} {
		if ValidUISlotPresentation(bad) {
			t.Fatalf("expected presentation %q invalid", bad)
		}
	}

	if !ValidUISlotKind(UISlotStartPaneItem) {
		t.Fatal("expected UISlotStartPaneItem valid")
	}
	if IsMountableViewSlot(UISlotStartPaneItem) || IsMountableViewSlot(UISlotComposerItem) || IsMountableViewSlot(UISlotPageSidebar) || IsMountableViewSlot(UISlotPageHeader) {
		t.Fatal("light slots must not be treated as mountable view slots")
	}

	// 1. 合法隔离 HTML 槽位 + 合法 TSX 槽位（含 modal）+ 合法轻槽位 + CapSessionPeer 往返解析。
	m := baseManifestForSlotTest([]UISlotDecl{
		{
			Kind:         UISlotPanel,
			ID:           "html-panel",
			Title:        "HTML",
			Presentation: PresentationHTML,
			Entry:        "ui/panel.html",
		},
		{
			Kind:  UISlotPage,
			ID:    "html-page",
			Title: "Page",
			Entry: "ui/panel.html",
		},
		{
			Kind:  UISlotStartPaneItem,
			ID:    "start-summary",
			Title: "Summary",
			Icon:  "file-text",
		},
		{
			Kind:  UISlotNativeSettings,
			ID:    "prefs",
			Title: "Preferences",
		},
		{
			Kind:         UISlotPanel,
			ID:           "tsx-panel",
			Title:        "TSX Panel",
			Presentation: PresentationTSX,
			Entry:        "ui/Panel.tsx",
		},
		{
			Kind:         UISlotSettings,
			ID:           "tsx-settings",
			Title:        "TSX Settings",
			Presentation: PresentationTSX,
			Entry:        "ui/Settings.tsx",
		},
		{
			Kind:         UISlotModal,
			ID:           "tsx-modal",
			Title:        "TSX Modal",
			Presentation: PresentationTSX,
			Entry:        "ui/StudioModal.tsx",
		},
	})
	m.UIAssets = []AssetDigest{
		{Path: "ui/panel.html", SHA256: strings.Repeat("b", 64)},
		{Path: "ui/Panel.tsx", SHA256: strings.Repeat("c", 64)},
		{Path: "ui/Settings.tsx", SHA256: strings.Repeat("d", 64)},
		{Path: "ui/StudioModal.tsx", SHA256: strings.Repeat("e", 64)},
	}
	m.Capabilities = []CapabilityGrant{{Name: CapSessionPeer, Reason: "peer coordination"}}

	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	parsed, err := ParseManifest(raw)
	if err != nil {
		t.Fatalf("ParseManifest valid html + tsx + start_pane_item failed: %v", err)
	}
	if len(parsed.UISlots) != 7 {
		t.Fatalf("expected 7 slots, got %d", len(parsed.UISlots))
	}
	if parsed.UISlots[4].Presentation != PresentationTSX || parsed.UISlots[4].Entry != "ui/Panel.tsx" {
		t.Fatalf("unexpected parsed tsx slot: %+v", parsed.UISlots[4])
	}
	if parsed.UISlots[6].Kind != UISlotModal || parsed.UISlots[6].Presentation != PresentationTSX || parsed.UISlots[6].Entry != "ui/StudioModal.tsx" {
		t.Fatalf("unexpected parsed tsx modal slot: %+v", parsed.UISlots[6])
	}
	if parsed.UISlots[0].Presentation != PresentationHTML || parsed.UISlots[0].Entry != "ui/panel.html" {
		t.Fatalf("unexpected parsed html slot: %+v", parsed.UISlots[0])
	}
	if parsed.UISlots[2].Kind != UISlotStartPaneItem {
		t.Fatalf("unexpected start_pane_item slot: %+v", parsed.UISlots[2])
	}

	// 2. 外置反例矩阵：拒绝废弃 presentation（含 declarative）、无 Entry 的第一层可挂载槽位、非 TSX 外置 modal 及轻槽位非法组合。
	badSlotCases := []struct {
		name string
		slot UISlotDecl
	}{
		{
			name: "retired host_native presentation",
			slot: UISlotDecl{Kind: UISlotPanel, ID: "s1", Presentation: UISlotPresentation("host_native")},
		},
		{
			name: "retired declarative presentation on panel",
			slot: UISlotDecl{Kind: UISlotPanel, ID: "s1", Presentation: UISlotPresentation("declarative")},
		},
		{
			name: "retired declarative presentation with html entry",
			slot: UISlotDecl{Kind: UISlotPanel, ID: "s1", Presentation: UISlotPresentation("declarative"), Entry: "ui/panel.html"},
		},
		{
			name: "invalid presentation value",
			slot: UISlotDecl{Kind: UISlotPanel, ID: "s1", Presentation: "canvas", Entry: "ui/panel.html"},
		},
		{
			name: "html presentation without entry",
			slot: UISlotDecl{Kind: UISlotPanel, ID: "s1", Presentation: PresentationHTML},
		},
		{
			name: "html presentation on non-mountable slot",
			slot: UISlotDecl{Kind: UISlotStartPaneItem, ID: "s1", Presentation: PresentationHTML},
		},
		{
			name: "external modal without tsx presentation",
			slot: UISlotDecl{Kind: UISlotModal, ID: "m1", Title: "Modal"},
		},
		{
			name: "tsx presentation without entry",
			slot: UISlotDecl{Kind: UISlotPanel, ID: "s1", Presentation: PresentationTSX},
		},
		{
			name: "tsx presentation with html entry",
			slot: UISlotDecl{Kind: UISlotPanel, ID: "s1", Presentation: PresentationTSX, Entry: "ui/panel.html"},
		},
		{
			name: "tsx presentation on non-mountable slot",
			slot: UISlotDecl{Kind: UISlotStartPaneItem, ID: "s1", Presentation: PresentationTSX, Entry: "ui/Panel.tsx"},
		},
		{
			name: "tsx presentation on document_viewer rejected",
			slot: UISlotDecl{Kind: UISlotDocumentViewer, ID: "dv-tsx", Presentation: PresentationTSX, Entry: "ui/Viewer.tsx", Extensions: []string{".pdf"}},
		},
		{
			name: "tsx modal without entry",
			slot: UISlotDecl{Kind: UISlotModal, ID: "m1", Presentation: PresentationTSX},
		},
		{
			name: "tsx modal with html entry",
			slot: UISlotDecl{Kind: UISlotModal, ID: "m1", Presentation: PresentationTSX, Entry: "ui/panel.html"},
		},
		{
			name: "html presentation on modal slot",
			slot: UISlotDecl{Kind: UISlotModal, ID: "m1", Presentation: PresentationHTML, Entry: "ui/panel.html"},
		},
		{
			name: "modal with implicit html entry",
			slot: UISlotDecl{Kind: UISlotModal, ID: "m1", Entry: "ui/panel.html"},
		},
		{
			name: "modal with implicit tsx entry",
			slot: UISlotDecl{Kind: UISlotModal, ID: "m1", Entry: "ui/StudioModal.tsx"},
		},
		{
			name: "html presentation with tsx entry",
			slot: UISlotDecl{Kind: UISlotPanel, ID: "s1", Presentation: PresentationHTML, Entry: "ui/Panel.tsx"},
		},
		{
			name: "implicit presentation with tsx entry",
			slot: UISlotDecl{Kind: UISlotPanel, ID: "s1", Entry: "ui/Panel.tsx"},
		},
		{
			name: "start_pane_item with html entry",
			slot: UISlotDecl{Kind: UISlotStartPaneItem, ID: "s1", Entry: "ui/panel.html"},
		},
		{
			name: "external page without entry",
			slot: UISlotDecl{Kind: UISlotPage, ID: "p1", Title: "Page"},
		},
		{
			name: "external panel without entry",
			slot: UISlotDecl{Kind: UISlotPanel, ID: "p1", Title: "Panel"},
		},
		{
			name: "external settings without entry",
			slot: UISlotDecl{Kind: UISlotSettings, ID: "s1", Title: "Settings"},
		},
		{
			name: "external tool_card without entry",
			slot: UISlotDecl{Kind: UISlotToolCard, ID: "t1", Tools: []string{"my_tool"}},
		},
		{
			name: "external request_card without entry",
			slot: UISlotDecl{Kind: UISlotRequestCard, ID: "r1"},
		},
		{
			name: "external code_block without entry",
			slot: UISlotDecl{Kind: UISlotCodeBlock, ID: "cb1", Languages: []string{"go"}},
		},
		{
			name: "external document_viewer without entry",
			slot: UISlotDecl{Kind: UISlotDocumentViewer, ID: "dv1", Extensions: []string{".md"}},
		},
		{
			name: "external conversation_card without entry",
			slot: UISlotDecl{Kind: UISlotConversationCard, ID: "cc1"},
		},
		{
			name: "non-page slot declaring handlesOwnedSessionLinks",
			slot: UISlotDecl{Kind: UISlotPanel, ID: "p2", Entry: "ui/panel.html", HandlesOwnedSessionLinks: true},
		},
	}
	for _, tc := range badSlotCases {
		t.Run(tc.name, func(t *testing.T) {
			bm := baseManifestForSlotTest([]UISlotDecl{tc.slot})
			bm.UIAssets = []AssetDigest{{Path: "ui/panel.html", SHA256: strings.Repeat("b", 64)}}
			braw, err := json.Marshal(bm)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			_, err = ParseManifest(braw)
			if err == nil {
				t.Fatalf("expected ParseManifest error for %s, got nil", tc.name)
			}
			var perr *Error
			if !errors.As(err, &perr) || perr.Code != CodeInvalidManifest {
				t.Fatalf("expected CodeInvalidManifest for %s, got %v", tc.name, err)
			}
		})
	}

	// 3. 显式空串 presentation 与废弃字段 nativeView / host_native 在严格解码与校验期一律拒绝。
	for _, badRaw := range []string{
		`{"manifestVersion":2,"id":"com.acme.empty","version":"1.0.0","displayName":"Empty","api":{"major":2,"minMinor":0,"maxMinor":2},"runtime":"native-bin","artifacts":{"darwin-arm64":{"path":"bin/darwin-arm64/plugin","sha256":"` + strings.Repeat("a", 64) + `"}},"uiSlots":[{"kind":"panel","id":"p1","presentation":""}]}`,
		`{"manifestVersion":2,"id":"com.acme.empty","version":"1.0.0","displayName":"Empty","api":{"major":2,"minMinor":0,"maxMinor":2},"runtime":"native-bin","artifacts":{"darwin-arm64":{"path":"bin/darwin-arm64/plugin","sha256":"` + strings.Repeat("a", 64) + `"}},"uiSlots":[{"kind":"panel","id":"p1","nativeView":""}]}`,
		`{"manifestVersion":2,"id":"com.acme.legacy","version":"1.0.0","displayName":"Legacy","api":{"major":2,"minMinor":0,"maxMinor":2},"runtime":"native-bin","artifacts":{"darwin-arm64":{"path":"bin/darwin-arm64/plugin","sha256":"` + strings.Repeat("a", 64) + `"}},"uiSlots":[{"kind":"panel","id":"p1","presentation":"host_native","nativeView":"diff"}]}`,
		`{"manifestVersion":2,"id":"com.acme.legacy2","version":"1.0.0","displayName":"Legacy2","api":{"major":2,"minMinor":0,"maxMinor":2},"runtime":"native-bin","artifacts":{"darwin-arm64":{"path":"bin/darwin-arm64/plugin","sha256":"` + strings.Repeat("a", 64) + `"}},"uiSlots":[{"kind":"tool_card","id":"c1","nativeView":"summary_card"}]}`,
	} {
		_, err := ParseManifest([]byte(badRaw))
		var perr *Error
		if !errors.As(err, &perr) || perr.Code != CodeInvalidManifest {
			t.Fatalf("expected CodeInvalidManifest for %s, got %v", badRaw, err)
		}
	}

	// 4. I21 兼容：Manifest.Validate() 保持兼容 host/inproc.go 复用路径（内置清单省略 presentation/entry 合法）。
	inprocCompat := baseManifestForSlotTest([]UISlotDecl{
		{Kind: UISlotPage, ID: "builtin-page", Title: "Page"},
		{Kind: UISlotPanel, ID: "builtin-panel", Title: "Panel"},
		{Kind: UISlotSettings, ID: "builtin-settings", Title: "Settings"},
		{Kind: UISlotToolCard, ID: "builtin-card", Tools: []string{"tool_a"}},
		{Kind: UISlotRequestCard, ID: "builtin-req"},
	})
	if err := inprocCompat.Validate(); err != nil {
		t.Fatalf("Manifest.Validate must remain compatible with builtin empty-entry slots: %v", err)
	}
	// 但 Manifest.Validate() 仍拒绝废弃 presentation、无 entry 的显式 html 与 plume.* 保留命名空间。
	badBuiltinPres := baseManifestForSlotTest([]UISlotDecl{
		{Kind: UISlotPanel, ID: "p1", Presentation: UISlotPresentation("host_native")},
	})
	if err := badBuiltinPres.Validate(); err == nil {
		t.Fatal("Manifest.Validate must reject host_native presentation")
	}
	badHTMLNoEntry := baseManifestForSlotTest([]UISlotDecl{
		{Kind: UISlotPanel, ID: "p1", Presentation: PresentationHTML},
	})
	if err := badHTMLNoEntry.Validate(); err == nil {
		t.Fatal("Manifest.Validate must reject explicit html presentation without entry")
	}
	reserved := baseManifestForSlotTest([]UISlotDecl{
		{Kind: UISlotToolCard, ID: "c1"},
	})
	reserved.ID = "plume.review"
	if err := reserved.Validate(); err == nil || !strings.Contains(err.Error(), "reserved plume.* namespace") {
		t.Fatalf("expected reserved plume.* namespace rejection, got %v", err)
	}
}

func TestCapSessionPeerTypesAndManifestSchema(t *testing.T) {
	if !ValidCapability(CapSessionPeer) || CapSessionPeer != "sessions.peer" {
		t.Fatalf("unexpected CapSessionPeer: %q", CapSessionPeer)
	}

	listReq := PeerListRequest{Linked: true, Offset: 10, Limit: 50, Query: "review"}
	listResp := PeerListResponse{
		Self: PeerSelfContext{
			SessionID:      "sess-self",
			Address:        "worker [sess-self]",
			Name:           "worker",
			Title:          "Worker",
			OriginID:       "sess-root",
			OriginAddress:  "root [sess-root]",
			OriginTitle:    "Root",
			ReportBack:     true,
			CallIn:         "call-1",
			WorktreeBranch: "feat/plan07",
		},
		Items: []PeerSessionInfo{{
			ID:            "sess-peer",
			Address:       "reviewer [sess-peer]",
			Name:          "reviewer",
			Title:         "Reviewer",
			Linked:        true,
			Status:        "waiting",
			StatusLabel:   "等人",
			WaitingReason: "approval",
			CurrentTodo:   "audit diff (1/2)",
			ProjectID:     "proj-1",
			CWD:           "/repo",
			UpdatedAtUnix: 1700000100,
		}},
		Total:   1,
		Offset:  0,
		Limit:   50,
		HasMore: false,
	}
	readReq := PeerReadRequest{To: "reviewer", Start: "tail", Offset: 0, Limit: 20, MaxChars: 12000, Query: "diff"}
	readResp := PeerReadResponse{
		SessionID:     "sess-peer",
		Address:       "reviewer [sess-peer]",
		Label:         "reviewer",
		Title:         "Reviewer",
		Start:         "tail",
		Offset:        0,
		Returned:      1,
		TotalMatched:  2,
		TotalMessages: 5,
		HasMore:       true,
		NextOffset:    1,
		Messages: []PeerReadMessage{{
			Seq:           4,
			Role:          "assistant",
			Text:          "diff looks clean",
			CreatedAtUnix: 1700000200,
			Truncated:     true,
		}},
		Formatted: "Session: Reviewer [sess-peer]",
	}
	sendReq := PeerSendRequest{To: "reviewer", Message: "please check step 1"}
	sendResp := PeerSendResponse{
		LetterID:    "let-1",
		FromSession: "sess-self",
		ToSession:   "sess-peer",
		ToAddress:   "reviewer [sess-peer]",
		ToLabel:     "reviewer",
		ToName:      "reviewer",
		Preview:     "please check step 1",
		Fate:        "queued",
		Reason:      "",
		SentAtUnix:  1700000300,
	}
	recReq := PeerReceiptsRequest{SessionID: "sess-self", LetterIDs: []string{"let-1"}, Limit: 10}
	recResp := PeerReceiptsResponse{
		Receipts: []PeerReceipt{{
			LetterID:      "let-1",
			FromSession:   "sess-self",
			ToSession:     "sess-peer",
			ToLabel:       "reviewer",
			ToName:        "reviewer",
			Preview:       "please check step 1",
			Fate:          "delivered",
			Reason:        "accepted",
			UpdatedAtUnix: 1700000350,
		}},
	}

	assertRoundtrip := func(name string, in any, dst any, wantKeys ...string) {
		t.Helper()
		b, err := json.Marshal(in)
		if err != nil {
			t.Fatalf("marshal %s: %v", name, err)
		}
		for _, k := range wantKeys {
			if !strings.Contains(string(b), `"`+k+`"`) {
				t.Fatalf("%s missing json key %q: %s", name, k, string(b))
			}
		}
		if err := json.Unmarshal(b, dst); err != nil {
			t.Fatalf("unmarshal %s: %v", name, err)
		}
	}

	var gotListReq PeerListRequest
	assertRoundtrip("PeerListRequest", listReq, &gotListReq, "linked", "offset", "limit", "query")
	var gotListResp PeerListResponse
	assertRoundtrip("PeerListResponse", listResp, &gotListResp, "self", "originAddress", "reportBack", "callIn", "worktreeBranch", "statusLabel", "waitingReason", "currentTodo", "projectId", "updatedAtUnix", "hasMore")
	if gotListResp.Self != listResp.Self || len(gotListResp.Items) != 1 || gotListResp.Items[0] != listResp.Items[0] {
		t.Fatalf("PeerListResponse roundtrip mismatch: got=%+v", gotListResp)
	}
	var gotReadReq PeerReadRequest
	assertRoundtrip("PeerReadRequest", readReq, &gotReadReq, "to", "start", "maxChars", "query")
	var gotReadResp PeerReadResponse
	assertRoundtrip("PeerReadResponse", readResp, &gotReadResp, "sessionId", "totalMatched", "totalMessages", "nextOffset", "createdAtUnix", "truncated", "formatted")
	if gotReadResp.SessionID != readResp.SessionID || len(gotReadResp.Messages) != 1 || gotReadResp.Messages[0] != readResp.Messages[0] {
		t.Fatalf("PeerReadResponse roundtrip mismatch: got=%+v", gotReadResp)
	}
	var gotSendReq PeerSendRequest
	assertRoundtrip("PeerSendRequest", sendReq, &gotSendReq, "to", "message")
	var gotSendResp PeerSendResponse
	assertRoundtrip("PeerSendResponse", sendResp, &gotSendResp, "letterId", "fromSession", "toSession", "toAddress", "toLabel", "toName", "preview", "fate", "sentAtUnix")
	if gotSendResp != sendResp {
		t.Fatalf("PeerSendResponse roundtrip mismatch: got=%+v want=%+v", gotSendResp, sendResp)
	}
	var gotRecReq PeerReceiptsRequest
	assertRoundtrip("PeerReceiptsRequest", recReq, &gotRecReq, "sessionId", "letterIds", "limit")
	var gotRecResp PeerReceiptsResponse
	assertRoundtrip("PeerReceiptsResponse", recResp, &gotRecResp, "receipts", "updatedAtUnix")
	if len(gotRecResp.Receipts) != 1 || gotRecResp.Receipts[0] != recResp.Receipts[0] {
		t.Fatalf("PeerReceiptsResponse roundtrip mismatch: got=%+v", gotRecResp)
	}

	// 验证新增治理与聚合统计 DTO 及权威常量往返。
	if PeerActionDetach != "detach" || PeerActionSearch != "search" || PeerActionStop != "stop" || PeerFatesKept != 500 {
		t.Fatalf("unexpected peer action/fate constants")
	}
	var gotStats PeerStatsResponse
	assertRoundtrip("PeerStatsResponse", PeerStatsResponse{
		Total: 7, Queued: 1, Awaiting: 1, Held: 1, Delivered: 1, Replied: 1, Refused: 1, Undelivered: 1, ActivePairs: 2, MaxPairs: 256,
	}, &gotStats, "total", "awaiting", "refused", "activePairs", "maxPairs")
	var gotDetachReq PeerDetachRequest
	assertRoundtrip("PeerDetachRequest", PeerDetachRequest{To: "self"}, &gotDetachReq, "to")
	var gotDetachResp PeerDetachResponse
	assertRoundtrip("PeerDetachResponse", PeerDetachResponse{
		OK: true, SessionID: "s-1", DetachedFrom: "s-0", ForkedFromPreserved: true,
	}, &gotDetachResp, "ok", "sessionId", "detachedFrom", "forkedFromPreserved")
	var gotSearchReq PeerSearchRequest
	assertRoundtrip("PeerSearchRequest", PeerSearchRequest{Query: "auth", Limit: 10, Linked: true}, &gotSearchReq, "query", "limit", "linked")
	var gotSearchResp PeerSearchResponse
	assertRoundtrip("PeerSearchResponse", PeerSearchResponse{
		Query: "auth", ScannedSessions: 3, Hits: []PeerSearchHit{{SessionID: "s-1", Seq: 5, Role: "assistant", Snippet: "ok", Linked: true}}, Truncated: true,
	}, &gotSearchResp, "query", "scannedSessions", "hits", "snippet", "truncated")
	var gotStopReq PeerStopRequest
	assertRoundtrip("PeerStopRequest", PeerStopRequest{To: "worker-1", TurnID: "turn-9", Reason: "done"}, &gotStopReq, "to", "turnId", "reason")
	var gotStopResp PeerStopResponse
	assertRoundtrip("PeerStopResponse", PeerStopResponse{
		OK: true, SessionID: "s-1", Stopped: true, TurnID: "turn-9",
	}, &gotStopResp, "ok", "sessionId", "stopped", "turnId")

	// 验证 manifest-v2.schema.json 同步清除了 host_native 与 nativeView，保留 sessions.peer 与 presentation=html。
	schemaBytes, err := os.ReadFile("manifest-v2.schema.json")
	if err != nil {
		t.Fatalf("read manifest-v2.schema.json: %v", err)
	}
	if _, err := strictjson.Parse(schemaBytes, 24); err != nil {
		t.Fatalf("manifest-v2.schema.json invalid strict JSON: %v", err)
	}
	schemaText := string(schemaBytes)
	for _, token := range []string{`"sessions.peer"`, `"start_pane_item"`, `"page_header"`, `"presentation"`, `"html"`, `"tsx"`} {
		if !strings.Contains(schemaText, token) {
			t.Fatalf("manifest-v2.schema.json missing %s", token)
		}
	}
	for _, retired := range []string{`"declarative"`, `"host_native"`, `"nativeView"`, `"summary_card"`, `"diff_workspace"`, `"media_gallery"`, `"terminal_session"`, `"web_surface"`} {
		if strings.Contains(schemaText, retired) {
			t.Fatalf("manifest-v2.schema.json must not contain retired token %s", retired)
		}
	}
}

func TestSupportsUISlotPresentationAndTSXMatrix(t *testing.T) {
	tsxSlots := TSXSupportedSlots()
	if len(tsxSlots) != 10 {
		t.Fatalf("expected 10 tsx supported slots, got %d (%v)", len(tsxSlots), tsxSlots)
	}
	// 返回切片必须是独立副本，修改不会污染全局契约。
	tsxSlots[0] = UISlotStartPaneItem
	if TSXSupportedSlots()[0] != UISlotPage {
		t.Fatal("TSXSupportedSlots must return an isolated copy")
	}

	seen := map[UISlotKind]bool{}
	for _, kind := range TSXSupportedSlots() {
		if seen[kind] {
			t.Fatalf("duplicate slot %q in TSXSupportedSlots", kind)
		}
		seen[kind] = true
		if !SupportsUISlotPresentation(kind, PresentationTSX) {
			t.Fatalf("expected SupportsUISlotPresentation(%s, tsx) == true", kind)
		}
		if kind == UISlotModal || kind == UISlotPageSidebar || kind == UISlotPageHeader {
			if SupportsUISlotPresentation(kind, PresentationHTML) {
				t.Fatalf("%s must not support explicit html presentation", kind)
			}
		} else {
			if !SupportsUISlotPresentation(kind, PresentationHTML) {
				t.Fatalf("mountable slot %s must support html presentation", kind)
			}
		}

		// 校验每个受支持 TSX 槽位均可通过严格外置清单解析。
		slot := UISlotDecl{
			Kind:         kind,
			ID:           "tsx-" + string(kind),
			Title:        "TSX " + string(kind),
			Presentation: PresentationTSX,
			Entry:        "ui/Slot.tsx",
		}
		slots := []UISlotDecl{slot}
		switch kind {
		case UISlotToolCard:
			slots[0].Tools = []string{"demo_tool"}
		case UISlotCodeBlock:
			slots[0].Languages = []string{"mermaid"}
		case UISlotPageSidebar, UISlotPageHeader:
			slots[0].PageID = "host-page"
			slots = append([]UISlotDecl{{Kind: UISlotPage, ID: "host-page", Title: "Page", Presentation: PresentationTSX, Entry: "ui/Slot.tsx"}}, slots...)
		}
		m := baseManifestForSlotTest(slots)
		m.UIAssets = []AssetDigest{{Path: "ui/Slot.tsx", SHA256: strings.Repeat("c", 64)}}
		raw, err := json.Marshal(m)
		if err != nil {
			t.Fatalf("marshal tsx manifest for %s: %v", kind, err)
		}
		if _, err := ParseManifest(raw); err != nil {
			t.Fatalf("ParseManifest failed for supported tsx slot %s: %v", kind, err)
		}
	}

	// document_viewer 仅支持 html，不支持 tsx；轻槽位一律不支持任何呈现形态；废弃 declarative 始终返回 false。
	if SupportsUISlotPresentation(UISlotDocumentViewer, PresentationTSX) {
		t.Fatal("document_viewer must not support tsx presentation")
	}
	if !SupportsUISlotPresentation(UISlotDocumentViewer, PresentationHTML) {
		t.Fatal("document_viewer must continue to support html presentation")
	}
	for _, light := range []UISlotKind{UISlotStartPaneItem, UISlotSidebarFooter, UISlotComposerItem, UISlotNativeSettings} {
		for _, pres := range []UISlotPresentation{PresentationHTML, PresentationTSX} {
			if SupportsUISlotPresentation(light, pres) {
				t.Fatalf("light slot %s must not support %s presentation", light, pres)
			}
		}
	}
	if SupportsUISlotPresentation(UISlotPanel, UISlotPresentation("")) || SupportsUISlotPresentation(UISlotPanel, UISlotPresentation("declarative")) || SupportsUISlotPresentation(UISlotPanel, UISlotPresentation("unknown")) {
		t.Fatal("invalid presentation must return false")
	}
}
