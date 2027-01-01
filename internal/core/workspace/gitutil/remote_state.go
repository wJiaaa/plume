// remote_state.go 实现 Git 远端状态分类、进行中操作检测以及仓库初始化与拉取/推送/获取操作。
package gitutil

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"plume/internal/infra/locales"
	"plume/internal/infra/platform"
)

// RemoteState 描述当前检出与远端跟踪分支的关系，供同步行按钮与空态文案统一消费。
type RemoteState string

// RemoteTracking 等常量枚举当前 Git 分支与上游远端分支的同步跟踪状态。
const (
	RemoteTracking   RemoteState = "tracking"
	RemoteNoUpstream RemoteState = "no-upstream"
	RemoteNone       RemoteState = "none"
	RemoteDetached   RemoteState = "detached"
	RemoteNoCommits  RemoteState = "no-commits"
	RemoteInProgress RemoteState = "in-progress"
)

const (
	remoteOpTimeout    = 60 * time.Second
	remoteFetchTimeout = 30 * time.Second
)

// classifyRemote 按固定优先级判定仓库与远端关系（对齐 Electron remote-state.ts）：
// 半路操作优先于游离 HEAD，无提交优先于无上游/无远端。
func classifyRemote(header, branch, upstream, operation string, remotes []string) (RemoteState, string) {
	if operation != "" {
		return RemoteInProgress, ""
	}
	if branch == "" {
		return RemoteDetached, ""
	}
	if strings.HasPrefix(header, "No commits yet") || strings.HasPrefix(header, "Initial commit") {
		return RemoteNoCommits, ""
	}
	if upstream != "" {
		return RemoteTracking, remoteOfUpstream(upstream, remotes)
	}
	if len(remotes) == 0 {
		return RemoteNone, ""
	}
	return RemoteNoUpstream, defaultRemote(remotes)
}

func remoteOfUpstream(upstream string, remotes []string) string {
	best := ""
	for _, r := range remotes {
		if upstream == r || strings.HasPrefix(upstream, r+"/") {
			if len(r) > len(best) {
				best = r
			}
		}
	}
	return best
}

func defaultRemote(remotes []string) string {
	if len(remotes) == 0 {
		return ""
	}
	if len(remotes) == 1 {
		return remotes[0]
	}
	for _, r := range remotes {
		if r == "origin" {
			return r
		}
	}
	return ""
}

func operationInProgress(ctx context.Context, root string) string {
	reported, err := runGit(ctx, root, "rev-parse", "--git-dir")
	if err != nil {
		return ""
	}
	dir := strings.TrimSpace(reported)
	if dir == "" {
		return ""
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(root, dir)
	}
	exists := func(name string) bool {
		_, statErr := os.Stat(filepath.Join(dir, name))
		return statErr == nil
	}
	switch {
	case exists("rebase-merge") || exists("rebase-apply"):
		return "rebase"
	case exists("MERGE_HEAD"):
		return "merge"
	case exists("CHERRY_PICK_HEAD"):
		return "cherry-pick"
	case exists("REVERT_HEAD"):
		return "revert"
	case exists("BISECT_LOG"):
		return "bisect"
	default:
		return ""
	}
}

func remoteNames(ctx context.Context, root string) []string {
	out, err := runGit(ctx, root, "remote")
	if err != nil {
		return nil
	}
	var res []string
	for _, line := range strings.Split(out, "\n") {
		if name := strings.TrimSpace(line); name != "" {
			res = append(res, name)
		}
	}
	return res
}

