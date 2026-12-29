// diff_widget_test.go 验证 <PlumeDiff> 补丁/双文本挂载、分栏/折行/主题切换、切语言零整窗重建、
// 动态 maxHeight 生效、畸形补丁明确报错、PlumeHost.closeSidebarDrawer 桥接与 .d.ts 声明导出。
package tsxhost

import (
	"fmt"
	"math"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/diffstream"
	"plume/internal/ui/tokens/theme"
)

func assertCleanDiffReactive(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked signal reads in PlumeDiff: %v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("unexpected owned writes in PlumeDiff: %v", ow)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected static effects in PlumeDiff: %v", se)
	}
}

func TestDiffWidgetRenderToggleAndSidebarDrawerBridge(t *testing.T) {
	src := `
import { Column, Row, createSignal } from "mygo/ui"
import { PlumeButton, PlumeDiff, PlumeHost } from "mygo/go"

export default function DiffSample() {
  const [split, setSplit] = createSignal(false)
  const [wrap, setWrap] = createSignal(false)
  const patch = "@@ -1,2 +1,2 @@\n-oldLine()\n+newLine()\n keepLine()\n"
  return (
    <Column style={{ width: "fill", height: "fill", gap: 8 }}>
      <Row style={{ gap: 6 }}>
        <PlumeButton key="toggle-split" text="ToggleSplit" onClick={() => setSplit(!split())} />
        <PlumeButton key="toggle-wrap" text="ToggleWrap" onClick={() => setWrap(!wrap())} />
        <PlumeButton key="close-drawer" text="CloseDrawer" onClick={() => PlumeHost.closeSidebarDrawer()} />
      </Row>
      <PlumeDiff path="main.go" patch={patch} split={split()} wrap={wrap()} />
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"DiffSample.tsx": src})
	var editorThemeCalls atomic.Int32
	var drawerClosed atomic.Int32

	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-1", assets, pluginID == "com.example.diff"
			},
			CloseSidebarDrawer: func() {
				drawerClosed.Add(1)
			},
			Locale: func() string { return "en" },
		},
		Interaction: InteractionHost{
			EditorTheme: func(p theme.Palette) *editor.Theme {
				editorThemeCalls.Add(1)
				return nil
			},
		},
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.example.diff",
		Origin:     "market",
		Generation: "gen-1",
		SurfaceID:  "ext:com.example.diff:page",
		SlotID:     "page",
		SlotKind:   pluginapi.UISlotPage,
		UISlot:     uischema.SlotPage,
		Entry:      "ui/DiffSample.tsx",
		Title:      "Diff",
	}

	darkSig := ui.NewSignal(false)
	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(darkSig.Get(), theme.AccentBlue, 0.5) })
		theme.Bind(pal, theme.AttachPointerCursor(ui.NewSignal(true)))
		ctrl.Render(spec, true)
	}, 960, 540)
	defer tt.Close()
	defer tt.SetLocale("")

	tt.SetLocale("en")
	tt.Frame()
	if editorThemeCalls.Load() < 1 {
		t.Fatal("expected EditorTheme hook invoked during PlumeDiff initial mount")
	}
	if !tt.HasText("@@ -1,2 +1,2 @@") {
		t.Fatalf("expected native SetPatch hunk header, texts=%q", tt.Texts())
	}

	if err := tt.Click("ToggleSplit"); err != nil {
		t.Fatalf("click ToggleSplit failed: %v, texts=%q", err, tt.Texts())
	}
	tt.Frame()
	if !tt.HasText("Old text") || !tt.HasText("New text") {
		t.Fatalf("expected split diff to mount both sides, texts=%q", tt.Texts())
	}
	if err := tt.Click("ToggleWrap"); err != nil {
		t.Fatalf("click ToggleWrap failed: %v, texts=%q", err, tt.Texts())
	}
	tt.Frame()
	if err := tt.Click("ToggleSplit"); err != nil {
		t.Fatalf("click ToggleSplit back to unified failed: %v, texts=%q", err, tt.Texts())
	}
	tt.Frame()
	if tt.HasText("Old text") || !tt.HasText("New text") {
		t.Fatalf("expected unified diff to unmount old side, texts=%q", tt.Texts())
	}
	if err := tt.Click("CloseDrawer"); err != nil {
		t.Fatalf("click CloseDrawer failed: %v, texts=%q", err, tt.Texts())
	}
	tt.Frame()
	if drawerClosed.Load() != 1 {
		t.Fatalf("expected CloseSidebarDrawer invoked once, got %d", drawerClosed.Load())
	}

	// 切换暗黑主题触发 ui.Watch 刷新，不应产生未追踪读取、非法写入或静态副作用。
	beforeTheme := editorThemeCalls.Load()
	darkSig.Set(true)
	tt.Frame()
	if editorThemeCalls.Load() <= beforeTheme {
		t.Fatalf("expected EditorTheme invoked on theme change: before=%d after=%d", beforeTheme, editorThemeCalls.Load())
	}
	assertCleanDiffReactive(t, tt)
}

func TestDiffWidgetLocaleSwitchDoesNotRebuildRoot(t *testing.T) {
	src := `
import { Column, createSignal } from "mygo/ui"
import { PlumeButton, PlumeDiff } from "mygo/go"

export default function DiffLocaleSample() {
  const [split, setSplit] = createSignal(false)
  const patch = [
    "diff --git a/demo.go b/demo.go",
    "--- a/demo.go",
    "+++ b/demo.go",
    "@@ -10,3 +10,3 @@ func run()",
    " \ta()",
    "-\tb()",
    "+\tc()",
    " \td()",
    "@@ -40,2 +40,3 @@ func tail()",
    " \te()",
    "+\tf()",
    " }",
    "",
  ].join("\n")
  return (
    <Column style={{ width: "fill", height: "fill", gap: 6 }}>
      <PlumeButton key="loc-split" text="LocSplit" onClick={() => setSplit(!split())} />
      <PlumeDiff key="loc-diff" path="demo.go" patch={patch} split={split()} />
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"DiffLocaleSample.tsx": src})
	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-1", assets, pluginID == "com.example.diff-locale"
			},
			Locale: func() string {
				if c := ui.Current(); c != nil {
					if loc := strings.TrimSpace(c.Locale()); loc != "" {
						return loc
					}
				}
				return "en"
			},
		},
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.example.diff-locale",
		Origin:     "market",
		Generation: "gen-1",
		SurfaceID:  "ext:com.example.diff-locale:page",
		SlotID:     "page",
		SlotKind:   pluginapi.UISlotPage,
		UISlot:     uischema.SlotPage,
		Entry:      "ui/DiffLocaleSample.tsx",
		Title:      "DiffLocale",
	}

	rootBuilds := 0
	tt := ui.NewTester(func() {
		rootBuilds++
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal, theme.AttachPointerCursor(ui.NewSignal(true)))
		ui.Text(locales.SettingsTitle)
		ctrl.Render(spec, true)
	}, 960, 540)
	defer tt.Close()
	defer tt.SetLocale("")

	tt.SetLocale("zh-Hans")
	tt.Frame()
	if rootBuilds != 1 || !tt.HasText(locales.In("zh-Hans").SettingsTitle()) || !tt.HasText("新文本") {
		t.Fatalf("初始中文挂载异常：rootBuilds=%d texts=%q", rootBuilds, tt.Texts())
	}

	tt.SetLocale("en")
	tt.Frame()
	if rootBuilds != 1 || !tt.HasText(locales.In("en").SettingsTitle()) || !tt.HasText("New text") {
		t.Fatalf("切英文不应触发整窗重建且 DiffView 应更新语言：rootBuilds=%d texts=%q", rootBuilds, tt.Texts())
	}

	// 切换为分栏模式后再做语言往返，同样不得置位 langInBody 导致整窗重建。
	if err := tt.Click("LocSplit"); err != nil {
		t.Fatalf("click LocSplit failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Old text") || !tt.HasText("New text") {
		t.Fatalf("分栏切换后缺少双侧编辑区：texts=%q", tt.Texts())
	}

	tt.SetLocale("zh-Hans")
	tt.Frame()
	if rootBuilds != 1 || !tt.HasText(locales.In("zh-Hans").SettingsTitle()) || !tt.HasText("旧文本") || !tt.HasText("新文本") {
		t.Fatalf("分栏态切回中文不应触发整窗重建：rootBuilds=%d texts=%q", rootBuilds, tt.Texts())
	}
	assertCleanDiffReactive(t, tt)
}

