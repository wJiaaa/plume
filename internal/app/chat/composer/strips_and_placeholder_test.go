// strips_and_placeholder_test.go 验证排队条流式不断拖拽、附件条打字/流式零重建、
// 补全菜单 ↑/↓ 零重建以及运行/审批占位文案，且零响应式诊断告警。
package composer

import (
	"fmt"
	"reflect"
	"testing"
	"time"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func newComposerTestApp() *state.App {
	return &state.App{Views: map[string]*state.SessionView{}}
}

func TestQueueStripStreamMessagesSignalDoesNotBreakDragOrRebuild(t *testing.T) {
	a := newComposerTestApp()
	a.Prefs.SetReduceMotion("on")
	sv := &state.SessionView{
		Id:     "sess-queue-p4",
		Cancel: func() {},
		Queue: []session.QueueItem{
			{ID: "q1", Text: "第一条排队消息"},
			{ID: "q2", Text: "第二条排队消息"},
		},
	}
	a.CurrentID = sv.Id
	a.Views[sv.Id] = sv

	pal := theme.Compute(false, s.Hex("#339cff"), 0.5)
	pal.Reduced = true
	v := newView(a, &Host{})

	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16)).Children(func() {
			v.buildQueueStripFor(sv, v.composerBinding(a.ActivePane()))
		})
	}, 640, 360)
	defer tt.Close()
	tt.Frame()
	tt.Frame()

	// 模拟用户正在拖拽排序 q1。
	sv.QueueDragging = true
	sv.QueueDragID = "q1"
	sv.QueueDragFrom = 0
	sv.QueueDragTo = 1
	sv.QueueDragDeltaY = 24

	before := tt.Stats()
	for i := range 6 {
		sv.Messages = append(sv.Messages, &statetranscript.ChatMessage{Id: i + 1, Text: "流式输出中"})
		a.ViewSignal(sv.Id, sv).BumpMessages()
		tt.Frame()
	}
	after := tt.Stats()
	if !sv.QueueDragging || sv.QueueDragID != "q1" {
		t.Fatalf("流式期间消息信号变更不应触发 OnCleanup 断开拖拽：dragging=%v id=%q", sv.QueueDragging, sv.QueueDragID)
	}
	if after.Made != before.Made {
		t.Fatalf("流式期间排队列表 ID 未变时应零节点重建：before=%d after=%d", before.Made, after.Made)
	}
	assertComposerReactiveClean(t, tt)
}

func TestAttachmentStripTypingAndStreamZeroRebuild(t *testing.T) {
	a := newComposerTestApp()
	a.Prefs.SetReduceMotion("on")
	cp := a.ActivePane()
	a.Composer.Attachments = []pane.PendingAttachment{
		{Id: "att-1", Name: "shot-1.png", IsImage: true, MediaPath: "/tmp/shot-1.png"},
		{Id: "att-2", Name: "shot-2.png", IsImage: true, MediaPath: "/tmp/shot-2.png"},
	}
	a.Composer.AttachmentChips.Version = 1

	pal := theme.Compute(false, s.Hex("#339cff"), 0.5)
	pal.Reduced = true
	v := newView(a, &Host{})
	pc := v.composerBinding(cp)

	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			v.buildAttachmentStripFor(pc, func() float32 { return 560 })
		})
	}, 640, 240)
	defer tt.Close()
	tt.Frame()
	tt.Frame()

	before := tt.Stats()
	for _, ch := range []string{"h", "he", "hel", "hell", "hello"} {
		pc.draft.Input = ch
		pc.cp.EnsureComposer().ComposerSignals().BumpDraft()
		a.SessionSignal("sess-att-stream").BumpMessages()
		tt.Frame()
	}
	after := tt.Stats()
	if after.Made != before.Made {
		t.Fatalf("打字与流式期间附件缩略图条应零重建：before=%d after=%d", before.Made, after.Made)
	}
	assertComposerReactiveClean(t, tt)
}

