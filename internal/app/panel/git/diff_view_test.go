// diff_view_test.go 验证 Git Diff 多行选区评论与高亮清理、提交弹窗响应式保焦、720px 分栏阈值切换及 Diff 图片像素边界守卫。
package git

import (
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state"
	"plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/diffstream"
	"plume/internal/ui/tokens/theme"
)

func assertReactiveClean(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("发现未追踪信号读取 Untracked: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("发现视图/绑定内非法写信号 OwnedWrites: %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("发现静态无依赖副作用 StaticEffects: %v", se)
	}
}

func TestGitDiffSelectionCommentTargetsLiveStateAndClearsHighlight(t *testing.T) {
	repoRoot := t.TempDir()
	diffKey := GitChangeDiffKey("main.go", false)
	oldText := "package main\n\nfunc a() int {\n\treturn 1\n}\n"
	newText := "package main\n\nfunc a() int {\n\treturn 2\n}\nfunc b() int {\n\treturn 3\n}\n"
	doc, fit := buildGitDiffDoc("main.go", gitutil.FileDiffDetail{OldText: oldText, NewText: newText}, 0, 0, false)
	if doc == nil {
		t.Fatal("构造测试 DiffDocument 失败")
	}

	st := &TabState{
		Cwd: repoRoot,
		Status: gitutil.Status{
			IsRepo: true,
			Root:   repoRoot,
			Branch: "main",
			Changes: []gitutil.FileChange{
				{Path: "main.go", WorkTree: 'M', Unstaged: true},
			},
		},
	}
	st.EnsureMaps()
	st.OpenUnstaged["main.go"] = true
	entry := &DiffEntry{
		DiffDoc: doc,
		Fit:     fit,
	}
	st.DiffCache[diffKey] = entry

	a := &state.App{}
	h := &Host{
		Deps: Deps{
			PlumeEditorTheme: func(p theme.Palette, bg s.Color) *editor.Theme { return &editor.Theme{} },
		},
	}
	h.setTabState(3, st)
	ref := statewf.PanelTabRef{ID: 3, Kind: string(statewf.PanelGit)}

	lightPal := theme.Compute(false, theme.AccentBlue, 0.5)
	darkPal := theme.Compute(true, theme.AccentBlue, 0.5)
	var palSig *ui.Signal[theme.Palette]

	tt := ui.NewTesterWith(func() {
		palSig = ui.NewSignal(lightPal)
		theme.Bind(palSig)
		ui.Current().Root().Style(s.Background(theme.ColorOf(palSig, func(cur theme.Palette) s.Color { return cur.Shell })))
		BuildGitPane(a, h, ref)
	}, 720, 560, ui.TesterOptions{ReduceMotion: true})
	tt.Frame()

	// 1. 挂载窗格应独占 *editor.DiffState 并把 LineSelection/OnLineSelection 绑定到实时 ds。
	ds := entry.activeDiff()
	if ds == nil || !ds.LineSelection || ds.OnLineSelection == nil || ds.OnGutterButton == nil {
		t.Fatalf("wireGitDiffComments 应直接作用于实时挂载的 DiffState：ds=%v", ds)
	}

	// 2. 模拟多行选区评论触发：在实时 ds 上设置选区并打开评论草稿。
	selRange := editor.DiffLineRange{Side: editor.DiffNew, Start: 2, End: 4}
	ds.SetSelectedLines(selRange, true)
	ds.OnLineSelection(selRange)
	tt.Frame()

	if len(ds.Annotations) != 1 {
		t.Fatalf("触发多行评论草稿后应在实时 ds 上挂载 1 条草稿批注，got=%d", len(ds.Annotations))
	}
	if _, ok := ds.SelectedLines(); !ok {
		t.Fatal("打开草稿前选区应处于选中态")
	}

	// 3. 点击取消按钮应关闭草稿并立即清除实时 ds 的选区高亮。
	m := locales.In("")
	if err := tt.Click(m.CommonCancel()); err != nil {
		t.Fatalf("点击 Diff 评论取消按钮失败：%v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if _, ok := ds.SelectedLines(); ok {
		t.Fatal("取消 Diff 评论后应立即清除实时 ds 的多行选区高亮")
	}
	if len(ds.Annotations) != 0 {
		t.Fatalf("取消 Diff 评论后应移除草稿批注，got=%d", len(ds.Annotations))
	}

	// 4. 提交弹窗底栏按钮随草稿响应式启停且不丢焦，切深色主题原地生效且零诊断违规。
	st.CommitIncludeUnstaged = true
	st.CommitDialogOpen = true
	a.PanelSignals().BumpPanelModal()
	a.PanelSignals().BumpGit()
	tt.Frame()
	if st.CommitInput.Valid() {
		st.CommitInput.Focus()
		tt.Frame()
	}
	tt.Type("feat: commit test")
	tt.Frame()
	if st.CommitMsg != "feat: commit test" {
		t.Fatalf("提交说明输入期间不应重建丢字，got=%q", st.CommitMsg)
	}
	st.CommitDialogOpen = false
	a.PanelSignals().BumpPanelModal()
	a.PanelSignals().BumpGit()
	palSig.Set(darkPal)
	tt.Frame()

	assertReactiveClean(t, tt)
}

func TestGitDiffSplitThreshold720AndCleanRemount(t *testing.T) {
	v := newView(&state.App{}, nil)
	for _, tc := range []struct {
		width float32
		want  bool
	}{
		{0, false},
		{540, false},
		{719, false},
		{720, true},
		{860, true},
	} {
		if got := v.gitCanSplitWidth(tc.width); got != tc.want {
			t.Fatalf("gitCanSplitWidth(%v) = %v, want %v", tc.width, got, tc.want)
		}
	}

	repoRoot := t.TempDir()
	diffKey := GitChangeDiffKey("main.go", false)
	oldText := "package main\n\nfunc a() int {\n\treturn 1\n}\n"
	newText := "package main\n\nfunc a() int {\n\treturn 2\n}\n"
	doc, fit := buildGitDiffDoc("main.go", gitutil.FileDiffDetail{OldText: oldText, NewText: newText}, 0, 0, false)
	if doc == nil {
		t.Fatal("构造测试 DiffDocument 失败")
	}

	st := &TabState{
		Cwd: repoRoot,
		Status: gitutil.Status{
			IsRepo: true,
			Root:   repoRoot,
			Branch: "main",
			Changes: []gitutil.FileChange{
				{Path: "main.go", WorkTree: 'M', Unstaged: true},
			},
		},
	}
	st.EnsureMaps()
	st.OpenUnstaged["main.go"] = true
	entry := &DiffEntry{DiffDoc: doc, Fit: fit}
	st.DiffCache[diffKey] = entry

	wrap := true
	a := &state.App{Prefs: prefs.NewStore(prefs.Preferences{DiffSplit: true, DiffWrap: &wrap})}
	h := &Host{
		Deps: Deps{
			PlumeEditorTheme: func(_ theme.Palette, bg s.Color) *editor.Theme {
				return &editor.Theme{Background: bg, Text: s.RGB(212, 212, 212), Deleted: s.RGB(248, 81, 73)}
			},
		},
	}
	h.setTabState(4, st)
	ref := statewf.PanelTabRef{ID: 4, Kind: string(statewf.PanelGit)}
	widthSig := ui.NewSignal(float32(680))
	palSig := ui.NewSignal(theme.Compute(true, theme.AccentBlue, 0.5))

	tt := ui.NewTesterWith(func() {
		theme.Bind(palSig)
		ui.Box().Style(s.Width(widthSig.Get), s.Height(s.Fill)).Children(func() {
			BuildGitPane(a, h, ref)
		})
	}, 900, 560, ui.TesterOptions{ReduceMotion: true})
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	ds := entry.activeDiff()
	if ds == nil || ds.Layout != editor.DiffUnified || tt.HasText("旧文本") {
		t.Fatalf("Git 面板 680px (<720px) 应直接保持统一视图且不挂载旧侧编辑器，ds=%v texts=%q", ds, tt.Texts())
	}

	widthSig.Set(800)
	tt.Frame()
	tt.Frame()
	if ds.Layout != editor.DiffSplit || !tt.HasText("旧文本") || !tt.HasText("新文本") {
		t.Fatalf("Git 面板拉宽至 800px (>=720px) 应重建为分栏视图，layout=%v texts=%q", ds.Layout, tt.Texts())
	}

	widthSig.Set(680)
	tt.Frame()
	tt.Frame()
	if ds.Layout != editor.DiffUnified || tt.HasText("旧文本") || !tt.HasText("新文本") {
		t.Fatalf("Git 面板缩回 680px (<720px) 应重建回统一视图并卸载旧侧编辑器，layout=%v texts=%q", ds.Layout, tt.Texts())
	}
	assertReactiveClean(t, tt)
}

func gitImageHeader(width, height uint32) []byte {
	raw := make([]byte, 33)
	copy(raw, "\x89PNG\r\n\x1a\n")
	binary.BigEndian.PutUint32(raw[8:12], 13)
	copy(raw[12:16], "IHDR")
	binary.BigEndian.PutUint32(raw[16:20], width)
	binary.BigEndian.PutUint32(raw[20:24], height)
	raw[24], raw[25] = 8, 6
	binary.BigEndian.PutUint32(raw[29:33], crc32.ChecksumIEEE(raw[12:29]))
	return raw
}

func TestGitDiffImageDimensionsRetainPixelBoundary(t *testing.T) {
	for _, tc := range []struct {
		name          string
		width, height uint32
		want          bool
	}{
		{name: "small", width: 1200, height: 800, want: true},
		{name: "at-64-million", width: 8000, height: 8000, want: true},
		{name: "over-64-million", width: 8000, height: 8001, want: false},
		{name: "wide-under-limit", width: 64000, height: 1000, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := isGitDiffImageDimensionsSafe(gitImageHeader(tc.width, tc.height)); got != tc.want {
				t.Fatalf("原总像素边界改变，%dx%d got=%v want=%v", tc.width, tc.height, got, tc.want)
			}
		})
	}
	if !isGitDiffImageDimensionsSafe([]byte("unknown image format")) {
		t.Fatal("未知头格式应继续交给下游安全解码")
	}
	if bmp, width, height, tooLarge := decodeGitDiffBitmap(gitImageHeader(8000, 8001)); bmp != nil || width != 0 || height != 0 || !tooLarge {
		t.Fatalf("超限图片不得进入位图解码且必须返回 tooLarge=true，bmp=%v width=%d height=%d tooLarge=%v", bmp, width, height, tooLarge)
	}
}