func TestDiffWidgetReactiveMaxHeight(t *testing.T) {
	lineCount := diffstream.DefaultDiffFitContentMaxLines + 20
	var patchB strings.Builder
	fmt.Fprintf(&patchB, "--- /dev/null\n+++ b/big.go\n@@ -0,0 +1,%d @@\n", lineCount)
	for i := 1; i <= lineCount; i++ {
		fmt.Fprintf(&patchB, "+var line%d = %d\n", i, i)
	}
	bigPatch := patchB.String()

	src := fmt.Sprintf(`
import { Column, Row, Text, createSignal } from "mygo/ui"
import { PlumeButton, PlumeDiff } from "mygo/go"

const bigPatch = %q

export default function DiffMaxHeightSample() {
  const [maxH, setMaxH] = createSignal(180)
  return (
    <Column style={{ width: "fill", height: "fill", gap: 4 }}>
      <Row style={{ gap: 6 }}>
        <PlumeButton key="h-420" text="Height420" onClick={() => setMaxH(420)} />
        <PlumeButton key="h-low" text="HeightLow" onClick={() => setMaxH(40)} />
      </Row>
      <PlumeDiff key="big-diff" path="big.go" patch={bigPatch} maxHeight={maxH()} />
      <Text>AfterBigDiff</Text>
    </Column>
  )
}
`, bigPatch)

	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"DiffMaxHeightSample.tsx": src})
	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-1", assets, pluginID == "com.example.diff-height"
			},
			Locale: func() string { return "en" },
		},
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.example.diff-height",
		Origin:     "market",
		Generation: "gen-1",
		SurfaceID:  "ext:com.example.diff-height:page",
		SlotID:     "page",
		SlotKind:   pluginapi.UISlotPage,
		UISlot:     uischema.SlotPage,
		Entry:      "ui/DiffMaxHeightSample.tsx",
		Title:      "DiffHeight",
	}

	rootBuilds := 0
	tt := ui.NewTester(func() {
		rootBuilds++
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal, theme.AttachPointerCursor(ui.NewSignal(true)))
		ctrl.Render(spec, true)
	}, 960, 720)
	defer tt.Close()
	defer tt.SetLocale("")

	tt.SetLocale("en")
	tt.Frame()
	assertHeight := func(want float32, label string) ui.Rect {
		t.Helper()
		r, ok := tt.Find("New text")
		if !ok {
			t.Fatalf("%s: 未找到 DiffView（New text），texts=%q", label, tt.Texts())
		}
		if math.Abs(float64(r.H-want)) > 1.5 {
			t.Fatalf("%s: DiffView 高度 = %.1f，期望 %.1f（bounds=%+v）", label, r.H, want, r)
		}
		return r
	}

	assertHeight(180, "initial maxHeight=180")
	after180, ok := tt.Find("AfterBigDiff")
	if !ok {
		t.Fatalf("未找到 AfterBigDiff 锚点，texts=%q", tt.Texts())
	}

	if err := tt.Click("Height420"); err != nil {
		t.Fatalf("click Height420 failed: %v", err)
	}
	tt.Frame()
	assertHeight(420, "reactive maxHeight=420")
	after420, ok := tt.Find("AfterBigDiff")
	if !ok {
		t.Fatalf("更新 maxHeight 后未找到 AfterBigDiff")
	}
	if delta := after420.Y - after180.Y; math.Abs(float64(delta-240)) > 1.5 {
		t.Fatalf("AfterBigDiff 纵坐标位移 = %.1f，期望 +240.0", delta)
	}

	// 小于最小高度（120）时应按边界钳制至 120。
	if err := tt.Click("HeightLow"); err != nil {
		t.Fatalf("click HeightLow failed: %v", err)
	}
	tt.Frame()
	assertHeight(120, "clamped min maxHeight=120")

	// 大文件滚动态切换语言同样不得重建整窗。
	tt.SetLocale("zh-Hans")
	tt.Frame()
	if rootBuilds != 1 || !tt.HasText("新文本") {
		t.Fatalf("大文件滚动态切语言异常：rootBuilds=%d texts=%q", rootBuilds, tt.Texts())
	}
	assertCleanDiffReactive(t, tt)
}

