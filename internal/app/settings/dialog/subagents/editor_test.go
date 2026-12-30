// editor_test.go 验证子智能体角色 640px 模态表单：新建校验与落盘、
// 内置只读角色工具白名单锁定（无法切回全部工具且禁止勾选写/shell 工具）及未保存改动放弃保护。
package subagents

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/core/agent/delivery/subagent"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestSubagentEditorCreateValidationAndReadOnlyLock(t *testing.T) {
	store := subagent.NewRoleStore(t.TempDir(), nil)
	t.Cleanup(store.Close)
	host := newStoreBackedHost(t, store, t.TempDir(), []kit.ModelPickerOption{
		{ID: "openai/gpt-5", Name: "GPT-5", Provider: "OpenAI"},
	})
	st := NewState()
	palSig := ui.NewSignal(newSettingsTestPalette(false))

	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		BuildPage(st, host)
	}, 820, 960)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	mZH := locales.In("zh-Hans")
	// 1. 打开新建模态框：空名称提交触发错误提示；合法名称与指令提交原子保存并关闭弹窗。
	if err := tt.Click(mZH.CommonCreate()); err != nil {
		t.Fatalf("点击新建按钮失败：%v", err)
	}
	tt.Frame()
	if !st.HasChildOverlay() || !tt.HasText(mZH.SubagentsSettingsAddTitle()) {
		t.Fatalf("未打开新建子智能体弹窗：overlay=%v texts=%v", st.HasChildOverlay(), tt.Texts())
	}
	if err := tt.Click(mZH.CommonSave()); err != nil {
		t.Fatalf("点击保存失败：%v", err)
	}
	tt.Frame()
	if !tt.HasText(mZH.SubagentsSettingsErrNameReq()) {
		t.Fatalf("空名称保存应提示名称必填：%v", tt.Texts())
	}

	ed := st.active.editor
	ed.nameSig.Set("qa-bot")
	ed.draft.Name = "qa-bot"
	ed.descSig.Set("Run targeted audits")
	ed.draft.Description = "Run targeted audits"
	ed.promptSig.Set("Inspect edge cases thoroughly.")
	ed.draft.Prompt = "Inspect edge cases thoroughly."
	if err := tt.Click(mZH.CommonSave()); err != nil {
		t.Fatalf("合法草稿保存失败：%v", err)
	}
	tt.Frame()
	tt.Frame()
	if st.HasChildOverlay() {
		t.Fatal("保存成功后应关闭编辑弹窗")
	}
	saved, found := store.ResolveRole("", "qa-bot")
	if !found || saved.Prompt != "Inspect edge cases thoroughly." {
		t.Fatalf("新建角色未落盘到 RoleStore：found=%v role=%+v", found, saved)
	}

	// 2. 编辑内置只读角色 explore：禁止切回「全部工具」，真写工具 write 锁定禁用，只读沙箱 bash 默认开启。
	if err := tt.Click(mZH.SubagentsSettingsEditNamed("explore")); err != nil {
		t.Fatalf("打开 explore 编辑框失败：%v", err)
	}
	tt.Frame()
	if err := tt.Click(mZH.SubagentsSettingsAllToolsOpt()); err != nil {
		t.Fatalf("点击全部工具分段失败：%v", err)
	}
	tt.Frame()
	if st.active.editor.draft.AllTools || st.active.editor.toolsSegSig.Peek() != 1 {
		t.Fatal("内置只读角色 explore 严禁切回全部工具")
	}
	_ = tt.Click("write")
	tt.Frame()
	if slices.Contains(st.active.editor.draft.Tools, "write") {
		t.Fatal("内置只读角色 explore 严禁勾选真写工具 write")
	}
	if !slices.Contains(st.active.editor.draft.Tools, "bash") {
		t.Fatal("内置只读角色 explore 应默认包含只读沙箱工具 bash")
	}

	// 3. 改动描述后点击取消触发未保存离开确认；ResetOverlays 后打开纯只读角色 plan 验证禁止勾选 bash。
	st.active.editor.draft.Description = "Updated explore desc"
	if err := tt.Click(mZH.CommonCancel()); err != nil {
		t.Fatalf("点击取消失败：%v", err)
	}
	tt.Frame()
	if !tt.HasText(mZH.SubagentsSettingsUnsaved()) {
		t.Fatalf("脏表单取消应显示未保存提示：%v", tt.Texts())
	}
	st.ResetOverlays()
	tt.Frame()
	if st.HasChildOverlay() {
		t.Fatal("ResetOverlays 后 HasChildOverlay 应返回 false")
	}
	if err := tt.Click(mZH.SubagentsSettingsEditNamed("plan")); err != nil {
		t.Fatalf("打开 plan 编辑框失败：%v", err)
	}
	tt.Frame()
	_ = tt.Click("bash")
	tt.Frame()
	if slices.Contains(st.active.editor.draft.Tools, "bash") {
		t.Fatal("无 shell 授权的只读角色 plan 严禁勾选工具 bash")
	}
	st.ResetOverlays()
	tt.Frame()

	// 4. 复制内置只读角色 explore 时必须继承 ReadOnly=true 且 UI 同步锁定只读边界，防止切回全部工具或勾选 write。
	expRole, ok := store.ResolveRole("", "explore")
	if !ok {
		t.Fatal("missing builtin explore role")
	}
	st.active.openEditor(&expRole, true, nil)
	tt.Frame()
	if !st.active.editor.draft.ReadOnly || st.active.editor.draft.AllTools {
		t.Fatalf("复制只读内置角色 explore 必须继承 ReadOnly=true 且禁止 AllTools: %+v", st.active.editor.draft)
	}
	if err := tt.Click(mZH.SubagentsSettingsAllToolsOpt()); err != nil {
		t.Fatalf("复制态点击全部工具分段失败：%v", err)
	}
	tt.Frame()
	if st.active.editor.draft.AllTools || st.active.editor.toolsSegSig.Peek() != 1 {
		t.Fatal("复制出的只读角色 UI 必须锁定禁止切回全部工具")
	}
	_ = tt.Click("write")
	tt.Frame()
	if slices.Contains(st.active.editor.draft.Tools, "write") {
		t.Fatal("复制出的只读角色 UI 必须锁定禁止勾选真写工具 write")
	}
	st.ResetOverlays()
	tt.Frame()
	assertSettingsCleanReactive(t, tt)
}
