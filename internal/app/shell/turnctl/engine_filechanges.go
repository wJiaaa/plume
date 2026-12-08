// engine_filechanges.go 为外部插件执行引擎提供回合级文件变更锁、Git 脏区观测、非 Git DiffPath 兜底快照与原生撤回挂接。
package turnctl

import (
	"cmp"
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/filechanges"
)

const engineObsFinishLimit = 10 * time.Second

// engineFileObserver 管理单轮外部引擎执行的并发锁占位、Git 脏区前后对比与非 Git DiffPath 兜底快照。
type engineFileObserver struct {
	fcMgr                   *filechanges.Manager
	sessionID, cwd, dataDir string
	gitObserved, finished   bool
	releasePrompt           func()
	cmdObs                  *filechanges.CommandObserver
	nonGitRefs              []*llm.FileChangeRef
	lastAfterStatByPath     map[string]*filechanges.FileIdentity
	pendingPreSnaps         map[string][]filechanges.PreWriteSnapshot
	pendingPreCount         int
	pendingPreBytes         int64
}

func (t *Controller) beginEngineFileObservation(ctx context.Context, req agent.TurnRequest, effReadOnly bool) (*engineFileObserver, error) {
	if t == nil || t.App == nil || t.App.RT == nil {
		return nil, nil
	}
	dataDir := cmp.Or(strings.TrimSpace(req.Scope.DataDir), strings.TrimSpace(t.App.RT.DataDir))
	return beginEngineFileObservation(ctx, t.App.RT.FileChanges, req, effReadOnly, dataDir)
}

// beginEngineFileObservation 在外部引擎回合写盘前获取并发提示锁并启动工作区变更观测；
// 只读模式、缺少管理器或工作目录为空时安全跳过。
func beginEngineFileObservation(ctx context.Context, fcMgr *filechanges.Manager, req agent.TurnRequest, effReadOnly bool, dataDir string) (*engineFileObserver, error) {
	cwd := strings.TrimSpace(req.Scope.CWD)
	if fcMgr == nil || effReadOnly || cwd == "" {
		return nil, nil
	}
	releasePrompt, err := fcMgr.Lock.BeginPromptFor(cwd)
	if err != nil {
		return nil, err
	}
	cmdObs, err := fcMgr.BeginCommandObservation(ctx, req.SessionID, cwd, dataDir)
	if err != nil {
		releasePrompt()
		return nil, err
	}
	return &engineFileObserver{
		fcMgr: fcMgr, sessionID: req.SessionID, cwd: cwd, dataDir: dataDir,
		gitObserved: cmdObs != nil && cmdObs.IsActive(), releasePrompt: releasePrompt, cmdObs: cmdObs,
		lastAfterStatByPath: map[string]*filechanges.FileIdentity{},
	}, nil
}

// close 释放本轮持有的变更观测锁与提示锁；若正常收尾未执行（如早退或异常）则用已取消上下文安全释放 CommandObserver。
func (o *engineFileObserver) close() {
	if o == nil {
		return
	}
	if o.cmdObs != nil {
		canceledCtx, cancel := context.WithCancel(context.Background())
		cancel()
		o.cmdObs.Finish(canceledCtx)
		o.cmdObs = nil
	}
	if o.releasePrompt != nil {
		o.releasePrompt()
		o.releasePrompt = nil
	}
	o.pendingPreSnaps, o.pendingPreCount, o.pendingPreBytes = nil, 0, 0
}

// recordToolStartIfNeeded 在非 Git 目录下为 edit/write 类外部引擎工具提前采样写前磁盘状态，
// 使仅返回 unified diff（无 DiffOld/DiffNew）的外部引擎（如 Codex）在 tool_done 时仍可落盘可撤回快照。
func (o *engineFileObserver) recordToolStartIfNeeded(call llm.Content) {
	if o == nil || o.gitObserved || o.fcMgr == nil || call.ID == "" {
		return
	}
	if call.Name != "edit" && call.Name != "write" {
		return
	}
	paths := filechanges.ExtractObservedToolPaths(call.Input)
	if len(paths) == 0 {
		return
	}
	if o.pendingPreSnaps == nil {
		o.pendingPreSnaps = map[string][]filechanges.PreWriteSnapshot{}
	}
	existing := o.pendingPreSnaps[call.ID]
	seen := make(map[string]bool, len(existing))
	for _, s := range existing {
		seen[s.CanonPath] = true
	}
	for _, rawPath := range paths {
		if o.pendingPreCount >= filechanges.MaxObservedFiles {
			break
		}
		snap := filechanges.CaptureObservedPreWrite(o.cwd, o.dataDir, rawPath)
		if snap.CanonPath == "" || seen[snap.CanonPath] {
			continue
		}
		if snap.Before != nil && o.pendingPreBytes+int64(len(*snap.Before)) > filechanges.MaxObservedTotalBytes {
			snap.Before = nil
			snap.Warning = "本回合写前快照总大小超过上限，未保存快照"
		}
		seen[snap.CanonPath] = true
		existing = append(existing, snap)
		o.pendingPreCount++
		if snap.Before != nil {
			o.pendingPreBytes += int64(len(*snap.Before))
		}
	}
	if len(existing) > 0 {
		o.pendingPreSnaps[call.ID] = existing
	}
}

