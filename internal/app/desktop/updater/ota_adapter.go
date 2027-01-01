// ota_adapter.go 将 L0 internal/infra/platform/ota 增量更新引擎桥接为 L3 state.AppUpdater / DeltaUpdateRelease 适配器。
package updater

import (
	"context"
	"crypto/ed25519"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"

	stateupd "plume/internal/app/state/interaction/update"
	"plume/internal/infra/platform/ota"
)

// OTAUpdaterConfig 配置 L3 OTA 适配器；零值字段自动回落至编译期嵌入配置与当前运行环境。
type OTAUpdaterConfig struct {
	CurrentVersion string
	CurrentAppPath string
	FeedURL        string
	PublicKey      ed25519.PublicKey
	Channel        string
	WorkDir        string
	AllowDowngrade bool
	HTTPClient     *http.Client
	Installer      ota.Installer
	Fallback       stateupd.AppUpdater
	OnQuit         func()
	OnRelaunch     func()
	ChannelFeedURL func(channel string) string
}

// OTAUpdaterAdapter 桥接 L0 ota.Engine 与 L3 应用内更新状态机，在开发态或未配置发布源时安全静默或回落至 Fallback。
type OTAUpdaterAdapter struct {
	cfg OTAUpdaterConfig
}

// NewDefaultUpdater 构造生产环境默认更新适配器：优先使用编译期注入的 L0 OTA 增量引擎，未配置时回落至 MygoUpdaterAdapter。
func NewDefaultUpdater(dataDir string) stateupd.AppUpdater {
	embedded := ota.EmbeddedConfig()
	var pub ed25519.PublicKey
	if embedded.Enabled() {
		if parsed, err := embedded.PublicKey(); err == nil {
			pub = parsed
		}
	}
	workDir := ""
	if strings.TrimSpace(dataDir) != "" {
		workDir = filepath.Join(dataDir, "ota-cache")
	}
	cfg := OTAUpdaterConfig{
		FeedURL:    embedded.FeedURL,
		PublicKey:  pub,
		Channel:    string(embedded.Channel),
		WorkDir:    workDir,
		Fallback:   MygoUpdaterAdapter{},
		OnQuit:     func() { mygo.App.Quit() },
		OnRelaunch: func() { mygo.App.Relaunch() },
		ChannelFeedURL: func(ch string) string {
			return ResolveChannelFeedURL(embedded.FeedURL, ch)
		},
	}
	if runtime.GOOS == "darwin" {
		// 因为 macOS 运行中替换 .app 再走 mygo.App.Relaunch()（底层 open -n）会让 Dock 产生第二个临时图标，
		// 所以 macOS 改由 L0 安装器先验签暂存并挂载退出后替换重启 helper，再直接经 OnQuit 正常退出旧进程。
		cfg.OnRelaunch = nil
	}
	return NewOTAUpdaterAdapter(cfg)
}

// ResolveChannelFeedURL 将基础 GitHub latest 清单地址按目标更新渠道（stable / beta）解析为实际拉取 URL。
// beta 渠道固定指向滚动预发布标签 ota-beta（不依赖 GitHub API 列表，避免匿名限流），stable 渠道保持 releases/latest。
func ResolveChannelFeedURL(baseFeedURL, channel string) string {
	raw := strings.TrimSpace(baseFeedURL)
	if raw == "" {
		return ""
	}
	ch := ota.NormalizeChannel(channel)
	if strings.Contains(raw, "{channel}") {
		return strings.ReplaceAll(raw, "{channel}", string(ch))
	}
	if ch == ota.ChannelBeta && strings.Contains(raw, "/releases/latest/download/") {
		return strings.Replace(raw, "/releases/latest/download/", "/releases/download/ota-beta/", 1)
	}
	return raw
}

// NewOTAUpdaterAdapter 按指定配置构造 L3 OTA 更新适配器（供生产装配与端到端单测注入本地测试服务使用）。
func NewOTAUpdaterAdapter(cfg OTAUpdaterConfig) *OTAUpdaterAdapter {
	return &OTAUpdaterAdapter{cfg: cfg}
}

