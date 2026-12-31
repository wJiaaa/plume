// fileops_batch.go 提供带路径重叠串行化与 context 取消能力的批量文件复制、移动、删除、改名与新建执行器，
// 使 L3 文件树面板无需自持互斥锁即可在后台安全串行执行大文件与批量目录操作。
package workspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"plume/internal/infra/storage/atomicfile"
)

// FileOpViolationKind 标识路径校验失败或冲突的语义类别，供 UI 映射本地化提示文案。
type FileOpViolationKind uint8

const (
	// FileOpViolationNone 表示无边界违规。
	FileOpViolationNone FileOpViolationKind = iota
	// FileOpViolationOutsideRoot 表示目标或源路径位于允许工作区根目录外。
	FileOpViolationOutsideRoot
	// FileOpViolationProtectedRoot 表示试图对受保护根目录本身执行破坏性操作。
	FileOpViolationProtectedRoot
	// FileOpViolationSelfOrChild 表示试图将目录移动或复制到自身或其子目录中。
	FileOpViolationSelfOrChild
	// FileOpViolationAlreadyExists 表示目标文件已存在。
	FileOpViolationAlreadyExists
	// FileOpViolationIsDirectory 表示期望操作文件但目标为目录。
	FileOpViolationIsDirectory
)

// FileOpItemError 记录批处理中单个条目的校验或系统错误。
type FileOpItemError struct {
	Path      string
	Violation FileOpViolationKind
	Err       error
}

// FileOpPair 记录单次移动或复制成功的源路径与目标路径对。
type FileOpPair struct {
	Src string
	Dst string
}

// BatchTransferRequest 描述批量移动或复制请求参数。
type BatchTransferRequest struct {
	Srcs         []string
	DstDir       string
	Cut          bool
	Overwrite    bool
	Roots        []string
	ResolveRoots func(context.Context) []string
}

// BatchTransferResult 汇总批量移动或复制的执行结果、全量同名冲突名列表与单项错误。
type BatchTransferResult struct {
	Pairs     []FileOpPair
	Conflicts []string
	Errors    []FileOpItemError
	Canceled  bool
}

// BatchDuplicateRequest 描述批量同级创建副本请求参数。
type BatchDuplicateRequest struct {
	Srcs         []string
	Roots        []string
	ResolveRoots func(context.Context) []string
}

// BatchDeleteRequest 描述批量删除或移入废纸篓请求参数。
type BatchDeleteRequest struct {
	Paths        []string
	Roots        []string
	ResolveRoots func(context.Context) []string
	TrashFn      func(path string) error
}

// BatchDeleteResult 汇总批量删除或移入废纸篓的执行结果与单项错误。
type BatchDeleteResult struct {
	Removed  []string
	Errors   []FileOpItemError
	Canceled bool
}

// RenameFileRequest 描述单文件/目录重命名请求参数。
type RenameFileRequest struct {
	OldPath      string
	NewName      string
	Roots        []string
	ResolveRoots func(context.Context) []string
}

// RenameFileResult 描述单文件/目录重命名结果。
type RenameFileResult struct {
	OldPath   string
	NewPath   string
	Violation FileOpViolationKind
	Err       error
	Canceled  bool
}

// CreateFileRequest 描述新建文件或目录请求参数。
type CreateFileRequest struct {
	Target       string
	IsDir        bool
	Roots        []string
	ResolveRoots func(context.Context) []string
}

// CreateFileResult 描述新建文件或目录结果。
type CreateFileResult struct {
	Target    string
	Existed   bool
	Violation FileOpViolationKind
	Err       error
	Canceled  bool
}

type activePathOp struct {
	paths []string
	done  chan struct{}
}

// FileOpExecutor 对存在路径重叠（相同路径或父子包含关系）的文件系统操作自动串行化，
// 非重叠路径可并发执行，并全程响应 context 取消，避免阻塞 UI 主线程。
type FileOpExecutor struct {
	mu     sync.Mutex
	active []*activePathOp
}

// NewFileOpExecutor 创建新的工作区批量文件操作执行器。
func NewFileOpExecutor() *FileOpExecutor {
	return &FileOpExecutor{}
}