// recordToolResultIfNeeded 在非 Git 目录下捕获工具结果携带的 DiffPath 或 tool_start 写前采样作为可撤回快照。
func (o *engineFileObserver) recordToolResultIfNeeded(tr llm.Content) {
	if o == nil || o.gitObserved {
		return
	}
	var preSnaps []filechanges.PreWriteSnapshot
	if o.pendingPreSnaps != nil && tr.ToolUseID != "" {
		preSnaps = o.pendingPreSnaps[tr.ToolUseID]
		delete(o.pendingPreSnaps, tr.ToolUseID)
	}
	if tr.IsError {
		return
	}
	if o.lastAfterStatByPath == nil {
		o.lastAfterStatByPath = map[string]*filechanges.FileIdentity{}
	}
	var explicitCanon string
	if strings.TrimSpace(tr.DiffPath) != "" && (tr.DiffOld != "" || tr.DiffNew != "") {
		explicitCanon = workspace.ExpandAndAbs(o.cwd, tr.DiffPath)
		if ref := recordNonGitEngineDiffWithStats(o.fcMgr, o.sessionID, o.cwd, o.dataDir, tr.DiffPath, tr.DiffOld, tr.DiffNew, o.lastAfterStatByPath); ref != nil {
			o.nonGitRefs = append(o.nonGitRefs, ref)
		}
	}
	for _, pre := range preSnaps {
		if explicitCanon != "" && pre.CanonPath == explicitCanon {
			continue
		}
		if ref := filechanges.CommitObservedToolWrite(o.fcMgr, o.sessionID, o.cwd, o.dataDir, pre, o.lastAfterStatByPath); ref != nil {
			o.nonGitRefs = append(o.nonGitRefs, ref)
		}
	}
}

// finish 结束工作区观测、将观测到的变更升级为带磁盘身份校验的可撤回快照，并与非 Git 兜底快照合并返回。
func (o *engineFileObserver) finish(ctx context.Context) *llm.FileChangeRef {
	if o == nil || o.finished {
		return nil
	}
	o.finished = true
	var refs []*llm.FileChangeRef
	if o.cmdObs != nil {
		finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), engineObsFinishLimit)
		rawRef := o.cmdObs.Finish(finishCtx)
		cancel()
		o.cmdObs = nil
		if promoted := promoteObservedFileChanges(o.fcMgr, o.sessionID, o.cwd, rawRef); promoted != nil {
			refs = append(refs, promoted)
		}
	}
	o.pendingPreSnaps, o.pendingPreCount, o.pendingPreBytes = nil, 0, 0
	refs = append(refs, o.nonGitRefs...)
	return mergeFileChangeRefs(refs...)
}

