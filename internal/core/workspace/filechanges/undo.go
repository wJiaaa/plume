// undo.go 实现文件变更链完整性预检、全有或全无原子回滚、失败逆序补偿及 Windows 退避重试。
package filechanges

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"plume/internal/core/workspace"
	"plume/internal/infra/storage/atomicfile"
)

// RevertFile 描述撤回/编辑重发预演中的单个受影响文件状态。
type RevertFile struct {
	Path        string
	DisplayPath string
	Added       int
	Removed     int
	Problem     UndoProblem
	Reason      string
}

// RevertPlan 描述撤回/编辑重发前对截断区间文件变更的预演结论。
type RevertPlan struct {
	Files      []RevertFile
	Unrecorded bool
	Warnings   []string
	NoGit      bool // 有命令在没有 Git 的目录里跑过；只用来提示，不影响能否退回已记录的文件
}

// AllSafe 返回所有涉及文件是否均满足安全自动退回条件（无遗漏警告且无任何受阻文件）。
func (p RevertPlan) AllSafe() bool {
	if p.Unrecorded {
		return false
	}
	for _, f := range p.Files {
		if f.Problem != ProblemNone {
			return false
		}
	}
	return true
}

func undoProblemReason(p UndoProblem) string {
	switch p {
	case ProblemCommand:
		return "由命令执行修改，无法自动退回"
	case ProblemInterleaved:
		return "期间穿插了其他修改，链条不连续"
	case ProblemOutside:
		return "路径位于工作区外、包含符号链接或硬链接"
	case ProblemModified:
		return "磁盘内容在之后已被修改"
	default:
		return ""
	}
}

func checkChainUndoProblem(cwd string, chain []*RecordedChange) UndoProblem {
	if len(chain) == 0 {
		return ProblemModified
	}
	for i, c := range chain {
		if c.Source != SourceTool {
			return ProblemCommand
		}
		if (c.BeforeStat != nil && c.BeforeStat.Nlink > 1) || (c.AfterStat != nil && c.AfterStat.Nlink > 1) {
			return ProblemOutside
		}
		// 只比内容：另存、格式化工具原样写回会换掉时间和文件号，但没有用户改动会因此丢失。
		if i > 0 && !equalBytesPtr(recordBeforeBytes(c), recordAfterBytes(chain[i-1])) {
			return ProblemInterleaved
		}
	}
	last := chain[len(chain)-1]
	target := last.Path
	// 缺少明确工作区根、路径越界或中间父目录存在符号链接时，一律拒绝自动回滚。
	if strings.TrimSpace(cwd) == "" || !workspace.WithinOrIs(cwd, target) || !verifyNoSymlinkAncestors(cwd, target) {
		return ProblemOutside
	}
	// 当前内容必须和最后一次写入逐字节相同，否则撤回会丢掉用户后来的修改。
	expectedAfter := recordAfterBytes(last)
	if expectedAfter == nil {
		if _, err := os.Lstat(target); err == nil {
			return ProblemModified
		}
		return ProblemNone
	}
	info, err := os.Lstat(target)
	if err != nil {
		return ProblemModified
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return ProblemOutside
	}
	curID, err := statFileIdentity(target)
	if err != nil {
		return ProblemModified
	}
	if curID.Nlink > 1 {
		return ProblemOutside
	}
	raw, err := os.ReadFile(target)
	if err != nil || !bytes.Equal(raw, expectedAfter) {
		return ProblemModified
	}
	return ProblemNone
}

type undoOp struct {
	path         string
	expected     []byte      // 撤销前应当看到的当前磁盘内容（nil 表示文件应不存在）
	expectedPerm os.FileMode // 最后一次写入后的权限；与磁盘不同说明用户后来改过，0 表示不清楚
	restore      []byte      // 撤销后要恢复的目标内容（nil 表示删除新建文件）
	restorePerm  os.FileMode
}

// ExecuteUndo 在持有全局 ChangeLock 且无同项目运行中会话的前提下，全有或全无地回滚指定快照 ID 集合。
// 若任意文件写盘失败，自动逆序将已落盘文件补偿恢复为撤销前内容。
func (s *Store) ExecuteUndo(lock *ChangeLock, sessionID, cwd string, ids []string, runningCWDs []string) ([]string, error) {
	paths, _, err := s.ExecuteUndoWithRollback(lock, sessionID, cwd, ids, runningCWDs)
	return paths, err
}