func (a *OTAUpdaterAdapter) otaConfigured() bool {
	if a == nil {
		return false
	}
	if strings.TrimSpace(a.cfg.FeedURL) == "" || len(a.cfg.PublicKey) != ed25519.PublicKeySize {
		return false
	}
	if ota.IsKnownInsecureTestKey(a.cfg.PublicKey) {
		return false
	}
	return strings.TrimSpace(a.cfg.WorkDir) != ""
}

// Enabled 报告当前构建是否启用了 L0 OTA 增量更新或底层回退更新器。
func (a *OTAUpdaterAdapter) Enabled() bool {
	if a == nil {
		return false
	}
	if a.otaConfigured() {
		return true
	}
	return a.cfg.Fallback != nil && a.cfg.Fallback.Enabled()
}

// Check 使用配置默认渠道执行一次更新检查。
func (a *OTAUpdaterAdapter) Check(ctx context.Context) (stateupd.UpdateRelease, error) {
	return a.CheckForChannel(ctx, a.cfg.Channel)
}

// CheckForChannel 按目标更新渠道（stable / beta）拉取并验签远端清单，同时与本地基线比对增量补丁。
func (a *OTAUpdaterAdapter) CheckForChannel(ctx context.Context, channel string) (stateupd.UpdateRelease, error) {
	if a == nil {
		return nil, mygo.ErrUpdatesDisabled
	}
	if !a.otaConfigured() {
		if a.cfg.Fallback != nil && a.cfg.Fallback.Enabled() {
			return a.cfg.Fallback.Check(ctx)
		}
		return nil, mygo.ErrUpdatesDisabled
	}
	ch := ota.NormalizeChannel(channel)
	feedURL := strings.TrimSpace(a.cfg.FeedURL)
	if a.cfg.ChannelFeedURL != nil {
		if custom := strings.TrimSpace(a.cfg.ChannelFeedURL(string(ch))); custom != "" {
			feedURL = custom
		}
	} else if strings.Contains(feedURL, "{channel}") {
		feedURL = strings.ReplaceAll(feedURL, "{channel}", string(ch))
	}

	curVer := strings.TrimSpace(a.cfg.CurrentVersion)
	if curVer == "" {
		if v := strings.TrimSpace(mygo.App.Version()); v != "" {
			curVer = v
		} else {
			curVer = "0.3.27"
		}
	}
	appPath := strings.TrimSpace(a.cfg.CurrentAppPath)
	if appPath == "" {
		appPath = ResolveCurrentAppPath()
	}

	eng, err := ota.NewEngine(ota.EngineConfig{
		CurrentVersion: curVer,
		CurrentAppPath: appPath,
		ManifestURL:    feedURL,
		PublicKey:      a.cfg.PublicKey,
		Channel:        ch,
		WorkDir:        a.cfg.WorkDir,
		AllowDowngrade: a.cfg.AllowDowngrade,
		HTTPClient:     a.cfg.HTTPClient,
		Installer:      a.cfg.Installer,
	})
	if err != nil {
		return nil, err
	}
	res, err := eng.Check(ctx)
	if err != nil {
		// 因为本地预览/开发版或远端新版本尚未上线时，远端最新清单低于当前版本会触发 L0 防降级拦截，
		// 在检查阶段视为无可用更新，既避免误报网络失败，又不返回可下载句柄、不放宽底层防降级校验。
		if errors.Is(err, ota.ErrDowngradeRejected) {
			return nil, nil
		}
		return nil, err
	}
	if res == nil || !res.Available {
		return nil, nil
	}
	return &otaReleaseHandle{
		engine:     eng,
		check:      res,
		workDir:    a.cfg.WorkDir,
		onQuit:     a.cfg.OnQuit,
		onRelaunch: a.cfg.OnRelaunch,
	}, nil
}

