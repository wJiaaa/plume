// bots_memory.go 为 Bots 配置页读写智能体的长期记忆。核心按工作目录保存项目记忆，智能体的工作目录就是它自己的目录，
// 所以这里按私聊会话找到目录，再用核心记忆存储增删改；磁盘读写在后台协程，结果回到 UI 主线程。
package collab

import (
	"errors"
	"path/filepath"
	"strings"

	"plume/internal/app/state"
	viewsbots "plume/internal/app/state/extensions/views/collab/bots"
	"plume/internal/core/commands/memory"
)

var (
	errBotMemoryUnavailable = errors.New("memory store or bot folder is unavailable")
	errBotMemoryChanged     = errors.New("memory changed elsewhere, reload and try again")
)

// botMemory 执行一次记忆读写。改动成功后让同目录的会话（私聊和各群里的成员会话）解冻记忆快照，下一轮读到新内容。
func (h *Host) botMemory(sessionID string, op viewsbots.MemoryOp, done func(viewsbots.MemoryState, error)) {
	a := h.app
	store := botMemoryStore(a)
	sum, ok := a.FindSession(strings.TrimSpace(sessionID))
	cwd := strings.TrimSpace(sum.CWD)
	if store == nil || h.rt == nil || !ok || cwd == "" {
		done(viewsbots.MemoryState{}, errBotMemoryUnavailable)
		return
	}
	var related []string
	for _, s := range a.Sessions {
		if s.CWD != "" && filepath.Clean(s.CWD) == filepath.Clean(cwd) {
			related = append(related, s.ID)
		}
	}
	h.rt.Spawn(func() {
		err := applyBotMemoryOp(store, cwd, op)
		if err == nil && op.Kind != viewsbots.MemoryLoad {
			for _, id := range related {
				store.InvalidateSession(id)
			}
		}
		st, loadErr := loadBotMemory(store, cwd)
		if err == nil {
			err = loadErr
		}
		h.rt.Dispatch(func() { done(st, err) })
	})
}

func botMemoryStore(a *state.App) *memory.Store {
	if a == nil || a.RT == nil || a.RT.Ext == nil || a.RT.Ext.ExtBundle == nil {
		return nil
	}
	return a.RT.Ext.ExtBundle.Memory
}

func applyBotMemoryOp(store *memory.Store, cwd string, op viewsbots.MemoryOp) error {
	switch op.Kind {
	case viewsbots.MemoryAdd:
		_, err := store.Learn(memory.LearnInput{ProjectCWD: cwd, Entry: op.Text})
		return err
	case viewsbots.MemoryEdit:
		return editBotMemory(store, cwd, op)
	case viewsbots.MemoryDelete:
		if err := checkBotMemory(store, cwd, op); err != nil {
			return err
		}
		return store.DeleteLearnedEntry(cwd, op.Index, true)
	}
	return nil
}

// editBotMemory 用「先删旧条、再记新条」修改一条记忆：核心的按文本替换会命中第一条包含旧文本的记忆，可能改错条。
// 改过的这条因此排到最后；新内容记不进去时把旧条记回去，不丢数据。
func editBotMemory(store *memory.Store, cwd string, op viewsbots.MemoryOp) error {
	if err := checkBotMemory(store, cwd, op); err != nil {
		return err
	}
	if strings.TrimSpace(op.Text) == strings.TrimSpace(op.Old) {
		return nil
	}
	if err := store.DeleteLearnedEntry(cwd, op.Index, true); err != nil {
		return err
	}
	if _, err := store.Learn(memory.LearnInput{ProjectCWD: cwd, Entry: op.Text}); err != nil {
		_, _ = store.Learn(memory.LearnInput{ProjectCWD: cwd, Entry: op.Old})
		return err
	}
	return nil
}

// checkBotMemory 确认序号对应的仍是界面上那一条，防止智能体刚记了新条目导致删错。
func checkBotMemory(store *memory.Store, cwd string, op viewsbots.MemoryOp) error {
	pm, err := store.LoadProjectMemory(cwd)
	if err != nil {
		return err
	}
	if op.Index < 0 || op.Index >= len(pm.LearnedEntries) || pm.LearnedEntries[op.Index].Content != op.Old {
		return errBotMemoryChanged
	}
	return nil
}

func loadBotMemory(store *memory.Store, cwd string) (viewsbots.MemoryState, error) {
	cfg, err := store.Settings()
	if err != nil {
		return viewsbots.MemoryState{}, err
	}
	st := viewsbots.MemoryState{Enabled: cfg.ProjectEnabled}
	pm, err := store.LoadProjectMemory(cwd)
	if err != nil {
		return st, err
	}
	st.Entries = make([]string, 0, len(pm.LearnedEntries))
	for _, e := range pm.LearnedEntries {
		st.Entries = append(st.Entries, e.Content)
	}
	if home := canonicalDir(cwd); pm.CanonicalPath != "" && !strings.EqualFold(canonicalDir(pm.CanonicalPath), home) {
		st.SharedWith = pm.CanonicalPath
	}
	return st, nil
}

func canonicalDir(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = p
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		abs = real
	}
	return filepath.Clean(abs)
}