func TestAutocompleteMenuArrowKeysZeroRebuild(t *testing.T) {
	for _, tc := range []struct {
		name  string
		kind  pane.ComposerTriggerKind
		items []pane.AcItem
	}{
		{
			name: "Slash",
			kind: pane.TriggerSlash,
			items: []pane.AcItem{
				{Id: "clear", Kind: pane.AcKindClear, GroupKey: "builtin", Group: "命令", Title: "/clear", Subtitle: "开始新对话", Icon: icons.Eraser},
				{Id: "compact", Kind: pane.AcKindCommand, GroupKey: "builtin", Group: "命令", Title: "/compact", Subtitle: "压缩上下文", Icon: icons.Minimize2},
				{Id: "plan", Kind: pane.AcKindCommand, GroupKey: "builtin", Group: "命令", Title: "/plan", Subtitle: "规划模式", Icon: icons.Terminal},
			},
		},
		{
			name: "AtMention",
			kind: pane.TriggerAt,
			items: []pane.AcItem{
				{Id: "f1", Kind: pane.AcKindFile, GroupKey: "files", Group: "文件", Title: "main.go", Subtitle: "cmd/main.go", Icon: icons.FileText},
				{Id: "f2", Kind: pane.AcKindFile, GroupKey: "files", Group: "文件", Title: "chat.go", Subtitle: "internal/chat.go", Icon: icons.FileText},
				{Id: "f3", Kind: pane.AcKindFile, GroupKey: "files", Group: "文件", Title: "view.go", Subtitle: "internal/view.go", Icon: icons.FileText},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newComposerTestApp()
			a.Prefs.SetReduceMotion("on")
			a.Composer.Ac.Open = true
			a.Composer.Ac.Trigger = pane.ComposerTrigger{Kind: tc.kind}
			a.Composer.Ac.Items = tc.items
			a.Composer.Ac.Active = 0

			pal := theme.Compute(false, s.Hex("#339cff"), 0.5)
			pal.Reduced = true

			tt := ui.NewTester(func() {
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Justify(s.End), s.Padding(24)).Children(func() {
					ui.Box().Key("anchor").Style(s.Width(480), s.Height(40)).Ref(&a.Composer.ComposerHandle)
				})
				BuildComposerAutocompletePopover(a, nil)
			}, 720, 480)
			defer tt.Close()
			tt.Frame()
			tt.Frame()

			before := tt.Stats()
			for _, step := range []struct {
				key  ui.Key
				want int
			}{
				{ui.KeyDown, 1},
				{ui.KeyDown, 2},
				{ui.KeyUp, 1},
				{ui.KeyUp, 0},
			} {
				v := newView(a, nil)
				if !v.handleAutocompleteKeyFor(v.composerBinding(a.ActivePane()), step.key, 0) {
					t.Fatalf("补全菜单应处理方向键 %v", step.key)
				}
				tt.Frame()
				if a.Composer.Ac.Active != step.want {
					t.Fatalf("方向键 %v 后 Active 应为 %d，got=%d", step.key, step.want, a.Composer.Ac.Active)
				}
			}
			after := tt.Stats()
			if after.Made != before.Made {
				t.Fatalf("补全菜单按 ↑/↓ 应零节点重建：before=%d after=%d", before.Made, after.Made)
			}
			assertComposerReactiveClean(t, tt)
		})
	}
}

func TestComposerSteerPlaceholdersLocaleRoundTrip(t *testing.T) {
	zh := locales.In("zh-Hans")
	en := locales.In("en")

	compactZh := composerLivePlaceholderFor(zh, true, nil, 360)
	fullZh := composerLivePlaceholderFor(zh, true, nil, 640)
	if compactZh != zh.ChatComposerPlaceholderSteerCompact() || fullZh != zh.ChatComposerPlaceholderSteerFull() {
		t.Fatalf("中文态运行占位不符：compact=%q full=%q", compactZh, fullZh)
	}

	compactEn := composerLivePlaceholderFor(en, true, nil, 360)
	fullEn := composerLivePlaceholderFor(en, true, nil, 640)
	if compactEn != en.ChatComposerPlaceholderSteerCompact() || fullEn != en.ChatComposerPlaceholderSteerFull() {
		t.Fatalf("英文态运行占位不符：compact=%q full=%q", compactEn, fullEn)
	}
	for _, txt := range []string{compactEn, fullEn} {
		for _, r := range txt {
			if unicode.Is(unicode.Han, r) {
				t.Fatalf("英文态运行占位残留中文字符: %q", txt)
			}
		}
	}
}

