// state.go 定义「设置 › 个性化 › 记忆」的独立状态树、存储读写操作、二次确认删除执行与时间格式化辅助。
package memory

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit/modelpicker"
	corememory "plume/internal/core/commands/memory"
)

// State 维护记忆设置页的开关快照、用户与项目记忆文件快照、输入框 FocusBind 焦点、查看与删除确认弹窗状态。
type State struct {
	SelectedWorkspace string
	ProjectMenuOpen   bool
	ProjectAnchor     ui.Handle
	ModelMenuOpen     bool
	ModelAnchor       ui.Handle
	ModelPicker       modelpicker.State

	LoadedKey   string
	Settings    corememory.Settings
	UserEntries []corememory.UserEntry
	Project     corememory.ProjectMemory
	HasProject  bool
	IsWorktree  bool
	RawCWD      string
	LoadError   string
	ActionError string

	FocusField    string
	NewUserDraft  string
	NewUserHandle ui.Handle

	Preview     *PreviewFile
	ClearTarget *ClearTarget
}

// StateFor 惰性初始化并从 *any 槽位取回强类型 *State。
func StateFor(slot *any) *State {
	if slot == nil {
		return &State{Settings: corememory.DefaultSettings()}
	}
	if existing, ok := (*slot).(*State); ok && existing != nil {
		return existing
	}
	st := &State{Settings: corememory.DefaultSettings()}
	*slot = st
	return st
}

// SelectWorkspace 切换当前展示的项目工作区并失效缓存。
func (s *State) SelectWorkspace(rootPath string) {
	if s == nil {
		return
	}
	s.ProjectMenuOpen = false
	s.SelectedWorkspace = strings.TrimSpace(rootPath)
	s.LoadedKey = ""
	s.ActionError = ""
}

// Invalidate 失效磁盘快照缓存，使下次渲染重新加载设置与记忆文件。
func (s *State) Invalidate() {
	if s != nil {
		s.LoadedKey = ""
	}
}

// HasChildOverlay 报告当前是否打开了项目下拉、整理模型下拉、只读查看弹窗或删除二次确认弹窗。
func (s *State) HasChildOverlay() bool {
	if s == nil {
		return false
	}
	return s.ProjectMenuOpen || s.ModelMenuOpen || s.ModelPicker.Open || s.Preview != nil || s.ClearTarget != nil
}

// ResetOverlays 清理全部子浮层与输入框焦点。
func (s *State) ResetOverlays() {
	if s == nil {
		return
	}
	s.ProjectMenuOpen = false
	s.ModelMenuOpen = false
	s.ModelPicker.Close()
	s.Preview = nil
	s.ClearTarget = nil
	s.FocusField = ""
}

func activeWorkspace(st *State, host Host) (root, name string) {
	if st != nil && strings.TrimSpace(st.SelectedWorkspace) != "" {
		ws := strings.TrimSpace(st.SelectedWorkspace)
		for _, pr := range host.Projects {
			if pr.RootPath == ws {
				return ws, pr.Name
			}
		}
		return ws, filepath.Base(ws)
	}
	if ws := strings.TrimSpace(host.WorkspaceDir); ws != "" {
		for _, pr := range host.Projects {
			if pr.RootPath == ws {
				return ws, pr.Name
			}
		}
		return ws, filepath.Base(ws)
	}
	if len(host.Projects) > 0 {
		return strings.TrimSpace(host.Projects[0].RootPath), host.Projects[0].Name
	}
	return "", ""
}

func ensureLoaded(st *State, host Host) {
	wsRoot, _ := activeWorkspace(st, host)
	var rootDir string
	if host.Store != nil {
		rootDir = host.Store.RootDir()
	}
	key := rootDir + "|" + wsRoot
	if st.LoadedKey == key {
		return
	}
	Reload(st, host)
}

