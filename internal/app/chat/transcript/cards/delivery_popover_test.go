// delivery_popover_test.go 验证文件交付卡基于 MyGo 原生 ui.PreviewCardBase 的悬停延时、移出保活与桥接、
// 键盘聚焦立即展开与 Esc 抑制重弹、右键菜单互斥、左键点击抑制以及卸载清理。
package cards

import (
	"image"
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/core/session"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func seedDeliveryPopoverFixture(t *testing.T) (*state.App, *state.SessionView, string, string) {
	t.Helper()
	dataDir := t.TempDir()
	ws := t.TempDir()
	mgr := filechanges.NewManager(dataDir)

	files := []struct {
		rel    string
		before string
		after  string
	}{
		{"README.md", "# Plume\nold readme\n", "# Plume\nnew readme\n"},
		{"cfg/app.toml", "mode = 'dev'\n", "mode = 'prod'\n"},
	}
	var toolCalls []*statetranscript.ToolCallEntry
	var paths []string
	for _, spec := range files {
		abs := filepath.Join(ws, spec.rel)
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(spec.before), 0o644); err != nil {
			t.Fatal(err)
		}
		rel, bPtr, bStat, warn, err := mgr.CaptureBeforeToolWrite(abs, dataDir)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(spec.after), 0o644); err != nil {
			rel()
			t.Fatal(err)
		}
		ref := mgr.RecordAfterToolWrite("sess-pop", ws, abs, bPtr, bStat, spec.after, warn)
		rel()
		toolCalls = append(toolCalls, &statetranscript.ToolCallEntry{Id: spec.rel, Name: "write", Done: true, Changes: ref})
		if resolved, err := filepath.EvalSymlinks(abs); err == nil {
			abs = resolved
		}
		paths = append(paths, abs)
	}

	view := &state.SessionView{
		Id: "sess-pop",
		Messages: []*statetranscript.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, Text: "编辑两个文件", Done: true},
			{Id: 2, Seq: 1, Done: true, ToolCalls: toolCalls},
			{Id: 3, Seq: 2, Text: "已完成。", Done: true},
		},
	}
	a := &state.App{
		DataDir:   dataDir,
		CurrentID: "sess-pop",
		Views:     map[string]*state.SessionView{"sess-pop": view},
		RT:        &state.Runtime{},
	}
	a.Prefs.SetReduceMotion("on")
	a.AgentRuntime.Workflow.FileChanges = mgr
	a.AgentRuntime.Workflow.EnsureInit()
	a.ReplaceSessionList([]session.Summary{{ID: "sess-pop", CWD: ws}})
	return a, view, paths[0], paths[1]
}

