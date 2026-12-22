// group_shots_test.go 在设置 PLUME_DUMP_BOTS_GROUP_SHOTS 时，把群聊页（消息流、待发附件、输入框）按浅色与深色各存一张图，供人工目检。
// 这里的宿主是测试替身：正文不经主对话渲染，只看页面布局与输入框；不设环境变量时跳过。
package bots

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

func TestDumpGroupPageShots(t *testing.T) {
	dir := strings.TrimSpace(os.Getenv("PLUME_DUMP_BOTS_GROUP_SHOTS"))
	if dir == "" {
		t.Skip("未设置 PLUME_DUMP_BOTS_GROUP_SHOTS")
	}
	m := locales.In("zh-Hans")
	for _, mode := range []string{"light", "dark"} {
		bridge, host := newFakeBridge(twoBots()...), newFakeHost()
		gf := newGroupFake(seedGroup("g000000000001", "攻关小组", "b000000000001", "b000000000002"))
		at := testNow.Add(-10 * time.Minute).UnixMilli()
		gf.msgs["g000000000001"] = []groupMessage{
			{Seq: 1, Author: authorUser, Text: "@小狐 帮我看下登录页的报错", At: at, Attachments: []string{"/tmp/shots/报错截图.png"}},
			{Seq: 2, Author: "b000000000001", Text: "看了，原因是 **token 过期** 后没有刷新：\n\n- 先补刷新逻辑\n- 再加重试\n\n```go\nif expired(tok) {\n\ttok = refresh(tok)\n}\n```\n\n@小猫 你来补一下测试", At: at + 1000, Round: 1, ReplyTo: 1, By: authorUser},
			{Seq: 3, Author: "b000000000002", Text: "好的，测试已补上。", At: at + 2000, Round: 1, ReplyTo: 2, By: "b000000000001"},
		}
		bridge.groups = gf
		host.picks = []string{"/tmp/shots/需求.md"}
		e := newBotsEnv(t, bridge, host)
		if mode == "dark" {
			e.tt.SetDark(true)
		}
		e.click("攻关小组")
		e.clickAccess(ui.RoleButton, m.AppAttachDialogTitle())
		e.settle()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(filepath.Join(dir, "bots-group-"+mode+".png"))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, e.tt.Image()); err != nil {
			t.Fatal(err)
		}
		_ = f.Close()
	}
}