func symbolicBranch(ctx context.Context, root string) string {
	out, err := runGit(ctx, root, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func shortHeadSHA(ctx context.Context, root string) string {
	out, err := runGit(ctx, root, "rev-parse", "--short", "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func unpushedWithoutUpstream(ctx context.Context, root, remote, branch string) *int {
	if remote == "" || branch == "" {
		return nil
	}
	if _, err := runGit(ctx, root, "rev-parse", "--verify", "--quiet", "refs/remotes/"+remote+"/"+branch); err != nil {
		return nil
	}
	out, err := runGit(ctx, root, "rev-list", "--count", "--", remote+"/"+branch+"..HEAD")
	if err != nil {
		return nil
	}
	n, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil {
		return nil
	}
	return &n
}

func originDefaultBranch(ctx context.Context, root, remote string) string {
	if remote == "" {
		remote = "origin"
	}
	out, err := runGit(ctx, root, "symbolic-ref", "--quiet", "refs/remotes/"+remote+"/HEAD")
	if err != nil {
		return ""
	}
	ref := strings.TrimSpace(out)
	prefix := "refs/remotes/" + remote + "/"
	if !strings.HasPrefix(ref, prefix) {
		return ""
	}
	return strings.TrimPrefix(ref, prefix)
}

func buildGitRemoteCommand(runCtx context.Context, dir string, fullArgs []string) *exec.Cmd {
	cmd := exec.CommandContext(runCtx, "git", fullArgs...)
	platform.ConfigureProcessGroup(cmd)
	cmd.Dir = dir
	cmd.Env = cleanGitEnv(false)
	return cmd
}

func runGitRemote(ctx context.Context, dir string, timeout time.Duration, args ...string) (string, error) {
	if strings.TrimSpace(dir) == "" {
		return "", errors.New(locales.GitErrEmptyDir())
	}
	if ctx == nil {
		ctx = context.Background()
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	// 复用与 fetch 同源的恶意远端配置阻断、静态基线压空（含 hooks/LFS/GPG/子模块递归）与动态驱动压空，
	// 同时保留用户全局 credential.helper，并由 dynamicDriverDisableArgsForRemote 阻断局部 credential.helper 与 core.askPass。
	dyn, err := dynamicDriverDisableArgsForRemote(runCtx, dir)
	if err != nil {
		return "", err
	}
	fullArgs := append([]string{"--no-pager"}, safeRemoteBaseConfigArgs...)
	fullArgs = append(fullArgs, dyn...)
	fullArgs = append(fullArgs, args...)
	cmd := buildGitRemoteCommand(runCtx, dir, fullArgs)
	var out, stderr bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return "", context.Canceled
		}
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return "", context.DeadlineExceeded
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("%s", msg)
	}
	return out.String(), nil
}

// InitRepo 在指定目录初始化一个新的 Git 仓库。
func InitRepo(ctx context.Context, dir string) error {
	_, err := runGitMutation(ctx, dir, "init")
	return err
}

// Pull 使用 --ff-only 拉取上游更新，避免按钮触发隐式合并提交或冲突残留。
func Pull(ctx context.Context, root string) error {
	_, err := runGitRemote(ctx, root, remoteOpTimeout, "pull", "--ff-only")
	return err
}

// 远端推送前置条件失败时的结构化哨兵错误（供 L3 按 locales 映射为多语文案）。
var (
	// ErrNotOnBranch 表示当前处于游离 HEAD 状态，未检出任何本地分支。
	ErrNotOnBranch = errors.New("gitutil: not_on_branch")
	// ErrNoRemoteConfigured 表示当前仓库尚未配置任何远端。
	ErrNoRemoteConfigured = errors.New("gitutil: no_remote_configured")
	// ErrMultipleRemotesNoUpstream 表示存在多个远端且当前分支尚未绑定上游跟踪分支。
	ErrMultipleRemotesNoUpstream = errors.New("gitutil: multiple_remotes_no_upstream")
)

// Push 推送当前分支；首次推送无上游分支时自动带 -u 绑定默认远端。
func Push(ctx context.Context, root string) error {
	branch := symbolicBranch(ctx, root)
	if branch == "" {
		return ErrNotOnBranch
	}
	if _, err := runGit(ctx, root, "rev-parse", "--abbrev-ref", "@{upstream}"); err == nil {
		_, err = runGitRemote(ctx, root, remoteOpTimeout, "push")
		return err
	}
	remotes := remoteNames(ctx, root)
	remote := defaultRemote(remotes)
	if remote == "" {
		if len(remotes) == 0 {
			return ErrNoRemoteConfigured
		}
		return ErrMultipleRemotesNoUpstream
	}
	_, err := runGitRemote(ctx, root, remoteOpTimeout, "push", "-u", "--", remote, branch)
	return err
}

// Fetch 向远端安全刷新跟踪分支引用（复用 0-click 防护配置与环境变量隔离）；无远端时直接返回 nil。
func Fetch(ctx context.Context, root string) error {
	return runGitFetchSafe(ctx, root, remoteFetchTimeout)
}

func upstreamDistance(ctx context.Context, root string) (upstream string, ahead, behind int) {
	up, err := runGit(ctx, root, "rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{upstream}")
	if err != nil {
		return "", 0, 0
	}
	up = strings.TrimSpace(up)
	if up == "" {
		return "", 0, 0
	}
	counts, err := runGit(ctx, root, "rev-list", "--left-right", "--count", "HEAD...@{upstream}")
	if err != nil {
		return "", 0, 0
	}
	parts := strings.Fields(counts)
	if len(parts) != 2 {
		return "", 0, 0
	}
	a, err1 := strconv.Atoi(parts[0])
	b, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		return "", 0, 0
	}
	return up, a, b
}

// RemoteDistance 描述静默拉取后刷新得到的上游跟踪分支与领先/落后提交计数。
type RemoteDistance struct {
	Upstream string
	Ahead    int
	Behind   int
}

const (
	defaultSilentFetchMinInterval = 60 * time.Second
	defaultSilentFetchBaseBackoff = 30 * time.Second
	defaultSilentFetchMaxBackoff  = 10 * time.Minute
)

type silentFetchEntry struct {
	inFlight    bool
	failures    int
	nextAllowed time.Time
}

// silentFetchTracker 按仓库根路径执行单飞节流与失败指数退避的后台静默 fetch。
type silentFetchTracker struct {
	mu          sync.Mutex
	entries     map[string]*silentFetchEntry
	minInterval time.Duration
	baseBackoff time.Duration
	maxBackoff  time.Duration
	now         func() time.Time
	fetchFn     func(ctx context.Context, root string) error
	distanceFn  func(ctx context.Context, root string) (string, int, int)
}

// newSilentFetchTracker 构造带节流间隔与失败退避上限的静默 fetch 追踪器。
func newSilentFetchTracker(minInterval, baseBackoff, maxBackoff time.Duration) *silentFetchTracker {
	if minInterval <= 0 {
		minInterval = defaultSilentFetchMinInterval
	}
	if baseBackoff <= 0 {
		baseBackoff = defaultSilentFetchBaseBackoff
	}
	if maxBackoff < baseBackoff {
		maxBackoff = max(defaultSilentFetchMaxBackoff, baseBackoff)
	}
	return &silentFetchTracker{
		entries:     map[string]*silentFetchEntry{},
		minInterval: minInterval,
		baseBackoff: baseBackoff,
		maxBackoff:  maxBackoff,
		now:         time.Now,
		fetchFn:     Fetch,
		distanceFn:  upstreamDistance,
	}
}

// Fetch 在未处于节流/退避窗口且无同仓库在途请求时执行可取消静默 fetch，仅成功时返回最新 ahead/behind。
func (t *silentFetchTracker) Fetch(ctx context.Context, root string) (RemoteDistance, bool) {
	if t == nil || strings.TrimSpace(root) == "" {
		return RemoteDistance{}, false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return RemoteDistance{}, false
	}
	key := filepath.Clean(root)
	nowFn := t.now
	if nowFn == nil {
		nowFn = time.Now
	}

	t.mu.Lock()
	ent := t.entries[key]
	if ent == nil {
		ent = &silentFetchEntry{}
		t.entries[key] = ent
	}
	now := nowFn()
	if ent.inFlight || (!ent.nextAllowed.IsZero() && now.Before(ent.nextAllowed)) {
		t.mu.Unlock()
		return RemoteDistance{}, false
	}
	ent.inFlight = true
	t.mu.Unlock()

	err := t.fetchFn(ctx, key)
	if err != nil {
		t.mu.Lock()
		ent.inFlight = false
		if !errors.Is(err, context.Canceled) && ctx.Err() == nil {
			ent.failures++
			backoff := t.baseBackoff
			for i := 1; i < ent.failures && backoff < t.maxBackoff; i++ {
				backoff *= 2
				if backoff > t.maxBackoff {
					backoff = t.maxBackoff
				}
			}
			ent.nextAllowed = nowFn().Add(backoff)
		}
		t.mu.Unlock()
		return RemoteDistance{}, false
	}

	up, ahead, behind := t.distanceFn(ctx, key)
	t.mu.Lock()
	ent.inFlight = false
	ent.failures = 0
	ent.nextAllowed = nowFn().Add(t.minInterval)
	t.mu.Unlock()
	return RemoteDistance{Upstream: up, Ahead: ahead, Behind: behind}, true
}

var defaultSilentFetcher = newSilentFetchTracker(
	defaultSilentFetchMinInterval,
	defaultSilentFetchBaseBackoff,
	defaultSilentFetchMaxBackoff,
)

// SilentFetch 对指定仓库执行带节流与退避的可取消后台静默 fetch，失败静默返回 ok=false。
func SilentFetch(ctx context.Context, root string) (RemoteDistance, bool) {
	return defaultSilentFetcher.Fetch(ctx, root)
}
