// registry_test.go 无头验证注册制环境卡片引擎的排序、attention 规则（dev server 不点亮/监视点亮）、60s 紧迫进度线、scripts 三态与全隐藏恢复入口。
package registry

import (
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/environment"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/agent/runtime/wakeups"
	"plume/internal/core/workspace/project/scripts"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestRegistryJobsAttentionExcludesDevServerAndIncludesMonitor(t *testing.T) {
	reg := NewDefaultRegistry()
	now := time.Date(2026, 12, 4, 15, 0, 0, 0, time.UTC)

	// 场景 1：仅有运行中的普通 dev server（含 Standing=true 与监听端口）——绝不能点亮 attention。
	ctxDevOnly := ProviderContext{
		Messages: locales.In("zh-Hans"),
		Now:      now,
		Host: environment.Host{
			ContextHost: environment.ContextHost{
				SessionID: "s1",
				Prefs:     func() environment.Prefs { return environment.Prefs{Open: false} },
			},
		},
		Jobs: JobsContext{Items: []bgjobs.JobSnapshot{
			{
				ID:          "job-dev",
				Kind:        bgjobs.KindCommand,
				Command:     "pnpm dev",
				Description: "开发服务器",
				Status:      bgjobs.StatusRunning,
				Standing:    true,
				StartedAt:   now.Add(-time.Minute),
				Advertised:  []bgjobs.AdvertisedURL{{Host: "127.0.0.1", Port: 5173, URL: "http://127.0.0.1:5173/"}},
			},
		}},
	}
	if att := reg.CollectAttention(ctxDevOnly); len(att) != 0 {
		t.Fatalf("普通 dev server 过程服务绝不应点亮 attention，got=%v", att)
	}

	// 场景 2：加入 1 个运行中监视器与 1 条待触发检查——两者均应按顺序点亮 attention。
	ctxWithMon := ctxDevOnly
	ctxWithMon.Jobs.Items = append(ctxWithMon.Jobs.Items, bgjobs.JobSnapshot{
		ID:        "mon-1",
		Kind:      bgjobs.KindMonitor,
		Command:   "tail -f app.log",
		Status:    bgjobs.StatusRunning,
		Standing:  true,
		StartedAt: now.Add(-30 * time.Second),
	})
	ctxWithMon.Wakeups = []wakeups.Entry{
		{
			ID:        "wake-1",
			Kind:      wakeups.KindWakeup,
			Reason:    "检查构建状态",
			CreatedAt: now.Add(-2 * time.Minute),
			NextAt:    now.Add(45 * time.Second),
		},
	}
	att := reg.CollectAttention(ctxWithMon)
	if len(att) != 2 || !strings.Contains(att[0], "1 个监视在跑") || !strings.Contains(att[1], "1 个检查待触发") {
		t.Fatalf("监视与检查应按序点亮 attention，got=%v", att)
	}

	// 场景 3：隐藏 jobs 分节后，仅保留 wakeups 的 attention。
	hiddenPrefs := ctxWithMon.Host.Prefs().ToggleHidden(SectionJobs)
	ctxWithMon.Host.Prefs = func() environment.Prefs { return hiddenPrefs }
	attHidden := reg.CollectAttention(ctxWithMon)
	if len(attHidden) != 1 || !strings.Contains(attHidden[0], "1 个检查待触发") {
		t.Fatalf("隐藏 jobs 分节后应剔除其 attention，got=%v", attHidden)
	}
}

func TestWakeupProgressLineAndUrgentThreshold(t *testing.T) {
	t0 := time.Date(2026, 12, 4, 15, 0, 0, 0, time.UTC)
	entry := wakeups.Entry{
		ID:        "wake-1",
		Kind:      wakeups.KindWakeup,
		Reason:    "等待部署完成",
		CreatedAt: t0,
		NextAt:    t0.Add(100 * time.Second),
	}

	// 剩余 75s：进度 0.75，非紧迫。
	prog, urgent := WakeupProgressAndUrgent(entry, t0.Add(25*time.Second))
	if prog == nil || *prog < 0.74 || *prog > 0.76 || urgent {
		t.Fatalf("剩余 75s 应返回 progress≈0.75 且 urgent=false，got prog=%v urgent=%v", prog, urgent)
	}

	// 剩余 60s（边界）：进度 0.60，必须点亮 Urgent 强调色。
	prog60, urgent60 := WakeupProgressAndUrgent(entry, t0.Add(40*time.Second))
	if prog60 == nil || *prog60 < 0.59 || *prog60 > 0.61 || !urgent60 {
		t.Fatalf("剩余 60s 应返回 progress≈0.60 且 urgent=true，got prog=%v urgent=%v", prog60, urgent60)
	}

	// 循环 cron 项不绘制一次性进度细线，但 <=60s 仍触发 Urgent。
	cronEntry := wakeups.Entry{
		ID:        "cron-1",
		Kind:      wakeups.KindCronRecur,
		Recurring: true,
		CreatedAt: t0,
		NextAt:    t0.Add(30 * time.Second),
	}
	cronProg, cronUrgent := WakeupProgressAndUrgent(cronEntry, t0)
	if cronProg != nil || !cronUrgent {
		t.Fatalf("cron 不应有 Progress 细线且 <=60s 应 urgent=true，got prog=%v urgent=%v", cronProg, cronUrgent)
	}
}

func TestRegistryCardScriptsThreeStatesNoStopAllAndHideAllRecovery(t *testing.T) {
	reg := NewDefaultRegistry()
	m := locales.In("zh-Hans")
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	now := time.Date(2026, 12, 4, 16, 0, 0, 0, time.UTC)

	envSt := &environment.State{}
	rt := &environment.RuntimeState{}
	prefsSig := ui.NewSignalFunc(environment.Prefs{Open: true}, nil)
	ctxRev := ui.NewSignal(uint64(0))
	var openedURL, ranScriptID, editedScriptID string
	var traceOpened bool

	ctx := ProviderContext{
		Messages: m,
		EnvState: envSt,
		Runtime:  rt,
		Now:      now,
		Host: environment.Host{
			ContextHost: environment.ContextHost{
				SessionID:  "s-reg",
				CWD:        "/repo/plume",
				HasProject: true,
				Reduced:    true,
				Prefs:      prefsSig.Get,
				OnSavePrefs: func(next environment.Prefs) {
					prefsSig.Set(next)
				},
			},
		},
		ProjectID: "proj-1",
		Opener: URLOpenerFunc{
			Open: func(rawURL, _ string) error {
				openedURL = rawURL
				return nil
			},
		},
		OnRunScript:  func(sc scripts.ProjectScript) { ranScriptID = sc.ID },
		OnEditScript: func(sc scripts.ProjectScript) { editedScriptID = sc.ID },
		OnOpenTrace:  func(string) { traceOpened = true },
		Jobs: JobsContext{Items: []bgjobs.JobSnapshot{
			{
				ID:          "job-1",
				Kind:        bgjobs.KindCommand,
				Command:     "vite",
				Description: "前端开发服务",
				Status:      bgjobs.StatusRunning,
				StartedAt:   now.Add(-time.Minute),
			},
		},
			Endpoints: map[string][]bgjobs.ServiceEndpoint{
				"job-1": {{Host: "127.0.0.1", Port: 5173, URL: "http://127.0.0.1:5173/", IsHTTP: true}},
			}},
		Wakeups: []wakeups.Entry{
			{ID: "wake-1", Kind: wakeups.KindWakeup, Reason: "检查 CI", CreatedAt: now.Add(-time.Minute), NextAt: now.Add(30 * time.Second)},
		},
		CompactionCount: 2,
	}

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.DynamicOn(ctxRev.Get, func(uint64) {
			snapCtx := ctx
			secs := reg.BuildCard(snapCtx, 420)
			reg.BuildOverlays(snapCtx, secs)
		})
	}, 460, 640)

	// 1. scripts 未配置态：展示「添加项目脚本」；jobs/wakeups/compactions 均可见且无「全部停止」按钮。
	tester.Frame()
	if _, ok := tester.Find("添加项目脚本"); !ok {
		t.Fatalf("未配置脚本时应显示「添加项目脚本」，texts=%v", tester.Texts())
	}
	if _, ok := tester.Find("全部停止"); ok {
		t.Fatal("环境卡片严禁出现「全部停止」危险按钮")
	}
	if err := tester.Click("压缩过 2 次"); err != nil {
		t.Fatalf("点击页脚压缩记录行失败：%v", err)
	}
	if !traceOpened {
		t.Fatal("点击压缩记录行应触发 OnOpenTrace")
	}

	// 2. scripts 停止态（已配置）：左半点击直接运行主脚本，右半下拉菜单可弹出并点击编辑。
	ctx.Scripts = []scripts.ProjectScript{
		{ID: "dev", Name: "启动开发", Command: "pnpm dev", Icon: scripts.IconPlay},
	}
	ctxRev.Set(ctxRev.Peek() + 1)
	tester.Frame()
	if err := tester.Click("启动开发"); err != nil {
		t.Fatalf("点击已配置主脚本失败：%v", err)
	}
	if ranScriptID != "dev" {
		t.Fatalf("点击主脚本应运行 dev，got=%q", ranScriptID)
	}
	if err := tester.Click(locales.EnvRegScriptActions()); err != nil {
		t.Fatalf("点击脚本菜单下拉按钮失败：%v", err)
	}
	tester.Frame()
	if !rt.ScriptsMenuOpen {
		t.Fatalf("点击下拉按钮应打开脚本菜单")
	}
	if err := tester.Click(locales.EnvRegEditScriptLabel("启动开发")); err != nil {
		t.Fatalf("点击脚本下拉菜单中的编辑按钮失败：%v", err)
	}
	tester.Frame()
	if editedScriptID != "dev" || rt.ScriptsMenuOpen {
		t.Fatalf("点击编辑应回调 OnEditScript 并关闭菜单，edited=%q open=%v", editedScriptID, rt.ScriptsMenuOpen)
	}

	// 3. scripts 运行中 + 端口态：点击经 URLOpener 打开预览地址。
	ctx.RunningScript = &environment.RunningScriptInfo{
		ScriptID: "dev",
		Name:     "启动开发",
		Port:     5173,
		URL:      "http://127.0.0.1:5173/",
	}
	ctxRev.Set(ctxRev.Peek() + 1)
	tester.Frame()
	if _, ok := tester.Find(":5173"); !ok {
		t.Fatalf("运行中脚本应显示端口签 :5173，texts=%v", tester.Texts())
	}
	if err := tester.Click("启动开发"); err != nil {
		t.Fatalf("点击运行中脚本行失败：%v", err)
	}
	if openedURL != "http://127.0.0.1:5173/" {
		t.Fatalf("点击带端口的运行中脚本应经 URLOpener 打开 URL，got=%q", openedURL)
	}

	// 4. 默认注册表不含「已用技能」分节，且全部注册分节均隐藏时，必须仍保留「选择显示的内容」恢复管理入口。
	nextPrefs := prefsSig.Peek()
	for _, prov := range reg.Providers() {
		if prov.ID() == "skills" {
			t.Fatal("默认环境卡片注册表不应再包含已移除的 skills 分节")
		}
		nextPrefs = nextPrefs.ToggleHidden(prov.ID())
	}
	prefsSig.Set(nextPrefs)
	tester.Frame()
	if _, ok := tester.Find(m.EnvChooseSections()); !ok {
		t.Fatalf("全部分节隐藏后必须保留管理入口 %q，texts=%v", m.EnvChooseSections(), tester.Texts())
	}
	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if st := tester.StaticEffects(); len(st) > 0 {
		t.Fatalf("static effects: %v", st)
	}
	if ow := tester.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned writes: %v", ow)
	}
}