func TestDeliveryPreviewCardHoverFocusEscapeContextMenuAndCleanup(t *testing.T) {
	a, view, readmePath, tomlPath := seedDeliveryPopoverFixture(t)
	var undoDisplayPath string
	var reviewOpenedPath string
	host := &Host{
		OpenReviewPanel: func(_, _, _, _, single string, _ filechanges.Summary) {
			reviewOpenedPath = single
		},
		RequestDeliveryUndo: func(_, _, _, single string, _ []string) {
			undoDisplayPath = single
		},
	}
	shownSig := ui.NewSignal(true)
	darkSig := ui.NewSignal(false)
	turnMsgs := view.Messages[1:]

	tt := ui.NewTester(func() {
		palRes := theme.NewResolver(func() theme.Target {
			return theme.Target{Dark: darkSig.Get(), Accent: theme.AccentBlue, Reduced: true}
		})
		theme.Bind(palRes)
		ui.Column().Style(
			s.Width(s.Fill), s.Height(s.Fill),
			s.Background(theme.ColorOf(palRes, func(cur theme.Palette) s.Color { return cur.Shell })),
			s.Padding(240, 28, 24, 28),
		).Children(func() {
			ui.Show(shownSig, func() {
				BuildDeliveryCard(a, host, view, "delivery-pop-life", turnMsgs)
			})
		})
	}, 720, 480)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()

	m := locales.In("zh-Hans")
	if err := tt.Click(m.DeliveryCardTitle(2)); err != nil {
		t.Fatalf("展开交付卡失败：%v", err)
	}
	away := ui.Point{X: 10, Y: 10}
	tt.MoveTo(away)
	tt.Frame()

	entry := a.AgentRuntime.Workflow.Delivery.Entry(view.UiKey() + ":delivery-pop-life")
	readmeRect, ok := tt.Find("README.md")
	if !ok {
		t.Fatalf("找不到文件行 README.md，texts=%q", tt.Texts())
	}
	tomlRect, ok := tt.Find("app.toml")
	if !ok {
		t.Fatalf("找不到文件行 app.toml，texts=%q", tt.Texts())
	}
	readmeCenter := readmeRect.Center()
	tomlCenter := tomlRect.Center()

	// 1. 悬停不足 700ms 不应弹出；满 700ms 弹出且无障碍树可见，可点击头部单文件撤销按钮。
	tt.MoveTo(readmeCenter)
	tt.Frame()
	tt.Advance(600 * time.Millisecond)
	tt.Frame()
	if entry.PreviewPath != "" {
		t.Fatalf("悬停 600ms 不应提前弹出预览卡，previewPath=%q", entry.PreviewPath)
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	if entry.PreviewPath != readmePath || entry.PreviewDiffDoc == nil {
		t.Fatalf("悬停 750ms 后应弹出 README.md 预览卡，got path=%q diff=%v", entry.PreviewPath, entry.PreviewDiffDoc != nil)
	}
	headerRect, okHeader := tt.Find(m.DeliveryCardTitle(2))
	if !okHeader {
		t.Fatalf("找不到交付卡顶栏标题，texts=%q", tt.Texts())
	}
	// 从文件行跨过 6px 间隙移入预览卡头部撤销按钮：PreviewCardBase 桥接保活且无障碍可见。
	var popUndo ui.Rect
	foundPopUndo := false
	for _, acc := range tt.AccessAll() {
		if acc.Role == ui.RoleButton && acc.Name == m.DeliveryUndoButton() && acc.Bounds.Y < headerRect.Y {
			popUndo = acc.Bounds
			foundPopUndo = true
			break
		}
	}
	if !foundPopUndo {
		t.Fatalf("预览卡头部撤销按钮应恢复 AccessHidden(false) 无障碍可见，header=%+v access=%+v", headerRect, tt.AccessAll())
	}
	tt.MoveTo(ui.Point{X: readmeCenter.X, Y: readmeRect.Y - 3})
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	if entry.PreviewPath != readmePath {
		t.Fatalf("跨隙移动途中预览卡应保持打开，previewPath=%q", entry.PreviewPath)
	}
	tt.MoveTo(popUndo.Center())
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if entry.PreviewPath != readmePath {
		t.Fatalf("指针进入预览卡后应保持打开，previewPath=%q", entry.PreviewPath)
	}
	tt.ClickAt(popUndo.Center())
	tt.Frame()
	if undoDisplayPath != "README.md" || entry.PreviewPath != "" {
		t.Fatalf("点击预览卡头部撤销按钮应回调并关闭弹层：undo=%q preview=%q", undoDisplayPath, entry.PreviewPath)
	}

	// 2. 移出后 132ms (<160ms) 保持打开，超过 160ms 自动关闭（MoveTo 与 Advance 均内置推进 1 帧=16ms）。
	tt.MoveTo(away)
	tt.MoveTo(readmeCenter)
	tt.Advance(750 * time.Millisecond)
	if entry.PreviewPath != readmePath {
		t.Fatalf("重新悬停 750ms 后应再次弹出预览卡，got=%q", entry.PreviewPath)
	}
	tt.MoveTo(away)
	tt.Advance(100 * time.Millisecond)
	if entry.PreviewPath != readmePath {
		t.Fatalf("移出 132ms（小于 160ms CloseDelay）不应提前关闭，got=%q", entry.PreviewPath)
	}
	tt.Advance(60 * time.Millisecond)
	if entry.PreviewPath != "" {
		t.Fatalf("移出超过 160ms CloseDelay 后应自动关闭，got=%q", entry.PreviewPath)
	}

	// 3. 键盘聚焦文件行立即弹出，按 Esc 立即关闭并记录 DismissedFocusPath 不重弹，移焦再回焦可恢复。
	tt.Focus(m.DeliveryReviewButton())
	tt.Frame()
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if entry.PreviewPath != readmePath || !entry.PreviewFocus {
		t.Fatalf("键盘 Tab 聚焦首行应立即弹出预览卡，path=%q focus=%v", entry.PreviewPath, entry.PreviewFocus)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if entry.PreviewPath != "" || entry.PreviewFocus || entry.DismissedFocusPath != readmePath {
		t.Fatalf("聚焦预览按 Esc 应立即关闭并记录 DismissedFocusPath，path=%q focus=%v dismissed=%q",
			entry.PreviewPath, entry.PreviewFocus, entry.DismissedFocusPath)
	}
	tt.Advance(1 * time.Second)
	tt.Frame()
	if entry.PreviewPath != "" {
		t.Fatalf("Esc 关闭后焦点未离开时不应自动重弹，previewPath=%q", entry.PreviewPath)
	}
	// Tab 移至第二行立即切换并清空首行 DismissedFocusPath，Shift+Tab 回首行应再次立即打开。
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if entry.PreviewPath != tomlPath || entry.DismissedFocusPath != "" {
		t.Fatalf("Tab 移至第二行应打开 app.toml 并清除旧 DismissedFocusPath，path=%q dismissed=%q",
			entry.PreviewPath, entry.DismissedFocusPath)
	}
	tt.Key(ui.Shift, ui.KeyTab)
	tt.Frame()
	if entry.PreviewPath != readmePath || !entry.PreviewFocus {
		t.Fatalf("Shift+Tab 回到首行应重新立即打开预览卡，path=%q focus=%v", entry.PreviewPath, entry.PreviewFocus)
	}
	// 焦点离开文件行（回到顶栏「审核」按钮）应立即关闭。
	tt.Key(ui.Shift, ui.KeyTab)
	tt.Frame()
	if entry.PreviewPath != "" || entry.PreviewFocus {
		t.Fatalf("键盘焦点离开文件行后应立即关闭预览卡，path=%q focus=%v", entry.PreviewPath, entry.PreviewFocus)
	}

	// 4. 悬停未满 700ms 时右键展开菜单：右键菜单展开期间（含悬停其他行）不得弹出预览卡。
	// 先点空白处清除顶栏「审核」按钮的键盘焦点，避免其 Tooltip 浮于右键菜单之上抢占 Esc。
	tt.ClickAt(away)
	tt.Frame()
	tt.MoveTo(readmeCenter)
	tt.Advance(300 * time.Millisecond)
	tt.RightClickAt(readmeCenter)
	tt.Frame()
	if !tt.HasText(m.SettingsRevealInFinder()) {
		t.Fatalf("右键文件行应展开上下文菜单，texts=%q", tt.Texts())
	}
	tt.MoveTo(tomlCenter)
	tt.Advance(1 * time.Second)
	if entry.PreviewPath != "" {
		t.Fatalf("右键菜单展开期间严禁弹出预览卡，previewPath=%q", entry.PreviewPath)
	}
	// 按 Esc 关闭右键菜单。
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if tt.HasText(m.SettingsRevealInFinder()) {
		t.Fatalf("按 Esc 后右键菜单应关闭，texts=%q", tt.Texts())
	}
	tt.MoveTo(away)

	// 5. 悬停未满 700ms 时左键点击行打开审核面板：指针停留原地超过 700ms 不应误弹预览卡。
	tt.MoveTo(readmeCenter)
	tt.Advance(300 * time.Millisecond)
	tt.ClickAt(readmeCenter)
	if reviewOpenedPath != readmePath {
		t.Fatalf("左键点击文件行应触发 OpenReviewPanel，got=%q want=%q", reviewOpenedPath, readmePath)
	}
	tt.Advance(1 * time.Second)
	tt.Frame()
	if entry.PreviewPath != "" {
		t.Fatalf("左键点击后停留原地不应再误弹预览卡，previewPath=%q", entry.PreviewPath)
	}

	// 6. 移走再悬停打开后，卸载交付卡必须清理 PreviewPath 与 PreviewDiffDoc。
	tt.MoveTo(away)
	tt.Frame()
	tt.MoveTo(readmeCenter)
	tt.Frame()
	tt.Advance(750 * time.Millisecond)
	tt.Frame()
	if entry.PreviewPath != readmePath || entry.PreviewDiffDoc == nil {
		t.Fatalf("卸载前预览卡应处于打开态，path=%q diff=%v", entry.PreviewPath, entry.PreviewDiffDoc != nil)
	}
	shownSig.Set(false)
	tt.Frame()
	if entry.PreviewPath != "" || entry.PreviewDiffDoc != nil {
		t.Fatalf("交付卡卸载后应清理 PreviewPath 与 PreviewDiffDoc，path=%q diff=%v", entry.PreviewPath, entry.PreviewDiffDoc != nil)
	}

	assertCleanReactive(t, tt)
}

func deliveryDiffAvgLuma(img *image.RGBA, r ui.Rect) float64 {
	if img == nil || r.W <= 0 || r.H <= 0 {
		return -1
	}
	b := img.Bounds()
	x0 := max(b.Min.X, int(r.X))
	y0 := max(b.Min.Y, int(r.Y))
	x1 := min(b.Max.X, int(r.X+r.W))
	y1 := min(b.Max.Y, int(r.Y+r.H))
	if x0 >= x1 || y0 >= y1 {
		return -1
	}
	var sum float64
	var count int
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			c := img.RGBAAt(x, y)
			sum += 0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B)
			count++
		}
	}
	if count == 0 {
		return -1
	}
	return sum / float64(count)
}

