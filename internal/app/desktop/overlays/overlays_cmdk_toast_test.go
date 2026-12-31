package overlays

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	stateoverlay "plume/internal/app/state/interaction/overlay"
	"plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/session"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
)

func TestCmdKPlacesGroupAndStudioSkinHidesThemeEntries(t *testing.T) {
	skinActive := false
	a := &state.App{}
	h := &Host{
		Deps: Deps{
			OverlayCoreHost: OverlayCoreHost{
				HasActiveStudioSkin: func() bool { return skinActive },
			},
			SessionActionsHost: SessionActionsHost{
				ProjectNameForSession: func(session.Summary) string { return "" },
			},
			PluginSlotsHost: PluginSlotsHost{
				RailPages: func(locales.Messages) []stateplugins.RailPageSpec {
					return []stateplugins.RailPageSpec{
						{ID: "scheduled", Title: "定时任务", Tooltip: "自动周期任务", Icon: icons.Clock, Order: 10},
					}
				},
			},
		},
	}

	m := locales.In("zh-Hans")
	entries := CmdKEntries(a, h, m, "")

	var extEntry, railEntry, setEntry *CmdKEntry
	themeCount := 0
	for i := range entries {
		e := &entries[i]
		if e.Group == "去处" {
			switch e.ID {
			case "place-extensions":
				extEntry = e
			case "place-rail-scheduled":
				railEntry = e
			case "place-settings":
				setEntry = e
			}
		}
		if e.Group == m.CmdKGroupTheme() {
			themeCount++
		}
		if e.ID == "act-git-panel" && !strings.HasSuffix(e.Subtitle, "R") {
			t.Fatalf("Git 面板 Cmd+K 快捷键应更新为 R，实际=%q", e.Subtitle)
		}
	}
	if extEntry == nil || railEntry == nil || setEntry == nil {
		t.Fatalf("Cmd+K「去处」分组应收录扩展、插件活动栏页面与设置：ext=%v rail=%v set=%v", extEntry != nil, railEntry != nil, setEntry != nil)
	}
	if themeCount != 3 {
		t.Fatalf("未启用工坊皮肤时应显示 3 条主题切换项，实际=%d", themeCount)
	}

	// 执行「去处」入口动作。
	extEntry.Run()
	if !a.AgentRuntime.SidebarNav.IsExtensions() {
		t.Fatal("执行「扩展」入口应切换到扩展中心页")
	}
	railEntry.Run()
	if a.MainWindow().ActivePluginRailPage != "scheduled" || a.AgentRuntime.SidebarNav.IsExtensions() {
		t.Fatalf("执行插件页入口应打开 scheduled 并离开扩展页：page=%q ext=%v", a.MainWindow().ActivePluginRailPage, a.AgentRuntime.SidebarNav.IsExtensions())
	}
	setEntry.Run()
	if !a.Settings.IsOpen() {
		t.Fatal("执行「设置」入口应打开设置页")
	}

	// 启用工坊皮肤后，隐藏浅色/深色/跟随系统 3 条主题切换项。
	skinActive = true
	entriesWithSkin := CmdKEntries(a, h, m, "")
	for _, e := range entriesWithSkin {
		if e.Group == m.CmdKGroupTheme() {
			t.Fatalf("工坊皮肤接管配色时应隐藏主题切换项，却发现 %+v", e)
		}
	}
}