func TestWakeupsSectionLiveTimerTicksAndCleansUpOnUnmount(t *testing.T) {
	reg := NewDefaultRegistry()
	m := locales.In("zh-Hans")
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true

	envSt := &environment.State{}
	rt := &environment.RuntimeState{}
	prefsSig := ui.NewSignalFunc(environment.Prefs{Open: true}, nil)
	baseNow := time.Unix(1_000_000, 0)

	ctx := ProviderContext{
		Messages: m,
		EnvState: envSt,
		Runtime:  rt,
		// 刻意保留 Now 为零值，验证 Retained Mode 下整秒定时器驱动刷新与卸载清理。
		Host: environment.Host{
			ContextHost: environment.ContextHost{
				SessionID:   "s-live-wake",
				CWD:         "/repo/plume",
				HasProject:  true,
				Reduced:     true,
				Prefs:       prefsSig.Get,
				OnSavePrefs: func(next environment.Prefs) { prefsSig.Set(next) },
			},
		},
		Wakeups: []wakeups.Entry{
			{
				ID:        "wake-live",
				Kind:      wakeups.KindWakeup,
				Reason:    "定时轮询",
				CreatedAt: baseNow.Add(-38 * time.Second),
				NextAt:    baseNow.Add(62 * time.Second),
			},
		},
	}

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		secs := reg.BuildCard(ctx, 420)
		reg.BuildOverlays(ctx, secs)
	}, 460, 480)

	tester.Frame()
	if _, ok := tester.Find("定时轮询"); !ok {
		t.Fatalf("展开态应显示定时唤醒项，texts=%v", tester.Texts())
	}
	if tester.Timers() == 0 {
		t.Fatalf("存在活跃倒计时且未注入固定时钟时应注册整秒刷新定时器")
	}

	// 推进时钟 3 秒，触发多次整秒刷新并跨过 60s 紧迫阈值，确认无追踪异常。
	for range 3 {
		tester.Advance(time.Second)
		tester.Frame()
	}

	// 隐藏 wakeups 分节后组件卸载，OnCleanup 必须取消定时器。
	prefsSig.Set(prefsSig.Peek().ToggleHidden(SectionWakeups))
	tester.Frame()
	if tester.Timers() != 0 {
		t.Fatalf("隐藏 wakeups 分节卸载后应取消整秒刷新定时器，got timers=%d", tester.Timers())
	}
	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if st := tester.StaticEffects(); len(st) > 0 {
		t.Fatalf("static effects: %v", st)
	}
	if ow := tester.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned writes: %v", ow)
	}
}

