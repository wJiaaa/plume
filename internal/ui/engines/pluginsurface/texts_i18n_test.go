// texts_i18n_test.go 验证 pluginsurface 及 widgets 通过 SetTextResolver 实现零重建动态切语，
// 并防回归快捷键录制提示不再按 placeholder 是否 ASCII 猜测语言。
package pluginsurface

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/ui/tokens/theme"
)

func testBilingualResolver(lang *ui.Signal[string]) TextResolver {
	zh := map[TextKey]string{
		TextValidationSummary:       "请检查必填字段与有效选项",
		TextValidationRequired:      "此项为必填",
		TextValidationRange:         "数值超出允许范围",
		TextValidationInvalidOption: "请选择有效选项",
		TextClose:                   "关闭",
		TextCancel:                  "取消",
		TextConfirm:                 "确认",
		TextInProgress:              "进行中",
		TextCopyCommand:             "复制命令",
		TextFilterModelsLabel:       "筛选模型",
		TextFilterModelsPlaceholder: "筛选模型名称或 ID…",
		TextClearFilter:             "清除筛选",
		TextNoMatchingModels:        "未找到匹配的模型",
		TextUnsavedChanges:          "有未保存的更改",
		TextRevert:                  "还原",
		TextShortcutRecordPrompt:    "点击录制快捷键",
		TextShortcutPressHint:       "按下快捷键…",
		TextShortcutClear:           "清除快捷键",
		TextEmptyData:               "暂无数据",
		TextSort:                    "排序",
		TextEmptyDiff:               "无变更内容",
		TextDiffExpandAll:           "全部展开",
		TextDiffCollapseAll:         "全部收起",
		TextDiffUnified:             "单栏",
		TextDiffSplit:               "分栏",
		TextDiffWrap:                "自动换行",
		TextDiffAnnotate:            "批注",
		TextDiffCopyPath:            "复制路径",
		TextDiffCopied:              "已复制",
		TextDiffCommentPlaceholder:  "输入行级批注…",
		TextDiffCommentSave:         "提交批注",
		TextSend:                    "发送",
		TextStop:                    "停止",
		TextShowPassword:            "显示密码",
		TextHidePassword:            "隐藏密码",
	}
	return func(key TextKey, arg string) string {
		if lang.Get() == "zh-Hans" {
			switch key {
			case TextPluginOwnerPrefix:
				return "插件 · " + arg
			case TextCopyCommandTooltip:
				return "复制 " + arg
			case TextDiffFileCount:
				return arg + " 个文件"
			}
			if v, ok := zh[key]; ok {
				return v
			}
		}
		return DefaultText(key, arg)
	}
}