func TestGitDualPaneSharedDiffDocIndependentLayoutScrollAndComments(t *testing.T) {
	repoRoot := t.TempDir()
	diffKey := GitChangeDiffKey("main.go", false)
	var oldB, newB strings.Builder
	oldB.WriteString("package main\n\n")
	newB.WriteString("package main\n\n")
	for i := 1; i <= 90; i++ {
		if i <= 3 || i >= 12 {
			fmt.Fprintf(&oldB, "func fn%02d() int { return %d }\n", i, i)
			fmt.Fprintf(&newB, "func fn%02d() int { return %d }\n", i, i+100)
		} else {
			fmt.Fprintf(&oldB, "func fn%02d() int { return %d }\n", i, i)
			fmt.Fprintf(&newB, "func fn%02d() int { return %d }\n", i, i)
		}
	}
	doc, _ := buildGitDiffDoc("main.go", gitutil.FileDiffDetail{OldText: oldB.String(), NewText: newB.String()}, 0, 0, false)
	if doc == nil {
		t.Fatal("构造测试 DiffDocument 失败")
	}

	st := &TabState{
		Cwd: repoRoot,
		Status: gitutil.Status{
			IsRepo: true,
			Root:   repoRoot,
			Branch: "main",
			Changes: []gitutil.FileChange{
				{Path: "main.go", WorkTree: 'M', Unstaged: true},
			},
		},
	}
	st.EnsureMaps()
	st.OpenUnstaged["main.go"] = true
	// Fit=false 走固定高度内滚容器，用于实测双窗格独立滚动。
	entry := &DiffEntry{DiffDoc: doc, Fit: false}
	st.DiffCache[diffKey] = entry

	wrap := true
	a := &state.App{Prefs: prefs.NewStore(prefs.Preferences{DiffSplit: true, DiffWrap: &wrap})}
	h := &Host{
		Deps: Deps{
			PlumeEditorTheme: func(_ theme.Palette, bg s.Color) *editor.Theme {
				return &editor.Theme{Background: bg, Text: s.RGB(212, 212, 212), Deleted: s.RGB(248, 81, 73)}
			},
		},
	}
	h.setTabState(9, st)
	ref := statewf.PanelTabRef{ID: 9, Kind: string(statewf.PanelGit)}
	palSig := ui.NewSignal(theme.Compute(true, theme.AccentBlue, 0.5))

	ttWide := ui.NewTesterWith(func() {
		theme.Bind(palSig)
		ui.Box().Key("git-pane-wide").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildGitPane(a, h, ref)
		})
	}, 820, 560, ui.TesterOptions{ReduceMotion: true})
	t.Cleanup(ttWide.Close)
	ttWide.SetLocale("zh-Hans")
	ttWide.Frame()
	ttWide.Frame()

	ttNarrow := ui.NewTesterWith(func() {
		theme.Bind(palSig)
		ui.Box().Key("git-pane-narrow").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildGitPane(a, h, ref)
		})
	}, 640, 560, ui.TesterOptions{ReduceMotion: true})
	t.Cleanup(ttNarrow.Close)
	ttNarrow.SetLocale("zh-Hans")
	ttNarrow.Frame()
	ttNarrow.Frame()

	if len(entry.mountedDiffs) != 2 {
		t.Fatalf("双窗格挂载同一 DiffEntry 应各自独占 DiffState，got=%d", len(entry.mountedDiffs))
	}
	dsWide, dsNarrow := entry.mountedDiffs[0], entry.mountedDiffs[1]
	if dsWide == dsNarrow {
		t.Fatal("双窗格不得复用同一个 *editor.DiffState 实例")
	}
	if dsWide.Old != doc.Old || dsNarrow.Old != doc.Old || dsWide.New != doc.New || dsNarrow.New != doc.New {
		t.Fatal("双窗格 DiffState 应共享同一对底层 Old/New *editor.Buffer")
	}
	if dsWide.Layout != editor.DiffSplit || dsNarrow.Layout != editor.DiffUnified {
		t.Fatalf("宽窗格(820px)与窄窗格(640px)应各自维持独立 Diff 布局，wide=%v narrow=%v", dsWide.Layout, dsNarrow.Layout)
	}

	// 独立滚动：滚动宽窗格不应联动窄窗格。
	dsWide.SetScrollY(260)
	ttWide.Frame()
	ttNarrow.Frame()
	if dsWide.ScrollY() <= 0 || dsNarrow.ScrollY() != 0 {
		t.Fatalf("双窗格 Diff 滚动应相互独立，wide=%v narrow=%v", dsWide.ScrollY(), dsNarrow.ScrollY())
	}

	// 评论批注同步：新增持久化评论后两窗格 DiffState 都应立即同步标注。
	storedPath := scopedDiffCommentPath(diffKey, "main.go")
	h.DiffCommentStore().Add(repoRoot, diffstream.DiffComment{
		Path: storedPath, Side: diffstream.CommentSideNew, StartLine: 5, EndLine: 5, Body: "双窗格共享批注验证",
	})
	a.PanelSignals().BumpGit()
	ttWide.Frame()
	ttNarrow.Frame()
	if len(dsWide.Annotations) != 1 || len(dsNarrow.Annotations) != 1 {
		t.Fatalf("新增评论后两窗格应同步挂载批注，wide=%d narrow=%d", len(dsWide.Annotations), len(dsNarrow.Annotations))
	}

	// 跨窗格取消评论草稿：在宽窗格选行开草稿，在窄窗格点取消后两窗格选区高亮均应清空。
	m := locales.In("zh-Hans")
	dsWide.SetScrollY(0)
	ttWide.Frame()
	selCancel := editor.DiffLineRange{Side: editor.DiffNew, Start: 2, End: 4}
	dsWide.SetSelectedLines(selCancel, true)
	dsWide.OnLineSelection(selCancel)
	ttNarrow.Frame()
	ttWide.Frame()
	if _, ok := dsWide.SelectedLines(); !ok {
		t.Fatal("打开草稿后宽窗格应保持多行选区高亮")
	}
	if len(dsWide.Annotations) != 2 || len(dsNarrow.Annotations) != 2 {
		t.Fatalf("开启评论草稿后双窗格均应显示草稿批注，wide=%d narrow=%d", len(dsWide.Annotations), len(dsNarrow.Annotations))
	}
	if err := ttNarrow.Click(m.GitP8CommentCancel()); err != nil {
		t.Fatalf("在窄窗格点击评论取消按钮失败：%v (texts=%v)", err, ttNarrow.Texts())
	}
	ttNarrow.Frame()
	ttWide.Frame()
	if _, ok := dsWide.SelectedLines(); ok {
		t.Fatal("在窄窗格取消评论草稿后，宽窗格的多行选区高亮必须同步清空")
	}
	if _, ok := dsNarrow.SelectedLines(); ok {
		t.Fatal("取消评论草稿后窄窗格选区必须为空")
	}

	// 跨窗格保存评论草稿：在宽窗格选行开草稿，在窄窗格输入并保存后两窗格选区均清空且同步新评论。
	selSave := editor.DiffLineRange{Side: editor.DiffNew, Start: 3, End: 4}
	dsWide.SetSelectedLines(selSave, true)
	dsWide.OnLineSelection(selSave)
	ttNarrow.Frame()
	ttNarrow.Frame()
	ttNarrow.Type("跨窗格保存批注")
	ttNarrow.Frame()
	if err := ttNarrow.Click(m.GitP8CommentSave()); err != nil {
		t.Fatalf("在窄窗格点击评论保存按钮失败：%v (texts=%v)", err, ttNarrow.Texts())
	}
	ttNarrow.Frame()
	ttWide.Frame()
	if _, ok := dsWide.SelectedLines(); ok {
		t.Fatal("在窄窗格保存评论草稿后，宽窗格的多行选区高亮必须同步清空")
	}
	if _, ok := dsNarrow.SelectedLines(); ok {
		t.Fatal("保存评论草稿后窄窗格选区必须为空")
	}
	if len(dsWide.Annotations) != 2 || len(dsNarrow.Annotations) != 2 {
		t.Fatalf("跨窗格保存评论后两窗格均应同步显示 2 条持久化批注，wide=%d narrow=%d", len(dsWide.Annotations), len(dsNarrow.Annotations))
	}
	assertReactiveClean(t, ttWide)
	assertReactiveClean(t, ttNarrow)
}
