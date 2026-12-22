// skeleton_test.go 验证拉取请求首屏侧栏与主舞台的 120ms 防快闪宽限期、慢加载零双曝光原位交接、
// 以及经宿主 ViewCache 跨切页重进首帧直出缓存（SWR）与稳态 0fps 停钟。
package pullrequests

import (
	"encoding/json"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/infra/locales"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

func hasPRStatusNode(tt *ui.Tester) bool {
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleStatus {
			return true
		}
	}
	return false
}

func assertPRSkeletonClean(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("存在 Untracked=%v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("存在 OwnedWrites=%v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("存在 StaticEffects=%v", se)
	}
}

func TestPullRequestsFastSignedOutSkipsSkeletonAndRevisitUsesViewCache(t *testing.T) {
	type pendingRPC struct {
		method string
		done   func(json.RawMessage, error)
	}
	var pending []pendingRPC
	cache := pluginsurface.NewMemoryViewCache()
	view := pluginsurface.View{
		PluginID:  "plume.pull-requests",
		SlotID:    "pull-requests",
		SurfaceID: "ext:plume.pull-requests:fast-sk-test",
		WindowID:  "win-pr-fast-sk-test",
		Cache:     cache,
		Call: func(method string, _ json.RawMessage, done func(json.RawMessage, error)) {
			pending = append(pending, pendingRPC{method: method, done: done})
		},
	}

	darkSig := ui.NewSignal(true)
	mountedSig := ui.NewSignal(true)
	tester := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{Dark: darkSig.Get(), Accent: theme.AccentBlue, Contrast: 0.5, Reduced: false}
		})
		theme.Bind(res)
		ui.Show(mountedSig.Get, func() {
			ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				ui.Box().Style(s.Width(240), s.Height(s.Fill)).Children(func() {
					BuildSidebar(view)
				})
				ui.Box().Style(s.Grow(1), s.Height(s.Fill)).Children(func() {
					BuildPage(view, Deps{})
				})
			})
		})
	}, 960, 640)
	defer tester.Close()
	tester.SetLocale("zh-Hans")
	m := locales.In("zh-Hans")

	// 1. 首屏宽限期内（<120ms）：既不误闪未登录引导，也不快闪整屏 PR 详情骨架。
	tester.Frame()
	tester.Advance(32 * time.Millisecond)
	if hasPRStatusNode(tester) {
		t.Fatal("本地快加载在 120ms 宽限期内不应快闪骨架屏")
	}
	if tester.HasText(m.PrEmptyNoAccountsTitle()) {
		t.Fatalf("账号态未返回前不得误闪未连接账号引导，texts=%v", tester.Texts())
	}

	// 2. 本地 RPC 返回无账号空态：直接渲染引导，绝不闪出骨架遮罩。
	emptyAccts, _ := json.Marshal(prWSAccountsListResp{})
	emptyList, _ := json.Marshal(pluginapi.DiffWorkspaceListResponse{})
	flush := func() {
		for len(pending) > 0 {
			batch := pending
			pending = nil
			for _, p := range batch {
				switch p.method {
				case prRPCAccountsList:
					p.done(emptyAccts, nil)
				case pluginapi.DiffWorkspaceRPCList:
					p.done(emptyList, nil)
				}
			}
		}
	}
	flush()
	tester.Frame()
	if hasPRStatusNode(tester) {
		t.Fatal("快返未登录空态后不应挂载骨架退场遮罩")
	}
	if !tester.HasText(m.PrEmptyNoAccountsTitle()) {
		t.Fatalf("应直接渲染未连接代码托管账号空态，texts=%v", tester.Texts())
	}
	if tester.Animating() {
		t.Fatal("快加载落定后必须 0fps 停钟")
	}

	// 3. 切离拉取请求页并完全卸载后再切回：首帧直出缓存空态且零骨架重播。
	mountedSig.Set(false)
	tester.Frame()
	mountedSig.Set(true)
	tester.Frame()
	if hasPRStatusNode(tester) {
		t.Fatal("切回已加载过的拉取请求页绝不得重播骨架屏")
	}
	if !tester.HasText(m.PrEmptyNoAccountsTitle()) {
		t.Fatalf("切回拉取请求页首帧应命中 ViewCache 直出缓存空态，texts=%v", tester.Texts())
	}
	assertPRSkeletonClean(t, tester)
}

