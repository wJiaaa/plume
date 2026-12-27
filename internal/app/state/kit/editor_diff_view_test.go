package kit

import (
	"bytes"
	"slices"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/overlay"
)

func TestEditorAndDiffViewPreserveRootAcrossLocaleSwitch(t *testing.T) {
	ed := &editor.State{Buffer: editor.NewBuffer("package demo\nfunc Hi() {}\n"), ReadOnly: true}
	ds := &editor.DiffState{
		Old: editor.NewBuffer("old\n"), New: editor.NewBuffer("new\n"),
		Layout: editor.DiffUnified, FitContent: true,
	}
	rootBuilds := 0
	tt := ui.NewTester(func() {
		rootBuilds++
		ui.Text(locales.SettingsTitle)
		EditorView(ed).Key("kit-ed-locale")
		DiffView(ds).Key("kit-diff-locale")
	}, 480, 320)
	defer tt.Close()
	defer tt.SetLocale("")

	tt.SetLocale("zh-Hans")
	tt.Frame()
	if rootBuilds != 1 || !tt.HasText(locales.In("zh-Hans").SettingsTitle()) {
		t.Fatalf("初始中文挂载异常：rootBuilds=%d texts=%q", rootBuilds, tt.Texts())
	}
	tt.SetLocale("en")
	tt.Frame()
	if rootBuilds != 1 || !tt.HasText(locales.In("en").SettingsTitle()) || !tt.HasText("New text") {
		t.Fatalf("挂载 EditorView/DiffView 后切英文不得触发根重建且 DiffView 应更新语言：rootBuilds=%d texts=%q", rootBuilds, tt.Texts())
	}
	tt.SetLocale("zh-Hans")
	tt.Frame()
	if rootBuilds != 1 || !tt.HasText(locales.In("zh-Hans").SettingsTitle()) || !tt.HasText("新文本") {
		t.Fatalf("挂载 EditorView/DiffView 后切回中文不得触发根重建且 DiffView 应切回中文：rootBuilds=%d texts=%q", rootBuilds, tt.Texts())
	}
	if len(tt.Untracked()) > 0 || len(tt.OwnedWrites()) > 0 || len(tt.StaticEffects()) > 0 {
		t.Fatalf("EditorView/DiffView 语言往返不应产生响应式诊断异常：untracked=%v ownedWrites=%v staticEffects=%v",
			tt.Untracked(), tt.OwnedWrites(), tt.StaticEffects())
	}
}

func TestEditorMenuAndCollapsedDiffFollowLocale(t *testing.T) {
	for _, layout := range []editor.DiffLayout{editor.DiffUnified, editor.DiffSplit} {
		common := strings.Repeat("line\n", 20)
		diff := &editor.DiffState{
			Old: editor.NewBuffer(common + "old\n"), New: editor.NewBuffer(common + "new\n"),
			Layout: layout, FitContent: true, LineSelection: true,
		}
		ed := &editor.State{Buffer: editor.NewBuffer("package sample\n"), ReadOnly: true}
		var ref ui.Element
		builds := 0
		tt := ui.NewTester(func() {
			builds++
			EditorViewWithMenu(ed, &ref, nil).Style(s.Width(s.Fill), s.Height(120))
			DiffView(diff).Style(s.Width(s.Fill))
		}, 900, 640)
		defer tt.Close()
		tt.SetSystemMenus(true)
		tt.SetLocale("zh-Hans")
		tt.Frame()
		ref.Focus()
		ed.Select(0, 7)
		tt.SetLocale("en")
		tt.Frame()
		if builds != 1 || !tt.HasText("New text") || !strings.Contains(strings.Join(tt.Texts(), " "), "unmodified lines") {
			t.Fatalf("长差异视图切换语言后根挂载=%d，文案=%v", builds, tt.Texts())
		}
		if !ref.Valid() || !ref.Focused() || ed.SelectedText() != "package" {
			t.Fatalf("编辑器状态丢失，焦点=%t，选区=%q", ed.Focused(), ed.SelectedText())
		}
		readMenuItems := func() []string {
			tt.Frame()
			tt.Frame()
			if tt.SystemMenu() != nil {
				t.Fatalf("只读 EditorView 不应弹出系统原生菜单：%v", tt.Menu())
			}
			var items []string
			for _, acc := range tt.AccessAll() {
				if acc.Role == ui.RoleMenuItem {
					items = append(items, acc.Name)
				}
			}
			return items
		}
		if err := tt.RightClick("Code editor"); err != nil {
			t.Fatalf("英文态右键失败：%v", err)
		}
		enItems := readMenuItems()
		if !slices.Contains(enItems, "Copy") || !slices.Contains(enItems, "Select All") || slices.Contains(enItems, "Cut") || slices.Contains(enItems, "Selection") {
			t.Fatalf("切换后英文菜单异常：%v", enItems)
		}
		tt.Key(0, ui.KeyEscape)
		tt.Advance(220 * time.Millisecond)
		if ed.SelectedText() != "package" {
			t.Fatalf("按 Escape 关闭菜单后不应清空原有选区，got=%q", ed.SelectedText())
		}
		tt.SetLocale("zh-Hans")
		tt.Frame()
		if err := tt.RightClick("代码编辑器"); err != nil {
			t.Fatalf("中文态右键失败：%v", err)
		}
		zhItems := readMenuItems()
		if !slices.Contains(zhItems, "复制") || !slices.Contains(zhItems, "全选") || slices.Contains(zhItems, "剪切") || slices.Contains(zhItems, "选择") || builds != 1 {
			t.Fatalf("中文菜单未恢复或整窗重建：%v，根挂载=%d", zhItems, builds)
		}
		tt.Key(0, ui.KeyEscape)
		tt.Advance(220 * time.Millisecond)
	}
}

