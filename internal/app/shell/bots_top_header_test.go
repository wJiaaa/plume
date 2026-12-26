// bots_top_header_test.go 验证拍档与群聊页头并入主窗口 40px 顶行后的三端几何、正文增高、窄窗成员数收起、
// 空态隐藏以及对话/新对话/群/拍档逐帧切换零空白与零闪跳。
package shell

import (
	"fmt"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

func findTopRowText(h *harness, text string) (ui.Rect, bool) {
	for _, info := range h.tester.AccessAll() {
		if info.Name == text && info.Bounds.W > 0.5 && info.Bounds.H > 0.5 && info.Bounds.Y < kit.MainToolbarHeight-0.5 {
			return info.Bounds, true
		}
	}
	return ui.Rect{}, false
}

func seedBotsTwoGroups(t *testing.T, h *harness) (chatSID, groupAID, groupAName, groupBID, groupBName, botName string) {
	t.Helper()
	s1 := seedTestSession(t, h, "主对话基准标题", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "检查顶行对齐"}}, Timestamp: time.Now().UnixMilli() - 2000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "主对话与群聊标题左边距和字号应一致。"}}, StopReason: llm.StopDone, Timestamp: time.Now().UnixMilli() - 1000},
	})
	call, modelID := openBotsShell(t, h)
	newBot := func(name, avatar string) string {
		var res struct {
			Bot struct {
				ID string `json:"id"`
			} `json:"bot"`
		}
		call("bots.create", map[string]any{"name": name, "avatar": avatar, "model": modelID, "memoryOff": true}, &res)
		if res.Bot.ID == "" {
			t.Fatalf("建拍档 %s 失败", name)
		}
		return res.Bot.ID
	}
	fox, cat := newBot("小狐", "fox"), newBot("小猫", "cat")
	newGroup := func(name string) string {
		var res struct {
			Group struct {
				ID string `json:"id"`
			} `json:"group"`
		}
		call("bots.groups.create", map[string]any{
			"name":     name,
			"members":  []string{fox, cat},
			"owner":    fox,
			"projects": []map[string]any{{"dir": t.TempDir()}},
		}, &res)
		if res.Group.ID == "" {
			t.Fatalf("建群 %s 失败", name)
		}
		return res.Group.ID
	}
	groupAName = "顶行验收群甲"
	groupBName = "顶行验收群乙"
	groupAID = newGroup(groupAName)
	groupBID = newGroup(groupBName)
	return s1.ID, groupAID, groupAName, groupBID, groupBName, "小猫"
}