func TestPullRequestsSlowLoadShowsSkeletonAndTransitionsWithoutDoubleExposure(t *testing.T) {
	type pendingRPC struct {
		method string
		done   func(json.RawMessage, error)
	}
	var pending []pendingRPC
	view := pluginsurface.View{
		PluginID:  "plume.pull-requests",
		SlotID:    "pull-requests",
		SurfaceID: "ext:plume.pull-requests:slow-sk-test",
		WindowID:  "win-pr-slow-sk-test",
		Call: func(method string, _ json.RawMessage, done func(json.RawMessage, error)) {
			pending = append(pending, pendingRPC{method: method, done: done})
		},
	}

	darkSig := ui.NewSignal(false)
	tester := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{Dark: darkSig.Get(), Accent: theme.AccentBlue, Contrast: 0.5, Reduced: false}
		})
		theme.Bind(res)
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Box().Style(s.Width(240), s.Height(s.Fill)).Children(func() {
				BuildSidebar(view)
			})
			ui.Box().Style(s.Grow(1), s.Height(s.Fill)).Children(func() {
				BuildPage(view, Deps{})
			})
		})
	}, 960, 640)
	defer tester.Close()
	tester.SetLocale("zh-Hans")
	m := locales.In("zh-Hans")

	// 1. 超过 120ms 宽限期后挂载原生骨架屏，期间绝不误闪未登录引导。
	tester.Frame()
	tester.Advance(140 * time.Millisecond)
	if !hasPRStatusNode(tester) {
		t.Fatal("拉取请求超过 120ms 慢加载应展示原生骨架屏")
	}
	if tester.HasText(m.PrEmptyNoAccountsTitle()) {
		t.Fatalf("慢加载未返回前绝不得误闪未连接账号引导，texts=%v", tester.Texts())
	}

	// 2. 放行账号、列表与自动选中后的 PR 详情响应：骨架先退净再显影内容，全程无重影并最终 0fps 停钟。
	acctRaw, _ := json.Marshal(prWSAccountsListResp{
		Accounts: []prWSAccountView{{ID: "gh-1", Platform: "github", BaseURL: "https://github.com", Username: "alice", Enabled: true}},
	})
	listRaw, _ := json.Marshal(pluginapi.DiffWorkspaceListResponse{
		Items: []pluginapi.DiffWorkspaceItem{
			{ID: "pr-1", Title: "Fix Arc Tabs", Repo: "acme/plume", Number: 42, Author: "alice", State: "open"},
		},
	})
	detailRaw, _ := json.Marshal(pluginapi.DiffWorkspaceDetailResponse{
		Item: pluginapi.DiffWorkspaceItem{ID: "pr-1", Title: "Fix Arc Tabs", Repo: "acme/plume", Number: 42, Author: "alice", State: "open"},
		Body: "PR 详情正文已就绪。",
	})
	flushPending := func() {
		batch := pending
		pending = nil
		for _, p := range batch {
			switch p.method {
			case prRPCAccountsList:
				p.done(acctRaw, nil)
			case pluginapi.DiffWorkspaceRPCList:
				p.done(listRaw, nil)
			case pluginapi.DiffWorkspaceRPCDetail:
				p.done(detailRaw, nil)
			}
		}
	}
	flushPending()
	tester.Advance(16 * time.Millisecond)
	flushPending()
	for range 28 {
		tester.Advance(16 * time.Millisecond)
		if hasPRStatusNode(tester) && tester.HasText("Fix Arc Tabs") {
			t.Fatal("拉取请求骨架退场与 PR 列表项严禁同帧重叠产生双曝光重影")
		}
	}
	if hasPRStatusNode(tester) {
		t.Fatal("首屏数据返回且串行交接完成后骨架屏必须彻底卸载")
	}
	if !tester.HasText("Fix Arc Tabs") {
		t.Fatalf("数据返回后应渲染 PR 列表项 Fix Arc Tabs，texts=%v", tester.Texts())
	}
	if tester.Animating() {
		t.Fatal("PR 骨架收敛后应严格 0fps 停钟")
	}
	assertPRSkeletonClean(t, tester)
}

