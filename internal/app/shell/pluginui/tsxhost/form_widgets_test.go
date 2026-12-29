// form_widgets_test.go 验证 tsxhost 暴露的 PlumeSlider、PlumeTextField（单行/多行/行内）、PlumeSelect 与 PlumeNumberField 交互闭环。
package tsxhost

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/ui/tokens/theme"
)

func TestPlumeFormWidgetsInteractionAndSync(t *testing.T) {
	src := `
import { Column, Row, Text, createSignal } from "mygo/ui"
import {
  PlumeSlider,
  PlumeTextField,
  PlumeSelect,
  PlumeNumberField,
} from "mygo/go"

export default function FormShowcase() {
  const [sliderVal, setSliderVal] = createSignal(24)
  const [name, setName] = createSignal("Morning Audit")
  const [prompt, setPrompt] = createSignal("Check diffs")
  const [inlineTitle, setInlineTitle] = createSignal("Daily Check")
  const [hour, setHour] = createSignal("09")
  const [interval, setInterval] = createSignal(30)
  const [submitted, setSubmitted] = createSignal("none")

  return (
    <Column style={{ width: "fill", gap: 8, padding: 12 }}>
      <Text>{() => "state:" + sliderVal() + "|" + name() + "|" + prompt() + "|" + inlineTitle() + "|" + hour() + "|" + interval() + "|" + submitted()}</Text>
      <PlumeSlider
        key="test-slider"
        label="Opacity"
        value={() => sliderVal()}
        min={5}
        max={65}
        step={1}
        onPreview={(v: number) => setSliderVal(Math.round(v))}
        onCommit={(v: number) => setSliderVal(Math.round(v))}
      />
      <PlumeTextField
        key="test-single"
        label="Skin Name"
        value={() => name()}
        placeholder="Enter name"
        focusAccent
        onChange={(v: string) => setName(v)}
        onSubmit={(v: string) => setSubmitted("single:" + v)}
      />
      <PlumeTextField
        key="test-multi"
        label="Prompt Area"
        value={() => prompt()}
        multiline
        minLines={2}
        maxLines={4}
        onChange={(v: string) => setPrompt(v)}
      />
      <Row style={{ width: "fill", align: "center", gap: 6 }}>
        <PlumeTextField
          key="test-inline"
          label="Task Title"
          prefixIcon="clock"
          inline
          value={() => inlineTitle()}
          onChange={(v: string) => setInlineTitle(v)}
          onSubmit={(v: string) => setSubmitted("inline:" + v)}
        />
      </Row>
      <Row style={{ width: "fill", align: "center", gap: 8 }}>
        <PlumeSelect
          key="test-select"
          label="Run Hour"
          value={() => hour()}
          options="08,09,10"
          width={68}
          menuWidth={96}
          monospace
          onChange={(v: string) => setHour(v)}
        />
        <PlumeNumberField
          key="test-num"
          label="Interval"
          value={() => interval()}
          min={1}
          max={1440}
          step={5}
          width={76}
          unit="min"
          onChange={(v: number) => setInterval(Math.round(v))}
        />
      </Row>
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"FormShowcase.tsx": src})
	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-1", assets, pluginID == "com.plumeai.form-test"
			},
			MountUI: func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
				return nil, "inst-1", nil
			},
			Locale: func() string { return "en" },
		},
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.plumeai.form-test",
		Origin:     "local",
		Generation: "gen-1",
		SurfaceID:  "ext:com.plumeai.form-test:page",
		SlotID:     "page",
		SlotKind:   pluginapi.UISlotPage,
		UISlot:     uischema.SlotPage,
		Entry:      "ui/FormShowcase.tsx",
		Title:      "Forms",
	}

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal)
		ctrl.Render(spec, true)
	}, 640, 480)
	defer tt.Close()

	if !tt.HasText("state:24|Morning Audit|Check diffs|Daily Check|09|30|none") {
		t.Fatalf("unexpected initial form state; texts=%q", tt.Texts())
	}

	// 1. 测试 PlumeSelect 下拉弹出与选项点击同步回 TSX 信号。
	if err := tt.Click("Run Hour"); err != nil {
		t.Fatalf("click Run Hour select: %v", err)
	}
	tt.Frame()
	if err := tt.Click("10"); err != nil {
		t.Fatalf("click option 10: %v", err)
	}
	tt.Frame()
	if !tt.HasText("|10|30|") {
		t.Fatalf("expected PlumeSelect to update hour to 10; texts=%q", tt.Texts())
	}

	// 2. 测试 PlumeNumberField 步进按钮增量更新（30 + 5 = 35）。
	if err := tt.Click("Interval +"); err != nil {
		t.Fatalf("click Interval +: %v", err)
	}
	tt.Frame()
	if !tt.HasText("|10|35|") {
		t.Fatalf("expected PlumeNumberField stepper to update interval to 35; texts=%q", tt.Texts())
	}

	// 3. 验证单行输入框聚焦键入与回车提交。
	if err := tt.Click("Skin Name"); err != nil {
		t.Fatalf("focus Skin Name: %v", err)
	}
	tt.Type("!")
	tt.Key(0, ui.KeyEnter)
	tt.Advance(50 * time.Millisecond)
	if !tt.HasText("single:Morning Audit!") {
		t.Fatalf("expected PlumeTextField typing & submit synced; texts=%q", tt.Texts())
	}

	// 4. 验证行内标题输入框键入与回车提交。
	if err := tt.Click("Task Title"); err != nil {
		t.Fatalf("focus Task Title: %v", err)
	}
	tt.Type(" 2")
	tt.Key(0, ui.KeyEnter)
	tt.Advance(50 * time.Millisecond)
	if !tt.HasText("inline:Daily Check 2") {
		t.Fatalf("expected inline PlumeTextField typing & submit synced; texts=%q", tt.Texts())
	}
}

func TestPlumeConfirmDialogAndSectionCardAndSegmentedHeight(t *testing.T) {
	src := `
import { Column, Row, Text, For, createSignal } from "mygo/ui"
import {
  PlumeCard,
  PlumeButton,
  PlumeIconButton,
  PlumeSegmented,
  PlumeConfirmDialog,
} from "mygo/go"

export default function DialogAndCardDemo() {
  const [open, setOpen] = createSignal(false)
  const [status, setStatus] = createSignal("idle")
  const [focused, setFocused] = createSignal(false)
  const [kind, setKind] = createSignal("daily")
  const [ids] = createSignal(["t1"])

  return (
    <Column style={{ width: "fill", gap: 12, padding: 12 }}>
      <Text>{() => "status:" + status() + "|kind:" + kind()}</Text>
      <Row style={{ gap: 8, align: "center" }}>
        <PlumeIconButton icon="plus" label="Add" tone="outline" size={26} iconSize={13} onClick={() => setFocused(!focused())} />
        <PlumeButton text="Ask Delete" tone="danger" size="sm" onClick={() => setOpen(true)} />
      </Row>
      <For each={ids()}>
        {(id: string) => (
          <PlumeCard key={"card-" + id} variant="settings" flush dividers focused={() => focused()}>
            <Row style={{ width: "fill", padding: [12, 16, 12, 16], align: "center" }}>
              <Text>Header</Text>
            </Row>
            <Row style={{ width: "fill", padding: [12, 16, 12, 16], align: "center", gap: 12 }}>
              <PlumeSegmented
                key="seg-kind"
                labels="Daily,Every"
                selected={() => (kind() === "interval" ? 1 : 0)}
                fillWidth={false}
                onChange={(idx: number) => setKind(idx === 1 ? "interval" : "daily")}
              />
            </Row>
          </PlumeCard>
        )}
      </For>
      <PlumeConfirmDialog
        key="demo-del"
        open={() => open()}
        title="Delete Task?"
        detail="This task will stop running."
        cancelLabel="Cancel"
        confirmLabel="Confirm Delete"
        confirmTone="danger"
        onCancel={() => {
          setOpen(false)
          setStatus("cancelled")
        }}
        onConfirm={() => {
          setOpen(false)
          setStatus("deleted")
        }}
      />
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"DialogAndCardDemo.tsx": src})
	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-1", assets, pluginID == "com.plumeai.dialog-test"
			},
			MountUI: func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
				return nil, "inst-1", nil
			},
			Locale: func() string { return "en" },
		},
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.plumeai.dialog-test",
		Origin:     "local",
		Generation: "gen-1",
		SurfaceID:  "ext:com.plumeai.dialog-test:page",
		SlotID:     "page",
		SlotKind:   pluginapi.UISlotPage,
		UISlot:     uischema.SlotPage,
		Entry:      "ui/DialogAndCardDemo.tsx",
		Title:      "Dialog",
	}

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal)
		ctrl.Render(spec, true)
	}, 640, 480)
	defer tt.Close()

	// 校验非 compact 的 PlumeSegmented 选项高度为标准 26px（compact 为 20px，外框总高 30px）。
	if r, ok := tt.Find("Daily"); !ok || r.H < 25 || r.H > 27 {
		t.Fatalf("expected non-compact PlumeSegmented option height ~26px, got ok=%v rect=%+v", ok, r)
	}
	if err := tt.Click("Every"); err != nil {
		t.Fatalf("click Every: %v", err)
	}
	tt.Advance(40 * time.Millisecond)
	if !tt.HasText("kind:interval") {
		t.Fatalf("expected kind switched to interval; texts=%q", tt.Texts())
	}

	// 打开原生窗口级确认弹窗并验证 Escape 关闭。
	if err := tt.Click("Ask Delete"); err != nil {
		t.Fatalf("click Ask Delete: %v", err)
	}
	tt.Advance(50 * time.Millisecond)
	if !tt.HasText("Delete Task?") || !tt.HasText("This task will stop running.") {
		t.Fatalf("expected PlumeConfirmDialog rendered; texts=%q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(260 * time.Millisecond)
	if !tt.HasText("status:cancelled") || tt.HasText("Delete Task?") {
		t.Fatalf("expected Escape to cancel and close PlumeConfirmDialog; texts=%q", tt.Texts())
	}

	// 再次打开并点击确认按钮。
	if err := tt.Click("Ask Delete"); err != nil {
		t.Fatalf("click Ask Delete #2: %v", err)
	}
	tt.Advance(50 * time.Millisecond)
	if err := tt.Click("Confirm Delete"); err != nil {
		t.Fatalf("click Confirm Delete: %v", err)
	}
	tt.Advance(260 * time.Millisecond)
	if !tt.HasText("status:deleted") || tt.HasText("Delete Task?") {
		t.Fatalf("expected Confirm Delete to confirm and close dialog; texts=%q", tt.Texts())
	}
}

func TestPlumeDialogWithChildrenAndScrollView(t *testing.T) {
	src := `
import { Column, Text, createSignal } from "mygo/ui"
import {
  PlumeDialog,
  PlumeScrollView,
  PlumeButton,
  PlumeTextField,
} from "mygo/go"

export default function FormDialogDemo() {
  const [open, setOpen] = createSignal(false)
  const [name, setName] = createSignal("Tokyo")
  const [saved, setSaved] = createSignal("none")

  return (
    <Column style={{ width: "fill", height: "fill", padding: 12, gap: 8 }}>
      <Text>{() => "saved:" + saved()}</Text>
      <PlumeButton text="Open Save" tone="primary" size="sm" onClick={() => setOpen(true)} />
      <PlumeScrollView key="demo-scroll">
        <Column style={{ width: "fill", gap: 6 }}>
          <Text>Scrollable Content</Text>
        </Column>
      </PlumeScrollView>
      <PlumeDialog
        key="save-dlg"
        open={() => open()}
        title="Save Look"
        closeLabel="Dismiss Dialog"
        cancelLabel="Cancel"
        confirmLabel="Save Now"
        confirmTone="primary"
        confirmDisabled={() => name().trim().length === 0}
        onClose={() => setOpen(false)}
        onConfirm={() => {
          setSaved(name())
          setOpen(false)
        }}
      >
        <Text style={{ fontSize: 12, color: "textMuted" }}>Pick a display name.</Text>
        <PlumeTextField
          key="dlg-name-in"
          label="Look Name"
          value={() => name()}
          focusAccent
          onChange={(v: string) => setName(v)}
        />
      </PlumeDialog>
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"FormDialogDemo.tsx": src})
	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-1", assets, pluginID == "com.plumeai.dlg-child"
			},
			MountUI: func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
				return nil, "inst-1", nil
			},
			Locale: func() string { return "en" },
		},
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.plumeai.dlg-child",
		Origin:     "local",
		Generation: "gen-1",
		SurfaceID:  "ext:com.plumeai.dlg-child:page",
		SlotID:     "page",
		SlotKind:   pluginapi.UISlotPage,
		UISlot:     uischema.SlotPage,
		Entry:      "ui/FormDialogDemo.tsx",
		Title:      "Dialog",
	}

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal)
		ctrl.Render(spec, true)
	}, 640, 480)
	defer tt.Close()

	if !tt.HasText("Scrollable Content") {
		t.Fatalf("expected PlumeScrollView content; texts=%q", tt.Texts())
	}
	if err := tt.Click("Open Save"); err != nil {
		t.Fatalf("click Open Save: %v", err)
	}
	tt.Advance(50 * time.Millisecond)
	if !tt.HasText("Save Look") || !tt.HasText("Pick a display name.") {
		t.Fatalf("expected PlumeDialog title and children; texts=%q", tt.Texts())
	}

	// 验证右上角 × 按钮可关闭弹窗。
	if err := tt.Click("Dismiss Dialog"); err != nil {
		t.Fatalf("click close icon: %v", err)
	}
	tt.Advance(260 * time.Millisecond)
	if tt.HasText("Save Look") {
		t.Fatalf("expected PlumeDialog closed by X icon; texts=%q", tt.Texts())
	}

	// 再次打开并在子 PlumeTextField 输入后点击确认保存。
	if err := tt.Click("Open Save"); err != nil {
		t.Fatalf("click Open Save #2: %v", err)
	}
	tt.Advance(50 * time.Millisecond)
	if err := tt.Click("Look Name"); err != nil {
		t.Fatalf("click Look Name: %v", err)
	}
	tt.Type(" Night")
	tt.Frame()
	if err := tt.Click("Save Now"); err != nil {
		t.Fatalf("click Save Now: %v", err)
	}
	tt.Advance(260 * time.Millisecond)
	if !tt.HasText("saved:Tokyo Night") || tt.HasText("Save Look") {
		t.Fatalf("expected PlumeDialog saved updated text and closed; texts=%q", tt.Texts())
	}
}

func TestPlumeTextFieldMonospaceModesAndTypeDefs(t *testing.T) {
	src := `
import { Column, Text, createSignal } from "mygo/ui"
import { PlumeTextField } from "mygo/go"

export default function MonoFieldsDemo() {
  const [cmd, setCmd] = createSignal("echo hi")
  const [script, setScript] = createSignal("set -e")
  const [inlineCmd, setInlineCmd] = createSignal("npm test")

  return (
    <Column style={{ width: "fill", gap: 8, padding: 12 }}>
      <Text>{() => "mono:" + cmd() + "|" + script() + "|" + inlineCmd()}</Text>
      <PlumeTextField
        key="mono-single"
        label="Command"
        value={() => cmd()}
        monospace={true}
        onChange={(v: string) => setCmd(v)}
      />
      <PlumeTextField
        key="mono-multi"
        label="Script"
        value={() => script()}
        multiline
        minLines={2}
        maxLines={4}
        monospace={true}
        onChange={(v: string) => setScript(v)}
      />
      <PlumeTextField
        key="mono-inline"
        label="Inline Command"
        value={() => inlineCmd()}
        inline
        monospace={true}
        onChange={(v: string) => setInlineCmd(v)}
      />
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"MonoFieldsDemo.tsx": src})
	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-1", assets, pluginID == "com.plumeai.mono-test"
			},
			MountUI: func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
				return nil, "inst-1", nil
			},
			Locale: func() string { return "en" },
		},
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.plumeai.mono-test",
		Origin:     "local",
		Generation: "gen-1",
		SurfaceID:  "ext:com.plumeai.mono-test:page",
		SlotID:     "page",
		SlotKind:   pluginapi.UISlotPage,
		UISlot:     uischema.SlotPage,
		Entry:      "ui/MonoFieldsDemo.tsx",
		Title:      "Mono",
	}

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal)
		ctrl.Render(spec, true)
	}, 640, 480)
	defer tt.Close()

	if !tt.HasText("mono:echo hi|set -e|npm test") {
		t.Fatalf("expected initial monospace PlumeTextField state; texts=%q", tt.Texts())
	}
	if err := tt.Click("Command"); err != nil {
		t.Fatalf("focus single monospace field: %v", err)
	}
	tt.Type("!")
	tt.Frame()
	if err := tt.Click("Script"); err != nil {
		t.Fatalf("focus multiline monospace field: %v", err)
	}
	tt.Type("u")
	tt.Frame()
	if err := tt.Click("Inline Command"); err != nil {
		t.Fatalf("focus inline monospace field: %v", err)
	}
	tt.Type("s")
	tt.Frame()
	if !tt.HasText("mono:echo hi!|set -eu|npm tests") {
		t.Fatalf("expected monospace PlumeTextField edits synced; texts=%q", tt.Texts())
	}

	dts, err := GeneratePluginTypeDefs()
	if err != nil {
		t.Fatalf("GeneratePluginTypeDefs failed: %v", err)
	}
	idx := strings.Index(dts, "PlumeTextField")
	if idx < 0 {
		t.Fatalf("generated .d.ts missing PlumeTextField:\n%s", dts)
	}
	snippet := dts[idx:]
	if end := strings.Index(snippet, "\n}"); end > 0 {
		snippet = snippet[:end]
	}
	if !strings.Contains(snippet, "monospace?: boolean") {
		t.Fatalf("PlumeTextField .d.ts missing monospace?: boolean:\n%s", snippet)
	}
}

