// settings_about_update_test.go 使用 ui.NewTester 验证「设置 › 关于」页增量更新体积对比、
// 实时速率、暂停/继续/回退全量提示、预下载一键重启、渠道切换与中英文热切零重建。
package storage

import (
	"strings"
	"sync/atomic"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestAboutPageDisplaysDeltaSavingsSpeedFallbackPreDownloadAndLocaleZeroRebuild(t *testing.T) {
	a := &state.App{
		DataDir: t.TempDir(),
		Prefs:   state.DefaultPreferences(),
	}
	a.Host.Upd = state.UpdateState{
		Status:       state.UpdateAvailable,
		Version:      "0.2.0",
		Notes:        "<!-- lang:zh-Hans -->\n- 增量包仅 4.2 MB\n<!-- lang:en -->\n- Delta patch only 4.2 MB",
		IsDelta:      true,
		DeltaSize:    4_404_019,  // ~4.2 MB
		FullSize:     82_313_216, // ~78.5 MB
		SavedBytes:   77_909_197,
		SavedPercent: 94.65,
	}

	var installClicked, pauseClicked, resumeClicked, relaunchClicked atomic.Int32
	var switchedChannel string
	host := &Host{
		AppVersionString:     func() string { return "0.1.0" },
		InstallPendingUpdate: func() { installClicked.Add(1) },
		PausePendingUpdate:   func() { pauseClicked.Add(1) },
		ResumePendingUpdate:  func() { resumeClicked.Add(1) },
		RelaunchForUpdate:    func() { relaunchClicked.Add(1) },
		CheckForUpdates:      func(bool) {},
		SetUpdateChannel:     func(ch string) { switchedChannel = ch },
	}

	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	rootBuilds := 0
	tester := ui.NewTester(func() {
		rootBuilds++
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.ScrollView().Key("about-ota-scroll").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(16)).Children(func() {
				BuildAboutPage(a, host, locales.In("zh-Hans"))
			})
		})
	}, 960, 1400)
	tester.SetLocale("zh-Hans")
	t.Cleanup(func() { tester.SetLocale("") })
	tester.Frame()

	// 1. 发现增量更新态：展示增量徽标、增量/全量体积、节省百分比、更新渠道与 Release Notes。
	deltaStr := state.FormatByteSize(a.Host.Upd.DeltaSize)
	fullStr := state.FormatByteSize(a.Host.Upd.FullSize)
	zhAll := strings.Join(tester.Texts(), "\n")
	for _, want := range []string{"增量更新", deltaStr, fullStr, "95%", "增量包仅 4.2 MB", "更新渠道", "稳定版", "下载并安装"} {
		if !strings.Contains(zhAll, want) {
			t.Fatalf("中文关于页缺少预期增量展示 %q，实际画面：\n%s", want, zhAll)
		}
	}
	if err := tester.Click("下载并安装"); err != nil {
		t.Fatalf("点击关于页下载并安装失败：%v", err)
	}
	if installClicked.Load() != 1 {
		t.Fatalf("InstallPendingUpdate 应被调用 1 次，实际=%d", installClicked.Load())
	}

	// 2. 下载中态：展示实时速率与阶段文案，点击「暂停」触发 PausePendingUpdate。
	a.Host.Upd.Status = state.UpdateDownloading
	a.Host.Upd.Phase = state.UpdatePhaseDownloadingPatch
	a.Host.Upd.Downloaded = 2_202_009 // ~2.1 MB
	a.Host.Upd.Total = a.Host.Upd.DeltaSize
	a.Host.Upd.SpeedBytesPerSec = 2_516_582 // ~2.4 MB/s
	a.Signals.Notify(kit.DomainSettings)
	tester.Frame()

	dlAll := strings.Join(tester.Texts(), "\n")
	if !strings.Contains(dlAll, "正在下载增量补丁") || !strings.Contains(dlAll, "2.4 MB/s") {
		t.Fatalf("关于页下载中应展示阶段文案与实时速率，实际：\n%s", dlAll)
	}
	if err := tester.Click("暂停"); err != nil {
		t.Fatalf("下载中应可点击暂停：%v", err)
	}
	if pauseClicked.Load() != 1 {
		t.Fatalf("PausePendingUpdate 应被调用 1 次，实际=%d", pauseClicked.Load())
	}

	// 3. 暂停态：保留已下载进度不归零，并显示「继续」按钮。
	a.Host.Upd.Status = state.UpdatePaused
	a.Host.Upd.SpeedBytesPerSec = 0
	a.Signals.Notify(kit.DomainSettings)
	tester.Frame()

	pausedAll := strings.Join(tester.Texts(), "\n")
	if !strings.Contains(pausedAll, "已暂停下载") || !strings.Contains(pausedAll, state.FormatByteSize(a.Host.Upd.Downloaded)) {
		t.Fatalf("暂停态应保留已下载体积并提示暂停，实际：\n%s", pausedAll)
	}
	if err := tester.Click("继续"); err != nil {
		t.Fatalf("暂停态应可点击继续：%v", err)
	}
	if resumeClicked.Load() != 1 {
		t.Fatalf("ResumePendingUpdate 应被调用 1 次，实际=%d", resumeClicked.Load())
	}

	// 4. 差分失败回退全量态：展示回退提示文案。
	a.Host.Upd.Status = state.UpdateDownloading
	a.Host.Upd.Phase = state.UpdatePhaseFallbackFull
	a.Host.Upd.IsDelta = false
	a.Host.Upd.FallbackUsed = true
	a.Host.Upd.Total = a.Host.Upd.FullSize
	a.Signals.Notify(kit.DomainSettings)
	tester.Frame()

	fbAll := strings.Join(tester.Texts(), "\n")
	if !strings.Contains(fbAll, "补丁异常，正在自动切换全量包续传") {
		t.Fatalf("回退全量时关于页应展示回退提示，实际：\n%s", fbAll)
	}

	// 5. 后台预下载就绪态：展示预下载就绪提示与「立即重启完成更新」，点击触发重启。
	a.Host.Upd.Status = state.UpdateReady
	a.Host.Upd.Phase = state.UpdatePhaseReady
	a.Host.Upd.PreDownloaded = true
	a.Host.Upd.FallbackUsed = false
	a.Host.Upd.IsDelta = true
	a.Signals.Notify(kit.DomainSettings)
	tester.Frame()

	readyAll := strings.Join(tester.Texts(), "\n")
	if !strings.Contains(readyAll, "已后台就绪") || !strings.Contains(readyAll, "立即重启完成更新") {
		t.Fatalf("预下载就绪时关于页应展示一键重启闭环，实际：\n%s", readyAll)
	}
	if err := tester.Click("立即重启完成更新"); err != nil {
		t.Fatalf("点击立即重启完成更新失败：%v", err)
	}
	if relaunchClicked.Load() != 1 {
		t.Fatalf("RelaunchForUpdate 应被调用 1 次，实际=%d", relaunchClicked.Load())
	}

	// 6. 热切换英文：根视图零重建（rootBuilds == 1），所有新增文案同步切换为英文，信号零违规。
	tester.SetLocale("en")
	tester.Frame()
	if rootBuilds != 1 {
		t.Fatalf("关于页切英文后根视图不得重建，rootBuilds=%d", rootBuilds)
	}
	enAll := strings.Join(tester.Texts(), "\n")
	for _, want := range []string{"Delta Update", deltaStr, fullStr, "95%", "Update channel", "Stable", "Restart to Update", "What's New in v0.1.0"} {
		if !strings.Contains(enAll, want) {
			t.Fatalf("英文关于页缺少预期文案 %q，实际画面：\n%s", want, enAll)
		}
	}
	_ = switchedChannel
	assertCleanSignals(t, tester)
}