func TestReadOnlyEditorContextMenuActionsAndStyle(t *testing.T) {
	ed := &editor.State{
		Buffer:            editor.NewBuffer("package demo\nfunc Hello() string { return \"ok\" }\n"),
		ReadOnly:          true,
		GutterPadding:     10,
		Whitespace:        editor.WhitespaceNone,
		NoStickyScroll:    true,
		NoScrollbarCarets: true,
	}
	var ref ui.Element
	extraClicked := false
	tt := ui.NewTester(func() {
		EditorViewWithMenu(ed, &ref, func(m locales.Messages, closeMenu func()) {
			overlay.MenuSeparator()
			overlay.MenuItem(overlay.MenuItemSpec{
				Key:   "test-extra",
				Title: m.SettingsRevealInFinder,
				OnClick: func() {
					closeMenu()
					extraClicked = true
				},
			})
		}).Style(s.Width(s.Fill), s.Height(200))
	}, 640, 320)
	defer tt.Close()
	defer tt.SetLocale("")
	tt.SetLocale("zh-Hans")
	tt.Frame()

	// 1. 选中一段文字后右键，应弹出 Plume 自绘菜单且点击「复制」写入剪贴板。
	ed.Select(0, 12)
	tt.Frame()
	if err := tt.RightClick("代码编辑器"); err != nil {
		t.Fatalf("右键只读编辑器失败：%v", err)
	}
	tt.Frame()
	tt.Frame()
	if err := tt.Click("复制"); err != nil {
		t.Fatalf("点击「复制」失败：%v", err)
	}
	tt.Frame()
	if got := tt.Clipboard(); got != "package demo" {
		t.Fatalf("点击「复制」后剪贴板应为选中文本，got=%q", got)
	}

	// 2. 右键点击「全选」应选中全部正文并保持焦点。
	if err := tt.RightClick("代码编辑器"); err != nil {
		t.Fatalf("第二次右键失败：%v", err)
	}
	tt.Frame()
	tt.Frame()
	if err := tt.Click("全选"); err != nil {
		t.Fatalf("点击「全选」失败：%v", err)
	}
	tt.Frame()
	tt.Frame()
	if got := ed.SelectedText(); got != ed.Buffer.String() {
		t.Fatalf("点击「全选」应选中全文，got=%q want=%q", got, ed.Buffer.String())
	}

	// 3. 验证追加的业务菜单项可执行，且同 Buffer 的独立窗格 State 保持相同只读配置且互不干扰。
	if err := tt.RightClick("代码编辑器"); err != nil {
		t.Fatalf("第三次右键失败：%v", err)
	}
	tt.Frame()
	tt.Frame()
	if err := tt.Click("在访达中显示"); err != nil {
		t.Fatalf("点击追加菜单项失败：%v", err)
	}
	tt.Frame()
	if !extraClicked {
		t.Fatal("追加的右键菜单项回调未触发")
	}
	peer := &editor.State{
		Buffer:            ed.Buffer,
		ReadOnly:          ed.ReadOnly,
		GutterPadding:     ed.GutterPadding,
		Whitespace:        ed.Whitespace,
		NoStickyScroll:    ed.NoStickyScroll,
		NoScrollbarCarets: ed.NoScrollbarCarets,
	}
	if peer.Buffer != ed.Buffer || peer.GutterPadding != 10 || peer.Whitespace != editor.WhitespaceNone || !peer.NoStickyScroll || !peer.NoScrollbarCarets {
		t.Fatalf("共享 Buffer 的独立窗格 State 应保留只读编辑器样式配置：%+v", peer)
	}
	if len(tt.Untracked()) > 0 || len(tt.OwnedWrites()) > 0 || len(tt.StaticEffects()) > 0 {
		t.Fatalf("只读编辑器右键菜单存在响应式告警：untracked=%v ownedWrites=%v staticEffects=%v",
			tt.Untracked(), tt.OwnedWrites(), tt.StaticEffects())
	}
}