func TestComposerPlaceholderShowsApprovalPromptWhenWaiting(t *testing.T) {
	zh := locales.In("zh-Hans")
	if got := composerPlaceholderWithApprovalFor(zh, true, true, nil, 640); got != zh.ChatComposerPlaceholderApproval() {
		t.Fatalf("等待审批且运行中应优先显示审批占位符：got=%q want=%q", got, zh.ChatComposerPlaceholderApproval())
	}
	if got := composerPlaceholderWithApprovalFor(zh, true, true, nil, 320); got != zh.ChatComposerPlaceholderApproval() {
		t.Fatalf("窄屏等待审批也应显示审批占位符：got=%q want=%q", got, zh.ChatComposerPlaceholderApproval())
	}

	a := newComposerTestApp()
	a.CurrentID = "s-ap"
	a.Views["s-ap"] = &state.SessionView{Id: "s-ap", Cancel: func() {}}
	cp := a.EnsurePanes().Primary
	cp.SessionID = "s-ap"
	v := newView(a, nil)
	pc := v.composerBinding(cp)

	if v.waitingApprovalForPane(pc) {
		t.Fatal("无挂起审批时 waitingApprovalForPane 应为 false")
	}
	// 普通审批请求（由 approvalBannerSuppressesInlineCard 捕获）。
	a.AgentRuntime.EnqueueApproval(&state.PendingApproval{
		Kind: statewf.RequestKindApproval,
		Req:  agent.ApprovalRequest{ID: "ap-1", SessionID: "s-ap", ToolName: "bash"},
	})
	if !v.waitingApprovalForPane(pc) {
		t.Fatal("存在挂起审批请求时 waitingApprovalForPane 应为 true")
	}
	// 主窗格计划审批请求（由对话流计划卡承接，也应返回 true）。
	a.AgentRuntime.ClearApprovals()
	a.AgentRuntime.EnqueueApproval(&state.PendingApproval{
		Kind:        statewf.RequestKindPlan,
		Req:         agent.ApprovalRequest{ID: "plan-1", SessionID: "s-ap"},
		PlanPayload: &statewf.PlanPayload{Title: "计划"},
	})
	if !v.waitingApprovalForPane(pc) {
		t.Fatal("存在主窗格挂起计划审批时 waitingApprovalForPane 应为 true")
	}
	// 另开会话的询问不占回合，用户可以直接发新消息。
	a.AgentRuntime.ClearApprovals()
	a.AgentRuntime.EnqueueApproval(&state.PendingApproval{
		Kind: statewf.RequestKindOffer,
		Req:  agent.ApprovalRequest{ID: "offer-1", SessionID: "s-ap", Title: "写安装说明"},
	})
	if v.waitingApprovalForPane(pc) {
		t.Fatal("只有另开会话的询问时，输入框不应提示等待确认")
	}
}

func TestAtAutocompleteFileCachePreservedWithDynamicMentionProvider(t *testing.T) {
	a := newComposerTestApp()
	cp := a.ActivePane()
	files := make([]pane.AcFileEntry, 0, 120)
	for i := range 120 {
		rel := fmt.Sprintf("internal/pkg%02d/file_%03d.go", i%10, i)
		files = append(files, pane.AcFileEntry{Rel: rel, Abs: "/repo/" + rel})
	}
	cp.EnsureComposer().Ac.Files = files
	cp.EnsureComposer().Ac.FileCacheGen = 1

	mentionCalls := 0
	h := &Host{
		PluginSlotsHost: PluginSlotsHost{
			HasMentionProviders: func() bool { return true },
			MentionItems: func(q stateplugins.MentionQuery, _ locales.Messages) []stateplugins.MentionItem {
				mentionCalls++
				return []stateplugins.MentionItem{{
					ID:         "dyn-1",
					Title:      "file_005_helper",
					InsertText: "@helper",
				}}
			},
		},
	}
	v := newView(a, h)
	pc := v.composerBinding(cp)
	pc.fileCache = &acFileScoreCache{}
	m := locales.In("zh-Hans")
	trig := pane.ComposerTrigger{Kind: pane.TriggerAt, Query: "file_005"}
	now := time.Now()

	first := v.buildAutocompleteItemsWithSigFor(pc, m, trig, now, 0, true)
	if !pc.fileCache.lowerValid || !pc.fileCache.itemsValid || len(pc.fileCache.items) == 0 {
		t.Fatalf("首次构建后应建立小写索引与静态文件评分缓存：lowerValid=%v itemsValid=%v len=%d",
			pc.fileCache.lowerValid, pc.fileCache.itemsValid, len(pc.fileCache.items))
	}
	cachedPtr := &pc.fileCache.items[0]

	second := v.buildAutocompleteItemsWithSigFor(pc, m, trig, now, 0, true)
	if mentionCalls != 2 {
		t.Fatalf("动态插件提及仍应实时查询：calls=%d", mentionCalls)
	}
	if &pc.fileCache.items[0] != cachedPtr {
		t.Fatal("文件与查询未变时应直接复用静态文件评分缓存，不得重排 2500 文件")
	}
	if len(first) != len(second) {
		t.Fatalf("两次补全结果长度不一致：first=%d second=%d", len(first), len(second))
	}
}

