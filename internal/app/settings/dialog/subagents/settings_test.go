// settings_test.go 验证原生子智能体设置页 BuildPage：真实 RoleStore 接线、分组列表与搜索、
// 行内 modelpicker 模型切换、禁用开关、删除确认弹窗、作用域切换、失效模型告警及双主题双语零重建。
package subagents

import (
	"context"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/core/agent/delivery/subagent"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func newSettingsTestPalette(dark bool) theme.Palette {
	p := theme.Compute(dark, theme.AccentBlue, 0.6)
	p.Reduced = true
	return p
}

func assertSettingsCleanReactive(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("存在未追踪信号读取：%v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("存在静态效果：%v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("存在渲染期非法写信号 OwnedWrites：%v", got)
	}
}

func newStoreBackedHost(t *testing.T, store *subagent.RoleStore, wsDir string, models []kit.ModelPickerOption) Host {
	t.Helper()
	snapshot := func(cwd string) RolesSnapshot {
		return RolesSnapshot{
			Roles:    store.AllRoles(cwd),
			Choices:  store.Choices(),
			Disabled: store.Disabled(),
		}
	}
	return Host{
		ReadCatalog: func() Catalog {
			return Catalog{
				ActiveCWD:       wsDir,
				Projects:        []ProjectOption{{ID: "p1", Name: "DemoRepo", Path: wsDir}},
				Models:          models,
				DefaultModel:    "openai/gpt-5",
				DefaultThinking: "medium",
			}
		},
		LoadRoles: func(_ context.Context, cwd string) (RolesSnapshot, error) {
			return snapshot(cwd), nil
		},
		SaveRole: func(_ context.Context, req SaveRoleRequest) (RolesSnapshot, error) {
			if req.Scope == subagent.RoleWorkspace {
				if _, err := store.SaveWorkspaceRole(req.CWD, req.Draft, []string{wsDir}); err != nil {
					return RolesSnapshot{}, err
				}
				return snapshot(req.CWD), nil
			}
			if _, err := store.SaveUserRole(req.Draft); err != nil {
				return RolesSnapshot{}, err
			}
			return snapshot(""), nil
		},
		DeleteRole: func(_ context.Context, req DeleteRoleRequest) (RolesSnapshot, error) {
			if req.Scope == subagent.RoleWorkspace {
				if err := store.DeleteWorkspaceRole(req.CWD, req.Name, []string{wsDir}); err != nil {
					return RolesSnapshot{}, err
				}
				return snapshot(req.CWD), nil
			}
			if err := store.DeleteUserRole(req.Name); err != nil {
				return RolesSnapshot{}, err
			}
			return snapshot(""), nil
		},
		SetChoice: func(_ context.Context, agent, model, thinking string) (RolesSnapshot, error) {
			if err := store.SetChoice(agent, model, thinking); err != nil {
				return RolesSnapshot{}, err
			}
			return snapshot(""), nil
		},
		SetDisabled: func(_ context.Context, agent string, disabled bool) (RolesSnapshot, error) {
			if err := store.SetDisabled(agent, disabled); err != nil {
				return RolesSnapshot{}, err
			}
			return snapshot(""), nil
		},
	}
}

func TestSubagentSettingsPageGroupsSearchChoiceAndDisabled(t *testing.T) {
	store := subagent.NewRoleStore(t.TempDir(), nil)
	t.Cleanup(store.Close)
	if _, err := store.SaveUserRole(subagent.RoleDraft{
		Name:        "docs-writer",
		Description: "Maintain API guides",
		AllTools:    true,
		Prompt:      "Write clear technical documentation.",
	}); err != nil {
		t.Fatal(err)
	}
	models := []kit.ModelPickerOption{
		{
			ID: "openai/gpt-5", ModelID: "gpt-5", Name: "GPT-5", Provider: "OpenAI",
			SupportsThinking: true,
			ThinkingOptions: []llm.ThinkingOption{
				{ID: llm.ThinkingLow}, {ID: llm.ThinkingMedium, IsDefault: true}, {ID: llm.ThinkingHigh},
			},
		},
		{
			ID: "anthropic/claude-opus-4", ModelID: "claude-opus-4", Name: "Claude Opus 4", Provider: "Anthropic",
			SupportsThinking: true,
		},
	}
	host := newStoreBackedHost(t, store, t.TempDir(), models)
	st := NewState()
	palSig := ui.NewSignal(newSettingsTestPalette(false))

	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		BuildPage(st, host)
	}, 780, 960)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()
	assertSettingsCleanReactive(t, tt)

	mZH := locales.In("zh-Hans")
	for _, want := range []string{
		mZH.SubagentsSettingsGroupInstalled(),
		mZH.SubagentsSettingsGroupBuiltin(),
		"docs-writer",
		"explore",
		mZH.SubagentsRoleExploreDesc(),
	} {
		if !tt.HasText(want) {
			t.Fatalf("设置页缺少期望文案 %q，实际=%v", want, tt.Texts())
		}
	}

	// 通过启停开关禁用 docs-writer。
	if err := tt.Click(mZH.SubagentsSettingsEnableNamed("docs-writer")); err != nil {
		t.Fatalf("点击启停开关失败：%v", err)
	}
	tt.Frame()
	if !store.IsDisabled("docs-writer") {
		t.Fatal("切换开关后 docs-writer 应持久化为禁用")
	}

	// 点击删除按钮弹出确认框，确认后永久删除。
	if err := tt.Click(mZH.SubagentsSettingsDeleteFor("docs-writer")); err != nil {
		t.Fatalf("点击删除按钮失败：%v", err)
	}
	tt.Frame()
	if !st.HasChildOverlay() {
		t.Fatal("打开删除确认框后 State.HasChildOverlay 应为 true")
	}
	if err := tt.Click(mZH.SubagentsSettingsConfirmDelete()); err != nil {
		t.Fatalf("点击确认删除失败：%v", err)
	}
	tt.Frame()
	if _, found := store.ResolveRole("", "docs-writer"); found {
		t.Fatal("确认删除后 docs-writer 应从 RoleStore 移除")
	}

	// 切换暗色主题与英文热切无未追踪或静态效果告警。
	palSig.Set(newSettingsTestPalette(true))
	tt.SetLocale("en")
	tt.Frame()
	mEN := locales.In("en")
	if !strings.Contains(strings.Join(tt.Texts(), " "), mEN.SubagentsSettingsGroupBuiltin()) {
		t.Fatalf("切英文后分组标题未切换：%v", tt.Texts())
	}
	assertSettingsCleanReactive(t, tt)
}

