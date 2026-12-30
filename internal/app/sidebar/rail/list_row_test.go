package rail

import (
	"slices"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/prefs"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

// 插件侧栏行与会话行同款：画名称与相对时间，左键走 OnClick，右键走 OnMenu。
func TestListRowDrawsSessionStyleRowAndRoutesClicks(t *testing.T) {
	p := theme.Compute(false, prefs.AccentPresets[0].Color, 0.5)
	p.Reduced = true
	a := &state.App{}
	clicks, menus := 0, 0
	at := time.Now().Add(-5 * time.Minute).UnixMilli()
	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ListRow(a, &sidebarsess.Host{})(pluginsurface.ListRowSpec{
			Key:       "row-x",
			Title:     func() string { return "小狐" },
			Status:    func() pluginsurface.RowStatus { return pluginsurface.RowUnread },
			UpdatedAt: func() int64 { return at },
			OnClick:   func() { clicks++ },
			OnMenu:    func(ui.Point) { menus++ },
		})
	}, 300, 80)
	tester.SetLocale("zh-Hans")
	t.Cleanup(func() { tester.SetLocale("") })
	tester.Frame()
	m := locales.In("zh-Hans")
	age := kit.SessionAgeFor(m, time.UnixMilli(at), time.Now())
	if !tester.HasText("小狐") || !tester.HasText(age) {
		t.Fatalf("应画出名称与相对时间 %q，texts=%q", age, tester.Texts())
	}
	if err := tester.Click("小狐"); err != nil || clicks != 1 {
		t.Fatalf("左键应走 OnClick：err=%v clicks=%d", err, clicks)
	}
	if err := tester.RightClick("小狐"); err != nil || menus != 1 {
		t.Fatalf("右键应走 OnMenu：err=%v menus=%d", err, menus)
	}
}

// 悬停浮出置顶、归档、更多三个按钮，与会话行一致；置顶、归档后按钮换成取消，点按以相反的值回调。
func TestListRowHoverButtonsPinAndArchive(t *testing.T) {
	a := &state.App{SessionList: sidebarsess.NewSessionListState()}
	pinned, archived := ui.NewSignal(false), ui.NewSignal(false)
	var pins, archives []bool
	tester := ui.NewTester(func() {
		ListRow(a, &sidebarsess.Host{})(pluginsurface.ListRowSpec{
			Key:       "row-g",
			Title:     func() string { return "周会" },
			Pinned:    pinned.Get,
			OnPin:     func(v bool) { pins = append(pins, v); pinned.Set(v) },
			Archived:  archived.Get,
			OnArchive: func(v bool) { archives = append(archives, v); archived.Set(v) },
			OnMenu:    func(ui.Point) {},
		})
	}, 300, 80)
	tester.SetLocale("zh-Hans")
	t.Cleanup(func() { tester.SetLocale("") })
	tester.Frame()
	if _, ok := tester.AccessNamed("置顶「周会」"); ok {
		t.Fatal("没悬停时不该浮出按钮")
	}
	if err := tester.Hover("周会"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	for _, name := range []string{"置顶「周会」", "归档「周会」"} {
		if err := tester.Click(name); err != nil {
			t.Fatalf("点 %s：%v", name, err)
		}
		tester.Frame()
	}
	if !slices.Equal(pins, []bool{true}) || !slices.Equal(archives, []bool{true}) {
		t.Fatalf("置顶、归档应以 true 回调：pins=%v archives=%v", pins, archives)
	}
	for _, name := range []string{"取消置顶「周会」", "取消归档「周会」"} {
		if err := tester.Click(name); err != nil {
			t.Fatalf("置顶、归档后按钮应换成 %s：%v", name, err)
		}
		tester.Frame()
	}
	if !slices.Equal(pins, []bool{true, false}) || !slices.Equal(archives, []bool{true, false}) {
		t.Fatalf("取消时应以 false 回调：pins=%v archives=%v", pins, archives)
	}
}

// 悬停 420ms 后弹出插件给的卡片内容（标题、项目、摘要），没到时间不弹；登记随行卸载注销。
func TestListRowHoverCardShowsPluginContent(t *testing.T) {
	a := &state.App{SessionList: sidebarsess.NewSessionListState()}
	h := &sidebarsess.Host{Deps: sidebarsess.Deps{WatchAnyOverlayOpen: func() bool { return false }}}
	p := theme.Compute(false, prefs.AccentPresets[0].Color, 0.5)
	p.Reduced = true
	mounted := ui.NewSignal(true)
	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(240)).Children(func() {
			ui.Show(mounted.Get, func() {
				ListRow(a, h)(pluginsurface.ListRowSpec{
					Key:   "row-g",
					Title: func() string { return "周会" },
					Card: func() pluginsurface.ListRowCard {
						return pluginsurface.ListRowCard{Title: "周会", Folder: "plume、docs", Summary: "你：明天开会"}
					},
				})
			})
		})
		sidebarsess.BuildSidebarHoverCard(a, h, 0)
	}, 640, 360)
	tester.SetLocale("zh-Hans")
	t.Cleanup(func() { tester.SetLocale("") })
	tester.Frame()
	if err := tester.Hover("周会"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if tester.HasText("你：明天开会") {
		t.Fatal("还没到弹出时间就出现了卡片")
	}
	tester.Advance(500 * time.Millisecond)
	tester.Frame()
	if hc := a.SessionList.HoverCard; hc.ShownKind != statenav.HoverCardRow || hc.ShownID != "row-g" {
		t.Fatalf("应弹出这一行的卡片：kind=%v id=%q", hc.ShownKind, hc.ShownID)
	}
	if !tester.HasText("plume、docs") || !tester.HasText("你：明天开会") {
		t.Fatalf("卡片应画出项目与摘要，texts=%q", tester.Texts())
	}
	mounted.Set(false)
	tester.Frame()
	tester.Advance(300 * time.Millisecond)
	tester.Frame()
	if tester.HasText("你：明天开会") {
		t.Fatalf("行卸载后卡片应随登记一起消失，texts=%q", tester.Texts())
	}
}