// ExecuteUndoWithRollback 执行全有或全无文件回滚，并返回可在数据库截断失败时逆序复原磁盘的 rollback 回调。
func (s *Store) ExecuteUndoWithRollback(lock *ChangeLock, sessionID, cwd string, ids []string, runningCWDs []string) ([]string, func() error, error) {
	noop := func() error { return nil }
	if strings.TrimSpace(cwd) == "" {
		return nil, noop, errors.New(undoProblemReason(ProblemOutside))
	}
	if lock != nil {
		release, err := lock.BeginUndoFor(cwd)
		if err != nil {
			return nil, noop, err
		}
		defer release()
	}
	if HasOverlappingRunningSession(cwd, runningCWDs) {
		return nil, noop, ErrUndoRunning
	}

	uniq := dedupStrings(ids)
	if len(uniq) == 0 {
		return nil, noop, nil
	}
	byPath := map[string][]*RecordedChange{}
	var order []string
	for _, id := range uniq {
		rec, err := s.Load(sessionID, id)
		if err != nil {
			return nil, noop, ErrMissingSnapshot
		}
		if _, ok := byPath[rec.Path]; !ok {
			order = append(order, rec.Path)
		}
		byPath[rec.Path] = append(byPath[rec.Path], rec)
	}

	var ops []undoOp
	for _, p := range order {
		chain := byPath[p]
		first, last := chain[0], chain[len(chain)-1]
		beforeBytes := recordBeforeBytes(first)
		afterBytes := recordAfterBytes(last)
		if equalBytesPtr(beforeBytes, afterBytes) {
			continue
		}
		if prob := checkChainUndoProblem(cwd, chain); prob != ProblemNone {
			return nil, noop, fmt.Errorf("%s：%s", workspace.DisplayPath(cwd, p), undoProblemReason(prob))
		}
		perm := os.FileMode(0o644)
		if first.BeforeStat != nil && first.BeforeStat.Mode != 0 {
			perm = os.FileMode(first.BeforeStat.Mode)
		} else if last.AfterStat != nil && last.AfterStat.Mode != 0 {
			perm = os.FileMode(last.AfterStat.Mode)
		}
		var expectedPerm os.FileMode
		if last.AfterStat != nil {
			expectedPerm = os.FileMode(last.AfterStat.Mode)
		}
		ops = append(ops, undoOp{
			path:         p,
			expected:     afterBytes,
			expectedPerm: expectedPerm,
			restore:      beforeBytes,
			restorePerm:  perm,
		})
	}
	if len(ops) == 0 {
		return nil, noop, nil
	}

	var applied []undoOp // restorePerm 换成撤销前磁盘上的权限，供补偿时还原
	var restoredPaths []string
	compensate := func(done []undoOp) error {
		var compErrs []error
		for i := len(done) - 1; i >= 0; i-- {
			a := done[i]
			comp := undoOp{
				path:        a.path,
				expected:    a.restore,
				restore:     a.expected,
				restorePerm: a.restorePerm,
			}
			if _, cerr := applySingleUndoOp(cwd, comp); cerr != nil {
				compErrs = append(compErrs, fmt.Errorf("%s: %w", a.path, cerr))
			}
		}
		return errors.Join(compErrs...)
	}
	for _, op := range ops {
		priorPerm, err := applySingleUndoOp(cwd, op)
		if err != nil {
			if compErr := compensate(applied); compErr != nil {
				return nil, noop, fmt.Errorf("退回文件失败且部分恢复失败：%v（原因：%w）", compErr, err)
			}
			return nil, noop, err
		}
		op.restorePerm = priorPerm
		applied = append(applied, op)
		restoredPaths = append(restoredPaths, op.path)
	}
	doneCopy := append([]undoOp(nil), applied...)
	rollback := func() error {
		if lock != nil {
			rel, lerr := lock.BeginUndoFor(cwd)
			if lerr != nil {
				return fmt.Errorf("无法获取撤销补偿锁：%w", lerr)
			}
			defer rel()
		}
		return compensate(doneCopy)
	}
	return restoredPaths, rollback, nil
}

// ExecuteUndoWithCommit 在单次独占 ChangeLock 保护期内原子完成「文件回滚 -> commit 数据库截断 -> 失败则同锁逆序补偿」，彻底消除无锁窗口。
func (s *Store) ExecuteUndoWithCommit(lock *ChangeLock, sessionID, cwd string, ids []string, runningCWDs []string, commit func() error) ([]string, error) {
	if strings.TrimSpace(cwd) == "" {
		return nil, errors.New(undoProblemReason(ProblemOutside))
	}
	if lock != nil {
		release, err := lock.BeginUndoFor(cwd)
		if err != nil {
			return nil, err
		}
		defer release()
	}
	if HasOverlappingRunningSession(cwd, runningCWDs) {
		return nil, ErrUndoRunning
	}
	restored, rollback, err := s.ExecuteUndoWithRollback(nil, sessionID, cwd, ids, runningCWDs)
	if err != nil {
		return nil, err
	}
	if commit != nil {
		if cerr := commit(); cerr != nil {
			if rerr := rollback(); rerr != nil {
				return nil, fmt.Errorf("%w（且磁盘补偿恢复失败：%v）", cerr, rerr)
			}
			return nil, cerr
		}
	}
	return restored, nil
}