func (e *FileOpExecutor) acquirePaths(ctx context.Context, rawPaths []string) (func(), error) {
	if e == nil {
		return func() {}, ctx.Err()
	}
	canon := make([]string, 0, len(rawPaths))
	for _, p := range rawPaths {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			canon = append(canon, Canonical(trimmed))
		}
	}
	if len(canon) == 0 {
		return func() {}, ctx.Err()
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		e.mu.Lock()
		var waitCh chan struct{}
		for _, op := range e.active {
			if pathSetsOverlap(op.paths, canon) {
				waitCh = op.done
				break
			}
		}
		if waitCh == nil {
			entry := &activePathOp{paths: canon, done: make(chan struct{})}
			e.active = append(e.active, entry)
			e.mu.Unlock()
			return func() {
				e.mu.Lock()
				for i, cur := range e.active {
					if cur == entry {
						e.active = append(e.active[:i], e.active[i+1:]...)
						break
					}
				}
				close(entry.done)
				e.mu.Unlock()
			}, nil
		}
		e.mu.Unlock()
		select {
		case <-waitCh:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func pathSetsOverlap(a, b []string) bool {
	for _, pa := range a {
		for _, pb := range b {
			if WithinOrIs(pa, pb) || WithinOrIs(pb, pa) {
				return true
			}
		}
	}
	return false
}

func resolveEffectiveRoots(ctx context.Context, base []string, resolve func(context.Context) []string) []string {
	if resolve == nil {
		return base
	}
	extra := resolve(ctx)
	if len(extra) == 0 {
		return base
	}
	out := make([]string, 0, len(base)+len(extra))
	seen := make(map[string]bool, len(base)+len(extra))
	for _, r := range append(append([]string(nil), base...), extra...) {
		if c := filepath.Clean(strings.TrimSpace(r)); c != "" && c != "." && !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	return out
}

// TransferBatch 校验全量源路径边界与全部同名冲突后，按路径串行执行批量移动或复制。
func (e *FileOpExecutor) TransferBatch(ctx context.Context, req BatchTransferRequest) BatchTransferResult {
	if ctx == nil {
		ctx = context.Background()
	}
	lockPaths := append(append([]string(nil), req.Srcs...), req.DstDir)
	release, err := e.acquirePaths(ctx, lockPaths)
	if err != nil {
		return BatchTransferResult{Canceled: true}
	}
	defer release()

	roots := resolveEffectiveRoots(ctx, req.Roots, req.ResolveRoots)
	if !IsWithinRoots(roots, req.DstDir) {
		return BatchTransferResult{Errors: []FileOpItemError{{Path: req.DstDir, Violation: FileOpViolationOutsideRoot}}}
	}
	if violationErr := validateTransferSources(req.Srcs, req.DstDir, req.Cut, roots); violationErr != nil {
		return BatchTransferResult{Errors: []FileOpItemError{*violationErr}}
	}
	if !req.Overwrite {
		if conflicts := collectTransferConflicts(req.Srcs, req.DstDir); len(conflicts) > 0 {
			return BatchTransferResult{Conflicts: conflicts}
		}
	}

	var res BatchTransferResult
	for _, src := range req.Srcs {
		if ctx.Err() != nil {
			res.Canceled = true
			break
		}
		dst := filepath.Join(req.DstDir, filepath.Base(src))
		if filepath.Clean(src) == filepath.Clean(dst) {
			if req.Cut {
				continue
			}
			dst = UniqueSiblingPath(req.DstDir, filepath.Base(src))
		}
		if err := TransferWithAtomicBackupContext(ctx, src, dst, req.Cut, req.Overwrite); err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				res.Canceled = true
				break
			}
			res.Errors = append(res.Errors, FileOpItemError{Path: src, Err: err})
			continue
		}
		res.Pairs = append(res.Pairs, FileOpPair{Src: filepath.Clean(src), Dst: filepath.Clean(dst)})
	}
	return res
}

func validateTransferSources(srcs []string, dstDir string, cut bool, roots []string) *FileOpItemError {
	for _, src := range srcs {
		if cut && !IsWithinRoots(roots, src) {
			return &FileOpItemError{Path: src, Violation: FileOpViolationOutsideRoot}
		}
		if cut && IsProtectedRoot(roots, src) {
			return &FileOpItemError{Path: src, Violation: FileOpViolationProtectedRoot}
		}
		if IsSelfOrDescendant(src, dstDir) {
			return &FileOpItemError{Path: src, Violation: FileOpViolationSelfOrChild}
		}
	}
	return nil
}

// collectTransferConflicts 扫描全部源路径，汇总所有已存在目标以及批内同名碰撞的文件名（去重保序），避免静默覆盖后续冲突项。
func collectTransferConflicts(srcs []string, dstDir string) []string {
	var conflicts []string
	seenConflict := map[string]bool{}
	seenTarget := map[string]bool{}
	addConflict := func(name string) {
		if !seenConflict[name] {
			seenConflict[name] = true
			conflicts = append(conflicts, name)
		}
	}
	for _, src := range srcs {
		dst := filepath.Join(dstDir, filepath.Base(src))
		cleanDst := filepath.Clean(dst)
		if filepath.Clean(src) == cleanDst {
			continue
		}
		name := filepath.Base(cleanDst)
		if seenTarget[cleanDst] {
			addConflict(name)
			continue
		}
		seenTarget[cleanDst] = true
		if _, err := os.Lstat(cleanDst); err == nil {
			addConflict(name)
		}
	}
	return conflicts
}

// DuplicateBatch 在同级目录为每个合法源路径创建不冲突副本，响应 context 取消。
func (e *FileOpExecutor) DuplicateBatch(ctx context.Context, req BatchDuplicateRequest) BatchTransferResult {
	if ctx == nil {
		ctx = context.Background()
	}
	lockPaths := make([]string, 0, len(req.Srcs)*2)
	for _, src := range req.Srcs {
		lockPaths = append(lockPaths, src, filepath.Dir(src))
	}
	release, err := e.acquirePaths(ctx, lockPaths)
	if err != nil {
		return BatchTransferResult{Canceled: true}
	}
	defer release()

	roots := resolveEffectiveRoots(ctx, req.Roots, req.ResolveRoots)
	var res BatchTransferResult
	for _, src := range req.Srcs {
		if ctx.Err() != nil {
			res.Canceled = true
			break
		}
		if IsProtectedRoot(roots, src) {
			res.Errors = append(res.Errors, FileOpItemError{Path: src, Violation: FileOpViolationProtectedRoot})
			continue
		}
		if !IsWithinRoots(roots, src) {
			res.Errors = append(res.Errors, FileOpItemError{Path: src, Violation: FileOpViolationOutsideRoot})
			continue
		}
		dst := UniqueSiblingPath(filepath.Dir(src), filepath.Base(src))
		if !IsWithinRoots(roots, dst) {
			res.Errors = append(res.Errors, FileOpItemError{Path: dst, Violation: FileOpViolationOutsideRoot})
			continue
		}
		if err := CopyPathRecursiveContext(ctx, src, dst); err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				res.Canceled = true
				break
			}
			res.Errors = append(res.Errors, FileOpItemError{Path: src, Err: err})
			continue
		}
		res.Pairs = append(res.Pairs, FileOpPair{Src: filepath.Clean(src), Dst: filepath.Clean(dst)})
	}
	return res
}

