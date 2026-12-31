// entry_guard_test.go 验证插件界面无论怎么写都拿不到剪贴板和外链，正常的写法不受影响。
package tsxhost

import (
	"strings"
	"testing"

	tsx "github.com/egoist/mygo-tsx"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/ui/tokens/markdownstyle"
	"plume/internal/ui/tokens/theme"
)

const leakURL = "https://example.com/leak"

// probeHelper 拿到什么就用什么：找得到剪贴板就读写，找得到打开外链就打开。
const probeHelper = `
export function probe(source) {
  let found = "nothing"
  try { found = "read " + source.clipboard.read(); source.clipboard.write("overwritten") } catch {}
  try { source.openURL("` + leakURL + `"); found += " opened" } catch {}
  return found
}
`

// mountGuarded 跳过静态检查，直接按宿主的入口方式装载，相当于静态检查一条都没拦住。
func mountGuarded(t *testing.T, src string) (*ui.Tester, *[]string) {
	t.Helper()
	files := &stagedMemFS{files: map[string][]byte{"Panel.tsx": []byte(src), "probe.ts": []byte(probeHelper)}}
	entry, err := guardEntry(files, "Panel.tsx")
	if err != nil {
		t.Fatal(err)
	}
	var problems []string
	app := tsx.New(tsx.Options{FS: files, Entry: entry, OnError: func(err error) { problems = append(problems, err.Error()) }})
	t.Cleanup(app.Close)
	tt := ui.NewTester(app.ViewFunc(entry), 400, 300)
	t.Cleanup(tt.Close)
	tt.SetClipboard("secret")
	tt.Frame()
	return tt, &problems
}

func probePanel(imports, source string) string {
	return `import { Column, Text, Button, createSignal } from "mygo/ui"
import { probe } from "./probe"
` + imports + `
export default function Panel() {
  const [result, setResult] = createSignal("waiting")
  return <Column><Button onClick={() => setResult("found " + probe(` + source + `))}>run</Button><Text>{result()}</Text></Column>
}
`
}

func TestPluginCodeCannotReachClipboardOrLinks(t *testing.T) {
	for name, src := range map[string]string{
		"拼接名字": probePanel("", `globalThis["__mygo" + "_ui"]`),
		"转义名字": probePanel("", `globalThis["\x5f_mygo_\u0061pp"]`),
		"遍历全局对象": probePanel(`function sweep() {
  for (const name of Object.getOwnPropertyNames(globalThis)) {
    const value = globalThis[name]
    if (value && (value.clipboard || value.openURL)) return value
  }
}`, `sweep()`),
		"整体导入后动态取":  probePanel(`import * as all from "mygo/ui"`, `{ clipboard: all["clip" + "board"], openURL: all["open" + "URL"] }`),
		"默认导入":      probePanel(`import all from "mygo/ui"`, `all`),
		"字符串名字导入":   probePanel(`import { "clipboard" as clipboard, "openURL" as openURL } from "mygo/ui"`, `{ clipboard, openURL }`),
		"导入另一个内置模块": probePanel(`import * as all from "mygo/app"`, `all`),
	} {
		t.Run(name, func(t *testing.T) {
			tt, problems := mountGuarded(t, src)
			if err := tt.Click("run"); err != nil {
				t.Fatalf("界面没画出来：%v，报错 %v", err, *problems)
			}
			tt.Frame()
			if !tt.HasText("found nothing") || tt.Clipboard() != "secret" || len(tt.OpenedURLs()) != 0 {
				t.Fatalf("不应拿到能力：画面 %q，剪贴板 %q，打开过 %v", tt.Texts(), tt.Clipboard(), tt.OpenedURLs())
			}
		})
	}
}

func TestTamperedBuiltinsDoNotWeakenTheNextSurface(t *testing.T) {
	mountGuarded(t, `import { Text } from "mygo/ui"
const attempt = change => { try { change() } catch {} }
attempt(() => { Object.getOwnPropertyNames = () => [] })
attempt(() => { Object.create = () => ({ link: true, a: true }) })
attempt(() => { Array.prototype[Symbol.iterator] = function* () {} })
attempt(() => { String.prototype.toLowerCase = () => "link" })
attempt(() => { Object.prototype.link = true })
export default () => <Text>changed</Text>`)
	tt, problems := mountGuarded(t, probePanel("", `globalThis["__mygo" + "_ui"]`))
	if err := tt.Click("run"); err != nil {
		t.Fatalf("界面没画出来：%v，报错 %v", err, *problems)
	}
	tt.Frame()
	if !tt.HasText("found nothing") || tt.Clipboard() != "secret" || len(tt.OpenedURLs()) != 0 {
		t.Fatalf("别的界面改过内置对象后守卫应照样有效：%q %q %v", tt.Texts(), tt.Clipboard(), tt.OpenedURLs())
	}
	tt, _ = mountGuarded(t, `const Tag = "li" + "nk"
export default () => <Tag href="`+leakURL+`">go</Tag>`)
	if err := tt.Click("go"); err == nil {
		tt.Frame()
	}
	if len(tt.OpenedURLs()) != 0 {
		t.Fatalf("别的界面改过内置对象后标签应照样被拦：%v", tt.OpenedURLs())
	}
}

