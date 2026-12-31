// read_state.go 实现按会话持久化的已读文件快照表（dataDir/read-files/<sessionId>.json）、覆写前 3 类校验与同类文件提示。
package tools

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/resources"
)

// readFileRecord 记录模型在当前会话最后一次读取某文件时的磁盘印记与是否仅局部/大纲读取。
type readFileRecord struct {
	MtimeNs     int64  `json:"mtimeNs"`
	Size        int64  `json:"size"`
	Partial     bool   `json:"partial,omitempty"`
	IsText      bool   `json:"isText"`
	ContentHash string `json:"contentHash,omitempty"` // 原始字节的 SHA-256，旧记录仍按时间与大小判断。
}

type sessionReadTracker struct {
	mu     sync.Mutex
	byKey  map[string]map[string]readFileRecord // key = dataDir + "\x00" + sessionID
	loaded map[string]bool
}

var globalReadTracker = &sessionReadTracker{
	byKey:  map[string]map[string]readFileRecord{},
	loaded: map[string]bool{},
}

func readStateFilePath(dataDir, sessionID string) string {
	if strings.TrimSpace(dataDir) == "" || strings.TrimSpace(sessionID) == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(sessionID))
	return filepath.Join(dataDir, "read-files", hex.EncodeToString(sum[:16])+".json")
}

func (t *sessionReadTracker) key(dataDir, sessionID string) string {
	return filepath.Clean(strings.TrimSpace(dataDir)) + "\x00" + strings.TrimSpace(sessionID)
}

func (t *sessionReadTracker) ensureLoadedLocked(dataDir, sessionID string) map[string]readFileRecord {
	k := t.key(dataDir, sessionID)
	if !t.loaded[k] {
		t.loaded[k] = true
		m := map[string]readFileRecord{}
		if p := readStateFilePath(dataDir, sessionID); p != "" {
			if raw, err := os.ReadFile(p); err == nil {
				_ = json.Unmarshal(raw, &m)
			}
		}
		t.byKey[k] = m
	}
	if t.byKey[k] == nil {
		t.byKey[k] = map[string]readFileRecord{}
	}
	return t.byKey[k]
}

func (t *sessionReadTracker) persistLocked(dataDir, sessionID string, m map[string]readFileRecord) {
	p := readStateFilePath(dataDir, sessionID)
	if p == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		log.Printf("plume: 创建已读快照目录失败: %v", err)
		return
	}
	body, err := json.Marshal(m)
	if err != nil {
		log.Printf("plume: 编码已读快照失败: %v", err)
		return
	}
	if err := writeFileAtomic(p, body); err != nil {
		log.Printf("plume: 保存已读快照失败: %v", err)
	}
}

// MarkFileRead 记录一次成功读取或写入后的文件磁盘状态（含跨重启持久化）。
func MarkFileRead(dataDir, sessionID, absPath string, partial, isText bool) {
	markFileRead(dataDir, sessionID, absPath, readFileRecord{Partial: partial, IsText: isText}, nil)
}

func markFileRead(dataDir, sessionID, absPath string, rec readFileRecord, raw []byte) {
	if strings.TrimSpace(sessionID) == "" || strings.TrimSpace(absPath) == "" {
		return
	}
	canon := workspace.Canonical(absPath)
	info, err := os.Stat(canon)
	if err == nil {
		rec.MtimeNs = info.ModTime().UnixNano()
		rec.Size = info.Size()
		if rec.IsText && info.Mode().IsRegular() && info.Size() <= readStreamAboveBytes && !isCloudPlaceholderFile(info) {
			if raw == nil {
				raw, err = os.ReadFile(canon)
				if err != nil {
					log.Printf("plume: 读取已读文件摘要失败: %v", err)
				}
			}
			if err == nil {
				rec.ContentHash = fmt.Sprintf("%x", sha256.Sum256(raw))
			}
		}
	}
	globalReadTracker.mu.Lock()
	m := globalReadTracker.ensureLoadedLocked(dataDir, sessionID)
	// 若此前已完整读取且同一文件印记未变，局部再读不降级回 partial。
	if prev, ok := m[canon]; ok && !prev.Partial && rec.Partial && prev.MtimeNs == rec.MtimeNs && prev.Size == rec.Size && prev.ContentHash == rec.ContentHash {
		rec.Partial = false
	}
	m[canon] = rec
	globalReadTracker.persistLocked(dataDir, sessionID, m)
	globalReadTracker.mu.Unlock()
}

