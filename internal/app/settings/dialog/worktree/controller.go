// controller.go 实现工作树设置页的直连协调器状态管理、聚焦草稿保护、串行乐观配置提交与异步列表/清理/移除执行器。
package worktree

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	wt "plume/internal/core/workspace/gitutil/worktree"
	"plume/internal/infra/locales"
)

type settingsViewState struct {
	owner *State
	host  Host

	// 主线程独占状态（严禁加锁）。
	disposed      bool
	cfgReqGen     uint64
	listReqGen    uint64
	cfg           wt.Config
	committedCfg  wt.Config
	pendingMuts   []func(*wt.Config)
	resolvedRoot  string
	items         []ManagedItem
	rootFocused   bool
	keepFocused   bool
	rootInput     ui.Element
	keepInput     ui.Element
	deleteConfirm *ManagedItem
	cleanConfirm  *settingsCleanSnapshot

	revSig          *ui.Signal[uint64]
	overlayRev      *ui.Signal[uint64]
	rootSig         *ui.Signal[string]
	keepSig         *ui.Signal[string]
	fetchSig        *ui.Signal[bool]
	autoCleanSig    *ui.Signal[bool]
	resolvedRootSig *ui.Signal[string]
	savingSig       *ui.Signal[bool]
	loadingListSig  *ui.Signal[bool]
	cleaningSig     *ui.Signal[bool]
	rowBusySig      *ui.Signal[string]
}

func newSettingsViewState(owner *State, host Host) *settingsViewState {
	initCfg := wt.Config{KeepLimit: defaultKeepLimit}
	return &settingsViewState{
		owner:           owner,
		host:            host,
		cfg:             initCfg,
		committedCfg:    initCfg,
		revSig:          ui.NewSignal[uint64](0),
		overlayRev:      ui.NewSignal[uint64](0),
		rootSig:         ui.NewSignal(""),
		keepSig:         ui.NewSignal(strconv.Itoa(defaultKeepLimit)),
		fetchSig:        ui.NewSignal(false),
		autoCleanSig:    ui.NewSignal(false),
		resolvedRootSig: ui.NewSignal(""),
		savingSig:       ui.NewSignal(false),
		loadingListSig:  ui.NewSignal(false),
		cleaningSig:     ui.NewSignal(false),
		rowBusySig:      ui.NewSignal(""),
	}
}

func (st *settingsViewState) baseCtx() context.Context {
	if st.host.BaseCtx != nil {
		if ctx := st.host.BaseCtx(); ctx != nil {
			return ctx
		}
	}
	return context.Background()
}

func (st *settingsViewState) runAsync(work func() error, onDone func(error)) {
	if work == nil {
		return
	}
	if st.host.RunAsync != nil {
		st.host.RunAsync(work, onDone)
		return
	}
	err := work()
	if onDone != nil {
		onDone(err)
	}
}

func (st *settingsViewState) notifyToast(level, title, body string) {
	if st.host.NotifyToast != nil && strings.TrimSpace(title) != "" {
		st.host.NotifyToast(level, title, body)
	}
}

func (st *settingsViewState) bumpRev() {
	st.revSig.Set(st.revSig.Peek() + 1)
}

func (st *settingsViewState) bumpOverlay() {
	st.overlayRev.Set(st.overlayRev.Peek() + 1)
	if st.owner != nil {
		st.owner.bumpOverlay()
	}
}

func (st *settingsViewState) applyConfig(cfg wt.Config, resolvedRoot string) {
	if cfg.KeepLimit <= 0 {
		cfg.KeepLimit = defaultKeepLimit
	}
	st.committedCfg = cfg
	if rr := strings.TrimSpace(resolvedRoot); rr != "" {
		st.resolvedRoot = rr
		if st.resolvedRootSig.Peek() != rr {
			st.resolvedRootSig.Set(rr)
		}
	}
	// 保存进行中或尚有待提交队列时保留用户已触发的乐观状态，防止后台工作区信号覆盖未落盘切换。
	if st.savingSig.Peek() || len(st.pendingMuts) > 0 {
		return
	}
	st.syncConfigUI(cfg)
}

func (st *settingsViewState) syncConfigUI(cfg wt.Config) {
	if cfg.KeepLimit <= 0 {
		cfg.KeepLimit = defaultKeepLimit
	}
	st.cfg = cfg
	// 刷新时严格保护当前聚焦输入草稿，避免后台刷新覆盖用户正在编辑的文本。
	if !st.rootFocused && st.rootSig.Peek() != cfg.RootDir {
		st.rootSig.Set(cfg.RootDir)
	}
	keepText := strconv.Itoa(cfg.KeepLimit)
	if !st.keepFocused && st.keepSig.Peek() != keepText {
		st.keepSig.Set(keepText)
	}
	if st.fetchSig.Peek() != cfg.FetchFirst {
		st.fetchSig.Set(cfg.FetchFirst)
	}
	if st.autoCleanSig.Peek() != cfg.AutoClean {
		st.autoCleanSig.Set(cfg.AutoClean)
	}
	st.bumpRev()
}