func TestDeliveryPopoverRefreshesMountedDiffOnThemeFlip(t *testing.T) {
	dataDir := t.TempDir()
	ws := t.TempDir()
	mgr := filechanges.NewManager(dataDir)

	abs := filepath.Join(ws, "README.md")
	before := "# Title\nold line 1\nold line 2\n"
	after := "# Title\nnew line 1\nnew line 2\n"
	if err := os.WriteFile(abs, []byte(before), 0o644); err != nil {
		t.Fatal(err)
	}
	rel, bPtr, bStat, warn, err := mgr.CaptureBeforeToolWrite(abs, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(abs, []byte(after), 0o644); err != nil {
		rel()
		t.Fatal(err)
	}
	ref := mgr.RecordAfterToolWrite("sess-diff-theme", ws, abs, bPtr, bStat, after, warn)
	rel()

	view := &state.SessionView{
		Id: "sess-diff-theme",
		Messages: []*statetranscript.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, Text: "edit readme", Done: true},
			{Id: 2, Seq: 1, Done: true, ToolCalls: []*statetranscript.ToolCallEntry{{Id: "tc-1", Name: "write", Done: true, Changes: ref}}},
		},
	}
	a := &state.App{
		DataDir:   dataDir,
		CurrentID: "sess-diff-theme",
		Views:     map[string]*state.SessionView{"sess-diff-theme": view},
		RT:        &state.Runtime{},
	}
	a.Prefs.SetReduceMotion("on")
	a.AgentRuntime.Workflow.FileChanges = mgr
	a.AgentRuntime.Workflow.EnsureInit()
	a.ReplaceSessionList([]session.Summary{{ID: "sess-diff-theme", CWD: ws}})

	darkSig := ui.NewSignal(false)
	host := &Host{
		PlumeEditorTheme: func(p theme.Palette, bg s.Color) *editor.Theme {
			return &editor.Theme{
				Background: bg,
				Text:       p.Ink,
				LineNumber: p.InkFaint,
				Added:      p.Ok,
				Deleted:    p.Danger,
				Modified:   p.Accent,
			}
		},
	}
	turnMsgs := view.Messages[1:]

	tt := ui.NewTester(func() {
		palRes := theme.NewResolver(func() theme.Target {
			return theme.Target{
				Dark:    darkSig.Get(),
				Accent:  theme.AccentBlue,
				Reduced: true,
			}
		})
		theme.Bind(palRes)
		ui.Column().Style(
			s.Width(s.Fill), s.Height(s.Fill),
			s.Background(theme.ColorOf(palRes, func(cur theme.Palette) s.Color { return cur.Shell })),
			s.Padding(240, 28, 24, 28),
		).Children(func() {
			BuildDeliveryCard(a, host, view, "delivery-diff-theme", turnMsgs)
		})
	}, 720, 480)
	defer tt.Close()
	tt.Frame()

	// 交付卡默认收起，先点击顶栏展开后再悬停文件行。
	if err := tt.Click(locales.In("").DeliveryCardTitle(1)); err != nil {
		t.Fatalf("展开交付卡失败：%v", err)
	}
	tt.Frame()

	rowRect, ok := tt.Find("README.md")
	if !ok {
		t.Fatalf("找不到文件行 README.md，texts=%q", tt.Texts())
	}
	tt.MoveTo(ui.Point{X: rowRect.X + rowRect.W/2, Y: rowRect.Y + rowRect.H/2})
	tt.Frame()
	tt.Advance(750 * time.Millisecond)
	tt.Frame()

	entry := a.AgentRuntime.Workflow.Delivery.Entry(view.UiKey() + ":delivery-diff-theme")
	if entry == nil || entry.PreviewPath == "" || entry.PreviewDiffDoc == nil {
		t.Fatalf("悬停 750ms 后应打开交付卡 Diff 弹层，entry=%+v", entry)
	}
	// 采样位于文件行上方、属于 Diff 弹层主体区域的像素亮度。
	diffSampleRect := ui.Rect{X: rowRect.X + 20, Y: max(float32(20), rowRect.Y-110), W: 280, H: 60}
	lightLuma := deliveryDiffAvgLuma(tt.Image(), diffSampleRect)
	if lightLuma < 180 {
		t.Fatalf("浅色下 Diff 弹层主体应偏亮，lightLuma=%.1f sampleRect=%+v", lightLuma, diffSampleRect)
	}

	// 保持弹层打开状态，原地切换至深色主题。
	darkSig.Set(true)
	tt.Frame()
	tt.Frame()

	darkLuma := deliveryDiffAvgLuma(tt.Image(), diffSampleRect)
	if darkLuma > 90 {
		t.Fatalf("交付卡已挂载 Diff 弹层在切深色主题后未刷新渲染像素：lightLuma=%.1f darkLuma=%.1f", lightLuma, darkLuma)
	}
	if entry.PreviewDiffDoc == nil || entry.PreviewDiffDoc.Old == nil || entry.PreviewDiffDoc.New == nil {
		t.Fatalf("切深色主题后共享 DiffDocument 缓冲区应保持完整：got=%+v", entry.PreviewDiffDoc)
	}
}