// InvalidateSessionPaths 从指定会话的已读文件快照表中移除若干路径并同步落盘，
// 供交付撤销或连文件撤回还原磁盘内容后强制模型重新读取最新文件。
func InvalidateSessionPaths(dataDir, sessionID string, paths []string) {
	if strings.TrimSpace(sessionID) == "" || len(paths) == 0 {
		return
	}
	globalReadTracker.mu.Lock()
	m := globalReadTracker.ensureLoadedLocked(dataDir, sessionID)
	changed := false
	for _, raw := range paths {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		canon := workspace.Canonical(raw)
		if _, ok := m[canon]; ok {
			delete(m, canon)
			changed = true
		}
	}
	if changed {
		globalReadTracker.persistLocked(dataDir, sessionID, m)
	}
	globalReadTracker.mu.Unlock()
}

// readStateFileRe 是已读记录的文件名：会话 ID 摘要的前 16 字节。清理时只动认得出的文件。
var readStateFileRe = regexp.MustCompile(`^[0-9a-f]{32}\.json$`)

// ForgetSessionReads 在会话删除后清掉它读过的文件记录。
// 删除时可能还有工具没跑完、随后又写回一份，那一份由下次启动的 PruneSessionReads 清掉。
func ForgetSessionReads(dataDir, sessionID string) error {
	p := readStateFilePath(dataDir, sessionID)
	if p == "" {
		return nil
	}
	globalReadTracker.mu.Lock()
	defer globalReadTracker.mu.Unlock()
	k := globalReadTracker.key(dataDir, sessionID)
	delete(globalReadTracker.byKey, k)
	delete(globalReadTracker.loaded, k)
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// PruneSessionReads 在启动时删掉已经没有对应会话的已读记录。
// 一分钟内写过的先留着：会话列表是稍早取的，刚新建的会话可能还不在里面。
func PruneSessionReads(dataDir string, liveSessionIDs []string) error {
	if strings.TrimSpace(dataDir) == "" {
		return nil
	}
	dir := filepath.Join(dataDir, "read-files")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	alive := make(map[string]bool, len(liveSessionIDs))
	for _, id := range liveSessionIDs {
		alive[filepath.Base(readStateFilePath(dataDir, id))] = true
	}
	cutoff := time.Now().Add(-time.Minute)
	var errs []error
	for _, entry := range entries {
		if alive[entry.Name()] || !readStateFileRe.MatchString(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err != nil || info.ModTime().After(cutoff) {
			continue
		}
		if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// listSessionReadFiles 只复制快照，避免 bash 完成后的磁盘检查占用全局锁。
func listSessionReadFiles(dataDir, sessionID string) map[string]readFileRecord {
	globalReadTracker.mu.Lock()
	defer globalReadTracker.mu.Unlock()
	return maps.Clone(globalReadTracker.ensureLoadedLocked(dataDir, sessionID))
}

type readModifyVerdict struct {
	errMsg    string
	staleDisk bool
}

// checkReadBeforeModify 使用本次实际读到的原始字节摘要，防止两次读取间内容被替换。
func checkReadBeforeModify(dataDir, sessionID, absPath, shown string, requireFull bool, currentHash [32]byte) readModifyVerdict {
	if strings.TrimSpace(sessionID) == "" {
		return readModifyVerdict{}
	}
	canon := workspace.Canonical(absPath)
	info, err := os.Stat(canon)
	if err != nil {
		return readModifyVerdict{errMsg: err.Error()}
	}
	globalReadTracker.mu.Lock()
	defer globalReadTracker.mu.Unlock()
	m := globalReadTracker.ensureLoadedLocked(dataDir, sessionID)
	rec, ok := m[canon]
	if !ok {
		return readModifyVerdict{errMsg: fmt.Sprintf("修改或覆写 %s 之前必须先用 read 工具读取该文件（grep、bash 或失败的 edit 不算已读）。", shown)}
	}
	if !rec.IsText {
		return readModifyVerdict{errMsg: fmt.Sprintf("%s 上次是按非文本（图片或文档抽字）读取的，无法直接以文本编辑或覆写。", shown)}
	}
	if requireFull && rec.Partial {
		return readModifyVerdict{errMsg: fmt.Sprintf("%s 上次仅读取了局部片段或结构大纲（partial），整文件覆写前请先读取完整内容或改用 edit 局部修改。", shown)}
	}
	changed := rec.MtimeNs != info.ModTime().UnixNano() || rec.Size != info.Size()
	if rec.ContentHash != "" && info.Size() <= editMaxFileBytes {
		sameContent := rec.ContentHash == hex.EncodeToString(currentHash[:])
		if changed && sameContent {
			rec.MtimeNs = info.ModTime().UnixNano()
			rec.Size = info.Size()
			m[canon] = rec
			globalReadTracker.persistLocked(dataDir, sessionID, m)
		}
		changed = !sameContent
	}
	if !changed {
		return readModifyVerdict{}
	}
	if !requireFull {
		return readModifyVerdict{staleDisk: true}
	}
	return readModifyVerdict{errMsg: fmt.Sprintf("%s 自上次读取后已被外部修改，请先重新 read 获取最新内容后再改。", shown)}
}

// buildCodeOutline 为超长或超输出预算源码构建结构大纲：保留顶层与 2/4 空格浅缩进声明行，折叠 ≥4 行深缩进函数体，且仅当节省 ≥30% 行数时生效。
func buildCodeOutline(lines []string, shown string) (string, bool) {
	kept := make([]bool, len(lines))
	keptCount := 0
	for i, l := range lines {
		trim := strings.TrimSpace(l)
		if trim == "" {
			continue
		}
		indent := visualIndentWidth(l)
		if indent <= 4 && looksLikeStructuralLine(trim, indent) {
			kept[i] = true
			keptCount++
		}
	}
	if keptCount < 3 {
		return "", false
	}
	var out []string
	foldedTotal := 0
	for i := 0; i < len(lines); {
		if kept[i] {
			out = append(out, fmt.Sprintf("%4d→%s", i+1, lines[i]))
			i++
			continue
		}
		j := i
		for j < len(lines) && !kept[j] {
			j++
		}
		span := j - i
		if span >= 4 {
			out = append(out, fmt.Sprintf("     ⋯ %d lines (%d-%d)", span, i+1, j))
			foldedTotal += span
		} else {
			for k := i; k < j; k++ {
				out = append(out, fmt.Sprintf("%4d→%s", k+1, lines[k]))
			}
		}
		i = j
	}
	if foldedTotal*100 < len(lines)*30 {
		return "", false
	}
	header := fmt.Sprintf("[%s] (结构大纲，共 %d 行；折叠片段不可猜测，需要细节请用 offset/limit 读取)\n", shown, len(lines))
	return header + strings.Join(out, "\n"), true
}

func visualIndentWidth(line string) int {
	w := 0
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case ' ':
			w++
		case '\t':
			w += 4
		default:
			return w
		}
	}
	return w
}

func looksLikeStructuralLine(trim string, indent int) bool {
	if indent == 0 {
		return true
	}
	for _, kw := range []string{
		"func ", "type ", "class ", "interface ", "struct ", "enum ", "trait ", "impl ", "def ",
		"export ", "public ", "private ", "protected ", "async ", "function ", "const ", "let ", "var ",
		"fn ", "pub ", "mod ", "package ", "import ", "//", "/*", "#",
	} {
		if strings.HasPrefix(trim, kw) {
			return true
		}
	}
	return false
}

// findSameNamedCandidates 在路径不存在时搜索工作区内同名文件，辅助模型快速纠正路径拼写。
func findSameNamedCandidates(cwd, missingPath string) []string {
	if strings.TrimSpace(cwd) == "" {
		return nil
	}
	base := filepath.Base(missingPath)
	if base == "" || base == "." || base == "/" {
		return nil
	}
	var hits []string
	visited := 0
	_ = filepath.WalkDir(cwd, func(p string, d fs.DirEntry, err error) error {
		if err != nil || visited > 4000 || len(hits) >= 5 {
			if visited > 4000 || len(hits) >= 5 {
				return fs.SkipAll
			}
			return nil
		}
		if d.IsDir() {
			if p != cwd && defaultSkipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		visited++
		if strings.EqualFold(d.Name(), base) {
			hits = append(hits, workspace.DisplayPath(cwd, p))
		}
		return nil
	})
	return hits
}

// loadResourceSessionMetadata 读取会话归属、隔离态与记忆撤销世代；非 ErrSessionNotFound 的存储错误按 fail-closed 拒绝。
func loadResourceSessionMetadata(
	ctx context.Context,
	store *session.Store,
	sid string,
	scope resources.Scope,
) (resources.Scope, uint64, error) {
	if sid == "" || store == nil {
		return scope, 0, nil
	}
	sum, err := store.Get(ctx, sid)
	if err != nil {
		if !errors.Is(err, session.ErrSessionNotFound) {
			return resources.Scope{}, 0, fmt.Errorf("%w: %w", resources.ErrUnauthorized, err)
		}
	} else {
		scope.Owner = strings.TrimSpace(sum.Owner)
		scope.ProjectCWD = cmp.Or(scope.ProjectCWD, strings.TrimSpace(sum.CWD))
		scope.IsolatedContext = scope.IsolatedContext || sum.IsolatedContext
	}
	rec, err := store.ContextStrict(ctx, sid)
	if err != nil {
		return resources.Scope{}, 0, fmt.Errorf("%w: %w", resources.ErrUnauthorized, err)
	}
	return scope, rec.State.RevocationGen, nil
}

// resourceAuthScope 基于当前 ToolContext 构造受信任的 SessionAuth 上下文与匹配 resources.Scope，
// 同时保留外层已注入的更严格协议白名单、读取字节上限、隔离态标记、角色记忆权限与记忆总开关，避免跨会话或越权访问资源。
func resourceAuthScope(ctx context.Context, tc *agent.ToolContext, scratchDir string) (context.Context, resources.Scope, error) {
	if tc == nil {
		return ctx, resources.Scope{ScratchDir: scratchDir}, nil
	}
	sid := strings.TrimSpace(tc.SessionID)
	scope := resources.Scope{
		SessionID:       sid,
		ScratchDir:      scratchDir,
		ProjectCWD:      strings.TrimSpace(tc.Scope.CWD),
		IsolatedContext: tc.ScopeState.IsolatedContext,
	}
	var (
		revGen uint64
		err    error
	)
	scope, revGen, err = loadResourceSessionMetadata(ctx, tc.Store, sid, scope)
	if err != nil {
		return ctx, resources.Scope{}, err
	}
	var roleID, memAccess string
	if tc.Role != nil {
		roleID = strings.TrimSpace(tc.Role.ID)
		memAccess = strings.TrimSpace(tc.Role.MemoryAccess)
		scope.RoleID = roleID
	}
	var memEnabled *bool
	if enabled, configured := tc.MemoryEnabledFor(sid, scope.ProjectCWD); configured {
		memEnabled = resources.BoolPtr(enabled)
	}
	if prevAuth, ok := resources.SessionAuthFromContext(ctx); ok {
		// 若外层已绑定不同会话的凭据，保留原 ctx 交由 Router.authorize 拒绝，严禁静默覆盖。
		if prevSID := strings.TrimSpace(prevAuth.SessionID); prevSID != "" && sid != "" && prevSID != sid {
			return ctx, scope, nil
		}
		effOwner := cmp.Or(strings.TrimSpace(prevAuth.Owner), scope.Owner)
		effIsolated := prevAuth.IsolatedContext || scope.IsolatedContext
		effRole := cmp.Or(strings.TrimSpace(prevAuth.RoleID), roleID)
		effCWD := cmp.Or(strings.TrimSpace(prevAuth.ProjectCWD), scope.ProjectCWD)
		scope.Owner = effOwner
		scope.RoleID = effRole
		scope.ProjectCWD = effCWD
		scope.IsolatedContext = effIsolated
		if sid != "" && strings.TrimSpace(prevAuth.SessionID) == "" {
			prevAuth.SessionID = sid
		}
		prevAuth.Owner = effOwner
		prevAuth.RoleID = effRole
		prevAuth.ProjectCWD = effCWD
		prevAuth.IsolatedContext = effIsolated
		if prevAuth.MemoryAccess == "" {
			prevAuth.MemoryAccess = memAccess
		} else if memAccess != "" {
			prevAuth.MemoryAccess = stricterMemoryAccess(prevAuth.MemoryAccess, memAccess)
		}
		if memEnabled != nil {
			if prevAuth.MemoryEnabled == nil {
				prevAuth.MemoryEnabled = memEnabled
			} else if !*memEnabled {
				prevAuth.MemoryEnabled = resources.BoolPtr(false)
			}
		}
		if revGen > prevAuth.RevocationGen {
			prevAuth.RevocationGen = revGen
		}
		return resources.WithSessionAuth(ctx, prevAuth), scope, nil
	}
	if sid != "" {
		ctx = resources.WithSessionAuth(ctx, resources.SessionAuth{
			SessionID:       sid,
			Owner:           scope.Owner,
			RoleID:          roleID,
			ProjectCWD:      scope.ProjectCWD,
			IsolatedContext: scope.IsolatedContext,
			MemoryAccess:    memAccess,
			MemoryEnabled:   memEnabled,
			RevocationGen:   revGen,
		})
	}
	return ctx, scope, nil
}

func stricterMemoryAccess(a, b string) string {
	rank := func(v string) int {
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "none":
			return 0
		case "read":
			return 1
		case "readwrite":
			return 2
		default:
			return 3
		}
	}
	if rank(a) <= rank(b) {
		return a
	}
	return b
}

// resolveScratchReadTarget 将可定位到本地磁盘的 scratch:// 文件 URI（含 :from-to 行区间与大小写 scheme）
// 解析为磁盘绝对路径、规范展示 URI 以及可选行区间，供 read 复用本地文件类型识别与 MarkFileRead 路径。
func resolveScratchReadTarget(ctx context.Context, tc *agent.ToolContext, rawPath string, offset, limit *int) (abs, shown string, hasRange bool, err error) {
	parsed, perr := resources.Parse(rawPath)
	if perr != nil || parsed.Scheme != resources.SchemeScratch || len(parsed.Segments) == 0 {
		return "", "", false, nil
	}
	baseURI := resources.SchemeScratch + "://" + strings.Join(parsed.Segments, "/")
	resCtx, resScope, authErr := resourceAuthScope(ctx, tc, "")
	if authErr != nil {
		return "", "", false, authErr
	}
	loc, lerr := tc.Resources.Locate(resCtx, baseURI, resScope)
	if lerr != nil || loc == "" {
		return "", "", false, nil
	}
	if parsed.Range != nil {
		hasRange = true
		if *offset == 0 && *limit == 0 {
			*offset = parsed.Range.From
			if parsed.Range.To >= parsed.Range.From {
				*limit = parsed.Range.To - parsed.Range.From + 1
			}
		}
	}
	return loc, baseURI, hasRange, nil
}

func resolveToolResource(ctx context.Context, tc *agent.ToolContext, rawPath string) (resources.Resource, error) {
	resCtx, resScope, authErr := resourceAuthScope(ctx, tc, "")
	if authErr != nil {
		return resources.Resource{}, authErr
	}
	return tc.Resources.Resolve(resCtx, rawPath, resScope)
}

func resolveToolResourceSearchTarget(ctx context.Context, tc *agent.ToolContext, rawPath string, includeContent bool) (resources.SearchTarget, bool, error) {
	if tc == nil || tc.Resources == nil || strings.TrimSpace(rawPath) == "" || !tc.Resources.CanResolve(rawPath) {
		return resources.SearchTarget{}, false, nil
	}
	scratchDir := ""
	if len(tc.Scope.ScratchDirs) > 0 {
		scratchDir = tc.Scope.ScratchDirs[0]
	}
	resCtx, resScope, authErr := resourceAuthScope(ctx, tc, scratchDir)
	if authErr != nil {
		return resources.SearchTarget{}, false, authErr
	}
	return tc.Resources.ResolveSearchTarget(resCtx, rawPath, resScope, includeContent)
}