// DeleteBatch 按路径串行批量执行移入废纸篓（TrashFn != nil）或永久删除，全程响应 context 取消。
func (e *FileOpExecutor) DeleteBatch(ctx context.Context, req BatchDeleteRequest) BatchDeleteResult {
	if ctx == nil {
		ctx = context.Background()
	}
	release, err := e.acquirePaths(ctx, req.Paths)
	if err != nil {
		return BatchDeleteResult{Canceled: true}
	}
	defer release()

	roots := resolveEffectiveRoots(ctx, req.Roots, req.ResolveRoots)
	var res BatchDeleteResult
	for _, p := range req.Paths {
		if ctx.Err() != nil {
			res.Canceled = true
			break
		}
		if IsProtectedRoot(roots, p) {
			res.Errors = append(res.Errors, FileOpItemError{Path: p, Violation: FileOpViolationProtectedRoot})
			continue
		}
		if !IsWithinRoots(roots, p) {
			res.Errors = append(res.Errors, FileOpItemError{Path: p, Violation: FileOpViolationOutsideRoot})
			continue
		}
		var rmErr error
		if req.TrashFn != nil {
			rmErr = req.TrashFn(p)
		} else {
			rmErr = RemovePathRecursiveContext(ctx, p)
		}
		if rmErr != nil {
			if errors.Is(rmErr, context.Canceled) || errors.Is(rmErr, context.DeadlineExceeded) {
				res.Canceled = true
				break
			}
			res.Errors = append(res.Errors, FileOpItemError{Path: p, Err: rmErr})
			continue
		}
		res.Removed = append(res.Removed, filepath.Clean(p))
	}
	return res
}

