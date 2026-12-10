package extensions

import (
	"testing"

	"github.com/egoist/mygo/ui"

	stateext "plume/internal/app/state/extensions"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/store"
	"plume/internal/ui/tokens/theme"
)

// TestT4SD1ServerEditorDialogLocaleRoundTrip 验证结构债 SD-1 已结清：
// 「编辑连接器」与「添加连接器」弹窗内标题、标签、按钮、开关在中文→英文→中文双向切换时原位更新，
// 根视图零重建，且输入框内已键入的文本与焦点保持不变。
func TestT4SD1ServerEditorDialogLocaleRoundTrip(t *testing.T) {
	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	pal.Reduced = true

	st := &stateext.HubState{}
	st.ServerEditor.OpenEdit(mcp.ServerConfig{
		ID:        "srv-gh",
		Name:      "GitHub",
		Scope:     store.ScopeUser,
		Transport: mcp.TransportStdio,
		Command:   "npx",
	}, nil)

	rootBuilds := 0
	tt := ui.NewTester(func() {
		rootBuilds++
		theme.With(pal, func() {
			BuildHubOverlays(st, HubHost{})
		})
	}, 720, 640)
	defer tt.Close()
	defer tt.SetLocale("")

	tt.SetLocale("zh-Hans")
	tt.Frame()

	for _, want := range []string{"编辑连接器", "服务器名称", "传输协议", "启动命令", "添加变量", "保存", "取消"} {
		if !tt.HasText(want) {
			t.Fatalf("初始中文编辑弹窗缺少词条 %q，texts=%v", want, tt.Texts())
		}
	}

	// 聚焦服务器名称输入框并追加输入，切语言期间必须保持焦点与内容。
	if !st.ServerEditor.NameHandle.Valid() {
		t.Fatal("服务器名称输入框未挂载")
	}
	st.ServerEditor.NameHandle.Focus()
	tt.Frame()
	tt.Type("-pro")
	tt.Frame()
	if !st.ServerEditor.NameHandle.Focused() {
		t.Fatal("服务器名称输入框应处于聚焦态")
	}
	wantDraft := st.ServerEditor.Name

	// 中文 → 英文
	tt.SetLocale("en")
	tt.Frame()
	if rootBuilds != 1 {
		t.Fatalf("切换英文触发根视图重建：rootBuilds=%d", rootBuilds)
	}
	for _, want := range []string{"Edit Connector", "Server name", "Transport", "Command", "Add variable", "Save", "Cancel"} {
		if !tt.HasText(want) {
			t.Fatalf("切换英文后编辑弹窗未原位更新 %q，texts=%v", want, tt.Texts())
		}
	}
	if tt.HasText("编辑连接器") {
		t.Fatalf("切换英文后不应残留硬编码中文「编辑连接器」，texts=%v", tt.Texts())
	}
	if st.ServerEditor.Name != wantDraft || !st.ServerEditor.NameHandle.Focused() {
		t.Fatalf("切换英文后输入或焦点丢失：name=%q want=%q focused=%v",
			st.ServerEditor.Name, wantDraft, st.ServerEditor.NameHandle.Focused())
	}

	// 英文 → 中文
	tt.SetLocale("zh-Hans")
	tt.Frame()
	if rootBuilds != 1 {
		t.Fatalf("切回中文触发根视图重建：rootBuilds=%d", rootBuilds)
	}
	for _, want := range []string{"编辑连接器", "服务器名称", "启动命令", "保存"} {
		if !tt.HasText(want) {
			t.Fatalf("切回中文后编辑弹窗未恢复 %q，texts=%v", want, tt.Texts())
		}
	}
	if st.ServerEditor.Name != wantDraft || !st.ServerEditor.NameHandle.Focused() {
		t.Fatalf("切回中文后输入或焦点丢失：name=%q want=%q focused=%v",
			st.ServerEditor.Name, wantDraft, st.ServerEditor.NameHandle.Focused())
	}

	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("存在 Untracked 读取：%v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("存在 StaticEffects：%v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("存在 OwnedWrites：%v", got)
	}
}
