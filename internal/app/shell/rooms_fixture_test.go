// rooms_fixture_test.go 登记一个只在测试里用的插件「房间」：一个带侧栏的独立页，侧栏列出房间和成员，
// 选中房间时借用主对话的右侧面板，选中成员时不借。顶行、面板、切页这些壳层用例拿它当载体，不依赖具体插件。
package shell

import (
	"context"
	"io"
	"path/filepath"
	"slices"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"

	"plume/internal/app/shell/pluginui"
	"plume/internal/app/state"
	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

const (
	roomsPluginID    = "com.plumeai.test-rooms"
	roomsPageSlot    = "rooms"
	roomsPageSurface = "ext:" + roomsPluginID + ":" + roomsPageSlot
	roomsTitle       = "房间"
	roomsNewLabel    = "新建房间"
	roomsConfigLabel = "配置"
	roomsEmptyText   = "还没选房间"
)

// testRoom 是侧栏里的一行：Dir 非空的是房间，选中后以它为项目借用右侧面板；为空的是成员。
type testRoom struct {
	Name, Dir string
}

type roomsFixture struct {
	h    *harness
	rows *ui.Signal[[]testRoom]
	sel  *ui.Signal[string]
}

// openRoomsShell 挂上内置插件和测试插件「房间」并打开它的独立页。
func openRoomsShell(t *testing.T, h *harness) *roomsFixture {
	t.Helper()
	h.tester.SetLocale("zh-Hans")
	f := registerRooms(t, h, attachContractPluginsForCollabE2E(t, h))
	applyTestProvider(&h.app.App, &h.app.settings.providers, testProvider, "company/b")
	h.settle()
	h.app.actions.OpenRailPage(roomsPageSurface)
	h.notifyAll()
	h.settle()
	return f
}

// registerRooms 在已挂好内置插件的运行时里登记测试插件「房间」并等它就绪，不打开页面。
func registerRooms(t *testing.T, h *harness, pluginRT *pluginruntime.Runtime) *roomsFixture {
	t.Helper()
	f := &roomsFixture{h: h, rows: ui.NewSignalFunc([]testRoom(nil), slices.Equal), sel: ui.NewSignal("")}
	spec := pluginruntime.BuiltinContractSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              roomsPluginID,
			Version:         "1.0.0",
			DisplayName:     roomsTitle,
			Description:     "壳层用例的载体：带侧栏、借用右侧面板的独立页",
			API:             pluginapi.V2_13Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnStartup},
			Capabilities:    []pluginapi.CapabilityGrant{{Name: pluginapi.CapUIPublish}},
			UISlots: []pluginapi.UISlotDecl{
				{Kind: pluginapi.UISlotPage, ID: roomsPageSlot, Title: roomsTitle, Icon: "layers", Order: 5, DefaultNavSlot: pluginapi.NavSlotShortcutList},
				{Kind: pluginapi.UISlotPageSidebar, ID: "rooms-sidebar", PageID: roomsPageSlot, Title: roomsTitle, Icon: "layers"},
			},
		},
		RunStream: func(ctx context.Context, r io.Reader, w io.Writer) error {
			srv := pluginsdk.New(pluginapi.Identity{ID: roomsPluginID, Version: "1.0.0", API: pluginapi.V2_13Range})
			if err := srv.OnUIMount(func(context.Context, pluginapi.UIMountRequest, *pluginsdk.Host) error { return nil }); err != nil {
				return err
			}
			return srv.RunStream(ctx, r, w)
		},
	}
	if err := pluginRT.RegisterBuiltinContractPlugin(spec); err != nil {
		t.Fatalf("登记测试插件失败：%v", err)
	}
	for slot, build := range map[pluginui.NativeViewKey]func(pluginsurface.View){
		{PluginID: roomsPluginID, Slot: pluginapi.UISlotPage, SlotID: roomsPageSlot}:          f.buildPage,
		{PluginID: roomsPluginID, Slot: pluginapi.UISlotPageSidebar, SlotID: "rooms-sidebar"}: f.buildSidebar,
	} {
		if err := h.app.pluginUIMgr.RegisterNativeView(slot, build); err != nil {
			t.Fatalf("登记测试视图失败：%v", err)
		}
	}
	if err := pluginRT.RefreshAndSync(context.Background()); err != nil {
		t.Fatalf("刷新插件目录失败：%v", err)
	}
	h.applyUntil("测试插件就绪", func() bool {
		return slices.ContainsFunc(pluginRT.CatalogSnapshot(), func(e pluginruntime.PluginEntry) bool {
			return e.ID == roomsPluginID && e.Phase == "ready"
		})
	})
	h.app.extUI.InvalidateCatalogCache()
	return f
}

// add 往侧栏加几行。
func (f *roomsFixture) add(rows ...testRoom) {
	f.rows.Set(append(slices.Clone(f.rows.Peek()), rows...))
	f.h.settle()
}

// roomScopeKey 是房间 name 借用右侧面板时的作用域键。
func roomScopeKey(name string) string { return state.PanelScopeKey(roomsPageSurface, name) }

func (f *roomsFixture) row(name string) (testRoom, bool) {
	rows := f.rows.Get()
	i := slices.IndexFunc(rows, func(r testRoom) bool { return r.Name == name })
	if i < 0 {
		return testRoom{}, false
	}
	return rows[i], true
}

func roomsButton(key, label string, body func(), onClick func()) {
	ui.Row().Key(key).Style(s.Width(s.Fill), s.Height(30), s.Padding(0, 10), s.Align(s.Center), s.NoShrink(true)).
		Role(ui.RoleButton).Label(label).Focusable().OnClick(onClick).Children(body)
}

func (f *roomsFixture) buildSidebar(pluginsurface.View) {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		roomsButton("rooms-new", roomsNewLabel, func() { ui.Text(roomsNewLabel) }, func() {})
		ui.For(f.rows.Get, func(r testRoom) string { return r.Name }, func(r testRoom) {
			roomsButton("rooms-row-"+r.Name, r.Name, func() { ui.Text(r.Name).Style(s.SingleLine(true)) }, func() { f.sel.Set(r.Name) })
		})
	})
}

func (f *roomsFixture) buildPage(pluginsurface.View) {
	current := ui.NewMemo(func() testRoom { r, _ := f.row(f.sel.Get()); return r })
	ui.Watch(current.Get, func(r, _ testRoom) {
		scope := state.PanelScope{}
		if r.Dir != "" {
			scope = state.PanelScope{Key: r.Name, Default: r.Dir, Projects: []state.PanelScopeProject{{ID: r.Name, Name: filepath.Base(r.Dir), Dir: r.Dir}}}
		}
		f.h.app.declareRailPanelScope(roomsPageSurface, scope)
	})
	ui.OnCleanup(func() { f.h.app.declareRailPanelScope(roomsPageSurface, state.PanelScope{}) })
	ui.DynamicOn(current.Get, func(r testRoom) {
		if r.Name == "" {
			ui.Text(roomsEmptyText)
			return
		}
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(0, 20), s.Gap(12)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Height(40), s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text(r.Name).Style(s.FontSize(15), s.SingleLine(true), s.TextColor(theme.Peek().Ink))
				ui.Spacer()
				ui.Box().Key("rooms-config").Style(s.Width(28), s.Height(28), s.NoShrink(true)).
					Role(ui.RoleButton).Label(roomsConfigLabel).Focusable().OnClick(func() {})
			})
			ui.Text(longWrapParagraph(r.Name, 1)).Style(s.FontSize(13), s.TextColor(theme.Peek().InkMuted))
		})
	})
}
