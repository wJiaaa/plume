// memory_data.go 把本地记忆存储投影成弹窗列表，并承接读取、编辑、删除与撤销的后台执行，核心类型为 memorySession。
package knowledge

import (
	"context"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	corememory "plume/internal/core/commands/memory"
	"plume/internal/infra/locales"
)

type memoryKind uint8

const (
	memoryProject memoryKind = iota
	memorySummary
	memoryUser
)

func (k memoryKind) label() string {
	switch k {
	case memorySummary:
		return locales.KnowMemKindSummary()
	case memoryUser:
		return locales.KnowMemKindUser()
	default:
		return locales.KnowMemKindProject()
	}
}

func (k memoryKind) scope() corememory.Scope {
	if k == memoryUser {
		return corememory.ScopeUser
	}
	return corememory.ScopeProject
}

// memoryItem 是列表中的一条记忆；ID 只在各自作用域内唯一，因此列表键另带作用域前缀。
type memoryItem struct {
	Key       string
	ID        string
	Kind      memoryKind
	Title     string // 正文第一行，去掉 Markdown 标记
	Content   string
	UpdatedAt int64
}

type memorySnapshot struct {
	items  []memoryItem
	autoOn bool
}

// readMemorySnapshot 读取当前生效的全部记忆与自动记忆开关，可在后台协程调用。
func readMemorySnapshot(store *corememory.Store, cwd string) (memorySnapshot, error) {
	var out memorySnapshot
	if store == nil {
		return out, errors.New("memory store is not ready")
	}
	cfg, err := store.Settings()
	if err != nil {
		return out, err
	}
	out.autoOn = cfg.UserEnabled || cfg.ProjectEnabled
	managed, err := store.ListManagedEntries(context.Background(), cwd)
	if err != nil {
		return out, err
	}
	add := func(entries []corememory.Entry, kind memoryKind) {
		sorted := slices.Clone(entries)
		// 新记下的排前面；按创建时间排，编辑一条不会让它在列表里跳位置。
		slices.SortStableFunc(sorted, func(a, b corememory.Entry) int { return int(min(1, max(-1, b.CreatedAt-a.CreatedAt))) })
		for _, e := range sorted {
			out.items = append(out.items, memoryItem{
				Key: string(e.Scope) + ":" + e.ID, ID: e.ID, Kind: kind, Title: firstLine(e.Content),
				Content: e.Content, UpdatedAt: e.UpdatedAt,
			})
		}
	}
	add(managed.ProjectLessons, memoryProject)
	add(managed.ProjectSummaries, memorySummary)
	add(managed.UserEntries, memoryUser)
	return out, nil
}

var inlineMarks = strings.NewReplacer("**", "", "__", "", "`", "")

func firstLine(content string) string {
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "#>-* "))
		if line = strings.TrimSpace(inlineMarks.Replace(line)); line != "" {
			return line
		}
	}
	return strings.TrimSpace(content)
}

// headlineMaxRunes 是能当标题排版的第一行长度上限；更长的整段按正文显示，避免一大片粗体。
const headlineMaxRunes = 60

// splitHeadline 把正文拆成标题行与其余内容；第一行太长时标题为空，全部按正文显示。
func splitHeadline(content string) (headline, rest string) {
	content = strings.TrimSpace(content)
	first, rest, _ := strings.Cut(content, "\n")
	headline = firstLine(first)
	if utf8.RuneCountInString(headline) > headlineMaxRunes {
		return "", content
	}
	return headline, strings.TrimSpace(rest)
}

type memoryProblem uint8

const (
	memoryOK memoryProblem = iota
	memoryLoadFailed
	memorySaveFailed
	memoryEmpty
	memoryTooLong
	memoryFull
)

func (p memoryProblem) text() string {
	switch p {
	case memoryLoadFailed:
		return locales.KnowErrLoad()
	case memorySaveFailed:
		return locales.KnowErrSave()
	case memoryEmpty:
		return locales.KnowMemErrEmpty()
	case memoryTooLong:
		return locales.KnowMemErrTooLong(corememory.MaxLearnEntryRunes)
	case memoryFull:
		return locales.KnowMemErrFull()
	default:
		return ""
	}
}

