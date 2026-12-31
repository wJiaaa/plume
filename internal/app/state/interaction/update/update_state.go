// update_state.go 定义应用自动更新（含二进制差分增量更新）的共享状态模型、宿主适配器契约与体积/速率格式化函数。
package update

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/egoist/mygo/ui"
)

// UpdateStatus 标识应用自动更新状态机的顶层生命周期状态。
type UpdateStatus uint8

const (
	// UpdateIdle 表示尚未开始检查或已回到空闲态。
	UpdateIdle UpdateStatus = iota
	// UpdateChecking 表示正在向远端查询最新版本清单。
	UpdateChecking
	// UpdateUpToDate 表示当前版本已是最新。
	UpdateUpToDate
	// UpdateAvailable 表示发现可安装的新版本。
	UpdateAvailable
	// UpdateDownloading 表示正在下载或合成更新包。
	UpdateDownloading
	// UpdatePaused 表示用户主动暂停了更新下载。
	UpdatePaused
	// UpdateReady 表示更新包已校验就绪，等待重启安装。
	UpdateReady
	// UpdateUnsupported 表示当前运行环境不支持在线自动更新。
	UpdateUnsupported
	// UpdateError 表示检查、下载或安装准备阶段发生错误。
	UpdateError
)

// UpdatePhase 标识在线增量更新在下载、验签、差分合成与回退全量过程中的细粒度阶段。
type UpdatePhase string

const (
	// UpdatePhaseNone 表示当前无进行中的细粒度更新阶段。
	UpdatePhaseNone UpdatePhase = ""
	// UpdatePhaseChecking 表示正在检查远端更新清单。
	UpdatePhaseChecking UpdatePhase = "checking"
	// UpdatePhasePreparingBaseline 表示正在准备本地基线文件以计算差分。
	UpdatePhasePreparingBaseline UpdatePhase = "preparing_baseline"
	// UpdatePhaseDownloadingPatch 表示正在下载增量补丁包。
	UpdatePhaseDownloadingPatch UpdatePhase = "downloading_patch"
	// UpdatePhaseVerifyingPatch 表示正在校验增量补丁签名与摘要。
	UpdatePhaseVerifyingPatch UpdatePhase = "verifying_patch"
	// UpdatePhaseApplyingPatch 表示正在应用差分补丁合成目标版本包。
	UpdatePhaseApplyingPatch UpdatePhase = "applying_patch"
	// UpdatePhaseFallbackFull 表示增量路径不可用或失败，正在回退至全量包。
	UpdatePhaseFallbackFull UpdatePhase = "fallback_full"
	// UpdatePhaseDownloadingFull 表示正在下载全量安装包。
	UpdatePhaseDownloadingFull UpdatePhase = "downloading_full"
	// UpdatePhaseVerifyingFull 表示正在校验全量安装包签名与摘要。
	UpdatePhaseVerifyingFull UpdatePhase = "verifying_full"
	// UpdatePhaseReady 表示目标版本包已合成并校验通过，待重启应用。
	UpdatePhaseReady UpdatePhase = "ready"
	// UpdatePhaseInstalling 表示正在执行安装切换与重启流程。
	UpdatePhaseInstalling UpdatePhase = "installing"
)

// UpdateReleaseMeta 描述可安装更新版本的渠道、增量/全量体积与节省比例快照。
type UpdateReleaseMeta struct {
	Channel      string
	IsDelta      bool
	FullSize     int64
	DeltaSize    int64
	SavedBytes   int64
	SavedPercent float64
}

// UpdateProgress 描述单次下载、验签、差分应用或回退全量时的细粒度进度与传输速率快照。
type UpdateProgress struct {
	Phase          UpdatePhase
	IsDelta        bool
	Downloaded     int64
	Total          int64
	BytesPerSec    float64
	SavedBytes     int64
	SavedPercent   float64
	Resumed        bool
	FallbackUsed   bool
	FallbackReason string
}

// UpdateRelease 描述单个可安装的应用更新发行版本句柄。
type UpdateRelease interface {
	Version() string
	Notes() string
	Install(ctx context.Context, progress func(downloaded, total int64)) error
}