func TestBotsAndGroupTopHeaderAcrossPlatforms(t *testing.T) {
	m := locales.In("zh-Hans")
	for _, prof := range mainChromeProfiles {
		t.Run(prof.name, func(t *testing.T) {
			h := newHarness(t)
			h.app.platformOS = prof.goos
			h.app.Prefs.SetReduceMotion("on")
			h.tester.SetLocale("zh-Hans")
			h.tester.SetTitleBar(prof.bar)
			h.tester.Resize(1240, 760)
			h.app.HostRuntime.Upd = state.UpdateState{Status: state.UpdateAvailable, Version: "0.4.2"}
			h.app.BumpUpd()
			h.settle()

			chatSID, _, groupAName, _, _, botName := seedBotsTwoGroups(t, h)
			// 先量主对话标题的左边距与更新按钮前的环境按钮坐标作对照。
			h.app.SetSidebarOpen(true)
			h.app.LeavePluginRailPage()
			h.app.sessions.OpenSession(chatSID)
			h.applyUntil("加载主对话完成", func() bool {
				v := h.app.Views[chatSID]
				return v != nil && !v.Loading
			})
			h.settle()
			chatTitleRect, ok := findTopRowText(h, "主对话基准标题")
			if !ok {
				t.Fatalf("找不到主对话顶行标题")
			}
			chatEnvBtn, ok := h.tester.AccessByRole(ui.RoleButton, m.EnvToggleLabel())
			if !ok {
				t.Fatalf("找不到主对话环境按钮")
			}
			chatUpdBtn, ok := h.tester.Find("更新 v0.4.2")
			if !ok {
				t.Fatalf("找不到主对话更新胶囊")
			}
			chatEnvGap := chatUpdBtn.X - (chatEnvBtn.Bounds.X + chatEnvBtn.Bounds.W)

			// 切到拍档页，分别验证群聊与拍档私聊在侧栏开/收两种状态。
			h.app.actions.OpenRailPage(botsPageSurface)
			h.app.SetSidebarOpen(true)
			h.syncLayoutSignals()
			h.app.SidebarSignals().BumpSessions()
			h.app.SidebarSignals().BumpShortcuts()
			h.applyUntil("群和拍档出现在侧栏", func() bool {
				h.tester.Frame()
				return h.tester.HasText(groupAName) && h.tester.HasText(botName)
			})

			for _, sideOpen := range []bool{true, false} {
				// ── 群聊页 ──
				h.app.SetSidebarOpen(true)
				h.syncLayoutSignals()
				h.app.SidebarSignals().BumpSessions()
				h.app.SidebarSignals().BumpShortcuts()
				h.settle()
				if err := h.tester.Click(groupAName); err != nil {
					t.Fatalf("进入群聊页失败: %v", err)
				}
				h.applyUntil("群聊顶行出现齿轮与面板开关", func() bool {
					h.tester.Frame()
					_, okGear := h.tester.AccessByRole(ui.RoleButton, m.BotsTabConfig())
					_, okToggle := h.tester.AccessByRole(ui.RoleButton, m.PanelToggleOpen())
					return okGear && okToggle
				})
				h.app.SetSidebarOpen(sideOpen)
				h.setPanelOpen(false)
				h.syncLayoutSignals()
				h.app.SidebarSignals().BumpSessions()
				h.app.SidebarSignals().BumpShortcuts()
				h.app.Signals.Notify(kit.DomainOverlays)
				h.settle()

				ctx := fmt.Sprintf("%s/group/side=%v", prof.name, sideOpen)
				assertTopChromeInvariants(t, h, prof, 1240, ctx)

				gear, ok := h.tester.AccessByRole(ui.RoleButton, m.BotsTabConfig())
				if !ok || math.Abs(float64(gear.Bounds.W-28)) > 0.5 || math.Abs(float64(gear.Bounds.H-28)) > 0.5 {
					t.Fatalf("%s: 群聊顶行齿轮应为 28×28: ok=%v bounds=%+v", ctx, ok, gear.Bounds)
				}
				updRect, ok := h.tester.Find("更新 v0.4.2")
				if !ok {
					t.Fatalf("%s: 找不到更新按钮", ctx)
				}
				gearGap := updRect.X - (gear.Bounds.X + gear.Bounds.W)
				if gearGap < 7 || math.Abs(float64(gearGap-chatEnvGap)) > 1.5 {
					t.Fatalf("%s: 群聊齿轮到更新按钮间距应与主对话环境按钮一致: got=%.2f chatEnvGap=%.2f", ctx, gearGap, chatEnvGap)
				}
				membersRect, ok := findTopRowText(h, m.BotsGroupMembers(2))
				if !ok || membersRect.Y >= kit.MainToolbarHeight-0.5 {
					t.Fatalf("%s: 成员数应在 40px 顶行内: ok=%v rect=%+v", ctx, ok, membersRect)
				}
				if sideOpen {
					nameRect, ok := findTopRowText(h, groupAName)
					if !ok || nameRect.Y >= kit.MainToolbarHeight-0.5 {
						t.Fatalf("%s: 群名应在 40px 顶行内: ok=%v rect=%+v", ctx, ok, nameRect)
					}
					if math.Abs(float64(nameRect.Center().Y-membersRect.Center().Y)) > 1.5 {
						t.Fatalf("%s: 群名与成员数应同一行垂直居中: name=%+v members=%+v", ctx, nameRect, membersRect)
					}
					// 群聊头像(24) + gap(6) 紧接主对话左边距；名称起始 X 应在 titleX+30 左右。
					if math.Abs(float64((nameRect.X-30)-chatTitleRect.X)) > 2.5 {
						t.Fatalf("%s: 群聊顶行左起始点未对齐主对话标题: nameX=%.1f chatTitleX=%.1f", ctx, nameRect.X, chatTitleRect.X)
					}
					if math.Abs(float64(nameRect.H-chatTitleRect.H)) > 1.0 {
						t.Fatalf("%s: 群名行高/字号应与主对话标题一致: nameH=%.1f chatTitleH=%.1f", ctx, nameRect.H, chatTitleRect.H)
					}
				}
				// 校验群聊内容高度增加 52px（从卡片顶边 y=40 开始，不再有页内 52px 页头）。
				if !h.app.mainFrameHandle.Valid() {
					t.Fatalf("%s: main-frame 句柄无效", ctx)
				}
				frameB := h.app.mainFrameHandle.Bounds()
				if math.Abs(float64(frameB.Y-kit.MainToolbarHeight)) > 0.5 {
					t.Fatalf("%s: 主卡片顶边应为 40，实际 %.1f", ctx, frameB.Y)
				}
				if frameB.H < 760-kit.MainToolbarHeight-kit.CardInset-2 {
					t.Fatalf("%s: 主卡片高度不足: %+v", ctx, frameB)
				}
				// 点齿轮打开群配置弹窗再关掉。
				if err := h.tester.Click(m.BotsTabConfig()); err != nil {
					t.Fatalf("%s: 点击群齿轮失败: %v", ctx, err)
				}
				h.settle()
				if !h.tester.HasText(m.CommonDone()) || !h.tester.HasText(m.BotsGroupOwner()) {
					t.Fatalf("%s: 点击群齿轮应打开群配置弹窗", ctx)
				}
				if err := h.tester.Click(m.CommonDone()); err != nil {
					t.Fatalf("%s: 关闭群配置弹窗失败: %v", ctx, err)
				}
				h.settle()

				// ── 拍档私聊页 ──
				h.app.SetSidebarOpen(true)
				h.syncLayoutSignals()
				h.app.SidebarSignals().BumpSessions()
				h.app.SidebarSignals().BumpShortcuts()
				h.settle()
				if err := h.tester.Click(botName); err != nil {
					t.Fatalf("进入拍档私聊失败: %v", err)
				}
				h.applyUntil("拍档顶行出现齿轮", func() bool {
					h.tester.Frame()
					_, okGear := h.tester.AccessByRole(ui.RoleButton, m.BotsTabConfig())
					_, okToggle := h.tester.AccessByRole(ui.RoleButton, m.PanelToggleOpen())
					return okGear && !okToggle
				})
				h.app.SetSidebarOpen(sideOpen)
				h.syncLayoutSignals()
				h.app.SidebarSignals().BumpSessions()
				h.app.SidebarSignals().BumpShortcuts()
				h.app.Signals.Notify(kit.DomainOverlays)
				h.settle()

				bctx := fmt.Sprintf("%s/bot/side=%v", prof.name, sideOpen)
				assertTopChromeInvariants(t, h, prof, 1240, bctx)
				var bGear, bAvatar ui.AccessInfo
				var hasGear, hasAvatar bool
				for _, info := range h.tester.AccessAll() {
					if info.Role == ui.RoleButton && info.Bounds.Y < kit.MainToolbarHeight-0.5 {
						if info.Name == m.BotsTabConfig() && math.Abs(float64(info.Bounds.W-28)) <= 0.5 && math.Abs(float64(info.Bounds.H-28)) <= 0.5 {
							bGear, hasGear = info, true
						} else if info.Name == strings.TrimSpace(botName+" "+m.BotsTabConfig()) && math.Abs(float64(info.Bounds.W-24)) <= 0.5 && math.Abs(float64(info.Bounds.H-24)) <= 0.5 {
							bAvatar, hasAvatar = info, true
						}
					}
				}
				if !hasGear {
					t.Fatalf("%s: 拍档顶行应存在 28×28 配置齿轮，all=%+v", bctx, h.tester.AccessAll())
				}
				if !hasAvatar {
					t.Fatalf("%s: 拍档顶行应存在 24×24 可点击头像", bctx)
				}
				h.tester.ClickAt(bGear.Bounds.Center())
				h.settle()
				if !h.tester.HasText(m.CommonDone()) || !h.tester.HasText(m.BotsDeleteAgent()) {
					t.Fatalf("%s: 点击拍档齿轮应打开拍档配置弹窗", bctx)
				}
				if err := h.tester.Click(m.CommonDone()); err != nil {
					t.Fatalf("%s: 关闭拍档配置弹窗失败: %v", bctx, err)
				}
				h.settle()
				// 点拍档头像同样能打开配置弹窗。
				if sideOpen {
					h.tester.ClickAt(bAvatar.Bounds.Center())
					h.settle()
					if !h.tester.HasText(m.CommonDone()) || !h.tester.HasText(m.BotsDeleteAgent()) {
						t.Fatalf("%s: 点击拍档头像应打开拍档配置弹窗", bctx)
					}
					if err := h.tester.Click(m.CommonDone()); err != nil {
						t.Fatalf("%s: 关闭拍档配置弹窗失败: %v", bctx, err)
					}
					h.settle()
				}
			}
		})
	}
}