func classifyMemoryError(err error) memoryProblem {
	switch {
	case err == nil:
		return memoryOK
	case errors.Is(err, corememory.ErrEmptyEntry):
		return memoryEmpty
	case errors.Is(err, corememory.ErrEntryTooLong):
		return memoryTooLong
	case errors.Is(err, corememory.ErrStorageLimitExceeded):
		return memoryFull
	default:
		return memorySaveFailed
	}
}

type memoryNotice uint8

const (
	noticeNone memoryNotice = iota
	noticeDeleted
	noticeRestored
)

// memorySession 保存一次记忆弹窗挂载期间的列表、选中项、编辑草稿与撤销快照（仅主线程访问）。
type memorySession struct {
	*session
	cwd string

	items   []memoryItem
	rev     *ui.Signal[uint64]
	loaded  *ui.Signal[bool]
	autoOn  *ui.Signal[bool]
	sel     *ui.Signal[string]
	editing *ui.Signal[bool]
	draft   *ui.Signal[string]
	busy    *ui.Signal[bool]
	problem *ui.Signal[memoryProblem]
	notice  *ui.Signal[memoryNotice]
	// pending 非 nil 时表示有离开编辑的动作被未保存草稿拦下；pendingOn 供界面订阅。
	pending   func()
	pendingOn *ui.Signal[bool]

	undo         *corememory.DeletedEntrySnapshot
	undoKey      string
	cancelNotice func()
}

func newMemorySession(host Host, cwd string) *memorySession {
	ms := &memorySession{
		session: newSession(host), cwd: cwd,
		rev: ui.NewSignal(uint64(0)), loaded: ui.NewSignal(false), autoOn: ui.NewSignal(true),
		sel: ui.NewSignal(""), editing: ui.NewSignal(false), draft: ui.NewSignal(""),
		busy: ui.NewSignal(false), problem: ui.NewSignal(memoryOK), notice: ui.NewSignal(noticeNone),
		pendingOn: ui.NewSignal(false),
	}
	ui.OnCleanup(ms.stopNoticeTimer)
	return ms
}

func (ms *memorySession) find(key string) (memoryItem, int) {
	for i, it := range ms.items {
		if it.Key == key {
			return it, i
		}
	}
	return memoryItem{}, -1
}

// selected 响应式返回当前选中的条目。
func (ms *memorySession) selected() memoryItem {
	_ = ms.rev.Get()
	it, _ := ms.find(ms.sel.Get())
	return it
}

func (ms *memorySession) apply(snap memorySnapshot, selectKey string) {
	ms.items = snap.items
	if _, i := ms.find(selectKey); i < 0 {
		selectKey = ""
		if len(ms.items) > 0 {
			selectKey = ms.items[0].Key
		}
	}
	ms.sel.Set(selectKey)
	ms.autoOn.Set(snap.autoOn)
	ms.loaded.Set(true)
	ms.rev.Set(ms.rev.Peek() + 1)
}

// mutate 在后台执行一次写操作并重读列表，成功后选中 selectKey 再执行 onDone；失败时保留草稿与选中项。
func (ms *memorySession) mutate(op func(ctx context.Context, store *corememory.Store) error, selectKey string, onDone func()) {
	if ms.busy.Peek() {
		return
	}
	store, cwd := ms.host.Store, ms.cwd
	ms.busy.Set(true)
	ms.problem.Set(memoryOK)
	var (
		snap    memorySnapshot
		opErr   error
		readErr error
	)
	ms.run(func() {
		if store == nil {
			opErr = errors.New("memory store is not ready")
			return
		}
		if opErr = op(context.Background(), store); opErr == nil {
			snap, readErr = readMemorySnapshot(store, cwd)
		}
	}, func() {
		if !ms.alive() {
			return
		}
		ms.busy.Set(false)
		if opErr != nil {
			ms.problem.Set(classifyMemoryError(opErr))
			return
		}
		if readErr != nil {
			ms.problem.Set(memoryLoadFailed)
			return
		}
		ms.apply(snap, selectKey)
		if onDone != nil {
			onDone()
		}
	})
}

