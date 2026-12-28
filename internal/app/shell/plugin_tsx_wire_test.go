// plugin_tsx_wire_test.go 验证外部 TSX 文件与目录选择器校验及嵌入式聊天窗格草稿投递不自动发送契约。
package shell

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/shell/pluginui"
	"plume/internal/app/state"
	"plume/internal/core/session"
	"plume/internal/ui/tokens/markdownstyle"
	"plume/internal/ui/tokens/theme"
)

func TestValidateTSXSelectedPaths(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "hosts.xlsx")
	if err := os.WriteFile(filePath, []byte("ok"), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}
	linkPath := filepath.Join(dir, "hosts-link.xlsx")
	if err := os.Symlink(filePath, linkPath); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	gotFiles, err := pluginui.ValidateTSXSelectedPaths([]string{filePath, filePath}, false)
	if err != nil || len(gotFiles) != 1 || gotFiles[0] != filePath {
		t.Fatalf("expected deduplicated regular file, got=%v err=%v", gotFiles, err)
	}
	gotDirs, err := pluginui.ValidateTSXSelectedPaths([]string{dir}, true)
	if err != nil || len(gotDirs) != 1 || gotDirs[0] != dir {
		t.Fatalf("expected valid directory, got=%v err=%v", gotDirs, err)
	}

	for _, tc := range []struct {
		name      string
		paths     []string
		expectDir bool
	}{
		{name: "empty", paths: nil, expectDir: false},
		{name: "relative", paths: []string{"hosts.xlsx"}, expectDir: false},
		{name: "symlink_file", paths: []string{linkPath}, expectDir: false},
		{name: "dir_when_expect_file", paths: []string{dir}, expectDir: false},
		{name: "file_when_expect_dir", paths: []string{filePath}, expectDir: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := pluginui.ValidateTSXSelectedPaths(tc.paths, tc.expectDir); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestBindTSXChatPaneDraftPromptDoesNotAutoSend(t *testing.T) {
	const (
		pluginID  = "com.plumeai.pull-requests"
		surfaceID = "ext:com.plumeai.pull-requests:page"
		sessionID = "sess-pr-42"
		paneID    = "pane-pr-1"
	)
	a := newApp(t.TempDir(), nil, state.DefaultPreferences(), func(fn func()) { fn() })
	t.Cleanup(a.close)

	a.InsertSessionSummary(session.Summary{
		ID:    sessionID,
		Title: "PR Review Assistant",
		Owner: pluginID,
	}, len(a.Sessions))

	extUI := pluginui.NewExternalUIAdapter(pluginui.ExternalUIAdapterConfig{})
	hooks := a.bindTSXChatPane(extUI, func(fn func()) { t.Cleanup(fn) })

	if !hooks.DraftPrompt(pluginID, surfaceID, sessionID, "review PR #42") {
		t.Fatal("expected DraftPrompt to succeed for plugin-owned session before initial pane mount")
	}

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(
			pal,
			theme.AttachPointerCursor(ui.NewSignal(true)),
			markdownstyle.Attach(markdownstyle.StaticReader(markdownstyle.DefaultProfile())),
		)
		hooks.Build(pluginID, surfaceID, pluginui.TSXChatPaneOptions{
			PaneID:    paneID,
			SessionID: sessionID,
		})
	}, 640, 480)
	defer tt.Close()
	tt.Frame()
	tt.Frame()

	view := a.Views[sessionID]
	if view == nil {
		t.Fatalf("expected session view %q hydrated via Post", sessionID)
	}
	if len(view.Messages) != 0 || len(view.Queue) != 0 || view.Cancel != nil {
		t.Fatalf("DraftPrompt must not auto-send messages, got messages=%d queue=%d running=%v", len(view.Messages), len(view.Queue), view.Cancel != nil)
	}

	if len(a.Composer.VisibleChildPanes) != 1 {
		t.Fatalf("expected 1 visible child pane after Build, got %d", len(a.Composer.VisibleChildPanes))
	}
	comp := a.Composer.VisibleChildPanes[0].Composer
	if comp == nil || comp.Input != "review PR #42" {
		t.Fatalf("expected pre-mount draft preserved after Build, got %+v", comp)
	}

	// 重复写入相同草稿应去重，且仍不触发发送。
	if !hooks.DraftPrompt(pluginID, surfaceID, sessionID, "review PR #42") {
		t.Fatal("expected duplicate DraftPrompt to return true")
	}
	if comp.Input != "review PR #42" {
		t.Fatalf("expected duplicate draft deduplicated, got %q", comp.Input)
	}

	// 写入不同文本时追加在原草稿后并经已挂载输入框消费同步，仍不自动发送。
	if !hooks.DraftPrompt(pluginID, surfaceID, sessionID, "extra focus") {
		t.Fatal("expected append DraftPrompt to return true")
	}
	tt.Frame()
	if comp.Input != "review PR #42\n\nextra focus" || comp.PendingDraftSet {
		t.Fatalf("expected appended draft applied to mounted composer, got input=%q pending=%v", comp.Input, comp.PendingDraftSet)
	}
	if len(view.Messages) != 0 || len(view.Queue) != 0 || view.Cancel != nil {
		t.Fatalf("DraftPrompt must never send messages, got messages=%d queue=%d running=%v", len(view.Messages), len(view.Queue), view.Cancel != nil)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("unexpected OwnedWrites during chat pane mount and draft updates: %v", ow)
	}
}

