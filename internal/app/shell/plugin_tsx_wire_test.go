// plugin_tsx_wire_test.go 验证外部 TSX 文件与目录选择器校验及嵌入式聊天窗格草稿投递不自动发送契约。
package shell

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/shell/pluginui"
	"plume/internal/app/state"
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

	gotFiles, err := validateTSXSelectedPaths([]string{filePath, filePath}, false)
	if err != nil || len(gotFiles) != 1 || gotFiles[0] != filePath {
		t.Fatalf("expected deduplicated regular file, got=%v err=%v", gotFiles, err)
	}
	gotDirs, err := validateTSXSelectedPaths([]string{dir}, true)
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
			if _, err := validateTSXSelectedPaths(tc.paths, tc.expectDir); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestBindTSXChatPaneDraftPromptDoesNotAutoSend(t *testing.T) {
	const (
		pluginID  = "com.plumeai.pull-requests"
		surfaceID = "ext:com.plumeai.pull-requests:page"
		scopeKey  = "pr-review"
	)
	a := newApp(t.TempDir(), nil, state.DefaultPreferences(), func(fn func()) { fn() })
	t.Cleanup(a.close)

	extUI := pluginui.NewExternalUIAdapter(pluginui.ExternalUIAdapterConfig{})
	hooks := a.bindTSXChatPane(extUI, func(fn func()) { t.Cleanup(fn) })

	if !hooks.DraftPrompt(pluginID, surfaceID, scopeKey, "review PR #42") {
		t.Fatal("expected DraftPrompt to succeed before initial pane mount")
	}

	var sid string
	for _, sum := range a.Sessions {
		if sum.Owner == pluginID {
			sid = sum.ID
			break
		}
	}
	if sid == "" {
		t.Fatal("expected plugin-owned chat session created by DraftPrompt")
	}
	view := a.Views[sid]
	if view == nil {
		t.Fatalf("expected session view %q initialized", sid)
	}
	if len(view.Messages) != 0 || len(view.Queue) != 0 || view.Cancel != nil {
		t.Fatalf("DraftPrompt must not auto-send messages, got messages=%d queue=%d running=%v", len(view.Messages), len(view.Queue), view.Cancel != nil)
	}

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal)
		theme.BindPointerCursor(ui.NewSignal(true))
		markdownstyle.Bind(markdownstyle.StaticReader(markdownstyle.DefaultProfile()))
		theme.ApplyContext(pal.Peek())
		hooks.Build(pluginID, surfaceID, pluginui.TSXChatPaneOptions{
			ScopeKey: scopeKey,
			Title:    "PR Review Assistant",
		})
	}, 640, 480)
	defer tt.Close()
	tt.Frame()

	if len(a.Composer.VisibleChildPanes) != 1 {
		t.Fatalf("expected 1 visible child pane after Build, got %d", len(a.Composer.VisibleChildPanes))
	}
	comp := a.Composer.VisibleChildPanes[0].Composer
	if comp == nil || comp.Input != "review PR #42" {
		t.Fatalf("expected pre-mount draft preserved after Build, got %+v", comp)
	}

	// 重复写入相同草稿应去重，且仍不触发发送。
	if !hooks.DraftPrompt(pluginID, surfaceID, scopeKey, "review PR #42") {
		t.Fatal("expected duplicate DraftPrompt to return true")
	}
	if comp.Input != "review PR #42" {
		t.Fatalf("expected duplicate draft deduplicated, got %q", comp.Input)
	}

	// 写入不同文本时追加在原草稿后并经已挂载输入框消费同步，仍不自动发送。
	if !hooks.DraftPrompt(pluginID, surfaceID, scopeKey, "extra focus") {
		t.Fatal("expected append DraftPrompt to return true")
	}
	tt.Frame()
	if comp.Input != "review PR #42\n\nextra focus" || comp.PendingDraftSet {
		t.Fatalf("expected appended draft applied to mounted composer, got input=%q pending=%v", comp.Input, comp.PendingDraftSet)
	}
	if len(view.Messages) != 0 || len(view.Queue) != 0 || view.Cancel != nil {
		t.Fatalf("DraftPrompt must never send messages, got messages=%d queue=%d running=%v", len(view.Messages), len(view.Queue), view.Cancel != nil)
	}
}
