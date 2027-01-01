// panel_start_test.go 验证 frame 层开始页与真实 SessionView/GitStatus/BgJobs/Wakeups/插件快照的全链路装配与交互。
package frame

import (
	"encoding/json"
	"math"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/panel/frame/startpane"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent/runtime/wakeups"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type stubWorkspaceNav struct {
	openFile func(string)
	openPlan func(string, string, string, string, string)
	openURL  func(string, string, bool) error
}

func (s stubWorkspaceNav) OpenFilePreview(p string) {
	if s.openFile != nil {
		s.openFile(p)
	}
}

func (s stubWorkspaceNav) OpenPlanPanel(sid, reqID, title, filePath, md string) {
	if s.openPlan != nil {
		s.openPlan(sid, reqID, title, filePath, md)
	}
}

func (s stubWorkspaceNav) OpenURL(rawURL, sid string, forceExternal bool) error {
	if s.openURL != nil {
		return s.openURL(rawURL, sid, forceExternal)
	}
	return nil
}

func TestPanelStartEndToEndHarvestingAndCenteredWideRender(t *testing.T) {
	planDet, _ := json.Marshal(workflow.PlanDetails{
		Title:  "开始页重构方案",
		File:   "/repo/docs/start-pane-plan.md",
		Plan:   "# Plan\n- 居中布局",
		Status: "approved",
	})
	skillInput, _ := json.Marshal(map[string]string{"name": "mygo-maintenance"})
	editInput, _ := json.Marshal(map[string]string{"path": "internal/app/panel/frame/panel_start.go"})
	readDocInput, _ := json.Marshal(map[string]string{"path": "README.md"})

	wakesMgr := wakeups.NewManager(nil, nil)
	defer wakesMgr.Close()
	_, _, _ = wakesMgr.ScheduleWakeup("sess-1", "tc-wake", 300, "check ci", "每 5 分钟检查构建状态")

	var (
		openedFile   string
		openedURL    string
		openedSub    string
		openedSide   string
		openedPrev   string
		openedPlan   string
		openedImages int
	)

	a := &state.App{
		DataDir:   t.TempDir(),
		CurrentID: "sess-1",
		Prefs:     prefs.NewStore(prefs.Preferences{PanelWidth: 760}),
		Sessions: []session.Summary{
			{ID: "sess-1", Title: "主会话", CWD: "/repo"},
			{ID: "side-1", Title: "确认布局细节", ParentSessionID: "sess-1", Owner: "plume.side-chat"},
		},
		Views: map[string]*state.SessionView{
			"sess-1": {
				Id: "sess-1",
				Messages: []*statetranscript.ChatMessage{
					{
						Seq:  1,
						Mine: true,
						Text: "参考 https://go.dev/doc 和 $unslop 来优化开始页",
						Images: []llm.Content{
							{Type: "image", Name: "mockup.png", Path: "/tmp/mockup.png"},
						},
						FileRefs: []llm.FileAttachment{
							{Name: "notes.md", Path: "/repo/docs/notes.md"},
						},
					},
					{
						Seq:  2,
						Mine: false,
						Text: "已检查 https://lucide.dev/icons 规范",
						ToolCalls: []*statetranscript.ToolCallEntry{
							{Id: "tc-plan", Name: "submit_plan", Done: true, Details: planDet},
							{Id: "tc-skill", Name: "skill", Done: true, Input: skillInput},
							{Id: "tc-edit", Name: "edit_file", Done: true, Input: editInput},
							{Id: "tc-read", Name: "read_file", Done: true, Input: readDocInput},
						},
					},
				},
			},
		},
		Workspace: state.WorkspaceUIState{
			WorkspaceCache: map[string]*state.WorkspaceCacheEntry{
				"/repo": {
					GitStatus: gitutil.Status{
						IsRepo: true,
						Changes: []gitutil.FileChange{
							{Path: "internal/app/panel/frame/panel_view.go", WorkTree: 'M'},
							{Path: "internal/app/state/panel_start.go", Untracked: true},
						},
					},
				},
			},
		},
		RT: &state.Runtime{
			Ext: &state.ExtensionHub{
				Wakeups: wakesMgr,
			},
		},
	}
	a.Composer.Ac.Skills = []pane.LocalSkill{
		{Name: "unslop", Description: "去除 AI 味文案", Path: "/skills/unslop/SKILL.md"},
		{Name: "mygo-maintenance", Description: "MyGo 原生维护指南", Path: "/skills/mygo-maintenance/SKILL.md"},
	}

	h := &Host{
		PopoutPanelTab: func(int) {},
		WorkspaceNav: stubWorkspaceNav{
			openFile: func(p string) { openedFile = p },
			openURL:  func(u, _ string, _ bool) error { openedURL = u; return nil },
			openPlan: func(_, _, title, _, _ string) { openedPlan = title },
		},
		OpenImagesLightbox:  func(imgs []llm.Content, _ int) { openedImages = len(imgs) },
		OpenSubagentTask:    func(_, tid string) { openedSub = tid },
		OpenSideChatSession: func(_, sid string) { openedSide = sid },
		OpenPreviewArtifact: func(_, id string) { openedPrev = id },
		CollectStartPanePlugins: func(_, _ string, _ locales.Messages) statewf.StartPanePluginSnapshot {
			return statewf.StartPanePluginSnapshot{
				Subagents:        []statewf.StartPaneSubagentItem{{TaskID: "task-9", SessionID: "sub-9", Agent: "research", Title: "排查对齐根因", Running: true}},
				PreviewArtifacts: []statewf.StartPanePreviewItem{{ID: "snap-1", SessionID: "sess-1", Title: "交互布局演示"}},
				BrowserLinks:     []statewf.StartPaneLinkItem{{Title: "Plume Docs", URL: "https://plume.dev/docs"}},
				RailPages:        []statewf.StartPaneRailPageItem{{ID: "gallery", Title: "画廊", Icon: icons.FileImage}},
			}
		},
	}
	ctrl := NewController(a, h)
	if _, ok := ctrl.Open(OpenRequest{Kind: statewf.PanelStart, OpenPanel: true}); !ok {
		t.Fatal("打开开始页失败")
	}

	p := theme.Compute(false, prefs.AccentPresets[0].Color, 0.5)
	p.Reduced = true
	const winW, winH = 760, 1520
	localeReady := ui.NewSignal(false)
	tester := ui.NewTester(func() {
		ui.Show(localeReady, func() {
			ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
				BuildPanelLive(h, PanelLiveLayout{
					InnerPanelW: func() float32 { return winW }, PanelProgress: func() float32 { return 1 },
					MaxProgress: func() float32 { return 0 }, ToggleRightPad: func() float32 { return 10 },
				})
				BuildStartPaneOverlays(h)
			})
		})
	}, winW, winH)
	tester.SetLocale("zh-Hans")
	localeReady.Set(true)
	tester.Frame()
	tester.Frame()

	// 1. 宽面板水平居中检查。
	gitRect, ok := tester.Find("Git")
	if !ok {
		t.Fatal("未渲染 Git 快捷入口")
	}
	leftM := gitRect.X
	rightM := float32(winW) - (gitRect.X + gitRect.W)
	if math.Abs(float64(leftM-rightM)) > 3.0 {
		t.Fatalf("760px 面板内开始页未水平居中：left=%.1f right=%.1f rect=%+v", leftM, rightM, gitRect)
	}

	// 2. 验证采集到的多类真实数据均正确渲染并可点击直达。
	wantTexts := []string{
		"排查对齐根因",
		"确认布局细节",
		"开始页重构方案",
		"每 5 分钟检查构建状态",
		"README.md",
		"交互布局演示",
		"Plume Docs",
		"panel_start.go",
		"mockup.png",
		"unslop",
		"mygo-maintenance",
	}
	for _, txt := range wantTexts {
		if !tester.HasText(txt) {
			t.Fatalf("开始页缺少预期真实数据条目 %q，texts=%q", txt, tester.Texts())
		}
	}

	// 3. 逐个验证点击回调贯通。
	if err := tester.Click("排查对齐根因"); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("确认布局细节"); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("开始页重构方案"); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("交互布局演示"); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("Plume Docs"); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("mockup.png"); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("unslop"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()

	if openedSub != "task-9" || openedSide != "side-1" ||
		openedPlan != "开始页重构方案" || openedPrev != "snap-1" || openedURL != "https://plume.dev/docs" ||
		openedImages != 1 || openedFile != "/skills/unslop/SKILL.md" {
		t.Fatalf("点击回调链路存在遗漏: sub=%q side=%q plan=%q prev=%q url=%q imgs=%d file=%q",
			openedSub, openedSide, openedPlan, openedPrev, openedURL, openedImages, openedFile)
	}

	// 4. 验证自定义分区浮层可经 BuildStartPaneOverlays 正常打开并在 Esc 检测中消费 Escape。
	if err := tester.Click("自定义分区"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	tester.Frame()
	if !ctrl.StartPane().CustomizeMenuOpen {
		t.Fatal("点击 ⋮ 后自定义分区菜单应展开")
	}
	if !PanelConsumesEscapeWithHost(h) {
		t.Fatal("自定义分区菜单展开时 PanelConsumesEscapeWithHost 应返回 true")
	}
	lbl := startpane.LabelsFor("zh-Hans")
	if err := tester.Click(lbl.ToggleSectionAria(lbl.SectionTitle(startpane.SectionSkillsUsed))); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !a.Prefs.StartPanePrefs().IsSectionHidden(string(startpane.SectionSkillsUsed)) {
		t.Fatal("取消勾选「使用过的技能」后偏好应立即持久化更新")
	}
	if tester.HasText("unslop") {
		t.Fatal("隐藏「使用过的技能」后对应条目应立即消失")
	}
	assertNoReactiveIssues(t, tester)
}

func TestPanelAddMenuPopoverAndScrollWheelFilter(t *testing.T) {
	a := &state.App{
		DataDir:   t.TempDir(),
		CurrentID: "sess-menu",
		Prefs:     prefs.NewStore(prefs.Preferences{PanelWidth: 420}),
		Sessions:  []session.Summary{{ID: "sess-menu", Title: "菜单测试"}},
		RT:        &state.Runtime{},
	}
	h := &Host{PopoutPanelTab: func(int) {}}
	ctrl := NewController(a, h)
	if _, ok := ctrl.Open(OpenRequest{Kind: statewf.PanelFiles, OpenPanel: true}); !ok {
		t.Fatal("打开初始文件标签失败")
	}
	p := theme.Compute(false, prefs.AccentPresets[0].Color, 0.5)
	p.Reduced = true

	localeReady := ui.NewSignal(false)
	tester := ui.NewTester(func() {
		ui.Show(localeReady, func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
				ui.Row().Style(s.Height(kit.MainToolbarHeight), s.Width(s.Fill), s.NoShrink(true)).Children(func() {
					BuildPanelTopRowLive(h, PanelTopRowLiveLayout{
						PanelW: func() float32 { return 420 }, PanelProgress: func() float32 { return 1 },
						MaxProgress: func() float32 { return 0 }, LeftPad: func() float32 { return 10 },
						RightPad: func() float32 { return 10 },
					})
				})
				ui.Row().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
					BuildPanelLive(h, PanelLiveLayout{
						InnerPanelW: func() float32 { return 420 }, PanelProgress: func() float32 { return 1 },
						MaxProgress: func() float32 { return 0 }, ToggleRightPad: func() float32 { return 10 },
					})
				})
			})
		})
	}, 420, 620)
	tester.SetLocale("zh-Hans")
	localeReady.Set(true)
	tester.Frame()
	tester.Frame()

	m := locales.In("zh-Hans")
	if err := tester.Click(m.PanelAddLabel()); err != nil {
		t.Fatalf("点击添加面板按钮失败: %v", err)
	}
	tester.Frame()
	tester.Frame()
	if cur, ok := ctrl.ActiveTab(); !ok || cur.Kind != string(statewf.PanelStart) {
		t.Fatalf("点击 + 按钮应直接新建并激活「开始」新标签页，实际=%+v ok=%v", cur, ok)
	}
	if snap := ctrl.LayoutSnapshot("sess-menu"); len(snap.Tabs) != 2 {
		t.Fatalf("点击 + 后应保留原标签并在右侧新增开始标签页，实际 tabs=%d", len(snap.Tabs))
	}
	if !ctrl.StartPane().QueryHandle.Valid() || !ctrl.StartPane().QueryHandle.Focused() {
		t.Fatalf("点击 + 打开开始新标签页后顶部搜索框应自动获得焦点")
	}

	// 验证在开始新标签页里点击「后台任务」后原地替换开始标签页，不残留空开始页。
	if err := tester.Click("后台任务"); err != nil {
		t.Fatalf("在开始页点击后台任务失败: %v", err)
	}
	tester.Frame()
	if cur, ok := ctrl.ActiveTab(); !ok || cur.Kind != string(statewf.PanelTasks) {
		t.Fatalf("点击后台任务应切换至后台任务面板，实际=%+v ok=%v", cur, ok)
	}
	if snap := ctrl.LayoutSnapshot("sess-menu"); len(snap.Tabs) != 2 {
		t.Fatalf("选中具体面板后应原地替换当前开始页，实际 tabs=%d", len(snap.Tabs))
	}

	// 验证 HandlePanelTabScrollInput 过滤 Ctrl/Shift 滚轮。
	if HandlePanelTabScrollInput(h, ui.ScrollEvent{DY: 90, Mods: ui.Ctrl}, false) {
		t.Fatal("Ctrl+滚轮应放行缩放，不应被标签条消费")
	}
	if HandlePanelTabScrollInput(h, ui.ScrollEvent{DY: 90, Mods: ui.Shift}, false) {
		t.Fatal("Shift+滚轮应放行原生横滚，不应重复消费")
	}
	assertNoReactiveIssues(t, tester)
}