func TestQuickPanelsReviewDisplaysDiffStatAndBadge(t *testing.T) {
	reg := NewDefaultRegistry()
	m := locales.In("zh-Hans")
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true

	envSt := &environment.State{}
	rt := &environment.RuntimeState{}
	ctxRev := ui.NewSignal(uint64(0))
	ctx := ProviderContext{
		Messages:           m,
		EnvState:           envSt,
		Runtime:            rt,
		QuickPanelsEnabled: true,
		ReviewBadgeCount:   39,
		ReviewAdded:        15,
		ReviewRemoved:      231,
		Host: environment.Host{
			ContextHost: environment.ContextHost{
				SessionID:  "s-quick-review",
				CWD:        "/repo/plume",
				HasProject: true,
				Reduced:    true,
				Prefs:      func() environment.Prefs { return environment.Prefs{Open: true} },
			},
		},
	}

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		theme.With(p, func() {
			ui.DynamicOn(ctxRev.Get, func(uint64) {
				reg.BuildCard(ctx, 420)
			})
		})
	}, 460, 420)
	defer tester.Close()
	defer tester.SetLocale("")

	tester.SetLocale("zh-Hans")
	tester.Frame()

	// 1. 常规文本改动：审查标题紧跟绿红 +15 −231，同时保留最右侧变更文件数胶囊 39 且互不重叠。
	rowRect, okRow := tester.Find("审查")
	addRect, okAdd := tester.Find("+15")
	remRect, okRem := tester.Find("−231")
	badgeRect, okBadge := tester.Find("39")
	if !okRow || !okAdd || !okRem || !okBadge {
		t.Fatalf("审查行缺少预期元素：row=%v add=%v rem=%v badge=%v texts=%v", okRow, okAdd, okRem, okBadge, tester.Texts())
	}
	if addRect.X <= rowRect.X || addRect.X+addRect.W > remRect.X || remRect.X+remRect.W > badgeRect.X {
		t.Fatalf("审查行水平排布错乱或重叠：row=%+v add=%+v rem=%+v badge=%+v", rowRect, addRect, remRect, badgeRect)
	}
	if remRect.X-addRect.X >= badgeRect.X-remRect.X {
		t.Fatalf("增删统计应紧跟审查标题而非与右侧胶囊挤在一起：add=%+v rem=%+v badge=%+v", addRect, remRect, badgeRect)
	}

	// 2. 单侧大数改动：千分位格式化 +1,280，且不渲染多余的 −0。
	ctx.ReviewBadgeCount = 3
	ctx.ReviewAdded = 1280
	ctx.ReviewRemoved = 0
	ctxRev.Set(ctxRev.Peek() + 1)
	tester.Frame()
	if !tester.HasText("+1,280") || !tester.HasText("3") || tester.HasText("−0") {
		t.Fatalf("单侧大数改动渲染异常，texts=%v", tester.Texts())
	}

	// 3. 仅二进制/空文件改动（Added=0, Removed=0）：保留右侧文件数胶囊，不画 +0 −0。
	ctx.ReviewBadgeCount = 2
	ctx.ReviewAdded = 0
	ctx.ReviewRemoved = 0
	ctxRev.Set(ctxRev.Peek() + 1)
	tester.Frame()
	if !tester.HasText("2") || tester.HasText("+0") || tester.HasText("−0") {
		t.Fatalf("无文本行变更时应仅显示文件数胶囊，texts=%v", tester.Texts())
	}

	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if st := tester.StaticEffects(); len(st) > 0 {
		t.Fatalf("static effects: %v", st)
	}
	if ow := tester.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned writes: %v", ow)
	}
}