func TestDiffViewRemountsCleanlyAcrossLayoutSwitch(t *testing.T) {
	var oldB, newB strings.Builder
	for i := 1; i <= 12; i++ {
		oldB.WriteString("  same_key: same_val\n")
		newB.WriteString("  same_key: same_val\n")
	}
	oldB.WriteString("  - name: long-deleted-entry-192.0.2.100-extra-suffix\n")
	oldB.WriteString("    uuid: 00000000-1111-2222-3333-444444444444\n")
	oldB.WriteString("    extra: deleted_line_tail\n")
	for i := 1; i <= 4; i++ {
		oldB.WriteString("  - IP-CIDR,198.51.100.10/32,DIRECT,no-resolve\n")
		newB.WriteString("  - IP-CIDR,198.51.100.10/32,DIRECT,no-resolve\n")
	}
	th := &editor.Theme{
		Background: s.RGB(30, 30, 30),
		Text:       s.RGB(212, 212, 212),
		LineNumber: s.RGB(112, 112, 112),
		Added:      s.RGB(63, 185, 80),
		Deleted:    s.RGB(248, 81, 73),
		Modified:   s.RGB(88, 166, 255),
	}
	makeDS := func(layout editor.DiffLayout) *editor.DiffState {
		return &editor.DiffState{
			Old:          editor.NewBuffer(oldB.String()),
			New:          editor.NewBuffer(newB.String()),
			Layout:       layout,
			Wrap:         true,
			ContextLines: 3,
			FitContent:   true,
			Theme:        th,
			Font:         editor.Font{Family: "monospace", Size: 12},
			LineHeight:   1.5,
		}
	}

	// 基线：直接以 DiffUnified 挂载在 480px 下的真渲染像素。
	refDS := makeDS(editor.DiffUnified)
	refTT := ui.NewTester(func() {
		DiffView(refDS).Style(s.Width(s.Fill))
	}, 480, 640)
	defer refTT.Close()
	refTT.SetLocale("en")
	refTT.SetDark(true)
	refTT.Frame()
	refTT.Frame()
	wantUnifiedPix := append([]byte(nil), refTT.Image().Pix...)

	// 待测：两个独立窗格共享同一对 Old/New Buffer，各自持有独占 *editor.DiffState，
	// 先以 DiffSplit 挂载，再经 RefreshDiffState 切 DiffUnified 与切回 DiffSplit。
	sharedOld := editor.NewBuffer(oldB.String())
	sharedNew := editor.NewBuffer(newB.String())
	makeSharedDS := func(layout editor.DiffLayout) *editor.DiffState {
		return &editor.DiffState{
			Old:          sharedOld,
			New:          sharedNew,
			Layout:       layout,
			Wrap:         true,
			ContextLines: 3,
			FitContent:   true,
			Theme:        th,
			Font:         editor.Font{Family: "monospace", Size: 12},
			LineHeight:   1.5,
		}
	}
	primaryDS := makeSharedDS(editor.DiffSplit)
	peerDS := makeSharedDS(editor.DiffSplit)
	tt := ui.NewTester(func() {
		DiffView(primaryDS).Key("kit-layout-primary").Style(s.Width(s.Fill))
	}, 480, 640)
	defer tt.Close()
	tt.SetLocale("en")
	tt.SetDark(true)
	tt.Frame()
	tt.Frame()

	ttPeer := ui.NewTester(func() {
		DiffView(peerDS).Key("kit-layout-peer").Style(s.Width(s.Fill))
	}, 480, 640)
	defer ttPeer.Close()
	ttPeer.SetLocale("en")
	ttPeer.SetDark(true)
	ttPeer.Frame()
	ttPeer.Frame()

	if !tt.HasText("Old text") || !tt.HasText("New text") {
		t.Fatalf("初始 DiffSplit 应同时挂载旧/新双侧编辑器，texts=%q", tt.Texts())
	}
	if !ttPeer.HasText("Old text") || !ttPeer.HasText("New text") {
		t.Fatalf("共享 Buffer 的第二窗格应以 DiffSplit 挂载，texts=%q", ttPeer.Texts())
	}

	// 1. 仅将主窗格从 DiffSplit -> DiffUnified：主窗格必须卸载旧侧与中缝且逐字节对齐基线，第二窗格保持 DiffSplit 互不干扰。
	primaryDS.Layout = editor.DiffUnified
	RefreshDiffState(primaryDS)
	tt.Frame()
	tt.Frame()
	ttPeer.Frame()
	ttPeer.Frame()

	if tt.HasText("Old text") || !tt.HasText("New text") {
		t.Fatalf("切回 DiffUnified 后不应残留旧侧编辑器，texts=%q", tt.Texts())
	}
	if !bytes.Equal(tt.Image().Pix, wantUnifiedPix) {
		t.Fatal("DiffSplit 切回 DiffUnified 后像素与直接挂载 DiffUnified 不一致（疑似残留旧侧编辑器或中缝重叠）")
	}
	if !ttPeer.HasText("Old text") || !ttPeer.HasText("New text") {
		t.Fatalf("主窗格切换布局不应破坏共享 Buffer 的第二窗格 DiffSplit 态，texts=%q", ttPeer.Texts())
	}

	// 2. 第二窗格也切到 DiffUnified，像素同样逐字节一致；随后双窗格再切回 DiffSplit。
	peerDS.Layout = editor.DiffUnified
	RefreshDiffState(peerDS)
	ttPeer.Frame()
	ttPeer.Frame()
	if ttPeer.HasText("Old text") || !bytes.Equal(ttPeer.Image().Pix, wantUnifiedPix) {
		t.Fatalf("第二窗格切回 DiffUnified 后像素/结构异常，texts=%q", ttPeer.Texts())
	}

	primaryDS.Layout = editor.DiffSplit
	peerDS.Layout = editor.DiffSplit
	RefreshDiffState(primaryDS)
	RefreshDiffState(peerDS)
	tt.Frame()
	tt.Frame()
	ttPeer.Frame()
	ttPeer.Frame()

	if !tt.HasText("Old text") || !tt.HasText("New text") {
		t.Fatalf("切回 DiffSplit 后应重新挂载旧侧编辑器，texts=%q", tt.Texts())
	}
	if !ttPeer.HasText("Old text") || !ttPeer.HasText("New text") {
		t.Fatalf("第二窗格切回 DiffSplit 后应重新挂载旧侧编辑器，texts=%q", ttPeer.Texts())
	}
	for name, cur := range map[string]*ui.Tester{"primary": tt, "peer": ttPeer} {
		if len(cur.Untracked()) > 0 || len(cur.OwnedWrites()) > 0 || len(cur.StaticEffects()) > 0 {
			t.Fatalf("%s 布局切换存在响应式诊断异常：untracked=%v ownedWrites=%v staticEffects=%v",
				name, cur.Untracked(), cur.OwnedWrites(), cur.StaticEffects())
		}
	}
}
