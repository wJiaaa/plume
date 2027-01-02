// about_release_notes_test.go 无头验证关于页更新日志常驻展示、存储页与确认弹窗交互及 MyGo 1.0 信号干净度。
package storage

import (
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateoverlay "plume/internal/app/state/interaction/overlay"
	stateupd "plume/internal/app/state/interaction/update"
	"plume/internal/app/state/prefs"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/infra/platform/ota"
	"plume/internal/ui/tokens/theme"
)

func assertCleanSignals(t *testing.T, tester *ui.Tester) {
	t.Helper()
	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("存在未追踪信号读取 Untracked=%v", u)
	}
	if w := tester.OwnedWrites(); len(w) > 0 {
		t.Fatalf("存在反应体内写信号 OwnedWrites=%v", w)
	}
	if se := tester.StaticEffects(); len(se) > 0 {
		t.Fatalf("存在无依赖静态 Effect StaticEffects=%v", se)
	}
}

func TestAboutPageAlwaysDisplaysLocalizedCurrentVersionNotes(t *testing.T) {
	a := &state.App{
		DataDir: t.TempDir(),
		Prefs:   prefs.NewStore(prefs.DefaultPreferences()),
	}
	a.HostRuntime.Upd.Status = stateupd.UpdateIdle // 无待安装新版本时也必须常驻展示当前版本更新日志
	host := &Host{Deps: Deps{
		AppVersionString:    func() string { return "0.1.0" },
		UpdateProgressRatio: func() float32 { return 0 },
		CheckForUpdates:     func(bool) {},
	}}

	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true

	// 1. 默认中文环境应展示当前版本中文更新日志，不混入英文段。
	zhTester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.ScrollView().Key("about-zh-scroll").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(16)).Children(func() {
				BuildAboutPage(a, host)
			})
		})
	}, 920, 1400)
	zhTester.Frame()
	zhText := strings.Join(zhTester.Texts(), "\n")
	if !strings.Contains(zhText, "当前版本更新日志（v0.1.0）") || !strings.Contains(zhText, "浅色与深色主题独立配色") {
		t.Fatalf("中文关于页底部应常驻展示当前版本中文更新日志：%s", zhText)
	}
	if strings.Contains(zhText, "Native Go/MyGo desktop UI") {
		t.Fatalf("中文关于页不应混入英文更新日志：%s", zhText)
	}
	assertCleanSignals(t, zhTester)

	// 2. 验证英文切分纯函数返回英文段且不混入中文，同时核验 v0.2.0 双语更新日志。
	enNotes := ota.CurrentVersionReleaseNotes("0.1.0", "en")
	if !strings.Contains(enNotes, "Native Go/MyGo desktop UI") || strings.Contains(enNotes, "浅色与深色主题独立配色") {
		t.Fatalf("英文当前版本更新日志切分异常：%q", enNotes)
	}
	zh020 := ota.CurrentVersionReleaseNotes("0.2.0", "zh-Hans")
	en020 := ota.CurrentVersionReleaseNotes("0.2.0", "en")
	if !strings.Contains(zh020, "Arc UI") || strings.Contains(zh020, "Redesigned Marketplace") || !strings.Contains(en020, "Redesigned Marketplace") || strings.Contains(en020, "全链路原生骨架屏") {
		t.Fatalf("v0.2.0 关于页双语更新日志切分异常：zh=%q en=%q", zh020, en020)
	}
	zh030 := ota.CurrentVersionReleaseNotes("0.3.0", "zh-Hans")
	en030 := ota.CurrentVersionReleaseNotes("0.3.0", "en")
	if !strings.Contains(zh030, "交互动效") || strings.Contains(zh030, "Interaction Motion") || !strings.Contains(en030, "Interaction Motion") || strings.Contains(en030, "全站滑块丝滑重构") {
		t.Fatalf("v0.3.0 关于页双语更新日志切分异常：zh=%q en=%q", zh030, en030)
	}
	zh031 := ota.CurrentVersionReleaseNotes("0.3.1", "zh-Hans")
	en031 := ota.CurrentVersionReleaseNotes("0.3.1", "en")
	if !strings.Contains(zh031, "增量更新") || strings.Contains(zh031, "delta OTA") || !strings.Contains(en031, "delta OTA") || strings.Contains(en031, "自激震荡") {
		t.Fatalf("v0.3.1 关于页双语更新日志切分异常：zh=%q en=%q", zh031, en031)
	}
	zh034 := ota.CurrentVersionReleaseNotes("0.3.4", "zh-Hans")
	en034 := ota.CurrentVersionReleaseNotes("0.3.4", "en")
	if !strings.Contains(zh034, "单轨受控启动") || strings.Contains(zh034, "Unified controlled launch") || !strings.Contains(en034, "Unified controlled launch") || strings.Contains(en034, "全宽代码块顶栏") {
		t.Fatalf("v0.3.4 关于页双语更新日志切分异常：zh=%q en=%q", zh034, en034)
	}
	zh036 := ota.CurrentVersionReleaseNotes("0.3.6", "zh-Hans")
	en036 := ota.CurrentVersionReleaseNotes("0.3.6", "en")
	if !strings.Contains(zh036, "阅读排版") || strings.Contains(zh036, "Reading & Typography") || !strings.Contains(en036, "Reading & Typography") || strings.Contains(en036, "防误触") {
		t.Fatalf("v0.3.6 关于页双语更新日志切分异常：zh=%q en=%q", zh036, en036)
	}
	zh037 := ota.CurrentVersionReleaseNotes("0.3.7", "zh-Hans")
	en037 := ota.CurrentVersionReleaseNotes("0.3.7", "en")
	if !strings.Contains(zh037, "Word / PPT") || strings.Contains(zh037, "Word & PPT") || !strings.Contains(en037, "Word & PPT") || strings.Contains(en037, "定时任务") {
		t.Fatalf("v0.3.7 关于页双语更新日志切分异常：zh=%q en=%q", zh037, en037)
	}
	zh038 := ota.CurrentVersionReleaseNotes("0.3.8", "zh-Hans")
	en038 := ota.CurrentVersionReleaseNotes("0.3.8", "en")
	if !strings.Contains(zh038, "v2.6") || strings.Contains(zh038, "Plugin API v2.6") || !strings.Contains(en038, "Plugin API v2.6") || strings.Contains(en038, "独立工作树") {
		t.Fatalf("v0.3.8 关于页双语更新日志切分异常：zh=%q en=%q", zh038, en038)
	}
	zh039 := ota.CurrentVersionReleaseNotes("0.3.9", "zh-Hans")
	en039 := ota.CurrentVersionReleaseNotes("0.3.9", "en")
	if !strings.Contains(zh039, "工具摘要胶囊") || strings.Contains(zh039, "optical centering") || !strings.Contains(en039, "optical centering") || strings.Contains(en039, "文件引用图标") {
		t.Fatalf("v0.3.9 关于页双语更新日志切分异常：zh=%q en=%q", zh039, en039)
	}
	zh0310 := ota.CurrentVersionReleaseNotes("0.3.10", "zh-Hans")
	en0310 := ota.CurrentVersionReleaseNotes("0.3.10", "en")
	if !strings.Contains(zh0310, "液态分段切换") || strings.Contains(zh0310, "Liquid segmented controls") || !strings.Contains(en0310, "Liquid segmented controls") || strings.Contains(en0310, "定高预览舞台") {
		t.Fatalf("v0.3.10 关于页双语更新日志切分异常：zh=%q en=%q", zh0310, en0310)
	}
	zh0328 := ota.CurrentVersionReleaseNotes("0.3.28", "zh-Hans")
	en0328 := ota.CurrentVersionReleaseNotes("0.3.28", "en")
	if !strings.Contains(zh0328, "外置语音朗读与单词卡发音") || strings.Contains(zh0328, "External Voice Read-Aloud & Flashcard Pronunciation") ||
		!strings.Contains(en0328, "External Voice Read-Aloud & Flashcard Pronunciation") || strings.Contains(en0328, "外置语音朗读与单词卡发音") {
		t.Fatalf("v0.3.28 关于页双语更新日志切分异常：zh=%q en=%q", zh0328, en0328)
	}
	zh0327 := ota.CurrentVersionReleaseNotes("0.3.27", "zh-Hans")
	en0327 := ota.CurrentVersionReleaseNotes("0.3.27", "en")
	if !strings.Contains(zh0327, "画面画错了会自己重画") || strings.Contains(zh0327, "Broken Visuals Redraw Themselves") ||
		!strings.Contains(en0327, "Broken Visuals Redraw Themselves") || strings.Contains(en0327, "画面画错了会自己重画") {
		t.Fatalf("v0.3.27 关于页双语更新日志切分异常：zh=%q en=%q", zh0327, en0327)
	}
	zh0326 := ota.CurrentVersionReleaseNotes("0.3.26", "zh-Hans")
	en0326 := ota.CurrentVersionReleaseNotes("0.3.26", "en")
	if !strings.Contains(zh0326, "智能界面能画三维了") || strings.Contains(zh0326, "Intelligent UI Goes 3D") ||
		!strings.Contains(en0326, "Intelligent UI Goes 3D") || strings.Contains(en0326, "智能界面能画三维了") {
		t.Fatalf("v0.3.26 关于页双语更新日志切分异常：zh=%q en=%q", zh0326, en0326)
	}
	zh0325 := ota.CurrentVersionReleaseNotes("0.3.25", "zh-Hans")
	en0325 := ota.CurrentVersionReleaseNotes("0.3.25", "en")
	if !strings.Contains(zh0325, "流程图边写边画") || strings.Contains(zh0325, "Flowcharts Draw as They Are Written") ||
		!strings.Contains(en0325, "Flowcharts Draw as They Are Written") || strings.Contains(en0325, "流程图边写边画") {
		t.Fatalf("v0.3.25 关于页双语更新日志切分异常：zh=%q en=%q", zh0325, en0325)
	}
	zh0324 := ota.CurrentVersionReleaseNotes("0.3.24", "zh-Hans")
	en0324 := ota.CurrentVersionReleaseNotes("0.3.24", "en")
	if !strings.Contains(zh0324, "长流程图不再空白") || strings.Contains(zh0324, "Large Flowcharts Render Fully") ||
		!strings.Contains(en0324, "Large Flowcharts Render Fully") || strings.Contains(en0324, "长流程图不再空白") {
		t.Fatalf("v0.3.24 关于页双语更新日志切分异常：zh=%q en=%q", zh0324, en0324)
	}
	zh0323 := ota.CurrentVersionReleaseNotes("0.3.23", "zh-Hans")
	en0323 := ota.CurrentVersionReleaseNotes("0.3.23", "en")
	if !strings.Contains(zh0323, "规范和记忆直接改") || strings.Contains(zh0323, "Edit Rules & Memory with Live Markdown Highlighting") ||
		!strings.Contains(en0323, "Edit Rules & Memory with Live Markdown Highlighting") || strings.Contains(en0323, "规范和记忆直接改") {
		t.Fatalf("v0.3.23 关于页双语更新日志切分异常：zh=%q en=%q", zh0323, en0323)
	}
	zh0322 := ota.CurrentVersionReleaseNotes("0.3.22", "zh-Hans")
	en0322 := ota.CurrentVersionReleaseNotes("0.3.22", "en")
	if !strings.Contains(zh0322, "会话链接点了就跳") || strings.Contains(zh0322, "Session Links Open Right Away") ||
		!strings.Contains(en0322, "Session Links Open Right Away") || strings.Contains(en0322, "会话链接点了就跳") {
		t.Fatalf("v0.3.22 关于页双语更新日志切分异常：zh=%q en=%q", zh0322, en0322)
	}
	zh0321 := ota.CurrentVersionReleaseNotes("0.3.21", "zh-Hans")
	en0321 := ota.CurrentVersionReleaseNotes("0.3.21", "en")
	if !strings.Contains(zh0321, "修复拍档无法新建") || strings.Contains(zh0321, "Couldn't Create a Partner") ||
		!strings.Contains(en0321, "Couldn't Create a Partner") || strings.Contains(en0321, "修复拍档无法新建") {
		t.Fatalf("v0.3.21 关于页双语更新日志切分异常：zh=%q en=%q", zh0321, en0321)
	}
	zh0320 := ota.CurrentVersionReleaseNotes("0.3.20", "zh-Hans")
	en0320 := ota.CurrentVersionReleaseNotes("0.3.20", "en")
	if !strings.Contains(zh0320, "拍档和节日氛围改为插件") || strings.Contains(zh0320, "Partners and Festival Become Plugins") ||
		!strings.Contains(en0320, "Partners and Festival Become Plugins") || strings.Contains(en0320, "拍档和节日氛围改为插件") {
		t.Fatalf("v0.3.20 关于页双语更新日志切分异常：zh=%q en=%q", zh0320, en0320)
	}
	zh0319 := ota.CurrentVersionReleaseNotes("0.3.19", "zh-Hans")
	en0319 := ota.CurrentVersionReleaseNotes("0.3.19", "en")
	if !strings.Contains(zh0319, "会话内查找内容") || strings.Contains(zh0319, "Find in conversation") ||
		!strings.Contains(en0319, "Find in conversation") || strings.Contains(en0319, "会话内查找内容") {
		t.Fatalf("v0.3.19 关于页双语更新日志切分异常：zh=%q en=%q", zh0319, en0319)
	}
	zh0318 := ota.CurrentVersionReleaseNotes("0.3.18", "zh-Hans")
	en0318 := ota.CurrentVersionReleaseNotes("0.3.18", "en")
	if !strings.Contains(zh0318, "更新自动选线路") || strings.Contains(zh0318, "Updates pick the right route") ||
		!strings.Contains(en0318, "Updates pick the right route") || strings.Contains(en0318, "更新自动选线路") {
		t.Fatalf("v0.3.18 关于页双语更新日志切分异常：zh=%q en=%q", zh0318, en0318)
	}
	zh0317 := ota.CurrentVersionReleaseNotes("0.3.17", "zh-Hans")
	en0317 := ota.CurrentVersionReleaseNotes("0.3.17", "en")
	if !strings.Contains(zh0317, "MyGo v1.0.0-beta.16") || !strings.Contains(zh0317, "拍档群聊升级为原生真虚拟列表") ||
		strings.Contains(zh0317, "Native virtualized Partners group chats") || !strings.Contains(en0317, "Native virtualized Partners group chats") ||
		!strings.Contains(en0317, "TurnContext") || strings.Contains(en0317, "拍档群聊升级为原生真虚拟列表") {
		t.Fatalf("v0.3.17 关于页双语更新日志切分异常：zh=%q en=%q", zh0317, en0317)
	}
	zh0316 := ota.CurrentVersionReleaseNotes("0.3.16", "zh-Hans")
	en0316 := ota.CurrentVersionReleaseNotes("0.3.16", "en")
	if !strings.Contains(zh0316, "顶部合成一条") || !strings.Contains(zh0316, "群聊记录不再丢前文") ||
		strings.Contains(zh0316, "A single top bar everywhere") || !strings.Contains(en0316, "A single top bar everywhere") ||
		!strings.Contains(en0316, "Group chats keep earlier messages") || strings.Contains(en0316, "顶部合成一条") {
		t.Fatalf("v0.3.16 关于页双语更新日志切分异常：zh=%q en=%q", zh0316, en0316)
	}
	zh0315 := ota.CurrentVersionReleaseNotes("0.3.15", "zh-Hans")
	en0315 := ota.CurrentVersionReleaseNotes("0.3.15", "en")
	if !strings.Contains(zh0315, "支持 GPT 快速模式") || !strings.Contains(zh0315, "侧栏会话逻辑分组") ||
		strings.Contains(zh0315, "GPT Fast Mode (Priority)") || !strings.Contains(en0315, "GPT Fast Mode (Priority)") ||
		!strings.Contains(en0315, "Logical sidebar session groups") || strings.Contains(en0315, "支持 GPT 快速模式") {
		t.Fatalf("v0.3.15 关于页双语更新日志切分异常：zh=%q en=%q", zh0315, en0315)
	}
	zh0314 := ota.CurrentVersionReleaseNotes("0.3.14", "zh-Hans")
	en0314 := ota.CurrentVersionReleaseNotes("0.3.14", "en")
	if !strings.Contains(zh0314, "恢复菜单中性浅灰高亮") || !strings.Contains(zh0314, "合并模型选择与推理强度入口") ||
		strings.Contains(zh0314, "restored neutral menu hover") || !strings.Contains(en0314, "restored neutral menu hover") ||
		!strings.Contains(en0314, "Unified model & reasoning picker") || strings.Contains(en0314, "恢复菜单中性浅灰高亮") {
		t.Fatalf("v0.3.14 关于页双语更新日志切分异常：zh=%q en=%q", zh0314, en0314)
	}
	zh0313 := ota.CurrentVersionReleaseNotes("0.3.13", "zh-Hans")
	en0313 := ota.CurrentVersionReleaseNotes("0.3.13", "en")
	if !strings.Contains(zh0313, "内置 SSH 迁出至插件市场") || !strings.Contains(zh0313, "触控板双指水平滑动历史导航") || strings.Contains(zh0313, "Built-in SSH moved to the Marketplace") || !strings.Contains(en0313, "Built-in SSH moved to the Marketplace") || !strings.Contains(en0313, "Two-finger trackpad history navigation") || strings.Contains(en0313, "内置 SSH 迁出至插件市场") {
		t.Fatalf("v0.3.13 关于页双语更新日志切分异常：zh=%q en=%q", zh0313, en0313)
	}
	zh0312 := ota.CurrentVersionReleaseNotes("0.3.12", "zh-Hans")
	en0312 := ota.CurrentVersionReleaseNotes("0.3.12", "en")
	if !strings.Contains(zh0312, "添加的 SSH 主机读不出来，需要重新填写") || !strings.Contains(zh0312, "「以后不再问」改成可管理的清单") || strings.Contains(zh0312, "need to be entered again") || !strings.Contains(en0312, "need to be entered again") || !strings.Contains(en0312, "a list you can manage") || strings.Contains(en0312, "需要重新填写") {
		t.Fatalf("v0.3.12 关于页双语更新日志切分异常：zh=%q en=%q", zh0312, en0312)
	}
	zh0311 := ota.CurrentVersionReleaseNotes("0.3.11", "zh-Hans")
	en0311 := ota.CurrentVersionReleaseNotes("0.3.11", "en")
	if !strings.Contains(zh0311, "检查更新不再误报网络失败") || strings.Contains(zh0311, "Accurate up-to-date status") || !strings.Contains(en0311, "Accurate up-to-date status") || strings.Contains(en0311, "精简索引库统计卡片") {
		t.Fatalf("v0.3.11 关于页双语更新日志切分异常：zh=%q en=%q", zh0311, en0311)
	}
	bilingual := "## 中文\n- 仅中文可见\n## English\n- English only"
	if got := ota.SelectLocalizedNotes(bilingual, "en-US"); got != "- English only" {
		t.Fatalf("SelectAboutReleaseNotes 英文切分失败：%q", got)
	}
	if got := ota.SelectLocalizedNotes(bilingual, "zh-Hans"); got != "- 仅中文可见" {
		t.Fatalf("SelectAboutReleaseNotes 中文切分失败：%q", got)
	}
}