// Reload 从 corememory.Store 刷新 3 开关、用户记忆条目与主仓项目双源记忆文件。
func Reload(st *State, host Host) {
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
		st.ActionError = host.Labels.Resolve().StoreUnavailable
		return errors.New(st.ActionError)
	}
	if err := host.Store.SaveSettings(next); err != nil {
		st.ActionError = err.Error()
		return err
	}
	st.Settings = next
	if host.OnSettingsChanged != nil {
		host.OnSettingsChanged(next)
	}
	if host.OnChanged != nil {
		host.OnChanged()
	}
	return nil
}

// SelectSummarizeModel 更新记忆整理模型（空串表示跟随默认模型）并立即持久化到 memory.Settings。
func SelectSummarizeModel(st *State, host Host, modelID string) error {
	if st == nil {
		return nil
	}
	st.ModelMenuOpen = false
	st.ModelPicker.Close()
	next := st.Settings
	next.SummarizeModel = strings.TrimSpace(modelID)
	return SaveSettings(st, host, next)
}

func modelPickerOptions(models []ModelChoice) []modelpicker.Option {
	opts := make([]modelpicker.Option, 0, len(models))
	for _, mc := range models {
		id := strings.TrimSpace(mc.ID)
		if id == "" {
			continue
		}
		opts = append(opts, modelpicker.Option{
			ID:       id,
			ModelID:  strings.TrimSpace(mc.ModelID),
			Name:     strings.TrimSpace(mc.Name),
			Provider: strings.TrimSpace(mc.Provider),
			Window:   strings.TrimSpace(mc.Window),
		})
	}
	return opts
}

// AddUserMemory 添加一条全局用户记忆（自动脱敏防重）并刷新列表。
func AddUserMemory(st *State, host Host) error {
	if st == nil {
		return nil
	}
	st.ActionError = ""
	if host.Store == nil {
		st.ActionError = host.Labels.Resolve().StoreUnavailable
		return errors.New(st.ActionError)
	}
	draft := strings.TrimSpace(st.NewUserDraft)
	if draft == "" {
		return nil
	}
	if _, err := host.Store.AddUserEntry(draft); err != nil {
		st.ActionError = err.Error()
		return err
	}
	st.NewUserDraft = ""
	st.FocusField = ""
	Reload(st, host)
	if host.OnChanged != nil {
		host.OnChanged()
	}
	return nil
}

// ExecuteClear 执行用户已在二次确认弹窗中确认的清空/删除记忆文件操作（显式 confirmed=true）。
func ExecuteClear(st *State, host Host) error {
	if st == nil || st.ClearTarget == nil {
		return nil
	}
	target := *st.ClearTarget
	st.ClearTarget = nil
	st.ActionError = ""
	if host.Store == nil {
		st.ActionError = host.Labels.Resolve().StoreUnavailable
		return errors.New(st.ActionError)
	}

	var err error
	switch target.Kind {
	case ClearKindUserAll:
		entries, lErr := host.Store.ListUserEntries()
		if lErr != nil {
			err = lErr
			break
		}
		for _, e := range entries {
			if dErr := host.Store.DeleteUserEntry(e.ID, true); dErr != nil {
				err = dErr
				break
			}
		}
	case ClearKindLearned:
		pm, lErr := host.Store.LoadProjectMemory(target.Workspace)
		if lErr != nil {
			err = lErr
			break
		}
		for i := len(pm.LearnedEntries) - 1; i >= 0; i-- {
			if dErr := host.Store.DeleteLearnedEntry(target.Workspace, i, true); dErr != nil {
				err = dErr
				break
			}
		}
	case ClearKindSummary:
		err = host.Store.DiscardProjectSummary(target.Workspace, true)
	case ClearKindProjectAll:
		err = host.Store.ClearProjectMemory(target.Workspace, true)
	}
	if err != nil {
		st.ActionError = err.Error()
		return err
	}
	Reload(st, host)
	if host.OnChanged != nil {
		host.OnChanged()
	}
	return nil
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