func TestPluginsurfaceTextResolverDynamicLocaleSwitch(t *testing.T) {
	lang := ui.NewSignal("zh-Hans")
	st := NewState(func(_, _, _, _ string, _ uischema.ActionEvent) error { return nil })
	st.SetTextResolver(testBilingualResolver(lang))

	cardSurf := Surface{
		Owner: "com.acme.i18n", OwnerName: "Demo", Generation: "g1",
		SurfaceID: "card-1", Revision: 1,
		Document: uischema.Document{
			SchemaVersion: uischema.SchemaVersion,
			Slot:          uischema.SlotEnvSection,
			ID:            "env_card",
			Title:         "EnvCard",
			Nodes: []uischema.Node{
				{Kind: uischema.NodeProgress, Label: "Syncing", Indeterminate: true},
			},
		},
	}
	modalSurf := Surface{
		Owner: "com.acme.i18n", OwnerName: "Demo", Generation: "g1",
		SurfaceID: "modal-1", Revision: 1,
		Document: uischema.Document{
			SchemaVersion: uischema.SchemaVersion,
			Slot:          uischema.SlotModal,
			ID:            "modal_doc",
			Title:         "ModalTitle",
			Modal:         &uischema.ModalSpec{DismissActionID: "close_modal"},
			Nodes:         []uischema.Node{{Kind: uischema.NodeText, Text: "MainModal"}},
			SubDialog: &uischema.SubDialogSpec{
				ID:              "sub_1",
				Title:           "SubTitle",
				SubmitActionID:  "do_confirm",
				DismissActionID: "do_cancel",
				Nodes: []uischema.Node{
					{Kind: uischema.NodeInput, ID: "f1", Label: "Field1", Required: true},
				},
			},
		},
	}
	settingsSurf := Surface{
		Owner: "com.acme.i18n", OwnerName: "Demo", Generation: "g1",
		SurfaceID: "settings-1", Revision: 1,
		Document: uischema.Document{
			SchemaVersion: uischema.SchemaVersion,
			Slot:          uischema.SlotNativeSettings,
			ID:            "cfg_doc",
			Title:         "SettingsTitle",
			Nodes: []uischema.Node{
				{Kind: uischema.NodeKV, Key: "Status", Value: "OK", Tone: uischema.ToneSuccess},
				{Kind: uischema.NodeCallout, Tone: uischema.ToneWarning, Title: "AuthAlert", Text: "Run `demo login` to refresh"},
				{Kind: uischema.NodeDivider, Label: "TabMain"},
				{Kind: uischema.NodeToggle, ID: "opt_a", Label: "ToggleA", Value: false},
				{Kind: uischema.NodeButton, ID: "save_cfg", Label: "SaveCfg", Style: uischema.StylePrimary},
				{Kind: uischema.NodeDivider},
				{Kind: uischema.NodeBadge, Text: "Models", Tone: uischema.ToneNeutral},
				{Kind: uischema.NodeKV, Key: "Model 1", Value: "m1 · 128k"},
				{Kind: uischema.NodeKV, Key: "Model 2", Value: "m2 · 128k"},
				{Kind: uischema.NodeKV, Key: "Model 3", Value: "m3 · 128k"},
				{Kind: uischema.NodeKV, Key: "Model 4", Value: "m4 · 128k"},
				{Kind: uischema.NodeDivider, Label: "TabDiag"},
				{Kind: uischema.NodeKV, Key: "Latency", Value: "12 ms"},
			},
		},
	}
	pageSurf := Surface{
		Owner: "com.acme.i18n", OwnerName: "Demo", Generation: "g1",
		SurfaceID: "page-1", SlotID: "main", Revision: 1,
		Document: uischema.Document{
			SchemaVersion: uischema.SchemaVersion,
			Slot:          uischema.SlotPage,
			ID:            "page_doc",
			Title:         "PageTitle",
			Nodes: []uischema.Node{
				{
					Kind: uischema.NodeTable,
					Table: &uischema.TableSpec{
						Columns: []uischema.TableColumn{{ID: "c1", Title: "Col1"}},
					},
				},
				{
					Kind: uischema.NodeDiffView,
					DiffView: &uischema.DiffViewSpec{
						Mode:         "unified",
						LineActionID: "note_line",
						Files: []uischema.DiffFileSpec{{
							Path:   "a.go",
							Status: "modified",
							Patch:  "@@ -1,1 +1,1 @@\n-old()\n+new()\n",
						}},
					},
				},
				{
					Kind: uischema.NodeRichInput,
					RichInput: &uischema.RichInputSpec{
						ID:             "ri",
						SubmitActionID: "send_ri",
					},
				},
			},
		},
	}
	st.SetSurfaces([]Surface{cardSurf, modalSurf, settingsSurf, pageSurf})

	tt := ui.NewTester(func() {
		p := testPalette(false)
		theme.With(p, func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Gap(theme.Space8)).Children(func() {
				st.BuildSurfaceCard(cardSurf)
				st.BuildSubDialogBody(modalSurf, func() {})
				st.BuildNativeSettings("com.acme.i18n")
				st.BuildDeclarativeSurface("com.acme.i18n", "main", "page-1", uischema.SlotPage, "", nil)
			})
		})
	}, 1100, 1800)
	defer tt.Close()
	tt.Frame()

	// 触发设置脏态与空模型过滤态，并打开 Diff 行级批注输入条。
	if err := tt.Click("确认"); err != nil {
		t.Fatalf("click confirm to trigger validation error failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("ToggleA"); err != nil {
		t.Fatalf("click toggle failed: %v", err)
	}
	settingsKey := surfaceIdentityOf(settingsSurf)
	st.settingsUI[settingsKey].modelQuery.Set("no-such-model-xyz")
	tt.Frame()
	if err := tt.Click("a.go"); err != nil {
		t.Fatalf("click diff file header to focus/hover failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("a.go"); err != nil {
		t.Fatalf("click diff file header to re-open failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("批注"); err != nil {
		t.Fatalf("click diff annotate failed: %v", err)
	}
	tt.Frame()

	zhWant := []string{
		"插件 · Demo", "进行中", "关闭", "取消", "确认",
		"此项为必填", "请检查必填字段与有效选项",
		"复制命令", "未找到匹配的模型", "清除筛选", "有未保存的更改", "还原",
		"暂无数据", "1 个文件", "全部收起", "单栏", "分栏", "自动换行",
		"批注", "提交批注", "发送",
	}
	for _, want := range zhWant {
		if !tt.HasText(want) {
			t.Fatalf("zh-Hans frame missing %q in %q", want, tt.Texts())
		}
	}

	// 不重建视图树，直接切换语言信号：全部界面内置文案（含已显示的表单校验错误）必须零重建切至英文。
	lang.Set("en")
	tt.Frame()

	enWant := []string{
		"Plugin · Demo", "In progress", "Close", "Cancel", "Confirm",
		"This field is required", "Please check required fields and valid options",
		"Copy command", "No matching models found", "Clear filter", "Unsaved changes", "Revert",
		"No data", "1 files", "Collapse all", "Unified", "Split", "Word wrap",
		"Annotate", "Submit comment", "Send",
	}
	for _, want := range enWant {
		if !tt.HasText(want) {
			t.Fatalf("en frame missing %q in %q", want, tt.Texts())
		}
	}
	for _, staleZh := range zhWant {
		if tt.HasText(staleZh) {
			t.Fatalf("stale zh-Hans text %q remained after locale switch, texts=%q", staleZh, tt.Texts())
		}
	}

	assertCleanReactive(t, tt)
}

func TestShortcutControlFollowsTextResolverRegardlessOfASCIIPlaceholder(t *testing.T) {
	lang := ui.NewSignal("zh-Hans")
	st := NewState(nil)
	st.SetTextResolver(testBilingualResolver(lang))

	surf := Surface{
		Owner: "com.acme.hk", OwnerName: "Hotkey", Generation: "g1",
		SurfaceID: "hk-settings", Revision: 1,
		Document: uischema.Document{
			SchemaVersion: uischema.SchemaVersion,
			Slot:          uischema.SlotNativeSettings,
			ID:            "hk_doc",
			Title:         "Hotkeys",
			Nodes: []uischema.Node{
				{Kind: uischema.NodeShortcut, ID: "hk_ascii", Label: "CaptureKey", Placeholder: "Shortcut"},
				{Kind: uischema.NodeShortcut, ID: "hk_empty", Label: "DefaultPromptKey"},
			},
		},
	}
	st.SetSurfaces([]Surface{surf})

	tt := ui.NewTester(func() {
		p := testPalette(false)
		theme.With(p, func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
				st.BuildNativeSettings("com.acme.hk")
			})
		})
	}, 720, 420)
	defer tt.Close()
	tt.Frame()

	// 空占位符跟随中文解析器，而不是硬编码英文或中文。
	if !tt.HasText("点击录制快捷键") {
		t.Fatalf("expected localized record prompt, texts=%q", tt.Texts())
	}

	// 即便 placeholder 是纯 ASCII "Shortcut"，点击进入录制态也必须遵循当前中文 TextResolver。
	if err := tt.Click("Shortcut"); err != nil {
		t.Fatalf("click ascii-placeholder shortcut button failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("按下快捷键…") || tt.HasText("Press shortcut…") {
		t.Fatalf("recording hint must follow TextResolver instead of ASCII placeholder heuristic, texts=%q", tt.Texts())
	}

	// 录制态中途切换语言信号，录制提示与默认提示词应同步零重建切换为英文。
	lang.Set("en")
	tt.Frame()
	if !tt.HasText("Press shortcut…") || !tt.HasText("Click to record shortcut") {
		t.Fatalf("expected live switch to English shortcut hints, texts=%q", tt.Texts())
	}
	if tt.HasText("按下快捷键…") || tt.HasText("点击录制快捷键") {
		t.Fatalf("stale Chinese shortcut hints remained after locale switch, texts=%q", tt.Texts())
	}

	assertCleanReactive(t, tt)
}

