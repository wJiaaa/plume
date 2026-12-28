// owned_widgets_test.go 验证按会话显示的 <PlumeChatPane>、<PlumeModelSelect>、<PlumeSessionRequests>、<PlumePanelScope> 与插件自带小图片的载入边界。
package tsxhost

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/ui/tokens/theme"
)

func TestOwnedSessionPaneAndModelSelect(t *testing.T) {
	src := `
import { Column, Text, createSignal } from "mygo/ui"
import { PlumeButton, PlumeChatPane, PlumeModelSelect } from "mygo/go"

export default function View() {
  const [sid, setSid] = createSignal("")
  const [model, setModel] = createSignal("claude-opus-5-6")
  return (
    <Column style={{ width: "fill", height: "fill" }}>
      <PlumeButton text="Open" onClick={() => setSid("s-1")} />
      <PlumeModelSelect key="m" value={() => model()} noEngines onChange={(id: string) => setModel(id)} />
      <Text>{() => "model:" + model()}</Text>
      <PlumeChatPane scopeKey="dm" sessionId={() => sid()} />
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"View.tsx": src})
	var shown []string
	var picked ModelSelectOptions
	ctrl := New(Host{
		StagedUIAssets: func(string) (string, string, []pluginapi.AssetDigest, bool) { return uiDir, "gen-1", assets, true },
		BuildChatPane:  func(_, _ string, o ChatPaneOptions) { shown = append(shown, o.ScopeKey+"/"+o.SessionID) },
		NewModelSelect: func(string, string) func(ModelSelectOptions) {
			return func(o ModelSelectOptions) { picked = o }
		},
		Locale: func() string { return "en" },
	})
	defer ctrl.Close()
	tt := ui.NewTester(func() {
		theme.Bind(ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) }), theme.AttachPointerCursor(ui.NewSignal(true)))
		ctrl.Render(MountSpec{
			PluginID: "com.example.team", Origin: "market", Generation: "gen-1", SurfaceID: "ext:team:page", SlotID: "page",
			SlotKind: pluginapi.UISlotPage, UISlot: uischema.SlotPage, Entry: "ui/View.tsx", InitialContext: json.RawMessage(`{}`),
		}, true)
	}, 640, 360)
	defer tt.Close()
	tt.Frame()

	if len(shown) != 0 {
		t.Fatalf("还没选会话时不该建窗格，got %v", shown)
	}
	if err := tt.Click("Open"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !slices.Equal(shown, []string{"dm/s-1"}) {
		t.Fatalf("选中会话后应显示它，got %v", shown)
	}
	if picked.Selected != "claude-opus-5-6" || !picked.NoEngines || picked.OnSelect == nil {
		t.Fatalf("模型菜单参数不对：%+v", picked)
	}
	picked.OnSelect("claude-sonnet-5-6")
	tt.Frame()
	if !tt.HasText("model:claude-sonnet-5-6") || picked.Selected != "claude-sonnet-5-6" {
		t.Fatalf("选中的模型没有回到界面，texts=%q selected=%q", tt.Texts(), picked.Selected)
	}
}

func TestSessionRequestsFollowTheDeclaredSessions(t *testing.T) {
	src := `
import { Column, createSignal } from "mygo/ui"
import { PlumeButton, PlumeSessionRequests } from "mygo/go"

export default function View() {
  const [list, setList] = createSignal([{ id: "s-1", label: "小满" }])
  return (
    <Column style={{ width: "fill", height: "fill" }}>
      <PlumeButton text="Add" onClick={() => setList([{ id: "s-1", label: "小满" }, { id: " ", label: "空" }, { id: "s-2" }])} />
      <PlumeSessionRequests key="req" sessions={() => JSON.stringify(list())} prefer={() => "s-2"} others />
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"View.tsx": src})
	var got SessionRequestsOptions
	builds := 0
	ctrl := New(Host{
		StagedUIAssets: func(string) (string, string, []pluginapi.AssetDigest, bool) { return uiDir, "gen-1", assets, true },
		BuildSessionRequests: func(pluginID, _ string, o SessionRequestsOptions) {
			if pluginID != "com.example.team" {
				t.Errorf("插件 ID 应由宿主给，got %q", pluginID)
			}
			builds++
			got = o
		},
		Locale: func() string { return "en" },
	})
	defer ctrl.Close()
	tt := ui.NewTester(func() {
		theme.Bind(ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) }), theme.AttachPointerCursor(ui.NewSignal(true)))
		ctrl.Render(MountSpec{
			PluginID: "com.example.team", Origin: "market", Generation: "gen-1", SurfaceID: "ext:team:page", SlotID: "page",
			SlotKind: pluginapi.UISlotPage, UISlot: uischema.SlotPage, Entry: "ui/View.tsx", InitialContext: json.RawMessage(`{}`),
		}, true)
	}, 640, 360)
	defer tt.Close()
	tt.Frame()

	if builds != 1 || got.Key != "req" || !got.Others || got.Prefer() != "s-2" {
		t.Fatalf("请求卡参数不对：builds=%d %+v", builds, got)
	}
	if ids := got.SessionIDs(); !slices.Equal(ids, []string{"s-1"}) || got.Source("s-1") != "小满" {
		t.Fatalf("应承接声明的会话，got %v", ids)
	}
	if err := tt.Click("Add"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if ids := got.SessionIDs(); !slices.Equal(ids, []string{"s-1", "s-2"}) || got.Source("s-2") != "" || builds != 1 {
		t.Fatalf("会话名单变了应原地更新、空 ID 略过，got %v builds=%d", ids, builds)
	}
}