func TestPlumeSelectReportsOverlayOpenAndClose(t *testing.T) {
	src := `
import { Column, Text, createSignal } from "mygo/ui"
import { PlumeSelect } from "mygo/go"

export default function SelectOverlayDemo() {
  const [val, setVal] = createSignal("alpha")
  const opts = JSON.stringify([
    { id: "alpha", label: "Alpha Option" },
    { id: "beta", label: "Beta Option" },
  ])
  return (
    <Column style={{ width: "fill", height: "fill", padding: 12, gap: 8 }}>
      <Text>{() => "picked:" + val()}</Text>
      <PlumeSelect
        key="demo-sel"
        label="Mode Select"
        value={() => val()}
        options={() => opts}
        onChange={(v: string) => setVal(v)}
      />
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"SelectOverlayDemo.tsx": src})
	var overlayEvents []bool
	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-1", assets, pluginID == "com.plumeai.sel-overlay"
			},
			MountUI: func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
				return nil, "inst-1", nil
			},
			SetSurfaceOverlayOpen: func(_ string, open bool) {
				overlayEvents = append(overlayEvents, open)
			},
			Locale: func() string { return "en" },
		},
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.plumeai.sel-overlay",
		Origin:     "local",
		Generation: "gen-1",
		SurfaceID:  "ext:com.plumeai.sel-overlay:settings",
		SlotID:     "settings",
		SlotKind:   pluginapi.UISlotSettings,
		UISlot:     uischema.SlotSettings,
		Entry:      "ui/SelectOverlayDemo.tsx",
		Title:      "Select Overlay",
	}

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal)
		ctrl.Render(spec, true)
	}, 640, 480)
	defer tt.Close()

	if err := tt.Click("Mode Select"); err != nil {
		t.Fatalf("open PlumeSelect: %v", err)
	}
	tt.Advance(50 * time.Millisecond)
	if len(overlayEvents) == 0 || !overlayEvents[len(overlayEvents)-1] {
		t.Fatalf("展开 PlumeSelect 应向宿主登记活跃子弹层，events=%v", overlayEvents)
	}

	if err := tt.Click("Beta Option"); err != nil {
		t.Fatalf("select Beta Option: %v", err)
	}
	tt.Advance(50 * time.Millisecond)
	if !tt.HasText("picked:beta") {
		t.Fatalf("选择下拉项后应更新选中值，texts=%q", tt.Texts())
	}
	if len(overlayEvents) < 2 || overlayEvents[len(overlayEvents)-1] {
		t.Fatalf("关闭 PlumeSelect 后应释放宿主子弹层登记，events=%v", overlayEvents)
	}
}

func TestPlumeSegmentedFillWidthFalseHugsContentInColumn(t *testing.T) {
	src := `
import { Column, Text, createSignal } from "mygo/ui"
import { PlumeSegmented } from "mygo/go"

export default function HooksModeDemo() {
  const [mode, setMode] = createSignal(1)
  return (
    <Column style={{ width: "100%", gap: 12, padding: 12 }}>
      <Text>{() => "mode:" + mode()}</Text>
      <Column style={{ width: "100%", gap: 6 }}>
        <Text>执行模式</Text>
        <PlumeSegmented
          key="hooks-ed-mode"
          labels='["Shell","进程"]'
          selected={() => mode()}
          fillWidth={false}
          onChange={(idx: number) => setMode(idx)}
        />
      </Column>
      <Column style={{ width: "100%", gap: 6 }}>
        <Text>满宽对照</Text>
        <PlumeSegmented
          key="hooks-ed-fill"
          labels='["选项甲","选项乙"]'
          selected={() => mode()}
          fillWidth
          onChange={(idx: number) => setMode(idx)}
        />
      </Column>
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"HooksModeDemo.tsx": src})
	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-1", assets, pluginID == "com.plumeai.hooks-seg-test"
			},
			MountUI: func(_ context.Context, _ string, _ pluginapi.UIMountRequest) (json.RawMessage, string, error) {
				return nil, "inst-1", nil
			},
			Locale: func() string { return "zh-Hans" },
		},
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.plumeai.hooks-seg-test",
		Origin:     "local",
		Generation: "gen-1",
		SurfaceID:  "ext:com.plumeai.hooks-seg-test:settings",
		SlotID:     "settings",
		SlotKind:   pluginapi.UISlotSettings,
		UISlot:     uischema.SlotSettings,
		Entry:      "ui/HooksModeDemo.tsx",
		Title:      "Hooks Mode",
	}

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(true, theme.AccentBlue, 0.5) })
		theme.Bind(pal)
		ctrl.Render(spec, true)
	}, 600, 320)
	defer tt.Close()
	tt.Frame()

	var groups []ui.AccessInfo
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleRadioGroup {
			groups = append(groups, info)
		}
	}
	if len(groups) != 2 {
		t.Fatalf("应渲染 2 个分段器 RadioGroup，got=%d all=%+v", len(groups), tt.AccessAll())
	}
	compactGroup := groups[0]
	fillGroup := groups[1]

	shellRect, okShell := tt.Find("Shell")
	procRect, okProc := tt.Find("进程")
	if !okShell || !okProc {
		t.Fatalf("未找到 Shell/进程 选项：ok=(%v,%v)", okShell, okProc)
	}
	contentSpan := (procRect.X + procRect.W) - shellRect.X
	if compactGroup.Bounds.W >= 360 || compactGroup.Bounds.W > contentSpan+24 {
		t.Fatalf("Column 中 fillWidth=false 的 PlumeSegmented 不应拉满整行：groupW=%.1f contentSpan=%.1f bounds=%+v",
			compactGroup.Bounds.W, contentSpan, compactGroup.Bounds)
	}
	if fillGroup.Bounds.W < 540 {
		t.Fatalf("fillWidth=true 的 PlumeSegmented 应撑满容器宽度：fillGroup=%+v", fillGroup.Bounds)
	}

	if err := tt.Click("Shell"); err != nil {
		t.Fatalf("点击 Shell 失败：%v", err)
	}
	tt.Advance(40 * time.Millisecond)
	if !tt.HasText("mode:0") {
		t.Fatalf("点击 Shell 后 mode 应切为 0，texts=%q", tt.Texts())
	}
}