// 逐帧检查同组拖拽：按下不动不算拖；越过阈值开始拖；拖到最上面那行时落点线画在它上方、把它往下顶；松手按新顺序回调，
// 吞掉松手那一下单击，拖拽状态清零。
func TestListRowDragReordersWithinGroupFrameByFrame(t *testing.T) {
	a := &state.App{SessionList: sidebarsess.NewSessionListState()}
	sessHost := &sidebarsess.Host{}
	ids := ui.NewSignalFunc([]string{"fox", "cat", "bear"}, slices.Equal[[]string])
	names := map[string]string{"fox": "小狐", "cat": "小猫", "bear": "小熊"}
	var reorders [][]string
	clicks := 0
	tester := ui.NewTester(func() {
		ui.Column().Style(s.Width(240)).Children(func() {
			ui.For(ids.Get, func(id string) string { return id }, func(id string) {
				ListRow(a, sessHost)(pluginsurface.ListRowSpec{
					Key:     "row-" + id,
					Title:   func() string { return names[id] },
					OnClick: func() { clicks++ },
					Drag: &pluginsurface.ListRowDrag{
						Group: "bots", ID: id, IDs: ids.Get,
						OnReorder: func(next []string) {
							reorders = append(reorders, next)
							ids.Set(next)
						},
					},
				})
			})
		})
	}, 300, 200)
	tester.Frame()
	fox0, _ := tester.Find("小狐")
	bear0, _ := tester.Find("小熊")
	start := ui.Point{X: bear0.X + bear0.W/2, Y: bear0.Y + bear0.H/2}

	// 第 1 帧：按下但没动，不算拖。
	tester.Press(start, 0)
	tester.Frame()
	if d := a.SessionList.SessDrag(); !d.Active || d.Started || d.From != 2 || d.ProjectID != "row:bots" {
		t.Fatalf("按下后应登记待拖的第 3 行、还没开始拖：%+v", d)
	}

	// 第 2 帧：越过阈值开始拖，还在原位，没有落点线。
	tester.MoveTo(ui.Point{X: start.X, Y: start.Y - 6})
	tester.Frame()
	if d := a.SessionList.SessDrag(); !d.Started || d.To != 2 {
		t.Fatalf("越过阈值应开始拖、落点仍是原位：%+v", d)
	}
	if r, _ := tester.Find("小狐"); r.Y != fox0.Y {
		t.Fatalf("落点还在原位时不该画线，小狐 y=%.1f→%.1f", fox0.Y, r.Y)
	}

	// 第 3 帧：拖到最上面那行，落点线画在它上方，把它往下顶。
	tester.MoveTo(ui.Point{X: start.X, Y: fox0.Y + 2})
	tester.Frame()
	if d := a.SessionList.SessDrag(); d.To != 0 {
		t.Fatalf("拖到第 1 行时落点应是 0：%+v", d)
	}
	if r, _ := tester.Find("小狐"); r.Y <= fox0.Y {
		t.Fatalf("落点线应画在小狐上方并把它往下顶，小狐 y=%.1f→%.1f", fox0.Y, r.Y)
	}

	// 第 4 帧：松手，按新顺序回调，状态清零，不触发单击。
	tester.Release(ui.Point{X: start.X, Y: fox0.Y + 2})
	tester.Frame()
	if len(reorders) != 1 || !slices.Equal(reorders[0], []string{"bear", "fox", "cat"}) {
		t.Fatalf("松手后应按新顺序回调：%v", reorders)
	}
	if d := a.SessionList.SessDrag(); d.Active || d.Started {
		t.Fatalf("松手后拖拽状态应清零：%+v", d)
	}
	if clicks != 0 {
		t.Fatalf("拖拽松手不该算单击：clicks=%d", clicks)
	}
	// 第 5 帧：行常驻在列表里，换了顺序以后从新位置再拖也对。
	bear1, _ := tester.Find("小熊")
	tester.Press(ui.Point{X: bear1.X + bear1.W/2, Y: bear1.Y + bear1.H/2}, 0)
	tester.Frame()
	if d := a.SessionList.SessDrag(); d.From != 0 || !slices.Equal(d.RootIDs, []string{"bear", "fox", "cat"}) {
		t.Fatalf("重排后再按下应取新的位置与顺序：%+v", d)
	}
	tester.Release(ui.Point{X: bear1.X + bear1.W/2, Y: bear1.Y + bear1.H/2})
	tester.Frame()
}