func TestToastIconButtonsAndErrorTroubleshootDraft(t *testing.T) {
	var openedSID string
	a := &state.App{
		CurrentID: "s-cur",
		Prefs:     prefs.NewStore(prefs.Preferences{ReduceMotion: "on"}),
		Sessions:  []session.Summary{{ID: "s-cur", Title: "会话", ProjectID: "proj-1", CWD: "/tmp/proj1"}},
	}
	a.ReplaceProjects([]project.Project{{ID: "proj-1", Name: "当前项目", Path: "/tmp/proj1"}})
	h := &Host{
		Deps: Deps{
			SessionActionsHost: SessionActionsHost{
				OpenSession: func(sid string) {
					openedSID = sid
					a.CurrentID = sid
				},
			},
		},
	}

	var ctx *ui.Context
	tester := ui.NewTester(func() {
		ctx = ui.Current()
		a.BindWindowMotion(ctx)
		BuildToastViewportAt(a, 20)
	}, 640, 320)
	tester.SetLocale("zh-Hans")
	tester.Frame()
	PushTroubleshootErrorToast(a, h, "err-1", "上游鉴权失败", "Bearer secret_token_1234567890 sk-abcdefghijklmno https://alice:pass123@example.com/api")
	for _, pt := range a.PendingToasts {
		ctx.AddToast(pt)
	}
	a.PendingToasts = nil
	ctx.AddToast(ui.Toast{
		ID:     "ok-1",
		Title:  "已导出文件",
		Type:   "success",
		Action: "在文件夹中显示",
	})
	tester.Frame()
	tester.Frame()
	assertReactiveClean(t, tester)

	// 1. 动作区按钮均为 22×22 图标按钮且绝不挂 Tooltip。
	folderRect, ok := tester.Find("在文件夹中显示")
	if !ok {
		t.Fatalf("显式 Action Toast 应渲染纯图标按钮（Label=在文件夹中显示），all=%+v", tester.AccessAll())
	}
	if math.Abs(float64(folderRect.W-22)) > 0.5 || math.Abs(float64(folderRect.H-22)) > 0.5 {
		t.Fatalf("Toast 动作按钮应为 22×22 图标按钮，实际=%.2fx%.2f", folderRect.W, folderRect.H)
	}

	// 2. 无显式 Action 的错误 Toast 自动挂出 22×22「排查此错误」图标钮。
	troubleRect, ok := tester.Find("排查此错误")
	if !ok {
		t.Fatalf("错误型 Toast 应自动挂出「排查此错误」图标按钮，all=%+v", tester.AccessAll())
	}
	if math.Abs(float64(troubleRect.W-22)) > 0.5 || math.Abs(float64(troubleRect.H-22)) > 0.5 {
		t.Fatalf("错误排查按钮应为 22×22 图标按钮，实际=%.2fx%.2f", troubleRect.W, troubleRect.H)
	}

	// 3. 点击排查按钮：切到当前项目空白页并将脱敏错误摘要写入草稿。
	if err := tester.Click("排查此错误"); err != nil {
		t.Fatalf("点击「排查此错误」失败: %v", err)
	}
	tester.Frame()
	assertReactiveClean(t, tester)

	if openedSID != "" || a.CurrentID != "" {
		t.Fatalf("点击排查后应打开空白新对话页，actual opened=%q cur=%q", openedSID, a.CurrentID)
	}
	if a.Prefs.SelectedProjectID() != "proj-1" {
		t.Fatalf("点击排查应保留当前项目 proj-1，actual=%q", a.Prefs.SelectedProjectID())
	}
	if !strings.Contains(a.Composer.Input, "上游鉴权失败") {
		t.Fatalf("排查草稿应包含错误摘要，got=%q", a.Composer.Input)
	}
	if strings.Contains(a.Composer.Input, "secret_token_1234567890") || strings.Contains(a.Composer.Input, "sk-abcdefghijklmno") || strings.Contains(a.Composer.Input, "alice:pass123") {
		t.Fatalf("排查草稿必须脱敏凭据信息，got=%q", a.Composer.Input)
	}

	// 4. 撤销类动作在禁止 Tooltip 的 Toast 内须直出文字按钮，点击后触发 OnAction 并自动关闭。
	undone := false
	ctx.AddToast(ui.Toast{
		ID:       "title-refresh-s-cur",
		Title:    locales.In("zh-Hans").TitleRefreshUpdatedToast(),
		Type:     "success",
		Action:   locales.In("zh-Hans").TitleRefreshUndoAction(),
		OnAction: func() { undone = true },
	})
	tester.Frame()
	tester.Frame()
	undoLabel := locales.In("zh-Hans").TitleRefreshUndoAction()
	if !tester.HasText(undoLabel) {
		t.Fatalf("撤销 Toast 应直接渲染可见文字按钮 %q，texts=%q", undoLabel, tester.Texts())
	}
	undoRect, ok := tester.Find(undoLabel)
	if !ok || undoRect.H < 23.5 || undoRect.W <= 22 {
		t.Fatalf("撤销 Toast 按钮应为 24px 紧凑文字按钮而非 22×22 图标钮，actual=%+v ok=%v", undoRect, ok)
	}
	if err := tester.Click(undoLabel); err != nil {
		t.Fatalf("点击撤销按钮失败: %v", err)
	}
	tester.Frame()
	assertReactiveClean(t, tester)
	if !undone {
		t.Fatal("点击 Toast「撤销」按钮应触发 OnAction")
	}
}