func TestDiffWidgetMalformedPatchShowsErrorAndRecovers(t *testing.T) {
	src := `
import { Column, Row, createSignal } from "mygo/ui"
import { PlumeButton, PlumeDiff } from "mygo/go"

const truncatedPatch = "@@ -1,5 +1,5 @@\n-oldLine()\n+newLine()\n"
const overflowPatch = "--- a/doc.md\n+++ b/doc.md\n@@ -1,2 +1,2 @@\n----\n--- sql comment\n+++counter\n keep\n"
const garbagePatch = "not a unified patch at all"
const brokenHeaderPatch = "@@-1,1 +1,1@@\n-old\n+new\n"
const binaryPatch = "diff --git a/img.png b/img.png\nindex 1..2 100644\nBinary files a/img.png and b/img.png differ\n"
const validPatch = "@@ -1,2 +1,2 @@\n-oldLine()\n+newLine()\n keepLine()\n"

export default function DiffErrorSample() {
  const [mode, setMode] = createSignal("truncated")
  const curPatch = () => {
    switch (mode()) {
      case "overflow":
        return overflowPatch
      case "garbage":
        return garbagePatch
      case "brokenHeader":
        return brokenHeaderPatch
      case "binary":
        return binaryPatch
      case "valid":
        return validPatch
      case "dual":
        return ""
      default:
        return truncatedPatch
    }
  }
  const curPath = () => (mode() === "binary" ? "img.png" : "sample.go")
  const curOld = () => (mode() === "dual" ? "package p\nvar x = 1\n" : "")
  const curNew = () => (mode() === "dual" ? "package p\nvar x = 2\n" : "")
  return (
    <Column style={{ width: "fill", height: "fill", gap: 6 }}>
      <Row style={{ gap: 6 }}>
        <PlumeButton key="m-ovf" text="ModeOverflow" onClick={() => setMode("overflow")} />
        <PlumeButton key="m-gar" text="ModeGarbage" onClick={() => setMode("garbage")} />
        <PlumeButton key="m-hdr" text="ModeBrokenHeader" onClick={() => setMode("brokenHeader")} />
        <PlumeButton key="m-bin" text="ModeBinary" onClick={() => setMode("binary")} />
        <PlumeButton key="m-ok" text="ModeValid" onClick={() => setMode("valid")} />
        <PlumeButton key="m-dual" text="ModeDual" onClick={() => setMode("dual")} />
      </Row>
      <PlumeDiff key="err-diff" path={curPath()} patch={curPatch()} oldText={curOld()} newText={curNew()} />
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"DiffErrorSample.tsx": src})
	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-1", assets, pluginID == "com.example.diff-err"
			},
			Locale: func() string { return "en" },
		},
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.example.diff-err",
		Origin:     "market",
		Generation: "gen-1",
		SurfaceID:  "ext:com.example.diff-err:page",
		SlotID:     "page",
		SlotKind:   pluginapi.UISlotPage,
		UISlot:     uischema.SlotPage,
		Entry:      "ui/DiffErrorSample.tsx",
		Title:      "DiffErr",
	}

	rootBuilds := 0
	tt := ui.NewTester(func() {
		rootBuilds++
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal, theme.AttachPointerCursor(ui.NewSignal(true)))
		ctrl.Render(spec, true)
	}, 960, 540)
	defer tt.Close()
	defer tt.SetLocale("")

	containsText := func(substr string) bool {
		for _, txt := range tt.Texts() {
			if strings.Contains(txt, substr) {
				return true
			}
		}
		return false
	}

	// 1. 截断补丁必须明确报错，绝不回退渲染伪造 Diff 编辑器。
	tt.SetLocale("en")
	tt.Frame()
	if tt.HasText("New text") {
		t.Fatalf("截断补丁不应挂载 DiffView，texts=%q", tt.Texts())
	}
	if !tt.HasText(locales.In("en").ExtMarketStatusLoadFailed()) || !containsText("invalid unified patch") || !containsText("ends early") {
		t.Fatalf("截断补丁缺少明确解析错误提示，texts=%q", tt.Texts())
	}

	// 错误横幅切换语言时也应零整窗重建并原位切词条。
	tt.SetLocale("zh-Hans")
	tt.Frame()
	if rootBuilds != 1 || !tt.HasText(locales.In("zh-Hans").ExtMarketStatusLoadFailed()) {
		t.Fatalf("错误态切中文异常：rootBuilds=%d texts=%q", rootBuilds, tt.Texts())
	}
	tt.SetLocale("en")
	tt.Frame()

	// 2. hunk 行数与头声明不符的畸形补丁必须明确报错（不再走宽松容错）。
	if err := tt.Click("ModeOverflow"); err != nil {
		t.Fatalf("click ModeOverflow failed: %v", err)
	}
	tt.Frame()
	if tt.HasText("New text") || !containsText("invalid unified patch") || !containsText("has more lines than it counts") {
		t.Fatalf("hunk 行数越界补丁应明确报错，texts=%q", tt.Texts())
	}

	// 3. 无有效 hunk 的非补丁垃圾文本与畸形 @@ 头必须明确报错。
	if err := tt.Click("ModeGarbage"); err != nil {
		t.Fatalf("click ModeGarbage failed: %v", err)
	}
	tt.Frame()
	if tt.HasText("New text") || !containsText("invalid unified patch") {
		t.Fatalf("非补丁文本应明确报错，texts=%q", tt.Texts())
	}

	if err := tt.Click("ModeBrokenHeader"); err != nil {
		t.Fatalf("click ModeBrokenHeader failed: %v", err)
	}
	tt.Frame()
	if tt.HasText("New text") || !containsText("malformed hunk header") {
		t.Fatalf("畸形 @@ 头应明确报错，texts=%q", tt.Texts())
	}

	// 4. 合法二进制补丁不属于解析错误，不应误弹错误横幅。
	if err := tt.Click("ModeBinary"); err != nil {
		t.Fatalf("click ModeBinary failed: %v", err)
	}
	tt.Frame()
	if tt.HasText("New text") || containsText("invalid unified patch") {
		t.Fatalf("合法二进制补丁不应误报解析错，texts=%q", tt.Texts())
	}

	// 5. 切换回合法补丁后错误态清除，正常挂载 DiffView。
	if err := tt.Click("ModeValid"); err != nil {
		t.Fatalf("click ModeValid failed: %v", err)
	}
	tt.Frame()
	if containsText("invalid unified patch") || !tt.HasText("New text") {
		t.Fatalf("切换至合法补丁后应清除错误并渲染 DiffView，texts=%q", tt.Texts())
	}

	// 5. 双文本模式（oldText/newText）继续经 BuildEditorDiffState 正常渲染。
	if err := tt.Click("ModeDual"); err != nil {
		t.Fatalf("click ModeDual failed: %v", err)
	}
	tt.Frame()
	if containsText("invalid unified patch") || !tt.HasText("New text") {
		t.Fatalf("双文本模式应正常渲染 DiffView，texts=%q", tt.Texts())
	}
	if rootBuilds != 1 {
		t.Fatalf("整个错误/恢复流程不应重建根视图：rootBuilds=%d", rootBuilds)
	}
	assertCleanDiffReactive(t, tt)
}

func TestDiffWidgetMixedMalformedHunksAndMultiFileTargetSelection(t *testing.T) {
	src := `
import { Column, Row, createSignal } from "mygo/ui"
import { PlumeButton, PlumeDiff } from "mygo/go"

const validThenMalformed = [
  "--- a/a.go",
  "+++ b/a.go",
  "@@ -1,2 +1,2 @@",
  "-oldA()",
  "+newA()",
  " keepA()",
  "@@-20 +20@@",
  "-bad()",
  "+bad2()",
  "",
].join("\n")

const malformedThenValid = [
  "--- a/a.go",
  "+++ b/a.go",
  "@@-1,1 +1,1@@",
  "-bad()",
  "+bad2()",
  "@@ -10,2 +10,2 @@",
  "-oldA()",
  "+newA()",
  " keepA()",
  "",
].join("\n")

const multiFileOneMalformed = [
  "diff --git a/a.go b/a.go",
  "--- a/a.go",
  "+++ b/a.go",
  "@@ -1,2 +1,2 @@",
  "-oldA()",
  "+newA()",
  " keepA()",
  "diff --git a/b.go b/b.go",
  "--- a/b.go",
  "+++ b/b.go",
  "@@-5,1 +5,1@@",
  "-oldB()",
  "+newB()",
  "",
].join("\n")

const multiFilePatch = [
  "diff --git a/a.go b/a.go",
  "--- a/a.go",
  "+++ b/a.go",
  "@@ -1,2 +1,2 @@",
  "-alphaOld()",
  "+alphaNew()",
  " alphaKeep()",
  "diff --git a/logo.png b/logo.png",
  "index 1..2 100644",
  "Binary files a/logo.png and b/logo.png differ",
  "diff --git a/old_name.go b/new_name.go",
  "similarity index 100%",
  "rename from old_name.go",
  "rename to new_name.go",
  "diff --git a/b.go b/b.go",
  "--- a/b.go",
  "+++ b/b.go",
  "@@ -8,2 +8,2 @@",
  "-betaOld()",
  "+betaNew()",
  " betaKeep()",
  "",
].join("\n")

export default function MultiFileDiffSample() {
  const [caseName, setCaseName] = createSignal("validThenMalformed")
  const curPatch = () => {
    switch (caseName()) {
      case "validThenMalformed":
        return validThenMalformed
      case "malformedThenValid":
        return malformedThenValid
      case "multiFileOneMalformed":
        return multiFileOneMalformed
      default:
        return multiFilePatch
    }
  }
  const curPath = () => {
    switch (caseName()) {
      case "validThenMalformed":
      case "malformedThenValid":
      case "multiFileOneMalformed":
        return "a.go"
      case "targetBinary":
        return "logo.png"
      case "targetRename":
        return "new_name.go"
      case "targetMissing":
        return "missing.go"
      case "targetB":
        return "b.go"
      default:
        return "a.go"
    }
  }
  return (
    <Column style={{ width: "fill", height: "fill", gap: 6 }}>
      <Row style={{ gap: 6, wrap: true }}>
        <PlumeButton key="c-vtm" text="CaseVTM" onClick={() => setCaseName("validThenMalformed")} />
        <PlumeButton key="c-mtv" text="CaseMTV" onClick={() => setCaseName("malformedThenValid")} />
        <PlumeButton key="c-mfm" text="CaseMFM" onClick={() => setCaseName("multiFileOneMalformed")} />
        <PlumeButton key="c-bin" text="CaseBinary" onClick={() => setCaseName("targetBinary")} />
        <PlumeButton key="c-ren" text="CaseRename" onClick={() => setCaseName("targetRename")} />
        <PlumeButton key="c-mis" text="CaseMissing" onClick={() => setCaseName("targetMissing")} />
        <PlumeButton key="c-b" text="CaseB" onClick={() => setCaseName("targetB")} />
      </Row>
      <PlumeDiff key="mf-diff" path={curPath()} patch={curPatch()} />
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"MultiFileDiffSample.tsx": src})
	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-1", assets, pluginID == "com.example.diff-mf"
			},
			Locale: func() string { return "en" },
		},
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.example.diff-mf",
		Origin:     "market",
		Generation: "gen-1",
		SurfaceID:  "ext:com.example.diff-mf:page",
		SlotID:     "page",
		SlotKind:   pluginapi.UISlotPage,
		UISlot:     uischema.SlotPage,
		Entry:      "ui/MultiFileDiffSample.tsx",
		Title:      "DiffMF",
	}

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal, theme.AttachPointerCursor(ui.NewSignal(true)))
		ctrl.Render(spec, true)
	}, 960, 540)
	defer tt.Close()
	defer tt.SetLocale("")

	containsText := func(substr string) bool {
		for _, txt := range tt.Texts() {
			if strings.Contains(txt, substr) {
				return true
			}
		}
		return false
	}

	tt.SetLocale("en")
	tt.Frame()
	if tt.HasText("New text") || !containsText("malformed hunk header") {
		t.Fatalf("合法 hunk 后跟畸形 hunk 必须明确报错，texts=%q", tt.Texts())
	}

	if err := tt.Click("CaseMTV"); err != nil {
		t.Fatalf("click CaseMTV: %v", err)
	}
	tt.Frame()
	if tt.HasText("New text") || !containsText("malformed hunk header") {
		t.Fatalf("畸形 hunk 后跟合法 hunk 必须明确报错，texts=%q", tt.Texts())
	}

	if err := tt.Click("CaseMFM"); err != nil {
		t.Fatalf("click CaseMFM: %v", err)
	}
	tt.Frame()
	if tt.HasText("New text") || !containsText("malformed hunk header") {
		t.Fatalf("多文件补丁任一文件含畸形 hunk 必须明确报错，texts=%q", tt.Texts())
	}

	if err := tt.Click("CaseBinary"); err != nil {
		t.Fatalf("click CaseBinary: %v", err)
	}
	tt.Frame()
	if tt.HasText("New text") || containsText("invalid unified patch") {
		t.Fatalf("多文件补丁选中二进制 logo.png 应为空展示且不串染 a.go 或报错，texts=%q", tt.Texts())
	}

	if err := tt.Click("CaseRename"); err != nil {
		t.Fatalf("click CaseRename: %v", err)
	}
	tt.Frame()
	if tt.HasText("New text") || containsText("invalid unified patch") {
		t.Fatalf("多文件补丁选中纯重命名文件应为空展示且不串染其他文件或报错，texts=%q", tt.Texts())
	}

	if err := tt.Click("CaseMissing"); err != nil {
		t.Fatalf("click CaseMissing: %v", err)
	}
	tt.Frame()
	if tt.HasText("New text") || !containsText("not found in patch") {
		t.Fatalf("多文件补丁目标 missing.go 不存在时必须明确报错，texts=%q", tt.Texts())
	}

	if err := tt.Click("CaseB"); err != nil {
		t.Fatalf("click CaseB: %v", err)
	}
	tt.Frame()
	if containsText("invalid unified patch") || !tt.HasText("@@ -8,2 +8,2 @@") || tt.HasText("@@ -1,2 +1,2 @@") {
		t.Fatalf("多文件补丁目标 b.go 应仅渲染 b.go 的 hunk，texts=%q", tt.Texts())
	}
	assertCleanDiffReactive(t, tt)
}