func TestStoragePageAndConfirmDialogSignalsClean(t *testing.T) {
	a := &state.App{
		DataDir: t.TempDir(),
		Prefs:   prefs.NewStore(prefs.DefaultPreferences()),
	}
	host := &Host{}
	st := host.State()
	st.StorageLoaded = true
	st.StorageStats = session.StorageStats{
		Path:          "/tmp/plume.db",
		SizeBytes:     2048,
		SessionCount:  3,
		ArchivedCount: 1,
		MessageCount:  12,
	}
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	m := locales.In("zh-Hans")

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.ScrollView().Key("storage-test-scroll").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(16)).Children(func() {
				BuildStoragePage(a, host)
			})
		})
		BuildStorageAndArchiveConfirmDialogs(a, host)
	}, 920, 1200)
	tester.Frame()

	// 模拟打开存储清理确认弹窗并点击取消，验证原生信号挂载卸载与信号干净度。
	a.MainWindow().Confirms.SetStoragePurge(&stateoverlay.StoragePurgeConfirmState{Days: 30})
	tester.Frame()
	if _, ok := tester.Find(m.SettingsStoragePurgeConfirmTitle()); !ok {
		t.Fatalf("确认弹窗未渲染：%v", tester.Texts())
	}
	if err := tester.Click(m.CommonCancel()); err != nil {
		t.Fatalf("点击确认弹窗取消失败：%v", err)
	}
	tester.Frame()
	if a.MainWindow().Confirms.PeekStoragePurge() != nil {
		t.Fatalf("取消后应清空 StoragePurgeConfirm")
	}
	assertCleanSignals(t, tester)
}