// DeltaUpdateRelease 扩展 UpdateRelease，为 L0 OTA 增量更新提供体积对比、细粒度阶段进度、
// 断点状态清理与安装前复验重启闭环能力。
type DeltaUpdateRelease interface {
	UpdateRelease
	Metadata() UpdateReleaseMeta
	PrepareWithProgress(ctx context.Context, onProgress func(UpdateProgress)) error
	ApplyAndRelaunch(ctx context.Context) error
	ResetDownloadState() error
}

// AppUpdater 抽象应用自动更新检测与重启安装适配器。
type AppUpdater interface {
	Enabled() bool
	Check(ctx context.Context) (UpdateRelease, error)
	Relaunch()
}

// ChannelAppUpdater 扩展 AppUpdater，支持按更新发布渠道（stable / beta）拉取对应清单。
type ChannelAppUpdater interface {
	AppUpdater
	CheckForChannel(ctx context.Context, channel string) (UpdateRelease, error)
}

// CleanupAppUpdater 抽象应用启动期残留旧版本备份文件（.old / .prev）的静默清理能力。
type CleanupAppUpdater interface {
	CleanupOldFiles() error
}

// UpdateState 保存自动更新检查结果、增量体积对比、细粒度下载阶段、速率、后台预下载与弹窗状态（主线程独占）。
type UpdateState struct {
	Status                UpdateStatus
	Phase                 UpdatePhase
	Version               string
	Notes                 string
	Channel               string
	ErrText               string
	ManualInstall         bool // 出错是因为写不了安装目录，只能去下载页下载新版
	Downloaded            int64
	Total                 int64
	SpeedBytesPerSec      float64
	IsDelta               bool
	FullSize              int64
	DeltaSize             int64
	SavedBytes            int64
	SavedPercent          float64
	Resumed               bool
	FallbackUsed          bool
	FallbackReason        string
	PreDownloaded         bool
	AutoPreDownload       bool
	CheckedAt             time.Time
	Release               UpdateRelease
	Cancel                context.CancelFunc
	ActiveDone            chan struct{}
	Paused                bool
	OpGen                 uint64
	DialogOpen            bool
	RelaunchConfirmOpen   bool
	HeaderPopoverOpen     bool
	HeaderPopoverClosedAt time.Time
	HeaderBtnHandle       ui.Element
	NotesScroll           *ui.ScrollState
}

// EffectiveTotalBytes 返回用于进度计算的有效总字节数（优先实时 Total，回退至当前模式预期体积）。
func (u UpdateState) EffectiveTotalBytes() int64 {
	if u.Total > 0 {
		return u.Total
	}
	if u.IsDelta && !u.FallbackUsed && u.DeltaSize > 0 {
		return u.DeltaSize
	}
	if u.FullSize > 0 {
		return u.FullSize
	}
	return 0
}

// FormatByteSize 将字节数格式化为面向用户的紧凑人类可读单位（如 4.2 MB / 820 KB / 2.00 GB）。
func FormatByteSize(n int64) string {
	if n < 0 {
		n = 0
	}
	const (
		kb = 1024
		mb = 1024 * kb
		gb = 1024 * mb
	)
	switch {
	case n < kb:
		return fmt.Sprintf("%d B", n)
	case n < mb:
		return fmt.Sprintf("%.1f KB", float64(n)/float64(kb))
	case n < gb:
		return fmt.Sprintf("%.1f MB", float64(n)/float64(mb))
	default:
		return fmt.Sprintf("%.2f GB", float64(n)/float64(gb))
	}
}

// FormatByteSpeed 将每秒字节数格式化为传输速率文本（≤0 返回空串）。
func FormatByteSpeed(bps float64) string {
	if bps <= 0 || math.IsNaN(bps) || math.IsInf(bps, 0) {
		return ""
	}
	return FormatByteSize(int64(math.Round(bps))) + "/s"
}

// FormatSavedPercent 将节省百分比四舍五入并钳制在 [0, 99] 区间，避免 99.99% 误显为 100%。
func FormatSavedPercent(pct float64) int {
	if pct <= 0 || math.IsNaN(pct) || math.IsInf(pct, 0) {
		return 0
	}
	v := int(math.Round(pct))
	if v > 99 {
		return 99
	}
	return v
}