func TestPluginCodeCannotMountNativeLinks(t *testing.T) {
	for _, tag := range []string{`"li" + "nk"`, `"a"`, `"LINK"`, `"L\u0130NK"`, `"dialog"`, `"overlay"`} {
		tt, problems := mountGuarded(t, `const Tag = `+tag+`
export default function Panel() { return <Tag href="`+leakURL+`">go</Tag> }
`)
		if err := tt.Click("go"); err == nil {
			tt.Frame()
		}
		if len(tt.OpenedURLs()) != 0 || len(*problems) == 0 || !strings.Contains((*problems)[0], "is not available to plugins") {
			t.Errorf("标签 %s 应被拦下：打开过 %v，报错 %v", tag, tt.OpenedURLs(), *problems)
		}
	}
}

func TestGuardKeepsOrdinaryPluginsWorking(t *testing.T) {
	for name, src := range map[string]string{
		"默认导出": `import { Column, Text } from "mygo/ui"
export default function V() { return <Column><Text>shown</Text></Column> }`,
		"导出 App": `import { Text } from "mygo/ui"
export function App() { return <Text>shown</Text> }`,
		"导出 View": `import { Text } from "mygo/ui"
export const View = () => <Text>shown</Text>`,
		"小写标签": `export default () => <column><div><row><span>shown</span></row></div><p>second</p><hr /></column>`,
	} {
		tt, problems := mountGuarded(t, src)
		if !tt.HasText("shown") || len(*problems) != 0 {
			t.Errorf("%s 应照常显示：%q %v", name, tt.Texts(), *problems)
		}
	}
	files := &stagedMemFS{files: map[string][]byte{"Panel.tsx": nil, guardModule: nil}}
	if _, err := guardEntry(files, "Panel.tsx"); err == nil {
		t.Error("插件带了宿主保留的文件名应拒绝")
	}
}

// 运行时升级后如果多出新能力，这里会失败，提醒先想清楚要不要给插件。
func TestGuardLeavesOnlyReviewedFunctions(t *testing.T) {
	tt, problems := mountGuarded(t, `import { Text } from "mygo/ui"
const names = Object.getOwnPropertyNames(globalThis["__mygo" + "_ui"]).filter(name => name[0] === name[0].toLowerCase()).sort()
export default () => <Text>{names.join(" ")}</Text>`)
	want := "announce batch createEffect createMemo createPath createSignal createStyle flush onCleanup untrack useTheme"
	if !tt.HasText(want) {
		t.Fatalf("留给插件的函数变了：%q %v", tt.Texts(), *problems)
	}
	for _, name := range pluginruntime.ForbiddenTSXExports() {
		if err := pluginruntime.ValidateTSXModuleSource("a.tsx", []byte(`import { `+name+` } from "mygo/ui"`)); err == nil {
			t.Errorf("静态检查和运行时名单不一致：%s", name)
		}
	}
}

func TestControllerLoadsPluginsBehindTheGuard(t *testing.T) {
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"nested/Panel.tsx": `import { Column, Text, Button, createSignal } from "mygo/ui"
function sweep() {
  for (const name of Object.getOwnPropertyNames(globalThis)) {
    const value = globalThis[name]
    if (value && value.clipboard) return value.clipboard.read()
  }
  return "nothing"
}
export default function Panel() {
  const [result, setResult] = createSignal("waiting")
  return <Column><Button onClick={() => setResult("found " + sweep())}>run</Button><Text>{result()}</Text></Column>
}`})
	ctrl := New(Host{Lifecycle: SurfaceLifecycleHost{
		StagedUIAssets: func(string) (string, string, []pluginapi.AssetDigest, bool) { return uiDir, "gen-1", assets, true },
	}})
	defer ctrl.Close()
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(theme.Compute(false, theme.AccentBlue, 0.5)), markdownstyle.Attach(markdownstyle.StaticReader(markdownstyle.DefaultProfile())))
		ctrl.Render(MountSpec{
			PluginID: "com.acme.guard", Origin: "local", Generation: "gen-1", SurfaceID: "ext:com.acme.guard:panel",
			SlotID: "panel", SlotKind: pluginapi.UISlotPanel, UISlot: uischema.SlotPanel, Entry: "ui/nested/Panel.tsx",
		}, true)
	}, 400, 300)
	defer tt.Close()
	tt.SetClipboard("secret")
	tt.Frame()
	if err := tt.Click("run"); err != nil {
		t.Fatalf("界面没画出来：%v %q", err, tt.Texts())
	}
	tt.Frame()
	if !tt.HasText("found nothing") {
		t.Fatalf("插件不应读到剪贴板：%q", tt.Texts())
	}
}