func TestDisabledChildComposerPlaceholderFollowsLiveLocale(t *testing.T) {
	a := newComposerTestApp()
	a.Prefs.SetReduceMotion("on")
	sv := &state.SessionView{Id: "child-ro"}
	a.Views[sv.Id] = sv
	cp := &pane.ChatPane{
		ID:        "child-pane-ro",
		Mode:      pane.ModeChild,
		SessionID: sv.Id,
	}
	cp.Child.ComposerDisabled = true

	pal := theme.Compute(false, s.Hex("#339cff"), 0.5)
	pal.Reduced = true
	v := newView(a, &Host{})
	rootBuilds := 0
	tt := ui.NewTester(func() {
		rootBuilds++
		theme.Bind(theme.StaticReader(pal))
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			v.buildComposerFor(PersistentOptions{}, cp)
		})
	}, 640, 260)
	defer tt.Close()
	defer tt.SetLocale("")

	zhWant := locales.In("zh-Hans").ChatComposerPlaceholder()
	enWant := locales.In("en").ChatComposerPlaceholder()
	tt.SetLocale("zh-Hans")
	tt.Frame()
	if !tt.HasText(zhWant) {
		t.Fatalf("中文态只读子会话占位文案缺失 %q，texts=%v", zhWant, tt.Texts())
	}

	tt.SetLocale("en")
	tt.Frame()
	if !tt.HasText(enWant) {
		t.Fatalf("切至英文后只读子会话占位文案未更新为 %q，texts=%v", enWant, tt.Texts())
	}
	if tt.HasText(zhWant) {
		t.Fatalf("切至英文后只读子会话占位文案仍残留中文 %q", zhWant)
	}

	tt.SetLocale("zh-Hans")
	tt.Frame()
	if !tt.HasText(zhWant) {
		t.Fatalf("切回中文后只读子会话占位文案未恢复 %q，texts=%v", zhWant, tt.Texts())
	}
	if rootBuilds != 1 {
		t.Fatalf("切换语言不应触发只读子会话输入框根重建，rootBuilds=%d", rootBuilds)
	}
	assertComposerReactiveClean(t, tt)
}