// Relaunch 兼容基础 state.AppUpdater 接口：若回退更新器可用则委托其重启，否则调用宿主 Relaunch。
func (a *OTAUpdaterAdapter) Relaunch() {
	if a != nil && strings.TrimSpace(a.cfg.WorkDir) != "" {
		if err := ota.WriteRelaunchMarker(a.cfg.WorkDir, time.Now()); err != nil {
			log.Printf("write ota relaunch marker warning: %v", err)
		}
	}
	if a != nil && a.cfg.Fallback != nil {
		a.cfg.Fallback.Relaunch()
		return
	}
	mygo.App.Relaunch()
}

// CleanupOldFiles 在启动期静默清理上次更新替换残留的 .old / .prev 备份文件。
func (a *OTAUpdaterAdapter) CleanupOldFiles() error {
	if a == nil {
		return nil
	}
	appPath := strings.TrimSpace(a.cfg.CurrentAppPath)
	if appPath == "" {
		appPath = ResolveCurrentAppPath()
	}
	if appPath == "" {
		return nil
	}
	inst := a.cfg.Installer
	if inst == nil {
		inst = ota.NewPlatformInstaller()
	}
	return inst.CleanupPendingOldFiles(appPath)
}

// ResolveCurrentAppPath 探测当前运行进程对应的安装根目录：
// macOS 返回外层 .app Bundle 目录，Windows 返回可执行文件所在目录，Linux 优先 APPIMAGE，再识别安装清单目录。
func ResolveCurrentAppPath() string {
	if runtime.GOOS == "linux" {
		if appImage := strings.TrimSpace(os.Getenv("APPIMAGE")); appImage != "" {
			return appImage
		}
	}
	exe, err := os.Executable()
	if err != nil || strings.TrimSpace(exe) == "" {
		return ""
	}
	if resolved, rerr := filepath.EvalSymlinks(exe); rerr == nil && resolved != "" {
		exe = resolved
	}
	switch runtime.GOOS {
	case "darwin":
		cur := filepath.Clean(exe)
		for {
			if strings.HasSuffix(strings.ToLower(cur), ".app") {
				return cur
			}
			parent := filepath.Dir(cur)
			if parent == cur {
				return ""
			}
			cur = parent
		}
	case "windows":
		return filepath.Dir(exe)
	case "linux":
		return ota.ResolveLinuxAppPath(exe)
	default:
		return exe
	}
}

type otaReleaseHandle struct {
	engine     *ota.Engine
	check      *ota.CheckResult
	workDir    string
	onQuit     func()
	onRelaunch func()
	prepared   atomic.Pointer[ota.PreparedUpdate]
}

func (h *otaReleaseHandle) Version() string {
	if h == nil || h.check == nil {
		return ""
	}
	return h.check.TargetVersion
}

func (h *otaReleaseHandle) Notes() string {
	if h == nil || h.check == nil {
		return ""
	}
	return h.check.ReleaseNotes
}

func (h *otaReleaseHandle) Metadata() stateupd.UpdateReleaseMeta {
	if h == nil || h.check == nil {
		return stateupd.UpdateReleaseMeta{}
	}
	return stateupd.UpdateReleaseMeta{
		Channel:      string(ota.NormalizeChannel(string(h.check.Channel))),
		IsDelta:      h.check.MatchedPatch != nil && h.check.DeltaSize > 0,
		FullSize:     h.check.FullSize,
		DeltaSize:    h.check.DeltaSize,
		SavedBytes:   h.check.SavedBytes,
		SavedPercent: h.check.SavedPercent,
	}
}

func (h *otaReleaseHandle) Install(ctx context.Context, progress func(downloaded, total int64)) error {
	return h.PrepareWithProgress(ctx, func(p stateupd.UpdateProgress) {
		if progress != nil {
			progress(p.Downloaded, p.Total)
		}
	})
}