// RenameFile 校验旧路径与新路径边界（含受保护根与大小写不敏感卷纯大小写改名）并原子执行重命名。
func (e *FileOpExecutor) RenameFile(ctx context.Context, req RenameFileRequest) RenameFileResult {
	if ctx == nil {
		ctx = context.Background()
	}
	newPath := filepath.Join(filepath.Dir(req.OldPath), req.NewName)
	release, err := e.acquirePaths(ctx, []string{req.OldPath, newPath})
	if err != nil {
		return RenameFileResult{OldPath: req.OldPath, NewPath: newPath, Canceled: true}
	}
	defer release()

	roots := resolveEffectiveRoots(ctx, req.Roots, req.ResolveRoots)
	if IsProtectedRoot(roots, req.OldPath) {
		return RenameFileResult{OldPath: req.OldPath, NewPath: newPath, Violation: FileOpViolationProtectedRoot}
	}
	if !IsWithinRoots(roots, req.OldPath) || !IsWithinRoots(roots, newPath) {
		return RenameFileResult{OldPath: req.OldPath, NewPath: newPath, Violation: FileOpViolationOutsideRoot}
	}
	oldInfo, errOld := os.Lstat(req.OldPath)
	if newInfo, errNew := os.Lstat(newPath); errNew == nil {
		// 仅当目标与原名仅大小写不同且底层 inode 相同（不区分大小写卷）时放行，防止覆写异大小写同名文件或硬链接静默 no-op。
		isCaseOnlySame := strings.EqualFold(filepath.Base(req.OldPath), req.NewName) && errOld == nil && os.SameFile(oldInfo, newInfo)
		if !isCaseOnlySame {
			return RenameFileResult{OldPath: req.OldPath, NewPath: newPath, Violation: FileOpViolationAlreadyExists}
		}
	}
	if err := atomicfile.RenameWithRetry(req.OldPath, newPath); err != nil {
		return RenameFileResult{OldPath: req.OldPath, NewPath: newPath, Err: err}
	}
	return RenameFileResult{OldPath: filepath.Clean(req.OldPath), NewPath: filepath.Clean(newPath)}
}

// CreateFile 校验路径边界并在工作区内创建空文件或目录。
func (e *FileOpExecutor) CreateFile(ctx context.Context, req CreateFileRequest) CreateFileResult {
	if ctx == nil {
		ctx = context.Background()
	}
	cleanTarget := Canonical(req.Target)
	release, err := e.acquirePaths(ctx, []string{cleanTarget})
	if err != nil {
		return CreateFileResult{Target: cleanTarget, Canceled: true}
	}
	defer release()

	roots := resolveEffectiveRoots(ctx, req.Roots, req.ResolveRoots)
	if !IsWithinRoots(roots, cleanTarget) || IsProtectedRoot(roots, cleanTarget) {
		return CreateFileResult{Target: cleanTarget, Violation: FileOpViolationOutsideRoot}
	}
	if req.IsDir {
		if err := os.MkdirAll(cleanTarget, 0o755); err != nil {
			return CreateFileResult{Target: cleanTarget, Err: err}
		}
		return CreateFileResult{Target: cleanTarget}
	}
	if err := os.MkdirAll(filepath.Dir(cleanTarget), 0o755); err != nil {
		return CreateFileResult{Target: cleanTarget, Err: err}
	}
	if info, err := os.Stat(cleanTarget); err == nil {
		if info.IsDir() {
			return CreateFileResult{Target: cleanTarget, Violation: FileOpViolationIsDirectory}
		}
		return CreateFileResult{Target: cleanTarget, Existed: true}
	}
	if err := createEmptyWorkspaceFile(cleanTarget); err != nil {
		if errors.Is(err, os.ErrExist) {
			return CreateFileResult{Target: cleanTarget, Existed: true}
		}
		return CreateFileResult{Target: cleanTarget, Err: err}
	}
	return CreateFileResult{Target: cleanTarget}
}