func TestDiffWidgetTypeDefsExport(t *testing.T) {
	dts, err := GeneratePluginTypeDefs()
	if err != nil {
		t.Fatalf("GeneratePluginTypeDefs failed: %v", err)
	}
	for _, want := range []string{"PlumeDiff", "closeSidebarDrawer", "PlumeCollapse", "PlumeSkeleton"} {
		if !strings.Contains(dts, want) {
			t.Fatalf("generated .d.ts missing %q", want)
		}
	}
}

func TestNewGenericSatinPrimitivesRenderCleanly(t *testing.T) {
	src := `
import { Column, Row, Text, createSignal } from "mygo/ui"
import {
  PlumeButton,
  PlumeCollapse,
  PlumeConfirmDialog,
  PlumeIcon,
  PlumeScrollView,
  PlumeSegmented,
  PlumeSkeleton,
  PlumeTextField,
} from "mygo/go"

export default function PrimitivesSample() {
  const [open, setOpen] = createSignal(true)
  const [spin, setSpin] = createSignal(true)
  const [seg, setSeg] = createSignal(0)
  const [dlg, setDlg] = createSignal(true)
  const [body, setBody] = createSignal("hello")
  return (
    <Column style={{ width: "fill", height: "fill", gap: 6 }}>
      <Row style={{ gap: 6, align: "center" }}>
        <PlumeIcon name="brand:github" size={18} />
        <PlumeIcon name="file:main.go" size={14} />
        <PlumeIcon name="git-merge" size={14} tone="violet" />
        <PlumeIcon name="refresh-cw" size={14} spin={spin} />
        <PlumeIcon name="chevron-right" size={12} rotate={() => (open() ? 90 : 0)} />
        <PlumeSegmented key="seg-ic" labels="Unified,Split" icons="rows-3,columns" iconOnly compact selected={seg} onChange={(i: number) => setSeg(i)} />
        <PlumeButton key="tog-col" text="ToggleCol" onClick={() => { setOpen(!open()); setSpin(!spin()) }} />
      </Row>
      <PlumeSkeleton key="sk-1" shape="text" widthPercent={60} height={12} />
      <PlumeScrollView key="sv-fade" edgeFade style={{ width: "fill", grow: 1, minHeight: 0 }}>
        <PlumeCollapse key="col-1" open={open}>
          <Text>CollapseBodyReady</Text>
        </PlumeCollapse>
      </PlumeScrollView>
      <PlumeTextField key="ta-1" value={body} multiline height={60} onChange={(v: string) => setBody(v)} onSubmit={() => setDlg(false)} />
      <PlumeConfirmDialog key="cf-1" open={dlg} title="ConfirmTitle" detail="ConfirmDetail" confirmLabel="Submit" onCancel={() => setDlg(false)} onConfirm={() => setDlg(false)}>
        <Text>CustomPreviewBody</Text>
      </PlumeConfirmDialog>
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"PrimitivesSample.tsx": src})
	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-1", assets, pluginID == "com.example.prim"
			},
			Locale: func() string { return "en" },
		},
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.example.prim",
		Origin:     "market",
		Generation: "gen-1",
		SurfaceID:  "ext:com.example.prim:page",
		SlotID:     "page",
		SlotKind:   pluginapi.UISlotPage,
		UISlot:     uischema.SlotPage,
		Entry:      "ui/PrimitivesSample.tsx",
		Title:      "Prim",
	}

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal, theme.AttachPointerCursor(ui.NewSignal(true)))
		ctrl.Render(spec, true)
	}, 900, 520)
	defer tt.Close()

	tt.Frame()
	if !tt.HasText("CollapseBodyReady") || !tt.HasText("CustomPreviewBody") {
		t.Fatalf("expected CollapseBodyReady & CustomPreviewBody, got texts=%q", tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked signal reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected static effects: %v", se)
	}
}

func TestDiffWidgetGitCopyPatchSelection(t *testing.T) {
	multiCopyPatch := strings.Join([]string{
		"diff --git a/other.go b/other.go",
		"--- a/other.go",
		"+++ b/other.go",
		"@@ -1,2 +1,2 @@",
		"-otherOld()",
		"+otherNew()",
		" otherKeep()",
		"diff --git a/base.go b/copied_edit.go",
		"similarity index 80%",
		"copy from base.go",
		"copy to copied_edit.go",
		"index 1111111..2222222 100644",
		"--- a/base.go",
		"+++ b/copied_edit.go",
		"@@ -3,2 +3,3 @@ func run()",
		" keepCopyLine()",
		"-oldCopyBranch()",
		"+newCopyBranch()",
		"+extraCopyLine()",
		"diff --git a/template.go b/copied_pure.go",
		"similarity index 100%",
		"copy from template.go",
		"copy to copied_pure.go",
		"",
	}, "\n")

	pureCopyOnlyPatch := strings.Join([]string{
		"diff --git a/template.go b/copied_pure.go",
		"similarity index 100%",
		"copy from template.go",
		"copy to copied_pure.go",
		"",
	}, "\n")

	parsed, err := editor.ParsePatch(multiCopyPatch)
	if err != nil {
		t.Fatalf("ParsePatch(multiCopyPatch) failed: %v", err)
	}
	if len(parsed) != 3 {
		t.Fatalf("expected 3 file patches, got %d", len(parsed))
	}
	if !parsed[1].Copy || parsed[1].OldName != "base.go" || parsed[1].NewName != "copied_edit.go" || len(parsed[1].Hunks) != 1 {
		t.Fatalf("unexpected copy-with-hunk FilePatch: %+v", parsed[1])
	}
	if !parsed[2].Copy || parsed[2].OldName != "template.go" || parsed[2].NewName != "copied_pure.go" || len(parsed[2].Hunks) != 0 {
		t.Fatalf("unexpected pure-copy FilePatch: %+v", parsed[2])
	}

	src := fmt.Sprintf(`
import { Column, Row, createSignal } from "mygo/ui"
import { PlumeButton, PlumeDiff } from "mygo/go"

const multiCopyPatch = %q
const pureCopyOnlyPatch = %q

export default function GitCopyDiffSample() {
  const [caseName, setCaseName] = createSignal("copyHunkNew")
  const curPatch = () => {
    if (caseName() === "pureStandalonePath" || caseName() === "pureStandaloneEmpty") {
      return pureCopyOnlyPatch
    }
    return multiCopyPatch
  }
  const curPath = () => {
    switch (caseName()) {
      case "copyHunkOld":
        return "base.go"
      case "pureInMulti":
      case "pureStandalonePath":
        return "copied_pure.go"
      case "pureStandaloneEmpty":
        return ""
      default:
        return "copied_edit.go"
    }
  }
  return (
    <Column style={{ width: "fill", height: "fill", gap: 6 }}>
      <Row style={{ gap: 6, wrap: true }}>
        <PlumeButton key="c-hunk-new" text="CopyHunkNew" onClick={() => setCaseName("copyHunkNew")} />
        <PlumeButton key="c-hunk-old" text="CopyHunkOld" onClick={() => setCaseName("copyHunkOld")} />
        <PlumeButton key="c-pure-multi" text="PureInMulti" onClick={() => setCaseName("pureInMulti")} />
        <PlumeButton key="c-pure-path" text="PureStandalonePath" onClick={() => setCaseName("pureStandalonePath")} />
        <PlumeButton key="c-pure-empty" text="PureStandaloneEmpty" onClick={() => setCaseName("pureStandaloneEmpty")} />
      </Row>
      <PlumeDiff key="copy-diff" path={curPath()} patch={curPatch()} />
    </Column>
  )
}
`, multiCopyPatch, pureCopyOnlyPatch)

	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"GitCopyDiffSample.tsx": src})
	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-1", assets, pluginID == "com.example.diff-copy"
			},
			Locale: func() string { return "en" },
		},
	})
	defer ctrl.Close()

	spec := MountSpec{
		PluginID:   "com.example.diff-copy",
		Origin:     "market",
		Generation: "gen-1",
		SurfaceID:  "ext:com.example.diff-copy:page",
		SlotID:     "page",
		SlotKind:   pluginapi.UISlotPage,
		UISlot:     uischema.SlotPage,
		Entry:      "ui/GitCopyDiffSample.tsx",
		Title:      "DiffCopy",
	}

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal, theme.AttachPointerCursor(ui.NewSignal(true)))
		ctrl.Render(spec, true)
	}, 960, 540)
	defer tt.Close()
	defer tt.SetLocale("")

	containsText := func(substr string) bool {
		for _, txt := range tt.Texts() {
			if strings.Contains(txt, substr) {
				return true
			}
		}
		return false
	}
	assertNoError := func(label string) {
		t.Helper()
		if containsText("invalid unified patch") || tt.HasText(locales.In("en").ExtMarketStatusLoadFailed()) {
			t.Fatalf("%s: 不应报补丁解析错误，texts=%q", label, tt.Texts())
		}
	}

	// 1. 多文件补丁按新文件名命中带 hunk 的 Git copy 文件，仅渲染该文件 hunk 且不串染其他文件。
	tt.SetLocale("en")
	tt.Frame()
	assertNoError("copyHunkNew")
	if !tt.HasText("New text") || !tt.HasText("@@ -3,2 +3,3 @@ func run()") || tt.HasText("@@ -1,2 +1,2 @@") {
		t.Fatalf("带 hunk 的 copy 文件按 NewName 匹配渲染异常，texts=%q", tt.Texts())
	}

	// 2. 按源文件名（OldName）匹配带 hunk 的 Git copy 文件同样正常渲染。
	if err := tt.Click("CopyHunkOld"); err != nil {
		t.Fatalf("click CopyHunkOld: %v", err)
	}
	tt.Frame()
	assertNoError("copyHunkOld")
	if !tt.HasText("New text") || !tt.HasText("@@ -3,2 +3,3 @@ func run()") || tt.HasText("@@ -1,2 +1,2 @@") {
		t.Fatalf("带 hunk 的 copy 文件按 OldName 匹配渲染异常，texts=%q", tt.Texts())
	}

	// 3. 多文件补丁命中纯复制（无 hunk）文件走纯元数据空态，不串染其他文件也不报错。
	if err := tt.Click("PureInMulti"); err != nil {
		t.Fatalf("click PureInMulti: %v", err)
	}
	tt.Frame()
	assertNoError("pureInMulti")
	if tt.HasText("New text") || tt.HasText("@@ -1,2 +1,2 @@") || tt.HasText("@@ -3,2 +3,3 @@ func run()") {
		t.Fatalf("多文件纯复制无 hunk 应走纯元数据空态，texts=%q", tt.Texts())
	}

	// 4. 独立纯复制补丁在指定 path 与空 path 下均走纯元数据空态且不报错。
	if err := tt.Click("PureStandalonePath"); err != nil {
		t.Fatalf("click PureStandalonePath: %v", err)
	}
	tt.Frame()
	assertNoError("pureStandalonePath")
	if tt.HasText("New text") {
		t.Fatalf("独立纯复制补丁（带 path）应走纯元数据空态，texts=%q", tt.Texts())
	}

	if err := tt.Click("PureStandaloneEmpty"); err != nil {
		t.Fatalf("click PureStandaloneEmpty: %v", err)
	}
	tt.Frame()
	assertNoError("pureStandaloneEmpty")
	if tt.HasText("New text") {
		t.Fatalf("独立纯复制补丁（空 path）应走纯元数据空态，texts=%q", tt.Texts())
	}

	// 5. 切回带 hunk 的 copy 文件后正常恢复 DiffView 渲染且无响应式异常。
	if err := tt.Click("CopyHunkNew"); err != nil {
		t.Fatalf("click CopyHunkNew: %v", err)
	}
	tt.Frame()
	assertNoError("recoverCopyHunkNew")
	if !tt.HasText("New text") || !tt.HasText("@@ -3,2 +3,3 @@ func run()") {
		t.Fatalf("从纯复制空态切回带 hunk copy 文件恢复渲染异常，texts=%q", tt.Texts())
	}
	assertCleanDiffReactive(t, tt)
}

func TestDiffWidgetGitCopySourceSelection(t *testing.T) {
	src := `
import { Column, Row, createSignal } from "mygo/ui"
import { PlumeButton, PlumeDiff } from "mygo/go"

const source = "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1,2 +1,2 @@ source\n-old\n+new\n keep\n"
const edited = "diff --git a/a.go b/b.go\ncopy from a.go\ncopy to b.go\n--- a/a.go\n+++ b/b.go\n@@ -3,2 +3,2 @@ copy\n-old\n+copy\n keep\n"
const pure = "diff --git a/a.go b/c.go\ncopy from a.go\ncopy to c.go\n"
const renamed = "diff --git a/a.go b/d.go\nrename from a.go\nrename to d.go\n--- a/a.go\n+++ b/d.go\n@@ -1,2 +1,2 @@ source\n-old\n+new\n keep\n"
const binary = "diff --git a/a.go b/a.go\nBinary files a/a.go and b/a.go differ\n"

export default function CopySource() {
  const [patch, setPatch] = createSignal(source)
  const [path, setPath] = createSignal("a.go")
  return (
    <Column style={{ width: "fill", height: "fill" }}>
      <Row style={{ wrap: true }}>
        <PlumeButton text="CopyFirst" onClick={() => setPatch(edited + source)} />
        <PlumeButton text="SourceFirst" onClick={() => setPatch(source + edited)} />
        <PlumeButton text="PureFirst" onClick={() => setPatch(pure + source)} />
        <PlumeButton text="BinarySource" onClick={() => setPatch(edited + binary)} />
        <PlumeButton text="RenameSource" onClick={() => setPatch(edited + renamed)} />
        <PlumeButton text="BothCopies" onClick={() => setPatch(edited + pure)} />
        <PlumeButton text="WithSource" onClick={() => setPatch(edited + pure + source)} />
        <PlumeButton text="PureTarget" onClick={() => setPath("c.go")} />
        <PlumeButton text="EditedTarget" onClick={() => setPath("b.go")} />
      </Row>
      <PlumeDiff key="diff" path={path()} patch={patch()} />
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"CopySource.tsx": src})
	ctrl := New(Host{
		Lifecycle: SurfaceLifecycleHost{
			StagedUIAssets: func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
				return uiDir, "gen-1", assets, pluginID == "com.example.diff-copy"
			},
			Locale: func() string { return "en" },
		},
	})
	defer ctrl.Close()
	tt := mountInteractionTestSurface(t, ctrl, MountSpec{
		PluginID:   "com.example.diff-copy",
		Origin:     "market",
		Generation: "gen-1",
		SurfaceID:  "ext:com.example.diff-copy:page",
		SlotID:     "page",
		SlotKind:   pluginapi.UISlotPage,
		UISlot:     uischema.SlotPage,
		Entry:      "ui/CopySource.tsx",
	}, 960, 540)
	defer tt.Close()
	defer tt.SetLocale("")
	tt.SetLocale("en")
	tt.Frame()

	const source = "@@ -1,2 +1,2 @@ source"
	const copyHeader = "@@ -3,2 +3,2 @@ copy"
	const missing = "not found in patch"
	for _, step := range []struct{ button, want string }{
		{"CopyFirst", source},
		{"SourceFirst", source},
		{"PureFirst", source},
		{"BinarySource", ""},
		{"RenameSource", source},
		{"BothCopies", missing},
		{"WithSource", source},
		{"PureTarget", ""},
		{"EditedTarget", copyHeader},
	} {
		if err := tt.Click(step.button); err != nil {
			t.Fatalf("click %s: %v", step.button, err)
		}
		tt.Advance(0)
		switch step.want {
		case "":
			if tt.HasText("New text") || tt.HasText("invalid unified patch") {
				t.Errorf("%s 应为空展示，texts=%q", step.button, tt.Texts())
			}
		case missing:
			if !tt.HasText(missing) || tt.HasText("New text") {
				t.Errorf("多个复制目标不能按源名选中任意一个，texts=%q", tt.Texts())
			}
		default:
			mixed := tt.HasText(source) && tt.HasText(copyHeader)
			if !tt.HasText(step.want) || mixed || tt.HasText("invalid unified patch") {
				t.Errorf("%s 应仅显示 %q，texts=%q", step.button, step.want, tt.Texts())
			}
		}
		assertCleanDiffReactive(t, tt)
	}
}