func (h *otaReleaseHandle) PrepareWithProgress(ctx context.Context, onProgress func(stateupd.UpdateProgress)) error {
	if h == nil || h.engine == nil || h.check == nil {
		return errors.New("ota update handle unavailable")
	}
	prepared, err := h.engine.Prepare(ctx, h.check, func(ev ota.ProgressEvent) {
		if onProgress == nil {
			return
		}
		onProgress(stateupd.UpdateProgress{
			Phase:          mapOTAStageToPhase(ev.Stage),
			IsDelta:        ev.Mode == ota.ModeDelta,
			Downloaded:     ev.Downloaded,
			Total:          ev.Total,
			BytesPerSec:    ev.BytesPerSec,
			SavedBytes:     ev.SavedBytes,
			SavedPercent:   ev.SavedPercent,
			Resumed:        ev.Resumed,
			FallbackUsed:   ev.Stage == ota.StageFallbackFull || ev.FallbackReason != "",
			FallbackReason: ev.FallbackReason,
		})
	})
	if err != nil {
		return err
	}
	h.prepared.Store(prepared)
	return nil
}

func (h *otaReleaseHandle) ApplyAndRelaunch(ctx context.Context) error {
	if h == nil || h.engine == nil {
		return errors.New("ota update handle unavailable")
	}
	prepared := h.prepared.Load()
	if prepared == nil {
		return errors.New("ota update package is not ready to install")
	}
	// 因为 Windows/Linux 热重启若先在当前进程内拉起新实例再退出，新进程会撞上旧进程尚未释放的单实例锁直接退出，
	// 所以配置了 onRelaunch 时先仅执行磁盘原子替换（relaunch=false），再交由 onRelaunch（mygo.App.Relaunch）有序退旧启新；
	// macOS 默认仅配置 onQuit，由 L0 安装器先验签暂存并挂载退出后替换重启 helper，再经 onQuit 退出旧进程以复接原 Dock 图标。
	if h.onRelaunch != nil {
		if err := h.engine.Install(ctx, prepared, false); err != nil {
			return err
		}
		if strings.TrimSpace(h.workDir) != "" {
			if err := ota.WriteRelaunchMarker(h.workDir, time.Now()); err != nil {
				log.Printf("write ota relaunch marker warning: %v", err)
			}
		}
		h.onRelaunch()
		return nil
	}
	if err := h.engine.Install(ctx, prepared, true); err != nil {
		return err
	}
	if strings.TrimSpace(h.workDir) != "" {
		if err := ota.WriteRelaunchMarker(h.workDir, time.Now()); err != nil {
			log.Printf("write ota relaunch marker warning: %v", err)
		}
	}
	if h.onQuit != nil {
		h.onQuit()
	}
	return nil
}

func (h *otaReleaseHandle) ResetDownloadState() error {
	if h == nil || h.engine == nil || h.check == nil {
		return nil
	}
	h.prepared.Store(nil)
	return h.engine.ResetDownloadState(h.check.TargetVersion)
}

func mapOTAStageToPhase(st ota.Stage) stateupd.UpdatePhase {
	switch st {
	case ota.StageChecking:
		return stateupd.UpdatePhaseChecking
	case ota.StagePreparingBaseline:
		return stateupd.UpdatePhasePreparingBaseline
	case ota.StageDownloadingPatch:
		return stateupd.UpdatePhaseDownloadingPatch
	case ota.StageVerifyingPatch:
		return stateupd.UpdatePhaseVerifyingPatch
	case ota.StageApplyingPatch:
		return stateupd.UpdatePhaseApplyingPatch
	case ota.StageFallbackFull:
		return stateupd.UpdatePhaseFallbackFull
	case ota.StageDownloadingFull:
		return stateupd.UpdatePhaseDownloadingFull
	case ota.StageVerifyingFull:
		return stateupd.UpdatePhaseVerifyingFull
	case ota.StageReady:
		return stateupd.UpdatePhaseReady
	case ota.StageInstalling:
		return stateupd.UpdatePhaseInstalling
	default:
		return stateupd.UpdatePhaseNone
	}
}