// promoteObservedFileChanges 将 CommandObserver 产出的 SourceCommand 快照升级为带写后磁盘身份的 SourceTool 快照，
// 使原生文件交付卡与 UndoFiles 能安全完成原子回滚与防外部修改核验。
func promoteObservedFileChanges(fcMgr *filechanges.Manager, sessionID, cwd string, raw *llm.FileChangeRef) *llm.FileChangeRef {
	if raw == nil {
		return nil
	}
	if fcMgr == nil || fcMgr.Store == nil || len(raw.IDs) == 0 {
		if w := strings.TrimSpace(raw.Warning); w != "" {
			return &llm.FileChangeRef{Warning: w}
		}
		return nil
	}
	type promotedEntry struct{ id, path string }
	var entries []promotedEntry
	var warnings []string
	if w := strings.TrimSpace(raw.Warning); w != "" {
		warnings = append(warnings, w)
	}
	appendRef := func(ref *llm.FileChangeRef) {
		if ref == nil {
			return
		}
		if w := strings.TrimSpace(ref.Warning); w != "" {
			warnings = append(warnings, w)
		}
		for i, newID := range ref.IDs {
			p := ""
			if i < len(ref.Paths) {
				p = ref.Paths[i]
			}
			entries = append(entries, promotedEntry{id: newID, path: p})
		}
	}
	for _, id := range raw.IDs {
		rec, err := fcMgr.Store.Load(sessionID, id)
		if err != nil {
			warnings = append(warnings, "读取文件快照失败，部分变更未记录")
			continue
		}
		if rec.After != nil {
			appendRef(fcMgr.RecordAfterToolWrite(sessionID, cwd, rec.Path, rec.Before, rec.BeforeStat, *rec.After, ""))
			continue
		}
		appendRef(recordDeletedEngineFile(fcMgr, sessionID, cwd, rec.Path, rec.Before, rec.BeforeStat))
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].path < entries[j].path })
	out := &llm.FileChangeRef{Warning: joinUniqueWarnings(warnings)}
	for _, e := range entries {
		out.IDs = append(out.IDs, e.id)
		if e.path != "" {
			out.Paths = append(out.Paths, e.path)
		}
	}
	if len(out.IDs) == 0 && out.Warning == "" {
		return nil
	}
	return out
}

// recordDeletedEngineFile 确认文件已从磁盘删除后，写入可撤回的 SourceTool 删除快照。
func recordDeletedEngineFile(fcMgr *filechanges.Manager, sessionID, cwd, canon string, before *string, beforeStat *filechanges.FileIdentity) *llm.FileChangeRef {
	if _, statErr := os.Lstat(canon); !os.IsNotExist(statErr) {
		return &llm.FileChangeRef{Warning: "写后状态核验失败，未保存快照"}
	}
	id, err := fcMgr.Store.Record(sessionID, canon, before, nil, filechanges.SourceTool, beforeStat, nil)
	if err != nil {
		return &llm.FileChangeRef{Warning: "保存文件快照失败：" + err.Error()}
	}
	if id == "" {
		return nil
	}
	return &llm.FileChangeRef{
		IDs:   []string{id},
		Paths: []string{filepath.ToSlash(workspace.DisplayPath(cwd, canon))},
	}
}

func hasDiffTruncationMarker(s string) bool {
	return strings.Contains(s, "内容超出") || strings.Contains(s, "已截断") ||
		strings.Contains(s, "已安全截断") || strings.HasSuffix(s, "... (truncated)") ||
		strings.HasSuffix(s, "... (output truncated)")
}

// recordNonGitEngineDiff 为非 Git 目录下的单条工具 DiffPath 变更记录可撤回快照，
// 完整执行符号链接、密钥路径、DataDir、2 MiB 上限、截断标记、磁盘核验与 UTF-8 安全校验。
func recordNonGitEngineDiff(fcMgr *filechanges.Manager, sessionID, cwd, dataDir, diffPath, diffOld, diffNew string) *llm.FileChangeRef {
	return recordNonGitEngineDiffWithStats(fcMgr, sessionID, cwd, dataDir, diffPath, diffOld, diffNew, nil)
}