func TestListRowStatusTooltipFollowsLiveLocale(t *testing.T) {
	a := &state.App{Prefs: prefs.NewStore(prefs.DefaultPreferences())}
	a.Prefs.SetReduceMotion("on")
	rootBuilds := 0
	tt := ui.NewTester(func() {
		rootBuilds++
		ui.Column().Style(s.Width(240)).Children(func() {
			ListRow(a, &sidebarsess.Host{})(pluginsurface.ListRowSpec{
				Key:    "row-status-locale",
				Title:  func() string { return "Bot" },
				Status: func() pluginsurface.RowStatus { return pluginsurface.RowRunning },
			})
		})
	}, 280, 120)
	defer tt.Close()
	defer tt.SetLocale("")

	hasTooltipName := func(want string) bool {
		for _, info := range tt.AccessAll() {
			if info.Role == ui.RoleTooltip && info.Name == want {
				return true
			}
		}
		return false
	}

	zhRun := locales.In("zh-Hans").SidebarStatusRunning()
	enRun := locales.In("en").SidebarStatusRunning()
	dotPt := ui.Point{X: 17, Y: 16}

	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.MoveTo(dotPt)
	tt.Advance(750 * time.Millisecond)
	tt.Frame()
	if !hasTooltipName(zhRun) {
		t.Fatalf("中文态插件侧栏行状态点悬停提示缺少 %q，all=%+v", zhRun, tt.AccessAll())
	}

	tt.SetLocale("en")
	tt.Frame()
	if !hasTooltipName(enRun) {
		t.Fatalf("切至英文后插件侧栏行状态点悬停提示未更新为 %q，all=%+v", enRun, tt.AccessAll())
	}
	if hasTooltipName(zhRun) {
		t.Fatalf("切至英文后插件侧栏行状态点仍残留中文提示 %q", zhRun)
	}
	if rootBuilds != 1 {
		t.Fatalf("切语言不应重建插件侧栏行根视图，rootBuilds=%d", rootBuilds)
	}
	if len(tt.Untracked()) > 0 || len(tt.OwnedWrites()) > 0 || len(tt.StaticEffects()) > 0 {
		t.Fatalf("插件侧栏行切语言产生响应式异常：untracked=%v owned=%v static=%v",
			tt.Untracked(), tt.OwnedWrites(), tt.StaticEffects())
	}
}