func TestPullRequestsRevisitPartialCacheSkipsEmptyAndErrorFlashBeforeSkeleton(t *testing.T) {
	type pendingRPC struct {
		method string
		done   func(json.RawMessage, error)
	}
	var pending []pendingRPC
	cache := pluginsurface.NewMemoryViewCache()
	view := pluginsurface.View{
		PluginID:  "plume.pull-requests",
		SlotID:    "pull-requests",
		SurfaceID: "ext:plume.pull-requests:partial-cache-test",
		WindowID:  "win-pr-partial-cache-test",
		Cache:     cache,
		Call: func(method string, _ json.RawMessage, done func(json.RawMessage, error)) {
			pending = append(pending, pendingRPC{method: method, done: done})
		},
	}

	darkSig := ui.NewSignal(true)
	mountedSig := ui.NewSignal(true)
	tester := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{Dark: darkSig.Get(), Accent: theme.AccentBlue, Contrast: 0.5, Reduced: false}
		})
		theme.Bind(res)
		ui.Show(mountedSig.Get, func() {
			ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				ui.Box().Style(s.Width(250), s.Height(s.Fill)).Children(func() {
					BuildSidebar(view)
				})
				ui.Box().Style(s.Grow(1), s.Height(s.Fill)).Children(func() {
					BuildPage(view, Deps{})
				})
			})
		})
	}, 960, 640)
	defer tester.Close()
	tester.SetLocale("zh-Hans")
	m := locales.In("zh-Hans")

	// 1. 首进 PR：仅账号 RPC 先返回（模拟列表走远端网络尚未返回），随后用户切走卸载并把半成品写入 ViewCache。
	tester.Frame()
	acctRaw, _ := json.Marshal(prWSAccountsListResp{
		Accounts: []prWSAccountView{{ID: "gl-1", Platform: "gitlab", BaseURL: "https://git.example.com", Username: "dev", Enabled: true}},
	})
	var leftPending []pendingRPC
	for _, p := range pending {
		if p.method == prRPCAccountsList {
			p.done(acctRaw, nil)
		} else {
			leftPending = append(leftPending, p)
		}
	}
	pending = leftPending
	tester.Frame()

	mountedSig.Set(false)
	tester.Frame()
	pending = nil

	// 2. 切回 PR：即使 ViewCache 仅恢复了 accountsKnown=true、listLoaded=false，首帧与宽限期内严禁误闪空态或选择提示。
	mountedSig.Set(true)
	tester.Frame()
	for _, p := range pending {
		if p.method == prRPCAccountsList {
			p.done(acctRaw, nil)
		}
	}
	for range 6 {
		tester.Advance(16 * time.Millisecond)
		if tester.HasText(m.PrEmptyListTitle()) || tester.HasText(m.PrSelectHintTitle()) {
			t.Fatalf("切回半成品缓存宽限期内不得闪出空列表或选择提示，texts=%v", tester.Texts())
		}
	}

	// 3. 超过 120ms 后平滑进入骨架屏，放行列表返回后收敛呈现真实条目并 0fps 停钟。
	tester.Advance(60 * time.Millisecond)
	if !hasPRStatusNode(tester) {
		t.Fatal("切回后慢列表超过 120ms 应展示骨架屏")
	}
	listRaw, _ := json.Marshal(pluginapi.DiffWorkspaceListResponse{
		Items: []pluginapi.DiffWorkspaceItem{
			{ID: "gl-1::team/app#5", Title: "Ready after revisit", Repo: "team/app", Number: 5, Author: "dev", State: "open"},
		},
	})
	detailRaw, _ := json.Marshal(pluginapi.DiffWorkspaceDetailResponse{
		Item: pluginapi.DiffWorkspaceItem{ID: "gl-1::team/app#5", Title: "Ready after revisit", Repo: "team/app", Number: 5, Author: "dev", State: "open"},
		Body: "Detail ready.",
	})
	flushAll := func() {
		for len(pending) > 0 {
			batch := pending
			pending = nil
			for _, p := range batch {
				switch p.method {
				case prRPCAccountsList:
					p.done(acctRaw, nil)
				case pluginapi.DiffWorkspaceRPCList:
					p.done(listRaw, nil)
				case pluginapi.DiffWorkspaceRPCDetail:
					p.done(detailRaw, nil)
				}
			}
		}
	}
	flushAll()
	tester.Advance(16 * time.Millisecond)
	flushAll()
	for range 28 {
		tester.Advance(16 * time.Millisecond)
	}
	if hasPRStatusNode(tester) || !tester.HasText("Ready after revisit") {
		t.Fatalf("列表返回后应撤除骨架并渲染 PR，hasSk=%v texts=%v", hasPRStatusNode(tester), tester.Texts())
	}
	if tester.Animating() {
		t.Fatal("切回加载收敛后必须严格 0fps 停钟")
	}
	assertPRSkeletonClean(t, tester)
}