func TestQuickPanelsPluginsMenuBaseOpenSelectAndEsc(t *testing.T) {
	reg := NewDefaultRegistry()
	m := locales.In("zh-Hans")
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true

	envSt := &environment.State{}
	rt := &environment.RuntimeState{}
	var pickedPlugin string
	marketOpened := false

	ctx := ProviderContext{
		Messages:           m,
		EnvState:           envSt,
		Runtime:            rt,
		QuickPanelsEnabled: true,
		PluginEntries: []PluginMenuEntry{
			{Key: "charts", Title: "图表扩展", Group: "panel", OnClick: func() { pickedPlugin = "charts" }},
			{Key: "gallery", Title: "AI 画廊", Group: "page", OnClick: func() { pickedPlugin = "gallery" }},
		},
		OnOpenPluginMarket: func() { marketOpened = true },
		Host: environment.Host{
			ContextHost: environment.ContextHost{
				SessionID:  "s-quick-plugins",
				CWD:        "/repo/plume",
				HasProject: true,
				Reduced:    true,
				Prefs:      func() environment.Prefs { return environment.Prefs{Open: true} },
			},
		},
	}

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		theme.With(p, func() {
			secs := reg.BuildCard(ctx, 420)
			reg.BuildOverlays(ctx, secs)
		})
	}, 460, 480)
	defer tester.Close()
	defer tester.SetLocale("")

	tester.SetLocale("zh-Hans")
	tester.Frame()

	plugBtn, ok := tester.AccessByRole(ui.RoleButton, locales.EnvRegQuickPlugins())
	if !ok {
		t.Fatalf("插件入口按钮应保持 RoleButton，access=%+v", tester.AccessAll())
	}

	// 1. 点击展开，展示分组插件条目与插件市场，点击条目后回调并关闭。
	tester.ClickAt(plugBtn.Bounds.Center())
	tester.Frame()
	if !rt.PluginsMenuOpen {
		t.Fatal("点击插件入口应打开插件子菜单并同步 rt.PluginsMenuOpen")
	}
	if !tester.HasText("图表扩展") || !tester.HasText("AI 画廊") || !tester.HasText(locales.EnvRegPluginsMarket()) {
		t.Fatalf("插件子菜单缺少预期条目，texts=%v", tester.Texts())
	}
	if err := tester.Click("图表扩展"); err != nil {
		t.Fatalf("点击插件菜单项失败：%v", err)
	}
	tester.Frame()
	if pickedPlugin != "charts" || rt.PluginsMenuOpen {
		t.Fatalf("选择插件项后应触发回调并关闭菜单：picked=%q open=%v", pickedPlugin, rt.PluginsMenuOpen)
	}

	// 2. 再次打开后按 Esc 关闭并归还焦点；键盘 Down+End+Enter 选中「插件市场」。
	tester.ClickAt(plugBtn.Bounds.Center())
	tester.Frame()
	if !rt.PluginsMenuOpen {
		t.Fatal("再次点击应重新打开插件子菜单")
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if rt.PluginsMenuOpen {
		t.Fatal("按 Esc 应关闭插件子菜单")
	}
	tester.Key(0, ui.KeyDown)
	tester.Frame()
	if !rt.PluginsMenuOpen {
		t.Fatal("按 Down 应展开插件子菜单")
	}
	tester.Key(0, ui.KeyEnd)
	tester.Frame()
	tester.Key(0, ui.KeyEnter)
	tester.Frame()
	if !marketOpened || rt.PluginsMenuOpen {
		t.Fatalf("按 End+Enter 应触发插件市场并关闭菜单：marketOpened=%v open=%v", marketOpened, rt.PluginsMenuOpen)
	}

	// 3. 外部直接修改字段 + Touch / CloseMenus 与 MenuBase 信号双向同步。
	rt.PluginsMenuOpen = true
	rt.Touch()
	tester.Frame()
	if !tester.HasText("图表扩展") {
		t.Fatalf("外部置位 PluginsMenuOpen + Touch 应展开菜单，texts=%v", tester.Texts())
	}
	rt.CloseMenus()
	tester.Frame()
	if rt.PluginsMenuOpen || tester.HasText("图表扩展") {
		t.Fatalf("CloseMenus 应同步关闭 MenuBase 弹层：open=%v texts=%v", rt.PluginsMenuOpen, tester.Texts())
	}

	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if st := tester.StaticEffects(); len(st) > 0 {
		t.Fatalf("static effects: %v", st)
	}
	if ow := tester.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned writes: %v", ow)
	}
}