func (st *settingsViewState) loadConfig() {
	coord := st.host.Worktree
	if st.disposed || coord == nil {
		return
	}
	st.cfgReqGen++
	gen := st.cfgReqGen
	var (
		cfg          wt.Config
		resolvedRoot string
	)
	st.runAsync(func() error {
		loaded, err := coord.Config()
		if err != nil {
			return err
		}
		cfg = loaded
		resolvedRoot = coord.ResolvedRootDir(loaded)
		return nil
	}, func(err error) {
		if st.disposed || gen != st.cfgReqGen || err != nil {
			return
		}
		st.applyConfig(cfg, resolvedRoot)
	})
}

func (st *settingsViewState) loadList(refresh bool) {
	coord := st.host.Worktree
	if st.disposed || coord == nil {
		return
	}
	st.listReqGen++
	gen := st.listReqGen
	st.loadingListSig.Set(true)

	// 在 UI 主线程先行快照项目展示名，避免后台协程反向访问主线程项目表。
	var projNames map[string]string
	if st.host.ProjectNames != nil {
		projNames = st.host.ProjectNames()
	}
	ctx := st.baseCtx()
	activeFn := st.host.ActiveSessionIDs

	var (
		items        []ManagedItem
		cfg          wt.Config
		resolvedRoot string
	)
	st.runAsync(func() error {
		loadedCfg, err := coord.Config()
		if err != nil {
			return err
		}
		list := coord.CachedManaged()
		if refresh || list == nil {
			active := map[string]bool{}
			if activeFn != nil {
				active = activeFn(ctx)
			}
			list, err = coord.RefreshManaged(ctx, active)
			if err != nil {
				return err
			}
		}
		out := make([]ManagedItem, 0, len(list))
		for _, it := range list {
			out = append(out, ManagedItem{
				ManagedWorktree: it,
				ProjectName:     strings.TrimSpace(projNames[it.Record.Project]),
			})
		}
		items = out
		cfg = loadedCfg
		resolvedRoot = coord.ResolvedRootDir(loadedCfg)
		return nil
	}, func(err error) {
		if st.disposed || gen != st.listReqGen {
			return
		}
		st.loadingListSig.Set(false)
		if err != nil {
			st.notifyToast("error", locales.WtRefusedFailed(err.Error()), "")
			return
		}
		st.items = items
		if cfg.KeepLimit > 0 || cfg.RootDir != "" || resolvedRoot != "" {
			st.applyConfig(cfg, resolvedRoot)
			return
		}
		st.bumpRev()
	})
}

// mutateConfig 乐观更新界面并串行合批提交配置变更，确保连续切换多个开关时不会丢弃后一次修改。
func (st *settingsViewState) mutateConfig(mut func(*wt.Config)) {
	if st.disposed || st.host.Worktree == nil || mut == nil {
		return
	}
	next := st.cfg
	mut(&next)
	next.KeepLimit = clampKeepLimit(next.KeepLimit)
	st.syncConfigUI(next)
	st.pendingMuts = append(st.pendingMuts, mut)
	if st.savingSig.Peek() {
		return
	}
	st.flushPendingSaves()
}

func (st *settingsViewState) flushPendingSaves() {
	coord := st.host.Worktree
	if st.disposed || coord == nil || st.savingSig.Peek() || len(st.pendingMuts) == 0 {
		return
	}
	batch := st.pendingMuts
	st.pendingMuts = nil
	next := st.committedCfg
	for _, mut := range batch {
		mut(&next)
	}
	norm := next.Normalize()
	norm.KeepLimit = clampKeepLimit(norm.KeepLimit)
	st.savingSig.Set(true)

	var resolvedRoot string
	st.runAsync(func() error {
		if err := coord.SaveConfig(norm); err != nil {
			return err
		}
		resolvedRoot = coord.ResolvedRootDir(norm)
		return nil
	}, func(err error) {
		if st.disposed {
			return
		}
		st.savingSig.Set(false)
		if err != nil {
			st.notifyToast("error", locales.WtRefusedFailed(err.Error()), "")
			if len(st.pendingMuts) > 0 {
				st.flushPendingSaves()
				return
			}
			st.syncConfigUI(st.committedCfg)
			return
		}
		st.committedCfg = norm
		if rr := strings.TrimSpace(resolvedRoot); rr != "" {
			st.resolvedRoot = rr
			if st.resolvedRootSig.Peek() != rr {
				st.resolvedRootSig.Set(rr)
			}
		}
		if st.host.OnMutated != nil {
			st.host.OnMutated("")
		}
		if len(st.pendingMuts) > 0 {
			st.flushPendingSaves()
			return
		}
		st.syncConfigUI(st.committedCfg)
	})
}

