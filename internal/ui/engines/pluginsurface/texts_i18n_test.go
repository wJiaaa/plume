// texts_i18n_test.go 验证 pluginsurface 通过 SetTextResolver 实现零重建动态切语。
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
		TextValidationInvalidOption: "请选择有效选项",
		TextInProgress:              "进行中",
		TextCopyCommand:             "复制命令",
		TextFilterModelsLabel:       "筛选模型",
		TextFilterModelsPlaceholder: "筛选模型名称或 ID…",
		TextClearFilter:             "清除筛选",
		TextNoMatchingModels:        "未找到匹配的模型",
		TextUnsavedChanges:          "有未保存的更改",
		TextRevert:                  "还原",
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
				{Kind: uischema.NodeInput, ID: "f1", Label: "Field1", Required: true},
				{Kind: uischema.NodeButton, ID: "submit_card", Label: "SubmitCard", Style: uischema.StylePrimary},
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
	st.SetSurfaces([]Surface{cardSurf, settingsSurf})

	tt := ui.NewTester(func() {
		p := testPalette(false)
		theme.Bind(theme.StaticReader(p))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Gap(theme.Space8)).Children(func() {
			st.BuildSurfaceCard(cardSurf)
			st.BuildNativeSettings("com.acme.i18n")
		})
	}, 1100, 1200)
	defer tt.Close()
	tt.Frame()

	// 触发必填校验错误、设置脏态与空模型过滤态。
	if err := tt.Click("SubmitCard"); err != nil {
		t.Fatalf("click submit to trigger validation error failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("ToggleA"); err != nil {
		t.Fatalf("click toggle failed: %v", err)
	}
	settingsKey := surfaceIdentityOf(settingsSurf)
	st.settingsUI[settingsKey].modelQuery.Set("no-such-model-xyz")
	tt.Frame()

	zhWant := []string{
		"插件 · Demo", "进行中",
		"此项为必填", "请检查必填字段与有效选项",
		"复制命令", "未找到匹配的模型", "清除筛选", "有未保存的更改", "还原",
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
		"Plugin · Demo", "In progress",
		"This field is required", "Please check required fields and valid options",
		"Copy command", "No matching models found", "Clear filter", "Unsaved changes", "Revert",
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
		theme.Bind(theme.StaticReader(p))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
			st.BuildNativeSettings("com.acme.secret")
		})
	}, 720, 420)
	defer tt.Close()
	tt.Frame()

	// 聚焦密码输入框并键入前缀，验证点击眼睛按钮切换显隐时零重建、保焦点且不误清 composingFn。
	if err := tt.Click("API Key"); err != nil {
		t.Fatalf("click secret input failed: %v", err)
	}
	tt.Type("-a")
	tt.Frame()
	if !tt.Focused("API Key") {
		t.Fatal("expected API Key input to hold focus before reveal toggle")
	}
	draft := findSingleDraftForDoc(t, st, "com.acme.secret", "secret_doc")
	if draft == nil {
		t.Fatal("expected mounted draft for secret_doc")
	}
	apiField := draft.fields[draftFieldKey{id: "api_key", kind: uischema.NodeInput}]
	if apiField == nil || apiField.composingFn == nil {
		t.Fatal("expected permanent composing probe bound on secret input")
	}

	remakesBefore := len(tt.Remakes())
	// 初始为掩码态，眼睛按钮可见且遵循中文解析器。
	if err := tt.Click("显示密码"); err != nil {
		t.Fatalf("click show-password button failed: %v", err)
	}
	tt.Frame()
	for _, r := range tt.Remakes()[remakesBefore:] {
		if r.Remade() {
			t.Fatalf("toggling password reveal must not remake controls: %s made %d (%s)", r.At, r.Made, r.Cause)
		}
	}
	if !tt.Focused("API Key") {
		t.Fatal("KeepFocus eye button must leave focus on API Key input")
	}
	if apiField.composingFn == nil {
		t.Fatal("toggling password reveal must not clear composingFn via cleanup race")
	}
	tt.Type("-b")
	tt.Frame()
	if got := apiField.textSig.Peek(); got != "sk-demo-1234-a-b" {
		t.Fatalf("continued typing after reveal toggle = %q, want %q", got, "sk-demo-1234-a-b")
	}

	// 切至明文态后，无重建实时切换语言信号，按钮标签须同步切换为英文 Hide password。
	remakesBefore = len(tt.Remakes())
	lang.Set("en")
	tt.Frame()
	if err := tt.Click("Hide password"); err != nil {
		t.Fatalf("click hide-password button after locale switch failed: %v", err)
	}
	tt.Frame()
	if !tt.Focused("API Key") || apiField.composingFn == nil {
		t.Fatal("masking password again must preserve focus and composing probe")
	}

	// 再次点回掩码态，应出现英文 Show password 按钮且全程零重建。
	if err := tt.Click("Show password"); err != nil {
		t.Fatalf("expected Show password button after masking again: %v", err)
	}
	tt.Frame()
	for _, r := range tt.Remakes()[remakesBefore:] {
		if r.Remade() {
			t.Fatalf("password mask/locale toggles must not remake controls: %s made %d (%s)", r.At, r.Made, r.Cause)
		}
	}

	assertCleanReactive(t, tt)
}