// TestDumpA1ConsecutiveAndHoverShots 补拍 A1「同一位拍档连着说」合并头部与悬停旧回复/用户消息操作行淡入截图（浅深色各一套）。
func TestDumpA1ConsecutiveAndHoverShots(t *testing.T) {
	dir := strings.TrimSpace(os.Getenv("PLUME_DUMP_BOTS_GROUP_SHOTS"))
	if dir == "" {
		t.Skip("未设置 PLUME_DUMP_BOTS_GROUP_SHOTS")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	const gid = "g000000000001"
	prevNow := nowFunc
	nowFunc = func() time.Time { return testNow }
	t.Cleanup(func() { nowFunc = prevNow })

	save := func(name string, tt *ui.Tester) {
		t.Helper()
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, tt.Image()); err != nil {
			_ = f.Close()
			t.Fatal(err)
		}
		_ = f.Close()
	}

	for _, mode := range []string{"light", "dark"} {
		bridge, host := newFakeBridge(twoBots()...), newFakeHost()
		gf := newGroupFake(seedGroup(gid, "攻关小组", "b000000000001", "b000000000002"))
		at := testNow.Add(-10 * time.Minute).UnixMilli()
		gf.msgs[gid] = []groupMessage{
			{Seq: 1, Author: authorUser, Text: "@小狐 帮忙梳理一下今天的三个待办", At: at},
			{Seq: 2, Author: "b000000000001", Text: "第一条：看了日志，登录接口偶发 401 是令牌刷新竞态。", At: at + 1000, Round: 1, ReplyTo: 1, By: authorUser, StartedAt: at},
			{Seq: 3, Author: "b000000000001", Text: "第二条：滚动到底部时，输入框上方净距已对齐 34px。", At: at + 2000, Round: 1, ReplyTo: 1, By: authorUser, StartedAt: at + 1000},
			{Seq: 4, Author: "b000000000001", Text: "第三条：提问卡选中对勾缩放淡入和键帽按压待验证后收尾。", At: at + 3000, Round: 1, ReplyTo: 1, By: authorUser, StartedAt: at + 2000},
			{Seq: 5, Author: "b000000000002", Text: "收到，我来补对应的回归测试。", At: at + 4000, Round: 1, ReplyTo: 4, By: "b000000000001", StartedAt: at + 3000},
			{Seq: 6, Author: authorUser, Text: "辛苦，搞完叫我。", At: at + 5000},
			{Seq: 7, Author: "b000000000001", Text: "没问题，测试全绿就通知你。", At: at + 6000, Round: 2, ReplyTo: 6, By: authorUser, StartedAt: at + 5000},
		}
		gf.rounds[gid] = []replyRound{
			{Seq: 1, Goal: "@小狐 帮忙梳理一下今天的三个待办", At: at, Jobs: []replyJob{
				{ID: 1, Round: 1, BotID: "b000000000001", SessionID: "gs-b1", By: authorUser, State: jobDone, StartedAt: at, EndedAt: at + 1000, ReplySeq: 2},
				{ID: 2, Round: 1, BotID: "b000000000001", SessionID: "gs-b1", By: authorUser, State: jobDone, StartedAt: at + 1000, EndedAt: at + 2000, ReplySeq: 3},
				{ID: 3, Round: 1, BotID: "b000000000001", SessionID: "gs-b1", By: authorUser, State: jobDone, StartedAt: at + 2000, EndedAt: at + 3000, ReplySeq: 4},
				{ID: 4, Round: 1, BotID: "b000000000002", SessionID: "gs-b2", By: "b000000000001", State: jobDone, StartedAt: at + 3000, EndedAt: at + 4000, ReplySeq: 5},
			}},
			{Seq: 2, Goal: "辛苦，搞完叫我。", At: at + 5000, Jobs: []replyJob{
				{ID: 5, Round: 2, BotID: "b000000000001", SessionID: "gs-b1", By: authorUser, State: jobDone, StartedAt: at + 5000, EndedAt: at + 6000, ReplySeq: 7},
			}},
		}
		bridge.groups = gf
		e := &botsEnv{t: t, bridge: bridge, host: host, shown: ui.NewSignal(true), dark: ui.NewSignal(mode == "dark")}
		cache := pluginsurface.NewMemoryViewCache()
		sideView := e.view("bots-sidebar", "ext:plume.bots:bots-sidebar", cache)
		pageView := e.view("bots", "ext:plume.bots:bots", cache)
		native := host.native()
		native.Markdown = func(spec pluginsurface.MarkdownSpec) {
			txt := spec.Text
			if spec.Stream != nil {
				txt = spec.Stream()
			}
			ui.Text(txt).Key(spec.Key).Style(s.FontSize(theme.FontBody), s.LineHeight(1.5), s.TextColor(theme.ColorOf(theme.Reader(), func(cur theme.Palette) s.Color { return cur.Ink })))
		}
		e.tt = ui.NewTester(func() {
			// 使用正常动效（Reduced: false）验证悬停操作行 120ms 淡入后的真实显示态。
			theme.Bind(theme.NewResolver(func() theme.Target {
				return theme.Target{Dark: e.dark.Get(), Accent: theme.AccentBlue, Contrast: 0.6, Reduced: false}
			}))
			ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				ui.Column().Style(s.Width(260), s.Height(s.Fill), s.NoShrink(true)).Children(func() {
					BuildSidebar(sideView, native)
				})
				ui.Column().Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0)).Children(func() {
					BuildPage(pageView, native)
				})
			})
		}, 1100, 760)
		e.tt.SetLocale("zh-Hans")
		if mode == "dark" {
			e.tt.SetDark(true)
		}
		t.Cleanup(e.tt.Close)
		e.settle()
		e.click("攻关小组")
		e.tt.Advance(300 * time.Millisecond)
		e.tt.Frame()
		save("a1-consecutive-"+mode+".png", e.tt)

		// 悬停旧回复（第 3 条，即小狐连续回复中的中间一条），推进 240ms 让操作行完全淡入。
		if err := e.tt.Hover("第二条：滚动到底部时，输入框上方净距已对齐 34px。"); err != nil {
			t.Fatalf("悬停旧回复失败：%v", err)
		}
		e.tt.Advance(240 * time.Millisecond)
		e.tt.Frame()
		save("a1-hover-old-reply-"+mode+".png", e.tt)

		// 悬停你的消息（第 6 条），推进 240ms 让时间和复制按钮完全淡入。
		if err := e.tt.Hover("辛苦，搞完叫我。"); err != nil {
			t.Fatalf("悬停你的消息失败：%v", err)
		}
		e.tt.Advance(240 * time.Millisecond)
		e.tt.Frame()
		save("a1-hover-user-msg-"+mode+".png", e.tt)
	}
}