func TestTSXPanelScopeSessionOwnershipSecurityAndAutoRestore(t *testing.T) {
	const (
		pluginID = "com.acme.collab"
		pageID   = "ext:com.acme.collab:main"
	)
	h := newHarness(t)
	h.app.Prefs.SetReduceMotion("on")
	mainChat := session.Summary{ID: "sess-main-chat", Title: "主对话"}
	ownActive := session.Summary{ID: "sess-own-active", Title: "自有活跃会话", Owner: pluginID}
	ownArchived := session.Summary{ID: "sess-own-archived", Title: "自有归档会话", Owner: pluginID, Archived: true}
	ownSub := session.Summary{ID: "sess-own-sub", Title: "自有子会话", Owner: pluginID, ParentSessionID: ownActive.ID}
	ownPendingDel := session.Summary{ID: "sess-own-del", Title: "自有待删会话", Owner: pluginID}
	foreignPlugin := session.Summary{ID: "sess-foreign", Title: "他插件会话", Owner: "com.other.plugin"}
	for _, sum := range []session.Summary{mainChat, ownActive, ownArchived, ownSub, ownPendingDel, foreignPlugin} {
		h.app.InsertSessionSummary(sum, len(h.app.Sessions))
	}
	if h.app.SessionList.PendingDeletes == nil {
		h.app.SessionList.PendingDeletes = map[string]bool{}
	}
	h.app.SessionList.PendingDeletes[ownPendingDel.ID] = true
	h.app.sessions.OpenSession(mainChat.ID)
	h.app.MainWindow().ActivePluginRailPage = pageID

	projA := t.TempDir()
	projB := t.TempDir()

	// 1. 跨插件伪造 pageID 必须被直接拒绝。
	h.app.setTSXPanelScope(pluginID, "ext:com.other.plugin:main", "ext:com.acme.collab:main", &pluginui.TSXPanelScopeSpec{
		Key:            "spoof",
		DefaultProject: projA,
		Projects:       []pluginui.TSXPanelScopeProjectInput{{ID: "p1", Name: "A", Dir: projA}},
	})
	if _, exists := h.app.railPanel.scopes["ext:com.other.plugin:main"]; exists {
		t.Fatal("spoofed cross-plugin pageID must be rejected")
	}

	// 2. 强安全过滤：仅保留归属 pluginID、非归档、非子会话、未待删的会话。
	h.app.setTSXPanelScope(pluginID, pageID, pageID, &pluginui.TSXPanelScopeSpec{
		Key:            "room-1",
		DefaultProject: projA,
		Projects: []pluginui.TSXPanelScopeProjectInput{
			{ID: "p1", Name: "Alpha", Dir: projA},
			{ID: "p2", Name: "Beta", Dir: projB},
		},
		Sessions: []pluginui.TSXPanelScopeSessionInput{
			{ID: ownActive.ID, Label: "自有活跃", Member: "BotA", Dir: projA},
			{ID: mainChat.ID, Label: "主对话越权", Member: "User", Dir: projA},
			{ID: foreignPlugin.ID, Label: "他插件越权", Member: "Other", Dir: projA},
			{ID: ownArchived.ID, Label: "归档越权", Member: "BotA", Dir: projA},
			{ID: ownSub.ID, Label: "子会话越权", Member: "Sub", Dir: projA},
			{ID: ownPendingDel.ID, Label: "待删越权", Member: "BotA", Dir: projA},
		},
	})
	sc := h.app.PanelScope()
	if sc == nil || sc.Owner != pluginID || sc.Key != state.PanelScopeKey(pageID, "room-1") {
		t.Fatalf("expected active panel scope for %s, got %+v", pageID, sc)
	}
	if len(sc.Sessions) != 1 || sc.Sessions[0].ID != ownActive.ID {
		t.Fatalf("expected only owned active session %q preserved, got %+v", ownActive.ID, sc.Sessions)
	}
	shown := h.app.PanelScopeSessions()
	if len(shown) != 1 || shown[0].ID != ownActive.ID {
		t.Fatalf("PanelScopeSessions mismatch: %+v", shown)
	}
	if h.app.PanelSessionID() != sc.Key {
		t.Fatalf("expected PanelSessionID=%q, got %q", sc.Key, h.app.PanelSessionID())
	}

	// 3. 同页非归属表面（如窄屏侧栏抽屉 page_sidebar 卸载）发出的清零不得误清主 page 正在生效的作用域。
	h.app.setTSXPanelScope(pluginID, pageID, "ext:com.acme.collab:sb:drawer", nil)
	if h.app.PanelScope() == nil || h.app.PanelScope().Key != state.PanelScopeKey(pageID, "room-1") {
		t.Fatalf("drawer sidebar clear must not clobber active page panel scope, got %+v", h.app.PanelScope())
	}

	// 4. 即使独立页已切离但作用域仍残留应用态，归属表面清零声明也必须恢复主对话面板作用域。
	h.app.MainWindow().ActivePluginRailPage = ""
	h.app.setTSXPanelScope(pluginID, pageID, pageID, nil)
	if h.app.PanelScope() != nil {
		t.Fatalf("expected PanelScope cleared back to main chat, got %+v", h.app.PanelScope())
	}
	if h.app.PanelSessionID() != mainChat.ID {
		t.Fatalf("expected PanelSessionID restored to main chat %q, got %q", mainChat.ID, h.app.PanelSessionID())
	}
	if _, exists := h.app.railPanel.scopes[pageID]; exists {
		t.Fatalf("expected railPanel.scopes[%q] deleted on clear", pageID)
	}
	if _, exists := h.app.railPanel.scopeSurfaces[pageID]; exists {
		t.Fatalf("expected railPanel.scopeSurfaces[%q] deleted on clear", pageID)
	}
}