func TestPullRequestsSingleSideUnmountHandsOffInFlightLoad(t *testing.T) {
	type pendingRPC struct {
		fromSide bool
		method   string
		done     func(json.RawMessage, error)
	}
	var pending []pendingRPC
	makeView := func(slotID string, fromSide bool) pluginsurface.View {
		return pluginsurface.View{
			PluginID:  "plume.pull-requests",
			SlotID:    slotID,
			SurfaceID: "ext:plume.pull-requests:" + slotID + "-handoff",
			WindowID:  "win-pr-single-unmount-handoff",
			Call: func(method string, _ json.RawMessage, done func(json.RawMessage, error)) {
				pending = append(pending, pendingRPC{fromSide: fromSide, method: method, done: done})
			},
		}
	}

	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	pal.Reduced = true
	palSig := ui.NewSignal(pal)
	showSideSig := ui.NewSignal(true)
	tester := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Show(showSideSig.Get, func() {
				ui.Box().Style(s.Width(240), s.Height(s.Fill)).Children(func() {
					BuildSidebar(makeView("pull-requests-sidebar", true))
				})
			})
			ui.Box().Style(s.Grow(1), s.Height(s.Fill)).Children(func() {
				BuildPage(makeView("pull-requests", false), Deps{})
			})
		})
	}, 960, 640)
	defer tester.Close()
	tester.SetLocale("zh-Hans")

	// 1. 首帧侧栏发起 list 请求但尚未返回。
	tester.Frame()
	tester.Advance(16 * time.Millisecond)
	ws := prWorkspaces["win-pr-single-unmount-handoff"]
	if ws == nil || !ws.listLoading {
		t.Fatalf("期望首帧已发起在途列表请求，ws=%v", ws)
	}

	// 2. 折叠侧栏卸载（模拟宿主取消旧侧栏 RPC、永不回调旧 done），存活主舞台必须接力重发而不锁死 listLoading。
	pending = nil
	showSideSig.Set(false)
	tester.Frame()
	tester.Advance(16 * time.Millisecond)

	hasPageList := false
	for _, p := range pending {
		if !p.fromSide && p.method == pluginapi.DiffWorkspaceRPCList {
			hasPageList = true
		}
	}
	if !hasPageList {
		t.Fatalf("侧栏卸载带走在途 list RPC 后，存活主舞台必须自动接力发起 list，pending=%+v", pending)
	}

	// 3. 放行主舞台接力回调，确认 listLoading 归零、条目渲染正常且重新展开侧栏不再卡「刷新中...」。
	acctRaw, _ := json.Marshal(prWSAccountsListResp{
		Accounts: []prWSAccountView{{ID: "gh-1", Platform: "github", BaseURL: "https://github.com", Username: "alice", Enabled: true}},
	})
	listRaw, _ := json.Marshal(pluginapi.DiffWorkspaceListResponse{
		Items: []pluginapi.DiffWorkspaceItem{
			{ID: "gh-1::acme/app#12", Title: "Handoff Survived", Repo: "acme/app", Number: 12, Author: "alice", State: "open"},
		},
	})
	detailRaw, _ := json.Marshal(pluginapi.DiffWorkspaceDetailResponse{
		Item: pluginapi.DiffWorkspaceItem{ID: "gh-1::acme/app#12", Title: "Handoff Survived", Repo: "acme/app", Number: 12, Author: "alice", State: "open"},
		Body: "Recovered cleanly.",
	})
	for len(pending) > 0 {
		batch := pending
		pending = nil
		for _, p := range batch {
			switch p.method {
			case prRPCAccountsList:
				p.done(acctRaw, nil)
			case pluginapi.DiffWorkspaceRPCList:
				p.done(listRaw, nil)
			case pluginapi.DiffWorkspaceRPCDetail:
				p.done(detailRaw, nil)
			}
		}
	}
	tester.Frame()
	tester.Advance(16 * time.Millisecond)
	if ws.listLoading || !tester.HasText("Handoff Survived") {
		t.Fatalf("接力完成后应解除 listLoading 并展示 PR，loading=%v texts=%v", ws.listLoading, tester.Texts())
	}
	showSideSig.Set(true)
	tester.Frame()
	tester.Advance(16 * time.Millisecond)
	if ws.listLoading || tester.HasText("刷新中") {
		t.Fatalf("重新展开侧栏后不应残留「刷新中...」，loading=%v texts=%v", ws.listLoading, tester.Texts())
	}
	assertPRSkeletonClean(t, tester)
}