func TestPanelScopeIsDeclaredAndFollowsTheData(t *testing.T) {
	src := `
import { Column, Text, createSignal } from "mygo/ui"
import { PlumeButton, PlumePanelScope } from "mygo/go"

export default function View() {
  const [scope, setScope] = createSignal("")
  const [added, setAdded] = createSignal(0)
  const room = { key: " g1 ", project: "/work/a", projects: [{ name: "A", path: "/work/a" }], sessions: [{ id: "s-1", label: "小满", member: "小满" }] }
  return (
    <Column style={{ width: "fill", height: "fill" }}>
      <PlumeButton text="Room" onClick={() => setScope(JSON.stringify(room))} />
      <PlumeButton text="Broken" onClick={() => setScope("{")} />
      <Text>{() => "added:" + added()}</Text>
      <PlumePanelScope scope={() => scope()} onAddProject={() => setAdded(added() + 1)} />
    </Column>
  )
}
`
	uiDir, assets := writeStagedTSXFixture(t, map[string]string{"View.tsx": src})
	var got []PanelScopeSpec
	ctrl := New(Host{
		StagedUIAssets: func(string) (string, string, []pluginapi.AssetDigest, bool) { return uiDir, "gen-1", assets, true },
		DeclarePanelScope: func(pluginID, surfaceID string, spec PanelScopeSpec) {
			if pluginID != "com.example.team" || surfaceID != "ext:team:page" {
				t.Errorf("插件和表面应由宿主给，got %q %q", pluginID, surfaceID)
			}
			got = append(got, spec)
		},
		Locale: func() string { return "en" },
	})
	defer ctrl.Close()
	tt := ui.NewTester(func() {
		theme.Bind(ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) }), theme.AttachPointerCursor(ui.NewSignal(true)))
		ctrl.Render(MountSpec{
			PluginID: "com.example.team", Origin: "market", Generation: "gen-1", SurfaceID: "ext:team:page", SlotID: "page",
			SlotKind: pluginapi.UISlotPage, UISlot: uischema.SlotPage, Entry: "ui/View.tsx", InitialContext: json.RawMessage(`{}`),
		}, true)
	}, 640, 360)
	defer tt.Close()
	click := func(label string) PanelScopeSpec {
		t.Helper()
		before := len(got)
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
		if len(got) != before+1 {
			t.Fatalf("点「%s」后应重新声明一次，got %d 次", label, len(got)-before)
		}
		return got[len(got)-1]
	}
	tt.Frame()

	spec := click("Room")
	if spec.Key != "g1" || spec.Project != "/work/a" || len(spec.Projects) != 1 || len(spec.Sessions) != 1 || spec.Sessions[0].Member != "小满" {
		t.Fatalf("声明的作用域不对：%+v", spec)
	}
	if spec.AddProject == nil {
		t.Fatal("写了 onAddProject 就应有「添加项目」")
	}
	spec.AddProject()
	tt.Frame()
	if !tt.HasText("added:1") {
		t.Fatalf("「添加项目」没有回到界面，texts=%q", tt.Texts())
	}
	if spec = click("Broken"); spec.Key != "" || len(spec.Projects) != 0 {
		t.Fatalf("写错的作用域应当作不借用面板，got %+v", spec)
	}
}

func TestPackagedImagesLoadOnlySmallDeclaredFiles(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	uiDir := filepath.Join(t.TempDir(), "ui")
	if err := os.MkdirAll(filepath.Join(uiDir, "avatars"), 0o755); err != nil {
		t.Fatal(err)
	}
	var assets []pluginapi.AssetDigest
	add := func(rel string, raw []byte, declare bool) {
		if err := os.WriteFile(filepath.Join(uiDir, filepath.FromSlash(rel)), raw, 0o600); err != nil {
			t.Fatal(err)
		}
		if sum := sha256.Sum256(raw); declare {
			assets = append(assets, pluginapi.AssetDigest{Path: "ui/" + rel, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(raw))})
		}
	}
	add("View.tsx", []byte(`import { Text } from "mygo/ui"; export default function V() { return <Text>x</Text> }`), true)
	add("avatars/fox.png", buf.Bytes(), true)
	add("avatars/broken.png", []byte("not a png"), true)
	add("avatars/huge.png", bytes.Repeat([]byte("P"), int(maxPackagedImageBytes)+1), true)
	add("avatars/stray.png", buf.Bytes(), false)

	memFS, _, err := buildStagedTSXFS(uiDir, assets, "ui/View.tsx")
	if err != nil {
		t.Fatal(err)
	}
	imgs := packagedImages{raw: memFS.images}
	if bmp, ok := imgs.bitmap("ui/avatars/fox.png"); !ok || bmp == nil {
		t.Fatal("清单里的小图片应能显示")
	}
	for _, ref := range []string{"ui/avatars/broken.png", "ui/avatars/huge.png", "ui/avatars/stray.png", "ui/../secret.png"} {
		if _, ok := imgs.bitmap(ref); ok {
			t.Errorf("%s 不该显示", ref)
		}
	}
	if _, err := memFS.Open("avatars/fox.png"); err == nil {
		t.Error("图片不该进脚本能导入的文件系统")
	}
}