func TestCmdKPanelActionsLeaveStandalonePages(t *testing.T) {
	dir := t.TempDir()
	called := map[string]bool{}
	a := &state.App{
		CurrentID: "s1",
		Sessions:  []session.Summary{{ID: "s1", CWD: dir}},
	}
	h := &Host{
		Deps: Deps{
			SessionActionsHost: SessionActionsHost{
				ProjectNameForSession: func(session.Summary) string { return "" },
			},
			PanelNavigationHost: PanelNavigationHost{
				TogglePanelKindShortcut: func(kind statewf.PanelTabKind) { called["term"] = kind == statewf.PanelTerminal },
				OpenFilesPanel:          func() { called["files"] = true },
				OpenGitPanel:            func() { called["git"] = true },
			},
		},
	}
	v := newView(a, h)
	m := locales.In("zh-Hans")
	entries := v.cmdKEntries(m, "", cmdKMessageSearch{})
	byID := map[string]CmdKEntry{}
	for _, e := range entries {
		byID[e.ID] = e
	}

	for _, id := range []string{"act-panel", "act-files-panel", "act-git-panel"} {
		e, ok := byID[id]
		if !ok {
			t.Fatalf("Cmd+K 缺少预期动作 %q", id)
		}
		a.AgentRuntime.SidebarNav.SwitchTo("extensions")
		a.MainWindow().ActivePluginRailPage = "usage"
		e.Run()
		if a.AgentRuntime.SidebarNav.IsExtensions() || a.MainWindow().ActivePluginRailPage != "" {
			t.Fatalf("执行 Cmd+K 动作 %q 后必须离开扩展页与插件独立页：ext=%v rail=%q",
				id, a.AgentRuntime.SidebarNav.IsExtensions(), a.MainWindow().ActivePluginRailPage)
		}
	}
	for _, k := range []string{"term", "files", "git"} {
		if !called[k] {
			t.Fatalf("Cmd+K 动作 %q 未触发对应回调", k)
		}
	}
}