// verifyNoSymlinkAncestors 检查 cwd 内 target 及其全部中间祖先目录均不含符号链接（防中途软链替换逃逸写盘）。
func verifyNoSymlinkAncestors(cwd, target string) bool {
	root := workspace.Canonical(cwd)
	if root == "" {
		return false
	}
	cleanTarget := filepath.Clean(target)
	rel, err := filepath.Rel(root, cleanTarget)
	if err != nil {
		// target 可能尚未规范化祖先，先尝试用非规范化 cwd 求相对路径，再拼到 root 下逐段检查。
		rel, err = filepath.Rel(filepath.Clean(cwd), cleanTarget)
		if err != nil {
			return false
		}
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	if rel == "." {
		return true
	}
	cur := root
	for _, seg := range strings.Split(rel, string(filepath.Separator)) {
		if seg == "" || seg == "." {
			continue
		}
		cur = filepath.Join(cur, seg)
		info, lerr := os.Lstat(cur)
		if lerr != nil {
			if os.IsNotExist(lerr) {
				break
			}
			return false
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return false
		}
	}
	return true
}

// applySingleUndoOp 核对磁盘仍是预期内容后写回旧内容，返回写之前磁盘上的权限（文件原本不存在时为 0）。
func applySingleUndoOp(cwd string, op undoOp) (priorPerm os.FileMode, err error) {
	if strings.TrimSpace(cwd) == "" || !workspace.WithinOrIs(cwd, op.path) || !verifyNoSymlinkAncestors(cwd, op.path) {
		return 0, errors.New(undoProblemReason(ProblemOutside))
	}
	perm := op.restorePerm
	// 写前再次同步核验内容、存在性与非软链（含撤销删除时防覆写外部新建文件）。
	if op.expected == nil {
		if _, err := os.Lstat(op.path); !errors.Is(err, os.ErrNotExist) {
			return 0, errors.New(undoProblemReason(ProblemModified))
		}
	} else {
		info, err := os.Lstat(op.path)
		if err != nil {
			return 0, errors.New(undoProblemReason(ProblemModified))
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return 0, errors.New(undoProblemReason(ProblemOutside))
		}
		curID, serr := statFileIdentity(op.path)
		if serr != nil {
			return 0, errors.New(undoProblemReason(ProblemModified))
		}
		if curID.Nlink > 1 {
			return 0, errors.New(undoProblemReason(ProblemOutside))
		}
		raw, err := os.ReadFile(op.path)
		if err != nil || !bytes.Equal(raw, op.expected) {
			return 0, errors.New(undoProblemReason(ProblemModified))
		}
		// 用户后来改过权限（比如加上可执行）时保留用户的，只退内容。
		priorPerm = os.FileMode(curID.Mode)
		if op.expectedPerm != 0 && priorPerm != op.expectedPerm {
			perm = priorPerm
		}
	}

	if op.restore == nil {
		// 撤销新建文件：直接删除（Windows 遇文件句柄瞬时占用时短退避重试）。
		return priorPerm, removeFileIfPresent(op.path)
	}
	return priorPerm, writeRestoredFile(op.path, op.restore, perm)
}

// writeRestoredFile 在同目录以 O_CREATE|O_EXCL 按指定权限写临时文件，再经 atomicfile.RenameWithRetry 原子替换。
func writeRestoredFile(path string, content []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if perm == 0o600 {
		return atomicfile.WritePrivate(path, content)
	}
	tmpSuffix, err := workspace.NewUUIDv4()
	if err != nil {
		return err
	}
	tmpPath := filepath.Join(dir, ".plume-undo-"+tmpSuffix)
	f, err := os.OpenFile(tmpPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	if _, err := f.Write(content); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := atomicfile.RenameWithRetry(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func removeFileIfPresent(path string) error {
	attempts := 1
	if runtime.GOOS == "windows" {
		attempts = 8
	}
	var lastErr error
	for i := 0; i < attempts; i++ {
		err := os.Remove(path)
		if err == nil || errors.Is(err, os.ErrNotExist) {
			return nil
		}
		lastErr = err
		low := strings.ToLower(err.Error())
		if !strings.Contains(low, "being used") && !strings.Contains(low, "access is denied") && !strings.Contains(low, "sharing violation") {
			return err
		}
		if i+1 < attempts {
			time.Sleep(20 * time.Millisecond)
		}
	}
	return lastErr
}