func TestBotsGroupNarrowHeaderHidesMembersAndKeepsGear(t *testing.T) {
	m := locales.In("zh-Hans")
	h := newHarness(t)
	h.app.platformOS = "windows"
	h.app.Prefs.SetReduceMotion("on")
	h.tester.SetLocale("zh-Hans")
	h.tester.SetTitleBar(ui.TitleBar{})
	h.tester.Resize(1240, 760)
	h.settle()

	_, _, groupAName, _, _, _ := seedBotsTwoGroups(t, h)
	h.app.actions.OpenRailPage(botsPageSurface)
	h.app.SetSidebarOpen(true)
	h.syncLayoutSignals()
	h.app.SidebarSignals().BumpSessions()
	h.app.SidebarSignals().BumpShortcuts()
	h.applyUntil("群出现", func() bool {
		h.tester.Frame()
		return h.tester.HasText(groupAName)
	})
	if err := h.tester.Click(groupAName); err != nil {
		t.Fatal(err)
	}
	h.applyUntil("群顶行就绪", func() bool {
		h.tester.Frame()
		_, ok := h.tester.AccessByRole(ui.RoleButton, m.BotsTabConfig())
		return ok
	})
	// 缩窄到 760 宽、侧栏打开、面板打开并带更新按钮，使页头行宽低于 190px 触发成员数收起且齿轮仍完整可见。
	h.app.HostRuntime.Upd = state.UpdateState{Status: state.UpdateAvailable, Version: "0.4.2"}
	h.app.BumpUpd()
	h.app.SetSidebarOpen(true)
	h.setPanelOpen(true)
	h.tester.Resize(760, 760)
	h.syncLayoutSignals()
	h.app.SidebarSignals().BumpSessions()
	h.app.SidebarSignals().BumpShortcuts()
	h.app.Signals.Notify(kit.DomainOverlays)
	h.settle()
	assertTopChromeInvariants(t, h, mainChromeProfiles[2], 760, "windows/group/narrow-760")
	if _, hasMembers := findTopRowText(h, m.BotsGroupMembers(2)); hasMembers {
		t.Fatalf("极窄顶行下群成员数应先收起")
	}
	gear, ok := h.tester.AccessByRole(ui.RoleButton, m.BotsTabConfig())
	if !ok || math.Abs(float64(gear.Bounds.W-28)) > 0.5 || math.Abs(float64(gear.Bounds.H-28)) > 0.5 {
		t.Fatalf("窄窗下群齿轮应保持 28×28 完整可见: ok=%v bounds=%+v", ok, gear.Bounds)
	}
}

