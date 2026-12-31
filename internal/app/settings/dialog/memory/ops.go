// ops.go 封装记忆存储读写、开关持久化、新增用户记忆、二次确认清空与路径/时间格式化辅助。
package memory

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"plume/internal/infra/locales"
	"runtime"
	"strings"
	"sync"
	"time"

	corememory "plume/internal/core/commands/memory"
)

func loadInitial(st *State, host Host) {
	wsRoot, _ := activeWorkspace(st, host)
	var rootDir string
	if host.Store != nil {
		rootDir = host.Store.RootDir()
	}
	key := rootDir + "|" + wsRoot
	if st.LoadedKey == key {
		return
	}
	reloadFields(st, host)
}

func reloadFields(st *State, host Host) {
	if st == nil {
		return
	}
	wsRoot, _ := activeWorkspace(st, host)
	var rootDir string
	if host.Store != nil {
		rootDir = host.Store.RootDir()
	}
	st.LoadedKey = rootDir + "|" + wsRoot
	st.LoadError = ""
	st.RawCWD = wsRoot
	st.IsWorktree = false
	st.HasProject = false
	st.Project = corememory.ProjectMemory{}

	if host.Store == nil {
		st.Settings = corememory.DefaultSettings()
		st.UserEntries = nil
		return
	}

	cfg, err := host.Store.Settings()
	if err != nil {
		st.LoadError = err.Error()
		st.Settings = corememory.DefaultSettings()
	} else {
		st.Settings = cfg
	}

	users, uErr := host.Store.ListUserEntries()
	if uErr != nil && st.LoadError == "" {
		st.LoadError = uErr.Error()
	}
	st.UserEntries = users

	if wsRoot != "" {
		pm, pErr := host.Store.LoadProjectMemory(wsRoot)
		if pErr != nil {
			if st.LoadError == "" {
				st.LoadError = pErr.Error()
			}
			return
		}
		st.Project = pm
		st.HasProject = true
		absRaw, aErr := filepath.Abs(wsRoot)
		if aErr != nil {
			absRaw = filepath.Clean(wsRoot)
		}
		if realRaw, rErr := filepath.EvalSymlinks(absRaw); rErr == nil {
			absRaw = filepath.Clean(realRaw)
		}
		st.IsWorktree = pm.CanonicalPath != "" && !sameCanonicalPath(absRaw, pm.CanonicalPath)
	}
}

// Reload 从 corememory.Store 刷新 3 开关、用户记忆条目与主仓项目双源记忆文件，并通知界面刷新。
func Reload(st *State, host Host) {
	if st == nil {
		return
	}
	reloadFields(st, host)
	st.notifyPage()
}