func recordNonGitEngineDiffWithStats(
	fcMgr *filechanges.Manager,
	sessionID, cwd, dataDir, diffPath, diffOld, diffNew string,
	lastAfterStatByPath map[string]*filechanges.FileIdentity,
) *llm.FileChangeRef {
	if fcMgr == nil || fcMgr.Store == nil || strings.TrimSpace(sessionID) == "" {
		return nil
	}
	rawPath := strings.TrimSpace(diffPath)
	if rawPath == "" || (diffOld == "" && diffNew == "") || diffOld == diffNew {
		return nil
	}
	rawAbs := rawPath
	if !filepath.IsAbs(rawAbs) && strings.TrimSpace(cwd) != "" {
		rawAbs = filepath.Join(cwd, filepath.FromSlash(rawAbs))
	}
	cleanPath := filepath.Clean(rawAbs)
	if preInfo, preErr := os.Lstat(cleanPath); preErr == nil {
		if preInfo.Mode()&os.ModeSymlink != 0 || !preInfo.Mode().IsRegular() {
			return &llm.FileChangeRef{Warning: "目标为符号链接或非普通文件，未保存快照"}
		}
	}
	canon := workspace.ExpandAndAbs(cwd, rawPath)
	if workspace.IsSecretPath(cleanPath) || workspace.IsSecretPath(canon) ||
		(dataDir != "" && (workspace.IsDataDirPath(dataDir, cleanPath) || workspace.IsDataDirPath(dataDir, canon))) {
		return &llm.FileChangeRef{Warning: "涉及敏感凭据文件，未保存可自动撤销快照"}
	}
	if int64(len(diffOld)) > filechanges.MaxObservedFileBytes || int64(len(diffNew)) > filechanges.MaxObservedFileBytes {
		return &llm.FileChangeRef{Warning: "变更内容超过 2 MiB，未保存快照"}
	}
	if strings.IndexByte(diffOld, 0) >= 0 || !utf8.ValidString(diffOld) ||
		strings.IndexByte(diffNew, 0) >= 0 || !utf8.ValidString(diffNew) {
		return &llm.FileChangeRef{Warning: "变更内容为二进制或非 UTF-8 文本，未保存快照"}
	}
	if hasDiffTruncationMarker(diffOld) || hasDiffTruncationMarker(diffNew) {
		return &llm.FileChangeRef{Warning: "变更差异包含截断标记，未保存快照"}
	}
	statKey := cmp.Or(workspace.Canonical(canon), canon)
	var beforeStat *filechanges.FileIdentity
	var seenBefore bool
	if lastAfterStatByPath != nil {
		beforeStat, seenBefore = lastAfterStatByPath[statKey]
	}
	var beforePtr *string
	if diffOld != "" || (seenBefore && beforeStat != nil) {
		oldCopy := diffOld
		beforePtr = &oldCopy
	}
	if diffNew == "" {
		if _, err := os.Lstat(canon); os.IsNotExist(err) {
			ref := recordDeletedEngineFile(fcMgr, sessionID, cwd, canon, beforePtr, beforeStat)
			if ref != nil && len(ref.IDs) > 0 && lastAfterStatByPath != nil {
				lastAfterStatByPath[statKey] = nil
			}
			return ref
		}
	}
	diskInfo, statErr := os.Lstat(canon)
	if statErr != nil || diskInfo.Mode()&os.ModeSymlink != 0 || !diskInfo.Mode().IsRegular() {
		return &llm.FileChangeRef{Warning: "磁盘文件状态核验失败，未保存快照"}
	}
	if diskInfo.Size() > filechanges.MaxObservedFileBytes {
		return &llm.FileChangeRef{Warning: "磁盘文件超过 2 MiB，未保存快照"}
	}
	if diskRaw, readErr := os.ReadFile(canon); readErr != nil || string(diskRaw) != diffNew {
		return &llm.FileChangeRef{Warning: "磁盘内容与工具差异不符，未保存快照"}
	}
	ref := fcMgr.RecordAfterToolWrite(sessionID, cwd, canon, beforePtr, beforeStat, diffNew, "")
	if ref != nil && len(ref.IDs) == 1 && lastAfterStatByPath != nil {
		if rec, err := fcMgr.Store.Load(sessionID, ref.IDs[0]); err == nil {
			lastAfterStatByPath[statKey] = rec.AfterStat
		}
	}
	return ref
}

func mergeFileChangeRefs(refs ...*llm.FileChangeRef) *llm.FileChangeRef {
	var ids, paths, warnings []string
	seenID, seenPath := map[string]bool{}, map[string]bool{}
	for _, r := range refs {
		if r == nil {
			continue
		}
		for _, id := range r.IDs {
			if id != "" && !seenID[id] {
				seenID[id] = true
				ids = append(ids, id)
			}
		}
		for _, p := range r.Paths {
			if p != "" && !seenPath[p] {
				seenPath[p] = true
				paths = append(paths, p)
			}
		}
		if w := strings.TrimSpace(r.Warning); w != "" {
			warnings = append(warnings, w)
		}
	}
	warn := joinUniqueWarnings(warnings)
	if len(ids) == 0 && warn == "" {
		return nil
	}
	return &llm.FileChangeRef{IDs: ids, Paths: paths, Warning: warn}
}

func joinUniqueWarnings(in []string) string {
	seen := map[string]bool{}
	var out []string
	for _, raw := range in {
		for _, part := range strings.Split(raw, "；") {
			if p := strings.TrimSpace(part); p != "" && !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	return strings.Join(out, "；")
}