func TestBotsSwitchFrameByFrameNoBlankOrTitleMismatch(t *testing.T) {
	m := locales.In("zh-Hans")
	h := newHarness(t)
	h.app.platformOS = "darwin"
	h.app.Prefs.SetReduceMotion("on")
	h.tester.SetLocale("zh-Hans")
	h.tester.SetTitleBar(mainChromeProfiles[0].bar)
	h.tester.Resize(1240, 760)
	h.app.HostRuntime.Upd = state.UpdateState{Status: state.UpdateAvailable, Version: "0.4.2"}
	h.app.BumpUpd()
	h.settle()

	chatSID, _, groupAName, _, groupBName, botName := seedBotsTwoGroups(t, h)
	// 先访问群 A，使视图缓存与宿主声明就绪。
	h.app.actions.OpenRailPage(botsPageSurface)
	h.app.SetSidebarOpen(true)
	h.syncLayoutSignals()
	h.app.SidebarSignals().BumpSessions()
	h.app.SidebarSignals().BumpShortcuts()
	h.applyUntil("群 A 与群 B 出现", func() bool {
		h.tester.Frame()
		return h.tester.HasText(groupAName) && h.tester.HasText(groupBName)
	})
	if err := h.tester.Click(groupAName); err != nil {
		t.Fatal(err)
	}
	h.applyUntil("群 A 就绪", func() bool {
		h.tester.Frame()
		_, ok := h.tester.AccessByRole(ui.RoleButton, m.PanelToggleOpen())
		return ok && h.tester.HasText(m.BotsGroupPlaceholder(groupAName))
	})
	h.setPanelOpen(false)
	h.settle()
	wantUpd, ok := h.tester.Find("更新 v0.4.2")
	if !ok {
		t.Fatal("群 A 终态找不到更新按钮")
	}

	assertFirstFrameReady := func(label string) {
		t.Helper()
		for frame := 0; frame < 4; frame++ {
			if frame > 0 {
				h.tester.Advance(16 * time.Millisecond)
			}
			h.tester.Frame()
			toggle, ok := h.tester.AccessByRole(ui.RoleButton, m.PanelToggleOpen())
			if !ok || toggle.Bounds.W <= 0.5 {
				t.Fatalf("%s 第 %d 帧: 右上角面板开关消失", label, frame)
			}
			upd, ok := h.tester.Find("更新 v0.4.2")
			if !ok || math.Abs(float64(upd.X-wantUpd.X)) > 0.5 {
				t.Fatalf("%s 第 %d 帧: 更新按钮位置跳动: got=%+v wantX=%.2f", label, frame, upd, wantUpd.X)
			}
			hdrName, ok := findTopRowText(h, groupAName)
			if !ok || hdrName.Y >= kit.MainToolbarHeight-0.5 {
				t.Fatalf("%s 第 %d 帧: 顶行缺少群 A 标题: ok=%v rect=%+v", label, frame, ok, hdrName)
			}
			if !h.tester.HasText(m.BotsGroupPlaceholder(groupAName)) {
				t.Fatalf("%s 第 %d 帧: 群 A 正文输入框为空白/未就绪", label, frame)
			}
		}
	}

	// 1. 从「对话」切回「群聊」：第 0/1 帧就位。
	h.app.LeavePluginRailPage()
	h.app.sessions.OpenSession(chatSID)
	h.applyUntil("回到对话", func() bool {
		v := h.app.Views[chatSID]
		return v != nil && !v.Loading
	})
	h.settle()
	h.app.actions.OpenRailPage(botsPageSurface)
	assertFirstFrameReady("对话→群聊")

	// 2. 从「新对话」切回「群聊」：第 0/1 帧就位。
	h.app.LeavePluginRailPage()
	h.app.sessions.OpenSession("")
	h.settle()
	h.app.actions.OpenRailPage(botsPageSurface)
	assertFirstFrameReady("新对话→群聊")

	// 3. 群 A → 群 B 逐帧切换：任何一帧顶行标题与正文占位必须成对匹配，不出现空标题或错配。
	if err := h.tester.Click(groupBName); err != nil {
		t.Fatalf("点击群 B 失败: %v", err)
	}
	for frame := 0; frame < 6; frame++ {
		if frame > 0 {
			h.tester.Advance(16 * time.Millisecond)
		}
		h.tester.Frame()
		_, topA := findTopRowText(h, groupAName)
		_, topB := findTopRowText(h, groupBName)
		bodyA := h.tester.HasText(m.BotsGroupPlaceholder(groupAName))
		bodyB := h.tester.HasText(m.BotsGroupPlaceholder(groupBName))
		if topA == topB {
			t.Fatalf("群A→群B 第 %d 帧: 顶行标题异常 topA=%v topB=%v", frame, topA, topB)
		}
		if (topA && bodyB) || (topB && bodyA) {
			t.Fatalf("群A→群B 第 %d 帧: 旧标题配新内容 topA=%v topB=%v bodyA=%v bodyB=%v", frame, topA, topB, bodyA, bodyB)
		}
	}

	// 4. 群 B → 拍档私聊 逐帧切换：任何一帧不出现空标题或群标题配私聊占位。
	if err := h.tester.Click(botName); err != nil {
		t.Fatalf("点击拍档失败: %v", err)
	}
	for frame := 0; frame < 6; frame++ {
		if frame > 0 {
			h.tester.Advance(16 * time.Millisecond)
		}
		h.tester.Frame()
		_, topBot := findTopRowText(h, botName)
		_, topGroup := findTopRowText(h, groupBName)
		bodyGroup := h.tester.HasText(m.BotsGroupPlaceholder(groupBName))
		bodyBot := h.tester.HasText(m.BotsChatPlaceholder(botName))
		if topBot == topGroup {
			t.Fatalf("群B→拍档 第 %d 帧: 顶行标题异常 topBot=%v topGroup=%v", frame, topBot, topGroup)
		}
		if (topGroup && bodyBot) || (topBot && bodyGroup) {
			t.Fatalf("群B→拍档 第 %d 帧: 标题与正文错配 topBot=%v topGroup=%v bodyBot=%v bodyGroup=%v", frame, topBot, topGroup, bodyBot, bodyGroup)
		}
	}
}