func TestCmdKMessageSearchHitsAppearAndOpenSession(t *testing.T) {
	a := &state.App{}
	opened := ""
	h := &Host{
		Deps: Deps{
			SessionActionsHost: SessionActionsHost{
				OpenSession: func(id string) { opened = id },
			},
		},
	}
	v := newView(a, h)
	m := locales.In("zh-Hans")
	hits := []session.SessionMessageHit{
		{
			SessionID:    "sess-hit-1",
			SessionTitle: "历史排障",
			Seq:          4,
			Snippet:      "…排查 E_STREAM_9042 连接重置原因并定位到上游超时配置…",
		},
	}
	entries := v.cmdKEntries(m, "E_STREAM_9042", cmdKMessageSearch{hits: hits})
	var found *CmdKEntry
	for i := range entries {
		if entries[i].ID == "msg-sess-hit-1" {
			found = &entries[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("Cmd+K 应展示跨会话消息命中条目 msg-sess-hit-1，entries=%d", len(entries))
	}
	if found.Group != m.CmdKGroupMessages() || found.Title != "历史排障" || found.Subtitle == "" {
		t.Fatalf("消息命中条目字段不符：%+v", *found)
	}
	a.AgentRuntime.SidebarNav.SwitchTo("extensions")
	found.Run()
	if opened != "sess-hit-1" || a.AgentRuntime.SidebarNav.IsExtensions() {
		t.Fatalf("点击消息命中应离开独立页并打开对应会话：opened=%q ext=%v", opened, a.AgentRuntime.SidebarNav.IsExtensions())
	}
}

func TestLightboxAnnotateUsesExplicitFromBubbleAndValidatesRoot(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	insideImg := filepath.Join(root, "inside.png")
	outsideImg := filepath.Join(outside, "escape.png")

	img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	img.SetNRGBA(0, 0, color.NRGBA{R: 120, G: 180, B: 240, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(insideImg, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outsideImg, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	var gotSrc string
	var gotFromBubble bool
	annotateCalls := 0
	a := &state.App{
		CurrentID: "s1",
	}
	h := &Host{
		Deps: Deps{
			OverlayCoreHost: OverlayCoreHost{
				OpenLightboxAnnotate: func(src string, fromBubble bool, _ string) {
					annotateCalls++
					gotSrc = src
					gotFromBubble = fromBubble
				},
			},
		},
	}
	tester := ui.NewTester(func() {
		newView(a, h).buildImageLightbox()
	}, 900, 640)
	tester.SetLocale("zh-Hans")

	// 1. 生图画廊图片（Root == "" 且 FromBubble == false）：不得再因 Root == "" 误判为气泡图。
	a.OpenImageLightbox([]stateoverlay.LightboxImage{{Title: "gallery.png", Path: insideImg, FromBubble: false}}, 0)
	tester.Frame()
	if err := tester.Click("标注"); err != nil {
		t.Fatalf("点击标注按钮失败: %v", err)
	}
	tester.Frame()
	if annotateCalls != 1 || gotFromBubble {
		t.Fatalf("画廊图不应误判为气泡图：calls=%d fromBubble=%v", annotateCalls, gotFromBubble)
	}

	// 2. 气泡图片（FromBubble == true）：正确透传 fromBubble=true。
	a.OpenImageLightbox([]stateoverlay.LightboxImage{{Title: "bubble.png", Path: insideImg, FromBubble: true}}, 0)
	tester.Frame()
	if err := tester.Click("标注"); err != nil {
		t.Fatalf("点击气泡图标注失败: %v", err)
	}
	tester.Frame()
	if annotateCalls != 2 || !gotFromBubble {
		t.Fatalf("气泡图应透传 fromBubble=true：calls=%d fromBubble=%v", annotateCalls, gotFromBubble)
	}

	// 3. 携带 Root 的图片若 Path 越界出 Root：必须拦截并弹错，绝不调用 OpenLightboxAnnotate。
	a.PendingToasts = nil
	a.OpenImageLightbox([]stateoverlay.LightboxImage{{Title: "escape.png", Path: outsideImg, Root: root, FromBubble: false}}, 0)
	tester.Frame()
	if err := tester.Click("标注"); err != nil {
		t.Fatalf("点击越界图标注按钮失败: %v", err)
	}
	tester.Frame()
	if annotateCalls != 2 || len(a.PendingToasts) == 0 || a.PendingToasts[0].Type != "error" {
		t.Fatalf("越界 Root 路径必须被校验拦截并报错：calls=%d toasts=%+v gotSrc=%q", annotateCalls, a.PendingToasts, gotSrc)
	}
	assertReactiveClean(t, tester)
}

func TestCmdKLocalizedPlacesAndUninstalledMarketSearch(t *testing.T) {
	openedMarket := false
	a := &state.App{}
	h := &Host{
		Deps: Deps{
			SessionActionsHost: SessionActionsHost{
				ProjectNameForSession: func(session.Summary) string { return "" },
			},
			PluginSlotsHost: PluginSlotsHost{
				UninstalledMarketCmdKEntries: func(m locales.Messages) []stateplugins.PluginCmdKEntry {
					return []stateplugins.PluginCmdKEntry{{
						ID:       "market-com.plumeai.gallery",
						Group:    m.SidebarNavMarketplace(),
						Title:    "Media Gallery",
						Subtitle: m.CmdKMarketUninstalledSubtitle(),
						Icon:     icons.Puzzle,
						Keywords: []string{"gallery", "画廊"},
						Run:      func() { openedMarket = true },
					}}
				},
			},
		},
	}

	en := locales.In("en")
	// 空查询态：英文「去处 / 扩展」必须全部本地化，且不展示未安装的市场插件噪音。
	emptyEntries := CmdKEntries(a, h, en, "")
	foundExt := false
	for _, e := range emptyEntries {
		if e.ID == "plugin-market-com.plumeai.gallery" {
			t.Fatal("空查询态不应混入未安装市场插件")
		}
		if e.ID == "place-extensions" {
			foundExt = true
			if e.Group != en.CmdKGroupPlaces() || e.Title != en.CmdKPlaceExtensionsTitle() || e.Subtitle != en.CmdKPlaceExtensionsSubtitle() {
				t.Fatalf("英文态 Cmd+K 扩展入口未本地化：%+v", e)
			}
		}
	}
	if !foundExt {
		t.Fatal("Cmd+K 缺少 place-extensions 条目")
	}

	// 有查询词时应检索出未安装的官方市场插件，并可执行跳转回调。
	matched := CmdKEntries(a, h, en, "gallery")
	var marketHit *CmdKEntry
	for i := range matched {
		if matched[i].ID == "plugin-market-com.plumeai.gallery" {
			marketHit = &matched[i]
			break
		}
	}
	if marketHit == nil || marketHit.Subtitle != en.CmdKMarketUninstalledSubtitle() {
		t.Fatalf("查询 gallery 应命中未安装市场插件条目，got=%+v", matched)
	}
	marketHit.Run()
	if !openedMarket {
		t.Fatal("执行未安装市场插件条目应触发跳转回调")
	}
}

func TestPushTroubleshootErrorToastLocalizedEn(t *testing.T) {
	a := &state.App{CurrentID: "s-cur"}
	h := &Host{}
	tt := ui.NewTester(func() {
		a.BindWindowMotion(ui.Current())
		BuildToastViewportAt(a, 20)
	}, 640, 320)
	defer tt.Close()
	defer tt.SetLocale("")

	tt.SetLocale("en")
	tt.Frame()
	PushTroubleshootErrorToast(a, h, "err-en", "Upstream timeout", "request failed")
	if len(a.PendingToasts) != 1 {
		t.Fatalf("应入队 1 条错误 Toast，实际=%d", len(a.PendingToasts))
	}
	toast := a.PendingToasts[0]
	wantAction := locales.In("en").ToastTroubleshootErrorAction()
	if toast.Action != wantAction {
		t.Fatalf("英文排查按钮文案不符：got=%q want=%q", toast.Action, wantAction)
	}
	if icon := toastActionIcon(toast.Action); icon != icons.Plus {
		t.Fatalf("英文排查按钮文案 %q 必须命中 icons.Plus 图标映射", toast.Action)
	}
	if toast.OnAction == nil {
		t.Fatal("排查 Toast 必须注册 OnAction")
	}
	toast.OnAction()
	wantDraft := locales.In("en").ToastTroubleshootPrompt("Upstream timeout\nrequest failed")
	if a.Composer.Input != wantDraft {
		t.Fatalf("英文排查草稿不符：got=%q want=%q", a.Composer.Input, wantDraft)
	}
	for _, r := range a.Composer.Input {
		if unicode.Is(unicode.Han, r) {
			t.Fatalf("英文排查草稿残留中文字符：%q", a.Composer.Input)
		}
	}
}