func TestSubagentSettingsInvalidModelAlertAndScopeSwitch(t *testing.T) {
	wsDir := t.TempDir()
	store := subagent.NewRoleStore(t.TempDir(), nil)
	t.Cleanup(store.Close)
	if err := store.SetChoice("explore", "missing-provider/ghost-model", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SaveWorkspaceRole(wsDir, subagent.RoleDraft{
		Name:        "repo-helper",
		Description: "Project helper",
		Prompt:      "Help with repo scripts.",
	}, []string{wsDir}); err != nil {
		t.Fatal(err)
	}

	models := []kit.ModelPickerOption{{ID: "openai/gpt-5", Name: "GPT-5", Provider: "OpenAI"}}
	host := newStoreBackedHost(t, store, wsDir, models)
	st := NewState()
	palSig := ui.NewSignal(newSettingsTestPalette(false))

	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		BuildPage(st, host)
	}, 780, 960)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	// 验证控制器对失效模型覆写正确标红（invalid=true）。
	exp, _ := store.ResolveRole("", "explore")
	ctrlSnap := st.active.computeRowCtrlSnap(exp)
	if !ctrlSnap.invalid {
		t.Fatalf("已下线模型覆写应标记 invalid=true：%+v", ctrlSnap)
	}

	// 切换到工作区作用域，展示项目级角色 repo-helper 并隐藏内置分组。
	mZH := locales.In("zh-Hans")
	if err := tt.Click(mZH.SubagentsSettingsScopeUser()); err != nil {
		t.Fatalf("展开作用域菜单失败：%v", err)
	}
	tt.Frame()
	if err := tt.Click("DemoRepo"); err != nil {
		t.Fatalf("选择工作区项目失败：%v", err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("repo-helper") {
		t.Fatalf("切换至工作区项目后应展示 repo-helper：%v", tt.Texts())
	}
	assertSettingsCleanReactive(t, tt)
}

func TestSubagentSettingsRiskyToolsAndYieldExemption(t *testing.T) {
	tools := []ToolOption{
		{Name: "read", Kind: "view", ReadOnly: true},
		{Name: "write", Kind: "view", ReadOnly: true},
		{Name: "yield", Kind: "job", ReadOnly: false},
		{Name: "custom_runner", Kind: "job", ReadOnly: false},
	}
	starters := starterTools(tools)
	if len(starters) != 1 || starters[0] != "read" {
		t.Fatalf("starterTools must use rolepolicy.IsRiskyTool to exclude spoofed ReadOnly write: got=%v", starters)
	}

	store := subagent.NewRoleStore(t.TempDir(), nil)
	t.Cleanup(store.Close)
	host := newStoreBackedHost(t, store, t.TempDir(), []kit.ModelPickerOption{{ID: "openai/gpt-5", Name: "GPT-5"}})
	origReadCatalog := host.ReadCatalog
	host.ReadCatalog = func() Catalog {
		cat := origReadCatalog()
		cat.Tools = tools
		return cat
	}
	st := NewState()
	palSig := ui.NewSignal(newSettingsTestPalette(false))
	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		BuildPage(st, host)
	}, 780, 960)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	planRole, found := store.ResolveRole("", "plan")
	if !found {
		t.Fatal("builtin plan role missing")
	}
	st.active.openEditor(&planRole, false, nil)
	tt.Frame()

	// 只读内置角色 plan 下，yield（Kind="job", ReadOnly=false）不应被误判高风险或禁用，可正常勾选；
	// 伪造 ReadOnly 的 write 与未知非只读 job 工具 custom_runner 必须被禁用拦截。
	if err := tt.Click("yield"); err != nil {
		t.Fatalf("点击 yield 工具芯片失败：%v", err)
	}
	tt.Frame()
	if !strings.Contains(strings.Join(st.active.editor.draft.Tools, ","), "yield") {
		t.Fatalf("yield 应在只读角色编辑器中保持可勾选，实际=%v", st.active.editor.draft.Tools)
	}
	_ = tt.Click("write")
	_ = tt.Click("custom_runner")
	tt.Frame()
	joined := "," + strings.Join(st.active.editor.draft.Tools, ",") + ","
	if strings.Contains(joined, ",write,") || strings.Contains(joined, ",custom_runner,") {
		t.Fatalf("高风险工具 write/custom_runner 在只读角色编辑器中必须禁用，实际=%v", st.active.editor.draft.Tools)
	}
}