func TestDumpChrome2MainScreenshots(t *testing.T) {
	dir := strings.TrimSpace(os.Getenv("PLUME_DUMP_CHROME2_SHOTS"))
	if dir == "" {
		t.Skip("未设置 PLUME_DUMP_CHROME2_SHOTS，跳过截图导出")
	}
	m := locales.In("zh-Hans")
	targetProfiles := []chromeTestProfile{
		mainChromeProfiles[0], // mac
		mainChromeProfiles[2], // windows
		mainChromeProfiles[3], // linux-right
	}
	for _, prof := range targetProfiles {
		h := newHarness(t)
		h.app.platformOS = prof.goos
		h.app.Prefs.SetReduceMotion("on")
		h.tester.SetLocale("zh-Hans")
		h.tester.SetTitleBar(prof.bar)
		h.tester.Resize(1240, 760)
		h.tester.SetDark(false)
		h.app.HostRuntime.Upd = state.UpdateState{Status: state.UpdateAvailable, Version: "0.4.2"}
		h.app.BumpUpd()
		h.settle()

		chatSID, _, groupAName, _, _, botName := seedBotsTwoGroups(t, h)
		if prof.name == "mac" {
			h.app.LeavePluginRailPage()
			h.app.sessions.OpenSession(chatSID)
			h.applyUntil("主对话加载完成", func() bool {
				v := h.app.Views[chatSID]
				return v != nil && !v.Loading
			})
			h.app.SetSidebarOpen(true)
			h.setPanelOpen(false)
			h.tester.MoveTo(ui.Point{X: 600, Y: 300})
			h.syncLayoutSignals()
			h.app.SidebarSignals().BumpSessions()
			h.app.SidebarSignals().BumpShortcuts()
			h.app.Signals.Notify(kit.DomainOverlays)
			h.settle()
			saveChromeShot(t, h, dir, "mac_chat_compare")
		}

		// 切到拍档页，先拍群聊再拍拍档私聊。
		h.app.actions.OpenRailPage(botsPageSurface)
		h.app.SetSidebarOpen(true)
		h.syncLayoutSignals()
		h.app.SidebarSignals().BumpSessions()
		h.app.SidebarSignals().BumpShortcuts()
		h.applyUntil("群与拍档出现在侧栏", func() bool {
			h.tester.Frame()
			return h.tester.HasText(groupAName) && h.tester.HasText(botName)
		})
		if err := h.tester.Click(groupAName); err != nil {
			t.Fatalf("%s 进入群聊失败: %v", prof.name, err)
		}
		h.applyUntil("群聊页就绪", func() bool {
			h.tester.Frame()
			_, ok := h.tester.AccessByRole(ui.RoleButton, m.PanelToggleOpen())
			return ok
		})
		h.app.SetSidebarOpen(true)
		h.setPanelOpen(false)
		h.tester.MoveTo(ui.Point{X: 600, Y: 300})
		h.syncLayoutSignals()
		h.app.SidebarSignals().BumpSessions()
		h.app.SidebarSignals().BumpShortcuts()
		h.app.Signals.Notify(kit.DomainOverlays)
		h.settle()
		saveChromeShot(t, h, dir, prof.name+"_group")

		if prof.name == "mac" {
			h.app.SetSidebarOpen(false)
			h.setPanelOpen(true)
			h.tester.MoveTo(ui.Point{X: 600, Y: 300})
			h.syncLayoutSignals()
			h.app.SidebarSignals().BumpSessions()
			h.app.SidebarSignals().BumpShortcuts()
			h.app.Signals.Notify(kit.DomainOverlays)
			h.settle()
			saveChromeShot(t, h, dir, "mac_group_side_closed_panel_open")
			h.app.SetSidebarOpen(true)
			h.setPanelOpen(false)
			h.syncLayoutSignals()
			h.app.SidebarSignals().BumpSessions()
			h.app.SidebarSignals().BumpShortcuts()
			h.app.Signals.Notify(kit.DomainOverlays)
			h.settle()
		}

		if prof.name == "windows" {
			h.tester.SetDark(true)
			h.tester.MoveTo(ui.Point{X: 600, Y: 300})
			h.syncLayoutSignals()
			h.app.SidebarSignals().BumpSessions()
			h.app.SidebarSignals().BumpShortcuts()
			h.app.Signals.Notify(kit.DomainOverlays)
			h.settle()
			saveChromeShot(t, h, dir, "windows_group_dark")
			h.tester.SetDark(false)
			h.settle()
		}

		if err := h.tester.Click(botName); err != nil {
			t.Fatalf("%s 进入拍档失败: %v", prof.name, err)
		}
		h.applyUntil("拍档页就绪", func() bool {
			h.tester.Frame()
			_, okGear := h.tester.AccessByRole(ui.RoleButton, m.BotsTabConfig())
			_, okToggle := h.tester.AccessByRole(ui.RoleButton, m.PanelToggleOpen())
			return okGear && !okToggle
		})
		h.app.SetSidebarOpen(true)
		h.tester.MoveTo(ui.Point{X: 600, Y: 300})
		h.syncLayoutSignals()
		h.app.SidebarSignals().BumpSessions()
		h.app.SidebarSignals().BumpShortcuts()
		h.app.Signals.Notify(kit.DomainOverlays)
		h.settle()
		saveChromeShot(t, h, dir, prof.name+"_bot")
	}
}
