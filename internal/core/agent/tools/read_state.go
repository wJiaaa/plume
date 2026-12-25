// read_state.go 实现按会话持久化的已读文件快照表（dataDir/read-files/<sessionId>.json）、覆写前 3 类校验与同类文件提示。
package tools

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"plume/internal/core/agent"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/resources"
)

// readFileRecord 记录模型在当前会话最后一次读取某文件时的磁盘印记与是否仅局部/大纲读取。
type readFileRecord struct {
	MtimeNs int64 `json:"mtimeNs"`
	Size    int64 `json:"size"`
	Partial bool  `json:"partial,omitempty"`
	IsText  bool  `json:"isText"`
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
		return
	}
	body, err := json.Marshal(m)
	if err != nil {
		return
	}
	_ = writeFileAtomic(p, body)
}

// MarkFileRead 记录一次成功读取或写入后的文件磁盘状态（含跨重启持久化）。
func MarkFileRead(dataDir, sessionID, absPath string, partial, isText bool) {
	if strings.TrimSpace(sessionID) == "" || strings.TrimSpace(absPath) == "" {
		return
	}
	canon := workspace.Canonical(absPath)
	info, err := os.Stat(canon)
	var rec readFileRecord
	if err == nil {
		rec = readFileRecord{
			MtimeNs: info.ModTime().UnixNano(),
			Size:    info.Size(),
			Partial: partial,
			IsText:  isText,
		}
	} else {
		rec = readFileRecord{Partial: partial, IsText: isText}
	}
	globalReadTracker.mu.Lock()
	m := globalReadTracker.ensureLoadedLocked(dataDir, sessionID)
	// 若此前已完整读取且同一文件印记未变，局部再读不降级回 partial。
	if prev, ok := m[canon]; ok && !prev.Partial && partial && prev.MtimeNs == rec.MtimeNs && prev.Size == rec.Size {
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

// ResetReadStateForTest 仅用于单元测试重置内存缓存以模拟进程重启从磁盘恢复。
func ResetReadStateForTest() {
	globalReadTracker.mu.Lock()
	globalReadTracker.byKey = map[string]map[string]readFileRecord{}
	globalReadTracker.loaded = map[string]bool{}
	globalReadTracker.mu.Unlock()
}

// checkReadBeforeModify 在覆盖已有文件（write）或编辑文件（edit）前校验 3 类状态：
// 1. 未曾用 read 读过该文件（grep/bash/失败 edit 不算读）；
// 2. 仅读了大纲或截断片段（partial=true）而非完整内容（write 整文件覆盖时强拦，edit 若文件未改允许）；
// 3. 读后磁盘文件已被外部修改（mtime 或 size 不一致）。
func checkReadBeforeModify(dataDir, sessionID, absPath, shown string, requireFull bool) string {
	if strings.TrimSpace(sessionID) == "" {
		return ""
	}
	canon := workspace.Canonical(absPath)
	info, err := os.Stat(canon)
	if err != nil {
		// 文件尚不存在（新建场景）：仅 write 放行，edit 会在后续报错不存在。
		return ""
	}
	globalReadTracker.mu.Lock()
	m := globalReadTracker.ensureLoadedLocked(dataDir, sessionID)
	rec, ok := m[canon]
	globalReadTracker.mu.Unlock()

	if !ok {
		return fmt.Sprintf("修改或覆写 %s 之前必须先用 read 工具读取该文件（grep、bash 或失败的 edit 不算已读）。", shown)
	}
	if !rec.IsText {
		return fmt.Sprintf("%s 上次是按非文本（图片或文档抽字）读取的，无法直接以文本编辑或覆写。", shown)
	}
	if requireFull && rec.Partial {
		return fmt.Sprintf("%s 上次仅读取了局部片段或结构大纲（partial），整文件覆写前请先读取完整内容或改用 edit 局部修改。", shown)
	}
	if rec.MtimeNs != info.ModTime().UnixNano() || rec.Size != info.Size() {
		return fmt.Sprintf("%s 自上次读取后已被外部修改（磁盘大小或修改时间已变），请先重新 read 获取最新内容后再改。", shown)
	}
	return ""
}

// buildCodeOutline 为 ≥300 行源码构建结构大纲：保留顶层与 2/4 空格浅缩进声明行，折叠 ≥4 行深缩进函数体，且仅当节省 ≥30% 行数时生效。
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

// resourceAuthScope 基于当前 ToolContext 构造受信任的 SessionAuth 上下文与匹配 resources.Scope，
// 同时保留外层已注入的更严格协议白名单、读取字节上限、隔离态标记、角色记忆权限与记忆总开关，避免跨会话或越权访问资源。
func resourceAuthScope(ctx context.Context, tc *agent.ToolContext, scratchDir string) (context.Context, resources.Scope) {
	if tc == nil {
		return ctx, resources.Scope{ScratchDir: scratchDir}
	}
	sid := strings.TrimSpace(tc.SessionID)
	scope := resources.Scope{
		SessionID:       sid,
		ScratchDir:      scratchDir,
		ProjectCWD:      strings.TrimSpace(tc.Scope.CWD),
		IsolatedContext: tc.ScopeState.IsolatedContext,
	}
	var revGen uint64
	if sid != "" && tc.Store != nil {
		if sum, err := tc.Store.Get(ctx, sid); err == nil {
			scope.Owner = strings.TrimSpace(sum.Owner)
			scope.ProjectCWD = cmp.Or(scope.ProjectCWD, strings.TrimSpace(sum.CWD))
			scope.IsolatedContext = scope.IsolatedContext || sum.IsolatedContext
		}
		if rec, err := tc.Store.Context(ctx, sid); err == nil && rec.State.RevocationGen > 0 {
			revGen = rec.State.RevocationGen
		}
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
			return ctx, scope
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
		return resources.WithSessionAuth(ctx, prevAuth), scope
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
	return ctx, scope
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
func resolveScratchReadTarget(ctx context.Context, tc *agent.ToolContext, rawPath string, offset, limit *int) (abs, shown string, hasRange bool) {
	parsed, err := resources.Parse(rawPath)
	if err != nil || parsed.Scheme != resources.SchemeScratch || len(parsed.Segments) == 0 {
		return "", "", false
	}
	baseURI := resources.SchemeScratch + "://" + strings.Join(parsed.Segments, "/")
	resCtx, resScope := resourceAuthScope(ctx, tc, "")
	loc, err := tc.Resources.Locate(resCtx, baseURI, resScope)
	if err != nil || loc == "" {
		return "", "", false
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
	return loc, baseURI, hasRange
}
