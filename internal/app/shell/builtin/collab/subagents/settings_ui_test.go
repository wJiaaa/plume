// settings_ui_test.go 覆盖子智能体设置页完整交互：作用域与去重、搜索过滤、内置自定义/恢复、
// 模型/思考下拉持久化、新建/编辑/形象选择/工具勾选、移入废纸篓确认、原地放弃确认与草稿留存。
package subagents

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func newSettingsTester(t *testing.T, h *uiTestHarness, darkSig *ui.Signal[bool]) *ui.Tester {
	t.Helper()
	tester := ui.NewTester(func() {
		ui.Dynamic(func() {
			pal := theme.Compute(darkSig.Get(), theme.AccentBlue, 0.6)
			pal.Reduced = true
			m := locales.In(ui.Current().Locale())
			ui.ScrollView().Key("settings-test-scroll").Style(
				s.Width(s.Fill), s.Height(s.Fill), s.Background(pal.Shell),
			).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(16)).Children(func() {
					h.plugin.BuildSettingsBody(pal, m)
				})
			})
			ui.Dynamic(func() {
				_ = h.app.Signals.Watch(kit.DomainOverlays)
				if h.plugin.HasSettingsOverlay() {
					h.plugin.BuildSettingsOverlays(pal, m)
				}
			})
		})
	}, 960, 760)
	tester.SetLocale("zh-Hans")
	return tester
}