func TestAcItemEqualDetectsEveryFieldChange(t *testing.T) {
	base := pane.AcItem{
		Id:           "id-1",
		GroupKey:     "files",
		Group:        "Files",
		Kind:         pane.AcKindFile,
		Title:        "main.go",
		ArgHint:      "[path]",
		Subtitle:     "cmd/app",
		Badge:        "project",
		Insert:       "@cmd/app/main.go",
		CommandName:  "review",
		SessionID:    "sess-1",
		CommandPath:  "/cmd/review.md",
		SkillPath:    "/skills/review/SKILL.md",
		Icon:         icons.FileText,
		AvatarKey:    "avatar-1",
		RenderAvatar: func(float32) {},
	}
	if !acItemEqual(base, base) {
		t.Fatal("完全相同的 AcItem 应判等")
	}

	mutations := map[string]func(*pane.AcItem){
		"Id":           func(it *pane.AcItem) { it.Id = "id-2" },
		"GroupKey":     func(it *pane.AcItem) { it.GroupKey = "commands" },
		"Group":        func(it *pane.AcItem) { it.Group = "文件与目录" },
		"Kind":         func(it *pane.AcItem) { it.Kind = pane.AcKindDir },
		"Title":        func(it *pane.AcItem) { it.Title = "other.go" },
		"ArgHint":      func(it *pane.AcItem) { it.ArgHint = "[query]" },
		"Subtitle":     func(it *pane.AcItem) { it.Subtitle = "internal/app" },
		"Badge":        func(it *pane.AcItem) { it.Badge = "personal" },
		"Insert":       func(it *pane.AcItem) { it.Insert = "@internal/app/other.go" },
		"CommandName":  func(it *pane.AcItem) { it.CommandName = "compact" },
		"SessionID":    func(it *pane.AcItem) { it.SessionID = "sess-2" },
		"CommandPath":  func(it *pane.AcItem) { it.CommandPath = "/cmd/other.md" },
		"SkillPath":    func(it *pane.AcItem) { it.SkillPath = "/skills/other/SKILL.md" },
		"Icon":         func(it *pane.AcItem) { it.Icon = icons.Folder },
		"AvatarKey":    func(it *pane.AcItem) { it.AvatarKey = "avatar-2" },
		"RenderAvatar": func(it *pane.AcItem) { it.RenderAvatar = nil },
	}
	typ := reflect.TypeOf(pane.AcItem{})
	if len(mutations) != typ.NumField() {
		t.Fatalf("AcItem 字段数量(%d)与判等测试覆盖数(%d)不一致，新增字段须同步补入 acItemEqual", typ.NumField(), len(mutations))
	}
	for i := range typ.NumField() {
		name := typ.Field(i).Name
		mutate, ok := mutations[name]
		if !ok {
			t.Fatalf("AcItem 字段 %q 缺少判等用例", name)
		}
		changed := base
		mutate(&changed)
		if acItemEqual(base, changed) {
			t.Errorf("仅修改 AcItem.%s 时 acItemEqual 不应误判相等", name)
		}
	}
}

func TestAcFileScoreCacheInvalidatesByFileCacheGen(t *testing.T) {
	a := newComposerTestApp()
	cp := a.ActivePane()
	ac := &cp.EnsureComposer().Ac
	ac.Files = []pane.AcFileEntry{
		{Rel: "a.go", Abs: "/repo/a.go"},
		{Rel: "mid_old.go", Abs: "/repo/mid_old.go"},
		{Rel: "z.go", Abs: "/repo/z.go"},
	}
	ac.FileCacheGen = 1

	v := newView(a, &Host{})
	pc := v.composerBinding(cp)
	pc.fileCache = &acFileScoreCache{}
	m := locales.In("zh-Hans")
	trig := pane.ComposerTrigger{Kind: pane.TriggerAt, Query: "mid_"}

	first := v.buildAutocompleteItemsWithSigFor(pc, m, trig, time.Now(), 0, true)
	if len(first) == 0 || first[0].Title != "mid_old.go" {
		t.Fatalf("首次构建应命中 mid_old.go，got=%+v", first)
	}

	// resetAcFileCache 必须推进 FileCacheGen，且即使新列表长度与首尾文件名相同也应失效重建。
	prevGen := ac.FileCacheGen
	resetAcFileCache(ac)
	if ac.FileCacheGen <= prevGen {
		t.Fatalf("resetAcFileCache 必须递增 FileCacheGen：before=%d after=%d", prevGen, ac.FileCacheGen)
	}
	prevExtGen := ac.ExtCacheGen
	resetAcExtCache(ac)
	if ac.ExtCacheGen <= prevExtGen {
		t.Fatalf("resetAcExtCache 必须递增 ExtCacheGen：before=%d after=%d", prevExtGen, ac.ExtCacheGen)
	}

	ac.Files = []pane.AcFileEntry{
		{Rel: "a.go", Abs: "/repo/a.go"},
		{Rel: "mid_new.go", Abs: "/repo/mid_new.go"},
		{Rel: "z.go", Abs: "/repo/z.go"},
	}
	second := v.buildAutocompleteItemsWithSigFor(pc, m, trig, time.Now(), 0, true)
	if len(second) == 0 || second[0].Title != "mid_new.go" {
		t.Fatalf("同首尾但 FileCacheGen 递增后缓存必须失效并命中 mid_new.go，got=%+v", second)
	}
}