func sameCanonicalPath(a, b string) bool {
	ca, cb := filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

// SaveSettings 持久化 3 个独立记忆开关并通知宿主。
func SaveSettings(st *State, host Host, next corememory.Settings) error {
	if st == nil {
		return nil
	}
	st.ActionError = ""
	if host.Store == nil {
		st.ActionError = locales.MemStoreUnavailable()
		st.notifyPage()
		return errors.New(st.ActionError)
	}
	if err := host.Store.SaveSettings(next); err != nil {
		st.ActionError = err.Error()
		st.notifyPage()
		return err
	}
	st.Settings = next
	st.notifyPage()
	if host.OnSettingsChanged != nil {
		host.OnSettingsChanged(next)
	}
	if host.OnChanged != nil {
		host.OnChanged()
	}
	return nil
}

// AddUserMemory 添加一条全局用户记忆（自动脱敏防重）并刷新列表。
func AddUserMemory(st *State, host Host) error {
	if st == nil {
		return nil
	}
	st.ActionError = ""
	if host.Store == nil {
		st.ActionError = locales.MemStoreUnavailable()
		st.notifyPage()
		return errors.New(st.ActionError)
	}
	draft := strings.TrimSpace(st.NewUserDraft)
	if draft == "" {
		return nil
	}
	if _, err := host.Store.AddUserEntry(draft); err != nil {
		st.ActionError = err.Error()
		st.notifyPage()
		return err
	}
	st.NewUserDraft = ""
	st.FocusField = ""
	if st.newUserDraftSig != nil {
		st.newUserDraftSig.Set("")
	}
	if st.focusSig != nil {
		st.focusSig.Set("")
	}
	Reload(st, host)
	if host.OnChanged != nil {
		host.OnChanged()
	}
	return nil
}

// clearRequest 把清空目标换成统一的删除请求，让四个按钮和单条删除走同一条撤销路径。
func clearRequest(target ClearTarget) (corememory.DeleteMemoryRequest, bool) {
	req := corememory.DeleteMemoryRequest{
		Scope:      corememory.ScopeProject,
		ProjectCWD: target.Workspace,
		Confirmed:  true,
	}
	switch target.Kind {
	case ClearKindUserAll:
		req.Scope, req.ProjectCWD = corememory.ScopeUser, ""
	case ClearKindLearned:
		req.Kinds = []corememory.EntryKind{corememory.KindLesson, corememory.KindConvention}
	case ClearKindSummary:
		req.Kinds = []corememory.EntryKind{corememory.KindSummary}
	case ClearKindProjectAll:
		req.RemoveProjectDir = true
	default:
		return corememory.DeleteMemoryRequest{}, false
	}
	return req, true
}

// ExecuteClear 执行用户已在二次确认弹窗中确认的清空/删除记忆文件操作（显式 confirmed=true）。
// 当宿主注入 RunAsync 时在后台协程执行磁盘写盘并通过 clearOpGen 世代守卫回流主线程，避免卡顿与重入；
// 未注入 RunAsync 时同步内联执行以兼容无头单测。
func ExecuteClear(st *State, host Host) error {
	if st == nil || st.ClearTarget == nil || st.ClearBusy {
		return nil
	}
	target := *st.ClearTarget
	st.setClearTarget(nil)
	st.ActionError = ""
	if host.Store == nil {
		st.ActionError = locales.MemStoreUnavailable()
		st.notifyPage()
		return errors.New(st.ActionError)
	}

	st.ClearBusy = true
	gen := st.clearOpGen + 1
	st.clearOpGen = gen
	st.notifyPage()

	// 闭包仅捕获线程安全的 Store 与值拷贝后的 target，严禁在后台协程访问可变 UI 状态 st。
	store := host.Store
	work := func() error {
		req, ok := clearRequest(target)
		if !ok {
			return nil
		}
		_, err := store.DeleteMemory(context.Background(), req)
		return err
	}
	onDone := func(err error) {
		// 仅接受与当前世代号匹配的回流结果，丢弃页面重置前已过期的后台清空回调。
		if st.clearOpGen != gen {
			return
		}
		st.ClearBusy = false
		if err != nil {
			st.ActionError = err.Error()
		}
		// 出错时可能已经删掉一部分，因此无论成败都按磁盘现状刷新列表。
		Reload(st, host)
		if err == nil && host.OnChanged != nil {
			host.OnChanged()
		}
	}

	if host.RunAsync != nil {
		host.RunAsync(work, onDone)
		return nil
	}
	err := work()
	onDone(err)
	return err
}

func formatUserMemoryContent(entries []corememory.UserEntry) string {
	if len(entries) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("# User Memory\n\n")
	for _, e := range entries {
		b.WriteString("- ")
		b.WriteString(e.Content)
		b.WriteByte('\n')
	}
	return strings.TrimSpace(b.String())
}

func userLatestPromptedAt(entries []corememory.UserEntry) int64 {
	var latest int64
	for _, e := range entries {
		if e.LastPromptedAt > latest {
			latest = e.LastPromptedAt
		}
	}
	return latest
}

func formatTimestamp(ms int64, emptyText string) string {
	if ms <= 0 {
		return emptyText
	}
	return time.UnixMilli(ms).Local().Format("2006-01-02 15:04")
}

var (
	cachedHomeOnce sync.Once
	cachedHomeDir  string
)

func compactDisplayPath(raw string) string {
	clean := strings.TrimSpace(raw)
	if clean == "" {
		return ""
	}
	cachedHomeOnce.Do(func() {
		if h, err := os.UserHomeDir(); err == nil {
			cachedHomeDir = filepath.Clean(h)
		}
	})
	clean = filepath.Clean(clean)
	if cachedHomeDir != "" {
		if clean == cachedHomeDir {
			return "~"
		}
		prefix := cachedHomeDir + string(filepath.Separator)
		if strings.HasPrefix(clean, prefix) {
			return "~" + string(filepath.Separator) + strings.TrimPrefix(clean, prefix)
		}
	}
	return clean
}