// TestDumpEditAgainShots 补拍 batch5「重新编辑」关键帧：浅/深色悬停自己消息操作行、点击放回输入框态、减少动效悬停首帧。
func TestDumpEditAgainShots(t *testing.T) {
	dir := strings.TrimSpace(os.Getenv("PLUME_DUMP_BOTS_GROUP_SHOTS"))
	if dir == "" {
		t.Skip("未设置 PLUME_DUMP_BOTS_GROUP_SHOTS")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	const gid = "g000000000001"
	m := locales.In("zh-Hans")
	prevNow := nowFunc
	nowFunc = func() time.Time { return testNow }
	t.Cleanup(func() { nowFunc = prevNow })

	save := func(name string, tt *ui.Tester) {
		t.Helper()
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, tt.Image()); err != nil {
			_ = f.Close()
			t.Fatal(err)
		}
		_ = f.Close()
	}

	buildEnv := func(dark, reduced bool) *botsEnv {
		bridge, host := newFakeBridge(twoBots()...), newFakeHost()
		gf := newGroupFake(seedGroup(gid, "攻关小组", "b000000000001", "b000000000002"))
		at := testNow.Add(-8 * time.Minute).UnixMilli()
		gf.msgs[gid] = []groupMessage{
			{Seq: 1, Author: authorUser, Text: "@小狐 帮我排查登录接口的 401 报错", Attachments: []string{"/tmp/shots/报错截图.png"}, At: at},
			{Seq: 2, Author: "b000000000001", Text: "看了日志，是令牌刷新存在竞态条件，已定位到 auth.go。", At: at + 1000, Round: 1, ReplyTo: 1, By: authorUser, StartedAt: at},
			{Seq: 3, Author: authorUser, Text: "辛苦，补完回归测试叫我。", At: at + 2000},
			{Seq: 4, Author: "b000000000001", Text: "好的，测试全部通过后第一时间告诉你。", At: at + 3000, Round: 2, ReplyTo: 3, By: authorUser, StartedAt: at + 2000},
		}
		gf.rounds[gid] = []replyRound{
			{Seq: 1, Goal: "@小狐 帮我排查登录接口的 401 报错", At: at, Jobs: []replyJob{
				{ID: 1, Round: 1, BotID: "b000000000001", SessionID: "gs-b1", By: authorUser, State: jobDone, StartedAt: at, EndedAt: at + 1000, ReplySeq: 2},
			}},
			{Seq: 2, Goal: "辛苦，补完回归测试叫我。", At: at + 2000, Jobs: []replyJob{
				{ID: 2, Round: 2, BotID: "b000000000001", SessionID: "gs-b1", By: authorUser, State: jobDone, StartedAt: at + 2000, EndedAt: at + 3000, ReplySeq: 4},
			}},
		}
		bridge.groups = gf
		e := &botsEnv{t: t, bridge: bridge, host: host, shown: ui.NewSignal(true), dark: ui.NewSignal(dark)}
		cache := pluginsurface.NewMemoryViewCache()
		sideView := e.view("bots-sidebar", "ext:plume.bots:bots-sidebar", cache)
		pageView := e.view("bots", "ext:plume.bots:bots", cache)
		native := host.native()
		native.Markdown = func(spec pluginsurface.MarkdownSpec) {
			txt := spec.Text
			if spec.Stream != nil {
				txt = spec.Stream()
			}
			ui.Text(txt).Key(spec.Key).Style(s.FontSize(theme.FontBody), s.LineHeight(1.5), s.TextColor(theme.ColorOf(theme.Reader(), func(cur theme.Palette) s.Color { return cur.Ink })))
		}
		e.tt = ui.NewTester(func() {
			theme.Bind(theme.NewResolver(func() theme.Target {
				return theme.Target{Dark: e.dark.Get(), Accent: theme.AccentBlue, Contrast: 0.6, Reduced: reduced}
			}))
			ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				ui.Column().Style(s.Width(260), s.Height(s.Fill), s.NoShrink(true)).Children(func() {
					BuildSidebar(sideView, native)
				})
				ui.Column().Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0)).Children(func() {
					BuildPage(pageView, native)
				})
			})
		}, 1100, 760)
		e.tt.SetLocale("zh-Hans")
		if dark {
			e.tt.SetDark(true)
		}
		e.settle()
		e.click("攻关小组")
		e.tt.Advance(300 * time.Millisecond)
		e.tt.Frame()
		return e
	}

	for _, mode := range []string{"light", "dark"} {
		t.Run("hover-"+mode, func(t *testing.T) {
			e := buildEnv(mode == "dark", false)
			defer e.tt.Close()
			firstTarget, ok := e.tt.Find("@小狐 帮我排查登录接口的 401 报错")
			if !ok {
				t.Fatalf("找不到第一条用户消息")
			}
			e.tt.MoveTo(firstTarget.Center())
			e.tt.Advance(240 * time.Millisecond)
			e.tt.Frame()
			save("edit-again-hover-"+mode+".png", e.tt)

			if mode == "light" {
				lastTarget, ok := e.tt.Find("辛苦，补完回归测试叫我。")
				if !ok {
					t.Fatalf("找不到最后一条用户消息")
				}
				e.tt.MoveTo(lastTarget.Center())
				e.tt.Advance(240 * time.Millisecond)
				e.tt.Frame()
				var editBtn ui.AccessInfo
				for _, info := range e.tt.AccessAll() {
					if info.Role == ui.RoleButton && info.Name == m.BotsEditAgain() && info.Bounds.Y > lastTarget.Y {
						editBtn = info
						break
					}
				}
				if editBtn.Bounds.W == 0 {
					t.Fatal("找不到最后一条用户消息的「重新编辑」按钮")
				}
				e.tt.ClickAt(editBtn.Bounds.Center())
				e.tt.Advance(120 * time.Millisecond)
				e.tt.Frame()
				save("edit-again-restored-light.png", e.tt)
			}
		})
	}

	t.Run("hover-reduced", func(t *testing.T) {
		eReduced := buildEnv(false, true)
		defer eReduced.tt.Close()
		target, ok := eReduced.tt.Find("@小狐 帮我排查登录接口的 401 报错")
		if !ok {
			t.Fatalf("找不到减少动效待悬停的用户消息")
		}
		eReduced.tt.MoveTo(target.Center())
		eReduced.tt.Frame()
		save("edit-again-hover-reduced-first-frame-light.png", eReduced.tt)
	})
}