func TestSettingsScopeFilteringOverridesAndModelThinking(t *testing.T) {
	h := newUITestHarness(t)
	// 添加两个指向同一目录的项目，验证名称按 " / " 去重合并。
	h.app.Projects = []project.Project{
		{ID: "p1", Name: "Alpha", Path: h.wsDir},
		{ID: "p2", Name: "Beta", Path: h.wsDir},
	}

	// 在用户目录覆盖内置角色 explore，并在项目目录新增一个自定义角色 proj-helper。
	homeDir, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	userAgents := filepath.Join(homeDir, ".plume", "agents")
	if err := os.MkdirAll(userAgents, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userAgents, "explore.md"), []byte("---\nname: explore\ndescription: Custom explorer\ntools: [read, grep]\n---\nExplore carefully.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wsAgents := filepath.Join(h.wsDir, ".plume", "agents")
	if err := os.MkdirAll(wsAgents, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsAgents, "proj-helper.md"), []byte("---\nname: proj-helper\ndescription: Project helper\ntools: [read]\n---\nHelp this project.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	darkSig := ui.NewSignal(false)
	tester := newSettingsTester(t, h, darkSig)
	tester.Frame()
	tester.Frame()

	// 1. 用户作用域下：explore 归入「已安装」并带「内置 · 已自定义」标记，共 1 个已安装 + 7 个内置。
	for _, want := range []string{"已安装", "内置智能体", "内置 · 已自定义", "Custom explorer"} {
		if !tester.HasText(want) {
			t.Fatalf("user scope missing %q; texts=%q", want, tester.Texts())
		}
	}
	joinedUser := strings.Join(tester.Texts(), "\n")
	if strings.Index(joinedUser, "explore") > strings.Index(joinedUser, "内置智能体") {
		t.Fatalf("expected user-customized explore under Installed before Built-in; order:\n%s", joinedUser)
	}

	// 2. 打开作用域下拉菜单：同路径项目合并为 "Alpha / Beta"，切换至项目作用域。
	if err := tester.Click("查看的项目"); err != nil {
		t.Fatalf("click scope button failed: %v", err)
	}
	tester.Frame()
	if !tester.HasText("Alpha / Beta") {
		t.Fatalf("expected merged project choice 'Alpha / Beta'; texts=%q", tester.Texts())
	}
	if err := tester.Click("Alpha / Beta"); err != nil {
		t.Fatalf("select merged project scope failed: %v", err)
	}
	tester.Frame()
	tester.Frame()

	// 项目作用域下：proj-helper 在「已安装」并带「项目」标签；用户层覆盖的 explore 归回「内置智能体」且仍保留「内置 · 已自定义」。
	joinedProj := strings.Join(tester.Texts(), "\n")
	if !tester.HasText("proj-helper") || !tester.HasText("内置 · 已自定义") {
		t.Fatalf("project scope missing expected entries; texts=%q", tester.Texts())
	}
	if strings.Index(joinedProj, "proj-helper") > strings.Index(joinedProj, "内置智能体") {
		t.Fatalf("expected proj-helper in Installed section; order:\n%s", joinedProj)
	}
	if strings.Index(joinedProj, "explore") < strings.Index(joinedProj, "内置智能体") {
		t.Fatalf("expected user-customized explore moved into Built-in section on project scope; order:\n%s", joinedProj)
	}

	// 3. 搜索过滤：搜工具名 grep 仅命中包含该工具的角色，搜不存在关键词显示空态卡片。
	h.plugin.settings.setQuery("proj-helper")
	tester.Frame()
	if !tester.HasText("proj-helper") || tester.HasText("verify") {
		t.Fatalf("search filter mismatch; texts=%q", tester.Texts())
	}
	h.plugin.settings.setQuery("no-such-agent-xyz")
	tester.Frame()
	if !tester.HasText("没有找到智能体") {
		t.Fatalf("expected empty search state; texts=%q", tester.Texts())
	}
	h.plugin.settings.setQuery("")
	tester.Frame()

	// 4. 模型与思考档位下拉：Claude Sonnet 支持思考（显示思考触发器），选择「高」持久化；切到 GPT-5（不支持思考）后思考触发器消失且思考覆盖清空。
	if !tester.HasText("默认 · 中") {
		t.Fatalf("expected thinking trigger for thinking-capable inherited model; texts=%q", tester.Texts())
	}
	if err := tester.Click("general 默认 · 中"); err != nil {
		t.Fatalf("open thinking menu failed: %v", err)
	}
	tester.Frame()
	if err := tester.Click("高"); err != nil {
		t.Fatalf("select high thinking failed: %v", err)
	}
	tester.Frame()
	if ch, ok := h.plugin.Registry().Store().Choice("general"); !ok || ch.Thinking != "high" {
		t.Fatalf("expected general thinking=high persisted, got ok=%v ch=%+v", ok, ch)
	}

	// 切换 general 的模型为不支持思考的 GPT-5，应持久化 Model=gpt-5 且清空 Thinking。
	if err := tester.Click("general 跟随主会话 · Claude Sonnet"); err != nil {
		t.Fatalf("open general model menu failed: %v", err)
	}
	tester.Frame()
	if err := tester.Click("GPT-5"); err != nil {
		t.Fatalf("select GPT-5 failed: %v", err)
	}
	tester.Frame()
	if ch, ok := h.plugin.Registry().Store().Choice("general"); !ok || ch.Model != "gpt-5" || ch.Thinking != "" {
		t.Fatalf("expected model=gpt-5 and thinking cleared, got ok=%v ch=%+v", ok, ch)
	}
	if tester.HasText("general 默认") {
		t.Fatalf("non-thinking model GPT-5 should hide thinking trigger; texts=%q", tester.Texts())
	}

	// 暗色主题渲染验证零 panic。
	darkSig.Set(true)
	tester.Frame()
	tester.Frame()
	assertCleanReactive(t, tester)
}

func TestSettingsEditorCreateEditRestoreDeleteAndDrafts(t *testing.T) {
	h := newUITestHarness(t)
	var trashed []string
	h.app.Host.TrashPathFn = func(path string) error {
		trashed = append(trashed, path)
		return os.Remove(path)
	}

	darkSig := ui.NewSignal(false)
	tester := newSettingsTester(t, h, darkSig)
	tester.Frame()
	tester.Frame()

	// 1. 新建自定义智能体：打开编辑器 -> 填写名称/用途/指令、随机换形象、打开形象选择器并切颜色、勾选 bash -> 保存。
	if err := tester.Click("新建"); err != nil {
		t.Fatalf("click New button failed: %v", err)
	}
	tester.Frame()
	if !tester.HasText("新建子智能体") || !h.plugin.HasSettingsOverlay() {
		t.Fatalf("expected new subagent editor dialog; texts=%q", tester.Texts())
	}

	ed := h.plugin.settings.editor
	if ed == nil {
		t.Fatal("expected editor state initialized")
	}
	origAvatar := ed.draft.Avatar
	if err := tester.Click("随机换一个"); err != nil {
		t.Fatalf("click shuffle avatar failed: %v", err)
	}
	tester.Frame()
	if ed.draft.Avatar == origAvatar {
		t.Fatalf("shuffle should pick a different avatar from %q", origAvatar)
	}
	if err := tester.Click("换个形象"); err != nil {
		t.Fatalf("open avatar picker failed: %v", err)
	}
	tester.Frame()
	for _, want := range []string{"形状", "颜色", "多态表情预览", "AI 卵石", "小幽灵", "3D 方块", "像素机器人", "思考"} {
		if !tester.HasText(want) {
			t.Fatalf("expected 4-family avatar picker text %q; texts=%q", want, tester.Texts())
		}
	}
	// 点击切换预览态为「思考」并切换家族为「3D 方块」，验证即时响应且未误关编辑器。
	if err := tester.Click("思考"); err != nil {
		t.Fatalf("click preview state thinking failed: %v", err)
	}
	tester.Frame()
	if ed.previewStateSig.Peek() != "thinking" {
		t.Fatalf("expected preview state thinking, got %q", ed.previewStateSig.Peek())
	}
	if err := tester.Click("3D 方块"); err != nil {
		t.Fatalf("click cube family failed: %v", err)
	}
	tester.Frame()
	if !strings.HasPrefix(ed.draft.Avatar, "cube-") {
		t.Fatalf("expected draft avatar switched to cube family, got %q", ed.draft.Avatar)
	}
	// 关闭形象选择器（点击形象按钮收起），测试 BlockClose 未误关编辑器。
	if err := tester.Click("换个形象"); err != nil {
		t.Fatalf("close avatar picker failed: %v", err)
	}
	tester.Frame()
	if h.plugin.settings.editor == nil {
		t.Fatal("closing avatar picker must not dismiss editor dialog")
	}

	// 填写表单并勾选自定义工具 bash。
	ed.draft.Name = "doc-auditor"
	ed.nameSig.Set("doc-auditor")
	ed.draft.Description = "Audit technical docs"
	ed.descSig.Set("Audit technical docs")
	ed.draft.Prompt = "Verify documentation accuracy against source code."
	ed.promptSig.Set("Verify documentation accuracy against source code.")
	tester.Frame()
	if err := tester.Click("bash"); err != nil {
		t.Fatalf("toggle bash tool checkbox failed: %v", err)
	}
	tester.Frame()

	// 2. 验证脏草稿点「取消」弹出原地放弃确认条，点「继续编辑」保留；ResetSettingsOverlays（离开设置页）保留草稿。
	if err := tester.Click("取消"); err != nil {
		t.Fatalf("click cancel on dirty editor failed: %v", err)
	}
	tester.Frame()
	if !tester.HasText("还有未保存的改动") || !tester.HasText("放弃改动") {
		t.Fatalf("expected in-place discard confirmation bar; texts=%q", tester.Texts())
	}
	if err := tester.Click("继续编辑"); err != nil {
		t.Fatalf("click keep editing failed: %v", err)
	}
	tester.Frame()
	if tester.HasText("还有未保存的改动") {
		t.Fatal("expected discard bar dismissed after keep editing")
	}

	// 离开设置页（ResetSettingsOverlays）暂存草稿，再次点击「新建」应恢复草稿内容。
	h.plugin.ResetSettingsOverlays()
	tester.Frame()
	if h.plugin.HasSettingsOverlay() {
		t.Fatal("ResetSettingsOverlays must close active overlays")
	}
	if err := tester.Click("新建"); err != nil {
		t.Fatalf("reopen New editor failed: %v", err)
	}
	tester.Frame()
	if h.plugin.settings.editor == nil || h.plugin.settings.editor.draft.Name != "doc-auditor" {
		t.Fatalf("expected stashed draft restored on reopen, got %+v", h.plugin.settings.editor)
	}

	// 3. 点击「保存」写入 ~/.plume/agents/doc-auditor.md 并出现在已安装列表。
	if err := tester.Click("保存"); err != nil {
		t.Fatalf("click save failed: %v", err)
	}
	tester.Frame()
	tester.Frame()

	homeDir, _ := os.UserHomeDir()
	savedPath := filepath.Join(homeDir, ".plume", "agents", "doc-auditor.md")
	if _, err := os.Stat(savedPath); err != nil {
		t.Fatalf("expected saved definition file %s: %v", savedPath, err)
	}
	if !tester.HasText("doc-auditor") || !tester.HasText("已保存，下次派发时生效") {
		t.Fatalf("expected saved agent and notice in list; texts=%q", tester.Texts())
	}

	// 4. 删除自定义智能体：点击删除图标 -> 弹出确认框 -> 确认后调用 TrashPathFn 移入废纸篓。
	if err := tester.Click("删除 doc-auditor"); err != nil {
		t.Fatalf("click delete doc-auditor failed: %v", err)
	}
	tester.Frame()
	if !tester.HasText("删除子智能体「doc-auditor」？") {
		t.Fatalf("expected delete confirm dialog; texts=%q", tester.Texts())
	}
	if err := tester.Click("移到废纸篓"); err != nil {
		// Linux/Windows 上为「移到回收站」
		if err2 := tester.Click("移到回收站"); err2 != nil {
			t.Fatalf("confirm move to trash failed: %v / %v", err, err2)
		}
	}
	tester.Frame()
	if len(trashed) != 1 || trashed[0] != savedPath {
		t.Fatalf("expected %s moved to trash via TrashPathFn, got %v", savedPath, trashed)
	}

	// 5. 编辑内置智能体 explore -> 落盘为用户自定义版本 -> 点击恢复按钮直接通过 TrashPathFn 恢复内置。
	if err := tester.Click("编辑 explore"); err != nil {
		t.Fatalf("click edit builtin explore failed: %v", err)
	}
	tester.Frame()
	if !tester.HasText("编辑 @explore") || !tester.HasText("保存为你的自定义版本，内置原版仍可恢复。") {
		t.Fatalf("expected builtin edit dialog subtitle; texts=%q", tester.Texts())
	}
	h.plugin.settings.editor.draft.Description = "My custom explore"
	h.plugin.settings.editor.descSig.Set("My custom explore")
	if err := tester.Click("保存"); err != nil {
		t.Fatalf("save builtin override failed: %v", err)
	}
	tester.Frame()
	tester.Frame()
	if !tester.HasText("内置 · 已自定义") {
		t.Fatalf("expected customized badge after editing builtin; texts=%q", tester.Texts())
	}

	if err := tester.Click("恢复 explore 的内置指令"); err != nil {
		t.Fatalf("click restore builtin failed: %v", err)
	}
	tester.Frame()
	if tester.HasText("内置 · 已自定义") {
		t.Fatalf("expected customized badge removed after restore; texts=%q", tester.Texts())
	}
	if len(trashed) != 2 {
		t.Fatalf("expected restore to move override to trash via TrashPathFn, got %v", trashed)
	}

	// 暗色模式完整冒烟。
	darkSig.Set(true)
	tester.Frame()
	tester.Frame()
	assertCleanReactive(t, tester)
}

func TestSettingsAgentsAndPickerVisualSnapshot(t *testing.T) {
	outDir := os.Getenv("PLUME_MASCOT_GALLERY_DIR")
	if outDir == "" {
		return
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	save := func(name string, tt *ui.Tester) {
		t.Helper()
		f, err := os.Create(filepath.Join(outDir, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, tt.Image()); err != nil {
			_ = f.Close()
			t.Fatal(err)
		}
		_ = f.Close()
	}

	for _, dark := range []bool{false, true} {
		suffix := "light"
		if dark {
			suffix = "dark"
		}
		h := newUITestHarness(t)
		darkSig := ui.NewSignal(dark)
		tt := newSettingsTester(t, h, darkSig)
		tt.SetScale(2)
		tt.Frame()
		tt.Frame()
		save("settings_list_"+suffix+".png", tt)

		if err := tt.Click("编辑 plan"); err != nil {
			t.Fatalf("open plan editor: %v", err)
		}
		tt.Frame()
		if err := tt.Click("换个形象"); err != nil {
			t.Fatalf("open avatar picker: %v", err)
		}
		tt.Frame()
		_ = tt.Click("思考")
		tt.Frame()
		save("settings_picker_"+suffix+".png", tt)
	}
}
