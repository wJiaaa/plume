// market_stage.go 负责安装包「先暂存、再校验、最后替换」：校验不过的包碰不到正在用的旧版本，
// 需要用户同意权限的第三方插件停在暂存区，等 Commit 或 Discard。
package market

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"plume/internal/infra/locales"
)

// staleStagingAge 是暂存目录的保留时间。应用在确认框开着时退出会留下暂存目录，下次安装时把过期的清掉；
// 取一天，避免误删另一个还在等用户确认的安装。
const staleStagingAge = 24 * time.Hour

// ErrReviewRequired 表示安装包已通过校验，但要用户先看过权限并同意才能装。
var ErrReviewRequired = errors.New("market: plugin permissions need user review")

// PluginPackage 是校验通过的插件包里的真实信息，全部取自包内清单而不是市场索引。
type PluginPackage struct {
	ID          string
	Version     string
	DisplayName string
	Permissions PluginPermissions
}

// PluginVerifier 按来源规则完整校验一个插件目录（清单、签名、程序和界面文件的哈希），不启动进程。
// core 不能反向依赖 internal/plugin，所以由上层注入。
type PluginVerifier func(dir string, origin PluginOrigin) (PluginPackage, error)

// StagedInstall 是已下载、已校验但还没替换旧版本的安装包。用完必须调用 Commit 或 Discard，否则暂存目录会留在磁盘上。
type StagedInstall struct {
	Entry   Entry
	Package PluginPackage

	// NeedsReview 表示要用户同意后才能 Commit：第三方插件首次安装，或更新后权限变多。
	NeedsReview bool
	// IsUpdate 表示本机已装有同一来源的旧版本。
	IsUpdate bool
	// Added 是相对用户上次同意的新增权限，仅更新时有值。
	Added PluginPermissions
	// MissingFromIndex 是包里申请了、市场页却没写的权限。
	MissingFromIndex []string

	store *Store
	dir   string
}

// SetPluginVerifier 注入插件包校验函数。没有注入时一律拒绝安装插件，不会退回只看编号的旧检查。
func (s *Store) SetPluginVerifier(verify PluginVerifier) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.verifyPlugin = verify
}

// Install 下载、校验并安装一个条目；需要用户同意权限时什么都不装，返回 ErrReviewRequired。
func (s *Store) Install(ctx context.Context, client *Client, entry Entry) (InstallResult, error) {
	staged, err := s.Stage(ctx, client, entry)
	if err != nil {
		return InstallResult{}, err
	}
	if staged.NeedsReview {
		return InstallResult{}, errors.Join(ErrReviewRequired, staged.Discard())
	}
	return staged.Commit()
}

// Stage 下载安装包，核对字节数与 SHA-256 后解包到暂存目录；插件还要通过注入的完整校验。
// 任何一步失败都会清掉暂存目录，已装的旧版本全程不动。
func (s *Store) Stage(ctx context.Context, client *Client, entry Entry) (*StagedInstall, error) {
	if s == nil || s.rootDir == "" {
		return nil, errors.New("market: storage unavailable")
	}
	if client == nil {
		return nil, errors.New("market: client unavailable")
	}
	if err := s.checkEntryInstallable(entry); err != nil {
		return nil, err
	}
	raw, err := downloadPackage(ctx, client, entry)
	if err != nil {
		return nil, err
	}

	if err := os.MkdirAll(s.rootDir, 0o700); err != nil {
		return nil, err
	}
	s.removeStaleStaging()
	dir, err := os.MkdirTemp(s.rootDir, stagingPrefix+entry.ID+"-*")
	if err != nil {
		return nil, err
	}
	staged := &StagedInstall{Entry: entry, store: s, dir: dir}
	if err := extractTarGzSafe(raw, dir, unpackLimitsFor(entry.Kind)); err != nil {
		return nil, errors.Join(fmt.Errorf("解包失败：%w", err), staged.Discard())
	}
	if entry.Kind == KindPlugin {
		if err := s.reviewStagedPlugin(staged); err != nil {
			return nil, errors.Join(err, staged.Discard())
		}
	}
	return staged, nil
}

// Commit 用暂存目录替换旧版本并登记为已安装。NeedsReview 为真时只能在用户同意之后调用。
func (st *StagedInstall) Commit() (InstallResult, error) {
	if st == nil || st.store == nil || st.dir == "" {
		return InstallResult{}, errors.New("market: nothing staged to install")
	}
	var (
		res InstallResult
		err error
	)
	switch st.Entry.Kind {
	case KindSkill:
		res, err = st.store.commitSkillInstall(st.Entry, st.dir)
	case KindConnector:
		res, err = st.store.commitConnectorInstall(st.Entry, st.dir)
	case KindPlugin:
		res, err = st.store.commitPluginInstall(st)
	default:
		err = fmt.Errorf("market: unsupported entry kind %q", st.Entry.Kind)
	}
	// 技能和插件成功时暂存目录已改名走，这里只清连接器和失败时剩下的；清理失败不影响已完成的安装。
	if derr := st.Discard(); derr != nil {
		log.Printf("plume: remove market staging dir for %q failed: %v", st.Entry.ID, derr)
	}
	return res, err
}