// TestMultilineTextFieldChatInput 验证聊天式多行输入：回车提交、Shift+Enter 换行，插件补全内容后光标在末尾。
func TestMultilineTextFieldChatInput(t *testing.T) {
	src := `
import { Column, Text, createSignal } from "mygo/ui"
import { PlumeTextField } from "mygo/go"

export default function View() {
  const [text, setText] = createSignal("")
  const [sent, setSent] = createSignal("")
  return (
    <Column style={{ width: "fill", height: "fill" }}>
      <PlumeTextField key="chat" label="Message" multiline submitOnEnter value={() => text()} onChange={(v: string) => setText(v)}
        onArrowDown={() => setText("@Fox ")} onSubmit={() => setSent(JSON.stringify(text()))} />
      <Text>{() => "sent:" + sent()}</Text>
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"View.tsx": src})
	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(string) (string, string, []pluginapi.AssetDigest, bool) { return uiDir, "gen-1", assets, true },
			Locale:         func() string { return "en" },
		},
	})
	defer ctrl.Close()
	tt := ui.NewTester(func() {
		theme.Bind(ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) }), theme.AttachPointerCursor(ui.NewSignal(true)))
		ctrl.Render(MountSpec{
			PluginID: "com.example.chat", Origin: "market", Generation: "gen-1", SurfaceID: "ext:chat:page", SlotID: "page",
			SlotKind: pluginapi.UISlotPage, UISlot: uischema.SlotPage, Entry: "ui/View.tsx", InitialContext: json.RawMessage(`{}`),
		}, true)
	}, 640, 360)
	defer tt.Close()
	tt.Frame()
	if err := tt.Click("Message"); err != nil {
		t.Fatal(err)
	}
	tt.Type("@")
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	tt.Type("hi")
	tt.Key(ui.Shift, ui.KeyEnter)
	tt.Type("there")
	tt.Key(0, ui.KeyEnter)
	tt.Advance(50 * time.Millisecond)
	if !tt.HasText(`sent:"@Fox hi\nthere"`) {
		t.Fatalf("补全后应接着在末尾输入，回车提交；texts=%q", tt.Texts())
	}
}

// TestMultilineTextFieldFixedHeightAndInvalidBorder 验证弹窗内固定高度多行 PlumeTextField（如换肤工坊导入 JSON）
// 在粘贴超长内容时不溢出底框，且聚焦状态下 invalid 变红边框生效。
func TestMultilineTextFieldFixedHeightAndInvalidBorder(t *testing.T) {
	src := `
import { Column, Text, createSignal } from "mygo/ui"
import { PlumeDialog, PlumeTextField } from "mygo/go"

const sample = [
  "{",
  '  "name": "云屿 · 流光玻璃",',
  '  "base": "light",',
  '  "colors": {',
  '    "bgRoot": "#E1EBFC",',
  '    "bgMain": "#F8FAFE",',
  '    "bgSidebar": "#EBF1FB",',
  '    "bgElevated": "#FFFFFF",',
  '    "bgHover": "#E4ECF9",',
  '    "bgActive": "#D4E5FF",',
  '    "textPrimary": "#1A2233",',
  '    "textSecondary": "#52607A",',
  '    "accent": "#2563EB",',
  '    "border": "#D5E2F5"',
  "  }",
  "}",
].join("\n")

export default function ImportDialogView() {
  const [val, setVal] = createSignal(sample)
  const [bad, setBad] = createSignal(false)
  return (
    <Column style={{ width: "fill", height: "fill" }}>
      <PlumeDialog
        key="import-dlg"
        open={true}
        title="导入配色 JSON"
        width={440}
        cancelLabel="取消"
        confirmLabel="导入并应用"
        onClose={() => {}}
        onConfirm={() => setBad(true)}
      >
        <Text style={{ fontSize: 12.5, color: "textMuted", lineHeight: 1.5 }}>
          粘贴符合换肤工坊格式的皮肤 JSON。
        </Text>
        <PlumeTextField
          key="studio-import-json"
          value={() => val()}
          onChange={(v: string) => setVal(v)}
          multiline
          minLines={6}
          maxLines={10}
          height={148}
          label="皮肤 JSON 输入框"
          focusAccent
          autoFocus
          invalid={() => bad()}
        />
      </PlumeDialog>
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"ImportDialogView.tsx": src})
	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(string) (string, string, []pluginapi.AssetDigest, bool) { return uiDir, "gen-1", assets, true },
			Locale:         func() string { return "zh-Hans" },
		},
	})
	defer ctrl.Close()

	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	tt := ui.NewTester(func() {
		theme.Bind(ui.NewMemo(func() theme.Palette { return pal }), theme.AttachPointerCursor(ui.NewSignal(true)))
		ctrl.Render(MountSpec{
			PluginID: "com.example.import", Origin: "market", Generation: "gen-1", SurfaceID: "ext:import:modal", SlotID: "modal",
			SlotKind: pluginapi.UISlotModal, UISlot: uischema.SlotModal, Entry: "ui/ImportDialogView.tsx", InitialContext: json.RawMessage(`{}`),
		}, true)
	}, 640, 480)
	defer tt.Close()
	tt.Advance(200 * time.Millisecond)

	fieldRect, ok := tt.Find("皮肤 JSON 输入框")
	if !ok {
		t.Fatalf("未找到导入 JSON 输入框；texts=%q", tt.Texts())
	}
	if fieldRect.H < 147.5 || fieldRect.H > 148.5 {
		t.Fatalf("固定 height=148 的多行 PlumeTextField 高度应为 148px，got rect=%+v", fieldRect)
	}
	cancelRect, ok := tt.Find("取消")
	if !ok {
		t.Fatalf("未找到取消按钮；texts=%q", tt.Texts())
	}
	// 输入框下边框与底栏按钮之间的纯白间隙内不应绘制出溢出文字像素。
	img := tt.Image()
	gapTop := int(fieldRect.Y+fieldRect.H) + 2
	gapBottom := int(cancelRect.Y) - 2
	leaked := 0
	for y := gapTop; y < gapBottom; y++ {
		for x := int(fieldRect.X); x < int(fieldRect.X+fieldRect.W); x++ {
			px := img.RGBAAt(x, y)
			if px.R < 240 || px.G < 240 || px.B < 240 {
				leaked++
			}
		}
	}
	if leaked > 0 {
		t.Fatalf("输入框底边与底栏按钮间隙（y=%d..%d）存在 %d 个溢出文字像素，field=%+v cancel=%+v", gapTop, gapBottom, leaked, fieldRect, cancelRect)
	}

	// 点击确认触发 invalid 并保持聚焦时，边框应切换为危险红而非被蓝色聚焦边框覆盖。
	if err := tt.Click("导入并应用"); err != nil {
		t.Fatalf("点击导入并应用失败：%v", err)
	}
	if err := tt.Focus("皮肤 JSON 输入框"); err != nil {
		t.Fatalf("重新聚焦输入框失败：%v", err)
	}
	tt.Advance(250 * time.Millisecond)
	imgBad := tt.Image()
	// 在顶边框中段附近采样，验证存在危险红边框像素（R 显著高于 B）。
	foundDanger := false
	midX := int(fieldRect.X + fieldRect.W/2)
	for dy := -1; dy <= 2; dy++ {
		px := imgBad.RGBAAt(midX, int(fieldRect.Y)+dy)
		if int(px.R)-int(px.B) > 60 {
			foundDanger = true
			break
		}
	}
	if !foundDanger {
		px := imgBad.RGBAAt(midX, int(fieldRect.Y)+1)
		t.Fatalf("聚焦且 invalid=true 时顶边框应呈现危险红，实测中心边框像素 RGB=(%d,%d,%d) rect=%+v", px.R, px.G, px.B, fieldRect)
	}
}