func (ms *memorySession) load() {
	store, cwd := ms.host.Store, ms.cwd
	var (
		snap memorySnapshot
		err  error
	)
	ms.run(func() { snap, err = readMemorySnapshot(store, cwd) }, func() {
		if !ms.alive() {
			return
		}
		if err != nil {
			ms.problem.Set(memoryLoadFailed)
			return
		}
		ms.apply(snap, "")
	})
}

func (ms *memorySession) dirtyNow() bool {
	it, i := ms.find(ms.sel.Peek())
	return i >= 0 && ms.editing.Peek() && ms.draft.Peek() != it.Content
}

// guard 有未保存草稿时先原地确认，否则退出编辑并立即执行 next。
func (ms *memorySession) guard(next func()) {
	if !ms.dirtyNow() {
		ms.stopEdit()
		next()
		return
	}
	if ms.pendingOn.Peek() {
		// 确认条已经出现时再触发一次离开，按「继续编辑」处理，不丢内容。
		ms.keepEditing()
		return
	}
	ms.pending = next
	ms.pendingOn.Set(true)
}

func (ms *memorySession) keepEditing() {
	ms.pending = nil
	ms.pendingOn.Set(false)
}

func (ms *memorySession) discard() {
	next := ms.pending
	ms.stopEdit()
	if next != nil {
		next()
	}
}

func (ms *memorySession) startEdit() {
	if it, i := ms.find(ms.sel.Peek()); i >= 0 {
		ms.problem.Set(memoryOK)
		ms.draft.Set(it.Content)
		ms.editing.Set(true)
	}
}

func (ms *memorySession) stopEdit() {
	ms.keepEditing()
	ms.editing.Set(false)
	ms.problem.Set(memoryOK)
}

func (ms *memorySession) saveEdit() {
	it, i := ms.find(ms.sel.Peek())
	if i < 0 || !ms.dirtyNow() {
		return
	}
	in := corememory.UpdateEntryInput{Scope: it.Kind.scope(), ProjectCWD: ms.cwd, ID: it.ID, Content: ms.draft.Peek()}
	ms.mutate(func(ctx context.Context, store *corememory.Store) error {
		_, err := store.UpdateEntryContent(ctx, in)
		return err
	}, it.Key, ms.stopEdit)
}

func (ms *memorySession) deleteSelected() {
	it, i := ms.find(ms.sel.Peek())
	if i < 0 {
		return
	}
	next := ""
	switch {
	case i+1 < len(ms.items):
		next = ms.items[i+1].Key
	case i > 0:
		next = ms.items[i-1].Key
	}
	in := corememory.DeleteEntryInput{Scope: it.Kind.scope(), ProjectCWD: ms.cwd, ID: it.ID, Confirmed: true}
	var snap corememory.DeletedEntrySnapshot
	ms.mutate(func(ctx context.Context, store *corememory.Store) error {
		res, err := store.DeleteEntry(ctx, in)
		snap = res.Snapshot
		return err
	}, next, func() {
		ms.stopNoticeTimer()
		ms.undo, ms.undoKey = &snap, it.Key
		ms.notice.Set(noticeDeleted)
	})
}

func (ms *memorySession) undoDelete() {
	if ms.undo == nil {
		return
	}
	in := corememory.RestoreEntryInput{ProjectCWD: ms.cwd, Snapshot: *ms.undo}
	ms.mutate(func(ctx context.Context, store *corememory.Store) error {
		_, err := store.RestoreEntry(ctx, in)
		return err
	}, ms.undoKey, func() {
		ms.undo, ms.undoKey = nil, ""
		ms.stopNoticeTimer()
		ms.notice.Set(noticeRestored)
		ms.cancelNotice = ms.ctx.After(savedFeedbackDuration, func() {
			ms.cancelNotice = nil
			ms.notice.Set(noticeNone)
		})
	})
}

func (ms *memorySession) stopNoticeTimer() {
	if ms.cancelNotice != nil {
		ms.cancelNotice()
		ms.cancelNotice = nil
	}
}

// step 用方向键把选中项移动 delta 条；编辑时交给输入框自己处理。
func (ms *memorySession) step(delta int) {
	if ms.editing.Peek() || len(ms.items) == 0 {
		return
	}
	_, i := ms.find(ms.sel.Peek())
	ms.sel.Set(ms.items[min(len(ms.items)-1, max(0, i+delta))].Key)
}