func (st *settingsViewState) saveConfigRootDir(raw string) {
	dir := strings.TrimSpace(raw)
	st.mutateConfig(func(c *wt.Config) { c.RootDir = dir })
}

func (st *settingsViewState) saveConfigKeepLimit(val int) {
	clamped := clampKeepLimit(val)
	st.mutateConfig(func(c *wt.Config) { c.KeepLimit = clamped })
}

func (st *settingsViewState) commitKeepDraft(raw string) {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		keepText := strconv.Itoa(st.cfg.KeepLimit)
		if st.keepSig.Peek() != keepText {
			st.keepSig.Set(keepText)
		}
		return
	}
	st.saveConfigKeepLimit(n)
}

func (st *settingsViewState) pickRootDir() {
	if st.disposed || st.host.PickRootDir == nil || st.savingSig.Peek() {
		return
	}
	st.host.PickRootDir(func(picked string, err error) {
		if st.disposed || err != nil {
			return
		}
		clean := strings.TrimSpace(picked)
		if clean == "" {
			return
		}
		st.rootFocused = false
		st.saveConfigRootDir(clean)
	})
}

func (st *settingsViewState) openCleanConfirmDialog() {
	if st.cleaningSig.Peek() {
		return
	}
	snap := settingsCleanSnapshot{total: len(st.items)}
	for _, it := range st.items {
		if it.Active {
			snap.active++
		}
		if isManagedItemDirty(it) {
			snap.dirty++
		}
	}
	st.deleteConfirm = nil
	st.cleanConfirm = &snap
	st.bumpOverlay()
}

func (st *settingsViewState) runManualClean() {
	coord := st.host.Worktree
	if st.disposed || coord == nil || st.cleaningSig.Peek() {
		return
	}
	st.cleaningSig.Set(true)
	ctx := st.baseCtx()
	activeFn := st.host.ActiveSessionIDs

	var res wt.CleanResult
	st.runAsync(func() error {
		active := map[string]bool{}
		if activeFn != nil {
			active = activeFn(ctx)
		}
		var err error
		res, err = coord.AutoClean(ctx, active, true)
		return err
	}, func(err error) {
		if st.disposed {
			return
		}
		st.cleaningSig.Set(false)
		if err != nil {
			st.notifyToast("error", locales.WtRefusedFailed(err.Error()), "")
			return
		}
		if st.host.OnMutated != nil {
			st.host.OnMutated("")
		}
		st.notifyToast("info", locales.WtSettingsCleanedToast(len(res.CleanedSessionIDs)), "")
		st.loadList(true)
	})
}

func (st *settingsViewState) runRemoveManaged(item ManagedItem) {
	coord := st.host.Worktree
	if st.disposed || coord == nil || item.SessionID == "" || st.rowBusySig.Peek() != "" {
		return
	}
	st.rowBusySig.Set(item.SessionID)
	ctx := st.baseCtx()
	isRunningFn := st.host.IsSessionRunning
	clearOnly := !item.Record.HasActiveWorktree() && strings.TrimSpace(item.Record.Error) != ""

	st.runAsync(func() error {
		if !clearOnly && isRunningFn != nil && isRunningFn(ctx, item.SessionID) {
			return wt.ErrSessionRunning
		}
		if clearOnly {
			return coord.ClearError(item.SessionID)
		}
		return coord.RemoveSafe(ctx, item.SessionID)
	}, func(err error) {
		if st.disposed {
			return
		}
		st.rowBusySig.Set("")
		if err != nil {
			msg := err.Error()
			if errors.Is(err, wt.ErrSessionRunning) {
				msg = locales.WtRefusedRunning()
			}
			st.notifyToast("error", locales.WtSettingsDeleteFailedToast(msg), "")
		} else {
			if st.host.OnMutated != nil {
				st.host.OnMutated(item.SessionID)
			}
			st.notifyToast("success", locales.WtSettingsDeleteSuccessToast(firstNonEmpty(item.Record.Branch, item.SessionID)), "")
		}
		st.loadList(true)
	})
}

func (st *settingsViewState) runRowReveal(sessionID string) {
	if sessionID == "" || st.host.RevealRoot == nil {
		return
	}
	if err := st.host.RevealRoot(sessionID); err != nil {
		st.notifyToast("error", locales.WtRevealFailed(err.Error()), "")
	}
}