func TestPullRequestsStaleCachedSnapshotTriggersSilentBackgroundRefresh(t *testing.T) {
	now := time.Now()
	rpc := newPRPageTestRPC()
	rpc.accounts = []prWSAccountView{
		{ID: "acct-1", Platform: "gitlab", BaseURL: "https://git.example.com", Username: "alice", Enabled: true, HasToken: true},
	}
	rpc.items = []pluginapi.DiffWorkspaceItem{
		{
			ID: "acct-1::acme/core#1", Title: "Cached Instant Item", Repo: "acme/core", Number: 1, State: "open",
			UpdatedAtUnix: now.Add(-2 * time.Hour).Unix(),
			Meta:          map[string]string{"accountId": "acct-1", "platform": "gitlab", "groups": "waiting_review"},
		},
	}
	// 后端回报 2 小时前的持久化快照时间戳：首屏应立即秒出缓存条目，同时触发一次静默 Refresh=true。
	rpc.fetchedAtUnix = now.Add(-2 * time.Hour).Unix()

	pal := theme.Compute(true, theme.AccentBlue, 0.5)
	pal.Reduced = true
	palSig := ui.NewSignal(pal)

	winID := "win-pr-swr-stale-refresh"
	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		BuildSidebar(rpc.view(winID, "pull-requests-sidebar", "pr-side-swr", map[string]any{"reducedMotion": true}, nil))
	}, 260, 720)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	prPageTestStepFrames(tt, 4)

	if !tt.HasText("Cached Instant Item") {
		t.Fatalf("应展示缓存快照条目，texts=%q", tt.Texts())
	}
	if rpc.listRefreshCalls != 1 {
		t.Fatalf("命中过期 KV 快照后应自动触发恰好 1 次静默后台刷新，actual=%d reqs=%+v", rpc.listRefreshCalls, rpc.listReqs)
	}
	if hasPRStatusNode(tt) {
		t.Fatal("已有缓存条目时静默刷新不得覆盖骨架屏")
	}
	prPageTestAssertCleanSignals(t, tt)
}