func TestSecretInputPasswordRevealAndDynamicLocaleSwitch(t *testing.T) {
	lang := ui.NewSignal("zh-Hans")
	st := NewState(nil)
	st.SetTextResolver(testBilingualResolver(lang))

	surf := Surface{
		Owner: "com.acme.secret", OwnerName: "SecretDemo", Generation: "g1",
		SurfaceID: "secret-settings", Revision: 1,
		Document: uischema.Document{
			SchemaVersion: uischema.SchemaVersion,
			Slot:          uischema.SlotNativeSettings,
			ID:            "secret_doc",
			Title:         "Credentials",
			Nodes: []uischema.Node{
				{Kind: uischema.NodeInput, ID: "api_key", Label: "API Key", Value: "sk-demo-1234", Secret: true},
				{Kind: uischema.NodeInput, ID: "plain_note", Label: "Note", Value: "hello"},
			},
		},
	}
	st.SetSurfaces([]Surface{surf})

	tt := ui.NewTester(func() {
		p := testPalette(false)
		theme.With(p, func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
				st.BuildNativeSettings("com.acme.secret")
			})
		})
	}, 720, 420)
	defer tt.Close()
	tt.Frame()

	// 初始为掩码态，眼睛按钮可见且遵循中文解析器。
	if err := tt.Click("显示密码"); err != nil {
		t.Fatalf("click show-password button failed: %v", err)
	}
	tt.Frame()

	// 切至明文态后，无重建实时切换语言信号，按钮标签须同步切换为英文 Hide password。
	lang.Set("en")
	tt.Frame()
	if err := tt.Click("Hide password"); err != nil {
		t.Fatalf("click hide-password button after locale switch failed: %v", err)
	}
	tt.Frame()

	// 再次点回掩码态，应出现英文 Show password 按钮。
	if err := tt.Click("Show password"); err != nil {
		t.Fatalf("expected Show password button after masking again: %v", err)
	}
	tt.Frame()

	assertCleanReactive(t, tt)
}