// Discard 清掉暂存目录，重复调用无副作用。
func (st *StagedInstall) Discard() error {
	if st == nil || st.dir == "" {
		return nil
	}
	dir := st.dir
	st.dir = ""
	return os.RemoveAll(dir)
}

func (s *Store) checkEntryInstallable(entry Entry) error {
	if !entry.CanDirectInstall() {
		return fmt.Errorf("market: unsupported entry kind %q", entry.Kind)
	}
	if entry.Kind == KindPlugin {
		if entry.ProtocolVersion != ProtocolVersionV2 {
			return fmt.Errorf("market: unsupported plugin protocolVersion %d (want %d)", entry.ProtocolVersion, ProtocolVersionV2)
		}
		if rt := strings.TrimSpace(entry.Runtime); rt != "" && !isValidPluginRuntime(rt) {
			return fmt.Errorf("market: unsupported plugin runtime %q", entry.Runtime)
		}
	}
	if !validEntryID(entry.ID) {
		return fmt.Errorf("market: unsafe entry id %q", entry.ID)
	}
	if existing, ok := s.ListInstalled()[entry.ID]; ok && existing.EffectiveSourceID() != entry.EffectiveSourceID() {
		owner := strings.TrimSpace(existing.SourceName)
		if owner == "" {
			owner = existing.EffectiveSourceID()
		}
		return fmt.Errorf("条目 %q 已由来源「%s」安装，请先卸载后再从当前来源安装", entry.ID, owner)
	}
	return nil
}

func downloadPackage(ctx context.Context, client *Client, entry Entry) ([]byte, error) {
	u, err := AllowedURLForBase(entry.BuildURL, client.allowLoopback)
	if err != nil {
		return nil, err
	}
	raw, err := client.fetchBytes(ctx, u, maxPackageBytes, packageTimeout)
	if err != nil {
		return nil, fmt.Errorf("下载包失败：%w", err)
	}
	if entry.BuildSize > 0 && int64(len(raw)) != entry.BuildSize {
		return nil, fmt.Errorf("安装包大小校验失败：预期 %d 字节，实际 %d 字节", entry.BuildSize, len(raw))
	}
	sum := sha256.Sum256(raw)
	actualHex := hex.EncodeToString(sum[:])
	if want := strings.ToLower(strings.TrimSpace(entry.BuildSHA256)); want == "" || actualHex != want {
		return nil, fmt.Errorf("安装包 SHA-256 校验失败：预期 %s，实际 %s", want, actualHex)
	}
	return raw, nil
}

// reviewStagedPlugin 完整校验暂存的插件，并算出要不要用户同意、和上次比多了哪些权限、市场页漏写了哪些。
func (s *Store) reviewStagedPlugin(st *StagedInstall) error {
	official := st.Entry.IsOfficial()
	if err := validateStagedPluginDir(st.dir, st.Entry.ID, official); err != nil {
		return err
	}
	s.mu.Lock()
	verify := s.verifyPlugin
	s.mu.Unlock()
	if verify == nil {
		return errors.New("market: plugin verifier unavailable")
	}
	origin := OriginMarket
	if !official {
		origin = OriginCommunity
	}
	installed, isUpdate := s.ListInstalled()[st.Entry.ID]
	st.IsUpdate = isUpdate
	pkg, err := verify(st.dir, origin)
	if err != nil {
		if isUpdate {
			return locales.Wrap(locales.ExtMarketUpdateVerifyFailed(err.Error()), err)
		}
		return locales.Wrap(locales.ExtMarketInstallVerifyFailed(err.Error()), err)
	}
	st.Package = pkg
	if official {
		return nil
	}

	st.MissingFromIndex = pkg.Permissions.MissingFromIndex(st.Entry.Permissions)
	if !isUpdate {
		st.NeedsReview = true
		return nil
	}
	approved, known := approvedPermissions(installed, verify)
	if !known {
		// 旧版本读不出权限时没有比较的依据，按首次安装重新确认。
		st.NeedsReview = true
		return nil
	}
	st.Added = pkg.Permissions.AddedSince(approved)
	st.NeedsReview = len(st.Added.Labels()) > 0
	return nil
}

// approvedPermissions 返回用户上次同意的权限；这个字段出现之前装的插件没有记录，改用磁盘上旧版本清单里的权限。
// 那时的确认框没有环境变量这一项，所以不把旧清单里的 env 当成同意过。
func approvedPermissions(installed InstalledItem, verify PluginVerifier) (PluginPermissions, bool) {
	if installed.Permissions != nil {
		return *installed.Permissions, true
	}
	old, err := verify(installed.Dir, OriginCommunity)
	if err != nil {
		return PluginPermissions{}, false
	}
	old.Permissions.Env = nil
	return old.Permissions, true
}

// removeStaleStaging 清掉以前异常退出留下的暂存目录；清不掉只记日志，不挡这次安装。
func (s *Store) removeStaleStaging() {
	dirs, err := filepath.Glob(filepath.Join(s.rootDir, stagingPrefix+"*"))
	if err != nil {
		return
	}
	for _, dir := range dirs {
		info, err := os.Lstat(dir)
		if err != nil || time.Since(info.ModTime()) < staleStagingAge {
			continue
		}
		if err := os.RemoveAll(dir); err != nil {
			log.Printf("plume: remove stale market staging dir failed: %v", err)
		}
	}
}