func TestStartPaneHarvestCacheHitAndSessionSwitchGenInvalidation(t *testing.T) {
	a := &state.App{
		CurrentID: "sess-1",
		Views: map[string]*state.SessionView{
			"sess-1": {
				Id: "sess-1",
				Messages: []*statetranscript.ChatMessage{
					{Seq: 1, Mine: true, Text: "查看 https://example.com/one"},
				},
			},
			"sess-2": {
				Id: "sess-2",
				Messages: []*statetranscript.ChatMessage{
					{Seq: 1, Mine: true, Text: "查看 https://example.com/two"},
				},
			},
		},
	}
	var sp statewf.StartPaneState
	var cache startpane.HarvestCache
	sp.SyncSession("sess-1")
	gen1 := sp.CacheGen
	if gen1 == 0 {
		t.Fatalf("首次 SyncSession(sess-1) 后 CacheGen 应递增为非零，got=%d", gen1)
	}

	sec1 := startpane.CollectAllSections(a, &sp, &cache, "sess-1", "/repo", statewf.StartPanePluginSnapshot{}, startpane.CollectCallbacks{})
	if sp.CacheSessionID != "sess-1" || sp.CacheSignature == "" {
		t.Fatalf("首次采集后应写回签名：sid=%q sig=%q", sp.CacheSessionID, sp.CacheSignature)
	}
	// 同会话同签名再次采集应直接命中 HarvestCache。
	sec1Again := startpane.CollectAllSections(a, &sp, &cache, "sess-1", "/repo", statewf.StartPanePluginSnapshot{}, startpane.CollectCallbacks{})
	var links1, links1Again []startpane.SectionItem
	for _, s := range sec1 {
		if s.ID == startpane.SectionLinks {
			links1 = s.Items
		}
	}
	for _, s := range sec1Again {
		if s.ID == startpane.SectionLinks {
			links1Again = s.Items
		}
	}
	if len(links1) != 1 || len(links1Again) != 1 || links1[0].Tooltip != "https://example.com/one" {
		t.Fatalf("sess-1 链接采集异常：%+v", links1)
	}

	// 切换会话应递增 CacheGen 并清空签名，触发 HarvestCache 自动失效重建。
	sp.SyncSession("sess-2")
	if sp.CacheGen != gen1+1 || sp.CacheSessionID != "" || sp.CacheSignature != "" {
		t.Fatalf("切会话后应递增 CacheGen 并清空旧签名：gen=%d->%d sid=%q sig=%q",
			gen1, sp.CacheGen, sp.CacheSessionID, sp.CacheSignature)
	}
	sec2 := startpane.CollectAllSections(a, &sp, &cache, "sess-2", "/repo", statewf.StartPanePluginSnapshot{}, startpane.CollectCallbacks{})
	var links2 []startpane.SectionItem
	for _, s := range sec2 {
		if s.ID == startpane.SectionLinks {
			links2 = s.Items
		}
	}
	if len(links2) != 1 || links2[0].Tooltip != "https://example.com/two" {
		t.Fatalf("切会话后 HarvestCache 应失效重建 sess-2 数据，got=%+v", links2)
	}
}
